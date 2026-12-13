package protocol

import (
	"veyra/internal/engine/wal"
	"veyra/internal/protocol/veyrapb"
)

// WalRecordToProto converts a wal.Record to its wire representation.
// Unlike document conversion, this is a direct field-for-field
// mapping — a WAL record has no document-model validation concerns,
// it's already just bytes.
func WalRecordToProto(rec wal.Record) *veyrapb.WalRecordMsg {
	return &veyrapb.WalRecordMsg{
		Lsn:   rec.LSN,
		Type:  uint32(rec.Type),
		TxnId: rec.TxnID,
		Key:   rec.Key,
		Value: rec.Value,
	}
}

// WalRecordFromProto is WalRecordToProto's inverse.
func WalRecordFromProto(m *veyrapb.WalRecordMsg) wal.Record {
	return wal.Record{
		LSN:   m.GetLsn(),
		Type:  wal.RecordType(m.GetType()),
		TxnID: m.GetTxnId(),
		Key:   m.GetKey(),
		Value: m.GetValue(),
	}
}
