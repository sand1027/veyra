import { proxyAdmin } from "@/lib/adminProxy";

/** DELETE /api/databases/{db}/collections/{name} — drop a collection. */
export async function DELETE(request, { params }) {
  const { db, name } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}`, { method: "DELETE" });
}
