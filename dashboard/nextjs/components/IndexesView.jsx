"use client";

import { useCallback, useEffect, useState } from "react";
import ErrorBanner from "@/components/ErrorBanner";
import EmptyState from "@/components/EmptyState";
import TypedConfirmAction from "@/components/TypedConfirmAction";

/**
 * IndexesView lists every index across database (each row shows its
 * own collection, per docs/FRONTEND_DESIGN.md §3.5/§2's "Indexes" top-
 * level nav item spanning the whole database) and creates/drops them.
 * Field picker supports compound key ordering as an ordered list of
 * field-name inputs (add/remove), not a comma-separated string, so
 * order is unambiguous.
 */
export default function IndexesView({ database }) {
  const [state, setState] = useState({ phase: "loading", indexes: [], error: null });
  const [collections, setCollections] = useState([]);
  const [form, setForm] = useState({ collection: "", name: "", fields: [""], unique: false });
  const [creating, setCreating] = useState(false);
  const [deletingKey, setDeletingKey] = useState(null);

  const load = useCallback(async () => {
    setState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch(`/api/databases/${database}/indexes`, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "loaded", indexes: body.indexes || [], error: null });
    } catch (err) {
      setState({ phase: "error", indexes: [], error: err });
    }
  }, [database]);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    let cancelled = false;
    fetch(`/api/databases/${database}/collections`, { cache: "no-store" })
      .then((res) => res.json())
      .then((body) => {
        if (!cancelled) {
          const names = body.collections || [];
          setCollections(names);
          setForm((f) => ({ ...f, collection: f.collection || names[0] || "" }));
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [database]);

  function updateField(i, value) {
    setForm((f) => ({ ...f, fields: f.fields.map((v, idx) => (idx === i ? value : v)) }));
  }
  function addField() {
    setForm((f) => ({ ...f, fields: [...f.fields, ""] }));
  }
  function removeField(i) {
    setForm((f) => ({ ...f, fields: f.fields.filter((_, idx) => idx !== i) }));
  }

  async function handleCreate(e) {
    e.preventDefault();
    const fields = form.fields.map((f) => f.trim()).filter(Boolean);
    if (!form.collection || !form.name.trim() || fields.length === 0) return;
    setCreating(true);
    try {
      const res = await fetch(`/api/databases/${database}/collections/${encodeURIComponent(form.collection)}/indexes`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: form.name.trim(), fields, unique: form.unique }),
      });
      const body = res.status === 201 ? null : await res.json().catch(() => null);
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setForm((f) => ({ ...f, name: "", fields: [""], unique: false }));
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setCreating(false);
    }
  }

  async function handleDelete(idx) {
    const key = `${idx.collection}/${idx.name}`;
    setDeletingKey(key);
    try {
      const res = await fetch(
        `/api/databases/${database}/collections/${encodeURIComponent(idx.collection)}/indexes/${encodeURIComponent(idx.name)}`,
        { method: "DELETE" },
      );
      if (!res.ok && res.status !== 204) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setDeletingKey(null);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <form onSubmit={handleCreate} className="flex flex-col gap-2 rounded-md border border-border p-3">
        <div className="flex flex-wrap items-center gap-2">
          <select
            aria-label="Collection"
            value={form.collection}
            onChange={(e) => setForm((f) => ({ ...f, collection: e.target.value }))}
            className="rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground"
          >
            {collections.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <input
            aria-label="Index name"
            placeholder="Index name"
            value={form.name}
            onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
            className="w-40 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none focus:border-primary"
          />
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <input
              type="checkbox"
              checked={form.unique}
              onChange={(e) => setForm((f) => ({ ...f, unique: e.target.checked }))}
            />
            Unique
          </label>
        </div>
        <div className="flex flex-col gap-1.5">
          {form.fields.map((value, i) => (
            <div key={i} className="flex items-center gap-1.5">
              <span className="w-4 text-xs text-muted-foreground">{i + 1}</span>
              <input
                aria-label={`Field ${i + 1}`}
                value={value}
                onChange={(e) => updateField(i, e.target.value)}
                placeholder="field name"
                className="w-48 rounded-md border border-border bg-background px-2 py-1 text-sm text-foreground outline-none focus:border-primary"
              />
              {form.fields.length > 1 ? (
                <button type="button" onClick={() => removeField(i)} className="text-xs text-muted-foreground hover:text-destructive">
                  remove
                </button>
              ) : null}
            </div>
          ))}
          <button type="button" onClick={addField} className="w-fit text-xs text-primary hover:underline">
            + add field
          </button>
        </div>
        <button
          type="submit"
          disabled={creating || !collections.length}
          className="w-fit rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
        >
          {creating ? "Creating…" : "Create index"}
        </button>
      </form>

      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} onRetry={load} /> : null}

      {state.phase === "loading" ? (
        <div className="flex flex-col gap-2" role="status" aria-label="Loading indexes">
          {[0, 1].map((i) => (
            <div key={i} className="h-9 animate-pulse rounded-md bg-muted" />
          ))}
        </div>
      ) : state.indexes.length === 0 ? (
        <EmptyState title="No indexes yet" description="Create your first index above." />
      ) : (
        <table className="w-full table-fixed border-collapse text-sm">
          <thead>
            <tr className="border-b border-border text-left text-xs text-muted-foreground">
              <th className="py-1.5 font-medium">Name</th>
              <th className="py-1.5 font-medium">Collection</th>
              <th className="py-1.5 font-medium">Fields</th>
              <th className="py-1.5 font-medium">Unique</th>
              <th className="py-1.5 font-medium">Status</th>
              <th className="py-1.5 font-medium">Entries</th>
              <th className="py-1.5 font-medium">Used</th>
              <th className="py-1.5 font-medium" />
            </tr>
          </thead>
          <tbody>
            {state.indexes.map((idx) => (
              <tr key={`${idx.collection}/${idx.name}`} className="border-b border-border last:border-0">
                <td className="py-1.5 font-mono text-xs text-foreground">{idx.name}</td>
                <td className="py-1.5 font-mono text-xs text-foreground">{idx.collection}</td>
                <td className="py-1.5 text-xs text-muted-foreground">
                  {idx.fields.map((f) => (
                    <span key={f} className="mr-1 inline-block rounded border border-border px-1.5 py-0.5">
                      {f}
                    </span>
                  ))}
                </td>
                <td className="py-1.5 text-xs text-muted-foreground">{idx.unique ? "yes" : "no"}</td>
                <td className="py-1.5 text-xs text-muted-foreground">{idx.status}</td>
                <td className="py-1.5 text-xs text-muted-foreground">{idx.entryCount}</td>
                <td className="py-1.5 text-xs text-muted-foreground">{idx.useCount}</td>
                <td className="py-1.5 text-right">
                  <TypedConfirmAction
                    resourceName={idx.name}
                    onConfirm={() => handleDelete(idx)}
                    pending={deletingKey === `${idx.collection}/${idx.name}`}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
