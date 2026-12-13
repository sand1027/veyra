import { cn } from "@/lib/cn";

/**
 * StatusBadge is the single shared status/state indicator used across
 * every page that shows a lifecycle or health value (Overview, future
 * Databases/Replication/Backups pages), per docs/FRONTEND_DESIGN.md §4.
 * Adding a new status value anywhere in the app means adding one entry
 * to STATUS_STYLES, not inventing a new badge component.
 */
const STATUS_STYLES = {
  ok: "bg-success/15 text-success border-success/30",
  healthy: "bg-success/15 text-success border-success/30",
  running: "bg-success/15 text-success border-success/30",
  unavailable: "bg-destructive/15 text-destructive border-destructive/30",
  unhealthy: "bg-destructive/15 text-destructive border-destructive/30",
  failed: "bg-destructive/15 text-destructive border-destructive/30",
  unknown: "bg-muted text-muted-foreground border-border",
};

export default function StatusBadge({ status, label }) {
  const normalized = (status || "unknown").toLowerCase();
  const style = STATUS_STYLES[normalized] || STATUS_STYLES.unknown;

  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium",
        style,
      )}
      data-status={normalized}
    >
      <span className="h-1.5 w-1.5 rounded-full bg-current" aria-hidden="true" />
      {label || normalized}
    </span>
  );
}
