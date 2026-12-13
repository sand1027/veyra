import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

const push = vi.fn();
const refresh = vi.fn();
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push, refresh }),
}));

const { default: LoginPage } = await import("@/app/login/page");

describe("LoginPage", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    push.mockClear();
    refresh.mockClear();
  });

  it("submits the form to /api/login and navigates to the dashboard on success", async () => {
    global.fetch = vi.fn().mockImplementation((url, init) => {
      expect(url).toBe("/api/login");
      expect(JSON.parse(init.body)).toEqual({ database: "app", username: "admin", password: "pass1234" });
      return Promise.resolve({
        ok: true,
        json: async () => ({ database: "app", role: "DBAdmin", username: "admin" }),
      });
    });

    const user = userEvent.setup();
    render(<LoginPage />);

    await user.type(screen.getByLabelText(/database/i), "app");
    await user.type(screen.getByLabelText(/username/i), "admin");
    await user.type(screen.getByLabelText(/password/i), "pass1234");
    await user.click(screen.getByRole("button", { name: /sign in/i }));

    await waitFor(() => expect(push).toHaveBeenCalledWith("/"));
    expect(refresh).toHaveBeenCalled();
  });

  it("shows the server's error message and does not navigate on a failed login", async () => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: false,
      json: async () => ({ error: { code: "login_failed", message: "invalid username or password" } }),
    });

    const user = userEvent.setup();
    render(<LoginPage />);

    await user.type(screen.getByLabelText(/database/i), "app");
    await user.type(screen.getByLabelText(/username/i), "admin");
    await user.type(screen.getByLabelText(/password/i), "wrong");
    await user.click(screen.getByRole("button", { name: /sign in/i }));

    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent(/invalid username or password/i));
    expect(push).not.toHaveBeenCalled();
  });
});
