package veyra

import (
	"context"

	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// Collection is a handle to one collection within a Database.
type Collection struct {
	db   *Database
	name string
}

// findOptions is built up by FindOption values passed to Find.
type findOptions struct {
	sort       []SortKey
	limit      *int
	skip       *int
	projection *veyrapb.ProjectionSpec
	resumeID   string
}

// FindOption configures a Find call.
type FindOption func(*findOptions)

// WithSort orders results by the given keys, most significant first.
func WithSort(keys ...SortKey) FindOption {
	return func(o *findOptions) { o.sort = keys }
}

// WithLimit caps the number of documents Find returns.
func WithLimit(n int) FindOption {
	return func(o *findOptions) { o.limit = &n }
}

// WithSkip skips the first n matching documents (positional offset;
// for stable pagination across concurrent writes prefer WithResumeAfter).
func WithSkip(n int) FindOption {
	return func(o *findOptions) { o.skip = &n }
}

// WithProjection includes (include=true) or excludes (include=false)
// the given fields from returned documents. "_id" is always included.
func WithProjection(include bool, fields ...string) FindOption {
	return func(o *findOptions) {
		o.projection = &veyrapb.ProjectionSpec{Include: include, Fields: fields}
	}
}

// WithResumeAfter resumes a scan after the document with this _id,
// for cursor-based pagination that is stable across inserts.
func WithResumeAfter(id string) FindOption {
	return func(o *findOptions) { o.resumeID = id }
}

func buildQuerySpec(filter Filter, opts []FindOption) (*veyrapb.QuerySpec, error) {
	o := &findOptions{}
	for _, opt := range opts {
		opt(o)
	}
	filterObj, err := protocol.GoMapToObjectProto(map[string]interface{}(filter))
	if err != nil {
		return nil, err
	}
	spec := &veyrapb.QuerySpec{Filter: filterObj, ResumeAfterId: o.resumeID, Projection: o.projection}
	for _, k := range o.sort {
		spec.Sort = append(spec.Sort, &veyrapb.SortKeySpec{Field: k.Field, Descending: k.Descending})
	}
	if o.limit != nil {
		limit := int32(*o.limit)
		spec.Limit = &limit
	}
	if o.skip != nil {
		skip := int32(*o.skip)
		spec.Skip = &skip
	}
	return spec, nil
}

// InsertOne inserts doc, assigning it a generated "_id" if it has
// none, and returns the inserted document's id.
func (c *Collection) InsertOne(ctx context.Context, doc map[string]interface{}) (string, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return "", err
	}
	obj, err := protocol.GoMapToObjectProto(doc)
	if err != nil {
		return "", err
	}
	resp, err := c.db.client.rpc.InsertOne(sctx, &veyrapb.InsertOneRequest{
		Database: c.db.name, Collection: c.name, Document: obj,
	})
	if err != nil {
		return "", translateGRPCError(err)
	}
	return resp.GetInsertedId(), nil
}

// InsertManyResult reports the outcome of InsertMany, including
// per-index errors for a partially-failed unordered insert.
type InsertManyResult struct {
	InsertedIDs []string
	Errors      map[int]string
}

// InsertMany inserts docs. If ordered is true, insertion stops at the
// first failure; if false, every document is attempted and failures
// are reported per-index in the result.
func (c *Collection) InsertMany(ctx context.Context, docs []map[string]interface{}, ordered bool) (InsertManyResult, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return InsertManyResult{}, err
	}
	objs := make([]*veyrapb.DocumentObject, len(docs))
	for i, d := range docs {
		obj, err := protocol.GoMapToObjectProto(d)
		if err != nil {
			return InsertManyResult{}, err
		}
		objs[i] = obj
	}
	resp, err := c.db.client.rpc.InsertMany(sctx, &veyrapb.InsertManyRequest{
		Database: c.db.name, Collection: c.name, Documents: objs, Ordered: ordered,
	})
	if err != nil {
		return InsertManyResult{}, translateGRPCError(err)
	}
	result := InsertManyResult{InsertedIDs: resp.GetInsertedIds()}
	if errs := resp.GetErrors(); len(errs) > 0 {
		result.Errors = make(map[int]string, len(errs))
		for idx, msg := range errs {
			result.Errors[int(idx)] = msg
		}
	}
	return result, nil
}

