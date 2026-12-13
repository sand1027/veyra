// Package storage is the top-level storage engine façade: it owns one
// keyspace's WAL, memtable, SSTables, and manifest, and coordinates
// flush and compaction between them. See
// docs/STORAGE_ENGINE_DESIGN.md §1 (keyspace model), §5 (manifest),
// §8 (compaction), and §11 (recovery) for the design this implements.
package storage

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sort"
)

const manifestFormatVersion byte = 1

const (
	editAddTable      byte = 1
	editRemoveTable   byte = 2
	editSetCheckpoint byte = 3
)

var manifestCRCTable = crc32.MakeTable(crc32.Castagnoli)

// tableMeta describes one live SSTable file tracked by the manifest.
type tableMeta struct {
	FileID     uint64
	EntryCount int
}

// manifestState is the reconstructed, in-memory result of replaying a
// manifest's edit log.
type manifestState struct {
	tables     []tableMeta // ordered oldest to newest (by FileID ascending)
	checkpoint uint64      // highest WAL LSN durably reflected in `tables`
}

// manifest is the durable catalog of "what SSTables exist and what WAL
// LSN has been flushed," per docs/STORAGE_ENGINE_DESIGN.md §5. It is
// itself a small append-only edit log plus a CURRENT file pointing at
// the active log, exactly as described there (an original
// reimplementation of the same idea RocksDB/LevelDB use, not a reused
// component).
type manifest struct {
	dir   string
	seq   uint64 // current MANIFEST-<seq> file's sequence number
	f     *os.File
	state manifestState
	edits int // edits appended since the last rewrite, for size-bounded rewriting
}

const manifestRewriteThreshold = 200

func manifestPath(dir string, seq uint64) string {
	return filepath.Join(dir, fmt.Sprintf("MANIFEST-%020d", seq))
}

func currentPath(dir string) string {
	return filepath.Join(dir, "CURRENT")
}

// openManifest opens (or creates) the manifest in dir, replaying its
// edit log to reconstruct the live table set and flush checkpoint.
func openManifest(dir string) (*manifest, error) {
	curPath := currentPath(dir)
	data, err := os.ReadFile(curPath)
	if os.IsNotExist(err) {
		return createManifest(dir)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: reading CURRENT: %w", err)
	}

	seq, parseErr := parseManifestSeq(string(data))
	if parseErr != nil {
		return nil, fmt.Errorf("storage: invalid CURRENT contents %q: %w", data, parseErr)
	}

	state, err := replayManifest(manifestPath(dir, seq))
	if err != nil {
		return nil, fmt.Errorf("storage: replaying manifest %d: %w", seq, err)
	}

	f, err := os.OpenFile(manifestPath(dir, seq), os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("storage: reopening manifest %d: %w", seq, err)
	}

	return &manifest{dir: dir, seq: seq, f: f, state: state}, nil
}

func createManifest(dir string) (*manifest, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("storage: creating directory %s: %w", dir, err)
	}
	m := &manifest{dir: dir, seq: 1}
	if err := m.createFile(1); err != nil {
		return nil, err
	}
	if err := writeCurrentAtomic(dir, 1); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *manifest) createFile(seq uint64) error {
	f, err := os.OpenFile(manifestPath(m.dir, seq), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("storage: creating manifest %d: %w", seq, err)
	}
	if _, err := f.Write([]byte{manifestFormatVersion}); err != nil {
		f.Close()
		return fmt.Errorf("storage: writing manifest header: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("storage: fsync manifest header: %w", err)
	}
	m.f = f
	m.seq = seq
	m.edits = 0
	return nil
}

// writeCurrentAtomic durably points CURRENT at manifest seq: write to a
// temp file, fsync, then rename over CURRENT — atomic on POSIX
// filesystems, matching docs/STORAGE_ENGINE_DESIGN.md §5's
// "CURRENT file" mechanism.
func writeCurrentAtomic(dir string, seq uint64) error {
	tmp := filepath.Join(dir, "CURRENT.tmp")
	content := fmt.Sprintf("MANIFEST-%020d", seq)
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("storage: writing CURRENT.tmp: %w", err)
	}
	f, err := os.OpenFile(tmp, os.O_RDWR, 0o644)
	if err == nil {
		f.Sync()
		f.Close()
	}
	if err := os.Rename(tmp, currentPath(dir)); err != nil {
		return fmt.Errorf("storage: renaming CURRENT.tmp to CURRENT: %w", err)
	}
	return nil
}

func parseManifestSeq(s string) (uint64, error) {
	const prefix = "MANIFEST-"
	if len(s) <= len(prefix) || s[:len(prefix)] != prefix {
		return 0, fmt.Errorf("does not start with %q", prefix)
	}
	var seq uint64
	_, err := fmt.Sscanf(s[len(prefix):], "%d", &seq)
	return seq, err
}

