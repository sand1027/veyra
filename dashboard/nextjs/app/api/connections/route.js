import { proxyAdmin } from "@/lib/adminProxy";

/** GET /api/connections — active gRPC connection count, server-wide
 * (connections aren't scoped to a database), straight through to the
 * backend's GET /admin/v1/connections. */
export async function GET() {
  return proxyAdmin("/admin/v1/connections");
}
