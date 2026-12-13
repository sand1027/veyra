import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** GET /api/databases/{db}/users — every user registered against the
 * database, straight through to GET /admin/v1/databases/{db}/users
 * (internal/server/admin_http_users.go). */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/users`);
}

/** POST /api/databases/{db}/users — creates a user. */
export async function POST(request, { params }) {
  const { db } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/users`, { method: "POST", body });
}
