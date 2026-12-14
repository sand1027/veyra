"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import ReactFlow, { Background, Controls, Handle, Position, ReactFlowProvider } from "reactflow";
import "reactflow/dist/style.css";
import ErrorBanner from "@/components/ErrorBanner";
import EmptyState from "@/components/EmptyState";
import StatusBadge from "@/components/StatusBadge";

/**
 * ReplicationView shows the real, currently-connected replica
 * topology and lag, sourced from GET /admin/v1/databases/{db}/replication
 * (internal/server/admin_http.go's handleAdminReplicationStatus, backed
 * by GRPCReplicationServer) — per docs/FRONTEND_DESIGN.md §3.7's
 * topology view, built with React Flow as that section calls for.
 *
 * §3.7 also describes a "Synchronization status" timeline and a
 * "Conflict inspection" list. Neither has any backend support: the
 * sync/conflict-resolution engine (internal/engine/sync, Milestone 12)
 * exposes nothing over HTTP or gRPC today — there is no sync-history
 * log or conflict record to read. Rather than invent numbers for
 * those sections, this view labels them "not yet available" so the
 * dashboard never shows fabricated data.
 */
function PrimaryNode({ data }) {
  return (
    <div className="rounded-md border border-primary/40 bg-primary/10 px-3 py-2 text-xs font-medium text-foreground">
      {data.label}
      <Handle type="source" position={Position.Right} className="!bg-primary" />
    </div>
  );
}

function ReplicaNode({ data }) {
  return (
    <div className="rounded-md border border-border bg-card px-3 py-2 text-xs text-foreground">
      <Handle type="target" position={Position.Left} className="!bg-muted-foreground" />
      <div className="font-mono">{data.label}</div>
      <div className="text-muted-foreground">lag {data.lag} LSN</div>
    </div>
  );
}

const NODE_TYPES = { primary: PrimaryNode, replica: ReplicaNode };

function buildGraph(replicas) {
  const nodes = [{ id: "primary", type: "primary", position: { x: 0, y: 0 }, data: { label: "Primary" } }];
  const edges = [];
  replicas.forEach((replica, i) => {
    const id = `replica-${i}`;
    nodes.push({
      id,
      type: "replica",
      position: { x: 280, y: i * 90 },
      data: { label: replica.remoteAddr, lag: replica.lagLsn },
    });
    edges.push({
      id: `edge-${id}`,
      source: "primary",
      target: id,
      label: `lag ${replica.lagLsn}`,
      animated: replica.lagLsn === 0,
    });
  });
  return { nodes, edges };
}

export default function ReplicationView({ database }) {
  const [state, setState] = useState({ phase: "loading", replicas: [], error: null });

  const load = useCallback(async () => {
    setState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch(`/api/databases/${database}/replication`, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "loaded", replicas: body.replicas || [], error: null });
    } catch (err) {
      setState({ phase: "error", replicas: [], error: err });
    }
  }, [database]);

  useEffect(() => {
    load();
  }, [load]);

  const graph = useMemo(() => buildGraph(state.replicas), [state.replicas]);

  return (
    <div className="flex flex-col gap-4">
      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} onRetry={load} /> : null}

      {state.phase === "loading" ? (
        <div className="h-64 animate-pulse rounded-md bg-muted" role="status" aria-label="Loading replication status" />
      ) : state.replicas.length === 0 ? (
        <EmptyState
          title="No replicas connected"
          description="This instance has no replicas currently connected. There is currently no startup flag or env var to run another veyra-server instance as a replica of this one — the primary-side gRPC replication service is implemented and tested, but nothing wires a replica process to it yet."
        />
      ) : (
        <>
          <div className="h-64 rounded-md border border-border" data-testid="replication-topology">
            <ReactFlowProvider>
              <ReactFlow
                nodes={graph.nodes}
                edges={graph.edges}
                nodeTypes={NODE_TYPES}
                fitView
                nodesDraggable={false}
                nodesConnectable={false}
                elementsSelectable={false}
                proOptions={{ hideAttribution: true }}
              >
                <Background />
                <Controls showInteractive={false} />
              </ReactFlow>
            </ReactFlowProvider>
          </div>

          <table className="w-full table-fixed border-collapse text-sm">
            <thead>
              <tr className="border-b border-border text-left text-xs text-muted-foreground">
                <th className="py-1.5 font-medium">Replica</th>
                <th className="py-1.5 font-medium">Connected at</th>
                <th className="py-1.5 font-medium">Primary LSN</th>
                <th className="py-1.5 font-medium">Replica LSN</th>
                <th className="py-1.5 font-medium">Lag</th>
                <th className="py-1.5 font-medium">Status</th>
              </tr>
            </thead>
            <tbody>
              {state.replicas.map((replica) => (
                <tr key={replica.remoteAddr} className="border-b border-border last:border-0">
                  <td className="py-1.5 font-mono text-xs text-foreground">{replica.remoteAddr}</td>
                  <td className="py-1.5 text-xs text-muted-foreground">
                    {replica.connectedAt ? new Date(replica.connectedAt).toLocaleString() : "—"}
                  </td>
                  <td className="py-1.5 text-xs text-muted-foreground">{replica.primaryLsn}</td>
                  <td className="py-1.5 text-xs text-muted-foreground">{replica.replicaLsn}</td>
                  <td className="py-1.5 text-xs text-muted-foreground">{replica.lagLsn}</td>
                  <td className="py-1.5">
                    <StatusBadge status={replica.lagLsn === 0 ? "healthy" : "unknown"} label={replica.lagLsn === 0 ? "caught up" : "lagging"} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}

      <div className="flex flex-col gap-3 rounded-md border border-dashed border-border p-4 text-xs text-muted-foreground">
        <div>
          <p className="font-medium text-foreground">Synchronization status</p>
          <p>
            Not yet available — the sync engine does not expose a synchronization history over the admin API yet.
          </p>
        </div>
        <div>
          <p className="font-medium text-foreground">Conflict inspection</p>
          <p>Not yet available — there is no conflict log endpoint yet; conflicts are resolved internally but not reported.</p>
        </div>
      </div>
    </div>
  );
}
