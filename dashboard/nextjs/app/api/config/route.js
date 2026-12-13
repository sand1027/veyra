import { proxyAdmin } from "@/lib/adminProxy";

/** GET /api/config — the running instance's non-secret configuration,
 * straight through to the backend's GET /admin/v1/config. Used by the
 * Performance page (connection limit) and the Settings page (full
 * config display). */
export async function GET() {
  return proxyAdmin("/admin/v1/config");
}
