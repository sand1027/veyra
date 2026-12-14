// Operational wiring to actually run veyra-server as a replica of
// another instance from the command line (VEYRA_REPLICA_OF_ADDR and
// friends, internal/config) — the piece that was missing before: the
// replication protocol itself (GRPCReplicationServer on the primary
// side, RunReplica on the replica side, replica_client.go) already
// existed and was already tested, but nothing ever called RunReplica
// outside of a Go test.
package server

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"veyra/internal/config"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// replicaReconnectDelay bounds how long runReplicaOf waits before
// retrying after the connection to the primary drops or the initial
// dial/authenticate fails — a replica is expected to reconnect and
// catch back up on its own after a transient primary restart or
// network blip, not require an operator to restart the replica
// process.
const replicaReconnectDelay = 2 * time.Second

// runReplicaOf drives this instance's replica connection to
// cfg.ReplicaOfAddr for as long as ctx is not canceled, reconnecting
// (dial, re-authenticate, call RunReplica again) after any error other
// than ctx cancellation. It never returns an error itself — a broken
// or not-yet-reachable primary is logged and retried, not treated as
// fatal to the rest of this process, which may have its own primary-
// side responsibilities (serving its own replicas, ordinary client
// traffic) that must keep working regardless of this instance's own
// upstream replication state.
//
// The dial to the primary is always plaintext (grpc.WithTransportCredentials
// (insecure.NewCredentials())) in this version — connecting to a
// TLS-enabled primary is not yet supported here; this instance's own
// cfg.TLSEnabled() describes how its OWN listeners are secured, not
// how it reaches someone else's.
func runReplicaOf(ctx context.Context, cfg config.Config, dbs *DatabaseSet, logger *slog.Logger) {
	logger = logger.With("component", "replica-of", "primary_addr", cfg.ReplicaOfAddr, "database", cfg.ReplicaOfDatabase)

	for {
		if ctx.Err() != nil {
			return
		}
		if err := replicaOfOnce(ctx, cfg, dbs, logger); err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Warn("replica connection to primary failed, retrying", "error", err, "retry_in", replicaReconnectDelay)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(replicaReconnectDelay):
		}
	}
}

// replicaOfOnce performs one dial-authenticate-replicate attempt,
// returning when it fails or when ctx is canceled.
func replicaOfOnce(ctx context.Context, cfg config.Config, dbs *DatabaseSet, logger *slog.Logger) error {
	localDB, err := dbs.Get(ctx, cfg.ReplicaOfDatabase)
	if err != nil {
		return fmt.Errorf("opening local database %q: %w", cfg.ReplicaOfDatabase, err)
	}

	conn, err := grpc.NewClient(cfg.ReplicaOfAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("dialing primary %s: %w", cfg.ReplicaOfAddr, err)
	}
	defer conn.Close()

	dataClient := veyrapb.NewVeyraDataClient(conn)
	authResp, err := dataClient.Authenticate(ctx, &veyrapb.AuthenticateRequest{
		Database: cfg.ReplicaOfDatabase,
		Username: cfg.ReplicaOfUsername,
		Password: cfg.ReplicaOfPassword,
	})
	if err != nil {
		return fmt.Errorf("authenticating against primary: %w", err)
	}

	authCtx := metadata.AppendToOutgoingContext(ctx, protocol.SessionTokenMetadataKey, authResp.GetSessionToken())
	replClient := veyrapb.NewVeyraReplicationClient(conn)

	logger.Info("connected to primary, starting replication")
	err = RunReplica(authCtx, replClient, cfg.ReplicaOfDatabase, localDB.Store)
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("replicating from primary: %w", err)
	}
	return nil
}
