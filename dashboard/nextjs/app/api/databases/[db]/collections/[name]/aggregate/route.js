import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** POST .../collections/{name}/aggregate — run a pipeline. */
export async function POST(request, { params }) {
  const { db, name } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/collections/${encodeURIComponent(name)}/aggregate`, {
    method: "POST",
    body: body ?? {},
  });
}
