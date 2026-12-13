// Package indexing implements Veyra's secondary/compound/unique index
// engine, built — per docs/STORAGE_ENGINE_DESIGN.md §1.2 and
// docs/INDEXING_AND_AGGREGATION.md §1 — on the same raw byte keyspace
// as collection data in engine/storage, not a separate index store.
// Index maintenance is synchronous with every write (called from
// engine/collection's CRUD methods), so an index is always consistent
// with the data it indexes the instant a write commits — there is no
// asynchronous catch-up window.
package indexing

import (
	"encoding/binary"
	"math"

	"veyra/internal/engine/document"
)

const catalogNamespace = "$indexes"

// encodeNamePrefix mirrors engine/collection's key.go encoding exactly
// (varint(len(name)) | name) so a decoded document ID found via an
// index scan can be turned into the same raw storage key
// engine/collection uses for that document — duplicated rather than
// imported to avoid a package dependency between sibling layers (the
// same trade-off already made for engine/sstable.CompositeCompare vs.
// engine/memtable's internal comparator).
func encodeNamePrefix(name string) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(name)))
	return append(buf, name...)
}

// collectionDataKey returns the raw storage key for document id in
// collectionName — must stay byte-for-byte identical to
// engine/collection's dataKey.
func collectionDataKey(collectionName, id string) []byte {
	key := encodeNamePrefix(collectionName)
	return append(key, id...)
}

// indexCatalogKey/-Prefix store IndexDef metadata, analogous to
// engine/collection's collection catalog.
func indexCatalogKey(collectionName, indexName string) []byte {
	return collectionDataKey(catalogNamespace, collectionName+"\x00"+indexName)
}

func indexCatalogPrefixForCollection(collectionName string) []byte {
	return collectionDataKey(catalogNamespace, collectionName+"\x00")
}

// indexEntryPrefix returns the keyspace prefix shared by every entry
// of one index.
func indexEntryPrefix(collectionName, indexName string) []byte {
	return encodeNamePrefix("$idx:" + collectionName + ":" + indexName)
}

// Field value encoding tags. Order matters: it defines cross-type
// ordering at a single field position within a compound index key,
// per docs/INDEXING_AND_AGGREGATION.md §1.5 ("missing < null < false <
// true < numbers < strings").
const (
	tagMissing byte = 0
	tagNull    byte = 1
	tagBool    byte = 2
	tagNumber  byte = 3
	tagString  byte = 4
)

// encodeFieldValue appends an order-preserving encoding of v (or, if
// present=false, the "missing field" sentinel) to buf. Every encoding
// is either fixed-width or self-terminating, so concatenating several
// fields' encodings (for a compound index) and comparing the result
// byte-for-byte against another compound key produces exactly the
// same ordering as comparing field-by-field — which is what lets
// range scans over the raw storage keyspace implement index range
// queries without any separate decoding step.
func encodeFieldValue(buf []byte, v document.Value, present bool) []byte {
	if !present {
		return append(buf, tagMissing)
	}
	switch v.Kind() {
	case document.KindNull:
		return append(buf, tagNull)
	case document.KindBool:
		b, _ := v.AsBool()
		buf = append(buf, tagBool)
		if b {
			return append(buf, 1)
		}
		return append(buf, 0)
	case document.KindInt64, document.KindFloat64:
		n, _ := v.AsNumber()
		buf = append(buf, tagNumber)
		return append(buf, orderPreservingFloat64(n)...)
	case document.KindString:
		s, _ := v.AsString()
		buf = append(buf, tagString)
		return appendEscapedTerminated(buf, s)
	default:
		// Arrays/objects are not indexable field values in this
		// implementation (documented limitation: indexes are defined
		// over scalar fields only) — encode as a distinct sentinel
		// above strings so they sort deterministically last rather
		// than panicking or silently mis-ordering.
		return append(buf, tagString+1)
	}
}

// orderPreservingFloat64 encodes f as 8 bytes such that unsigned
// byte-wise comparison matches numeric order: flip the sign bit for
// positive numbers (so they sort after all negative numbers, which
// have their sign bit set) and flip every bit for negative numbers
// (so larger-magnitude negatives, which have larger raw bit patterns
// due to IEEE754's layout, sort before smaller-magnitude negatives,
// i.e. more negative = smaller). This is the standard technique for
// order-preserving IEEE754 encoding.
func orderPreservingFloat64(f float64) []byte {
	bits := math.Float64bits(f)
	if bits&(1<<63) != 0 {
		bits = ^bits
	} else {
		bits |= 1 << 63
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, bits)
	return buf
}

// appendEscapedTerminated appends s using escaped-NUL termination: any
// 0x00 byte in s is encoded as 0x00 0xFF, and the whole string ends
// with 0x00 0x00. This keeps strings both self-delimiting (needed for
// compound keys) and correctly lexicographically ordered — a plain
// length prefix would NOT preserve lexicographic order (e.g. "ab"
// would compare incorrectly against "b" if length-prefixed).
func appendEscapedTerminated(buf []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		if s[i] == 0x00 {
			buf = append(buf, 0x00, 0xFF)
		} else {
			buf = append(buf, s[i])
		}
	}
	return append(buf, 0x00, 0x00)
}

// EncodeFieldValues encodes every field in fields (in order) from doc,
// for use as the prefix of an index entry key. It never fails: a
// missing field simply encodes as the "missing" sentinel.
func EncodeFieldValues(doc document.Document, fields []string) []byte {
	var buf []byte
	for _, f := range fields {
		v, ok := doc.Get(f)
		buf = encodeFieldValue(buf, v, ok)
	}
	return buf
}

// EncodeEqualityPrefix encodes a prefix of fields' values for a query
// predicate (used by the planner's index-selection code in
// engine/collection), given a map of field -> expected value for
// however many leading fields of the index have an equality
// constraint. matchedFields is the count of fields actually encoded
// (<= len(indexFields)).
func EncodeEqualityPrefix(indexFields []string, equalities map[string]document.Value) (prefix []byte, matchedFields int) {
	for _, f := range indexFields {
		v, ok := equalities[f]
		if !ok {
			break
		}
		prefix = encodeFieldValue(prefix, v, true)
		matchedFields++
	}
	return prefix, matchedFields
}
