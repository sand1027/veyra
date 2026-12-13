import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, fetchBackend } from "@/lib/api";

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
