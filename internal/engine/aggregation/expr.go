package aggregation

import (
	"strings"

	"veyra/internal/engine/document"
)

// resolveExpr resolves an aggregation expression against doc. Per
// docs/INDEXING_AND_AGGREGATION.md §9.2's documented MVP scope,
// expressions are limited to:
//   - a field reference: a string starting with "$", e.g. "$status"
//     (resolves via document.Document.Get, so dot-paths work too).
//   - a literal: any other value (string/number/bool/nil), used as-is.
//
// Computed expressions beyond field references (arithmetic, string
// operations, ...) are explicitly out of scope here, per that same
// documented limitation — not attempted.
func resolveExpr(doc document.Document, expr interface{}) (document.Value, bool) {
	if s, ok := expr.(string); ok && strings.HasPrefix(s, "$") {
		return doc.Get(s[1:])
	}
	v, err := document.FromGo(expr)
	if err != nil {
		return document.Value{}, false
	}
	return v, true
}

// fieldRefPath returns the field path if expr is a field reference
// ("$foo" -> "foo"), or ("", false) otherwise.
func fieldRefPath(expr interface{}) (string, bool) {
	if s, ok := expr.(string); ok && strings.HasPrefix(s, "$") && len(s) > 1 {
		return s[1:], true
	}
	return "", false
}