// appendEdit writes one checksummed edit record:
// [Length(4)][CRC32C(4)][Type(1)][Payload], fsyncs, and updates
// in-memory state. This is the manifest's atomic-update primitive —
// atomicity comes from the same append-only + checksum discipline as
// the WAL (a torn edit record is simply not replayed on next open).
func (m *manifest) appendEdit(editType byte, payload []byte) error {
	body := append([]byte{editType}, payload...)
	checksum := crc32.Checksum(body, manifestCRCTable)

	rec := make([]byte, 0, 8+len(body))
	rec = binary.AppendUvarint(rec, uint64(len(body)))
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], checksum)
	rec = append(rec, crcBuf[:]...)
	rec = append(rec, body...)

	if _, err := m.f.Write(rec); err != nil {
		return fmt.Errorf("storage: appending manifest edit: %w", err)
	}
	if err := m.f.Sync(); err != nil {
		return fmt.Errorf("storage: fsync manifest edit: %w", err)
	}
	m.edits++
	return nil
}

func (m *manifest) addTable(meta tableMeta) error {
	payload := binary.AppendUvarint(nil, meta.FileID)
	payload = binary.AppendUvarint(payload, uint64(meta.EntryCount))
	if err := m.appendEdit(editAddTable, payload); err != nil {
		return err
	}
	m.state.tables = append(m.state.tables, meta)
	sort.Slice(m.state.tables, func(i, j int) bool { return m.state.tables[i].FileID < m.state.tables[j].FileID })
	return m.maybeRewrite()
}

func (m *manifest) removeTable(fileID uint64) error {
	payload := binary.AppendUvarint(nil, fileID)
	if err := m.appendEdit(editRemoveTable, payload); err != nil {
		return err
	}
	out := m.state.tables[:0]
	for _, t := range m.state.tables {
		if t.FileID != fileID {
			out = append(out, t)
		}
	}
	m.state.tables = out
	return m.maybeRewrite()
}

func (m *manifest) setCheckpoint(lsn uint64) error {
	payload := binary.AppendUvarint(nil, lsn)
	if err := m.appendEdit(editSetCheckpoint, payload); err != nil {
		return err
	}
	m.state.checkpoint = lsn
	return m.maybeRewrite()
}

// maybeRewrite compacts the edit log into a fresh snapshot once it
// grows past manifestRewriteThreshold edits, keeping manifest replay
// time bounded — the manifest-log analogue of SSTable compaction,
// per docs/STORAGE_ENGINE_DESIGN.md §5.
func (m *manifest) maybeRewrite() error {
	if m.edits < manifestRewriteThreshold {
		return nil
	}
	return m.rewrite()
}

func (m *manifest) rewrite() error {
	newSeq := m.seq + 1
	newManifest := &manifest{dir: m.dir, state: m.state}
	if err := newManifest.createFile(newSeq); err != nil {
		return err
	}
	for _, t := range m.state.tables {
		payload := binary.AppendUvarint(nil, t.FileID)
		payload = binary.AppendUvarint(payload, uint64(t.EntryCount))
		if err := newManifest.appendEdit(editAddTable, payload); err != nil {
			return err
		}
	}
	if err := newManifest.appendEdit(editSetCheckpoint, binary.AppendUvarint(nil, m.state.checkpoint)); err != nil {
		return err
	}

	if err := writeCurrentAtomic(m.dir, newSeq); err != nil {
		return err
	}

	oldSeq := m.seq
	oldFile := m.f
	m.f = newManifest.f
	m.seq = newSeq
	m.edits = 0

	oldFile.Close()
	os.Remove(manifestPath(m.dir, oldSeq))
	return nil
}

func (m *manifest) close() error {
	if m.f == nil {
		return nil
	}
	return m.f.Close()
}

// replayManifest reads a manifest file's edit log, applying each
// checksum-valid edit in order. A torn/corrupt tail is discarded, the
// same recovery discipline as the WAL
// (docs/STORAGE_ENGINE_DESIGN.md §8) — the manifest is just as
// crash-prone as any other append-only file here and gets the same
// treatment.
func replayManifest(path string) (manifestState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return manifestState{}, err
	}
	if len(data) < 1 || data[0] != manifestFormatVersion {
		return manifestState{}, fmt.Errorf("unsupported or missing manifest format version")
	}

	tables := make(map[uint64]tableMeta)
	var checkpoint uint64
	pos := 1

	for pos < len(data) {
		length, n1 := binary.Uvarint(data[pos:])
		if n1 <= 0 {
			break // torn record
		}
		headerEnd := pos + n1 + 4
		if headerEnd > len(data) || uint64(len(data)-headerEnd) < length {
			break // torn record
		}
		wantCRC := binary.BigEndian.Uint32(data[pos+n1 : headerEnd])
		body := data[headerEnd : headerEnd+int(length)]
		if crc32.Checksum(body, manifestCRCTable) != wantCRC {
			break // corrupt record
		}

		editType := body[0]
		payload := body[1:]
		switch editType {
		case editAddTable:
			fileID, n := binary.Uvarint(payload)
			if n <= 0 {
				break
			}
			entryCount, _ := binary.Uvarint(payload[n:])
			tables[fileID] = tableMeta{FileID: fileID, EntryCount: int(entryCount)}
		case editRemoveTable:
			fileID, n := binary.Uvarint(payload)
			if n <= 0 {
				break
			}
			delete(tables, fileID)
		case editSetCheckpoint:
			lsn, n := binary.Uvarint(payload)
			if n <= 0 {
				break
			}
			checkpoint = lsn
		}

		pos = headerEnd + int(length)
	}

	result := make([]tableMeta, 0, len(tables))
	for _, t := range tables {
		result = append(result, t)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].FileID < result[j].FileID })

	return manifestState{tables: result, checkpoint: checkpoint}, nil
}
