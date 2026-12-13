package query

import (
	"fmt"
	"strings"

	"veyra/internal/engine/document"
)

// M is a structured filter document, per docs/QUERY_ENGINE_DESIGN.md §2:
//
//	M{
//	  "$and": []interface{}{
//	    M{"status": "active"},
//	    M{"age": M{"$gte": 18, "$lt": 65}},
//	  },
//	}
//
// A bare (non-$-prefixed) key with a non-operator-map value is sugar
// for equality: M{"status": "active"} means status == "active".
type M map[string]interface{}

var comparisonOperators = map[string]CompareOp{
	"$eq": OpEq, "$ne": OpNe, "$gt": OpGt, "$gte": OpGte, "$lt": OpLt, "$lte": OpLte,
}

// Parse validates and converts a filter document into an Expr tree.
// A nil or empty filter matches every document (Parse returns a
// trivially-true AndExpr with no clauses).
func Parse(filter M) (Expr, error) {
	return parseObject(filter)
}

func parseObject(m M) (Expr, error) {
	var clauses []Expr
	for key, value := range m {
		expr, err := parseKey(key, value)
		if err != nil {
			return nil, err
		}
		clauses = append(clauses, expr)
	}
	return AndExpr{Clauses: clauses}, nil
}

func parseKey(key string, value interface{}) (Expr, error) {
	switch key {
	case "$and":
		return parseLogicalArray(key, value, func(clauses []Expr) Expr { return AndExpr{Clauses: clauses} })
	case "$or":
		return parseLogicalArray(key, value, func(clauses []Expr) Expr { return OrExpr{Clauses: clauses} })
	case "$not":
		sub, ok := value.(M)
		if !ok {
			if asMap, ok2 := value.(map[string]interface{}); ok2 {
				sub = M(asMap)
			} else {
				return nil, fmt.Errorf("query: $not requires a filter document, got %T", value)
			}
		}
		inner, err := parseObject(sub)
		if err != nil {
			return nil, err
		}
		return NotExpr{Expr: inner}, nil
	default:
		if strings.HasPrefix(key, "$") {
			return nil, fmt.Errorf("query: unknown top-level operator %q", key)
		}
		return parseField(key, value)
	}
}

func parseLogicalArray(key string, value interface{}, build func([]Expr) Expr) (Expr, error) {
	arr, ok := value.([]interface{})
	if !ok {
		arr2, ok2 := value.([]M)
		if !ok2 {
			return nil, fmt.Errorf("query: %s requires a non-empty array, got %T", key, value)
		}
		for _, m := range arr2 {
			arr = append(arr, m)
		}
	}
	if len(arr) == 0 {
		return nil, fmt.Errorf("query: %s must not be an empty array", key)
	}
	clauses := make([]Expr, 0, len(arr))
	for i, item := range arr {
		var sub M
		switch v := item.(type) {
		case M:
			sub = v
		case map[string]interface{}:
			sub = M(v)
		default:
			return nil, fmt.Errorf("query: %s[%d] must be a filter document, got %T", key, i, item)
		}
		expr, err := parseObject(sub)
		if err != nil {
			return nil, err
		}
		clauses = append(clauses, expr)
	}
	return build(clauses), nil
}

func parseField(field string, value interface{}) (Expr, error) {
	if field == "" {
		return nil, fmt.Errorf("query: field path must not be empty")
	}

	opMap, isOpMap, err := asOperatorMap(value)
	if err != nil {
		return nil, fmt.Errorf("query: field %q: %w", field, err)
	}
	if !isOpMap {
		val, err := document.FromGo(value)
		if err != nil {
			return nil, fmt.Errorf("query: field %q: invalid value: %w", field, err)
		}
		return ComparisonExpr{Field: field, Op: OpEq, Value: val}, nil
	}

	var clauses []Expr
	for opKey, opVal := range opMap {
		if op, ok := comparisonOperators[opKey]; ok {
			val, err := document.FromGo(opVal)
			if err != nil {
				return nil, fmt.Errorf("query: field %q %s: invalid value: %w", field, opKey, err)
			}
			clauses = append(clauses, ComparisonExpr{Field: field, Op: op, Value: val})
			continue
		}
		switch opKey {
		case "$in", "$nin":
			values, err := parseValueArray(opVal)
			if err != nil {
				return nil, fmt.Errorf("query: field %q %s: %w", field, opKey, err)
			}
			clauses = append(clauses, InExpr{Field: field, Values: values, Negate: opKey == "$nin"})
		default:
			return nil, fmt.Errorf("query: field %q: unknown operator %q", field, opKey)
		}
	}
	if len(clauses) == 1 {
		return clauses[0], nil
	}
	return AndExpr{Clauses: clauses}, nil
}

// asOperatorMap reports whether value is a map whose keys are all
// operator names (every key starts with "$"). A map with a mix of
// "$"-prefixed and plain keys is rejected as ambiguous.
func asOperatorMap(value interface{}) (map[string]interface{}, bool, error) {
	var m map[string]interface{}
	switch v := value.(type) {
	case M:
		m = v
	case map[string]interface{}:
		m = v
	default:
		return nil, false, nil
	}
	if len(m) == 0 {
		return nil, false, nil
	}
	hasOp, hasPlain := false, false
	for k := range m {
		if strings.HasPrefix(k, "$") {
			hasOp = true
		} else {
			hasPlain = true
		}
	}
	if hasOp && hasPlain {
		return nil, false, fmt.Errorf("mixing operator and non-operator keys in the same object is not allowed")
	}
	if hasPlain {
		return nil, false, nil // a plain nested-object equality value, not an operator map
	}
	return m, true, nil
}

func parseValueArray(value interface{}) ([]document.Value, error) {
	arr, ok := value.([]interface{})
	if !ok {
		return nil, fmt.Errorf("requires an array, got %T", value)
	}
	out := make([]document.Value, 0, len(arr))
	for _, item := range arr {
		val, err := document.FromGo(item)
		if err != nil {
			return nil, fmt.Errorf("invalid array element: %w", err)
		}
		out = append(out, val)
	}
	return out, nil
}
