package query

import (
	"fmt"

	"veyra/internal/engine/document"
)

// Evaluate reports whether doc matches expr.
//
// Field resolution uses document.Document.Get, so dot-path nested
// fields ("profile.country") work automatically. A missing field
// never matches a comparison or $in (it is simply absent, not equal to
// anything, not less than anything) — it only "matches" $nin and the
// negation of a comparison via $not, which is standard query-engine
// behavior (absence is not failure).
func Evaluate(doc document.Document, expr Expr) (bool, error) {
	switch e := expr.(type) {
	case AndExpr:
		for _, c := range e.Clauses {
			ok, err := Evaluate(doc, c)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		return true, nil

	case OrExpr:
		for _, c := range e.Clauses {
			ok, err := Evaluate(doc, c)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return len(e.Clauses) == 0, nil

	case NotExpr:
		ok, err := Evaluate(doc, e.Expr)
		if err != nil {
			return false, err
		}
		return !ok, nil

	case ComparisonExpr:
		return evalComparison(doc, e)

	case InExpr:
		return evalIn(doc, e)

	default:
		return false, fmt.Errorf("query: unknown expression type %T", expr)
	}
}

func evalComparison(doc document.Document, e ComparisonExpr) (bool, error) {
	fieldVal, found := doc.Get(e.Field)

	switch e.Op {
	case OpEq:
		return found && equalsWithArrayMatch(fieldVal, e.Value), nil
	case OpNe:
		return !found || !equalsWithArrayMatch(fieldVal, e.Value), nil
	case OpGt, OpGte, OpLt, OpLte:
		if !found {
			return false, nil
		}
		cmp, ok := compareOrdered(fieldVal, e.Value)
		if !ok {
			return false, nil
		}
		switch e.Op {
		case OpGt:
			return cmp > 0, nil
		case OpGte:
			return cmp >= 0, nil
		case OpLt:
			return cmp < 0, nil
		case OpLte:
			return cmp <= 0, nil
		}
	}
	return false, fmt.Errorf("query: unsupported comparison operator %q", e.Op)
}

func evalIn(doc document.Document, e InExpr) (bool, error) {
	fieldVal, found := doc.Get(e.Field)
	matched := false
	if found {
		for _, v := range e.Values {
			if equalsWithArrayMatch(fieldVal, v) {
				matched = true
				break
			}
		}
	}
	if e.Negate {
		return !matched, nil
	}
	return matched, nil
}
