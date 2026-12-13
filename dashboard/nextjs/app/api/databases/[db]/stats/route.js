import { proxyAdmin } from "@/lib/adminProxy";

/** GET /api/databases/{db}/stats — storage/collection counters for the
 * Performance page's Storage section, straight through to the
 * backend's GET /admin/v1/databases/{db}/stats
 * (internal/server/admin_http.go's handleAdminStats). */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/stats`);
}
