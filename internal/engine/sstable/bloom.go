// Package sstable implements Veyra's immutable, sorted, on-disk table
// format: the flush/compaction output of the LSM engine. See
// docs/STORAGE_ENGINE_DESIGN.md §4 (file layout), §6 (bloom filters),
// §7 (block cache is layered on top in reader.go/blockcache.go), and
// §9.1 (checksum placement: per-block for data blocks, whole-file for
// the footer).
package sstable

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
)

// DefaultFalsePositiveRate matches the 1% target in
// docs/STORAGE_ENGINE_DESIGN.md §6.
const DefaultFalsePositiveRate = 0.01

// bloomFilter is a from-scratch Bloom filter using double hashing
// (Kirsch-Mitzenmacher): two base 32-bit hashes derived from one
// 64-bit FNV-1a hash are combined as g_i(key) = h1 + i*h2, avoiding the
// need for k independent hash functions.
type bloomFilter struct {
	bits []byte
	m    uint64 // number of bits
	k    uint64 // number of hash functions
}

// newBloomFilter sizes a filter for expectedKeys entries at the given
// target false-positive rate using the standard formulas:
// m = ceil(-n*ln(p) / ln(2)^2), k = round((m/n)*ln(2)).
func newBloomFilter(expectedKeys int, falsePositiveRate float64) *bloomFilter {
	n := float64(expectedKeys)
	if n < 1 {
		n = 1
	}
	if falsePositiveRate <= 0 || falsePositiveRate >= 1 {
		falsePositiveRate = DefaultFalsePositiveRate
	}

	m := math.Ceil(-n * math.Log(falsePositiveRate) / (math.Ln2 * math.Ln2))
	if m < 8 {
		m = 8
	}
	k := math.Round((m / n) * math.Ln2)
	if k < 1 {
		k = 1
	}

	mBits := uint64(m)
	numBytes := (mBits + 7) / 8
	return &bloomFilter{
		bits: make([]byte, numBytes),
		m:    mBits,
		k:    uint64(k),
	}
}

func baseHashes(key []byte) (uint64, uint64) {
	h := fnv.New64a()
	h.Write(key)
	sum := h.Sum64()
	return sum >> 32, sum & 0xFFFFFFFF
}

func (b *bloomFilter) add(key []byte) {
	h1, h2 := baseHashes(key)
	for i := uint64(0); i < b.k; i++ {
		bit := (h1 + i*h2) % b.m
		b.bits[bit/8] |= 1 << (bit % 8)
	}
}

func (b *bloomFilter) mayContain(key []byte) bool {
	h1, h2 := baseHashes(key)
	for i := uint64(0); i < b.k; i++ {
		bit := (h1 + i*h2) % b.m
		if b.bits[bit/8]&(1<<(bit%8)) == 0 {
			return false
		}
	}
	return true
}

// serialize encodes the filter as: uvarint(m) | uvarint(k) | bits.
func (b *bloomFilter) serialize() []byte {
	buf := make([]byte, 0, 20+len(b.bits))
	buf = binary.AppendUvarint(buf, b.m)
	buf = binary.AppendUvarint(buf, b.k)
	return append(buf, b.bits...)
}

func deserializeBloomFilter(data []byte) (*bloomFilter, error) {
	m, n1 := binary.Uvarint(data)
	if n1 <= 0 {
		return nil, fmt.Errorf("sstable: invalid bloom filter header (m)")
	}
	k, n2 := binary.Uvarint(data[n1:])
	if n2 <= 0 {
		return nil, fmt.Errorf("sstable: invalid bloom filter header (k)")
	}
	bits := data[n1+n2:]
	wantBytes := int((m + 7) / 8)
	if len(bits) != wantBytes {
		return nil, fmt.Errorf("sstable: bloom filter bit array length %d, want %d", len(bits), wantBytes)
	}
	return &bloomFilter{bits: bits, m: m, k: k}, nil
}
