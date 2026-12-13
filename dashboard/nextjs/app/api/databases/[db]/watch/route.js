import { backendBaseUrl } from "@/lib/api";
import { readSession } from "@/lib/session";

/**
 * GET /api/databases/{db}/watch — pipes the backend's Server-Sent
 * Events change stream (internal/server/admin_http_watch.go) straight
 * through to the browser, unbuffered, rather than proxyAdmin's
 * buffer-the-whole-response shape (which would defeat the point of a
 * stream). Auth here is this app's own session cookie (checked by
 * middleware.js/the (dashboard) layout already) — the backend leg
 * still gets a real Authorization: Bearer header, attached
 * server-side, so the browser itself never needs to send one and can
 * use the plain EventSource API for this endpoint (unlike a direct
 * browser-to-backend connection, which couldn't).
 */
export async function GET(request, { params }) {
  const { db } = await params;
  const session = await readSession();
  if (!session) {
    return Response.json({ error: { code: "unauthorized", message: "not signed in" } }, { status: 401 });
  }

  const { search } = new URL(request.url);
  const backendRes = await fetch(`${backendBaseUrl()}/admin/v1/databases/${db}/watch${search}`, {
    headers: { Authorization: `Bearer ${session.token}` },
    cache: "no-store",
  });

  if (!backendRes.ok || !backendRes.body) {
    const text = await backendRes.text().catch(() => "");
    return new Response(text || JSON.stringify({ error: { code: "backend_error", message: `status ${backendRes.status}` } }), {
      status: backendRes.status || 502,
      headers: { "Content-Type": "application/json" },
    });
  }

  return new Response(backendRes.body, {
    status: 200,
    headers: {
      "Content-Type": "text/event-stream",
      "Cache-Control": "no-cache, no-transform",
      Connection: "keep-alive",
    },
  });
}
