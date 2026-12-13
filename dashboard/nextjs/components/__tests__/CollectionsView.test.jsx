import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import CollectionsView from "@/components/CollectionsView";

describe("CollectionsView", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("shows a loading state before the first response arrives", () => {
    global.fetch = vi.fn(() => new Promise(() => {}));
    render(<CollectionsView database="app" />);
    expect(screen.getByRole("status", { name: /loading collections/i })).toBeInTheDocument();
  });

  it("renders an empty state when there are no collections", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ collections: [] }) });
    render(<CollectionsView database="app" />);
    await waitFor(() => expect(screen.getByText(/no collections yet/i)).toBeInTheDocument());
  });

  it("lists collections returned by the backend", async () => {
    global.fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ collections: ["users", "orders"] }) });
    render(<CollectionsView database="app" />);
    await waitFor(() => expect(screen.getByText("users")).toBeInTheDocument());
    expect(screen.getByText("orders")).toBeInTheDocument();
  });

  it("creates a new collection and reloads the list", async () => {
    let created = false;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (init?.method === "POST") {
        created = true;
        expect(url).toBe("/api/databases/app/collections");
        expect(JSON.parse(init.body)).toEqual({ name: "products" });
        return Promise.resolve({ ok: true, status: 201, json: async () => ({}) });
      }
      return Promise.resolve({
        ok: true,
        json: async () => ({ collections: created ? ["products"] : [] }),
      });
    });

    const user = userEvent.setup();
    render(<CollectionsView database="app" />);
    await waitFor(() => expect(screen.getByText(/no collections yet/i)).toBeInTheDocument());

    await user.type(screen.getByLabelText(/new collection name/i), "products");
    await user.click(screen.getByRole("button", { name: /^create$/i }));

    await waitFor(() => expect(screen.getByText("products")).toBeInTheDocument());
  });

  it("deletes a collection only after the name is typed to confirm", async () => {
    let deleted = false;
    global.fetch = vi.fn().mockImplementation((url, init) => {
      if (init?.method === "DELETE") {
        deleted = true;
        expect(url).toBe("/api/databases/app/collections/users");
        return Promise.resolve({ ok: true, status: 204 });
      }
      return Promise.resolve({
        ok: true,
        json: async () => ({ collections: deleted ? [] : ["users"] }),
      });
    });

    const user = userEvent.setup();
    render(<CollectionsView database="app" />);
    await waitFor(() => expect(screen.getByText("users")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: /delete/i }));
    const confirmButton = screen.getByRole("button", { name: /confirm/i });
    expect(confirmButton).toBeDisabled();

    await user.type(screen.getByPlaceholderText(/type "users"/i), "users");
    expect(confirmButton).toBeEnabled();
    await user.click(confirmButton);

    await waitFor(() => expect(screen.getByText(/no collections yet/i)).toBeInTheDocument());
  });

  it("shows an error banner when loading fails", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      status: 502,
      json: async () => ({ error: { code: "unavailable", message: "backend unreachable" } }),
    });
    render(<CollectionsView database="app" />);
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(/backend unreachable/i));
  });
});
