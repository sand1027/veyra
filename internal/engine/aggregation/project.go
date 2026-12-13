package aggregation

import (
	"context"
	"fmt"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// ProjectStage implements $project per
// docs/INDEXING_AND_AGGREGATION.md §9.2's documented MVP scope:
// include/exclude fields, and simple field renames (`{"newName":
// "$oldField"}`). Computed expressions beyond a field reference are
// out of scope here (NewProjectStage validates this at compile time,
// not per-document).
//
// A spec must be consistently inclusion-style (values 1/true or a
// "$field" rename) or exclusion-style (values 0/false) across all
// keys. "_id" is always kept in the output regardless of the spec —
// engine/document's Document type requires a non-empty "_id" (Milestone
// 2), so a $project that could drop it would produce a value that
// isn't a valid Document at all; rather than work around that
// invariant, dropping "_id" is simply not supported, a documented
// Milestone 7 scope limitation.
type ProjectStage struct {
	Spec map[string]interface{}

	include  bool
	includes []projectInclude
	excludes []string
}

type projectInclude struct {
	outputField string
	sourceField string // for a rename; equals outputField for a plain include
}

// NewProjectStage validates spec once.
func NewProjectStage(spec map[string]interface{}) (*ProjectStage, error) {
	s := &ProjectStage{Spec: spec}

	sawInclude, sawExclude := false, false
	for key, val := range spec {
		if key == "_id" {
			continue // always kept; see doc comment
		}
		if ref, ok := fieldRefPath(val); ok {
			s.includes = append(s.includes, projectInclude{outputField: key, sourceField: ref})
			sawInclude = true
			continue
		}
		if isTruthy(val) {
			s.includes = append(s.includes, projectInclude{outputField: key, sourceField: key})
			sawInclude = true
			continue
		}
		if isFalsy(val) {
			s.excludes = append(s.excludes, key)
			sawExclude = true
			continue
		}
		return nil, fmt.Errorf("%w: $project field %q has an unsupported value %v (only 1/true, 0/false, or a \"$field\" rename are supported)", ErrInvalidStage, key, val)
	}
	if sawInclude && sawExclude {
		return nil, fmt.Errorf("%w: $project cannot mix inclusion and exclusion for non-_id fields", ErrInvalidStage)
	}
	s.include = sawInclude
	return s, nil
}

func isTruthy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return false
}

func isFalsy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return !x
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	}
	return false
}

func (s *ProjectStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	return &projectSource{input: input, stage: s}, nil
}

type projectSource struct {
	input query.DocumentSource
	stage *ProjectStage
}

func (s *projectSource) Next(ctx context.Context) (document.Document, bool, error) {
	d, ok, err := s.input.Next(ctx)
	if err != nil || !ok {
		return document.Document{}, ok, err
	}
	projected, err := s.stage.apply(d)
	if err != nil {
		return document.Document{}, false, err
	}
	return projected, true, nil
}

func (s *projectSource) Close() error { return s.input.Close() }

func (s *ProjectStage) apply(d document.Document) (document.Document, error) {
	if s.include {
		fields := []document.Field{{Key: "_id", Value: document.String(d.ID())}}
		for _, inc := range s.includes {
			v, ok := d.Get(inc.sourceField)
			if !ok {
				continue
			}
			fields = append(fields, document.Field{Key: inc.outputField, Value: v})
		}
		obj, err := document.NewObject(fields...)
		if err != nil {
			return document.Document{}, err
		}
		return document.FromObject(obj)
	}

	obj := d.Object()
	for _, f := range s.excludes {
		obj = obj.Without(f)
	}
	return document.FromObject(obj)
}
