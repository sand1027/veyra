import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const collectionsRoute = await import("@/app/api/databases/[db]/collections/route");
const collectionRoute = await import("@/app/api/databases/[db]/collections/[name]/route");
const findRoute = await import("@/app/api/databases/[db]/collections/[name]/find/route");
const documentsRoute = await import("@/app/api/databases/[db]/collections/[name]/documents/route");
const documentRoute = await import("@/app/api/databases/[db]/collections/[name]/documents/[id]/route");
const bulkInsertRoute = await import("@/app/api/databases/[db]/collections/[name]/documents/bulk/route");

function req(body) {
  return new Request("http://localhost/x", { method: "POST", body: body ? JSON.stringify(body) : undefined });
}

describe("collections routes", () => {
  afterEach(() => {
    proxyAdminMock.mockReset();
  });

  it("GET forwards to /admin/v1/databases/{db}/collections", async () => {
    await collectionsRoute.GET(req(), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections");
  });

  it("POST forwards the decoded body", async () => {
    await collectionsRoute.POST(req({ name: "users" }), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections", {
      method: "POST",
      body: { name: "users" },
    });
  });

  it("DELETE encodes the collection name in the path", async () => {
    await collectionRoute.DELETE(req(), { params: Promise.resolve({ db: "app", name: "a b" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/a%20b", { method: "DELETE" });
  });

  it("find POSTs with a default empty body when none is given", async () => {
    await findRoute.POST(req(), { params: Promise.resolve({ db: "app", name: "users" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/find", {
      method: "POST",
      body: {},
    });
  });

  it("documents POST inserts the decoded document", async () => {
    await documentsRoute.POST(req({ name: "Alex" }), { params: Promise.resolve({ db: "app", name: "users" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/documents", {
      method: "POST",
      body: { name: "Alex" },
    });
  });

  it("documents PATCH/DELETE target the collection-wide (bulk) path", async () => {
    const params = { params: Promise.resolve({ db: "app", name: "users" }) };
    await documentsRoute.PATCH(req({ filter: { active: false }, set: { active: true } }), params);
    expect(proxyAdminMock).toHaveBeenLastCalledWith("/admin/v1/databases/app/collections/users/documents", {
      method: "PATCH",
      body: { filter: { active: false }, set: { active: true } },
    });

    await documentsRoute.DELETE(req({ filter: { active: false } }), params);
    expect(proxyAdminMock).toHaveBeenLastCalledWith("/admin/v1/databases/app/collections/users/documents", {
      method: "DELETE",
      body: { filter: { active: false } },
    });
  });

  it("documents/bulk POST inserts many documents", async () => {
    await bulkInsertRoute.POST(req({ documents: [{ name: "Alex" }, { name: "Bo" }], ordered: true }), {
      params: Promise.resolve({ db: "app", name: "users" }),
    });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/documents/bulk", {
      method: "POST",
      body: { documents: [{ name: "Alex" }, { name: "Bo" }], ordered: true },
    });
  });

  it("document PATCH/PUT/DELETE target the right _id path", async () => {
    const params = { params: Promise.resolve({ db: "app", name: "users", id: "abc" }) };
    await documentRoute.PATCH(req({ set: { age: 1 } }), params);
    expect(proxyAdminMock).toHaveBeenLastCalledWith("/admin/v1/databases/app/collections/users/documents/abc", {
      method: "PATCH",
      body: { set: { age: 1 } },
    });

    await documentRoute.PUT(req({ name: "Alex" }), params);
    expect(proxyAdminMock).toHaveBeenLastCalledWith("/admin/v1/databases/app/collections/users/documents/abc", {
      method: "PUT",
      body: { name: "Alex" },
    });

    await documentRoute.DELETE(req(), params);
    expect(proxyAdminMock).toHaveBeenLastCalledWith("/admin/v1/databases/app/collections/users/documents/abc", {
      method: "DELETE",
    });
  });
});
