"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import ErrorBanner from "@/components/ErrorBanner";
import EmptyState from "@/components/EmptyState";
import TypedConfirmAction from "@/components/TypedConfirmAction";

/**
 * CollectionsView lists, creates, and deletes collections in
 * database, talking only to this app's own /api/databases/{db}/...
 * routes (never the backend directly) per docs/FRONTEND_DESIGN.md §3.3.
 * Document counts/sizes (also called for by §3.3) are intentionally
 * not shown: the admin API has no count endpoint yet (adding one
 * speculatively, with nothing calling for it beyond this one display
 * field, would be scope this task didn't ask for) — omitted rather
 * than faked with an approximate or placeholder number.
 */
export default function CollectionsView({ database }) {
  const [state, setState] = useState({ phase: "loading", collections: [], error: null });
  const [newName, setNewName] = useState("");
  const [creating, setCreating] = useState(false);
  const [deletingName, setDeletingName] = useState(null);

  const load = useCallback(async () => {
    setState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch(`/api/databases/${database}/collections`, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "loaded", collections: body.collections || [], error: null });
    } catch (err) {
      setState({ phase: "error", collections: [], error: err });
    }
  }, [database]);

  useEffect(() => {
    load();
  }, [load]);

  async function handleCreate(e) {
    e.preventDefault();
    if (!newName.trim()) return;
    setCreating(true);
    try {
      const res = await fetch(`/api/databases/${database}/collections`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: newName.trim() }),
      });
      const body = res.status === 201 ? null : await res.json().catch(() => null);
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setNewName("");
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setCreating(false);
    }
  }

  async function handleDelete(name) {
    setDeletingName(name);
    try {
      const res = await fetch(`/api/databases/${database}/collections/${encodeURIComponent(name)}`, {
        method: "DELETE",
      });
      if (!res.ok && res.status !== 204) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setDeletingName(null);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <form onSubmit={handleCreate} className="flex items-center gap-2">
        <input
          value={newName}
          onChange={(e) => setNewName(e.target.value)}
          placeholder="New collection name"
          aria-label="New collection name"
          className="w-64 rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none focus:border-primary"
        />
        <button
          type="submit"
          disabled={creating || !newName.trim()}
          className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
        >
          Create
        </button>
      </form>

      {state.error ? (
        <ErrorBanner code={state.error.code} message={state.error.message} onRetry={load} />
      ) : null}

      {state.phase === "loading" ? (
        <div className="flex flex-col gap-2" role="status" aria-label="Loading collections">
          {[0, 1, 2].map((i) => (
            <div key={i} className="h-9 animate-pulse rounded-md bg-muted" />
          ))}
        </div>
      ) : state.collections.length === 0 ? (
        <EmptyState
          title="No collections yet"
          description="Create your first collection above to start inserting documents."
        />
      ) : (
        <ul className="flex flex-col divide-y divide-border rounded-md border border-border">
          {state.collections.map((name) => (
            <li key={name} className="flex items-center justify-between px-3 py-2 text-sm">
              <Link href={`/collections/${encodeURIComponent(name)}`} className="font-mono text-foreground hover:underline">
                {name}
              </Link>
              <TypedConfirmAction
                resourceName={name}
                onConfirm={() => handleDelete(name)}
                pending={deletingName === name}
              />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
