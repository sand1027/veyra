package server

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"veyra/internal/engine/collection"
	"veyra/internal/engine/query"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// queryExecOptions returns the ExecuteOptions used for server-side
// Find/Aggregate execution. Defaults are used for now; a future
// milestone can surface per-request memory budgets if needed.
func queryExecOptions() query.ExecuteOptions {
	return query.ExecuteOptions{}
}

func (s *GRPCServer) InsertOne(ctx context.Context, req *veyrapb.InsertOneRequest) (*veyrapb.InsertOneResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	doc, err := documentFromProtoOrStatus(req.GetDocument())
	if err != nil {
		return nil, err
	}
	res, err := db.Collections.InsertOne(ctx, req.GetCollection(), doc)
	if err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.InsertOneResponse{InsertedId: res.InsertedID}, nil
}

func (s *GRPCServer) InsertMany(ctx context.Context, req *veyrapb.InsertManyRequest) (*veyrapb.InsertManyResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	docs := make([]map[string]interface{}, len(req.GetDocuments()))
	for i, d := range req.GetDocuments() {
		m, err := documentFromProtoOrStatus(d)
		if err != nil {
			return nil, err
		}
		docs[i] = m
	}
	res, err := db.Collections.InsertMany(ctx, req.GetCollection(), docs, req.GetOrdered())
	if err != nil {
		return nil, translateError(err)
	}
	resp := &veyrapb.InsertManyResponse{InsertedIds: res.InsertedIDs}
	if len(res.Errors) > 0 {
		resp.Errors = make(map[int32]string, len(res.Errors))
		for idx, e := range res.Errors {
			resp.Errors[int32(idx)] = e.Error()
		}
	}
	return resp, nil
}

func (s *GRPCServer) Find(req *veyrapb.FindRequest, stream veyrapb.VeyraData_FindServer) error {
	ctx := stream.Context()
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return err
	}
	q, err := protocol.QuerySpecFromProto(req.GetQuery())
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "invalid query: %v", err)
	}

	cursor, err := db.Collections.Query(ctx, req.GetCollection(), q, queryExecOptions())
	if err != nil {
		return translateError(err)
	}
	defer cursor.Close()

	for {
		doc, ok, err := cursor.Next(ctx)
		if err != nil {
			return translateError(err)
		}
		if !ok {
			return nil
		}
		if err := stream.Send(protocol.DocumentToProto(doc)); err != nil {
			return err
		}
	}
}

func (s *GRPCServer) UpdateOne(ctx context.Context, req *veyrapb.UpdateRequest) (*veyrapb.UpdateResponse, error) {
	return s.update(ctx, req, false)
}

func (s *GRPCServer) UpdateMany(ctx context.Context, req *veyrapb.UpdateRequest) (*veyrapb.UpdateResponse, error) {
	return s.update(ctx, req, true)
}

func (s *GRPCServer) update(ctx context.Context, req *veyrapb.UpdateRequest, many bool) (*veyrapb.UpdateResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	filter, err := protocol.FilterFromProto(req.GetFilter())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid filter: %v", err)
	}
	setDoc, err := documentFromProtoOrStatus(req.GetSet())
	if err != nil {
		return nil, err
	}
	upd := collection.Update{Set: setDoc, Unset: req.GetUnset()}

	var res collection.UpdateResult
	if many {
		res, err = db.Collections.UpdateMany(ctx, req.GetCollection(), collection.Filter(filter), upd)
	} else {
		res, err = db.Collections.UpdateOne(ctx, req.GetCollection(), collection.Filter(filter), upd)
	}
	if err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.UpdateResponse{MatchedCount: int32(res.MatchedCount), ModifiedCount: int32(res.ModifiedCount)}, nil
}

func (s *GRPCServer) DeleteOne(ctx context.Context, req *veyrapb.DeleteRequest) (*veyrapb.DeleteResponse, error) {
	return s.delete(ctx, req, false)
}

func (s *GRPCServer) DeleteMany(ctx context.Context, req *veyrapb.DeleteRequest) (*veyrapb.DeleteResponse, error) {
	return s.delete(ctx, req, true)
}

func (s *GRPCServer) delete(ctx context.Context, req *veyrapb.DeleteRequest, many bool) (*veyrapb.DeleteResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	filter, err := protocol.FilterFromProto(req.GetFilter())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid filter: %v", err)
	}

	var res collection.DeleteResult
	if many {
		res, err = db.Collections.DeleteMany(ctx, req.GetCollection(), collection.Filter(filter))
	} else {
		res, err = db.Collections.DeleteOne(ctx, req.GetCollection(), collection.Filter(filter))
	}
	if err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.DeleteResponse{DeletedCount: int32(res.DeletedCount)}, nil
}

func (s *GRPCServer) ReplaceOne(ctx context.Context, req *veyrapb.ReplaceOneRequest) (*veyrapb.ReplaceOneResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	filter, err := protocol.FilterFromProto(req.GetFilter())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid filter: %v", err)
	}
	replacement, err := documentFromProtoOrStatus(req.GetReplacement())
	if err != nil {
		return nil, err
	}

	res, err := db.Collections.ReplaceOne(ctx, req.GetCollection(), collection.Filter(filter), replacement)
	if err != nil {
		return nil, translateError(err)
	}
	return &veyrapb.ReplaceOneResponse{MatchedCount: int32(res.MatchedCount), ReplacedCount: int32(res.ReplacedCount)}, nil
}
