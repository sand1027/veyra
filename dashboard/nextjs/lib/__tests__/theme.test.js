import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyTheme, currentTheme, getStoredTheme, THEME_CHANGE_EVENT, THEME_STORAGE_KEY } from "@/lib/theme";

describe("lib/theme", () => {
  beforeEach(() => {
    document.documentElement.classList.remove("dark");
    window.localStorage.clear();
  });
  afterEach(() => {
    document.documentElement.classList.remove("dark");
    window.localStorage.clear();
  });

  it("defaults to light: no dark class, currentTheme() is light", () => {
    expect(document.documentElement.classList.contains("dark")).toBe(false);
    expect(currentTheme()).toBe("light");
  });

  it("applyTheme('dark') adds the dark class and persists it", () => {
    applyTheme("dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(currentTheme()).toBe("dark");
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
    expect(getStoredTheme()).toBe("dark");
  });

  it("applyTheme('light') removes the dark class", () => {
    applyTheme("dark");
    applyTheme("light");
    expect(document.documentElement.classList.contains("dark")).toBe(false);
    expect(currentTheme()).toBe("light");
  });

  it("applyTheme dispatches THEME_CHANGE_EVENT with the new theme", () => {
    let received = null;
    const handler = (e) => {
      received = e.detail;
    };
    window.addEventListener(THEME_CHANGE_EVENT, handler);
    applyTheme("dark");
    window.removeEventListener(THEME_CHANGE_EVENT, handler);
    expect(received).toBe("dark");
  });

  it("getStoredTheme() returns null when nothing was ever stored", () => {
    expect(getStoredTheme()).toBeNull();
  });
});
