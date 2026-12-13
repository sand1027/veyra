// Aggregate and Explain over HTTP — the browser-facing twins of the
// gRPC data plane's equivalent RPCs, for the dashboard's Aggregation
// Explorer and Query Explorer pages. See admin/types.go's doc comment
// on why this exists instead of the browser talking gRPC directly.
package server

import (
	"net/http"

	"veyra/internal/engine/aggregation"
	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
	"veyra/internal/protocol/admin"
)

func handleAdminAggregate(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.AggregateRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		pipeline := make([]aggregation.RawStage, len(req.Pipeline))
		for i, stage := range req.Pipeline {
			pipeline[i] = aggregation.RawStage(normalizeMap(stage))
		}

		results, err := db.Collections.Aggregate(r.Context(), r.PathValue("name"), pipeline, aggregation.Options{})
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		docs := make([]map[string]interface{}, len(results))
		for i, d := range results {
			docs[i] = document.ToGoDocument(d)
		}
		writeJSON(w, http.StatusOK, admin.DocumentListResponse{Documents: docs})
	}
}

func handleAdminExplain(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.ExplainRequest
		if r.ContentLength != 0 {
			if err := decodeJSONBody(r, &req); err != nil {
				writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
		}

		q := query.Query{Filter: query.M(normalizeMap(req.Filter)), ResumeAfterID: req.ResumeAfterID, Limit: req.Limit, Skip: req.Skip}
		for _, s := range req.Sort {
			q.Sort = append(q.Sort, query.SortKey{Field: s.Field, Descending: s.Descending})
		}
		if req.Projection != nil {
			q.Projection = &query.Projection{Include: req.Projection.Include, Fields: req.Projection.Fields}
		}

		result, err := db.Collections.Explain(r.Context(), r.PathValue("name"), q, query.ExplainOptions{Analyze: req.Analyze})
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		resp := admin.ExplainResponse{AccessPath: result.AccessPath, FilterDescription: result.Filter}
		if result.Analyze != nil {
			resp.DocumentsExamined = result.Analyze.DocumentsExamined
			resp.DocumentsReturned = result.Analyze.DocumentsReturned
			resp.DurationMicros = result.Duration.Microseconds()
		}
		writeJSON(w, http.StatusOK, resp)
	}
}
