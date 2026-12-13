/**
 * ErrorBanner is the shared "a backend call failed" inline banner,
 * per docs/FRONTEND_DESIGN.md §5: shows the server's own structured
 * error code/message rather than a generic "something went wrong",
 * with an optional retry action for errors the caller considers
 * retryable (e.g. CodeUnavailable).
 */
export default function ErrorBanner({ code, message, onRetry }) {
  return (
    <div
      role="alert"
      className="flex items-center justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive"
    >
      <span>
        {code ? <span className="font-mono">{code}</span> : null}
        {code && message ? ": " : ""}
        {message || "An unexpected error occurred."}
      </span>
      {onRetry ? (
        <button
          type="button"
          onClick={onRetry}
          className="shrink-0 rounded border border-destructive/40 px-2 py-0.5 font-medium hover:bg-destructive/20"
        >
          Retry
        </button>
      ) : null}
    </div>
  );
}
