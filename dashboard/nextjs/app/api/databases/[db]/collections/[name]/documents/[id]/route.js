import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

function documentPath(db, name, id) {
  return `/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/documents/${encodeURIComponent(id)}`;
}

/** PATCH .../documents/{id} — update-by-_id (set/unset fields). */
export async function PATCH(request, { params }) {
  const { db, name, id } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(documentPath(db, name, id), { method: "PATCH", body: body ?? {} });
}

/** PUT .../documents/{id} — full replace-by-_id. */
export async function PUT(request, { params }) {
  const { db, name, id } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(documentPath(db, name, id), { method: "PUT", body: body ?? {} });
}

/** DELETE .../documents/{id} — delete-by-_id. */
export async function DELETE(request, { params }) {
  const { db, name, id } = await params;
  return proxyAdmin(documentPath(db, name, id), { method: "DELETE" });
}
