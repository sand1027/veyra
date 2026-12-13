import { afterEach, describe, expect, it, vi } from "vitest";

const backendRequestMock = vi.fn();
vi.mock("@/lib/api", () => ({
  backendRequest: (...args) => backendRequestMock(...args),
}));

const readSessionMock = vi.fn();
vi.mock("@/lib/session", () => ({
  readSession: () => readSessionMock(),
}));

const { proxyAdmin, readJSONBody } = await import("@/lib/adminProxy");

describe("proxyAdmin", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    backendRequestMock.mockReset();
    readSessionMock.mockReset();
  });

  it("returns 401 without calling the backend when there is no session", async () => {
    readSessionMock.mockResolvedValue(null);

    const res = await proxyAdmin("/admin/v1/databases");

    expect(res.status).toBe(401);
    expect(backendRequestMock).not.toHaveBeenCalled();
  });

  it("attaches the session's bearer token and forwards the backend's status/body", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });
    backendRequestMock.mockResolvedValue({ status: 200, body: { databases: ["app"] } });

    const res = await proxyAdmin("/admin/v1/databases");
    const body = await res.json();

    expect(res.status).toBe(200);
    expect(body).toEqual({ databases: ["app"] });
    expect(backendRequestMock).toHaveBeenCalledWith(
      "/admin/v1/databases",
      expect.objectContaining({ method: "GET", headers: { Authorization: "Bearer tok" } }),
    );
  });

  it("serializes a JSON body and sets Content-Type when body is provided", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });
    backendRequestMock.mockResolvedValue({ status: 201, body: { insertedId: "abc" } });

    await proxyAdmin("/admin/v1/databases/app/collections/users/documents", {
      method: "POST",
      body: { name: "Alex" },
    });

    expect(backendRequestMock).toHaveBeenCalledWith(
      "/admin/v1/databases/app/collections/users/documents",
      expect.objectContaining({
        method: "POST",
        headers: { Authorization: "Bearer tok", "Content-Type": "application/json" },
        body: JSON.stringify({ name: "Alex" }),
      }),
    );
  });

  it("returns a bare 204 response with no body on a 204 from the backend", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });
    backendRequestMock.mockResolvedValue({ status: 204, body: "" });

    const res = await proxyAdmin("/admin/v1/databases/app/collections/users", { method: "DELETE" });

    expect(res.status).toBe(204);
  });

  it("maps a backend-unreachable result (status 0) to 502", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });
    backendRequestMock.mockResolvedValue({ status: 0, body: { error: { code: "unavailable", message: "down" } } });

    const res = await proxyAdmin("/admin/v1/databases");

    expect(res.status).toBe(502);
    const body = await res.json();
    expect(body.error.code).toBe("unavailable");
  });
});

describe("readJSONBody", () => {
  it("returns null for an empty body", async () => {
    const request = new Request("http://localhost/x", { method: "POST" });
    expect(await readJSONBody(request)).toBeNull();
  });

  it("parses a non-empty JSON body", async () => {
    const request = new Request("http://localhost/x", { method: "POST", body: JSON.stringify({ a: 1 }) });
    expect(await readJSONBody(request)).toEqual({ a: 1 });
  });
});
