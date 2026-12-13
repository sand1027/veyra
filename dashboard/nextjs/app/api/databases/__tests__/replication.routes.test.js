import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
}));

const replicationRoute = await import("@/app/api/databases/[db]/replication/route");

describe("replication route", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /databases/{db}/replication proxies the backend's replication status", async () => {
    await replicationRoute.GET(new Request("http://localhost/x"), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/replication");
  });
});
