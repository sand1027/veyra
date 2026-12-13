"use client";

import { useEffect, useState } from "react";
import ErrorBanner from "@/components/ErrorBanner";
import JsonEditor from "@/components/JsonEditor";
import ResultsView from "@/components/ResultsView";

const STAGE_TEMPLATES = {
  $match: { $match: {} },
  $group: { $group: { _id: null } },
  $sort: { $sort: { field: 1 } },
  $limit: { $limit: 10 },
  $skip: { $skip: 0 },
  $project: { $project: {} },
  $unwind: { $unwind: "$field" },
  $count: { $count: "total" },
};
const DEFAULT_PIPELINE = "[\n  \n]";

/**
 * AggregationExplorer: a stage-by-stage builder (add/remove/reorder
 * stages, docs/FRONTEND_DESIGN.md §3.4) that stays in sync with one
 * underlying pipeline JSON document — the stage list below the
 * editor is parsed directly from the editor's own text, and every
 * builder action (add/remove/reorder) edits that same text, rather
 * than keeping two independent representations that could drift
 * apart.
 */
export default function AggregationExplorer({ database }) {
  const [collections, setCollections] = useState([]);
  const [collection, setCollection] = useState("");
  const [pipelineText, setPipelineText] = useState(DEFAULT_PIPELINE);
  const [state, setState] = useState({ phase: "idle", documents: [], error: null });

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

  let stages = null;
  let parseError = null;
  try {
    const parsed = JSON.parse(pipelineText);
    if (!Array.isArray(parsed)) throw new Error("pipeline must be a JSON array of stages");
    stages = parsed;
  } catch (err) {
    parseError = err.message;
  }

  function setStages(next) {
    setPipelineText(JSON.stringify(next, null, 2));
  }

  function addStage(stageName) {
    setStages([...(stages || []), STAGE_TEMPLATES[stageName]]);
  }
  function removeStage(i) {
    setStages(stages.filter((_, idx) => idx !== i));
  }
  function moveStage(i, dir) {
    const j = i + dir;
    if (j < 0 || j >= stages.length) return;
    const next = [...stages];
    [next[i], next[j]] = [next[j], next[i]];
    setStages(next);
  }

  async function handleRun(e) {
    e.preventDefault();
    if (!collection || !stages) return;
    setState({ phase: "running", documents: [], error: null });
    try {
      const res = await fetch(`/api/databases/${database}/collections/${encodeURIComponent(collection)}/aggregate`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ pipeline: stages }),
      });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "done", documents: body.documents || [], error: null });
    } catch (err) {
      setState({ phase: "error", documents: [], error: err });
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <form onSubmit={handleRun} className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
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
          <select
            aria-label="Add stage"
            value=""
            onChange={(e) => {
              if (e.target.value) addStage(e.target.value);
              e.target.value = "";
            }}
            className="rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground"
          >
            <option value="">+ add stage…</option>
            {Object.keys(STAGE_TEMPLATES).map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
          <button
            type="submit"
            disabled={state.phase === "running" || !collection || !stages}
            className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {state.phase === "running" ? "Running…" : "Run"}
          </button>
        </div>

        {stages && stages.length > 0 ? (
          <ol className="flex flex-col gap-1 text-xs">
            {stages.map((stage, i) => (
              <li key={i} className="flex items-center justify-between rounded border border-border px-2 py-1">
                <span className="font-mono text-foreground">{Object.keys(stage)[0]}</span>
                <span className="flex items-center gap-1 text-muted-foreground">
                  <button type="button" onClick={() => moveStage(i, -1)} disabled={i === 0} aria-label={`Move stage ${i + 1} up`} className="disabled:opacity-30">
                    ↑
                  </button>
                  <button type="button" onClick={() => moveStage(i, 1)} disabled={i === stages.length - 1} aria-label={`Move stage ${i + 1} down`} className="disabled:opacity-30">
                    ↓
                  </button>
                  <button type="button" onClick={() => removeStage(i)} aria-label={`Remove stage ${i + 1}`} className="hover:text-destructive">
                    remove
                  </button>
                </span>
              </li>
            ))}
          </ol>
        ) : null}

        <JsonEditor value={pipelineText} onChange={setPipelineText} height="200px" />
        {parseError ? <p className="text-xs text-destructive">Pipeline must be valid JSON: {parseError}</p> : null}
      </form>

      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} /> : null}

      {state.phase === "done" ? (
        <ResultsView documents={state.documents} emptyTitle="No results" emptyDescription="Adjust the pipeline and run again." />
      ) : null}
    </div>
  );
}
