"use client";

import { useEffect, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import ErrorBanner from "@/components/ErrorBanner";
import ResultsView from "@/components/ResultsView";

const HISTORY_LIMIT = 10;
const DEFAULT_FILTER = "{}";

/**
 * QueryExplorer, redesigned after MongoDB Compass's own query bar
 * (a single-line filter field with Find/Explain/Reset/Options next to
 * it, results below) rather than a tall Monaco JSON box above the
 * results — per explicit request, with Compass as the reference. A
 * single-line <input> is enough for a filter (most filters are one
 * line of JSON anyway; the Monaco box's multi-line affordance was
 * never actually needed here), so no editor widget at all, just a
 * plain text input with the same JSON.parse validation as before.
 *
 * Compass's "Options" disclosure (sort/project/skip/limit/collation)
 * is reduced here to the fields the admin API's FindRequest actually
 * supports: one sort key, a comma-separated projection field list,
 * skip, and limit — collapsed by default, matching Compass's own
 * default-collapsed Options.
 */
export default function QueryExplorer({ database }) {
  const [collections, setCollections] = useState([]);
  const [collection, setCollection] = useState("");
  const [filterText, setFilterText] = useState(DEFAULT_FILTER);
  const [optionsOpen, setOptionsOpen] = useState(false);
  const [sortField, setSortField] = useState("");
  const [sortDescending, setSortDescending] = useState(false);
  const [projectionFields, setProjectionFields] = useState("");
  const [projectionInclude, setProjectionInclude] = useState(true);
  const [skip, setSkip] = useState("");
  const [limit, setLimit] = useState("");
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

  function buildRequestBody() {
    const filter = JSON.parse(filterText || "{}");
    const body = { filter };
    if (sortField.trim()) {
      body.sort = [{ field: sortField.trim(), descending: sortDescending }];
    }
    const fields = projectionFields
      .split(",")
      .map((f) => f.trim())
      .filter(Boolean);
    if (fields.length > 0) {
      body.projection = { include: projectionInclude, fields };
    }
    if (skip !== "") body.skip = Number(skip);
    if (limit !== "") body.limit = Number(limit);
    return body;
  }

  function handleReset() {
    setFilterText(DEFAULT_FILTER);
    setSortField("");
    setSortDescending(false);
    setProjectionFields("");
    setProjectionInclude(true);
    setSkip("");
    setLimit("");
    setState({ phase: "idle", documents: [], explain: null, error: null });
  }

  async function handleRun(e) {
    e?.preventDefault();
    let body;
    try {
      body = buildRequestBody();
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
          body: JSON.stringify(body),
        }),
        fetch(`${basePath}/explain`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ...body, analyze: true }),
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
    <div className="flex flex-col gap-3">
      <form onSubmit={handleRun} className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <select
            aria-label="Collection"
            value={collection}
            onChange={(e) => setCollection(e.target.value)}
            className="shrink-0 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground"
          >
            {collections.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <input
            aria-label="Filter"
            value={filterText}
            onChange={(e) => setFilterText(e.target.value)}
            placeholder="{ field: 'value' }"
            className="flex-1 rounded-md border border-border bg-background px-3 py-1.5 font-mono text-sm text-foreground outline-none focus:border-primary"
          />
          <button
            type="button"
            onClick={() => setOptionsOpen((o) => !o)}
            aria-expanded={optionsOpen}
            className="flex shrink-0 items-center gap-1 rounded-md border border-border px-2 py-1.5 text-sm text-foreground hover:bg-muted"
          >
            Options
            {optionsOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
          </button>
          <button
            type="button"
            onClick={handleReset}
            className="shrink-0 rounded-md border border-border px-3 py-1.5 text-sm text-foreground hover:bg-muted"
          >
            Reset
          </button>
          <button
            type="submit"
            disabled={state.phase === "running" || !collection}
            className="shrink-0 rounded-md bg-primary px-4 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {state.phase === "running" ? "Finding…" : "Find"}
          </button>
        </div>

        {optionsOpen ? (
          <div className="flex flex-wrap items-end gap-3 rounded-md border border-border bg-muted/20 p-3 text-xs">
            <label className="flex flex-col gap-1 text-muted-foreground">
              Sort field
              <input
                aria-label="Sort field"
                value={sortField}
                onChange={(e) => setSortField(e.target.value)}
                placeholder="e.g. createdAt"
                className="w-36 rounded border border-border bg-background px-2 py-1 font-mono text-foreground outline-none focus:border-primary"
              />
            </label>
            <label className="flex items-center gap-1.5 pb-1.5 text-muted-foreground">
              <input type="checkbox" checked={sortDescending} onChange={(e) => setSortDescending(e.target.checked)} />
              Descending
            </label>
            <label className="flex flex-col gap-1 text-muted-foreground">
              Project fields
              <input
                aria-label="Project fields"
                value={projectionFields}
                onChange={(e) => setProjectionFields(e.target.value)}
                placeholder="field1, field2"
                className="w-44 rounded border border-border bg-background px-2 py-1 font-mono text-foreground outline-none focus:border-primary"
              />
            </label>
            <label className="flex flex-col gap-1 text-muted-foreground">
              Mode
              <select
                aria-label="Projection mode"
                value={projectionInclude ? "include" : "exclude"}
                onChange={(e) => setProjectionInclude(e.target.value === "include")}
                className="rounded border border-border bg-background px-2 py-1 text-foreground"
              >
                <option value="include">Include</option>
                <option value="exclude">Exclude</option>
              </select>
            </label>
            <label className="flex flex-col gap-1 text-muted-foreground">
              Skip
              <input
                aria-label="Skip"
                type="number"
                min="0"
                value={skip}
                onChange={(e) => setSkip(e.target.value)}
                className="w-20 rounded border border-border bg-background px-2 py-1 font-mono text-foreground outline-none focus:border-primary"
              />
            </label>
            <label className="flex flex-col gap-1 text-muted-foreground">
              Limit
              <input
                aria-label="Limit"
                type="number"
                min="0"
                value={limit}
                onChange={(e) => setLimit(e.target.value)}
                className="w-20 rounded border border-border bg-background px-2 py-1 font-mono text-foreground outline-none focus:border-primary"
              />
            </label>
          </div>
        ) : null}
      </form>

      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} /> : null}

      {state.explain ? (
        <div className="flex flex-wrap items-center gap-x-6 gap-y-1 rounded-md border border-border px-3 py-2 text-xs text-muted-foreground">
          <span>
            Access path <span className="font-mono text-foreground">{state.explain.accessPath}</span>
          </span>
          <span>
            Examined <span className="font-mono text-foreground">{state.explain.documentsExamined}</span>
          </span>
          <span>
            Returned <span className="font-mono text-foreground">{state.explain.documentsReturned}</span>
          </span>
          <span>
            Duration <span className="font-mono text-foreground">{(state.explain.durationMicros / 1000).toFixed(2)} ms</span>
          </span>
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
