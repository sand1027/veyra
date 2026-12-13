import { NextResponse } from "next/server";
import { ApiError, getHealth, getReadiness, getVersion } from "@/lib/api";

/**
 * GET /api/status aggregates the backend's /healthz, /readyz, and
 * /version into one payload for the Overview page's server status card.
 * This route is the only thing the browser talks to for this data — the
 * actual backend base URL stays server-side (lib/api.js), and this
 * route never invents a value for an endpoint it couldn't reach; it
 * reports that endpoint as unreachable instead.
 */
export async function GET() {
  const [health, readiness, version] = await Promise.all([
    settle(getHealth()),
    settle(getReadiness()),
    settle(getVersion()),
  ]);

  const reachable = health.ok || readiness.ok || version.ok;

  return NextResponse.json(
    {
      reachable,
      health: health.ok ? health.value : null,
      readiness: readiness.ok ? readiness.value : null,
      version: version.ok ? version.value : null,
      errors: {
        health: health.ok ? null : describeError(health.error),
        readiness: readiness.ok ? null : describeError(readiness.error),
        version: version.ok ? null : describeError(version.error),
      },
    },
    { status: 200 },
  );
}

async function settle(promise) {
  try {
    const value = await promise;
    return { ok: true, value };
  } catch (error) {
    return { ok: false, error };
  }
}

function describeError(error) {
  if (error instanceof ApiError) {
    return { status: error.status, message: error.message };
  }
  return { status: 0, message: String(error?.message || error) };
}
