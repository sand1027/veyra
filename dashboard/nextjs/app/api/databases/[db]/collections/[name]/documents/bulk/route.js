import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** POST /api/databases/{db}/collections/{name}/documents/bulk —
 * insert many documents at once, for the Document Explorer's "Import
 * JSON file" action. */
export async function POST(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/documents/bulk`, {
    method: "POST",
    body: body ?? {},
  });
}
