import { proxyAdmin, readJSONBody } from "@/lib/adminProxy";

/** GET /api/databases/{db}/security/allowlist — the database's
 * currently configured IP allowlist. */
export async function GET(request, { params }) {
  const { db } = await params;
  return proxyAdmin(`/admin/v1/databases/${db}/security/allowlist`);
}

/** PUT /api/databases/{db}/security/allowlist — replaces the whole
 * list; pass { entries, force } straight through so the backend's
 * would-lock-you-out check (and its force override) works unchanged. */
export async function PUT(request, { params }) {
  const { db } = await params;
  const body = await readJSONBody(request);
  return proxyAdmin(`/admin/v1/databases/${db}/security/allowlist`, { method: "PUT", body });
}
