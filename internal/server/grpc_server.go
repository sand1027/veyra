package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"veyra/internal/auth"
	"veyra/internal/buildinfo"
	"veyra/internal/engine/collection"
	"veyra/internal/engine/indexing"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// CurrentProtocolVersion is this server's data-plane protocol
// version, per docs/API_AND_SDK_SPEC.md §9. A client's Handshake
// reports its own version; this server currently requires an exact
// match (no backward-compatibility window yet to maintain, since
// there has only ever been one version).
const CurrentProtocolVersion = 1

const sessionTokenMetadataKey = protocol.SessionTokenMetadataKey

// GRPCServer implements veyrapb.VeyraDataServer, the data-plane
// service described in docs/API_AND_SDK_SPEC.md §1.
type GRPCServer struct {
	veyrapb.UnimplementedVeyraDataServer

	dbs      *DatabaseSet
	sessions *auth.SessionManager
	txns     *TransactionRegistry
	logger   *slog.Logger
}

// NewGRPCServer creates a GRPCServer backed by dbs.
func NewGRPCServer(dbs *DatabaseSet, logger *slog.Logger) *GRPCServer {
	return &GRPCServer{
		dbs:      dbs,
		sessions: auth.NewSessionManager(0),
		txns:     NewTransactionRegistry(),
		logger:   logger,
	}
}

// Sessions exposes the session manager backing this server's
// Authenticate/resolveSession, so a sibling service registered on the
// same gRPC server (GRPCReplicationServer) can accept the exact same
// session tokens instead of running its own separate auth state.
func (s *GRPCServer) Sessions() *auth.SessionManager { return s.sessions }

func (s *GRPCServer) Handshake(ctx context.Context, req *veyrapb.HandshakeRequest) (*veyrapb.HandshakeResponse, error) {
	if req.GetClientProtocolVersion() != CurrentProtocolVersion {
		return nil, status.Errorf(codes.FailedPrecondition,
			"protocol version mismatch: server supports %d, client sent %d", CurrentProtocolVersion, req.GetClientProtocolVersion())
	}
	return &veyrapb.HandshakeResponse{
		ServerProtocolVersion: CurrentProtocolVersion,
		ServerVersion:         buildinfo.Version,
	}, nil
}

func (s *GRPCServer) Authenticate(ctx context.Context, req *veyrapb.AuthenticateRequest) (*veyrapb.AuthenticateResponse, error) {
	if req.GetDatabase() == "" || req.GetUsername() == "" {
		return nil, status.Error(codes.InvalidArgument, "database and username are required")
	}
	db, err := s.dbs.Get(ctx, req.GetDatabase())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%v", err)
	}

	role, err := auth.VerifyPassword(ctx, db.Store, req.GetUsername(), req.GetPassword())
	if err != nil {
		// Deliberately the same error message regardless of whether the
		// username doesn't exist or the password is wrong, to avoid
		// username enumeration via error text — the specific reason is
		// still available server-side via logging, not to the client.
		s.logger.Info("authentication failed", "database", req.GetDatabase(), "username", req.GetUsername(), "reason", err)
		return nil, status.Error(codes.Unauthenticated, "invalid username or password")
	}

	token, err := s.sessions.Issue(req.GetUsername(), role, req.GetDatabase())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "issuing session: %v", err)
	}
	return &veyrapb.AuthenticateResponse{SessionToken: token, Role: role}, nil
}

// resolveSession validates the token and checks it matches the
// requested database — a session authenticated against "app" cannot
// be used to touch "other", per Session's doc comment.
func (s *GRPCServer) resolveSession(ctx context.Context, requestedDatabase string) (auth.Session, error) {
	return resolveSessionFor(s.sessions, ctx, requestedDatabase)
}

// resolveSessionFor is resolveSession's underlying logic, taking the
// session manager explicitly so GRPCReplicationServer (a separate
// type, registered on the same gRPC server and sharing the same
// *auth.SessionManager via GRPCServer.Sessions) can resolve sessions
// identically without duplicating this logic.
func resolveSessionFor(sessions *auth.SessionManager, ctx context.Context, requestedDatabase string) (auth.Session, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return auth.Session{}, status.Error(codes.Unauthenticated, "missing session token")
	}
	values := md.Get(sessionTokenMetadataKey)
	if len(values) == 0 || values[0] == "" {
		return auth.Session{}, status.Error(codes.Unauthenticated, "missing session token")
	}
	sess, err := sessions.Validate(values[0])
	if err != nil {
		return auth.Session{}, status.Error(codes.Unauthenticated, err.Error())
	}
	if requestedDatabase != "" && sess.Database != requestedDatabase {
		return auth.Session{}, status.Errorf(codes.PermissionDenied, "session is authenticated against database %q, not %q", sess.Database, requestedDatabase)
	}
	return sess, nil
}

func (s *GRPCServer) database(ctx context.Context, name string) (*Database, error) {
	if _, err := s.resolveSession(ctx, name); err != nil {
		return nil, err
	}
	db, err := s.dbs.Get(ctx, name)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%v", err)
	}
	return db, nil
}

// --- Collection management ---

func (s *GRPCServer) CreateCollection(ctx context.Context, req *veyrapb.CreateCollectionRequest) (*veyrapb.CreateCollectionResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	if err := db.Collections.CreateCollection(ctx, req.GetCollection()); err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.CreateCollectionResponse{}, nil
}

func (s *GRPCServer) DropCollection(ctx context.Context, req *veyrapb.DropCollectionRequest) (*veyrapb.DropCollectionResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	if err := db.Collections.DropCollection(ctx, req.GetCollection()); err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.DropCollectionResponse{}, nil
}

