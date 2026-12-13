package collection

import (
	"context"
	"fmt"

	"veyra/internal/engine/cdc"
	"veyra/internal/engine/document"
	"veyra/internal/engine/indexing"
	"veyra/internal/engine/wal"
)

// writeWithChangeEvent atomically commits dataOp (the document's own
// Put/Delete) together with a durable change-log entry for evt, in
// one storage.WriteTxnFunc call — docs/CDC_AND_REPLICATION.md §3's "a
// change event exists if and only if its mutation committed"
// guarantee, enforced at the WAL level rather than by sequencing two
// separate writes and hoping nothing crashes in between (the same
// approach Milestone 8's transaction commit uses for its own
// multi-key atomicity). Once committed, evt is also published live to
// any current CDC().Subscribe/Follow callers — see cdc.Broadcaster's
// doc comment for why that's a best-effort fast path on top of the
// durable guarantee this method itself provides, not a second source
// of truth.
//
// evt.Seq is set here (overwriting whatever it was) to the seq this
// write actually landed at — the WAL begin-record's own LSN, not
// storage's own internal MVCC commit seq for the data key (which is a
// few LSNs later, the shared commit record for the mutation+event
// pair together) — see cdc.PreparedEvent.Op's doc comment for why
// that distinction exists and why it doesn't matter for anything a
// CDC consumer does (seq only needs to be unique and monotonic, which
// the begin-record's LSN is, exactly like every other LSN).
func (c *Collections) writeWithChangeEvent(ctx context.Context, dataOp wal.TxnOp, evt cdc.Event) error {
	prepared, err := cdc.Prepare(evt)
	if err != nil {
		return fmt.Errorf("collection: building change event: %w", err)
	}
	var seq uint64
	if _, err := c.store.WriteTxnFunc(ctx, func(beginSeq uint64) []wal.TxnOp {
		seq = beginSeq
		return []wal.TxnOp{dataOp, prepared.Op(beginSeq)}
	}); err != nil {
		return err
	}
	evt.Seq = seq
	c.broadcaster.Publish(evt)
	return nil
}

// InsertOneResult is returned by InsertOne.
type InsertOneResult struct {
	InsertedID string
}

// InsertOne inserts doc into collectionName, assigning a new document
// ID (document.NewID) if doc has no "_id" field. The collection is
// implicitly created if it does not already exist (see
// ensureCollectionExists). Returns ErrDuplicateKey if doc's _id already
// exists in the collection.
func (c *Collections) InsertOne(ctx context.Context, collectionName string, doc map[string]interface{}) (InsertOneResult, error) {
	if err := ValidateName(collectionName); err != nil {
		return InsertOneResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return InsertOneResult{}, err
	}

	if _, hasID := doc["_id"]; !hasID {
		doc = withGeneratedID(doc)
	}

	val, err := document.FromGo(doc)
	if err != nil {
		return InsertOneResult{}, fmt.Errorf("collection: invalid document: %w", err)
	}
	obj, ok := val.AsObject()
	if !ok {
		return InsertOneResult{}, fmt.Errorf("collection: document must be an object")
	}
	d, err := document.FromObject(obj)
	if err != nil {
		return InsertOneResult{}, fmt.Errorf("collection: invalid document: %w", err)
	}

	if err := c.ensureCollectionExists(ctx, collectionName); err != nil {
		return InsertOneResult{}, err
	}

	key := dataKey(collectionName, d.ID())
	if _, found, err := c.store.Get(ctx, key); err != nil {
		return InsertOneResult{}, err
	} else if found {
		return InsertOneResult{}, fmt.Errorf("%w: %q", ErrDuplicateKey, d.ID())
	}

	// Index maintenance happens *before* the document's own data key is
	// written, so a unique-index violation (detected inside
	// MaintainOnWrite) prevents the insert from taking effect at all —
	// there is no transaction manager yet (Milestone 8) to make this a
	// single atomic commit, so the ordering itself is what keeps a
	// rejected insert from leaving a visible, inconsistent document
	// behind. The remaining, documented gap is a process crash exactly
	// between this call succeeding and the Put below — see
	// indexing.MaintainOnWrite's doc comment.
	if err := indexing.MaintainOnWrite(ctx, c.store, collectionName, nil, &d); err != nil {
		return InsertOneResult{}, err
	}

	encoded, err := document.MarshalDocument(d)
	if err != nil {
		return InsertOneResult{}, fmt.Errorf("collection: encoding document: %w", err)
	}
	evt := cdc.Event{Collection: collectionName, Op: cdc.OpInsert, DocumentID: d.ID(), After: &d, CommitTimestamp: cdc.Now()}
	if err := c.writeWithChangeEvent(ctx, wal.TxnOp{Type: wal.RecordPut, Key: key, Value: encoded}, evt); err != nil {
		return InsertOneResult{}, err
	}
	return InsertOneResult{InsertedID: d.ID()}, nil
}

