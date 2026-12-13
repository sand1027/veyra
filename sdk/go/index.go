package veyra

import (
	"context"

	"veyra/internal/protocol/veyrapb"
)

// IndexModel describes an index to create.
type IndexModel struct {
	// Name is optional; the server assigns one derived from Keys if
	// empty.
	Name string
	// Keys lists the indexed fields. Per-field Descending is accepted
	// for readability (matching Compound's usage in the collection
	// Find/sort API) but has no effect: the index engine's key
	// encoding is always ascending, byte-order-preserving per field
	// (internal/engine/indexing's order-preserving encoding), so an
	// index serves both ascending and descending scans of the same
	// fields equally.
	Keys   []SortKey
	Unique bool
}

// IndexInfo describes an existing index, as reported by List.
type IndexInfo struct {
	Name       string
	Fields     []string
	Unique     bool
	Status     string
	EntryCount int
}

// IndexView manages indexes for one collection.
type IndexView struct {
	collection *Collection
}

// Create builds model and returns its name.
func (v *IndexView) Create(ctx context.Context, model IndexModel) (string, error) {
	c := v.collection
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return "", err
	}
	fields := make([]string, len(model.Keys))
	for i, k := range model.Keys {
		fields[i] = k.Field
	}
	_, err = c.db.client.rpc.CreateIndex(sctx, &veyrapb.CreateIndexRequest{
		Database: c.db.name, Collection: c.name,
		Name: model.Name, Fields: fields, Unique: model.Unique,
	})
	if err != nil {
		return "", translateGRPCError(err)
	}
	return model.Name, nil
}

// Drop removes the named index.
func (v *IndexView) Drop(ctx context.Context, name string) error {
	c := v.collection
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return err
	}
	_, err = c.db.client.rpc.DropIndex(sctx, &veyrapb.DropIndexRequest{
		Database: c.db.name, Collection: c.name, Name: name,
	})
	return translateGRPCError(err)
}

// List returns every index defined on the collection.
func (v *IndexView) List(ctx context.Context) ([]IndexInfo, error) {
	c := v.collection
	sctx, err := c.db.withSession(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := c.db.client.rpc.ListIndexes(sctx, &veyrapb.ListIndexesRequest{
		Database: c.db.name, Collection: c.name,
	})
	if err != nil {
		return nil, translateGRPCError(err)
	}
	out := make([]IndexInfo, len(resp.GetIndexes()))
	for i, idx := range resp.GetIndexes() {
		out[i] = IndexInfo{
			Name:       idx.GetName(),
			Fields:     idx.GetFields(),
			Unique:     idx.GetUnique(),
			Status:     idx.GetStatus(),
			EntryCount: int(idx.GetEntryCount()),
		}
	}
	return out, nil
}
