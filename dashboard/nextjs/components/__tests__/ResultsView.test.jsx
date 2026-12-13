import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import ResultsView from "@/components/ResultsView";

describe("ResultsView", () => {
  it("shows an empty state with no documents", () => {
    render(<ResultsView documents={[]} emptyTitle="Nothing here" />);
    expect(screen.getByText("Nothing here")).toBeInTheDocument();
  });

  it("derives table columns from the union of every document's keys", () => {
    render(<ResultsView documents={[{ _id: "1", a: 1 }, { _id: "2", b: 2 }]} />);
    expect(screen.getByText("a")).toBeInTheDocument();
    expect(screen.getByText("b")).toBeInTheDocument();
    // row 1 has no "b" field: shown as a placeholder, not a crash or blank.
    expect(screen.getAllByText("—").length).toBeGreaterThan(0);
  });

  it("toggles to a raw JSON view", async () => {
    const user = userEvent.setup();
    render(<ResultsView documents={[{ _id: "1", name: "Alex" }]} />);
    await user.click(screen.getByRole("button", { name: /raw json/i }));
    expect(screen.getByText(/"name": "Alex"/)).toBeInTheDocument();
  });
});
