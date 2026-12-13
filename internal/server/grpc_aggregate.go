package server

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"veyra/internal/engine/aggregation"
	"veyra/internal/engine/query"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

func (s *GRPCServer) Aggregate(req *veyrapb.AggregateRequest, stream veyrapb.VeyraData_AggregateServer) error {
	ctx := stream.Context()
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return err
	}

	pipeline, err := pipelineFromProto(req.GetPipeline())
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "invalid pipeline: %v", err)
	}

	results, err := db.Collections.Aggregate(ctx, req.GetCollection(), pipeline, aggregation.Options{})
	if err != nil {
		return translateError(err)
	}
	for _, doc := range results {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stream.Send(protocol.DocumentToProto(doc)); err != nil {
			return err
		}
	}
	return nil
}

// pipelineFromProto converts the wire pipeline (each stage a
// single-key DocumentObject, e.g. {"$match": {...}}) into
// aggregation.RawStage values, reusing the filter-style (loose, no
// document-model key validation) conversion since a stage's spec is
// generic structured data, not a stored document — the same reasoning
// as protocol.FilterFromProto.
func pipelineFromProto(stages []*veyrapb.DocumentObject) ([]aggregation.RawStage, error) {
	out := make([]aggregation.RawStage, 0, len(stages))
	for _, stage := range stages {
		m, err := objectFromProtoLoose(stage)
		if err != nil {
			return nil, err
		}
		out = append(out, aggregation.RawStage(m))
	}
	return out, nil
}

func (s *GRPCServer) Explain(ctx context.Context, req *veyrapb.ExplainRequest) (*veyrapb.ExplainResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	q, err := protocol.QuerySpecFromProto(req.GetQuery())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid query: %v", err)
	}

	result, err := db.Collections.Explain(ctx, req.GetCollection(), q, query.ExplainOptions{Analyze: req.GetAnalyze()})
	if err != nil {
		return nil, translateError(err)
	}

	resp := &veyrapb.ExplainResponse{
		AccessPath:        result.AccessPath,
		FilterDescription: result.Filter,
	}
	if result.Analyze != nil {
		resp.DocumentsExamined = int32(result.Analyze.DocumentsExamined)
		resp.DocumentsReturned = int32(result.Analyze.DocumentsReturned)
		resp.DurationMicros = result.Duration.Microseconds()
	}
	return resp, nil
}
