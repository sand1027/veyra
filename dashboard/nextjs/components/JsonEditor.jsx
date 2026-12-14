"use client";

import { useEffect, useState } from "react";
import Editor from "@monaco-editor/react";
import { currentTheme, THEME_CHANGE_EVENT } from "@/lib/theme";

/**
 * JsonEditor is the shared Monaco-based JSON editor
 * (docs/FRONTEND_DESIGN.md §4), used by Document Explorer's
 * insert/edit forms and Query/Aggregation Explorer. A thin wrapper:
 * callers own the actual text value and validity, this just renders
 * the editor consistently (height, language) and reports onChange
 * with Monaco's raw string value, not a parsed object — JSON
 * parsing/validation is the caller's concern since "invalid JSON
 * typed so far" is a normal, expected editing state, not an error.
 *
 * Its Monaco theme follows the dashboard's own light/dark theme
 * (lib/theme.js) instead of being hardcoded to "vs-dark" — a dark
 * code box sitting inside an otherwise light page looked like a
 * broken, inconsistent input rather than a normal editable field,
 * which is exactly the kind of "doesn't look like an input" problem
 * worth fixing deliberately rather than leaving as a fixed dark
 * widget regardless of the surrounding page.
 */
export default function JsonEditor({ value, onChange, height = "240px", readOnly = false }) {
  const [theme, setTheme] = useState("light");

  useEffect(() => {
    setTheme(currentTheme());
    function handleThemeChange(e) {
      setTheme(e.detail);
    }
    window.addEventListener(THEME_CHANGE_EVENT, handleThemeChange);
    return () => window.removeEventListener(THEME_CHANGE_EVENT, handleThemeChange);
  }, []);

  return (
    <div className="overflow-hidden rounded-md border border-border">
      <Editor
        height={height}
        defaultLanguage="json"
        theme={theme === "dark" ? "vs-dark" : "light"}
        value={value}
        onChange={(v) => onChange?.(v ?? "")}
        options={{
          readOnly,
          minimap: { enabled: false },
          fontSize: 13,
          scrollBeyondLastLine: false,
          automaticLayout: true,
        }}
      />
    </div>
  );
}
