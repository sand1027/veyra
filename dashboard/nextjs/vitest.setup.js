import "@testing-library/jest-dom/vitest";

// jsdom has no ResizeObserver; React Flow (Replication page) and any
// future chart library (recharts, Performance page) measure their
// container with one on mount, so every test that renders them needs
// at least a no-op implementation instead of a ReferenceError.
if (typeof globalThis.ResizeObserver === "undefined") {
  globalThis.ResizeObserver = class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

// jsdom 25+ only implements window.localStorage for a real
// (non-opaque) document origin, which this project's jsdom
// environment isn't configured with — lib/theme.js (and anything else
// that persists a browser preference) needs a working localStorage in
// every test, not just in an actual browser, so polyfill a minimal
// synchronous in-memory one when jsdom's own isn't available.
if (typeof globalThis.localStorage === "undefined" || globalThis.localStorage === null) {
  const store = new Map();
  const memoryLocalStorage = {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => store.set(key, String(value)),
    removeItem: (key) => store.delete(key),
    clear: () => store.clear(),
    key: (index) => Array.from(store.keys())[index] ?? null,
    get length() {
      return store.size;
    },
  };
  Object.defineProperty(globalThis, "localStorage", { value: memoryLocalStorage, configurable: true });
  Object.defineProperty(globalThis.window, "localStorage", { value: memoryLocalStorage, configurable: true });
}
