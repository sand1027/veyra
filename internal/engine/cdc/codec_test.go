package cdc

import (
	"testing"

	"veyra/internal/engine/document"
)

func mustDoc(t *testing.T, fields ...document.Field) document.Document {
	t.Helper()
	obj, err := document.NewObject(fields...)
	if err != nil {
		t.Fatalf("NewObject() error: %v", err)
	}
	d, err := document.FromObject(obj)
	if err != nil {
		t.Fatalf("FromObject() error: %v", err)
	}
	return d
}

func TestCodec_RoundTripsInsertEvent(t *testing.T) {
	after := mustDoc(t, document.Field{Key: "_id", Value: document.String("doc1")}, document.Field{Key: "name", Value: document.String("Alex")})
	evt := Event{
		Collection:      "users",
		Op:              OpInsert,
		DocumentID:      "doc1",
		After:           &after,
		CommitTimestamp: CommitTimestamp{Physical: 1732999999123, Logical: 4},
		TxnID:           7,
	}

	payload, err := encode(evt)
	if err != nil {
		t.Fatalf("encode() error: %v", err)
	}
	got, err := decode(42, payload)
	if err != nil {
		t.Fatalf("decode() error: %v", err)
	}

	if got.Seq != 42 {
		t.Errorf("Seq = %d, want 42 (supplied by caller, not the payload)", got.Seq)
	}
	if got.Collection != evt.Collection || got.Op != evt.Op || got.DocumentID != evt.DocumentID {
		t.Errorf("got = %+v, want matching Collection/Op/DocumentID with %+v", got, evt)
	}
	if got.Before != nil {
		t.Errorf("Before = %+v, want nil for an insert event", got.Before)
	}
	if got.After == nil || !got.After.Equal(after) {
		t.Errorf("After = %+v, want %+v", got.After, after)
	}
	if got.CommitTimestamp != evt.CommitTimestamp {
		t.Errorf("CommitTimestamp = %+v, want %+v", got.CommitTimestamp, evt.CommitTimestamp)
	}
	if got.TxnID != evt.TxnID {
		t.Errorf("TxnID = %d, want %d", got.TxnID, evt.TxnID)
	}
}

func TestCodec_RoundTripsUpdateEvent_BothImagesPresent(t *testing.T) {
	before := mustDoc(t, document.Field{Key: "_id", Value: document.String("doc1")}, document.Field{Key: "balance", Value: document.Int64(100)})
	after := mustDoc(t, document.Field{Key: "_id", Value: document.String("doc1")}, document.Field{Key: "balance", Value: document.Int64(90)})
	evt := Event{Collection: "accounts", Op: OpUpdate, DocumentID: "doc1", Before: &before, After: &after}

	payload, err := encode(evt)
	if err != nil {
		t.Fatalf("encode() error: %v", err)
	}
	got, err := decode(1, payload)
	if err != nil {
		t.Fatalf("decode() error: %v", err)
	}
	if got.Before == nil || !got.Before.Equal(before) {
		t.Errorf("Before = %+v, want %+v", got.Before, before)
	}
	if got.After == nil || !got.After.Equal(after) {
		t.Errorf("After = %+v, want %+v", got.After, after)
	}
}

func TestCodec_RoundTripsDeleteEvent_NoAfterImage(t *testing.T) {
	before := mustDoc(t, document.Field{Key: "_id", Value: document.String("doc1")})
	evt := Event{Collection: "users", Op: OpDelete, DocumentID: "doc1", Before: &before}

	payload, err := encode(evt)
	if err != nil {
		t.Fatalf("encode() error: %v", err)
	}
	got, err := decode(1, payload)
	if err != nil {
		t.Fatalf("decode() error: %v", err)
	}
	if got.After != nil {
		t.Errorf("After = %+v, want nil for a delete event", got.After)
	}
	if got.Before == nil || !got.Before.Equal(before) {
		t.Errorf("Before = %+v, want %+v", got.Before, before)
	}
}

func TestCodec_RejectsTruncatedPayload(t *testing.T) {
	after := mustDoc(t, document.Field{Key: "_id", Value: document.String("doc1")})
	evt := Event{Collection: "users", Op: OpInsert, DocumentID: "doc1", After: &after}
	payload, err := encode(evt)
	if err != nil {
		t.Fatalf("encode() error: %v", err)
	}
	if _, err := decode(1, payload[:len(payload)-3]); err == nil {
		t.Fatal("decode() on truncated payload: want error, got nil")
	}
}
