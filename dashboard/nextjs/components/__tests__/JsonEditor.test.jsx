import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { act } from "@testing-library/react";
import { vi } from "vitest";

vi.mock("@monaco-editor/react", () => ({
  default: ({ value, onChange, theme }) => (
    <textarea aria-label="json-editor" data-theme={theme} value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

const { default: JsonEditor } = await import("@/components/JsonEditor");
const { applyTheme } = await import("@/lib/theme");

describe("JsonEditor", () => {
  beforeEach(() => {
    document.documentElement.classList.remove("dark");
    window.localStorage.clear();
  });
  afterEach(() => {
    document.documentElement.classList.remove("dark");
    window.localStorage.clear();
  });

  it("uses the light Monaco theme by default", () => {
    render(<JsonEditor value="{}" onChange={() => {}} />);
    expect(screen.getByLabelText("json-editor")).toHaveAttribute("data-theme", "light");
  });

  it("uses the dark Monaco theme when the page is already in dark mode", () => {
    document.documentElement.classList.add("dark");
    render(<JsonEditor value="{}" onChange={() => {}} />);
    expect(screen.getByLabelText("json-editor")).toHaveAttribute("data-theme", "vs-dark");
  });

  it("switches Monaco theme live when the app theme is toggled elsewhere", () => {
    render(<JsonEditor value="{}" onChange={() => {}} />);
    expect(screen.getByLabelText("json-editor")).toHaveAttribute("data-theme", "light");

    act(() => {
      applyTheme("dark");
    });

    expect(screen.getByLabelText("json-editor")).toHaveAttribute("data-theme", "vs-dark");
  });
});
