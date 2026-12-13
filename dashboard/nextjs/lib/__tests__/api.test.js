import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, fetchBackend, fetchBackendAuthed, login, logout } from "@/lib/api";

describe("fetchBackend", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllEnvs();
  });

  it("returns the parsed JSON body on a 2xx response", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: async () => ({ status: "ok" }),
    });

    const result = await fetchBackend("/healthz");
    expect(result).toEqual({ status: "ok" });
  });

  it("throws ApiError with the response status on a non-2xx response", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 503,
      headers: new Headers({ "content-type": "application/json" }),
      json: async () => ({ error: { code: "unavailable", message: "down" } }),
    });

    await expect(fetchBackend("/healthz")).rejects.toMatchObject({
      name: "ApiError",
      status: 503,
    });
  });

  it("throws ApiError on a network failure rather than returning a default value", async () => {
    global.fetch = vi.fn().mockRejectedValue(new Error("ECONNREFUSED"));

    await expect(fetchBackend("/healthz")).rejects.toBeInstanceOf(ApiError);
  });

  it("throws ApiError when the request exceeds its timeout", async () => {
    global.fetch = vi.fn((url, { signal } = {}) => {
      return new Promise((_, reject) => {
        signal?.addEventListener("abort", () => {
          const err = new Error("aborted");
          err.name = "AbortError";
          reject(err);
        });
      });
    });

    await expect(fetchBackend("/healthz", { timeoutMs: 10 })).rejects.toMatchObject({
      name: "ApiError",
    });
  });
});

describe("login", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("POSTs credentials and returns the parsed session", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(url).toMatch(/\/admin\/v1\/login$/);
      expect(init.method).toBe("POST");
      expect(JSON.parse(init.body)).toEqual({ database: "app", username: "admin", password: "pass1234" });
      return Promise.resolve({
        ok: true,
        headers: new Headers({ "content-type": "application/json" }),
        json: async () => ({ sessionToken: "tok", role: "DBAdmin", database: "app" }),
      });
    });

    const result = await login({ database: "app", username: "admin", password: "pass1234" });
    expect(result).toEqual({ sessionToken: "tok", role: "DBAdmin", database: "app" });
  });

  it("propagates a login failure as ApiError", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 401,
      headers: new Headers({ "content-type": "application/json" }),
      json: async () => ({ error: { code: "unauthorized", message: "invalid username or password" } }),
    });

    await expect(login({ database: "app", username: "admin", password: "wrong" })).rejects.toMatchObject({
      name: "ApiError",
      status: 401,
    });
  });
});

describe("logout", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("POSTs with the bearer token", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(url).toMatch(/\/admin\/v1\/logout$/);
      expect(init.headers.Authorization).toBe("Bearer tok");
      return Promise.resolve({ ok: true, headers: new Headers(), text: async () => "" });
    });

    await logout("tok");
    expect(global.fetch).toHaveBeenCalledTimes(1);
  });

  it("never throws even if the backend call fails", async () => {
    global.fetch = vi.fn().mockRejectedValue(new Error("ECONNREFUSED"));
    await expect(logout("tok")).resolves.toBeUndefined();
  });
});

describe("fetchBackendAuthed", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("attaches the session's bearer token", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(init.headers.Authorization).toBe("Bearer abc123");
      return Promise.resolve({
        ok: true,
        headers: new Headers({ "content-type": "application/json" }),
        json: async () => ({ databases: [] }),
      });
    });

    const result = await fetchBackendAuthed({ token: "abc123" }, "/admin/v1/databases");
    expect(result).toEqual({ databases: [] });
  });

  it("preserves caller-supplied headers alongside Authorization", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(init.headers.Authorization).toBe("Bearer abc123");
      expect(init.headers["Content-Type"]).toBe("application/json");
      return Promise.resolve({ ok: true, headers: new Headers(), text: async () => "" });
    });

    await fetchBackendAuthed({ token: "abc123" }, "/admin/v1/databases/app/collections", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
    });
  });
});
