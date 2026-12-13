package veyra

import (
	"context"
	"crypto/tls"
	"fmt"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// CurrentProtocolVersion must match internal/server.CurrentProtocolVersion.
const CurrentProtocolVersion = 1

// Option configures Connect.
type Option func(*connectOptions)

type connectOptions struct {
	username, password string
}

// WithCredentials sets the username/password used to authenticate
// against whichever database the client accesses (credentials are
// per-database, per docs/DEPLOYMENT_AND_SECURITY.md §6 — the same
// credentials are used to re-authenticate automatically if the
// application calls Database with a different name than the
// connection URL's).
func WithCredentials(username, password string) Option {
	return func(o *connectOptions) { o.username, o.password = username, password }
}

// Client is a connection to one veyra-server (or veyra-server
// cluster, once replication-aware routing exists — not yet). Safe for
// concurrent use; Database may be called from multiple goroutines.
type Client struct {
	conn     *grpc.ClientConn
	rpc      veyrapb.VeyraDataClient
	username string
	password string

	mu  sync.Mutex
	dbs map[string]*Database
}

// Connect parses connectionURL, dials the server, and performs the
// protocol handshake plus an eager Authenticate against the
// connection URL's own database, so a bad address or bad credentials
// fail inside Connect rather than on the first later call. Additional
// databases reached via Database authenticate lazily, on first use.
func Connect(ctx context.Context, connectionURL string, opts ...Option) (*Client, error) {
	info, err := ParseConnectionURL(connectionURL)
	if err != nil {
		return nil, err
	}

	o := &connectOptions{username: info.Username, password: info.Password}
	for _, opt := range opts {
		opt(o)
	}

	var transportCreds credentials.TransportCredentials
	if info.TLS {
		transportCreds = credentials.NewTLS(&tls.Config{})
	} else {
		transportCreds = insecure.NewCredentials()
	}

	conn, err := grpc.NewClient(info.Host, grpc.WithTransportCredentials(transportCreds))
	if err != nil {
		return nil, fmt.Errorf("veyra: dialing %s: %w", info.Host, err)
	}

	rpc := veyrapb.NewVeyraDataClient(conn)
	if _, err := rpc.Handshake(ctx, &veyrapb.HandshakeRequest{
		ClientProtocolVersion: CurrentProtocolVersion,
		ClientInfo:            "veyra-go-sdk",
	}); err != nil {
		conn.Close()
		return nil, &Error{Code: CodeUnavailable, Message: "handshake failed", cause: err}
	}

	c := &Client{conn: conn, rpc: rpc, username: o.username, password: o.password, dbs: make(map[string]*Database)}

	if err := c.Database(info.Database).ensureAuthenticated(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

// Close releases the underlying connection. Safe to call once.
func (c *Client) Close(ctx context.Context) error {
	return c.conn.Close()
}

// Database returns a handle to the named database. It never blocks
// or fails itself — authentication against this database (using the
// credentials supplied to Connect/WithCredentials) happens lazily on
// the first call that needs it, and that call's error reports an auth
// failure if one occurs.
func (c *Client) Database(name string) *Database {
	c.mu.Lock()
	defer c.mu.Unlock()
	if db, ok := c.dbs[name]; ok {
		return db
	}
	db := &Database{client: c, name: name}
	c.dbs[name] = db
	return db
}

// Database is a handle to one named database on the server. Safe for
// concurrent use.
type Database struct {
	client *Client
	name   string

	authMu        sync.Mutex
	authenticated bool
	sessionToken  string
	role          string
}

// Name returns the database name this handle was created for.
func (db *Database) Name() string { return db.name }

// ensureAuthenticated authenticates against this database at most
// once; concurrent callers block on the same attempt rather than each
// issuing their own Authenticate RPC.
func (db *Database) ensureAuthenticated(ctx context.Context) error {
	db.authMu.Lock()
	defer db.authMu.Unlock()
	if db.authenticated {
		return nil
	}
	resp, err := db.client.rpc.Authenticate(ctx, &veyrapb.AuthenticateRequest{
		Database: db.name,
		Username: db.client.username,
		Password: db.client.password,
	})
	if err != nil {
		return translateGRPCError(err)
	}
	db.sessionToken = resp.GetSessionToken()
	db.role = resp.GetRole()
	db.authenticated = true
	return nil
}

// withSession authenticates if needed and returns ctx carrying this
// database's session token as outgoing gRPC metadata, for every RPC a
// Collection/Txn makes.
func (db *Database) withSession(ctx context.Context) (context.Context, error) {
	if err := db.ensureAuthenticated(ctx); err != nil {
		return nil, err
	}
	return metadata.AppendToOutgoingContext(ctx, protocol.SessionTokenMetadataKey, db.sessionToken), nil
}

// Collection returns a handle to a collection in this database. It
// does not verify the collection exists — the same create-on-first-write
// convention engine/collection uses server-side.
func (db *Database) Collection(name string) *Collection {
	return &Collection{db: db, name: name}
}
