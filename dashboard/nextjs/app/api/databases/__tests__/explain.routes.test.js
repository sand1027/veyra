import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const explainRoute = await import("@/app/api/databases/[db]/collections/[name]/explain/route");

describe("explain route", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("POSTs the decoded body to the backend explain endpoint", async () => {
    const request = new Request("http://localhost/x", {
      method: "POST",
      body: JSON.stringify({ filter: { status: "active" }, analyze: true }),
    });
    await explainRoute.POST(request, { params: Promise.resolve({ db: "app", name: "users" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/collections/users/explain", {
      method: "POST",
      body: { filter: { status: "active" }, analyze: true },
    });
  });
});
