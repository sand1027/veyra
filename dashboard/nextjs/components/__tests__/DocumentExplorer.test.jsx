import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

// Monaco needs a real browser (workers, canvas) it doesn't have under
// jsdom; stand in with a plain textarea that round-trips the same
// value/onChange contract JsonEditor expects from it.
vi.mock("@monaco-editor/react", () => ({
  default: ({ value, onChange }) => (
    <textarea aria-label="json-editor" value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

const { default: DocumentExplorer } = await import("@/components/DocumentExplorer");

describe("DocumentExplorer", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("shows an empty state when the collection has no documents", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ documents: [] }) });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByText(/no documents yet/i)).toBeInTheDocument());
  });

  it("lists documents returned by find", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ documents: [{ _id: "1", name: "Alex" }] }),
    });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByText(/"name":"Alex"/)).toBeInTheDocument());
  });

  it("inserts a document from the editor and reloads the list", async () => {
    let inserted = false;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (url.endsWith("/documents") && init?.method === "POST") {
        inserted = true;
        expect(JSON.parse(init.body)).toEqual({ name: "Alex" });
        return Promise.resolve({ ok: true, status: 201, json: async () => ({ insertedId: "1" }) });
      }
      return Promise.resolve({
        ok: true,
        json: async () => ({ documents: inserted ? [{ _id: "1", name: "Alex" }] : [] }),
      });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByText(/no documents yet/i)).toBeInTheDocument());

    const editors = screen.getAllByLabelText("json-editor");
    await user.clear(editors[0]);
    await user.type(editors[0], '{{"name":"Alex"}');
    await user.click(screen.getByRole("button", { name: /^insert$/i }));

    await waitFor(() => expect(screen.getByText(/"name":"Alex"/)).toBeInTheDocument());
  });

  it("shows a load more button only when more documents are available", async () => {
    const manyDocs = Array.from({ length: 51 }, (_, i) => ({ _id: String(i), n: i }));
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ documents: manyDocs }) });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByRole("button", { name: /load more/i })).toBeInTheDocument());
  });

  it("deletes a document only after the _id is typed to confirm", async () => {
    let deleted = false;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (init?.method === "DELETE") {
        deleted = true;
        return Promise.resolve({ ok: true, status: 204 });
      }
      return Promise.resolve({
        ok: true,
        json: async () => ({ documents: deleted ? [] : [{ _id: "1", name: "Alex" }] }),
      });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByText(/"name":"Alex"/)).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /delete/i }));
    await user.type(screen.getByPlaceholderText(/type "1"/i), "1");
    await user.click(screen.getByRole("button", { name: /confirm/i }));

    await waitFor(() => expect(screen.getByText(/no documents yet/i)).toBeInTheDocument());
  });
});
