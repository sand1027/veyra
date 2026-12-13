import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import IndexesView from "@/components/IndexesView";

function mockFetchSequence({ indexesBefore, indexesAfter, collections }) {
  let current = indexesBefore;
  return vi.fn().mockImplementation((url, init) => {
    if (url.endsWith("/collections")) {
      return Promise.resolve({ ok: true, json: async () => ({ collections }) });
    }
    if (url.endsWith("/indexes") && init?.method === "POST") {
      current = indexesAfter;
      return Promise.resolve({ ok: true, status: 201, json: async () => ({}) });
    }
    if (url.includes("/indexes/") && init?.method === "DELETE") {
      current = indexesAfter;
      return Promise.resolve({ ok: true, status: 204 });
    }
    if (url.endsWith("/indexes")) {
      return Promise.resolve({ ok: true, json: async () => ({ indexes: current }) });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("IndexesView", () => {
  afterEach(() => vi.restoreAllMocks());

  it("renders an empty state with no indexes", async () => {
    global.fetch = mockFetchSequence({ indexesBefore: [], indexesAfter: [], collections: ["users"] });
    render(<IndexesView database="app" />);
    await waitFor(() => expect(screen.getByText(/no indexes yet/i)).toBeInTheDocument());
  });

  it("lists indexes with their fields and collection", async () => {
    global.fetch = mockFetchSequence({
      indexesBefore: [{ name: "by_email", collection: "users", fields: ["email"], unique: true, status: "ready", entryCount: 3, useCount: 0 }],
      indexesAfter: [],
      collections: ["users"],
    });
    render(<IndexesView database="app" />);
    await waitFor(() => expect(screen.getByText("by_email")).toBeInTheDocument());
    expect(screen.getByText("email")).toBeInTheDocument();
  });

  it("creates an index with the entered fields and reloads", async () => {
    global.fetch = mockFetchSequence({
      indexesBefore: [],
      indexesAfter: [{ name: "by_status", collection: "users", fields: ["status"], unique: false, status: "ready", entryCount: 0, useCount: 0 }],
      collections: ["users"],
    });

    const user = userEvent.setup();
    render(<IndexesView database="app" />);
    await waitFor(() => expect(screen.getByText(/no indexes yet/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/index name/i), "by_status");
    await user.type(screen.getByLabelText(/field 1/i), "status");
    await user.click(screen.getByRole("button", { name: /create index/i }));

    await waitFor(() => expect(screen.getByText("by_status")).toBeInTheDocument());
  });

  it("deletes an index only after the name is typed to confirm", async () => {
    global.fetch = mockFetchSequence({
      indexesBefore: [{ name: "by_email", collection: "users", fields: ["email"], unique: true, status: "ready", entryCount: 1, useCount: 0 }],
      indexesAfter: [],
      collections: ["users"],
    });

    const user = userEvent.setup();
    render(<IndexesView database="app" />);
    await waitFor(() => expect(screen.getByText("by_email")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /delete/i }));
    await user.type(screen.getByPlaceholderText(/type "by_email"/i), "by_email");
    await user.click(screen.getByRole("button", { name: /confirm/i }));

    await waitFor(() => expect(screen.getByText(/no indexes yet/i)).toBeInTheDocument());
  });
});
