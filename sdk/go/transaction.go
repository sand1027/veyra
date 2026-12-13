package veyra

import (
	"context"

	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// Txn is a handle to an in-progress transaction, obtained from
// Database.WithTransaction. Its operations are scoped to a single
// document per call, addressed by "_id" — this mirrors
// internal/protocol's BeginTransaction/Txn* RPCs, which only support
// raw key-value transactions (see docs/IMPLEMENTATION_CHECKLIST.md's
// Milestone 9 notes): internal/engine/transaction (Milestone 8) is
// not wired into engine/collection's filter-matched CRUD, so a
// transaction cannot do a filter-based UpdateMany the way Collection
// can outside a transaction. This is a deliberate, narrower surface
// than docs/API_AND_SDK_SPEC.md §7's abbreviated example (which reuses
// Collection.UpdateOne inside the callback) — that example assumes
// capabilities this phase's server does not yet have.
type Txn struct {
	db *Database
	id string
}

// WithTransaction runs fn inside a new transaction on db, committing
// on success and aborting if fn returns an error. If the commit fails
// with a transaction conflict (concurrent writers raced on the same
// key), WithTransaction retries fn in a brand-new transaction, up to
// maxTransactionAttempts times, matching
// docs/TRANSACTIONS_AND_CONCURRENCY.md's OCC-with-retry model. fn
// should therefore be idempotent and side-effect-free outside of the
// Txn it's given, since it may run more than once.
func (db *Database) WithTransaction(ctx context.Context, fn func(ctx context.Context, txn *Txn) error) error {
	const maxTransactionAttempts = 10

	var lastErr error
	for attempt := 0; attempt < maxTransactionAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		txn, err := db.beginTxn(ctx)
		if err != nil {
			return err
		}
		if err := fn(ctx, txn); err != nil {
			_ = txn.abort(ctx)
			return err
		}
		err = txn.commit(ctx)
		if err == nil {
			return nil
		}
		lastErr = err
		if !IsConflict(err) {
			return err
		}
	}
	return lastErr
}

func (db *Database) beginTxn(ctx context.Context) (*Txn, error) {
	sctx, err := db.withSession(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := db.client.rpc.BeginTransaction(sctx, &veyrapb.BeginTransactionRequest{Database: db.name})
	if err != nil {
		return nil, translateGRPCError(err)
	}
	return &Txn{db: db, id: resp.GetTxnId()}, nil
}

func (t *Txn) commit(ctx context.Context) error {
	sctx, err := t.db.withSession(ctx)
	if err != nil {
		return err
	}
	_, err = t.db.client.rpc.CommitTransaction(sctx, &veyrapb.CommitTransactionRequest{TxnId: t.id})
	return translateGRPCError(err)
}

func (t *Txn) abort(ctx context.Context) error {
	sctx, err := t.db.withSession(ctx)
	if err != nil {
		return err
	}
	_, err = t.db.client.rpc.AbortTransaction(sctx, &veyrapb.AbortTransactionRequest{TxnId: t.id})
	return translateGRPCError(err)
}

// InsertOne inserts doc into collection within the transaction.
func (t *Txn) InsertOne(ctx context.Context, collection string, doc map[string]interface{}) (string, error) {
	sctx, err := t.db.withSession(ctx)
	if err != nil {
		return "", err
	}
	obj, err := protocol.GoMapToObjectProto(doc)
	if err != nil {
		return "", err
	}
	resp, err := t.db.client.rpc.TxnInsertOne(sctx, &veyrapb.TxnInsertOneRequest{
		TxnId: t.id, Collection: collection, Document: obj,
	})
	if err != nil {
		return "", translateGRPCError(err)
	}
	return resp.GetInsertedId(), nil
}

// FindByID reads the document with the given _id as it stood when the
// transaction began (snapshot isolation), returning found=false if no
// such document exists at that snapshot.
func (t *Txn) FindByID(ctx context.Context, collection, id string) (doc map[string]interface{}, found bool, err error) {
	sctx, err := t.db.withSession(ctx)
	if err != nil {
		return nil, false, err
	}
	resp, err := t.db.client.rpc.TxnFindByID(sctx, &veyrapb.TxnFindByIDRequest{
		TxnId: t.id, Collection: collection, Id: id,
	})
	if err != nil {
		return nil, false, translateGRPCError(err)
	}
	if !resp.GetFound() {
		return nil, false, nil
	}
	m, err := protocol.ObjectToGo(resp.GetDocument())
	if err != nil {
		return nil, false, err
	}
	return m, true, nil
}

// UpdateByID applies set/unset to the document with the given _id,
// returning found=false if no such document exists.
func (t *Txn) UpdateByID(ctx context.Context, collection, id string, set Set, unset Unset) (found bool, err error) {
	sctx, err := t.db.withSession(ctx)
	if err != nil {
		return false, err
	}
	setObj, err := protocol.GoMapToObjectProto(map[string]interface{}(set))
	if err != nil {
		return false, err
	}
	resp, err := t.db.client.rpc.TxnUpdateByID(sctx, &veyrapb.TxnUpdateByIDRequest{
		TxnId: t.id, Collection: collection, Id: id, Set: setObj, Unset: []string(unset),
	})
	if err != nil {
		return false, translateGRPCError(err)
	}
	return resp.GetFound(), nil
}

// DeleteByID removes the document with the given _id, returning
// found=false if no such document exists.
func (t *Txn) DeleteByID(ctx context.Context, collection, id string) (found bool, err error) {
	sctx, err := t.db.withSession(ctx)
	if err != nil {
		return false, err
	}
	resp, err := t.db.client.rpc.TxnDeleteByID(sctx, &veyrapb.TxnDeleteByIDRequest{
		TxnId: t.id, Collection: collection, Id: id,
	})
	if err != nil {
		return false, translateGRPCError(err)
	}
	return resp.GetFound(), nil
}