func withGeneratedID(doc map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(doc)+1)
	for k, v := range doc {
		out[k] = v
	}
	out["_id"] = document.NewID().String()
	return out
}

// InsertManyResult is returned by InsertMany.
type InsertManyResult struct {
	InsertedIDs []string      // IDs of documents inserted successfully, in input order
	Errors      map[int]error // input index -> error, for documents that failed
}

// InsertMany inserts docs one at a time. If ordered is true, insertion
// stops at the first error (documents after it are not attempted). If
// false, every document is attempted regardless of earlier failures —
// matching the ordered/unordered bulk write semantics described in
// docs/TRANSACTIONS_AND_CONCURRENCY.md §2.
func (c *Collections) InsertMany(ctx context.Context, collectionName string, docs []map[string]interface{}, ordered bool) (InsertManyResult, error) {
	result := InsertManyResult{Errors: make(map[int]error)}
	for i, doc := range docs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		res, err := c.InsertOne(ctx, collectionName, doc)
		if err != nil {
			result.Errors[i] = err
			if ordered {
				break
			}
			continue
		}
		result.InsertedIDs = append(result.InsertedIDs, res.InsertedID)
	}
	if len(result.Errors) == 0 {
		result.Errors = nil
	}
	return result, nil
}

// Find returns every document in collectionName matching filter (a
// full collection scan — see docs/QUERY_ENGINE_DESIGN.md §8 on
// collection scan as the fallback/default access path before
// Milestone 6 adds indexes). Results are returned fully materialized;
// a real streaming cursor arrives with Milestone 9's wire protocol.
func (c *Collections) Find(ctx context.Context, collectionName string, filter Filter) ([]document.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	docs, err := c.scanDocuments(ctx, collectionName)
	if err != nil {
		return nil, err
	}
	var results []document.Document
	for _, d := range docs {
		ok, err := Matches(d, filter)
		if err != nil {
			return nil, err
		}
		if ok {
			results = append(results, d)
		}
	}
	return results, nil
}

// FindOne returns the first document matching filter, or found=false
// if none does. "First" has no defined order without a sort
// specification (Milestone 5); callers needing a specific order must
// wait for that.
func (c *Collections) FindOne(ctx context.Context, collectionName string, filter Filter) (document.Document, bool, error) {
	results, err := c.Find(ctx, collectionName, filter)
	if err != nil {
		return document.Document{}, false, err
	}
	if len(results) == 0 {
		return document.Document{}, false, nil
	}
	return results[0], true, nil
}

// UpdateResult is returned by UpdateOne/UpdateMany.
type UpdateResult struct {
	MatchedCount  int
	ModifiedCount int
}

// UpdateOne applies upd to the first document matching filter.
func (c *Collections) UpdateOne(ctx context.Context, collectionName string, filter Filter, upd Update) (UpdateResult, error) {
	return c.update(ctx, collectionName, filter, upd, false)
}

// UpdateMany applies upd to every document matching filter.
func (c *Collections) UpdateMany(ctx context.Context, collectionName string, filter Filter, upd Update) (UpdateResult, error) {
	return c.update(ctx, collectionName, filter, upd, true)
}

func (c *Collections) update(ctx context.Context, collectionName string, filter Filter, upd Update, many bool) (UpdateResult, error) {
	if err := ctx.Err(); err != nil {
		return UpdateResult{}, err
	}
	docs, err := c.scanDocuments(ctx, collectionName)
	if err != nil {
		return UpdateResult{}, err
	}

	var result UpdateResult
	for _, d := range docs {
		ok, err := Matches(d, filter)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		result.MatchedCount++

		updated, err := Apply(d, upd)
		if err != nil {
			return result, err
		}
		if err := indexing.MaintainOnWrite(ctx, c.store, collectionName, &d, &updated); err != nil {
			return result, err
		}
		encoded, err := document.MarshalDocument(updated)
		if err != nil {
			return result, fmt.Errorf("collection: encoding updated document: %w", err)
		}
		evt := cdc.Event{Collection: collectionName, Op: cdc.OpUpdate, DocumentID: updated.ID(), Before: &d, After: &updated, CommitTimestamp: cdc.Now()}
		if err := c.writeWithChangeEvent(ctx, wal.TxnOp{Type: wal.RecordPut, Key: dataKey(collectionName, updated.ID()), Value: encoded}, evt); err != nil {
			return result, err
		}
		result.ModifiedCount++

		if !many {
			break
		}
	}
	return result, nil
}

