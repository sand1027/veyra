package aggregation

import (
	"fmt"

	"veyra/internal/engine/query"
)

// RawStage is one stage as a caller supplies it: a single-key map
// whose key names the stage ($match, $group, $project, $sort, $limit,
// $skip, $count, $unwind) and whose value is that stage's spec.
type RawStage map[string]interface{}

// Compile validates and builds a Pipeline from a raw stage list — the
// aggregation-pipeline analogue of engine/query's Compile.
func Compile(raw []RawStage, opts Options) (Pipeline, error) {
	opts = opts.withDefaults()
	pipeline := make(Pipeline, 0, len(raw))
	for i, stage := range raw {
		if len(stage) != 1 {
			return nil, fmt.Errorf("%w: stage %d must have exactly one key, got %d", ErrInvalidStage, i, len(stage))
		}
		for name, spec := range stage {
			s, err := compileStage(name, spec, opts)
			if err != nil {
				return nil, fmt.Errorf("stage %d (%s): %w", i, name, err)
			}
			pipeline = append(pipeline, s)
		}
	}
	return pipeline, nil
}

func compileStage(name string, spec interface{}, opts Options) (Stage, error) {
	switch name {
	case "$match":
		m, ok := asM(spec)
		if !ok {
			return nil, fmt.Errorf("%w: $match requires a filter document", ErrInvalidStage)
		}
		return NewMatchStage(m)

	case "$project":
		m, ok := spec.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("%w: $project requires a document", ErrInvalidStage)
		}
		return NewProjectStage(m)

	case "$sort":
		keys, err := parseSortSpec(spec)
		if err != nil {
			return nil, err
		}
		return &SortStage{Keys: keys, MemoryBudget: opts.MemoryBudget}, nil

	case "$limit":
		n, ok := asInt(spec)
		if !ok {
			return nil, fmt.Errorf("%w: $limit requires an integer", ErrInvalidStage)
		}
		return &LimitStage{N: n}, nil

	case "$skip":
		n, ok := asInt(spec)
		if !ok {
			return nil, fmt.Errorf("%w: $skip requires an integer", ErrInvalidStage)
		}
		return &SkipStage{N: n}, nil

	case "$count":
		return NewCountStage(spec)

	case "$unwind":
		return NewUnwindStage(spec)

	case "$group":
		m, ok := spec.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("%w: $group requires a document", ErrInvalidStage)
		}
		gs, err := NewGroupStage(m)
		if err != nil {
			return nil, err
		}
		gs.MemoryBudget = opts.MemoryBudget
		return gs, nil

	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownStage, name)
	}
}

func asM(spec interface{}) (query.M, bool) {
	switch v := spec.(type) {
	case query.M:
		return v, true
	case map[string]interface{}:
		return query.M(v), true
	default:
		return nil, false
	}
}

func asInt(v interface{}) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	default:
		return 0, false
	}
}

// parseSortSpec accepts either:
//   - a single-key map, e.g. {"age": -1} (order is moot with one key), or
//   - an ordered list of single-key maps, e.g.
//     [{"status": 1}, {"age": -1}], for a deterministic multi-field
//     sort precedence.
//
// A multi-key plain map is rejected rather than silently iterated in
// Go's randomized map order, which would make sort precedence
// non-deterministic across runs — exactly the kind of "no fabricated
// guarantee" correctness the project's standards call for.
func parseSortSpec(spec interface{}) ([]SortSpec, error) {
	switch v := spec.(type) {
	case map[string]interface{}:
		if len(v) > 1 {
			return nil, fmt.Errorf("%w: $sort with multiple fields must use an ordered list (e.g. [{\"a\":1},{\"b\":-1}]), not a map, since field precedence order matters", ErrInvalidStage)
		}
		for field, dir := range v {
			n, ok := asInt(dir)
			if !ok || (n != 1 && n != -1) {
				return nil, fmt.Errorf("%w: $sort direction for %q must be 1 or -1", ErrInvalidStage, field)
			}
			return []SortSpec{{Field: field, Descending: n == -1}}, nil
		}
		return nil, nil
	case []interface{}:
		keys := make([]SortSpec, 0, len(v))
		for i, item := range v {
			m, ok := item.(map[string]interface{})
			if !ok || len(m) != 1 {
				return nil, fmt.Errorf("%w: $sort list item %d must be a single-key document", ErrInvalidStage, i)
			}
			for field, dir := range m {
				n, ok := asInt(dir)
				if !ok || (n != 1 && n != -1) {
					return nil, fmt.Errorf("%w: $sort direction for %q must be 1 or -1", ErrInvalidStage, field)
				}
				keys = append(keys, SortSpec{Field: field, Descending: n == -1})
			}
		}
		return keys, nil
	default:
		return nil, fmt.Errorf("%w: $sort requires a document or an ordered list of single-key documents", ErrInvalidStage)
	}
}
