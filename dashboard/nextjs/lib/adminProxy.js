import { NextResponse } from "next/server";
import { backendRequest } from "@/lib/api";
import { readSession } from "@/lib/session";

/**
 * proxyAdmin forwards one Next.js Route Handler call to the backend's
 * /admin/v1/* API using the signed-in session's bearer token, passing
 * the backend's exact status code and JSON body straight back to the
 * browser — the common shape nearly every app/api/databases/...
 * route needs (list/create/update/delete collections, documents,
 * indexes, ...), factored out once instead of repeated per route.
 *
 * Returns 401 itself, without ever reaching the backend, if there is
 * no session — every one of these routes requires one, and failing
 * before making a network call is both faster and avoids the backend
 * ever seeing a request this app already knows is unauthenticated.
 */
export async function proxyAdmin(backendPath, { method = "GET", body } = {}) {
  const session = await readSession();
  if (!session) {
    return NextResponse.json({ error: { code: "unauthorized", message: "not signed in" } }, { status: 401 });
  }

  const init = { method, headers: { Authorization: `Bearer ${session.token}` } };
  if (body !== undefined) {
    init.headers["Content-Type"] = "application/json";
    init.body = typeof body === "string" ? body : JSON.stringify(body);
  }

  const { status, body: responseBody } = await backendRequest(backendPath, init);
  if (status === 0) {
    return NextResponse.json(responseBody ?? { error: { code: "unavailable", message: "backend unreachable" } }, {
      status: 502,
    });
  }
  if (status === 204) {
    return new NextResponse(null, { status: 204 });
  }
  return NextResponse.json(responseBody ?? {}, { status });
}

/** readJSONBody safely parses a Route Handler request's JSON body,
 * returning null for an empty body rather than throwing (a GET-style
 * proxied call, e.g. find with no filter, legitimately has none). */
export async function readJSONBody(request) {
  const text = await request.text();
  if (!text) return null;
  return JSON.parse(text);
}
