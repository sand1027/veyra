"use client";

import Editor from "@monaco-editor/react";

/**
 * JsonEditor is the shared Monaco-based JSON editor
 * (docs/FRONTEND_DESIGN.md §4), used by Document Explorer's
 * insert/edit forms and (later) Query/Aggregation Explorer. A thin
 * wrapper: callers own the actual text value and validity, this just
 * renders the editor consistently (height, language, dark theme
 * matching the console's own dark-mode-first direction) and reports
 * onChange with Monaco's raw string value, not a parsed object — JSON
 * parsing/validation is the caller's concern since "invalid JSON
 * typed so far" is a normal, expected editing state, not an error.
 */
export default function JsonEditor({ value, onChange, height = "240px", readOnly = false }) {
  return (
    <div className="overflow-hidden rounded-md border border-border">
      <Editor
        height={height}
        defaultLanguage="json"
        theme="vs-dark"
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
