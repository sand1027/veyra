"use client";

import { useState } from "react";
import EmptyState from "@/components/EmptyState";

/**
 * ResultsView is the shared "table + raw JSON toggle" results display
 * (docs/FRONTEND_DESIGN.md §3.4), used by Query Explorer and
 * Aggregation Explorer. Table columns are the union of every
 * returned document's top-level keys, since aggregation/query
 * results can have arbitrary, non-uniform shape — a generic
 * approach rather than a per-page hardcoded column list.
 */
export default function ResultsView({ documents, emptyTitle = "No results", emptyDescription }) {
  const [view, setView] = useState("table");
  const columns = Array.from(new Set(documents.flatMap((d) => Object.keys(d))));

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <h2 className="text-sm font-medium text-foreground">Results ({documents.length})</h2>
        <div className="flex overflow-hidden rounded-md border border-border text-xs">
          <button
            type="button"
            onClick={() => setView("table")}
            className={`px-2 py-1 ${view === "table" ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted"}`}
          >
            Table
          </button>
          <button
            type="button"
            onClick={() => setView("json")}
            className={`px-2 py-1 ${view === "json" ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted"}`}
          >
            Raw JSON
          </button>
        </div>
      </div>
      {documents.length === 0 ? (
        <EmptyState title={emptyTitle} description={emptyDescription} />
      ) : view === "json" ? (
        <pre className="overflow-auto rounded-md border border-border bg-muted/30 p-3 text-xs">
          {JSON.stringify(documents, null, 2)}
        </pre>
      ) : (
        <div className="overflow-auto rounded-md border border-border">
          <table className="w-full table-auto border-collapse text-sm">
            <thead>
              <tr className="border-b border-border text-left text-xs text-muted-foreground">
                {columns.map((c) => (
                  <th key={c} className="px-2 py-1.5 font-medium">
                    {c}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {documents.map((doc, i) => (
                <tr key={doc._id || i} className="border-b border-border last:border-0">
                  {columns.map((c) => (
                    <td key={c} className="px-2 py-1.5 font-mono text-xs text-foreground">
                      {c in doc ? JSON.stringify(doc[c]) : <span className="text-muted-foreground">—</span>}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
