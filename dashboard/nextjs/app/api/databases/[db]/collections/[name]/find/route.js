import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** POST /api/databases/{db}/collections/{name}/find — query documents. */
export async function POST(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/find`, {
    method: "POST",
    body: body ?? {},
  });
}
