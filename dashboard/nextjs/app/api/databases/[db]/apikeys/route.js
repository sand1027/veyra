import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** GET /api/databases/{db}/apikeys — every API key's metadata (never
 * a secret), straight through to GET /admin/v1/databases/{db}/apikeys
 * (internal/server/admin_http_apikeys.go). */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/apikeys`);
}

/** POST /api/databases/{db}/apikeys — creates an API key; the
 * response's token is shown exactly once by the caller. */
export async function POST(request, { params }) {
  const { db } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/apikeys`, { method: "POST", body });
}
