"use client";

import { useCallback, useEffect, useState } from "react";
import ErrorBanner from "@/components/ErrorBanner";
import EmptyState from "@/components/EmptyState";
import JsonEditor from "@/components/JsonEditor";
import TypedConfirmAction from "@/components/TypedConfirmAction";

const PAGE_SIZE = 50;

/**
 * DocumentExplorer is the paginated document table + JSON
 * insert/edit editor described in docs/FRONTEND_DESIGN.md §3.3,
 * talking to this app's own /api/databases/{db}/collections/{name}/...
 * routes. Pagination follows the wire protocol's own cursor
 * convention (resumeAfterId, API_AND_SDK_SPEC.md §6): "Load more"
 * resumes after the last loaded document's _id rather than a plain
 * page-number offset.
 */
export default function DocumentExplorer({ database, collection }) {
  const [state, setState] = useState({ phase: "loading", documents: [], hasMore: false, error: null });
  const [newDocText, setNewDocText] = useState('{\n  \n}');
  const [inserting, setInserting] = useState(false);
  const [editingId, setEditingId] = useState(null);
  const [editText, setEditText] = useState("");
  const [saving, setSaving] = useState(false);
  const [deletingId, setDeletingId] = useState(null);

  const basePath = `/api/databases/${database}/collections/${encodeURIComponent(collection)}`;

  const load = useCallback(
    async (resumeAfterId) => {
      setState((s) => ({ ...s, phase: "loading", error: null }));
      try {
        const res = await fetch(`${basePath}/find`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            filter: {},
            sort: [{ field: "_id" }],
            limit: PAGE_SIZE + 1,
            ...(resumeAfterId ? { resumeAfterId } : {}),
          }),
        });
        const body = await res.json();
        if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
        const docs = body.documents || [];
        const hasMore = docs.length > PAGE_SIZE;
        setState((s) => ({
          phase: "loaded",
          documents: resumeAfterId ? [...s.documents, ...docs.slice(0, PAGE_SIZE)] : docs.slice(0, PAGE_SIZE),
          hasMore,
          error: null,
        }));
      } catch (err) {
        setState((s) => ({ ...s, phase: "error", error: err }));
      }
    },
    [basePath],
  );

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [basePath]);

  async function handleInsert(e) {
    e.preventDefault();
    setInserting(true);
    try {
      const doc = JSON.parse(newDocText);
      const res = await fetch(`${basePath}/documents`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(doc),
      });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setNewDocText("{\n  \n}");
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err instanceof SyntaxError ? { message: `invalid JSON: ${err.message}` } : err }));
    } finally {
      setInserting(false);
    }
  }

  function startEdit(doc) {
    const { _id, ...rest } = doc;
    setEditingId(_id);
    setEditText(JSON.stringify(rest, null, 2));
  }

  async function handleSaveEdit() {
    setSaving(true);
    try {
      const doc = JSON.parse(editText);
      const res = await fetch(`${basePath}/documents/${encodeURIComponent(editingId)}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(doc),
      });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setEditingId(null);
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err instanceof SyntaxError ? { message: `invalid JSON: ${err.message}` } : err }));
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete(id) {
    setDeletingId(id);
    try {
      const res = await fetch(`${basePath}/documents/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!res.ok && res.status !== 204) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setDeletingId(null);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-medium text-foreground">Insert document</h2>
        <form onSubmit={handleInsert} className="flex flex-col gap-2">
          <JsonEditor value={newDocText} onChange={setNewDocText} height="140px" />
          <button
            type="submit"
            disabled={inserting}
            className="w-fit rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {inserting ? "Inserting…" : "Insert"}
          </button>
        </form>
      </section>

      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} onRetry={() => load()} /> : null}

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-medium text-foreground">Documents</h2>
        {state.phase === "loading" && state.documents.length === 0 ? (
          <div className="flex flex-col gap-2" role="status" aria-label="Loading documents">
            {[0, 1, 2].map((i) => (
              <div key={i} className="h-10 animate-pulse rounded-md bg-muted" />
            ))}
          </div>
        ) : state.documents.length === 0 ? (
          <EmptyState title="No documents yet" description="Insert your first document above." />
        ) : (
          <div className="flex flex-col gap-2">
            <ul className="flex flex-col divide-y divide-border rounded-md border border-border">
              {state.documents.map((doc) => (
                <li key={doc._id} className="flex flex-col gap-2 px-3 py-2">
                  <div className="flex items-start justify-between gap-3">
                    <code className="min-w-0 flex-1 overflow-hidden text-ellipsis whitespace-nowrap text-xs text-muted-foreground">
                      {JSON.stringify(doc)}
                    </code>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => (editingId === doc._id ? setEditingId(null) : startEdit(doc))}
                        className="rounded px-2 py-1 text-xs text-foreground hover:bg-muted"
                      >
                        {editingId === doc._id ? "Close" : "Edit"}
                      </button>
                      <TypedConfirmAction
                        resourceName={doc._id}
                        onConfirm={() => handleDelete(doc._id)}
                        pending={deletingId === doc._id}
                      />
                    </div>
                  </div>
                  {editingId === doc._id ? (
                    <div className="flex flex-col gap-2 border-t border-border pt-2">
                      <JsonEditor value={editText} onChange={setEditText} height="160px" />
                      <button
                        type="button"
                        onClick={handleSaveEdit}
                        disabled={saving}
                        className="w-fit rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
                      >
                        {saving ? "Saving…" : "Save"}
                      </button>
                    </div>
                  ) : null}
                </li>
              ))}
            </ul>
            {state.hasMore ? (
              <button
                type="button"
                onClick={() => load(state.documents[state.documents.length - 1]._id)}
                disabled={state.phase === "loading"}
                className="w-fit rounded-md border border-border px-3 py-1.5 text-xs text-foreground hover:bg-muted disabled:opacity-50"
              >
                {state.phase === "loading" ? "Loading…" : "Load more"}
              </button>
            ) : null}
          </div>
        )}
      </section>
    </div>
  );
}
