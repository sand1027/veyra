import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import SecurityView from "@/components/SecurityView";

function mockFetchSequence({
  usersBefore,
  usersAfter,
  keysBefore = [],
  keysAfter = [],
  createKeyResponse,
  allowlistBefore = [],
  putAllowlistResponse,
} = {}) {
  let currentUsers = usersBefore;
  let currentKeys = keysBefore;
  return vi.fn().mockImplementation((url, init) => {
    if (url.endsWith("/users") && init?.method === "POST") {
      currentUsers = usersAfter;
      return Promise.resolve({ ok: true, status: 201, json: async () => ({}) });
    }
    if (url.includes("/users/") && init?.method === "DELETE") {
      currentUsers = usersAfter;
      return Promise.resolve({ ok: true, status: 204 });
    }
    if (url.includes("/users/") && init?.method === "PATCH") {
      return Promise.resolve({ ok: true, status: 204 });
    }
    if (url.endsWith("/users")) {
      return Promise.resolve({ ok: true, json: async () => ({ users: currentUsers }) });
    }
    if (url.endsWith("/apikeys") && init?.method === "POST") {
      currentKeys = keysAfter;
      return Promise.resolve({ ok: true, status: 201, json: async () => createKeyResponse ?? {} });
    }
    if (url.includes("/apikeys/") && init?.method === "DELETE") {
      currentKeys = keysAfter;
      return Promise.resolve({ ok: true, status: 204 });
    }
    if (url.endsWith("/apikeys")) {
      return Promise.resolve({ ok: true, json: async () => ({ keys: currentKeys }) });
    }
    if (url.endsWith("/security/allowlist") && init?.method === "PUT") {
      if (putAllowlistResponse?.status === 400) {
        return Promise.resolve({
          ok: false,
          status: 400,
          json: async () => ({ error: { code: "would_lock_out", message: putAllowlistResponse.message } }),
        });
      }
      return Promise.resolve({ ok: true, json: async () => ({ entries: putAllowlistResponse?.entries ?? [] }) });
    }
    if (url.endsWith("/security/allowlist")) {
      return Promise.resolve({ ok: true, json: async () => ({ entries: allowlistBefore }) });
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

  it("shows the access-policies reference table", async () => {
    global.fetch = mockFetchSequence({ usersBefore: [], usersAfter: [] });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/access policies/i)).toBeInTheDocument());
    expect(within(screen.getAllByRole("table")[0]).getByText("DBAdmin")).toBeInTheDocument();
  });

  it("renders an empty state with no API keys", async () => {
    global.fetch = mockFetchSequence({ usersBefore: [], usersAfter: [], keysBefore: [] });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/no api keys yet/i)).toBeInTheDocument());
  });

  it("lists existing API keys with their label and role", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [],
      keysBefore: [{ id: "key-1", label: "ci-script", role: "DBAdmin", createdAt: "2024-01-01T00:00:00Z" }],
    });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("ci-script")).toBeInTheDocument());
  });

  it("creates an API key and shows its token exactly once", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [],
      keysBefore: [],
      keysAfter: [{ id: "key-1", label: "ci-script", role: "ReadOnly", createdAt: "2024-01-01T00:00:00Z" }],
      createKeyResponse: { id: "key-1", token: "key-1.supersecretvalue", label: "ci-script", role: "ReadOnly" },
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/no api keys yet/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/key label/i), "ci-script");
    await user.click(screen.getByRole("button", { name: /create api key/i }));

    await waitFor(() => expect(screen.getByText("key-1.supersecretvalue")).toBeInTheDocument());
    expect(screen.getByText(/will not be shown again/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /dismiss/i }));
    expect(screen.queryByText("key-1.supersecretvalue")).not.toBeInTheDocument();
  });

  it("revokes an API key only after its label is typed to confirm", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [],
      keysBefore: [{ id: "key-1", label: "ci-script", role: "ReadOnly", createdAt: "2024-01-01T00:00:00Z" }],
      keysAfter: [],
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("ci-script")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /revoke/i }));
    await user.type(screen.getByPlaceholderText(/type "ci-script"/i), "ci-script");
    await user.click(screen.getByRole("button", { name: /confirm/i }));

    await waitFor(() => expect(screen.getByText(/no api keys yet/i)).toBeInTheDocument());
  });

  it("shows an unrestricted message with no allowlist entries", async () => {
    global.fetch = mockFetchSequence({ usersBefore: [], usersAfter: [], allowlistBefore: [] });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/every address is currently allowed/i)).toBeInTheDocument());
  });

  it("lists existing allowlist entries", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [],
      allowlistBefore: [{ cidr: "10.0.0.0/8", label: "office" }],
    });
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText("10.0.0.0/8")).toBeInTheDocument());
    expect(screen.getByText("office")).toBeInTheDocument();
  });

  it("adds an entry to the draft and saves the allowlist", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [],
      allowlistBefore: [],
      putAllowlistResponse: { entries: [{ cidr: "10.0.0.0/8", label: "office" }] },
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/every address is currently allowed/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/^cidr$/i), "10.0.0.0/8");
    await user.type(screen.getByLabelText(/allowlist entry label/i), "office");
    await user.click(screen.getByRole("button", { name: /add to list/i }));
    expect(screen.getByText("10.0.0.0/8")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /save allowlist/i }));
    await waitFor(() => expect(screen.getByText("office")).toBeInTheDocument());
  });

  it("shows a would-lock-you-out warning and only saves once confirmed", async () => {
    global.fetch = mockFetchSequence({
      usersBefore: [],
      usersAfter: [],
      allowlistBefore: [],
      putAllowlistResponse: { status: 400, message: "saving this list would exclude your own current address" },
    });
    const user = userEvent.setup();
    render(<SecurityView database="app" currentUsername="admin" />);
    await waitFor(() => expect(screen.getByText(/every address is currently allowed/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/^cidr$/i), "203.0.113.0/24");
    await user.click(screen.getByRole("button", { name: /add to list/i }));
    await user.click(screen.getByRole("button", { name: /save allowlist/i }));

    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
    expect(screen.getByText(/would exclude your own current address/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /save anyway/i })).toBeInTheDocument();
  });
});
