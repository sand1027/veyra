import { proxyAdmin } from "@/lib/adminProxy";

/** GET /api/databases/{db}/indexes — every index across the database. */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/indexes`);
}
