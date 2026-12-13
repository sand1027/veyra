package sstable

import "hash/crc32"

func crc32Sum(data []byte) uint32 {
	return crc32.Checksum(data, crc32cTable)
}
