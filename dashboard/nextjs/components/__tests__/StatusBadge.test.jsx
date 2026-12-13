import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import StatusBadge from "@/components/StatusBadge";

describe("StatusBadge", () => {
  it("renders the provided label", () => {
    render(<StatusBadge status="running" label="running" />);
    expect(screen.getByText("running")).toBeInTheDocument();
  });

  it("falls back to the status value when no label is given", () => {
    render(<StatusBadge status="ok" />);
    expect(screen.getByText("ok")).toBeInTheDocument();
  });

  it("falls back to 'unknown' for an unrecognized or missing status", () => {
    render(<StatusBadge />);
    const badge = screen.getByText("unknown");
    expect(badge).toBeInTheDocument();
    expect(badge.closest("span")).toHaveAttribute("data-status", "unknown");
  });

  it("normalizes status casing for the data-status attribute", () => {
    render(<StatusBadge status="RUNNING" label="running" />);
    expect(screen.getByText("running").closest("span")).toHaveAttribute(
      "data-status",
      "running",
    );
  });
});
