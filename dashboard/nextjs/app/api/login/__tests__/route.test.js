import { afterEach, describe, expect, it, vi } from "vitest";

const loginMock = vi.fn();
vi.mock("@/lib/api", () => ({
  login: (...args) => loginMock(...args),
  ApiError: class ApiError extends Error {
    constructor(message, { status, body } = {}) {
      super(message);
      this.status = status;
      this.body = body;
    }
  },
}));

const writeSessionMock = vi.fn();
vi.mock("@/lib/session", () => ({
  writeSession: (...args) => writeSessionMock(...args),
}));

const { POST } = await import("@/app/api/login/route");

function jsonRequest(body) {
  return new Request("http://localhost/api/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

describe("POST /api/login", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    loginMock.mockReset();
    writeSessionMock.mockReset();
  });

  it("writes a session cookie and returns the non-secret fields on success", async () => {
    loginMock.mockResolvedValue({ sessionToken: "tok", role: "DBAdmin", database: "app" });

    const res = await POST(jsonRequest({ database: "app", username: "admin", password: "pass1234" }));
    const body = await res.json();

    expect(res.status).toBe(200);
    expect(body).toEqual({ database: "app", role: "DBAdmin", username: "admin" });
    expect(writeSessionMock).toHaveBeenCalledWith({
      token: "tok",
      database: "app",
      username: "admin",
      role: "DBAdmin",
    });
    // The session token itself must never appear in the response body.
    expect(JSON.stringify(body)).not.toContain("tok");
  });

  it("rejects a request missing database/username before ever calling login", async () => {
    const res = await POST(jsonRequest({ password: "x" }));
    expect(res.status).toBe(400);
    expect(loginMock).not.toHaveBeenCalled();
  });

  it("surfaces the backend's error status and message on a failed login", async () => {
    const { ApiError } = await import("@/lib/api");
    loginMock.mockRejectedValue(new ApiError("unauthorized", { status: 401, body: { error: { message: "invalid username or password" } } }));

    const res = await POST(jsonRequest({ database: "app", username: "admin", password: "wrong" }));
    const body = await res.json();

    expect(res.status).toBe(401);
    expect(body.error.message).toMatch(/invalid username or password/i);
    expect(writeSessionMock).not.toHaveBeenCalled();
  });
});
