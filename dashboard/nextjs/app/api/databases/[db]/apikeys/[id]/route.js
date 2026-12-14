import { proxyAdmin } from "@/lib/adminProxy";

/** DELETE /api/databases/{db}/apikeys/{id} — revokes an API key. */
export async function DELETE(request, { params }) {
  const { db, id } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/apikeys/${encodeURIComponent(id)}`, { method: "DELETE" });
}
