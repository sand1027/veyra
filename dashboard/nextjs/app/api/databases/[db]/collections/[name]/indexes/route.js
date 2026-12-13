import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** POST .../collections/{name}/indexes — create an index. */
export async function POST(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/indexes`, {
    method: "POST",
    body: body ?? {},
  });
}
