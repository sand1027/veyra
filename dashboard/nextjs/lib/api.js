/**
 * Server-side client for veyra-server's administrative HTTP API
 * (internal/protocol/admin on the backend). Used only inside Next.js
 * route handlers (app/api/**\/route.js) and server components — never
 * imported into a "use client" component, so the backend base URL
 * (which may differ between the Next.js server's network location and
 * the browser's) never needs to be exposed to the browser.
 *
 * Per docs/FRONTEND_DESIGN.md: every number displayed in the dashboard
 * must come from a real backend call. This module has no fallback to
 * fabricated data — a failed call surfaces as an error the caller must
 * handle, never as a plausible-looking default value.
 */

const DEFAULT_BASE_URL = "http://127.0.0.1:8080";

export function backendBaseUrl() {
  return process.env.VEYRA_API_BASE_URL || DEFAULT_BASE_URL;
}

/**
 * ApiError carries the HTTP status and parsed backend error body (if
 * any), so callers can distinguish e.g. a connectivity failure from a
 * structured 4xx error response.
 */
export class ApiError extends Error {
  constructor(message, { status, body } = {}) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }
}

/**
 * fetchBackend calls `${backendBaseUrl()}${path}` with a bounded timeout
 * and no-store caching (operational/status data must never be served
 * stale from Next.js's fetch cache). Throws ApiError on any non-2xx
 * response or network/timeout failure.
 */
export async function fetchBackend(path, { timeoutMs = 3000, ...init } = {}) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);

  try {
    const res = await fetch(`${backendBaseUrl()}${path}`, {
      ...init,
      signal: controller.signal,
      cache: "no-store",
    });

    const contentType = res.headers.get("content-type") || "";
    const body = contentType.includes("application/json")
      ? await res.json().catch(() => null)
      : await res.text().catch(() => null);

    if (!res.ok) {
      throw new ApiError(`backend request to ${path} failed with status ${res.status}`, {
        status: res.status,
        body,
      });
    }

    return body;
  } catch (err) {
    if (err instanceof ApiError) throw err;
    if (err.name === "AbortError") {
      throw new ApiError(`backend request to ${path} timed out after ${timeoutMs}ms`, {
        status: 0,
      });
    }
    throw new ApiError(`backend request to ${path} failed: ${err.message}`, { status: 0 });
  } finally {
    clearTimeout(timer);
  }
}

export async function getHealth() {
  return fetchBackend("/healthz");
}

export async function getReadiness() {
  return fetchBackend("/readyz");
}

export async function getVersion() {
  return fetchBackend("/version");
}

/**
 * login calls the backend's admin login (internal/server/admin_http.go
 * POST /admin/v1/login) directly — the one call this module makes
 * before any session exists, so it can't go through
 * fetchBackendAuthed below.
 */
export async function login({ database, username, password }) {
  return fetchBackend("/admin/v1/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ database, username, password }),
  });
}

/**
 * logout revokes a session token. Never throws on the backend call
 * failing — logging out is best-effort from the browser's point of
 * view; the cookie is cleared regardless (see app/api/logout/route.js).
 */
export async function logout(token) {
  try {
    await fetchBackend("/admin/v1/logout", {
      method: "POST",
      headers: { Authorization: `Bearer ${token}` },
    });
  } catch {
    // best-effort, see doc comment
  }
}

/**
 * fetchBackendAuthed is fetchBackend plus the session's bearer token
 * — what every admin/v1 call beyond login needs. Takes the session
 * explicitly (rather than reading the cookie itself) so callers that
 * already fetched the session via lib/session.js's readSession don't
 * pay for a second cookie read, and so this module stays usable from
 * contexts (tests) that construct a session without going through
 * next/headers at all.
 */
export async function fetchBackendAuthed(session, path, { headers, ...init } = {}) {
  return fetchBackend(path, {
    ...init,
    headers: { ...headers, Authorization: `Bearer ${session.token}` },
  });
}

/**
 * backendRequest is fetchBackend's "never throw, always return the
 * real status" twin — used by lib/adminProxy.js, which must forward
 * the backend's exact status code (201 Created, 204 No Content, 404,
 * 409, ...) back to the browser rather than collapsing every
 * response into either "the parsed body" or "a thrown ApiError" the
 * way every other caller in this module wants.
 */
export async function backendRequest(path, { timeoutMs = 5000, ...init } = {}) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const res = await fetch(`${backendBaseUrl()}${path}`, { ...init, signal: controller.signal, cache: "no-store" });
    const contentType = res.headers.get("content-type") || "";
    const body = contentType.includes("application/json")
      ? await res.json().catch(() => null)
      : await res.text().catch(() => null);
    return { status: res.status, body };
  } catch (err) {
    const message = err.name === "AbortError" ? `request to ${path} timed out after ${timeoutMs}ms` : String(err?.message || err);
    return { status: 0, body: { error: { code: "unavailable", message } } };
  } finally {
    clearTimeout(timer);
  }
}
