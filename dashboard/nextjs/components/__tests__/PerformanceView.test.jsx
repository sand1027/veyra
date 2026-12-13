import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import PerformanceView from "@/components/PerformanceView";

function mockFetch({ stats, connections, config }) {
  return vi.fn().mockImplementation((url) => {
    if (url.endsWith("/stats")) {
      return Promise.resolve({ ok: true, json: async () => stats });
    }
    if (url.endsWith("/connections")) {
      return Promise.resolve({ ok: true, json: async () => connections });
    }
    if (url.endsWith("/config")) {
      return Promise.resolve({ ok: true, json: async () => config });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("PerformanceView", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("renders real storage and connection metrics from the backend", async () => {
    global.fetch = mockFetch({
      stats: {
        memtableBytes: 2048,
        memtableEntries: 12,
        immutablePending: false,
        tableCount: 3,
        nextWalLsn: 42,
        collectionCount: 2,
      },
      connections: { active: 5 },
      config: { maxConnections: 100 },
    });

    render(<PerformanceView database="app" />);

    await waitFor(() => expect(screen.getByText("2.0 KB")).toBeInTheDocument());
    expect(screen.getByText("12")).toBeInTheDocument();
    expect(screen.getByText("3")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText("5")).toBeInTheDocument());
    expect(screen.getByText("100")).toBeInTheDocument();
  });

  it("labels throughput/latency and slow queries as not yet available", async () => {
    global.fetch = mockFetch({
      stats: { memtableBytes: 0, memtableEntries: 0, immutablePending: false, tableCount: 0, nextWalLsn: 0, collectionCount: 0 },
      connections: { active: 0 },
      config: { maxConnections: 100 },
    });

    render(<PerformanceView database="app" />);

    await waitFor(() => expect(screen.getByText(/throughput and query latency/i)).toBeInTheDocument());
    expect(screen.getByText(/slow queries/i)).toBeInTheDocument();
    expect(screen.getAllByText(/not yet available/i)).toHaveLength(2);
  });

  it("shows an error banner when a backend call fails", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 500,
      json: async () => ({ error: { code: "internal", message: "boom" } }),
    });

    render(<PerformanceView database="app" />);

    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
    expect(screen.getByText(/boom/i)).toBeInTheDocument();
  });
});
