"use client";

import { useEffect, useState } from "react";
import ErrorBanner from "@/components/ErrorBanner";
import JsonEditor from "@/components/JsonEditor";
import ResultsView from "@/components/ResultsView";

const HISTORY_LIMIT = 10;
const DEFAULT_FILTER = "{\n  \n}";

/**
 * QueryExplorer: Monaco filter editor, a Run button that executes
 * Find (for results) and Explain with analyze=true (for real
 * server-measured execution stats, not a client-side approximation)
 * against the same filter, a results table with a raw-JSON toggle,
 * an EXPLAIN panel, and a client-side (per browser session, not
 * persisted — an explicit, documented MVP scope per
 * docs/FRONTEND_DESIGN.md §3.4) query history.
 */
export default function QueryExplorer({ database }) {
  const [collections, setCollections] = useState([]);
  const [collection, setCollection] = useState("");
  const [filterText, setFilterText] = useState(DEFAULT_FILTER);
  const [history, setHistory] = useState([]);
  const [state, setState] = useState({ phase: "idle", documents: [], explain: null, error: null });

  useEffect(() => {
    let cancelled = false;
    fetch(`/api/databases/${database}/collections`, { cache: "no-store" })
      .then((res) => res.json())
      .then((body) => {
        if (cancelled) return;
        const names = body.collections || [];
        setCollections(names);
        setCollection((c) => c || names[0] || "");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [database]);

  async function handleRun(e) {
    e?.preventDefault();
    let filter;
    try {
      filter = JSON.parse(filterText);
    } catch (err) {
      setState((s) => ({ ...s, error: { message: `invalid JSON filter: ${err.message}` } }));
      return;
    }
    if (!collection) return;

    setState((s) => ({ ...s, phase: "running", error: null }));
    const basePath = `/api/databases/${database}/collections/${encodeURIComponent(collection)}`;
    try {
      const [findRes, explainRes] = await Promise.all([
        fetch(`${basePath}/find`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ filter }),
        }),
        fetch(`${basePath}/explain`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ filter, analyze: true }),
        }),
      ]);
      const findBody = await findRes.json();
      if (!findRes.ok) throw findBody?.error || { message: `find failed with status ${findRes.status}` };
      const explainBody = await explainRes.json();
      if (!explainRes.ok) throw explainBody?.error || { message: `explain failed with status ${explainRes.status}` };

      setState({ phase: "done", documents: findBody.documents || [], explain: explainBody, error: null });
      setHistory((h) => [{ collection, filter: filterText, at: Date.now() }, ...h].slice(0, HISTORY_LIMIT));
    } catch (err) {
      setState((s) => ({ ...s, phase: "error", error: err }));
    }
  }

  function loadHistoryEntry(entry) {
    setCollection(entry.collection);
    setFilterText(entry.filter);
  }

  return (
    <div className="flex flex-col gap-4">
      <form onSubmit={handleRun} className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <select
            aria-label="Collection"
            value={collection}
            onChange={(e) => setCollection(e.target.value)}
            className="rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground"
          >
            {collections.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <button
            type="submit"
            disabled={state.phase === "running" || !collection}
            className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {state.phase === "running" ? "Running…" : "Run"}
          </button>
        </div>
        <JsonEditor value={filterText} onChange={setFilterText} height="140px" />
      </form>

      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} /> : null}

      {state.explain ? (
        <div className="rounded-md border border-border p-3 text-xs">
          <h2 className="mb-2 text-sm font-medium text-foreground">Explain</h2>
          <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-muted-foreground sm:grid-cols-4">
            <dt>Access path</dt>
            <dd className="font-mono text-foreground">{state.explain.accessPath}</dd>
            <dt>Documents examined</dt>
            <dd className="font-mono text-foreground">{state.explain.documentsExamined}</dd>
            <dt>Documents returned</dt>
            <dd className="font-mono text-foreground">{state.explain.documentsReturned}</dd>
            <dt>Duration</dt>
            <dd className="font-mono text-foreground">{(state.explain.durationMicros / 1000).toFixed(2)} ms</dd>
          </dl>
        </div>
      ) : null}

      {state.phase === "done" ? (
        <ResultsView documents={state.documents} emptyTitle="No matching documents" emptyDescription="Adjust the filter and run again." />
      ) : null}

      {history.length > 0 ? (
        <section className="flex flex-col gap-1.5">
          <h2 className="text-sm font-medium text-foreground">History</h2>
          <ul className="flex flex-col gap-1">
            {history.map((entry, i) => (
              <li key={i}>
                <button
                  type="button"
                  onClick={() => loadHistoryEntry(entry)}
                  className="w-full truncate rounded px-2 py-1 text-left font-mono text-xs text-muted-foreground hover:bg-muted"
                  title={entry.filter}
                >
                  {entry.collection}: {entry.filter.replace(/\s+/g, " ")}
                </button>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </div>
  );
}
