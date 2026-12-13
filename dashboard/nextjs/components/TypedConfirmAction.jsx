"use client";

import { useState } from "react";

/**
 * TypedConfirmAction is the shared "destructive action, confirmed by
 * typing the resource's own name" pattern docs/FRONTEND_DESIGN.md §4
 * calls for (ConfirmDestructiveAction) — used by Collections delete,
 * and reusable later by Indexes delete. Renders as a trigger button
 * that expands into an inline confirmation row rather than a modal
 * dialog, to keep this milestone's scope to the actual confirmation
 * mechanics (typed match required before the action is even
 * enabled) rather than a full dialog/portal/focus-trap component.
 */
export default function TypedConfirmAction({ resourceName, actionLabel = "Delete", onConfirm, pending = false }) {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");

  if (!open) {
    return (
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="rounded px-2 py-1 text-xs text-destructive hover:bg-destructive/10"
      >
        {actionLabel}
      </button>
    );
  }

  const matches = typed === resourceName;

  return (
    <div className="flex items-center gap-1.5">
      <input
        autoFocus
        value={typed}
        onChange={(e) => setTyped(e.target.value)}
        placeholder={`type "${resourceName}"`}
        className="w-36 rounded border border-border bg-background px-1.5 py-0.5 text-xs text-foreground outline-none focus:border-destructive"
      />
      <button
        type="button"
        disabled={!matches || pending}
        onClick={onConfirm}
        className="rounded bg-destructive px-2 py-1 text-xs font-medium text-destructive-foreground disabled:opacity-40"
      >
        Confirm
      </button>
      <button
        type="button"
        onClick={() => {
          setOpen(false);
          setTyped("");
        }}
        className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-muted"
      >
        Cancel
      </button>
    </div>
  );
}
