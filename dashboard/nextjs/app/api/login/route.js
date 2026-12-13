import { NextResponse } from "next/server";
import { ApiError, login } from "@/lib/api";
import { writeSession } from "@/lib/session";

/**
 * POST /api/login: the only route a login form ever talks to. Calls
 * the backend's real Authenticate-equivalent (POST /admin/v1/login)
 * and, on success, stores the returned session token in an httpOnly
 * cookie (lib/session.js) — the token itself never reaches the
 * browser's JavaScript.
 */
export async function POST(request) {
  let body;
  try {
    body = await request.json();
  } catch {
    return NextResponse.json({ error: { code: "invalid_request", message: "invalid JSON body" } }, { status: 400 });
  }

  const { database, username, password } = body || {};
  if (!database || !username) {
    return NextResponse.json(
      { error: { code: "invalid_request", message: "database and username are required" } },
      { status: 400 },
    );
  }

  try {
    const result = await login({ database, username, password: password || "" });
    await writeSession({
      token: result.sessionToken,
      database: result.database,
      username,
      role: result.role,
    });
    return NextResponse.json({ database: result.database, role: result.role, username });
  } catch (err) {
    if (err instanceof ApiError) {
      return NextResponse.json(
        { error: { code: "login_failed", message: err.body?.error?.message || err.message } },
        { status: err.status || 502 },
      );
    }
    return NextResponse.json({ error: { code: "internal", message: String(err?.message || err) } }, { status: 500 });
  }
}
