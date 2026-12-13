import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
}));

const connectionsRoute = await import("@/app/api/connections/route");
const configRoute = await import("@/app/api/config/route");

describe("connections and config routes", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /connections proxies the backend's connection count", async () => {
    await connectionsRoute.GET();
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/connections");
  });

  it("GET /config proxies the backend's running config", async () => {
    await configRoute.GET();
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/config");
  });
});
