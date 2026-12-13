package cdc

import "encoding/binary"

// changeLogNamespace and watermarkKey live in storage's single flat
// keyspace alongside engine/collection's and engine/indexing's own
// reserved prefixes (each package owns a distinct namespace by
// convention — there is no central registry, matching the precedent
// those packages already set). "$cdc" cannot collide with a
// user-chosen collection name because collection.ValidateName (see
// engine/collection) rejects names starting with "$".
const changeLogNamespace = "$cdc"

// encodeNamePrefix mirrors engine/collection's and engine/indexing's
// own copy of this exact helper — small, deliberate duplication
// across sibling engine packages rather than a shared dependency
// between them, the same precedent those packages already set.
func encodeNamePrefix(name string) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(name)))
	return append(buf, name...)
}

// changeLogPrefix returns the prefix shared by every change-log entry.
func changeLogPrefix() []byte {
	return encodeNamePrefix(changeLogNamespace)
}

// changeLogKey returns the raw storage key for the change event at
// seq. Keys are the namespace prefix followed by the seq as a fixed-
// width 8-byte big-endian integer, so ascending key order is exactly
// ascending seq order — a plain range/prefix scan replays the log in
// commit order with no secondary sort needed.
func changeLogKey(seq uint64) []byte {
	key := changeLogPrefix()
	return binary.BigEndian.AppendUint64(key, seq)
}

// seqFromChangeLogKey extracts seq from a key changeLogKey produced,
// or ok=false if key isn't a change-log key at all.
func seqFromChangeLogKey(key []byte) (seq uint64, ok bool) {
	prefix := changeLogPrefix()
	if len(key) != len(prefix)+8 {
		return 0, false
	}
	for i := range prefix {
		if key[i] != prefix[i] {
			return 0, false
		}
	}
	return binary.BigEndian.Uint64(key[len(prefix):]), true
}

// watermarkKey is a single key (its own distinct namespace, never
// matched by changeLogPrefix's scans) recording the oldest seq still
// guaranteed present in the log — see retention.go.
func watermarkKey() []byte {
	return encodeNamePrefix("$cdc_watermark")
}
