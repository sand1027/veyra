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
