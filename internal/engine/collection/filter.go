package collection

import (
	"fmt"

	"veyra/internal/engine/document"
)

// Filter is Milestone 4's minimal match predicate: exact equality on
// one or more field paths (dot-notation supported via
// document.Document.Get, e.g. "profile.country"), ANDed together. An
// empty or nil Filter matches every document.
//
// This is explicitly a placeholder for Milestone 5's real query engine
// (comparison/logical operators, array matching, index selection — see
// docs/QUERY_ENGINE_DESIGN.md), which supersedes this type. It exists
// now only so Milestone 4's CRUD operations have *something* usable to
// select documents with, per the roadmap's "ensure all operations use
// the actual storage engine" requirement — it is not meant to be
// extended into the full query language in place; Milestone 5 replaces
// it with a proper parser/planner/executor.
type Filter map[string]interface{}

// Matches reports whether doc satisfies f.
func Matches(doc document.Document, f Filter) (bool, error) {
	for path, want := range f {
		got, ok := doc.Get(path)
		if !ok {
			return false, nil
		}
		wantVal, err := document.FromGo(want)
		if err != nil {
			return false, fmt.Errorf("collection: filter value for %q: %w", path, err)
		}
		if !got.Equal(wantVal) {
			return false, nil
		}
	}
	return true, nil
}
