import { afterEach, describe, expect, it, vi } from "vitest";

// next/headers' cookies() only works inside an actual Next.js request
// context; mock it with a tiny in-memory Map standing in for the
// cookie jar, exercising exactly the get/set/delete calls
// lib/session.js makes.
const store = new Map();
vi.mock("next/headers", () => ({
  cookies: async () => ({
    get: (name) => (store.has(name) ? { value: store.get(name) } : undefined),
    set: (name, value) => store.set(name, value),
    delete: (name) => store.delete(name),
  }),
}));

const { readSession, writeSession, clearSession } = await import("@/lib/session");

describe("session", () => {
  afterEach(() => {
    store.clear();
  });

  it("returns null when no cookie is set", async () => {
    expect(await readSession()).toBeNull();
  });

  it("round-trips a session through write/read", async () => {
    await writeSession({ token: "tok", database: "app", username: "admin", role: "DBAdmin" });
    expect(await readSession()).toEqual({ token: "tok", database: "app", username: "admin", role: "DBAdmin" });
  });

  it("treats a malformed cookie value as no session, not a crash", async () => {
    store.set("veyra_session", "not valid json{{{");
    expect(await readSession()).toBeNull();
  });

  it("treats a cookie with no token field as no session", async () => {
    store.set("veyra_session", JSON.stringify({ database: "app" }));
    expect(await readSession()).toBeNull();
  });

  it("clearSession removes the cookie", async () => {
    await writeSession({ token: "tok", database: "app", username: "admin", role: "DBAdmin" });
    await clearSession();
    expect(await readSession()).toBeNull();
  });
});
