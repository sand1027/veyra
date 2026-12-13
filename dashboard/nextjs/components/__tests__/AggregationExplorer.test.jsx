import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

vi.mock("@monaco-editor/react", () => ({
  default: ({ value, onChange }) => (
    <textarea aria-label="json-editor" value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

const { default: AggregationExplorer } = await import("@/components/AggregationExplorer");

function mockFetch(documents) {
  return vi.fn().mockImplementation((url) => {
    if (url.endsWith("/collections")) {
      return Promise.resolve({ ok: true, json: async () => ({ collections: ["orders"] }) });
    }
    if (url.endsWith("/aggregate")) {
      return Promise.resolve({ ok: true, json: async () => ({ documents }) });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("AggregationExplorer", () => {
  afterEach(() => vi.restoreAllMocks());

  it("adds a stage via the picker and reflects it in both the stage list and the editor", async () => {
    global.fetch = mockFetch([]);
    const user = userEvent.setup();
    render(<AggregationExplorer database="app" />);

    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());
    await user.selectOptions(screen.getByLabelText(/add stage/i), "$match");

    expect(within(screen.getByRole("list")).getByText("$match")).toBeInTheDocument();
    expect(screen.getByLabelText("json-editor").value).toContain("$match");
  });

  it("reorders and removes stages, keeping the editor in sync", async () => {
    global.fetch = mockFetch([]);
    const user = userEvent.setup();
    render(<AggregationExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    await user.selectOptions(screen.getByLabelText(/add stage/i), "$match");
    await user.selectOptions(screen.getByLabelText(/add stage/i), "$limit");

    const stageNames = () => within(screen.getByRole("list")).getAllByText(/^\$/).map((el) => el.textContent);
    expect(stageNames()).toEqual(["$match", "$limit"]);

    await user.click(screen.getByLabelText(/move stage 2 up/i));
    expect(stageNames()).toEqual(["$limit", "$match"]);

    await user.click(screen.getByLabelText(/remove stage 1/i));
    expect(stageNames()).toEqual(["$match"]);
  });

  it("runs the pipeline and shows results", async () => {
    global.fetch = mockFetch([{ _id: "US", total: 30 }]);
    const user = userEvent.setup();
    render(<AggregationExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /^run$/i }));
    await waitFor(() => expect(screen.getByText(/results \(1\)/i)).toBeInTheDocument());
    expect(screen.getByText('"US"')).toBeInTheDocument();
  });

  it("disables Run and shows a parse error when the pipeline JSON is invalid", async () => {
    global.fetch = mockFetch([]);
    const user = userEvent.setup();
    render(<AggregationExplorer database="app" />);
    await waitFor(() => expect(screen.getByLabelText(/collection/i)).toBeInTheDocument());

    const editor = screen.getByLabelText("json-editor");
    await user.clear(editor);
    await user.type(editor, "not json");

    expect(screen.getByText(/pipeline must be valid json/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^run$/i })).toBeDisabled();
  });
});
