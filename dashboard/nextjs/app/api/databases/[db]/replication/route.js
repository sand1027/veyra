import { proxyAdmin } from "@/lib/adminProxy";

/** GET /api/databases/{db}/replication — currently-connected replicas
 * and their LSN lag, straight through to the backend's
 * GET /admin/v1/databases/{db}/replication (internal/server/admin_http.go). */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/replication`);
}
