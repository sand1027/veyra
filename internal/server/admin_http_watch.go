// Change-stream tailing over HTTP (Server-Sent Events), for the
// dashboard's Change Streams page. A browser cannot subscribe to the
// gRPC data plane directly, and this project has no control-plane SSE
// bridge in front of it (see admin/types.go's doc comment on why the
// admin HTTP API is extended instead) — this is that bridge, built
// directly on internal/engine/cdc.Follow, the same backlog+live
// mechanism any other cdc consumer would use.
//
// Deliberately NOT designed around the browser's native EventSource
// API, which cannot send a custom Authorization header: the dashboard
// consumes this endpoint with fetch + a streaming body reader instead
// (lib/api.js), keeping the exact same Bearer-token auth every other
// /admin/v1/* route uses rather than passing a session token in the
// URL query string, which would otherwise be the only way to
// authenticate an EventSource connection.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"veyra/internal/engine/cdc"
	"veyra/internal/engine/document"
	"veyra/internal/protocol/admin"
)

func handleAdminWatch(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}

		var afterSeq uint64
		if v := r.URL.Query().Get("after"); v != "" {
			parsed, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				writeAdminError(w, http.StatusBadRequest, "invalid_request", "after must be a non-negative integer")
				return
			}
			afterSeq = parsed
		}
		collectionFilter := r.URL.Query().Get("collection")

		cur, err := cdc.Follow(r.Context(), db.Store, db.Collections.CDC(), afterSeq, collectionFilter)
		if err != nil {
			if errors.Is(err, cdc.ErrCheckpointTooOld) {
				writeAdminError(w, http.StatusGone, "checkpoint_too_old", err.Error())
				return
			}
			writeAdminError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		defer cur.Close()

		// The admin HTTP server sets a global WriteTimeout (app.go) to
		// protect ordinary request/response routes against a slow
		// client — exactly what a long-lived SSE connection is not.
		// Clear it for this one connection via ResponseController
		// rather than loosening the server-wide setting for every
		// other route.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

		flusher, canFlush := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		if canFlush {
			flusher.Flush()
		}

		ctx := r.Context()
		for cur.Next(ctx) {
			evt := cur.Event()
			payload := admin.ChangeEventDTO{
				Seq:                   evt.Seq,
				Collection:            evt.Collection,
				Op:                    string(evt.Op),
				DocumentID:            evt.DocumentID,
				CommitTimestampMillis: evt.CommitTimestamp.Physical,
			}
			if evt.Before != nil {
				payload.Before = document.ToGoDocument(*evt.Before)
			}
			if evt.After != nil {
				payload.After = document.ToGoDocument(*evt.After)
			}
			b, err := json.Marshal(payload)
			if err != nil {
				continue // should not happen; never kill the whole stream over one bad event
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return // client disconnected
			}
			if canFlush {
				flusher.Flush()
			}
		}
	}
}
