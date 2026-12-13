import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import ChangeStreamsView from "@/components/ChangeStreamsView";

/**
 * jsdom has no built-in EventSource; stand in with a minimal fake
 * that the test controls directly (triggering onopen/onmessage/
 * onerror on demand), tracking every instance created so a test can
 * drive the most recent one.
 */
class FakeEventSource {
  constructor(url) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }
  close() {
    this.closed = true;
  }
}
FakeEventSource.instances = [];

describe("ChangeStreamsView", () => {
  beforeEach(() => {
    FakeEventSource.instances = [];
    global.EventSource = FakeEventSource;
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ collections: ["users"] }) });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("shows a connecting status before the stream opens", async () => {
    render(<ChangeStreamsView database="app" />);
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(1));
    expect(screen.getByText("connecting")).toBeInTheDocument();
  });

  it("shows live status once the stream opens and lists incoming events", async () => {
    render(<ChangeStreamsView database="app" />);
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(1));
    const source = FakeEventSource.instances[0];

    act(() => source.onopen());
    await waitFor(() => expect(screen.getByText("live")).toBeInTheDocument());

    act(() =>
      source.onmessage({
        data: JSON.stringify({ seq: 1, collection: "users", op: "insert", documentId: "1", after: { name: "Alex" } }),
      }),
    );
    await waitFor(() => expect(screen.getByRole("button", { name: /users/i })).toBeInTheDocument());
    expect(screen.getByText("insert")).toBeInTheDocument();
  });

  it("expands to show before/after on click", async () => {
    render(<ChangeStreamsView database="app" />);
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(1));
    const source = FakeEventSource.instances[0];
    act(() =>
      source.onmessage({
        data: JSON.stringify({
          seq: 1,
          collection: "users",
          op: "update",
          documentId: "1",
          before: { balance: 100 },
          after: { balance: 90 },
        }),
      }),
    );
    await waitFor(() => expect(screen.getByRole("button", { name: /users/i })).toBeInTheDocument());

    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /users/i }));
    expect(screen.getByText(/"balance": 100/)).toBeInTheDocument();
    expect(screen.getByText(/"balance": 90/)).toBeInTheDocument();
  });

  it("shows reconnecting status on a stream error", async () => {
    render(<ChangeStreamsView database="app" />);
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(1));
    act(() => FakeEventSource.instances[0].onerror());
    await waitFor(() => expect(screen.getByText("reconnecting")).toBeInTheDocument());
  });

  it("reconnects with a new EventSource when the collection filter changes", async () => {
    const user = userEvent.setup();
    render(<ChangeStreamsView database="app" />);
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(1));
    expect(FakeEventSource.instances[0].url).toBe("/api/databases/app/watch");

    await user.selectOptions(screen.getByLabelText(/filter by collection/i), "users");
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(2));
    expect(FakeEventSource.instances[1].url).toBe("/api/databases/app/watch?collection=users");
    expect(FakeEventSource.instances[0].closed).toBe(true);
  });
});
