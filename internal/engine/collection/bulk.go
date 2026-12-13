package collection

import (
	"context"
	"errors"
)

// WriteOpKind identifies which operation a WriteOp represents.
type WriteOpKind int

const (
	OpInsert WriteOpKind = iota
	OpUpdateOne
	OpUpdateMany
	OpDeleteOne
	OpDeleteMany
	OpReplaceOne
)

// WriteOp is one operation in a BulkWrite call. Only the fields
// relevant to Kind are read; e.g. an OpInsert only reads Doc.
type WriteOp struct {
	Kind   WriteOpKind
	Doc    map[string]interface{} // OpInsert, OpReplaceOne (replacement body)
	Filter Filter                 // OpUpdateOne/Many, OpDeleteOne/Many, OpReplaceOne
	Update Update                 // OpUpdateOne/Many
}

// BulkWriteResult aggregates the outcome of every operation in a
// BulkWrite call, by input index.
type BulkWriteResult struct {
	InsertedIDs   map[int]string
	MatchedCount  int
	ModifiedCount int
	DeletedCount  int
	Errors        map[int]error
}

// BulkWrite applies ops in order. If ordered is true, the first
// failing operation stops the batch (subsequent ops are not
// attempted); if false, every operation is attempted regardless of
// earlier failures. This mirrors InsertMany's ordered/unordered
// semantics and docs/TRANSACTIONS_AND_CONCURRENCY.md §2's description
// of BulkWrite as a sequence of independent per-operation writes, not
// one all-or-nothing transaction (multi-document transactions are
// Milestone 8's job).
func (c *Collections) BulkWrite(ctx context.Context, collectionName string, ops []WriteOp, ordered bool) (BulkWriteResult, error) {
	result := BulkWriteResult{
		InsertedIDs: make(map[int]string),
		Errors:      make(map[int]error),
	}

	for i, op := range ops {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		var err error
		switch op.Kind {
		case OpInsert:
			var res InsertOneResult
			res, err = c.InsertOne(ctx, collectionName, op.Doc)
			if err == nil {
				result.InsertedIDs[i] = res.InsertedID
			}
		case OpUpdateOne:
			var res UpdateResult
			res, err = c.UpdateOne(ctx, collectionName, op.Filter, op.Update)
			result.MatchedCount += res.MatchedCount
			result.ModifiedCount += res.ModifiedCount
		case OpUpdateMany:
			var res UpdateResult
			res, err = c.UpdateMany(ctx, collectionName, op.Filter, op.Update)
			result.MatchedCount += res.MatchedCount
			result.ModifiedCount += res.ModifiedCount
		case OpDeleteOne:
			var res DeleteResult
			res, err = c.DeleteOne(ctx, collectionName, op.Filter)
			result.DeletedCount += res.DeletedCount
		case OpDeleteMany:
			var res DeleteResult
			res, err = c.DeleteMany(ctx, collectionName, op.Filter)
			result.DeletedCount += res.DeletedCount
		case OpReplaceOne:
			var res ReplaceOneResult
			res, err = c.ReplaceOne(ctx, collectionName, op.Filter, op.Doc)
			result.MatchedCount += res.MatchedCount
			result.ModifiedCount += res.ReplacedCount
		default:
			err = errUnknownWriteOp
		}

		if err != nil {
			result.Errors[i] = err
			if ordered {
				break
			}
		}
	}

	if len(result.InsertedIDs) == 0 {
		result.InsertedIDs = nil
	}
	if len(result.Errors) == 0 {
		result.Errors = nil
	}
	return result, nil
}

var errUnknownWriteOp = errors.New("collection: unknown WriteOp.Kind")
