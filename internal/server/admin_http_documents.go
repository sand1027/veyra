// Document CRUD, Find, and index management over HTTP — the
// browser-facing twin of the gRPC data plane's equivalent RPCs, for
// the dashboard's Document Explorer and Indexes pages. See
// admin/types.go's doc comment on why this exists instead of the
// browser talking gRPC directly.
package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"veyra/internal/engine/collection"
	"veyra/internal/engine/document"
	"veyra/internal/engine/indexing"
	"veyra/internal/engine/query"
	"veyra/internal/protocol/admin"
)

func decodeJSONBody(r *http.Request, v interface{}) error {
	dec := json.NewDecoder(r.Body)
	dec.UseNumber() // preserve int64-vs-float64, see admin.FindRequest's doc comment
	return dec.Decode(v)
}

func handleAdminFindDocuments(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}

		var req admin.FindRequest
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

		cursor, err := db.Collections.Query(r.Context(), r.PathValue("name"), q, query.ExecuteOptions{})
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		defer cursor.Close()

		docs := []map[string]interface{}{}
		for {
			doc, ok, err := cursor.Next(r.Context())
			if err != nil {
				writeAdminErrorFromEngine(w, err)
				return
			}
			if !ok {
				break
			}
			docs = append(docs, document.ToGoDocument(doc))
		}
		writeJSON(w, http.StatusOK, admin.DocumentListResponse{Documents: docs})
	}
}

func handleAdminInsertDocument(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var doc map[string]interface{}
		if err := decodeJSONBody(r, &doc); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := db.Collections.InsertOne(r.Context(), r.PathValue("name"), normalizeMap(doc))
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, admin.InsertDocumentResponse{InsertedID: res.InsertedID})
	}
}

// handleAdminBulkInsertDocuments is the HTTP-facing twin of
// collection.Collections.InsertMany, for the dashboard's "Import JSON
// file" action: importing N documents is N InsertOne calls under the
// hood either way, so this just gives the browser one round trip
// instead of N instead of adding any new engine capability.
func handleAdminBulkInsertDocuments(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.BulkInsertDocumentsRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		docs := make([]map[string]interface{}, len(req.Documents))
		for i, d := range req.Documents {
			docs[i] = normalizeMap(d)
		}
		res, err := db.Collections.InsertMany(r.Context(), r.PathValue("name"), docs, req.Ordered)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		resp := admin.BulkInsertDocumentsResponse{InsertedIDs: res.InsertedIDs}
		if len(res.Errors) > 0 {
			resp.Errors = make(map[string]string, len(res.Errors))
			for i, e := range res.Errors {
				resp.Errors[strconv.Itoa(i)] = e.Error()
			}
		}
		writeJSON(w, http.StatusCreated, resp)
	}
}

// handleAdminBulkUpdateDocuments is the HTTP-facing twin of
// collection.Collections.UpdateMany, for the dashboard's "Bulk
// update" action.
func handleAdminBulkUpdateDocuments(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.BulkUpdateDocumentsRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := db.Collections.UpdateMany(r.Context(), r.PathValue("name"),
			collection.Filter(normalizeMap(req.Filter)), collection.Update{Set: normalizeMap(req.Set), Unset: req.Unset})
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		writeJSON(w, http.StatusOK, admin.UpdateResultResponse{MatchedCount: res.MatchedCount, ModifiedCount: res.ModifiedCount})
	}
}

// handleAdminBulkDeleteDocuments is the HTTP-facing twin of
// collection.Collections.DeleteMany, for the dashboard's "Bulk
// delete" action.
func handleAdminBulkDeleteDocuments(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.BulkDeleteDocumentsRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := db.Collections.DeleteMany(r.Context(), r.PathValue("name"), collection.Filter(normalizeMap(req.Filter)))
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		writeJSON(w, http.StatusOK, admin.DeleteResultResponse{DeletedCount: res.DeletedCount})
	}
}

func handleAdminUpdateDocument(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.UpdateDocumentRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := db.Collections.UpdateOne(r.Context(), r.PathValue("name"),
			collection.Filter{"_id": r.PathValue("id")}, collection.Update{Set: normalizeMap(req.Set), Unset: req.Unset})
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		if res.MatchedCount == 0 {
			writeAdminError(w, http.StatusNotFound, "not_found", "no document with that _id")
			return
		}
		writeJSON(w, http.StatusOK, admin.UpdateResultResponse{MatchedCount: res.MatchedCount, ModifiedCount: res.ModifiedCount})
	}
}

func handleAdminReplaceDocument(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var doc map[string]interface{}
		if err := decodeJSONBody(r, &doc); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := db.Collections.ReplaceOne(r.Context(), r.PathValue("name"), collection.Filter{"_id": r.PathValue("id")}, normalizeMap(doc))
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		if res.MatchedCount == 0 {
			writeAdminError(w, http.StatusNotFound, "not_found", "no document with that _id")
			return
		}
		writeJSON(w, http.StatusOK, admin.ReplaceResultResponse{MatchedCount: res.MatchedCount, ReplacedCount: res.ReplacedCount})
	}
}

func handleAdminDeleteDocument(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		res, err := db.Collections.DeleteOne(r.Context(), r.PathValue("name"), collection.Filter{"_id": r.PathValue("id")})
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		if res.DeletedCount == 0 {
			writeAdminError(w, http.StatusNotFound, "not_found", "no document with that _id")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleAdminCreateIndex(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var req admin.CreateIndexRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		def := indexing.IndexDef{Name: req.Name, Collection: r.PathValue("name"), Fields: req.Fields, Unique: req.Unique}
		if err := indexing.CreateIndex(r.Context(), db.Store, def); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}
}

func handleAdminDropIndex(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := indexing.DropIndex(r.Context(), db.Store, r.PathValue("name"), r.PathValue("index")); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
