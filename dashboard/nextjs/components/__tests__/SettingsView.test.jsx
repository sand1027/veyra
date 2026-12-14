import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import SettingsView from "@/components/SettingsView";

describe("SettingsView", () => {
  afterEach(() => vi.restoreAllMocks());

  it("renders the running instance's real configuration, including TLS status", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        environment: "development",
        httpAddr: ":8080",
        grpcAddr: ":7000",
        dataDir: "/tmp/veyra-data",
        maxConnections: 1000,
        logLevel: "info",
        logFormat: "text",
        shutdownTimeout: "10s",
        metricsEnabled: true,
        tlsEnabled: true,
        idleTimeout: "5m0s",
      }),
    });

    render(<SettingsView />);

    await waitFor(() => expect(screen.getByText(":8080")).toBeInTheDocument());
    expect(screen.getByText(":7000")).toBeInTheDocument();
    expect(screen.getByText("/tmp/veyra-data")).toBeInTheDocument();
    expect(screen.getByText("1000")).toBeInTheDocument();
    expect(screen.getByText("yes")).toBeInTheDocument();
    expect(screen.getByText("enabled")).toBeInTheDocument();
    expect(screen.getByText("5m0s")).toBeInTheDocument();
  });

  it("shows TLS as disabled when the backend reports it off", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        environment: "development",
        httpAddr: ":8080",
        grpcAddr: ":7000",
        dataDir: "/tmp/veyra-data",
        maxConnections: 1000,
        logLevel: "info",
        logFormat: "text",
        shutdownTimeout: "10s",
        metricsEnabled: false,
        tlsEnabled: false,
        idleTimeout: "",
      }),
    });

    render(<SettingsView />);

    await waitFor(() => expect(screen.getAllByText("disabled")).toHaveLength(2));
  });

  it("labels project/tier/region as not yet available", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        environment: "development",
        httpAddr: ":8080",
        grpcAddr: ":7000",
        dataDir: "/tmp/veyra-data",
        maxConnections: 1000,
        logLevel: "info",
        logFormat: "text",
        shutdownTimeout: "10s",
        metricsEnabled: false,
        tlsEnabled: false,
      }),
    });

    render(<SettingsView />);

    await waitFor(() => expect(screen.getByText(/project settings, resource tier, and region/i)).toBeInTheDocument());
    expect(screen.getAllByText(/not yet available/i)).toHaveLength(1);
  });

  it("shows an error banner when the config call fails", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 500,
      json: async () => ({ error: { code: "internal", message: "boom" } }),
    });

    render(<SettingsView />);

    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
    expect(screen.getByText(/boom/i)).toBeInTheDocument();
  });
});
