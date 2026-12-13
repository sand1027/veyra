import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import SecurityView from "@/components/SecurityView";

function mockFetchSequence({ usersBefore, usersAfter }) {
  let current = usersBefore;
  return vi.fn().mockImplementation((url, init) => {
    if (url.endsWith("/users") && init?.method === "POST") {
      current = usersAfter;
      return Promise.resolve({ ok: true, status: 201, json: async () => ({}) });
    }
    if (url.includes("/users/") && init?.method === "DELETE") {
      current = usersAfter;
      return Promise.resolve({ ok: true, status: 204 });
    }
    if (url.includes("/users/") && init?.method === "PATCH") {
      return Promise.resolve({ ok: true, status: 204 });
    }
    if (url.endsWith("/users")) {
      return Promise.resolve({ ok: true, json: async () => ({ users: current }) });
    }
    return Promise.resolve({ ok: true, json: async () => ({}) });
  });
}

describe("SecurityView", () => {
  afterEach(() => vi.restoreAllMocks());

  it("renders an empty state with no users", async () => {
    global.fetch = mockFetchSequence({ usersBefore: [], usersAfter: [] });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/no users yet/i)).toBeInTheDocument());
  });

  it("lists users with their role and marks the current user as (you)", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [
        { username: "admin", role: "DBAdmin" },
        { username: "alice", role: "ReadWrite" },
      ],
      usersAfter: [],
    });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("alice")).toBeInTheDocument());
    expect(screen.getByText("(you)")).toBeInTheDocument();
    expect(within(screen.getAllByRole("table")[0]).getByText("ReadWrite")).toBeInTheDocument();
  });

  it("does not render delete/reset controls for the current user's own row", async () => {
    global.fetch = mockFetchSequence({ usersBefore: [{ username: "admin", role: "DBAdmin" }], usersAfter: [] });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("admin")).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: /delete/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /reset password/i })).not.toBeInTheDocument();
  });

  it("creates a user with the selected role and reloads", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [{ username: "bob", role: "ReadOnly" }],
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/no users yet/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/username/i), "bob");
    await user.type(screen.getByLabelText(/password/i), "pass1234");
    await user.click(screen.getByRole("button", { name: /create user/i }));

    await waitFor(() => expect(screen.getByText("bob")).toBeInTheDocument());
  });

  it("deletes a user only after the name is typed to confirm", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [{ username: "alice", role: "ReadOnly" }],
      usersAfter: [],
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("alice")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /delete/i }));
    await user.type(screen.getByPlaceholderText(/type "alice"/i), "alice");
    await user.click(screen.getByRole("button", { name: /confirm/i }));

    await waitFor(() => expect(screen.getByText(/no users yet/i)).toBeInTheDocument());
  });

  it("resets a user's password via the inline form", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [{ username: "alice", role: "ReadOnly" }],
      usersAfter: [],
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("alice")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /reset password/i }));
    await user.type(screen.getByLabelText(/new password for alice/i), "new-pass");
    await user.click(screen.getByRole("button", { name: /^save$/i }));

    await waitFor(() => expect(screen.queryByLabelText(/new password for alice/i)).not.toBeInTheDocument());
  });

  it("shows the access-policies reference table and not-yet-available notices", async () => {
    global.fetch = mockFetchSequence({ usersBefore: [], usersAfter: [] });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/access policies/i)).toBeInTheDocument());
    expect(screen.getByText(/api keys/i)).toBeInTheDocument();
    expect(screen.getByText(/ip allowlisting/i)).toBeInTheDocument();
    expect(screen.getAllByText(/not yet available/i)).toHaveLength(2);
  });
});
