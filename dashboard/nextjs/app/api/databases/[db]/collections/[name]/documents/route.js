import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** POST /api/databases/{db}/collections/{name}/documents — insert one. */
export async function POST(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/documents`, {
    method: "POST",
    body: body ?? {},
  });
}

/** PATCH /api/databases/{db}/collections/{name}/documents — bulk
 * update every document matching { filter, set, unset }, for the
 * Document Explorer's "Bulk update" action. */
export async function PATCH(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/documents`, {
    method: "PATCH",
    body: body ?? {},
  });
}

/** DELETE /api/databases/{db}/collections/{name}/documents — bulk
 * delete every document matching { filter }, for the Document
 * Explorer's "Bulk delete" action. */
export async function DELETE(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/documents`, {
    method: "DELETE",
    body: body ?? {},
  });
}
