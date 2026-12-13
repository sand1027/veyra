package collection

import (
	"fmt"
	"sort"

	"veyra/internal/engine/document"
)

// Update is Milestone 4's minimal update specification: set top-level
// fields and/or unset top-level fields. Like Filter, this is an
// intentionally minimal placeholder — richer update operators
// ($inc, nested-path $set, array operators, ...) are future work once
// a concrete need is identified; the roadmap does not call for them at
// this milestone and inventing them now would be unrequested scope.
//
// "_id" may not be set or unset: identity is immutable after insert in
// this implementation.
type Update struct {
	Set   map[string]interface{}
	Unset []string
}

// Apply returns a new Document with upd applied to doc. doc is not
// mutated (Document/Object are immutable, per engine/document's
// design).
func Apply(doc document.Document, upd Update) (document.Document, error) {
	obj := doc.Object()

	unsetKeys := append([]string(nil), upd.Unset...)
	sort.Strings(unsetKeys)
	for _, k := range unsetKeys {
		if k == "_id" {
			return document.Document{}, fmt.Errorf("collection: _id cannot be unset")
		}
		obj = obj.Without(k)
	}

	setKeys := make([]string, 0, len(upd.Set))
	for k := range upd.Set {
		setKeys = append(setKeys, k)
	}
	sort.Strings(setKeys) // deterministic application order

	for _, k := range setKeys {
		if k == "_id" {
			return document.Document{}, fmt.Errorf("collection: _id cannot be modified by update")
		}
		val, err := document.FromGo(upd.Set[k])
		if err != nil {
			return document.Document{}, fmt.Errorf("collection: update value for %q: %w", k, err)
		}
		var err2 error
		obj, err2 = obj.With(k, val)
		if err2 != nil {
			return document.Document{}, fmt.Errorf("collection: applying $set for %q: %w", k, err2)
		}
	}

	return document.FromObject(obj)
}

// IsEmpty reports whether upd specifies no changes at all (a no-op
// update, which callers may want to reject as likely a caller bug).
func (upd Update) IsEmpty() bool {
	return len(upd.Set) == 0 && len(upd.Unset) == 0
}
