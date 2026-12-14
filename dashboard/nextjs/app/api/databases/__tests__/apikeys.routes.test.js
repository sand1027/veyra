import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const keysRoute = await import("@/app/api/databases/[db]/apikeys/route");
const keyRoute = await import("@/app/api/databases/[db]/apikeys/[id]/route");

function req(method, body) {
  return new Request("http://localhost/x", { method, body: body ? JSON.stringify(body) : undefined });
}

describe("apikeys routes", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /databases/{db}/apikeys lists keys", async () => {
    await keysRoute.GET(req("GET"), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/apikeys");
  });

  it("POST /databases/{db}/apikeys creates a key", async () => {
    await keysRoute.POST(req("POST", { label: "ci-script", role: "ReadOnly" }), {
      params: Promise.resolve({ db: "app" }),
    });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/apikeys", {
      method: "POST",
      body: { label: "ci-script", role: "ReadOnly" },
    });
  });

  it("DELETE .../apikeys/{id} revokes a key", async () => {
    await keyRoute.DELETE(req("DELETE"), { params: Promise.resolve({ db: "app", id: "abc123" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/apikeys/abc123", { method: "DELETE" });
  });
});
