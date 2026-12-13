"use client";

import { useEffect, useState } from "react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import StatusBadge from "@/components/StatusBadge";

const POLL_INTERVAL_MS = 5000;

/**
 * ServerStatusCard is the Overview page's "is my local veyra-server up"
 * card. It polls this Next.js app's own /api/status route (never the
 * backend directly from the browser, see lib/api.js), and distinguishes
 * loading, error, and reachable-but-unhealthy states explicitly per
 * docs/FRONTEND_DESIGN.md §5 — it never shows a plausible-looking
 * status while the actual fetch is still pending or has failed.
 */
export default function ServerStatusCard() {
  const [state, setState] = useState({ phase: "loading", data: null, error: null });

  useEffect(() => {
    let cancelled = false;
    let timer;

    async function poll() {
      try {
        const res = await fetch("/api/status", { cache: "no-store" });
        if (!res.ok) {
          throw new Error(`status endpoint returned ${res.status}`);
        }
        const data = await res.json();
        if (!cancelled) setState({ phase: "loaded", data, error: null });
      } catch (err) {
        if (!cancelled) setState({ phase: "error", data: null, error: err.message });
      } finally {
        if (!cancelled) timer = setTimeout(poll, POLL_INTERVAL_MS);
      }
    }

    poll();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, []);

  return (
    <Card>
      <CardHeader>
        <CardTitle>veyra-server</CardTitle>
        <CardDescription>Local database node status</CardDescription>
      </CardHeader>
      <CardContent>
        {state.phase === "loading" && <LoadingRow />}
        {state.phase === "error" && <ErrorRow message={state.error} />}
        {state.phase === "loaded" && <LoadedRow data={state.data} />}
      </CardContent>
    </Card>
  );
}

function LoadingRow() {
  return (
    <div className="flex items-center gap-2" role="status" aria-label="Loading server status">
      <div className="h-4 w-16 animate-pulse rounded bg-muted" />
      <div className="h-4 w-32 animate-pulse rounded bg-muted" />
    </div>
  );
}

function ErrorRow({ message }) {
  return (
    <div className="flex flex-col gap-1">
      <StatusBadge status="unavailable" label="unreachable" />
      <p className="text-xs text-muted-foreground">
        Could not reach the Veyra Console API: {message}
      </p>
    </div>
  );
}

function LoadedRow({ data }) {
  if (!data.reachable) {
    return (
      <div className="flex flex-col gap-1">
        <StatusBadge status="unavailable" label="unreachable" />
        <p className="text-xs text-muted-foreground">
          veyra-server is not responding at the configured address. Start it with{" "}
          <code className="font-mono">go run ./cmd/veyra-server</code>.
        </p>
      </div>
    );
  }

  const healthStatus = data.health?.status || "unknown";
  const version = data.version;

  return (
    <div className="flex flex-col gap-2">
      <StatusBadge status={healthStatus === "ok" ? "running" : "unhealthy"} label={healthStatus} />
      {version ? (
        <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-muted-foreground">
          <dt>Version</dt>
          <dd className="font-mono text-foreground">{version.version}</dd>
          <dt>Commit</dt>
          <dd className="font-mono text-foreground">{version.commit}</dd>
          <dt>Go runtime</dt>
          <dd className="font-mono text-foreground">{version.goVersion}</dd>
          <dt>Admin API</dt>
          <dd className="font-mono text-foreground">{version.apiVersion}</dd>
        </dl>
      ) : (
        <p className="text-xs text-muted-foreground">Version information unavailable.</p>
      )}
    </div>
  );
}
