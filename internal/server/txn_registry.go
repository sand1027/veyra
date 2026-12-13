package server

import (
	"encoding/binary"
	"fmt"
	"sync"

	"veyra/internal/auth"
	"veyra/internal/engine/document"
	"veyra/internal/engine/transaction"
)

// activeTxn pairs a transaction.Transaction with the database it
// belongs to, so a TxnInsertOne/FindByID/UpdateByID/DeleteByID call
// can be checked against the caller's own session database (a
// transaction started against "app" cannot be driven by a session
// authenticated against "other").
type activeTxn struct {
	txn      *transaction.Transaction
	database string
}

// TransactionRegistry tracks in-flight transactions by an opaque ID
// handed back to the client from BeginTransaction, per
// docs/API_AND_SDK_SPEC.md §1's BeginTransaction/CommitTransaction/
// AbortTransaction RPCs. Entries are removed on Commit or Abort.
type TransactionRegistry struct {
	mu   sync.Mutex
	txns map[string]*activeTxn
}

// NewTransactionRegistry creates an empty TransactionRegistry.
func NewTransactionRegistry() *TransactionRegistry {
	return &TransactionRegistry{txns: make(map[string]*activeTxn)}
}

// Register assigns a new opaque ID to txn and tracks it.
func (r *TransactionRegistry) Register(txn *transaction.Transaction, database string) (string, error) {
	id, err := auth.RandomToken()
	if err != nil {
		return "", fmt.Errorf("server: generating transaction id: %w", err)
	}
	r.mu.Lock()
	r.txns[id] = &activeTxn{txn: txn, database: database}
	r.mu.Unlock()
	return id, nil
}

// Get returns the active transaction for id, if any.
func (r *TransactionRegistry) Get(id string) (*activeTxn, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.txns[id]
	return t, ok
}

// Remove stops tracking id (called after Commit/Abort, successful or not).
func (r *TransactionRegistry) Remove(id string) {
	r.mu.Lock()
	delete(r.txns, id)
	r.mu.Unlock()
}

// Count returns how many transactions are currently tracked (tests,
// future connection/resource metrics).
func (r *TransactionRegistry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.txns)
}

// collectionDataKey mirrors engine/collection's unexported key.go
// encoding exactly (varint(len(name)) | name | id) — duplicated here
// rather than imported, the same sibling-package trade-off already
// used by engine/indexing for the same reason: the raw transaction
// RPCs operate below engine/collection's CRUD layer (no index
// maintenance, see docs/IMPLEMENTATION_CHECKLIST.md's Milestone 9
// notes) but still need to address the exact same storage keys
// engine/collection's own InsertOne/Find/etc. use for the same
// document, so a transactional write and a later non-transactional
// read agree on where the data lives.
func collectionDataKey(collectionName, id string) []byte {
	key := binary.AppendUvarint(nil, uint64(len(collectionName)))
	key = append(key, collectionName...)
	return append(key, id...)
}

// decodeTxnDocument decodes a stored document value back into a
// document.Document, for TxnFindByID.
func decodeTxnDocument(raw []byte) (document.Document, error) {
	return document.UnmarshalDocument(raw)
}
