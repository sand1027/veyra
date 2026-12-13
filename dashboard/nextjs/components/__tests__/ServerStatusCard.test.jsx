import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import ServerStatusCard from "@/components/ServerStatusCard";

describe("ServerStatusCard", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("shows a loading state before the first response arrives", () => {
    global.fetch = vi.fn(() => new Promise(() => {})); // never resolves
    render(<ServerStatusCard />);
    expect(screen.getByRole("status", { name: /loading server status/i })).toBeInTheDocument();
  });

  it("renders reachable, healthy status with version info once loaded", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        reachable: true,
        health: { status: "ok" },
        version: {
          version: "dev",
          commit: "abc123",
          goVersion: "go1.26.5",
          apiVersion: "v1",
        },
        errors: { health: null, readiness: null, version: null },
      }),
    });

    render(<ServerStatusCard />);

    await waitFor(() => expect(screen.getByText("ok")).toBeInTheDocument());
    expect(screen.getByText("dev")).toBeInTheDocument();
    expect(screen.getByText("abc123")).toBeInTheDocument();
  });

  it("renders an unreachable state distinct from the loading state when the backend cannot be reached", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        reachable: false,
        health: null,
        version: null,
        errors: { health: { status: 0, message: "connection refused" } },
      }),
    });

    render(<ServerStatusCard />);

    await waitFor(() => expect(screen.getByText("unreachable")).toBeInTheDocument());
    expect(screen.getByText(/go run \.\/cmd\/veyra-server/i)).toBeInTheDocument();
  });

  it("renders an error state when the status route itself fails", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: false, status: 500 });

    render(<ServerStatusCard />);

    await waitFor(() => expect(screen.getByText("unreachable")).toBeInTheDocument());
    expect(screen.getByText(/could not reach the veyra console api/i)).toBeInTheDocument();
  });
});
