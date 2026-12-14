"use client";

import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import ErrorBanner from "@/components/ErrorBanner";
import EmptyState from "@/components/EmptyState";
import JsonEditor from "@/components/JsonEditor";
import TypedConfirmAction from "@/components/TypedConfirmAction";
import Dropdown from "@/components/Dropdown";

const PAGE_SIZE = 50;
const EXPORT_PAGE_SIZE = 500;
const DEFAULT_FILTER = "{}";

function isPlainObject(v) {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}

/** Renders one JSON value as a valid Go composite literal
 * (map[string]interface{}{...} / []interface{}{...} / the JSON
 * literal itself for a scalar) — used by goCodeSnippet below so
 * "Export Code" produces filter syntax that actually compiles,
 * including for a nested operator filter like {"age": {"$gt": 20}},
 * not just a flat one. */
function valueToGoLiteral(v) {
  if (isPlainObject(v)) {
    const entries = Object.keys(v)
      .map((k) => `"${k}": ${valueToGoLiteral(v[k])}`)
      .join(", ");
    return `map[string]interface{}{${entries}}`;
  }
  if (Array.isArray(v)) {
    return `[]interface{}{${v.map(valueToGoLiteral).join(", ")}}`;
  }
  return JSON.stringify(v);
}

/** Renders filter as a veyra.Filter{...} Go composite literal, for
 * the Document Explorer's "Export Code" action (sdk/go is this
 * project's real, only data-plane SDK — see docs/API_AND_SDK_SPEC.md
 * §8 — so this generates an accurate snippet against it, not a
 * fabricated driver that doesn't exist). */
function filterToGoLiteral(filter) {
  const keys = Object.keys(filter || {});
  if (keys.length === 0) return "veyra.Filter{}";
  const entries = keys.map((k) => `"${k}": ${valueToGoLiteral(filter[k])}`).join(", ");
  return `veyra.Filter{${entries}}`;
}

/** Triggers a browser download of data (any JSON-serializable value)
 * as filename — used by both Export Data menu items. */
