import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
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

  it("lists documents returned by find in a real table", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ documents: [{ _id: "1", name: "Alex" }] }),
    });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByRole("table")).toBeInTheDocument());
    const table = screen.getByRole("table");
    expect(within(table).getByText("name")).toBeInTheDocument();
    expect(within(table).getByText('"Alex"')).toBeInTheDocument();
  });

  it("has a single-line filter input with a Find button", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ documents: [] }) });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByLabelText(/^filter$/i)).toBeInTheDocument());
    expect(screen.getByLabelText(/^filter$/i).tagName).toBe("INPUT");
    expect(screen.getByRole("button", { name: /^find$/i })).toBeInTheDocument();
  });

  it("finds documents matching a filter, e.g. by _id", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      const body = init?.body ? JSON.parse(init.body) : null;
      if (body?.filter?._id === "1") {
        return Promise.resolve({ ok: true, json: async () => ({ documents: [{ _id: "1", name: "Alex" }] }) });
      }
      return Promise.resolve({ ok: true, json: async () => ({ documents: [] }) });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByText(/no documents yet/i)).toBeInTheDocument());

    const filter = screen.getByLabelText(/^filter$/i);
    await user.clear(filter);
    await user.type(filter, '{{"_id":"1"}');
    await user.click(screen.getByRole("button", { name: /^find$/i }));

    await waitFor(() => expect(screen.getByRole("table")).toBeInTheDocument());
    expect(within(screen.getByRole("table")).getByText('"Alex"')).toBeInTheDocument();
  });

  it("resets the filter back to the default and reloads every document", async () => {
    let lastFilter = null;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      const body = init?.body ? JSON.parse(init.body) : null;
      lastFilter = body?.filter;
      return Promise.resolve({ ok: true, json: async () => ({ documents: [] }) });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByLabelText(/^filter$/i)).toBeInTheDocument());

    const filter = screen.getByLabelText(/^filter$/i);
    await user.clear(filter);
    await user.type(filter, '{{"_id":"1"}');
    await user.click(screen.getByRole("button", { name: /reset/i }));

    expect(screen.getByLabelText(/^filter$/i)).toHaveValue("{}");
    await waitFor(() => expect(lastFilter).toEqual({}));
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

    await waitFor(() => expect(screen.getByRole("table")).toBeInTheDocument());
    expect(within(screen.getByRole("table")).getByText('"Alex"')).toBeInTheDocument();
  });

  it("shows a load more button only when more documents are available", async () => {
    const manyDocs = Array.from({ length: 51 }, (_, i) => ({ _id: String(i), n: i }));
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ documents: manyDocs }) });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByRole("button", { name: /load more/i })).toBeInTheDocument());
  });

  it("shows Add Data, Bulk, Export Data, and Export Code controls", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ documents: [] }) });
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByLabelText(/^filter$/i)).toBeInTheDocument());

    expect(screen.getByRole("button", { name: /add data/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^bulk$/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /export data/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /export code/i })).toBeInTheDocument();
  });

  it("Export Code shows an accurate Go SDK snippet for the current filter", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ documents: [] }) });
    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByLabelText(/^filter$/i)).toBeInTheDocument());

    const filter = screen.getByLabelText(/^filter$/i);
    await user.clear(filter);
    await user.type(filter, '{{"active":false}');
    await user.click(screen.getByRole("button", { name: /^find$/i }));
    await user.click(screen.getByRole("button", { name: /export code/i }));

    const snippet = screen.getByText(/db\.Collection/);
    expect(snippet.textContent).toContain('db.Collection("users")');
    expect(snippet.textContent).toContain('veyra.Filter{"active": false}');
  });

  it("exports query results by paging through find and downloading a file", async () => {
    const page1 = Array.from({ length: 500 }, (_, i) => ({ _id: String(i) }));
    const page2 = [{ _id: "500" }];
    let findCall = 0;
    global.fetch = vi.fn().mockImplementation((url) => {
      if (url.endsWith("/find")) {
        findCall += 1;
        return Promise.resolve({ ok: true, json: async () => ({ documents: findCall === 1 ? page1 : page2 }) });
      }
      return Promise.resolve({ ok: true, json: async () => ({ documents: [] }) });
    });
    global.URL.createObjectURL = vi.fn(() => "blob:mock");
    global.URL.revokeObjectURL = vi.fn();
    const clickMock = vi.fn();
    const realCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag) => {
      const el = realCreateElement(tag);
      if (tag === "a") el.click = clickMock;
      return el;
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByRole("button", { name: /export data/i })).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /export data/i }));
    await user.click(screen.getByRole("menuitem", { name: /export query results/i }));

    await waitFor(() => expect(clickMock).toHaveBeenCalled());
    expect(findCall).toBeGreaterThanOrEqual(2); // paged through both pages
    expect(global.URL.createObjectURL).toHaveBeenCalled();
  });

  it("imports documents from a chosen JSON file via bulk insert", async () => {
    let bulkBody = null;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (url.endsWith("/documents/bulk")) {
        bulkBody = JSON.parse(init.body);
        return Promise.resolve({ ok: true, status: 201, json: async () => ({ insertedIds: ["1", "2"] }) });
      }
      return Promise.resolve({ ok: true, json: async () => ({ documents: [] }) });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByLabelText(/import json file/i)).toBeInTheDocument());

    const file = new File([JSON.stringify([{ name: "Alex" }, { name: "Bo" }])], "data.json", { type: "application/json" });
    await user.upload(screen.getByLabelText(/import json file/i), file);

    await waitFor(() => expect(bulkBody).not.toBeNull());
    expect(bulkBody).toEqual({ documents: [{ name: "Alex" }, { name: "Bo" }], ordered: false });
  });

  it("applies a bulk update to every document matching the filter, after typed confirmation", async () => {
    let patchBody = null;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (init?.method === "PATCH") {
        patchBody = JSON.parse(init.body);
        return Promise.resolve({ ok: true, json: async () => ({ matchedCount: 2, modifiedCount: 2 }) });
      }
      return Promise.resolve({ ok: true, json: async () => ({ documents: [] }) });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByRole("button", { name: /^bulk$/i })).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /^bulk$/i }));
    await user.click(screen.getByRole("menuitem", { name: /bulk update/i }));

    // The bulk panel's "Set fields" editor renders before the
    // "Insert a new document" editor further down the page.
    const setEditor = screen.getAllByLabelText("json-editor")[0];
    await user.clear(setEditor);
    await user.type(setEditor, '{{"active":true}');

    await user.click(screen.getByRole("button", { name: /apply bulk update/i }));
    await user.type(screen.getByPlaceholderText(/type "users"/i), "users");
    await user.click(screen.getByRole("button", { name: /^confirm$/i }));

    await waitFor(() => expect(patchBody).not.toBeNull());
    expect(patchBody.set).toEqual({ active: true });
  });

  it("applies a bulk delete to every document matching the filter, after typed confirmation", async () => {
    let deleteBody = null;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (init?.method === "DELETE") {
        deleteBody = JSON.parse(init.body);
        return Promise.resolve({ ok: true, json: async () => ({ deletedCount: 2 }) });
      }
      return Promise.resolve({ ok: true, json: async () => ({ documents: [] }) });
    });

    const user = userEvent.setup();
    render(<DocumentExplorer database="app" collection="users" />);
    await waitFor(() => expect(screen.getByRole("button", { name: /^bulk$/i })).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /^bulk$/i }));
    await user.click(screen.getByRole("menuitem", { name: /bulk delete/i }));
    await user.click(screen.getByRole("button", { name: /apply bulk delete/i }));
    await user.type(screen.getByPlaceholderText(/type "users"/i), "users");
    await user.click(screen.getByRole("button", { name: /^confirm$/i }));

    await waitFor(() => expect(deleteBody).not.toBeNull());
    expect(deleteBody).toEqual({ filter: {} });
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
    await waitFor(() => expect(screen.getByRole("table")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /delete/i }));
    await user.type(screen.getByPlaceholderText(/type "1"/i), "1");
    await user.click(screen.getByRole("button", { name: /confirm/i }));

    await waitFor(() => expect(screen.getByText(/no documents yet/i)).toBeInTheDocument());
  });
});
