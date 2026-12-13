package query

import "veyra/internal/engine/document"

// compareOrdered returns (cmp, true) if a and b are both numeric or
// both strings (the only types with a meaningful order in this
// implementation), where cmp is -1/0/1 as a<b, a==b, a>b. It returns
// (0, false) for any other combination (e.g. comparing a string to a
// number, or either operand being null/bool/array/object) — ordering
// operators ($gt/$gte/$lt/$lte) treat "not comparable" as "does not
// match" rather than erroring, since queries routinely run across
// dynamically-typed, heterogeneous documents.
func compareOrdered(a, b document.Value) (int, bool) {
	if an, aok := a.AsNumber(); aok {
		if bn, bok := b.AsNumber(); bok {
			switch {
			case an < bn:
				return -1, true
			case an > bn:
				return 1, true
			default:
				return 0, true
			}
		}
		return 0, false
	}
	if as, aok := a.AsString(); aok {
		if bs, bok := b.AsString(); bok {
			switch {
			case as < bs:
				return -1, true
			case as > bs:
				return 1, true
			default:
				return 0, true
			}
		}
		return 0, false
	}
	return 0, false
}

// equalsWithArrayMatch reports whether fieldVal "equals" target, with
// array element-match semantics: if fieldVal is an array, it matches
// if any element equals target (docs/QUERY_ENGINE_DESIGN.md §2's array
// query example: {"tags": "vip"} matches a document whose tags array
// contains "vip"). Otherwise it's plain Value.Equal.
func equalsWithArrayMatch(fieldVal, target document.Value) bool {
	if arr, ok := fieldVal.AsArray(); ok {
		for _, elem := range arr {
			if elem.Equal(target) {
				return true
			}
		}
		return false
	}
	return fieldVal.Equal(target)
}