function downloadJSON(data, filename) {
  const blob = new Blob([JSON.stringify(data, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

/**
 * DocumentExplorer: a filter bar (single-line, same pattern as Query
 * Explorer — type a filter and click Find, e.g. {"_id": "..."} to
 * look up one document by id) above a real table of documents
 * (columns are the union of every loaded document's top-level keys,
 * same approach ResultsView uses for query/aggregation results),
 * plus inline insert/edit JSON editors and typed-confirm delete.
 * Pagination follows the wire protocol's own cursor convention
 * (resumeAfterId, API_AND_SDK_SPEC.md §6): "Load more" resumes after
 * the last loaded document's _id rather than a plain page-number
 * offset; changing the filter always restarts from the first page.
 */
export default function DocumentExplorer({ database, collection }) {
  const [state, setState] = useState({ phase: "loading", documents: [], hasMore: false, error: null });
  const [filterText, setFilterText] = useState(DEFAULT_FILTER);
  const [appliedFilter, setAppliedFilter] = useState({});
  const [newDocText, setNewDocText] = useState('{\n  \n}');
  const [inserting, setInserting] = useState(false);
  const [editingId, setEditingId] = useState(null);
  const [editText, setEditText] = useState("");
  const [saving, setSaving] = useState(false);
  const [deletingId, setDeletingId] = useState(null);
  const [exporting, setExporting] = useState(false);
  const [importing, setImporting] = useState(false);
  const [bulkPanel, setBulkPanel] = useState(null); // null | "update" | "delete"
  const [bulkSetText, setBulkSetText] = useState("{\n  \n}");
  const [bulkUnsetText, setBulkUnsetText] = useState("");
  const [bulkApplying, setBulkApplying] = useState(false);
  const [codeOpen, setCodeOpen] = useState(false);

  const insertSectionRef = useRef(null);
  const fileInputRef = useRef(null);

  const basePath = `/api/databases/${database}/collections/${encodeURIComponent(collection)}`;

  const load = useCallback(
    async (filter, resumeAfterId) => {
      setState((s) => ({ ...s, phase: "loading", error: null }));
      try {
        const res = await fetch(`${basePath}/find`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            filter,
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
    load({});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [basePath]);

  function handleFind(e) {
    e?.preventDefault();
    let filter;
    try {
      filter = JSON.parse(filterText || "{}");
    } catch (err) {
      setState((s) => ({ ...s, error: { message: `invalid JSON filter: ${err.message}` } }));
      return;
    }
    setAppliedFilter(filter);
    load(filter);
  }

  function handleResetFilter() {
    setFilterText(DEFAULT_FILTER);
    setAppliedFilter({});
    load({});
  }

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
      await load(appliedFilter);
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
      await load(appliedFilter);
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
      await load(appliedFilter);
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setDeletingId(null);
    }
  }

  /** Fetches every document matching filter, paging through the find
   * endpoint's own cursor until exhausted — used by both export
   * actions, which need the whole matching set, not just the one
   * page currently rendered on screen. */
  const fetchAllMatching = useCallback(
    async (filter) => {
      const all = [];
      let resumeAfterId;
      for (;;) {
        const res = await fetch(`${basePath}/find`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            filter,
            sort: [{ field: "_id" }],
            limit: EXPORT_PAGE_SIZE,
            ...(resumeAfterId ? { resumeAfterId } : {}),
          }),
        });
        const body = await res.json();
        if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
        const docs = body.documents || [];
        all.push(...docs);
        if (docs.length < EXPORT_PAGE_SIZE) break;
        resumeAfterId = docs[docs.length - 1]._id;
      }
      return all;
    },
    [basePath],
  );

  async function handleExport(filter, suffix) {
    setExporting(true);
    try {
      const docs = await fetchAllMatching(filter);
      downloadJSON(docs, `${collection}-${suffix}.json`);
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setExporting(false);
    }
  }

  function handleImportFileChosen(e) {
    const file = e.target.files?.[0];
    e.target.value = ""; // allow re-choosing the same file later
    if (!file) return;
    setImporting(true);
    const reader = new FileReader();
    reader.onload = async () => {
      try {
        const parsed = JSON.parse(reader.result);
        const documents = Array.isArray(parsed) ? parsed : [parsed];
        const res = await fetch(`${basePath}/documents/bulk`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ documents, ordered: false }),
        });
        const body = await res.json();
        if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
        await load(appliedFilter);
        if (body.errors && Object.keys(body.errors).length > 0) {
          setState((s) => ({
            ...s,
            error: { message: `Imported ${body.insertedIds?.length || 0} document(s); ${Object.keys(body.errors).length} failed (e.g. duplicate _id).` },
          }));
        }
      } catch (err) {
        setState((s) => ({ ...s, error: err instanceof SyntaxError ? { message: `invalid JSON file: ${err.message}` } : err }));
      } finally {
        setImporting(false);
      }
    };
    reader.onerror = () => {
      setImporting(false);
      setState((s) => ({ ...s, error: { message: "could not read the chosen file" } }));
    };
    reader.readAsText(file);
  }

  async function handleBulkUpdateApply() {
    setBulkApplying(true);
    try {
      const set = JSON.parse(bulkSetText || "{}");
      const unset = bulkUnsetText
        .split(",")
        .map((f) => f.trim())
        .filter(Boolean);
      const res = await fetch(`${basePath}/documents`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ filter: appliedFilter, set, unset: unset.length > 0 ? unset : undefined }),
      });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setBulkPanel(null);
      setBulkSetText("{\n  \n}");
      setBulkUnsetText("");
      await load(appliedFilter);
    } catch (err) {
      setState((s) => ({ ...s, error: err instanceof SyntaxError ? { message: `invalid JSON: ${err.message}` } : err }));
    } finally {
      setBulkApplying(false);
    }
  }

  async function handleBulkDeleteApply() {
    setBulkApplying(true);
    try {
      const res = await fetch(`${basePath}/documents`, {
        method: "DELETE",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ filter: appliedFilter }),
      });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setBulkPanel(null);
      await load(appliedFilter);
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setBulkApplying(false);
    }
  }

  const goCodeSnippet = useMemo(() => {
    return [
      `// go get veyra/sdk/go`,
      `db := client.Database("${database}")`,
      `cursor, err := db.Collection("${collection}").Find(ctx, ${filterToGoLiteral(appliedFilter)})`,
      `if err != nil {`,
      `\treturn err`,
      `}`,
      `defer cursor.Close(ctx)`,
    ].join("\n");
  }, [database, collection, appliedFilter]);

  const columns = Array.from(new Set(state.documents.flatMap((d) => Object.keys(d))));

  return (
    <div className="flex flex-col gap-6">
      <section className="flex flex-col gap-2">
        <form onSubmit={handleFind} className="flex items-center gap-2">
          <input
            aria-label="Filter"
            value={filterText}
            onChange={(e) => setFilterText(e.target.value)}
            placeholder='{ field: "value" } — e.g. { "_id": "..." } to look up one document'
            className="flex-1 rounded-md border border-border bg-background px-3 py-1.5 font-mono text-sm text-foreground outline-none focus:border-primary"
          />
          <button
            type="button"
            onClick={handleResetFilter}
            className="shrink-0 rounded-md border border-border px-3 py-1.5 text-sm text-foreground hover:bg-muted"
          >
            Reset
          </button>
          <button
            type="submit"
            disabled={state.phase === "loading"}
            className="shrink-0 rounded-md bg-primary px-4 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {state.phase === "loading" ? "Finding…" : "Find"}
          </button>
        </form>

        <div className="flex flex-wrap items-center gap-2">
          <input
            ref={fileInputRef}
            type="file"
            accept=".json,application/json"
            onChange={handleImportFileChosen}
            className="hidden"
            aria-label="Import JSON file"
          />
          <Dropdown
            label="Add Data"
            variant="primary"
            items={[
              {
                label: "Insert document",
                onClick: () => insertSectionRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }),
              },
              {
                label: importing ? "Importing…" : "Import JSON file",
                disabled: importing,
                onClick: () => fileInputRef.current?.click(),
              },
            ]}
          />
          <Dropdown
            label="Bulk"
            items={[
              { label: "Bulk update", onClick: () => setBulkPanel("update") },
              { label: "Bulk delete", onClick: () => setBulkPanel("delete") },
            ]}
          />
          <Dropdown
            label="Export Data"
            items={[
              {
                label: exporting ? "Exporting…" : "Export query results",
                disabled: exporting,
                onClick: () => handleExport(appliedFilter, "query-results"),
              },
              {
                label: exporting ? "Exporting…" : "Export the full collection",
                disabled: exporting,
                onClick: () => handleExport({}, "full-collection"),
              },
            ]}
          />
          <button
            type="button"
            onClick={() => setCodeOpen((o) => !o)}
            aria-expanded={codeOpen}
            className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted"
          >
            Export Code
          </button>
        </div>

        {bulkPanel === "update" ? (
          <div className="flex flex-col gap-2 rounded-md border border-border bg-muted/20 p-3">
            <p className="text-xs text-muted-foreground">
              Applies to every document currently matching the filter above — type &quot;{collection}&quot; to
              confirm.
            </p>
            <label className="flex flex-col gap-1 text-xs text-muted-foreground">
              Set fields
              <JsonEditor value={bulkSetText} onChange={setBulkSetText} height="100px" />
            </label>
            <label className="flex flex-col gap-1 text-xs text-muted-foreground">
              Unset fields (comma-separated)
              <input
                aria-label="Unset fields"
                value={bulkUnsetText}
                onChange={(e) => setBulkUnsetText(e.target.value)}
                placeholder="field1, field2"
                className="rounded border border-border bg-background px-2 py-1 font-mono text-xs text-foreground outline-none focus:border-primary"
              />
            </label>
            <div className="flex items-center gap-2">
              <TypedConfirmAction
                resourceName={collection}
                actionLabel="Apply bulk update"
                onConfirm={handleBulkUpdateApply}
                pending={bulkApplying}
              />
              <button type="button" onClick={() => setBulkPanel(null)} className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-muted">
                Cancel
              </button>
            </div>
          </div>
        ) : null}

        {bulkPanel === "delete" ? (
          <div className="flex flex-col gap-2 rounded-md border border-destructive/30 bg-destructive/10 p-3">
            <p className="text-xs text-destructive">
              This deletes every document currently matching the filter above — type &quot;{collection}&quot; to
              confirm.
            </p>
            <div className="flex items-center gap-2">
              <TypedConfirmAction
                resourceName={collection}
                actionLabel="Apply bulk delete"
                onConfirm={handleBulkDeleteApply}
                pending={bulkApplying}
              />
              <button type="button" onClick={() => setBulkPanel(null)} className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-muted">
                Cancel
              </button>
            </div>
          </div>
        ) : null}

        {codeOpen ? (
          <div className="flex flex-col gap-2 rounded-md border border-border bg-muted/20 p-3">
            <div className="flex items-center justify-between">
              <p className="text-xs text-muted-foreground">Go SDK (sdk/go) snippet for the filter above</p>
              <button
                type="button"
                onClick={() => navigator.clipboard?.writeText(goCodeSnippet)}
                className="rounded border border-border px-2 py-1 text-xs text-foreground hover:bg-muted"
              >
                Copy
              </button>
            </div>
            <pre className="overflow-auto rounded border border-border bg-background p-2 text-xs text-foreground">{goCodeSnippet}</pre>
          </div>
        ) : null}
      </section>

      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} onRetry={() => load(appliedFilter)} /> : null}

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-medium text-foreground">Documents{state.phase === "loaded" ? ` (${state.documents.length})` : ""}</h2>
        {state.phase === "loading" && state.documents.length === 0 ? (
          <div className="flex flex-col gap-2" role="status" aria-label="Loading documents">
            {[0, 1, 2].map((i) => (
              <div key={i} className="h-10 animate-pulse rounded-md bg-muted" />
            ))}
          </div>
        ) : state.documents.length === 0 ? (
          <EmptyState
            title="No documents yet"
            description={
              Object.keys(appliedFilter).length > 0
                ? "No documents match this filter. Reset it to see every document again."
                : "Insert your first document below."
            }
          />
        ) : (
          <div className="flex flex-col gap-2">
            <div className="overflow-auto rounded-md border border-border">
              <table className="w-full table-auto border-collapse text-sm">
                <thead>
                  <tr className="border-b border-border text-left text-xs text-muted-foreground">
                    {columns.map((c) => (
                      <th key={c} className="px-2 py-1.5 font-medium">
                        {c}
                      </th>
                    ))}
                    <th className="px-2 py-1.5 font-medium" />
                  </tr>
                </thead>
                <tbody>
                  {state.documents.map((doc) => (
                    <Fragment key={doc._id}>
                      <tr className="border-b border-border last:border-0">
                        {columns.map((c) => (
                          <td key={c} className="px-2 py-1.5 font-mono text-xs text-foreground">
                            {c in doc ? JSON.stringify(doc[c]) : <span className="text-muted-foreground">—</span>}
                          </td>
                        ))}
                        <td className="px-2 py-1.5 text-right">
                          <div className="flex items-center justify-end gap-1.5">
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
                        </td>
                      </tr>
                      {editingId === doc._id ? (
                        <tr className="border-b border-border bg-muted/20 last:border-0">
                          <td colSpan={columns.length + 1} className="p-3">
                            <div className="flex flex-col gap-2">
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
                          </td>
                        </tr>
                      ) : null}
                    </Fragment>
                  ))}
                </tbody>
              </table>
            </div>
            {state.hasMore ? (
              <button
                type="button"
                onClick={() => load(appliedFilter, state.documents[state.documents.length - 1]._id)}
                disabled={state.phase === "loading"}
                className="w-fit rounded-md border border-border px-3 py-1.5 text-xs text-foreground hover:bg-muted disabled:opacity-50"
              >
                {state.phase === "loading" ? "Loading…" : "Load more"}
              </button>
            ) : null}
          </div>
        )}
      </section>

      <section ref={insertSectionRef} className="flex flex-col gap-2 border-t border-border pt-4">
        <div>
          <h2 className="text-sm font-medium text-foreground">Insert a new document</h2>
          <p className="text-xs text-muted-foreground">
            Type or paste a JSON document below, then click Insert to add it to &quot;{collection}&quot;. An _id is
            generated automatically if you don&apos;t include one.
          </p>
        </div>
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
    </div>
  );
}
