// Package collection implements Veyra's collection catalog and CRUD
// operations on top of the raw byte-oriented engine/storage façade and
// the engine/document value model. See docs/PRODUCT_SPEC.md §4.3 and
// docs/IMPLEMENTATION_ROADMAP.md Milestone 4.
//
// Keyspace model (a concrete instance of
// docs/STORAGE_ENGINE_DESIGN.md §1.2's keyspace design): every raw key
// Storage sees is `varint(len(name)) | name | <suffix>`, where name is
// either a collection name (data keys) or the fixed catalog namespace
// (catalog keys). Because the length is encoded before the name bytes,
// two keys sharing the exact (length, name) prefix form one contiguous
// block in sorted order regardless of what other names exist — so a
// plain byte-prefix check against an encoded (length, name) prefix is
// sufficient to scope a scan to one collection, with no separate
// numeric collection ID or decoding needed.
package collection

import (
	"encoding/binary"
)

const catalogNamespace = "$collections"

// encodeNamePrefix returns `varint(len(name)) | name`.
func encodeNamePrefix(name string) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(name)))
	return append(buf, name...)
}

// dataKey returns the raw storage key for document id within
// collection.
func dataKey(collectionName, id string) []byte {
	key := encodeNamePrefix(collectionName)
	return append(key, id...)
}

// dataPrefix returns the prefix shared by every document key in
// collectionName (see the package doc comment on why a plain byte
// prefix match is correct here).
func dataPrefix(collectionName string) []byte {
	return encodeNamePrefix(collectionName)
}

// catalogKey returns the raw storage key for collectionName's catalog
// entry.
func catalogKey(collectionName string) []byte {
	return dataKey(catalogNamespace, collectionName)
}

// catalogPrefix returns the prefix shared by every catalog entry.
func catalogPrefix() []byte {
	return encodeNamePrefix(catalogNamespace)
}
