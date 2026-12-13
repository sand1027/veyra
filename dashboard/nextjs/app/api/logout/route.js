import { NextResponse } from "next/server";
import { logout } from "@/lib/api";
import { clearSession, readSession } from "@/lib/session";

/**
 * POST /api/logout: revokes the backend session token (best-effort —
 * see lib/api.js's logout doc comment) and always clears the cookie,
 * so a browser can never be "stuck logged in" purely because the
 * backend happened to be unreachable at logout time.
 */
export async function POST() {
  const session = await readSession();
  if (session?.token) {
    await logout(session.token);
  }
  await clearSession();
  return NextResponse.json({ ok: true });
}
