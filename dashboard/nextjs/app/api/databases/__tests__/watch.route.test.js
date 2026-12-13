import { afterEach, describe, expect, it, vi } from "vitest";

const readSessionMock = vi.fn();
vi.mock("@/lib/session", () => ({
  readSession: () => readSessionMock(),
}));
vi.mock("@/lib/api", () => ({
  backendBaseUrl: () => "http://backend.local",
}));

const { GET } = await import("@/app/api/databases/[db]/watch/route");

function makeStreamResponse(status = 200) {
  const stream = new ReadableStream({
    start(controller) {
      controller.enqueue(new TextEncoder().encode("data: {}\n\n"));
      controller.close();
    },
  });
  return { ok: status === 200, status, body: stream, text: async () => "" };
}

describe("GET /api/databases/{db}/watch", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    readSessionMock.mockReset();
  });

  it("returns 401 without calling the backend when there is no session", async () => {
    readSessionMock.mockResolvedValue(null);
    global.fetch = vi.fn();

    const res = await GET(new Request("http://localhost/api/databases/app/watch"), {
      params: Promise.resolve({ db: "app" }),
    });

    expect(res.status).toBe(401);
    expect(global.fetch).not.toHaveBeenCalled();
  });

  it("forwards the bearer token and query string, streaming the backend's body through", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(url).toBe("http://backend.local/admin/v1/databases/app/watch?collection=users");
      expect(init.headers.Authorization).toBe("Bearer tok");
      return Promise.resolve(makeStreamResponse(200));
    });

    const res = await GET(new Request("http://localhost/api/databases/app/watch?collection=users"), {
      params: Promise.resolve({ db: "app" }),
    });

    expect(res.status).toBe(200);
    expect(res.headers.get("Content-Type")).toBe("text/event-stream");
    const text = await res.text();
    expect(text).toContain("data: {}");
  });

  it("propagates a backend error status", async () => {
    readSessionMock.mockResolvedValue({ token: "tok" });
    global.fetch = vi.fn().mockResolvedValue({ ok: false, status: 410, body: null, text: async () => '{"error":{"code":"checkpoint_too_old"}}' });

    const res = await GET(new Request("http://localhost/api/databases/app/watch"), {
      params: Promise.resolve({ db: "app" }),
    });

    expect(res.status).toBe(410);
  });
});