// Find runs filter against the collection and returns a Cursor over
// matching documents.
func (c *Collection) Find(ctx context.Context, filter Filter, opts ...FindOption) (*Cursor, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return nil, err
	}
	spec, err := buildQuerySpec(filter, opts)
	if err != nil {
		return nil, err
	}
	stream, err := c.db.client.rpc.Find(sctx, &veyrapb.FindRequest{
		Database: c.db.name, Collection: c.name, Query: spec,
	})
	if err != nil {
		return nil, translateGRPCError(err)
	}
	return newCursor(stream), nil
}

// FindOne returns the first document matching filter, or
// (nil, nil) if none matches.
func (c *Collection) FindOne(ctx context.Context, filter Filter, opts ...FindOption) (map[string]interface{}, error) {
	cur, err := c.Find(ctx, filter, append(opts, WithLimit(1))...)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	if !cur.Next(ctx) {
		return nil, cur.Err()
	}
	var out map[string]interface{}
	if err := cur.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateResult reports how many documents an update matched/modified.
type UpdateResult struct {
	MatchedCount  int
	ModifiedCount int
}

func (c *Collection) update(ctx context.Context, filter Filter, set Set, unset Unset, many bool) (UpdateResult, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return UpdateResult{}, err
	}
	filterObj, err := protocol.GoMapToObjectProto(map[string]interface{}(filter))
	if err != nil {
		return UpdateResult{}, err
	}
	setObj, err := protocol.GoMapToObjectProto(map[string]interface{}(set))
	if err != nil {
		return UpdateResult{}, err
	}
	req := &veyrapb.UpdateRequest{
		Database: c.db.name, Collection: c.name,
		Filter: filterObj, Set: setObj, Unset: []string(unset), Many: many,
	}
	var resp *veyrapb.UpdateResponse
	if many {
		resp, err = c.db.client.rpc.UpdateMany(sctx, req)
	} else {
		resp, err = c.db.client.rpc.UpdateOne(sctx, req)
	}
	if err != nil {
		return UpdateResult{}, translateGRPCError(err)
	}
	return UpdateResult{MatchedCount: int(resp.GetMatchedCount()), ModifiedCount: int(resp.GetModifiedCount())}, nil
}

// UpdateOne applies set/unset to the first document matching filter.
func (c *Collection) UpdateOne(ctx context.Context, filter Filter, set Set, unset ...Unset) (UpdateResult, error) {
	return c.update(ctx, filter, set, flattenUnset(unset), false)
}

// UpdateMany applies set/unset to every document matching filter.
func (c *Collection) UpdateMany(ctx context.Context, filter Filter, set Set, unset ...Unset) (UpdateResult, error) {
	return c.update(ctx, filter, set, flattenUnset(unset), true)
}

func flattenUnset(unset []Unset) Unset {
	var out Unset
	for _, u := range unset {
		out = append(out, u...)
	}
	return out
}

// DeleteResult reports how many documents a delete removed.
type DeleteResult struct {
	DeletedCount int
}

func (c *Collection) delete(ctx context.Context, filter Filter, many bool) (DeleteResult, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return DeleteResult{}, err
	}
	filterObj, err := protocol.GoMapToObjectProto(map[string]interface{}(filter))
	if err != nil {
		return DeleteResult{}, err
	}
	req := &veyrapb.DeleteRequest{Database: c.db.name, Collection: c.name, Filter: filterObj, Many: many}
	var resp *veyrapb.DeleteResponse
	if many {
		resp, err = c.db.client.rpc.DeleteMany(sctx, req)
	} else {
		resp, err = c.db.client.rpc.DeleteOne(sctx, req)
	}
	if err != nil {
		return DeleteResult{}, translateGRPCError(err)
	}
	return DeleteResult{DeletedCount: int(resp.GetDeletedCount())}, nil
}

