package veyra

import (
	"context"

	"veyra/internal/protocol/veyrapb"
)

// CreateCollection explicitly creates an empty collection. Collections
// are also created implicitly by the first InsertOne/InsertMany
// against a name that doesn't exist yet, matching engine/collection's
// create-on-first-write convention; this method is for callers that
// want the collection to exist (and fail loudly if it already does)
// before any writes.
func (db *Database) CreateCollection(ctx context.Context, name string) error {
	sctx, err := db.withSession(ctx)
	if err != nil {
		return err
	}
	_, err = db.client.rpc.CreateCollection(sctx, &veyrapb.CreateCollectionRequest{Database: db.name, Collection: name})
	return translateGRPCError(err)
}

// DropCollection deletes a collection and all its documents/indexes.
func (db *Database) DropCollection(ctx context.Context, name string) error {
	sctx, err := db.withSession(ctx)
	if err != nil {
		return err
	}
	_, err = db.client.rpc.DropCollection(sctx, &veyrapb.DropCollectionRequest{Database: db.name, Collection: name})
	return translateGRPCError(err)
}

// ListCollections returns the names of every collection in the database.
func (db *Database) ListCollections(ctx context.Context) ([]string, error) {
	sctx, err := db.withSession(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := db.client.rpc.ListCollections(sctx, &veyrapb.ListCollectionsRequest{Database: db.name})
	if err != nil {
		return nil, translateGRPCError(err)
	}
	return resp.GetCollections(), nil
}