func (s *GRPCServer) ListCollections(ctx context.Context, req *veyrapb.ListCollectionsRequest) (*veyrapb.ListCollectionsResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	names, err := db.Collections.ListCollections(ctx)
	if err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.ListCollectionsResponse{Collections: names}, nil
}

// translateError maps internal engine errors to gRPC status codes with
// stable, documented meanings (docs/API_AND_SDK_SPEC.md §10) — never a
// bare, uncategorized Internal for something the caller could
// reasonably act on (retry, fix their request, etc.).
func translateError(err error) error {
	if err == nil {
		return nil
	}
	if s, ok := status.FromError(err); ok && s.Code() != codes.Unknown {
		return err // already a status error (e.g. from a nested call)
	}
	msg := err.Error()
	switch errorClassOf(err) {
	case errClassNotFound:
		return status.Error(codes.NotFound, msg)
	case errClassAlreadyExists:
		return status.Error(codes.AlreadyExists, msg)
	case errClassInvalidArgument:
		return status.Error(codes.InvalidArgument, msg)
	default:
		if ctxErr(err) {
			return status.Error(codes.Canceled, msg)
		}
		return status.Error(codes.Internal, msg)
	}
}

// errClass is the category translateError/writeAdminErrorFromEngine
// both map an engine error into, factored out as its own type so the
// gRPC and admin-HTTP surfaces can never classify the same error
// differently.
type errClass int

const (
	errClassOther errClass = iota
	errClassNotFound
	errClassAlreadyExists
	errClassInvalidArgument
)

// errorClassOf classifies err by matching it (via errors.Is, which
// walks %w wrapping) against the engine's actual exported sentinel
// errors — not by matching err.Error()'s text. A plain string-prefix
// match (this function's first version) broke the moment an error
// gained one more layer of %w wrapping than the prefix accounted for:
// indexing.MaintainOnWrite wraps ErrUniqueViolation as "indexing:
// writing entry for index %q: %w", so a duplicate-key insert's error
// no longer *starts with* "indexing: unique index violation" even
// though errors.Is(err, indexing.ErrUniqueViolation) is still true —
// found by the admin HTTP API's own duplicate-index test expecting 409
// and getting 500 instead, which revealed this gRPC path had the
// identical latent bug (untested here before now: no existing gRPC
// integration test exercised a unique-index-violation-on-insert).
func errorClassOf(err error) errClass {
	switch {
	case errors.Is(err, collection.ErrCollectionNotFound),
		errors.Is(err, collection.ErrInvalidCollectionName),
		errors.Is(err, indexing.ErrIndexNotFound),
		errors.Is(err, auth.ErrUserNotFound),
		errors.Is(err, auth.ErrAPIKeyNotFound):
		return errClassNotFound
	case errors.Is(err, collection.ErrCollectionAlreadyExists),
		errors.Is(err, collection.ErrDuplicateKey),
		errors.Is(err, indexing.ErrIndexAlreadyExists),
		errors.Is(err, indexing.ErrUniqueViolation),
		errors.Is(err, auth.ErrUserAlreadyExists):
		return errClassAlreadyExists
	case errors.Is(err, indexing.ErrInvalidIndexDef):
		return errClassInvalidArgument
	default:
		return errClassOther
	}
}

func ctxErr(err error) bool {
	return err == context.Canceled || err == context.DeadlineExceeded
}

// documentFromProtoOrStatus converts a wire document to a plain
// map[string]interface{} (what engine/collection's CRUD methods
// accept), mapping a conversion failure to InvalidArgument rather than
// Internal — it is a client-supplied, malformed request, not a server
// bug.
func documentFromProtoOrStatus(o *veyrapb.DocumentObject) (map[string]interface{}, error) {
	m, err := objectFromProtoLoose(o)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid document: %v", err)
	}
	return m, nil
}

// objectFromProtoLoose converts a wire DocumentObject to a plain
// map[string]interface{} without going through document.Object's key
// validation — a client-supplied document being inserted DOES need
// that validation eventually (and gets it, inside
// Collections.InsertOne via document.FromGoDocument), but converting
// to a plain map first keeps this conversion step itself from being
// the thing that rejects an otherwise-valid request shape.
func objectFromProtoLoose(o *veyrapb.DocumentObject) (map[string]interface{}, error) {
	out := make(map[string]interface{})
	if o == nil {
		return out, nil
	}
	for _, f := range o.GetFields() {
		v, err := looseValueFromProto(f.GetValue())
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", f.GetKey(), err)
		}
		out[f.GetKey()] = v
	}
	return out, nil
}

func looseValueFromProto(v *veyrapb.DocumentValue) (interface{}, error) {
	if v == nil {
		return nil, nil
	}
	switch k := v.Kind.(type) {
	case *veyrapb.DocumentValue_NullValue, nil:
		return nil, nil
	case *veyrapb.DocumentValue_BoolValue:
		return k.BoolValue, nil
	case *veyrapb.DocumentValue_Int64Value:
		return k.Int64Value, nil
	case *veyrapb.DocumentValue_DoubleValue:
		return k.DoubleValue, nil
	case *veyrapb.DocumentValue_StringValue:
		return k.StringValue, nil
	case *veyrapb.DocumentValue_ArrayValue:
		items := k.ArrayValue.GetItems()
		out := make([]interface{}, len(items))
		for i, item := range items {
			val, err := looseValueFromProto(item)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	case *veyrapb.DocumentValue_ObjectValue:
		return objectFromProtoLoose(k.ObjectValue)
	default:
		return nil, fmt.Errorf("unknown value kind %T", k)
	}
}
