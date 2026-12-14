"use client";

import { useCallback, useEffect, useState } from "react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import ErrorBanner from "@/components/ErrorBanner";

/**
 * SettingsView, per docs/FRONTEND_DESIGN.md §3.11. Shows the running
 * instance's own configuration from GET /admin/v1/config
 * (internal/server/admin_http.go's handleAdminConfig): connection
 * limit, whether TLS is enabled (config.Config.TLSEnabled()), and the
 * gRPC idle-connection timeout (config.Config.IdleTimeout, "disabled"
 * when zero) — real fields, read-only, since config.Config is loaded
 * once at process startup from environment variables
 * (internal/config) and this implementation has no
 * live-reconfiguration mechanism to change it from the dashboard.
 *
 * "Project settings, resource tier, and region" describes a cloud
 * control plane this self-hosted implementation does not have at
 * all: no project/org/member system, no provisioning tiers — labeled
 * not yet available rather than faked.
 */
export default function SettingsView() {
  const [state, setState] = useState({ phase: "loading", data: null, error: null });

  const load = useCallback(async () => {
    setState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch("/api/config", { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "loaded", data: body, error: null });
    } catch (err) {
      setState({ phase: "error", data: null, error: err });
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="flex flex-col gap-6">
      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} onRetry={load} /> : null}

      <Card>
        <CardHeader>
          <CardTitle>Instance configuration</CardTitle>
          <CardDescription>Read-only — set via environment variables at process startup, not editable here</CardDescription>
        </CardHeader>
        <CardContent>
          {state.phase === "loading" ? (
            <div className="h-32 animate-pulse rounded bg-muted" role="status" aria-label="Loading configuration" />
          ) : state.phase === "loaded" ? (
            <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-xs text-muted-foreground sm:grid-cols-3">
              <dt>Environment</dt>
              <dd className="font-mono text-foreground">{state.data.environment}</dd>
              <dt>HTTP address</dt>
              <dd className="font-mono text-foreground">{state.data.httpAddr}</dd>
              <dt>gRPC address</dt>
              <dd className="font-mono text-foreground">{state.data.grpcAddr}</dd>
              <dt>Data directory</dt>
              <dd className="font-mono text-foreground">{state.data.dataDir}</dd>
              <dt>Connection limit</dt>
              <dd className="font-mono text-foreground">{state.data.maxConnections}</dd>
              <dt>Log level</dt>
              <dd className="font-mono text-foreground">{state.data.logLevel}</dd>
              <dt>Log format</dt>
              <dd className="font-mono text-foreground">{state.data.logFormat}</dd>
              <dt>Shutdown timeout</dt>
              <dd className="font-mono text-foreground">{state.data.shutdownTimeout}</dd>
              <dt>Metrics enabled</dt>
              <dd className="font-mono text-foreground">{state.data.metricsEnabled ? "yes" : "no"}</dd>
              <dt>TLS</dt>
              <dd className="font-mono text-foreground">{state.data.tlsEnabled ? "enabled" : "disabled"}</dd>
              <dt>Idle timeout</dt>
              <dd className="font-mono text-foreground">{state.data.idleTimeout || "disabled"}</dd>
            </dl>
          ) : null}
        </CardContent>
      </Card>

      <div className="flex flex-col gap-3 rounded-md border border-dashed border-border p-4 text-xs text-muted-foreground">
        <div>
          <p className="font-medium text-foreground">Project settings, resource tier, and region</p>
          <p>
            Not yet available — this self-hosted instance has no project/organization/member system or
            provisioning tiers to configure.
          </p>
        </div>
      </div>
    </div>
  );
}
