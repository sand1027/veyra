"use client";

import { useCallback, useEffect, useState } from "react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import ErrorBanner from "@/components/ErrorBanner";

const POLL_INTERVAL_MS = 5000;

/**
 * PerformanceView, per docs/FRONTEND_DESIGN.md §3.8. Of that section's
 * four sub-sections, only two have real backend data:
 *
 * - Storage metrics: GET /admin/v1/databases/{db}/stats
 *   (StorageStatsResponse) — memtable size/entries, table count, next
 *   WAL LSN, collection count. There is no separate on-disk WAL-size
 *   or compaction-throughput metric (STORAGE_ENGINE_DESIGN.md §8/§12
 *   describes compaction, but the admin API does not report its
 *   status), so "compaction status" is not shown rather than guessed.
 * - Connection metrics: GET /admin/v1/connections (active count,
 *   server-wide — connections aren't scoped to one database) plus the
 *   configured limit from GET /admin/v1/config. There is no rejection
 *   counter anywhere, so "recent rejections" is omitted.
 *
 * Throughput/latency charts and the slow-queries table both need
 * per-query execution statistics (QUERY_ENGINE_DESIGN.md §10) that the
 * admin API does not expose — the only latency/request metrics that
 * exist (internal/observability/metrics.Registry) cover the admin
 * HTTP API's own routes, not data-plane query execution, and are
 * exposed only as a raw Prometheus /metrics exposition, not JSON meant
 * for a browser. Both sections are labeled "not yet available"
 * instead of charting the wrong metric or fabricating one.
 */
function formatBytes(bytes) {
  if (bytes === null || bytes === undefined) return "—";
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes / 1024;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i += 1;
  }
  return `${value.toFixed(1)} ${units[i]}`;
}

function useJSON(path) {
  const [state, setState] = useState({ phase: "loading", data: null, error: null });

  const load = useCallback(async () => {
    try {
      const res = await fetch(path, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "loaded", data: body, error: null });
    } catch (err) {
      setState({ phase: "error", data: null, error: err });
    }
  }, [path]);

  useEffect(() => {
    let cancelled = false;
    let timer;
    async function poll() {
      await load();
      if (!cancelled) timer = setTimeout(poll, POLL_INTERVAL_MS);
    }
    poll();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [load]);

  return [state, load];
}

export default function PerformanceView({ database }) {
  const [stats, reloadStats] = useJSON(`/api/databases/${database}/stats`);
  const [connections, reloadConnections] = useJSON("/api/connections");
  const [config] = useJSON("/api/config");

  const error = stats.error || connections.error;

  return (
    <div className="flex flex-col gap-6">
      {error ? (
        <ErrorBanner
          code={error.code}
          message={error.message}
          onRetry={() => {
            reloadStats();
            reloadConnections();
          }}
        />
      ) : null}

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <Card>
          <CardHeader>
            <CardTitle>Storage</CardTitle>
            <CardDescription>From the storage engine&apos;s own counters</CardDescription>
          </CardHeader>
          <CardContent>
            {stats.phase === "loading" ? (
              <div className="h-16 animate-pulse rounded bg-muted" role="status" aria-label="Loading storage metrics" />
            ) : stats.phase === "loaded" ? (
              <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-muted-foreground">
                <dt>Memtable size</dt>
                <dd className="font-mono text-foreground">{formatBytes(stats.data.memtableBytes)}</dd>
                <dt>Memtable entries</dt>
                <dd className="font-mono text-foreground">{stats.data.memtableEntries}</dd>
                <dt>SSTables</dt>
                <dd className="font-mono text-foreground">{stats.data.tableCount}</dd>
                <dt>Immutable pending</dt>
                <dd className="font-mono text-foreground">{stats.data.immutablePending ? "yes" : "no"}</dd>
                <dt>Next WAL LSN</dt>
                <dd className="font-mono text-foreground">{stats.data.nextWalLsn}</dd>
                <dt>Collections</dt>
                <dd className="font-mono text-foreground">{stats.data.collectionCount}</dd>
              </dl>
            ) : null}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Connections</CardTitle>
            <CardDescription>Server-wide, not per-database</CardDescription>
          </CardHeader>
          <CardContent>
            {connections.phase === "loading" ? (
              <div className="h-16 animate-pulse rounded bg-muted" role="status" aria-label="Loading connection metrics" />
            ) : connections.phase === "loaded" ? (
              <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-muted-foreground">
                <dt>Active</dt>
                <dd className="font-mono text-foreground">{connections.data.active}</dd>
                <dt>Limit</dt>
                <dd className="font-mono text-foreground">
                  {config.phase === "loaded" ? config.data.maxConnections : "—"}
                </dd>
              </dl>
            ) : null}
          </CardContent>
        </Card>
      </div>

      <div className="flex flex-col gap-3 rounded-md border border-dashed border-border p-4 text-xs text-muted-foreground">
        <div>
          <p className="font-medium text-foreground">Throughput and query latency</p>
          <p>
            Not yet available — the query engine does not record per-query execution statistics over the admin API
            yet, only aggregate admin-HTTP-route metrics (exposed as raw Prometheus text at /metrics, not suited to
            this page).
          </p>
        </div>
        <div>
          <p className="font-medium text-foreground">Slow queries</p>
          <p>Not yet available — there is no slow-query log or threshold tracking in the query engine yet.</p>
        </div>
      </div>
    </div>
  );
}
