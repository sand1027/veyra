/**
 * EmptyState is the shared "there is genuinely nothing here yet"
 * placeholder, distinct from loading and error per
 * docs/FRONTEND_DESIGN.md §5 — includes a next-action link/button
 * where one makes sense (e.g. "Create your first index"), rather than
 * a bare "No data" message.
 */
export default function EmptyState({ title, description, action }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-md border border-dashed border-border px-6 py-10 text-center">
      <p className="text-sm font-medium text-foreground">{title}</p>
      {description ? <p className="text-xs text-muted-foreground">{description}</p> : null}
      {action}
    </div>
  );
}
