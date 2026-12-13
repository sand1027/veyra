package aggregation

import "veyra/internal/engine/document"

// compareOrdered mirrors engine/query's unexported comparator of the
// same name (duplicated rather than imported — the same
// sibling-package trade-off already made between engine/sstable and
// engine/memtable, and between engine/query and engine/collection's
// own small comparators). Returns (cmp, true) for two numbers or two
// strings; (0, false) for any other combination, in which case $min/
// $max/$sort simply treat the values as incomparable rather than
// erroring.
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
