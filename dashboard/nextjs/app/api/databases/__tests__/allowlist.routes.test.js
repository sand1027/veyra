import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const allowlistRoute = await import("@/app/api/databases/[db]/security/allowlist/route");

function req(method, body) {
  return new Request("http://localhost/x", { method, body: body ? JSON.stringify(body) : undefined });
}

describe("allowlist route", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /databases/{db}/security/allowlist proxies the current list", async () => {
    await allowlistRoute.GET(req("GET"), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/security/allowlist");
  });

  it("PUT /databases/{db}/security/allowlist proxies entries and force", async () => {
    const entries = [{ cidr: "10.0.0.0/8", label: "office" }];
    await allowlistRoute.PUT(req("PUT", { entries, force: true }), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/security/allowlist", {
      method: "PUT",
      body: { entries, force: true },
    });
  });
});
