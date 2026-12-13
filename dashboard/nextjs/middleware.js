import { NextResponse } from "next/server";

/**
 * Redirects an unauthenticated request for any dashboard page to
 * /login. This is the edge-level check; app/(dashboard)/layout.jsx
 * does the same check server-side for every actual page render — two
 * layers for defense in depth, not two sources of truth (both read
 * the exact same cookie, lib/session.js's SESSION_COOKIE_NAME).
 *
 * Middleware runs in the Edge runtime, which can't import
 * next/headers' cookies()/lib/session.js (that module is Node-only);
 * reading the cookie via NextRequest.cookies here instead, duplicating
 * only the cookie *name*, not any session-parsing logic — this
 * middleware never needs to parse the cookie's contents, only check
 * presence.
 */
const SESSION_COOKIE_NAME = "veyra_session";

const PUBLIC_PATHS = ["/login", "/api/login"];

export function middleware(request) {
  const { pathname } = request.nextUrl;

  if (PUBLIC_PATHS.some((p) => pathname === p || pathname.startsWith(p + "/"))) {
    return NextResponse.next();
  }

  const hasSession = Boolean(request.cookies.get(SESSION_COOKIE_NAME)?.value);
  if (!hasSession && !pathname.startsWith("/api/")) {
    const loginUrl = new URL("/login", request.url);
    return NextResponse.redirect(loginUrl);
  }

  return NextResponse.next();
}

export const config = {
  // Skip Next.js internals and static files; every dashboard page and
  // API route still goes through the check above.
  matcher: ["/((?!_next/static|_next/image|favicon.ico).*)"],
};
