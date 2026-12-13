import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const databaseIndexesRoute = await import("@/app/api/databases/[db]/indexes/route");
const collectionIndexesRoute = await import("@/app/api/databases/[db]/collections/[name]/indexes/route");
const indexRoute = await import("@/app/api/databases/[db]/collections/[name]/indexes/[index]/route");

function req(body) {
  return new Request("http://localhost/x", { method: "POST", body: body ? JSON.stringify(body) : undefined });
}

describe("indexes routes", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /databases/{db}/indexes lists database-wide", async () => {
    await databaseIndexesRoute.GET(req(), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/indexes");
  });

  it("POST .../collections/{name}/indexes creates", async () => {
    await collectionIndexesRoute.POST(req({ name: "by_email", fields: ["email"], unique: true }), {
      params: Promise.resolve({ db: "app", name: "users" }),
    });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/indexes", {
      method: "POST",
      body: { name: "by_email", fields: ["email"], unique: true },
    });
  });

  it("DELETE .../indexes/{index} drops", async () => {
    await indexRoute.DELETE(req(), { params: Promise.resolve({ db: "app", name: "users", index: "by_email" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/indexes/by_email", {
      method: "DELETE",
    });
  });
});
