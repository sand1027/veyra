package document

import (
	"fmt"
	"strings"
)

// Field is one key/value pair of an Object, in the order it appears.
type Field struct {
	Key   string
	Value Value
}

// Object is an ordered, immutable set of fields with no duplicate keys.
// Field order is preserved (not sorted) because it is part of a
// document's identity for serialization purposes
// (docs/STORAGE_ENGINE_DESIGN.md's deterministic-encoding requirement)
// and because round-tripping a document should not silently reorder the
// caller's fields.
type Object struct {
	fields []Field
	index  map[string]int // key -> index into fields
}

// NewObject builds an Object from fields, validating every key with
// ValidateKey and rejecting duplicate keys. Construction failure
// (rather than silent overwrite-on-duplicate or silent key sanitation)
// is deliberate: a duplicate or malformed key almost always indicates a
// caller bug or corrupted input, and Milestone 2's "invalid documents"
// requirement is exactly about surfacing that at construction time.
func NewObject(fields ...Field) (*Object, error) {
	obj := &Object{
		fields: make([]Field, 0, len(fields)),
		index:  make(map[string]int, len(fields)),
	}
	for _, f := range fields {
		if err := ValidateKey(f.Key); err != nil {
			return nil, fmt.Errorf("document: field %q: %w", f.Key, err)
		}
		if _, exists := obj.index[f.Key]; exists {
			return nil, fmt.Errorf("document: duplicate field key %q", f.Key)
		}
		obj.index[f.Key] = len(obj.fields)
		obj.fields = append(obj.fields, f)
	}
	return obj, nil
}

// ValidateKey reports whether key is usable as a document field name.
// Keys must be non-empty, must not contain the NUL byte (which the
// binary codec cannot represent unambiguously alongside length
// prefixes being otherwise unnecessary), must not contain '.' (reserved
// as the nested-field path separator, docs/QUERY_ENGINE_DESIGN.md §2),
// and must not start with '$' (reserved for query/update operators in
// the same document).
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("key must not be empty")
	}
	if strings.ContainsRune(key, '\x00') {
		return fmt.Errorf("key must not contain a NUL byte")
	}
	if strings.ContainsRune(key, '.') {
		return fmt.Errorf("key must not contain '.' (reserved for nested field paths)")
	}
	if strings.HasPrefix(key, "$") {
		return fmt.Errorf("key must not start with '$' (reserved for operators)")
	}
	return nil
}

// Len reports the number of fields.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.fields)
}

// Fields returns the object's fields in their original order. The
// returned slice must not be mutated.
func (o *Object) Fields() []Field {
	if o == nil {
		return nil
	}
	return o.fields
}

// Get returns the value for key and true if present.
func (o *Object) Get(key string) (Value, bool) {
	if o == nil {
		return Value{}, false
	}
	idx, ok := o.index[key]
	if !ok {
		return Value{}, false
	}
	return o.fields[idx].Value, true
}

// Has reports whether key is present.
func (o *Object) Has(key string) bool {
	_, ok := o.Get(key)
	return ok
}

// With returns a new Object equal to o but with key set to value,
// replacing any existing field with that key (in place, preserving its
// original position) or appending it if not present. o is never
// mutated — Objects are immutable once constructed.
func (o *Object) With(key string, value Value) (*Object, error) {
	if err := ValidateKey(key); err != nil {
		return nil, fmt.Errorf("document: field %q: %w", key, err)
	}
	var fields []Field
	if o != nil {
		fields = make([]Field, len(o.fields))
		copy(fields, o.fields)
	}
	if o != nil {
		if idx, ok := o.index[key]; ok {
			fields[idx] = Field{Key: key, Value: value}
			return NewObject(fields...)
		}
	}
	fields = append(fields, Field{Key: key, Value: value})
	return NewObject(fields...)
}

// Without returns a new Object equal to o with key removed, if present.
func (o *Object) Without(key string) *Object {
	if o == nil || !o.Has(key) {
		return o
	}
	fields := make([]Field, 0, len(o.fields)-1)
	for _, f := range o.fields {
		if f.Key != key {
			fields = append(fields, f)
		}
	}
	// Construction cannot fail here: every remaining field was already
	// valid and unique in o.
	result, _ := NewObject(fields...)
	return result
}

// Equal reports whether o and other have the same fields in the same
// order with equal values.
func (o *Object) Equal(other *Object) bool {
	if o == nil || other == nil {
		return o == other
	}
	if len(o.fields) != len(other.fields) {
		return false
	}
	for i := range o.fields {
		if o.fields[i].Key != other.fields[i].Key {
			return false
		}
		if !o.fields[i].Value.Equal(other.fields[i].Value) {
			return false
		}
	}
	return true
}
