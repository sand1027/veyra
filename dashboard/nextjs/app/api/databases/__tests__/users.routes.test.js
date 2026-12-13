import { afterEach, describe, expect, it, vi } from "vitest";

const proxyAdminMock = vi.fn();
vi.mock("@/lib/adminProxy", () => ({
  proxyAdmin: (...args) => proxyAdminMock(...args),
  readJSONBody: async (request) => {
    const text = await request.text();
    return text ? JSON.parse(text) : null;
  },
}));

const usersRoute = await import("@/app/api/databases/[db]/users/route");
const userRoute = await import("@/app/api/databases/[db]/users/[username]/route");

function req(method, body) {
  return new Request("http://localhost/x", { method, body: body ? JSON.stringify(body) : undefined });
}

describe("users routes", () => {
  afterEach(() => proxyAdminMock.mockReset());

  it("GET /databases/{db}/users lists users", async () => {
    await usersRoute.GET(req("GET"), { params: Promise.resolve({ db: "app" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/users");
  });

  it("POST /databases/{db}/users creates a user", async () => {
    await usersRoute.POST(req("POST", { username: "alice", password: "pass1234", role: "ReadOnly" }), {
      params: Promise.resolve({ db: "app" }),
    });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/users", {
      method: "POST",
      body: { username: "alice", password: "pass1234", role: "ReadOnly" },
    });
  });

  it("PATCH .../users/{username} rotates a password", async () => {
    await userRoute.PATCH(req("PATCH", { password: "new-pass" }), {
      params: Promise.resolve({ db: "app", username: "alice" }),
    });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/users/alice", {
      method: "PATCH",
      body: { password: "new-pass" },
    });
  });

  it("DELETE .../users/{username} removes a user", async () => {
    await userRoute.DELETE(req("DELETE"), { params: Promise.resolve({ db: "app", username: "alice" }) });
    expect(proxyAdminMock).toHaveBeenCalledWith("/admin/v1/databases/app/users/alice", { method: "DELETE" });
  });
});