// DeleteResult is returned by DeleteOne/DeleteMany.
type DeleteResult struct {
	DeletedCount int
}

// DeleteOne deletes the first document matching filter.
func (c *Collections) DeleteOne(ctx context.Context, collectionName string, filter Filter) (DeleteResult, error) {
	return c.deleteDocs(ctx, collectionName, filter, false)
}

// DeleteMany deletes every document matching filter.
func (c *Collections) DeleteMany(ctx context.Context, collectionName string, filter Filter) (DeleteResult, error) {
	return c.deleteDocs(ctx, collectionName, filter, true)
}

func (c *Collections) deleteDocs(ctx context.Context, collectionName string, filter Filter, many bool) (DeleteResult, error) {
	if err := ctx.Err(); err != nil {
		return DeleteResult{}, err
	}
	docs, err := c.scanDocuments(ctx, collectionName)
	if err != nil {
		return DeleteResult{}, err
	}

	var result DeleteResult
	for _, d := range docs {
		ok, err := Matches(d, filter)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		if err := indexing.MaintainOnWrite(ctx, c.store, collectionName, &d, nil); err != nil {
			return result, err
		}
		evt := cdc.Event{Collection: collectionName, Op: cdc.OpDelete, DocumentID: d.ID(), Before: &d, CommitTimestamp: cdc.Now()}
		if err := c.writeWithChangeEvent(ctx, wal.TxnOp{Type: wal.RecordDelete, Key: dataKey(collectionName, d.ID())}, evt); err != nil {
			return result, err
		}
		result.DeletedCount++
		if !many {
			break
		}
	}
	return result, nil
}

// ReplaceOneResult is returned by ReplaceOne.
type ReplaceOneResult struct {
	MatchedCount  int
	ReplacedCount int
}

// ReplaceOne replaces the entire body of the first document matching
// filter with replacement, preserving the original document's _id
// (any "_id" present in replacement is ignored, matching the
// "identity is immutable after insert" rule in this implementation).
func (c *Collections) ReplaceOne(ctx context.Context, collectionName string, filter Filter, replacement map[string]interface{}) (ReplaceOneResult, error) {
	if err := ctx.Err(); err != nil {
		return ReplaceOneResult{}, err
	}
	doc, found, err := c.FindOne(ctx, collectionName, filter)
	if err != nil {
		return ReplaceOneResult{}, err
	}
	if !found {
		return ReplaceOneResult{}, nil
	}

	withID := make(map[string]interface{}, len(replacement)+1)
	for k, v := range replacement {
		if k == "_id" {
			continue
		}
		withID[k] = v
	}
	withID["_id"] = doc.ID()

	val, err := document.FromGo(withID)
	if err != nil {
		return ReplaceOneResult{MatchedCount: 1}, fmt.Errorf("collection: invalid replacement document: %w", err)
	}
	obj, _ := val.AsObject()
	newDoc, err := document.FromObject(obj)
	if err != nil {
		return ReplaceOneResult{MatchedCount: 1}, fmt.Errorf("collection: invalid replacement document: %w", err)
	}

	if err := indexing.MaintainOnWrite(ctx, c.store, collectionName, &doc, &newDoc); err != nil {
		return ReplaceOneResult{MatchedCount: 1}, err
	}

	encoded, err := document.MarshalDocument(newDoc)
	if err != nil {
		return ReplaceOneResult{MatchedCount: 1}, fmt.Errorf("collection: encoding replacement document: %w", err)
	}
	// ReplaceOne is published as an "update" event: docs/CDC_AND_REPLICATION.md's
	// Op values are insert/update/delete, and a full-document replace
	// (same _id, entirely new body) is exactly an update with both a
	// before- and after-image present, not a distinct fourth kind of
	// event a consumer would need to handle differently.
	evt := cdc.Event{Collection: collectionName, Op: cdc.OpUpdate, DocumentID: newDoc.ID(), Before: &doc, After: &newDoc, CommitTimestamp: cdc.Now()}
	if err := c.writeWithChangeEvent(ctx, wal.TxnOp{Type: wal.RecordPut, Key: dataKey(collectionName, newDoc.ID()), Value: encoded}, evt); err != nil {
		return ReplaceOneResult{MatchedCount: 1}, err
	}
	return ReplaceOneResult{MatchedCount: 1, ReplacedCount: 1}, nil
}
