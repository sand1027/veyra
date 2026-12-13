import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** GET /api/databases/{db}/collections — list collections. */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/collections`);
}

/** POST /api/databases/{db}/collections — create a collection. */
export async function POST(request, { params }) {
  const { db } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections`, { method: "POST", body });
}
