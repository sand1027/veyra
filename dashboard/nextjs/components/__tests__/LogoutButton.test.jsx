import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

const push = vi.fn();
const refresh = vi.fn();
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push, refresh }),
}));

const { default: LogoutButton } = await import("@/components/LogoutButton");

describe("LogoutButton", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    push.mockClear();
    refresh.mockClear();
  });

  it("calls /api/logout and navigates to /login", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(url).toBe("/api/logout");
      expect(init.method).toBe("POST");
      return Promise.resolve({ ok: true, json: async () => ({ ok: true }) });
    });

    const user = userEvent.setup();
    render(<LogoutButton />);
    await user.click(screen.getByRole("button", { name: /sign out/i }));

    await waitFor(() => expect(push).toHaveBeenCalledWith("/login"));
    expect(refresh).toHaveBeenCalled();
  });

  it("still navigates to /login even if the logout call fails", async () => {
    global.fetch = vi.fn().mockRejectedValue(new Error("network error"));

    const user = userEvent.setup();
    render(<LogoutButton />);
    await user.click(screen.getByRole("button", { name: /sign out/i }));

    await waitFor(() => expect(push).toHaveBeenCalledWith("/login"));
  });
});
