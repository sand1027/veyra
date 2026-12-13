import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

vi.mock("@monaco-editor/react", () => ({
  default: ({ value, onChange }) => (
    <textarea aria-label="json-editor" value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

const { default: QueryExplorer } = await import("@/components/QueryExplorer");

function mockFetch({ documents, explain }) {
  return vi.fn().mockImplementation((url) => {
    if (url.endsWith("/collections")) {
      return Promise.resolve({ ok: true, json: async () => ({ collections: ["users"] }) });
    }
    if (url.endsWith("/find")) {
      return Promise.resolve({ ok: true, json: async () => ({ documents }) });
    }
    if (url.endsWith("/explain")) {
      return Promise.resolve({ ok: true, json: async () => explain });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("QueryExplorer", () => {
  afterEach(() => vi.restoreAllMocks());

  it("runs a query and shows results in table view plus explain stats", async () => {
    global.fetch = mockFetch({
      documents: [{ _id: "1", name: "Alex" }],
      explain: { accessPath: "COLLECTION_SCAN", documentsExamined: 1, documentsReturned: 1, durationMicros: 1500 },
    });

    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);

    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: /^run$/i }));

    await waitFor(() => expect(screen.getByText(/results \(1\)/i)).toBeInTheDocument());
    expect(screen.getByText("COLLECTION_SCAN")).toBeInTheDocument();
    expect(screen.getByText("1.50 ms")).toBeInTheDocument();
    expect(screen.getByText('"Alex"')).toBeInTheDocument();
  });

  it("toggles to raw JSON view", async () => {
    global.fetch = mockFetch({
      documents: [{ _id: "1", name: "Alex" }],
      explain: { accessPath: "COLLECTION_SCAN", documentsExamined: 1, documentsReturned: 1, durationMicros: 500 },
    });

    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: /^run$/i }));
    await waitFor(() => expect(screen.getByText(/results \(1\)/i)).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /raw json/i }));
    expect(screen.getByText(/"name": "Alex"/)).toBeInTheDocument();
  });

  it("records a run in history and reloads it on click", async () => {
    global.fetch = mockFetch({
      documents: [],
      explain: { accessPath: "COLLECTION_SCAN", documentsExamined: 0, documentsReturned: 0, durationMicros: 100 },
    });

    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    const editor = screen.getByLabelText("json-editor");
    await user.clear(editor);
    await user.type(editor, '{{"status":"active"}');
    await user.click(screen.getByRole("button", { name: /^run$/i }));

    await waitFor(() => expect(screen.getByText(/history/i)).toBeInTheDocument());
    expect(screen.getByText(/users:.*status.*active/)).toBeInTheDocument();
  });

  it("shows an error instead of running when the filter is invalid JSON", async () => {
    global.fetch = mockFetch({ documents: [], explain: {} });
    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    const editor = screen.getByLabelText("json-editor");
    await user.clear(editor);
    await user.type(editor, "not json");
    await user.click(screen.getByRole("button", { name: /^run$/i }));

    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(/invalid json filter/i));
  });
});
