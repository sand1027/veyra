"use client";

import { useEffect, useRef, useState } from "react";
import StatusBadge from "@/components/StatusBadge";

const MAX_EVENTS = 200;

const OP_LABEL = { insert: "insert", update: "update", delete: "delete" };

/**
 * ChangeStreamsView is a live event feed over
 * GET /api/databases/{db}/watch (Server-Sent Events), per
 * docs/FRONTEND_DESIGN.md §3.6: op type, collection, document ID,
 * timestamp, and a collapsed-by-default before/after diff.
 *
 * Connection health (connecting/live/disconnected) is shown
 * explicitly rather than appearing to silently stop updating — this
 * is the honest signal available client-side for backpressure: the
 * backend disconnects a subscriber that stayed paused past its pause
 * threshold (docs/CDC_AND_REPLICATION.md §8), which surfaces here as
 * exactly this same "disconnected, reconnecting" state, not a
 * separate buffer-occupancy gauge the backend doesn't expose to
 * clients today.
 */
export default function ChangeStreamsView({ database }) {
  const [collections, setCollections] = useState([]);
  const [collectionFilter, setCollectionFilter] = useState("");
  const [status, setStatus] = useState("connecting");
  const [events, setEvents] = useState([]);
  const [expanded, setExpanded] = useState(() => new Set());
  const sourceRef = useRef(null);

  useEffect(() => {
    fetch(`/api/databases/${database}/collections`, { cache: "no-store" })
      .then((res) => res.json())
      .then((body) => setCollections(body.collections || []))
      .catch(() => {});
  }, [database]);

  useEffect(() => {
    setEvents([]);
    setStatus("connecting");

    const qs = collectionFilter ? `?collection=${encodeURIComponent(collectionFilter)}` : "";
    const source = new EventSource(`/api/databases/${database}/watch${qs}`);
    sourceRef.current = source;

    source.onopen = () => setStatus("open");
    source.onerror = () => setStatus("reconnecting");
    source.onmessage = (e) => {
      try {
        const evt = JSON.parse(e.data);
        setEvents((prev) => [evt, ...prev].slice(0, MAX_EVENTS));
      } catch {
        // malformed event: skip it rather than crash the whole feed
      }
    };

    return () => source.close();
  }, [database, collectionFilter]);

  function toggle(seq) {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(seq)) next.delete(seq);
      else next.add(seq);
      return next;
    });
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center gap-3">
        <select
          aria-label="Filter by collection"
          value={collectionFilter}
          onChange={(e) => setCollectionFilter(e.target.value)}
          className="rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground"
        >
          <option value="">All collections</option>
          {collections.map((c) => (
            <option key={c} value={c}>
              {c}
            </option>
          ))}
        </select>
        <StatusBadge
          status={status === "open" ? "running" : status === "reconnecting" ? "unhealthy" : "unknown"}
          label={status === "open" ? "live" : status === "reconnecting" ? "reconnecting" : "connecting"}
        />
      </div>

      {events.length === 0 ? (
        <p className="text-sm text-muted-foreground">No events observed yet. Changes will appear here as they happen.</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border rounded-md border border-border">
          {events.map((evt) => (
            <li key={evt.seq} className="flex flex-col gap-1 px-3 py-2 text-sm">
              <button type="button" onClick={() => toggle(evt.seq)} className="flex items-center justify-between gap-3 text-left">
                <span className="flex items-center gap-2">
                  <span className="rounded border border-border px-1.5 py-0.5 font-mono text-xs uppercase text-muted-foreground">
                    {OP_LABEL[evt.op] || evt.op}
                  </span>
                  <span className="font-mono text-xs text-foreground">{evt.collection}</span>
                  <span className="font-mono text-xs text-muted-foreground">{evt.documentId}</span>
                </span>
                <span className="text-xs text-muted-foreground">
                  {evt.commitTimestampMillis ? new Date(evt.commitTimestampMillis).toLocaleTimeString() : ""}
                </span>
              </button>
              {expanded.has(evt.seq) ? (
                <div className="grid grid-cols-1 gap-2 border-t border-border pt-2 sm:grid-cols-2">
                  <div>
                    <p className="mb-1 text-xs font-medium text-muted-foreground">Before</p>
                    <pre className="overflow-auto rounded bg-muted/30 p-2 text-xs">
                      {evt.before ? JSON.stringify(evt.before, null, 2) : "—"}
                    </pre>
                  </div>
                  <div>
                    <p className="mb-1 text-xs font-medium text-muted-foreground">After</p>
                    <pre className="overflow-auto rounded bg-muted/30 p-2 text-xs">
                      {evt.after ? JSON.stringify(evt.after, null, 2) : "—"}
                    </pre>
                  </div>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
