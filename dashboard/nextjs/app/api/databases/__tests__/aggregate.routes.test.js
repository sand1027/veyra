import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const aggregateRoute = await import("@/app/api/databases/[db]/collections/[name]/aggregate/route");

describe("aggregate route", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("POSTs the decoded pipeline to the backend aggregate endpoint", async () => {
    const request = new Request("http://localhost/x", {
      method: "POST",
      body: JSON.stringify({ pipeline: [{ $match: { status: "active" } }] }),
    });
    await aggregateRoute.POST(request, { params: Promise.resolve({ db: "app", name: "users" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/aggregate", {
      method: "POST",
      body: { pipeline: [{ $match: { status: "active" } }] },
    });
  });
});
