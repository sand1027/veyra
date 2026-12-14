import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import Dropdown from "@/components/Dropdown";

describe("Dropdown", () => {
  afterEach(() => vi.restoreAllMocks());

  it("opens the menu on click and shows every item", async () => {
    const user = userEvent.setup();
    render(<Dropdown label="Add Data" items={[{ label: "Insert document", onClick: () => {} }, { label: "Import JSON file", onClick: () => {} }]} />);

    expect(screen.queryByRole("menuitem")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /add data/i }));
    expect(screen.getByRole("menuitem", { name: /insert document/i })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /import json file/i })).toBeInTheDocument();
  });

  it("calls the item's onClick and closes the menu", async () => {
    const onClick = vi.fn();
    const user = userEvent.setup();
    render(<Dropdown label="Export Data" items={[{ label: "Export query results", onClick }]} />);

    await user.click(screen.getByRole("button", { name: /export data/i }));
    await user.click(screen.getByRole("menuitem", { name: /export query results/i }));

    expect(onClick).toHaveBeenCalledOnce();
    expect(screen.queryByRole("menuitem")).not.toBeInTheDocument();
  });

  it("closes the menu on an outside click", async () => {
    const user = userEvent.setup();
    render(
      <div>
        <Dropdown label="Bulk" items={[{ label: "Bulk delete", onClick: () => {} }]} />
        <button type="button">outside</button>
      </div>,
    );

    await user.click(screen.getByRole("button", { name: /^bulk$/i }));
    expect(screen.getByRole("menuitem")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /^outside$/i }));
    expect(screen.queryByRole("menuitem")).not.toBeInTheDocument();
  });

  it("does not invoke a disabled item's onClick", async () => {
    const onClick = vi.fn();
    const user = userEvent.setup();
    render(<Dropdown label="Bulk" items={[{ label: "Bulk delete", onClick, disabled: true }]} />);

    await user.click(screen.getByRole("button", { name: /^bulk$/i }));
    await user.click(screen.getByRole("menuitem", { name: /bulk delete/i }));

    expect(onClick).not.toHaveBeenCalled();
  });
});
