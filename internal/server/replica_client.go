package server

import (
	"context"

	"veyra/internal/engine/replication"
	"veyra/internal/engine/storage"
	"veyra/internal/engine/wal"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// RunReplica drives one replica connection to a primary over an
// already-dialed, already-authenticated gRPC client (the caller
// attaches the same session-token metadata the data plane uses —
// see protocol.SessionTokenMetadataKey — before calling this; a
// Replicate call with no/invalid session is rejected exactly like any
// other RPC on this server, per GRPCReplicationServer.Replicate).
//
// It sends replicaStore's own current position as the initial
// ReplicaPosition (registration/initial-sync and reconnect are both
// just this, starting from 0 or from wherever replicaStore previously
// got to — storage.CurrentSeq() IS the durable resume position, see
// Storage.ApplyReplicatedRecord's doc comment), applies every WAL
// record the primary streams back via replication.ApplyFromPrimary,
// and periodically acknowledges its new position. It returns when ctx
// is canceled, the stream ends, or applying a record fails — including
// wal.ErrResyncRequired if the primary reports the requested position
// has been pruned (docs/CDC_AND_REPLICATION.md §9.2), which the caller
// must handle by falling back to a full resync (not implemented here:
// no WAL GC exists yet to ever produce this in practice — see
// wal.ErrResyncRequired's own doc comment).
func RunReplica(ctx context.Context, client veyrapb.VeyraReplicationClient, database string, replicaStore *storage.Storage) error {
	stream, err := client.Replicate(ctx)
	if err != nil {
		return err
	}

	if err := stream.Send(&veyrapb.ReplicaPosition{Database: database, LastAppliedLsn: replicaStore.CurrentSeq()}); err != nil {
		return err
	}

	recv := func() ([]wal.Record, error) {
		for {
			msg, err := stream.Recv()
			if err != nil {
				return nil, err
			}
			switch p := msg.GetPayload().(type) {
			case *veyrapb.ReplicationMessage_Record:
				return []wal.Record{protocol.WalRecordFromProto(p.Record)}, nil
			case *veyrapb.ReplicationMessage_ResyncRequired:
				return nil, wal.ErrResyncRequired
			default:
				// A health heartbeat, or an unknown future payload
				// type: purely informational, keep waiting for an
				// actual record.
				continue
			}
		}
	}
	ack := func(lastAppliedLSN uint64) error {
		return stream.Send(&veyrapb.ReplicaPosition{Database: database, LastAppliedLsn: lastAppliedLSN})
	}

	return replication.ApplyFromPrimary(ctx, replicaStore, recv, ack)
}
