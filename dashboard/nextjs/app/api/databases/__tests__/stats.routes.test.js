import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
}));

const statsRoute = await import("@/app/api/databases/[db]/stats/route");

describe("stats route", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /databases/{db}/stats proxies the backend's storage stats", async () => {
    await statsRoute.GET(new Request("http://localhost/x"), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/stats");
  });
});
