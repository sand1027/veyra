package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"veyra/internal/auth"
	"veyra/internal/engine/replication"
	"veyra/internal/engine/wal"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// healthReportInterval is how often the primary side of Replicate
// sends a ReplicationHealthMsg on the stream, independent of how
// often it has new WAL records to send.
const healthReportInterval = 5 * time.Second

// GRPCReplicationServer implements veyrapb.VeyraReplicationServer —
// the node-to-node-only physical WAL streaming service described in
// docs/CDC_AND_REPLICATION.md §9. It shares its *DatabaseSet and
// *auth.SessionManager with GRPCServer (see NewGRPCReplicationServer)
// rather than keeping separate ones, so a session token issued by
// VeyraData.Authenticate works for Replicate too — replication
// connections are authenticated exactly like data-plane connections,
// with no separate credential scheme.
type GRPCReplicationServer struct {
	veyrapb.UnimplementedVeyraReplicationServer

	dbs      *DatabaseSet
	sessions *auth.SessionManager
	logger   *slog.Logger

	mu         sync.Mutex
	nextID     uint64
	activeByID map[uint64]*ReplicaSessionInfo
}

// ReplicaSessionInfo describes one currently-connected replica, for
// Milestone 13's admin API (GET /admin/v1/databases/{db}/replication).
type ReplicaSessionInfo struct {
	Database    string
	RemoteAddr  string
	ConnectedAt time.Time
	PrimaryLSN  uint64
	ReplicaLSN  uint64
	LagLSN      uint64
}

// NewGRPCReplicationServer creates a GRPCReplicationServer. sessions
// should be the same *auth.SessionManager backing the GRPCServer
// registered on the same grpc.Server (GRPCServer.Sessions()).
func NewGRPCReplicationServer(dbs *DatabaseSet, sessions *auth.SessionManager, logger *slog.Logger) *GRPCReplicationServer {
	return &GRPCReplicationServer{dbs: dbs, sessions: sessions, logger: logger, activeByID: make(map[uint64]*ReplicaSessionInfo)}
}

// ActiveSessions returns a snapshot of every currently-connected
// replica (for the database named database, or every database if
// database is "").
func (s *GRPCReplicationServer) ActiveSessions(database string) []ReplicaSessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ReplicaSessionInfo
	for _, info := range s.activeByID {
		if database == "" || info.Database == database {
			out = append(out, *info)
		}
	}
	return out
}

func (s *GRPCReplicationServer) registerSession(database, remoteAddr string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := s.nextID
	s.activeByID[id] = &ReplicaSessionInfo{Database: database, RemoteAddr: remoteAddr, ConnectedAt: time.Now()}
	return id
}

func (s *GRPCReplicationServer) updateSession(id uint64, health replication.Health) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if info, ok := s.activeByID[id]; ok {
		info.PrimaryLSN = health.PrimaryLSN
		info.ReplicaLSN = health.ReplicaLSN
		info.LagLSN = health.LagLSN
	}
}

func (s *GRPCReplicationServer) unregisterSession(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.activeByID, id)
}

// Replicate implements the primary side of one replica connection.
// The replica's first message establishes which database and resume
// position ("registration"/"initial sync" are both just this call
// starting from LastAppliedLsn=0 or from wherever the replica
// previously got to); every subsequent message from the replica is
// treated as an acknowledgement/heartbeat carrying its updated
// position, used only for health/lag reporting here (the replica's
// own next resume point after a real disconnect is a fresh
// Replicate call, not anything server-side needs to remember between
// calls).
func (s *GRPCReplicationServer) Replicate(stream veyrapb.VeyraReplication_ReplicateServer) error {
	ctx := stream.Context()

	first, err := stream.Recv()
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "expected an initial ReplicaPosition: %v", err)
	}
	database := first.GetDatabase()
	if database == "" {
		return status.Error(codes.InvalidArgument, "database is required")
	}
	if _, err := resolveSessionFor(s.sessions, ctx, database); err != nil {
		return err
	}
	db, err := s.dbs.Get(ctx, database)
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "%v", err)
	}

	remoteAddr := ""
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		remoteAddr = p.Addr.String()
	}
	sessionID := s.registerSession(database, remoteAddr)
	defer s.unregisterSession(sessionID)

	var mu sync.Mutex // serializes stream.Send across the goroutines below; gRPC streams are not safe for concurrent Send
	var replicaMu sync.Mutex
	replicaLSN := first.GetLastAppliedLsn()

	recvErrCh := make(chan error, 1)
	go func() {
		for {
			pos, err := stream.Recv()
			if err != nil {
				recvErrCh <- err
				return
			}
			replicaMu.Lock()
			replicaLSN = pos.GetLastAppliedLsn()
			replicaMu.Unlock()
		}
	}()

	healthDone := make(chan struct{})
	go func() {
		defer close(healthDone)
		ticker := time.NewTicker(healthReportInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				replicaMu.Lock()
				rlsn := replicaLSN
				replicaMu.Unlock()
				health := replication.ComputeHealth(db.Store.CurrentSeq(), rlsn)
				s.updateSession(sessionID, health)
				mu.Lock()
				err := stream.Send(&veyrapb.ReplicationMessage{Payload: &veyrapb.ReplicationMessage_Health{
					Health: &veyrapb.ReplicationHealthMsg{PrimaryLsn: health.PrimaryLSN, ReplicaLsn: health.ReplicaLSN, LagLsn: health.LagLSN},
				}})
				mu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}()

	streamErr := replication.StreamToReplica(ctx, db.Store, first.GetLastAppliedLsn(), replication.DefaultPollInterval, func(records []wal.Record) error {
		mu.Lock()
		defer mu.Unlock()
		for _, rec := range records {
			if err := stream.Send(&veyrapb.ReplicationMessage{Payload: &veyrapb.ReplicationMessage_Record{
				Record: protocol.WalRecordToProto(rec),
			}}); err != nil {
				return err
			}
		}
		return nil
	})

	<-healthDone // the health goroutine exits once ctx is done, same as StreamToReplica

	select {
	case recvErr := <-recvErrCh:
		// The replica closed its send side or the connection broke;
		// that is how a normal disconnect surfaces here, not an error
		// to report as this RPC's own failure unless streamErr says
		// otherwise.
		_ = recvErr
	default:
	}

	if streamErr == nil || errors.Is(streamErr, context.Canceled) || errors.Is(streamErr, context.DeadlineExceeded) {
		return nil
	}
	if errors.Is(streamErr, wal.ErrResyncRequired) {
		mu.Lock()
		_ = stream.Send(&veyrapb.ReplicationMessage{Payload: &veyrapb.ReplicationMessage_ResyncRequired{
			ResyncRequired: &veyrapb.ResyncRequiredMsg{},
		}})
		mu.Unlock()
		return status.Error(codes.OutOfRange, streamErr.Error())
	}
	return status.Errorf(codes.Internal, "%v", streamErr)
}
