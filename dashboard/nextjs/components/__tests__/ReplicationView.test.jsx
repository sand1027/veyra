import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import ReplicationView from "@/components/ReplicationView";

function mockFetch(replicas) {
  return vi.fn().mockImplementation((url) => {
    if (url.endsWith("/replication")) {
      return Promise.resolve({ ok: true, json: async () => ({ replicas }) });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("ReplicationView", () => {
  afterEach(() => vi.restoreAllMocks());

  it("renders an empty state with no replicas connected", async () => {
    global.fetch = mockFetch([]);
    render(<ReplicationView database="app" />);
    await waitFor(() => expect(screen.getByText(/no replicas connected/i)).toBeInTheDocument());
  });

  it("lists a connected replica with its LSN fields and renders the topology without crashing", async () => {
    global.fetch = mockFetch([
      {
        remoteAddr: "10.0.0.5:7000",
        connectedAt: "2024-01-01T00:00:00Z",
        primaryLsn: 100,
        replicaLsn: 95,
        lagLsn: 5,
      },
    ]);
    render(<ReplicationView database="app" />);
    await waitFor(() => expect(screen.getByText("10.0.0.5:7000")).toBeInTheDocument());
    expect(screen.getByText("100")).toBeInTheDocument();
    expect(screen.getByText("95")).toBeInTheDocument();
    expect(screen.getByTestId("replication-topology")).toBeInTheDocument();
  });

  it("labels synchronization status and conflict inspection as not yet available", async () => {
    global.fetch = mockFetch([]);
    render(<ReplicationView database="app" />);
    await waitFor(() => expect(screen.getByText(/no replicas connected/i)).toBeInTheDocument());
    expect(screen.getByText(/synchronization status/i)).toBeInTheDocument();
    expect(screen.getByText(/conflict inspection/i)).toBeInTheDocument();
    expect(screen.getAllByText(/not yet available/i)).toHaveLength(2);
  });

  it("shows an error banner when the backend call fails", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 500,
      json: async () => ({ error: { code: "internal", message: "boom" } }),
    });
    render(<ReplicationView database="app" />);
    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
    expect(screen.getByText(/boom/i)).toBeInTheDocument();
  });
});
