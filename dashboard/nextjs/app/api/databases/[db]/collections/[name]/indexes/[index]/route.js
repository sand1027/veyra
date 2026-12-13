import { proxyAdmin } from "@/lib/adminProxy";

/** DELETE .../collections/{name}/indexes/{index} — drop an index. */
export async function DELETE(request, { params }) {
  const { db, name, index } = await params;
  return proxyAdmin(
    `/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/indexes/${encodeURIComponent(index)}`,
    { method: "DELETE" },
  );
}
