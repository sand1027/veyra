import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** PATCH /api/databases/{db}/users/{username} — rotates a user's password. */
export async function PATCH(request, { params }) {
  const { db, username } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/users/${encodeURIComponent(username)}`, { method: "PATCH", body });
}

/** DELETE /api/databases/{db}/users/{username} — removes a user. */
export async function DELETE(request, { params }) {
  const { db, username } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/users/${encodeURIComponent(username)}`, { method: "DELETE" });
}
