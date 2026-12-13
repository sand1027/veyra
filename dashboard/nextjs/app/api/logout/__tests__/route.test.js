import { afterEach, describe, expect, it, vi } from "vitest";

const logoutMock = vi.fn();
vi.mock("@/lib/api", () => ({
  logout: (...args) => logoutMock(...args),
}));

const readSessionMock = vi.fn();
const clearSessionMock = vi.fn();
vi.mock("@/lib/session", () => ({
  readSession: () => readSessionMock(),
  clearSession: () => clearSessionMock(),
}));

const { POST } = await import("@/app/api/logout/route");

describe("POST /api/logout", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    logoutMock.mockReset();
    readSessionMock.mockReset();
    clearSessionMock.mockReset();
  });

  it("revokes the backend session and clears the cookie when a session exists", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });

    const res = await POST();
    const body = await res.json();

    expect(body).toEqual({ ok: true });
    expect(logoutMock).toHaveBeenCalledWith("tok");
    expect(clearSessionMock).toHaveBeenCalled();
  });

  it("still clears the cookie when there was no session to begin with", async () => {
    readSessionMock.mockResolvedValue(null);

    const res = await POST();
    const body = await res.json();

    expect(body).toEqual({ ok: true });
    expect(logoutMock).not.toHaveBeenCalled();
    expect(clearSessionMock).toHaveBeenCalled();
  });
});
