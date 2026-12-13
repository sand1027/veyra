package aggregation

import (
	"context"
	"fmt"
	"sort"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// AccumulatorOp identifies a $group accumulator.
type AccumulatorOp string

const (
	AccSum AccumulatorOp = "$sum"
	AccAvg AccumulatorOp = "$avg"
	AccMin AccumulatorOp = "$min"
	AccMax AccumulatorOp = "$max"
)

type accumulatorSpec struct {
	outputField string
	op          AccumulatorOp
	expr        interface{}
}

// GroupStage implements $group: groups by KeyExpr (a field reference
// like "$status", or a literal for a single group covering all input)
// and computes each accumulator in Accumulators per group, in one
// streaming pass over the input — accumulator state is O(distinct
// groups), not O(input size), per
// docs/INDEXING_AND_AGGREGATION.md §9.4.
//
// Scope limitation, documented rather than worked around: a group's
// output "_id" field is always represented as a string (engine/document's
// Document type requires a non-empty string "_id", per Milestone 2) —
// if KeyExpr resolves to a non-string value (a number, bool, or null),
// its string form (e.g. "30", "true") is used as the output "_id". A
// consumer needing the original typed key value for further numeric
// processing must parse it back; this is called out explicitly rather
// than silently losing type information without comment.
type GroupStage struct {
	KeyExpr      interface{}
	Accumulators []accumulatorSpec
	MemoryBudget int64
}

// NewGroupStage builds a GroupStage from a $group spec:
// {"_id": "$field", "out1": {"$sum": "$amount"}, ...}.
func NewGroupStage(spec map[string]interface{}) (*GroupStage, error) {
	keyExpr, ok := spec["_id"]
	if !ok {
		return nil, fmt.Errorf("%w: $group requires an \"_id\" key expression", ErrInvalidStage)
	}

	s := &GroupStage{KeyExpr: keyExpr}
	for field, val := range spec {
		if field == "_id" {
			continue
		}
		accMap, ok := val.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("%w: $group field %q must be an accumulator document, got %T", ErrInvalidStage, field, val)
		}
		if len(accMap) != 1 {
			return nil, fmt.Errorf("%w: $group field %q must specify exactly one accumulator", ErrInvalidStage, field)
		}
		for opName, expr := range accMap {
			op := AccumulatorOp(opName)
			switch op {
			case AccSum, AccAvg, AccMin, AccMax:
			default:
				return nil, fmt.Errorf("%w: %q", ErrUnknownAccumulator, opName)
			}
			s.Accumulators = append(s.Accumulators, accumulatorSpec{outputField: field, op: op, expr: expr})
		}
	}
	sort.Slice(s.Accumulators, func(i, j int) bool { return s.Accumulators[i].outputField < s.Accumulators[j].outputField })
	return s, nil
}

type groupAccState struct {
	sum      float64
	count    int64
	min, max document.Value
	haveMin  bool
	haveMax  bool
}

type groupEntry struct {
	keyValue document.Value
	acc      map[string]*groupAccState
}

func (s *GroupStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	budget := s.MemoryBudget
	if budget <= 0 {
		budget = DefaultMemoryBudget
	}
	const approxBytesPerGroup = 256 // coarse, documented approximation

	groups := make(map[string]*groupEntry)
	var order []string

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d, ok, err := input.Next(ctx)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}

		keyVal, _ := resolveExpr(d, s.KeyExpr)
		keyBytes, err := document.Marshal(keyVal)
		if err != nil {
			return nil, fmt.Errorf("aggregation: encoding group key: %w", err)
		}
		keyStr := string(keyBytes)

		entry, exists := groups[keyStr]
		if !exists {
			if int64(len(groups)+1)*approxBytesPerGroup > budget {
				return nil, ErrMemoryLimitExceeded
			}
			entry = &groupEntry{keyValue: keyVal, acc: make(map[string]*groupAccState)}
			groups[keyStr] = entry
			order = append(order, keyStr)
		}

		for _, accSpec := range s.Accumulators {
			st, ok := entry.acc[accSpec.outputField]
			if !ok {
				st = &groupAccState{}
				entry.acc[accSpec.outputField] = st
			}
			val, found := resolveExpr(d, accSpec.expr)
			if !found {
				continue
			}
			applyAccumulator(st, accSpec.op, val)
		}
	}

	var out []document.Document
	for _, keyStr := range order {
		entry := groups[keyStr]
		fields := []document.Field{{Key: "_id", Value: document.String(groupKeyToID(entry.keyValue))}}
		for _, accSpec := range s.Accumulators {
			st := entry.acc[accSpec.outputField]
			fields = append(fields, document.Field{Key: accSpec.outputField, Value: accumulatorResult(accSpec.op, st)})
		}
		obj, err := document.NewObject(fields...)
		if err != nil {
			return nil, err
		}
		d, err := document.FromObject(obj)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return query.NewSliceSource(out), nil
}

func applyAccumulator(st *groupAccState, op AccumulatorOp, val document.Value) {
	switch op {
	case AccSum, AccAvg:
		if n, ok := val.AsNumber(); ok {
			st.sum += n
			st.count++
		}
	case AccMin:
		if !st.haveMin {
			st.min, st.haveMin = val, true
			return
		}
		if cmp, ok := compareOrdered(val, st.min); ok && cmp < 0 {
			st.min = val
		}
	case AccMax:
		if !st.haveMax {
			st.max, st.haveMax = val, true
			return
		}
		if cmp, ok := compareOrdered(val, st.max); ok && cmp > 0 {
			st.max = val
		}
	}
}

func accumulatorResult(op AccumulatorOp, st *groupAccState) document.Value {
	switch op {
	case AccSum:
		return document.Float64(st.sum)
	case AccAvg:
		if st.count == 0 {
			return document.Null()
		}
		return document.Float64(st.sum / float64(st.count))
	case AccMin:
		if !st.haveMin {
			return document.Null()
		}
		return st.min
	case AccMax:
		if !st.haveMax {
			return document.Null()
		}
		return st.max
	default:
		return document.Null()
	}
}

func groupKeyToID(v document.Value) string {
	if s, ok := v.AsString(); ok {
		return s
	}
	return fmt.Sprint(document.ToGo(v))
}
