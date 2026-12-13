import { cookies } from "next/headers";

/**
 * Server-side session cookie handling. The dashboard has no control
 * plane of its own (docs/IMPLEMENTATION_CHECKLIST.md's dashboard-
 * wiring notes) — "logging in" means obtaining a veyra-server admin
 * session token (POST /admin/v1/login, internal/server/admin_http.go)
 * and holding onto it for subsequent backend calls. The token lives in
 * one httpOnly cookie, server-side only; it is never sent to or
 * readable by browser JavaScript, matching the same "never expose a
 * credential to the browser" rule lib/api.js already follows for the
 * backend base URL.
 */
const COOKIE_NAME = "veyra_session";

/**
 * writeSession sets the session cookie after a successful login.
 * Must be called from a Route Handler or Server Action (where
 * next/headers' cookies() is mutable), not a Server Component render.
 */
export async function writeSession(session) {
  const store = await cookies();
  store.set(COOKIE_NAME, JSON.stringify(session), {
    httpOnly: true,
    sameSite: "lax",
    secure: process.env.NODE_ENV === "production",
    path: "/",
    // Mirrors the backend's own session TTL (auth.DefaultSessionTTL,
    // 24h) — the cookie should never outlive the token it carries.
    maxAge: 24 * 60 * 60,
  });
}

/**
 * readSession returns the current session ({token, database, username,
 * role}) or null if there isn't one / it's malformed. Safe to call
 * from a Server Component.
 */
export async function readSession() {
  const store = await cookies();
  const raw = store.get(COOKIE_NAME)?.value;
  if (!raw) return null;
  try {
    const session = JSON.parse(raw);
    if (!session?.token) return null;
    return session;
  } catch {
    return null;
  }
}

/**
 * clearSession removes the session cookie (logout). Must be called
 * from a Route Handler or Server Action.
 */
export async function clearSession() {
  const store = await cookies();
  store.delete(COOKIE_NAME);
}

export const SESSION_COOKIE_NAME = COOKIE_NAME;
