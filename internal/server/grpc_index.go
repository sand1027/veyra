package server

import (
	"context"

	"veyra/internal/engine/indexing"
	"veyra/internal/protocol/veyrapb"
)

func (s *GRPCServer) CreateIndex(ctx context.Context, req *veyrapb.CreateIndexRequest) (*veyrapb.CreateIndexResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	def := indexing.IndexDef{
		Name:       req.GetName(),
		Collection: req.GetCollection(),
		Fields:     req.GetFields(),
		Unique:     req.GetUnique(),
	}
	if err := db.Collections.CreateIndex(ctx, def); err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.CreateIndexResponse{}, nil
}

func (s *GRPCServer) DropIndex(ctx context.Context, req *veyrapb.DropIndexRequest) (*veyrapb.DropIndexResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	if err := db.Collections.DropIndex(ctx, req.GetCollection(), req.GetName()); err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.DropIndexResponse{}, nil
}

func (s *GRPCServer) ListIndexes(ctx context.Context, req *veyrapb.ListIndexesRequest) (*veyrapb.ListIndexesResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	defs, err := db.Collections.ListIndexes(ctx, req.GetCollection())
	if err != nil {
		return nil, translateError(err)
	}
	resp := &veyrapb.ListIndexesResponse{}
	for _, d := range defs {
		resp.Indexes = append(resp.Indexes, &veyrapb.IndexInfo{
			Name:       d.Name,
			Fields:     d.Fields,
			Unique:     d.Unique,
			Status:     string(d.Status),
			EntryCount: int32(d.EntryCount),
		})
	}
	return resp, nil
}