// DeleteOne removes the first document matching filter.
func (c *Collection) DeleteOne(ctx context.Context, filter Filter) (DeleteResult, error) {
	return c.delete(ctx, filter, false)
}

// DeleteMany removes every document matching filter.
func (c *Collection) DeleteMany(ctx context.Context, filter Filter) (DeleteResult, error) {
	return c.delete(ctx, filter, true)
}

// ReplaceResult reports the outcome of ReplaceOne.
type ReplaceResult struct {
	MatchedCount  int
	ReplacedCount int
}

// ReplaceOne replaces the first document matching filter with
// replacement, preserving its original "_id" (any "_id" in
// replacement is ignored).
func (c *Collection) ReplaceOne(ctx context.Context, filter Filter, replacement map[string]interface{}) (ReplaceResult, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return ReplaceResult{}, err
	}
	filterObj, err := protocol.GoMapToObjectProto(map[string]interface{}(filter))
	if err != nil {
		return ReplaceResult{}, err
	}
	replObj, err := protocol.GoMapToObjectProto(replacement)
	if err != nil {
		return ReplaceResult{}, err
	}
	resp, err := c.db.client.rpc.ReplaceOne(sctx, &veyrapb.ReplaceOneRequest{
		Database: c.db.name, Collection: c.name, Filter: filterObj, Replacement: replObj,
	})
	if err != nil {
		return ReplaceResult{}, translateGRPCError(err)
	}
	return ReplaceResult{MatchedCount: int(resp.GetMatchedCount()), ReplacedCount: int(resp.GetReplacedCount())}, nil
}

// Indexes returns a handle for managing this collection's indexes.
func (c *Collection) Indexes() *IndexView { return &IndexView{collection: c} }

// Aggregate runs pipeline against the collection and returns a Cursor
// over the resulting documents.
func (c *Collection) Aggregate(ctx context.Context, pipeline Pipeline) (*Cursor, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return nil, err
	}
	stages := make([]*veyrapb.DocumentObject, len(pipeline))
	for i, stage := range pipeline {
		obj, err := protocol.GoMapToObjectProto(map[string]interface{}(stage))
		if err != nil {
			return nil, err
		}
		stages[i] = obj
	}
	stream, err := c.db.client.rpc.Aggregate(sctx, &veyrapb.AggregateRequest{
		Database: c.db.name, Collection: c.name, Pipeline: stages,
	})
	if err != nil {
		return nil, translateGRPCError(err)
	}
	return newCursor(stream), nil
}

// ExplainResult describes the physical plan Explain reports.
type ExplainResult struct {
	AccessPath        string
	FilterDescription string
	DocumentsExamined int
	DocumentsReturned int
	DurationMicros    int64
}

// Explain reports the access path Find would use for filter/opts,
// optionally running the query (analyze=true) to report actual
// document counts and duration rather than estimates.
func (c *Collection) Explain(ctx context.Context, filter Filter, analyze bool, opts ...FindOption) (ExplainResult, error) {
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return ExplainResult{}, err
	}
	spec, err := buildQuerySpec(filter, opts)
	if err != nil {
		return ExplainResult{}, err
	}
	resp, err := c.db.client.rpc.Explain(sctx, &veyrapb.ExplainRequest{
		Database: c.db.name, Collection: c.name, Query: spec, Analyze: analyze,
	})
	if err != nil {
		return ExplainResult{}, translateGRPCError(err)
	}
	return ExplainResult{
		AccessPath:        resp.GetAccessPath(),
		FilterDescription: resp.GetFilterDescription(),
		DocumentsExamined: int(resp.GetDocumentsExamined()),
		DocumentsReturned: int(resp.GetDocumentsReturned()),
		DurationMicros:    resp.GetDurationMicros(),
	}, nil
}
