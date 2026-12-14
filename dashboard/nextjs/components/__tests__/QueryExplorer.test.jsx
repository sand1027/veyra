import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import QueryExplorer from "@/components/QueryExplorer";

function mockFetch({ documents, explain }) {
  return vi.fn().mockImplementation((url, init) => {
    if (url.endsWith("/collections")) {
      return Promise.resolve({ ok: true, json: async () => ({ collections: ["users"] }) });
    }
    if (url.endsWith("/find")) {
      return Promise.resolve({ ok: true, json: async () => ({ documents }), _body: init?.body });
    }
    if (url.endsWith("/explain")) {
      return Promise.resolve({ ok: true, json: async () => explain });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("QueryExplorer", () => {
  afterEach(() => vi.restoreAllMocks());

  it("has a single-line filter input, not a multi-line editor", async () => {
    global.fetch = mockFetch({ documents: [], explain: {} });
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    const filter = screen.getByLabelText(/^filter$/i);
    expect(filter.tagName).toBe("INPUT");
  });

  it("runs a query and shows results in table view plus explain stats", async () => {
    global.fetch = mockFetch({
      documents: [{ _id: "1", name: "Alex" }],
      explain: { accessPath: "COLLECTION_SCAN", documentsExamined: 1, documentsReturned: 1, durationMicros: 1500 },
    });

    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);

    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: /^find$/i }));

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
    await user.click(screen.getByRole("button", { name: /^find$/i }));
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

    const filter = screen.getByLabelText(/^filter$/i);
    await user.clear(filter);
    await user.type(filter, '{{"status":"active"}');
    await user.click(screen.getByRole("button", { name: /^find$/i }));

    await waitFor(() => expect(screen.getByText(/history/i)).toBeInTheDocument());
    expect(screen.getByText(/users:.*status.*active/)).toBeInTheDocument();
  });

  it("shows an error instead of running when the filter is invalid JSON", async () => {
    global.fetch = mockFetch({ documents: [], explain: {} });
    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    const filter = screen.getByLabelText(/^filter$/i);
    await user.clear(filter);
    await user.type(filter, "not json");
    await user.click(screen.getByRole("button", { name: /^find$/i }));

    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(/invalid json filter/i));
  });

  it("resets the filter and options back to defaults", async () => {
    global.fetch = mockFetch({ documents: [], explain: {} });
    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    const filter = screen.getByLabelText(/^filter$/i);
    await user.clear(filter);
    await user.type(filter, '{{"a":1}');
    await user.click(screen.getByRole("button", { name: /reset/i }));

    expect(screen.getByLabelText(/^filter$/i)).toHaveValue("{}");
  });

  it("expands Options and includes sort/skip/limit/projection in the request", async () => {
    global.fetch = mockFetch({ documents: [], explain: {} });
    const user = userEvent.setup();
    render(<QueryExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /options/i }));
    await user.type(screen.getByLabelText(/sort field/i), "createdAt");
    await user.click(screen.getByLabelText(/descending/i));
    await user.type(screen.getByLabelText(/project fields/i), "name, age");
    await user.type(screen.getByLabelText(/^skip$/i), "5");
    await user.type(screen.getByLabelText(/^limit$/i), "10");
    await user.click(screen.getByRole("button", { name: /^find$/i }));

    await waitFor(() => expect(global.fetch).toHaveBeenCalledWith(expect.stringContaining("/find"), expect.anything()));
    const findCall = global.fetch.mock.calls.find(([url]) => url.endsWith("/find"));
    const body = JSON.parse(findCall[1].body);
    expect(body.sort).toEqual([{ field: "createdAt", descending: true }]);
    expect(body.projection).toEqual({ include: true, fields: ["name", "age"] });
    expect(body.skip).toBe(5);
    expect(body.limit).toBe(10);
  });
});
