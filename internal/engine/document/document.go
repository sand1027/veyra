package document

import (
	"fmt"
	"strconv"
	"strings"
)

// MaxNestingDepth bounds how deeply a document's objects/arrays may
// nest. It exists to keep recursive validation, serialization, and
// (later) query evaluation bounded against a maliciously or
// accidentally deeply-nested document, not to limit realistic
// documents (200 levels is far beyond anything a normal application
// produces).
const MaxNestingDepth = 200

// Document is a validated, top-level Veyra document: an Object that has
// a non-empty string "_id" field and does not exceed MaxNestingDepth.
// A Document is always valid once constructed — there is no way to
// obtain one that fails Validate, the same immutable-by-construction
// discipline as Object.
type Document struct {
	obj *Object
}

// NewDocument builds and validates a Document from fields.
func NewDocument(fields ...Field) (Document, error) {
	obj, err := NewObject(fields...)
	if err != nil {
		return Document{}, err
	}
	return FromObject(obj)
}

// FromObject wraps an already-built Object as a Document, validating
// it. Used when a document's fields come from somewhere that already
// produced an *Object (e.g. the binary codec in codec.go).
func FromObject(obj *Object) (Document, error) {
	d := Document{obj: obj}
	if err := d.Validate(); err != nil {
		return Document{}, err
	}
	return d, nil
}

// Object returns the document's underlying Object.
func (d Document) Object() *Object { return d.obj }

// Value returns the document as a Value (always KindObject).
func (d Document) Value() Value { return ObjectValue(d.obj) }

// ID returns the document's "_id" field value as a string. Validate
// guarantees this field exists and is a non-empty string, so ID never
// fails on a Document obtained through NewDocument/FromObject.
func (d Document) ID() string {
	v, ok := d.obj.Get("_id")
	if !ok {
		return ""
	}
	s, _ := v.AsString()
	return s
}

// Validate checks that d has a valid "_id" field and does not exceed
// MaxNestingDepth anywhere in its value tree. Field-name validity
// (ValidateKey) is already enforced by construction at every level
// (NewObject/With), so Validate does not re-check that; it checks the
// properties that can only be verified once the whole tree exists.
func (d Document) Validate() error {
	if d.obj == nil {
		return fmt.Errorf("document: document has no fields")
	}
	idVal, ok := d.obj.Get("_id")
	if !ok {
		return fmt.Errorf("document: missing required \"_id\" field")
	}
	idStr, ok := idVal.AsString()
	if !ok {
		return fmt.Errorf("document: \"_id\" must be a string, got %s", idVal.Kind())
	}
	if idStr == "" {
		return fmt.Errorf("document: \"_id\" must not be empty")
	}
	if depth, ok := checkDepth(ObjectValue(d.obj), 1); !ok {
		return fmt.Errorf("document: exceeds maximum nesting depth %d (found depth %d)", MaxNestingDepth, depth)
	}
	return nil
}

// checkDepth walks v, returning the deepest depth reached and whether
// it stayed within MaxNestingDepth. depth counts the current value's
// own nesting level (an object/array itself counts as one level deeper
// than its parent).
func checkDepth(v Value, depth int) (int, bool) {
	if depth > MaxNestingDepth {
		return depth, false
	}
	switch v.kind {
	case KindArray:
		max := depth
		for _, elem := range v.arr {
			d, ok := checkDepth(elem, depth+1)
			if !ok {
				return d, false
			}
			if d > max {
				max = d
			}
		}
		return max, true
	case KindObject:
		max := depth
		for _, f := range v.obj.Fields() {
			d, ok := checkDepth(f.Value, depth+1)
			if !ok {
				return d, false
			}
			if d > max {
				max = d
			}
		}
		return max, true
	default:
		return depth, true
	}
}

// Get resolves a dot-separated field path against the document (e.g.
// "profile.country", or "tags.0" to index into an array), per
// docs/QUERY_ENGINE_DESIGN.md §2's nested-field-path convention. It
// returns the resolved value and true, or (zero Value, false) if any
// segment of the path does not exist or does not apply to the value at
// that point (e.g. indexing into a non-array, or a field lookup on a
// non-object).
func (d Document) Get(path string) (Value, bool) {
	return getPath(ObjectValue(d.obj), path)
}

// GetPath resolves path against an arbitrary Value, not just a
// top-level Document — used internally and exposed for callers (e.g.
// the future query engine) that need to evaluate a path against a
// sub-value (an array element that is itself an object, for instance).
func GetPath(v Value, path string) (Value, bool) {
	return getPath(v, path)
}

func getPath(v Value, path string) (Value, bool) {
	if path == "" {
		return v, true
	}
	segments := strings.Split(path, ".")
	current := v
	for _, seg := range segments {
		switch current.kind {
		case KindObject:
			next, ok := current.obj.Get(seg)
			if !ok {
				return Value{}, false
			}
			current = next
		case KindArray:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(current.arr) {
				return Value{}, false
			}
			current = current.arr[idx]
		default:
			return Value{}, false
		}
	}
	return current, true
}

// Equal reports whether two documents have identical content,
// including field order.
func (d Document) Equal(other Document) bool {
	return d.obj.Equal(other.obj)
}
