package session

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// sessionIndexVersion identifies the binary encoding of the on-disk metadata
// cache. Bump this whenever SessionInfo fields or validation rules change so
// stale caches are rebuilt automatically.
const (
	sessionIndexMagic   = "KITIDX"
	sessionIndexVersion = 2
	sessionIndexName    = ".session-index.v2"
)

// Timestamp presence bitmask flags stored in each binary index entry so a
// missing (zero) time.Time is distinguishable from the valid Unix epoch
// (1970-01-01T00:00:00Z, whose UnixNano is also 0).
const (
	indexFlagHasCreated  uint8 = 1 << 0
	indexFlagHasModified uint8 = 1 << 1
)

// indexedSession holds one cached SessionInfo entry alongside the file
// metadata (size and mtime) used to validate that the JSONL file has not
// changed since it was last scanned.
type indexedSession struct {
	size      int64
	modTimeNS int64
	info      SessionInfo
}

// sessionIndexCache keeps loaded per-directory indexes in memory so repeated
// ListSessions / ListAllSessions calls within one process do not even have to
// re-read the index file from disk. Each entry is keyed by directory path and
// validated against the index file's mtime+size before use.
var sessionIndexCache = struct {
	mu    sync.RWMutex
	byDir map[string]*dirIndexEntry
}{
	byDir: make(map[string]*dirIndexEntry),
}

type dirIndexEntry struct {
	indexModNS int64
	indexSize  int64
	entries    map[string]indexedSession // keyed by file basename
}

// loadDirIndex returns the cached per-directory index for dir. It returns an
// empty map if no index exists, cannot be read, or fails validation.
func loadDirIndex(dir string) map[string]indexedSession {
	indexPath := filepath.Join(dir, sessionIndexName)
	fi, err := os.Stat(indexPath)
	if err != nil {
		return nil
	}
	modNS := fi.ModTime().UnixNano()
	sz := fi.Size()

	sessionIndexCache.mu.RLock()
	cached := sessionIndexCache.byDir[dir]
	sessionIndexCache.mu.RUnlock()
	if cached != nil && cached.indexModNS == modNS && cached.indexSize == sz {
		return cached.entries
	}

	data, err := os.ReadFile(indexPath)
	if err != nil {
		return nil
	}
	entries, err := decodeSessionIndex(data, dir)
	if err != nil {
		return nil
	}

	sessionIndexCache.mu.Lock()
	sessionIndexCache.byDir[dir] = &dirIndexEntry{
		indexModNS: modNS,
		indexSize:  sz,
		entries:    entries,
	}
	sessionIndexCache.mu.Unlock()
	return entries
}

// saveDirIndex atomically writes dir's metadata index to disk and refreshes
// the in-process cache. Errors are non-fatal: the cache is purely an
// optimization and listing still succeeds without it.
func saveDirIndex(dir string, entries map[string]indexedSession) {
	if len(entries) == 0 {
		_ = os.Remove(filepath.Join(dir, sessionIndexName))
		sessionIndexCache.mu.Lock()
		delete(sessionIndexCache.byDir, dir)
		sessionIndexCache.mu.Unlock()
		return
	}

	data := encodeSessionIndex(entries)
	tmp, err := os.CreateTemp(dir, ".session-index-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}

	indexPath := filepath.Join(dir, sessionIndexName)
	if err := os.Rename(tmpPath, indexPath); err != nil {
		_ = os.Remove(tmpPath)
		return
	}

	if fi, err := os.Stat(indexPath); err == nil {
		sessionIndexCache.mu.Lock()
		sessionIndexCache.byDir[dir] = &dirIndexEntry{
			indexModNS: fi.ModTime().UnixNano(),
			indexSize:  fi.Size(),
			entries:    entries,
		}
		sessionIndexCache.mu.Unlock()
	}
}

// invalidateDirIndex drops any in-process cached index for dir. Called when a
// session file in dir is deleted.
func invalidateDirIndex(dir string) {
	sessionIndexCache.mu.Lock()
	delete(sessionIndexCache.byDir, dir)
	sessionIndexCache.mu.Unlock()
}

// encodeSessionIndex serializes a directory's session index into a compact
// binary format:
//
//	magic (6B "KITIDX") | version (uint16 LE) | count (uint32 LE)
//	for each entry:
//	  name (uvarint len + bytes)
//	  size (int64 LE) | modTimeNS (int64 LE)
//	  createdNS (int64 LE) | modifiedNS (int64 LE)
//	  messageCount (int32 LE) | flags (uint8)
//	  id, cwd, name, parentSessionPath, parentSessionID, subagentTask, firstMessage
//	  (each as uvarint len + bytes)
func encodeSessionIndex(entries map[string]indexedSession) []byte {
	var buf bytes.Buffer
	buf.Grow(12 + len(entries)*192)
	buf.WriteString(sessionIndexMagic)
	var hdr [6]byte
	binary.LittleEndian.PutUint16(hdr[0:2], sessionIndexVersion)
	binary.LittleEndian.PutUint32(hdr[2:6], uint32(len(entries)))
	buf.Write(hdr[:])

	var fixed [37]byte
	var lenBuf [binary.MaxVarintLen64]byte
	writeStr := func(s string) {
		n := binary.PutUvarint(lenBuf[:], uint64(len(s)))
		buf.Write(lenBuf[:n])
		buf.WriteString(s)
	}

	for name, e := range entries {
		writeStr(name)
		binary.LittleEndian.PutUint64(fixed[0:8], uint64(e.size))
		binary.LittleEndian.PutUint64(fixed[8:16], uint64(e.modTimeNS))
		var createdNS, modifiedNS int64
		var flags uint8
		if !e.info.Created.IsZero() {
			createdNS = e.info.Created.UnixNano()
			flags |= indexFlagHasCreated
		}
		if !e.info.Modified.IsZero() {
			modifiedNS = e.info.Modified.UnixNano()
			flags |= indexFlagHasModified
		}
		binary.LittleEndian.PutUint64(fixed[16:24], uint64(createdNS))
		binary.LittleEndian.PutUint64(fixed[24:32], uint64(modifiedNS))
		binary.LittleEndian.PutUint32(fixed[32:36], uint32(e.info.MessageCount))
		fixed[36] = flags
		buf.Write(fixed[:])

		writeStr(e.info.ID)
		writeStr(e.info.Cwd)
		writeStr(e.info.Name)
		writeStr(e.info.ParentSessionPath)
		writeStr(e.info.ParentSessionID)
		writeStr(e.info.SubagentTask)
		writeStr(e.info.FirstMessage)
	}
	return buf.Bytes()
}

var errInvalidIndex = errors.New("invalid session index")

func decodeSessionIndex(data []byte, dir string) (map[string]indexedSession, error) {
	if len(data) < 12 || string(data[:6]) != sessionIndexMagic {
		return nil, errInvalidIndex
	}
	if binary.LittleEndian.Uint16(data[6:8]) != sessionIndexVersion {
		return nil, errInvalidIndex
	}
	count := binary.LittleEndian.Uint32(data[8:12])
	// Sanity cap: each entry takes at least 45 bytes on disk (37 fixed + 8 length bytes).
	if uint64(count)*45 > uint64(len(data)-12) {
		return nil, errInvalidIndex
	}

	pos := 12
	readStr := func() (string, error) {
		n, read := binary.Uvarint(data[pos:])
		if read <= 0 {
			return "", errInvalidIndex
		}
		pos += read
		if n > uint64(len(data)-pos) {
			return "", errInvalidIndex
		}
		s := string(data[pos : pos+int(n)])
		pos += int(n)
		return s, nil
	}

	entries := make(map[string]indexedSession, count)
	for range count {
		name, err := readStr()
		if err != nil {
			return nil, err
		}
		if len(data)-pos < 37 {
			return nil, io.ErrUnexpectedEOF
		}
		size := int64(binary.LittleEndian.Uint64(data[pos : pos+8]))
		modNS := int64(binary.LittleEndian.Uint64(data[pos+8 : pos+16]))
		createdNS := int64(binary.LittleEndian.Uint64(data[pos+16 : pos+24]))
		modifiedNS := int64(binary.LittleEndian.Uint64(data[pos+24 : pos+32]))
		msgCount := int(int32(binary.LittleEndian.Uint32(data[pos+32 : pos+36])))
		flags := data[pos+36]
		pos += 37

		// Never accept non-positive cached message counts: the writer only
		// caches populated sessions, and a corrupt 0 count would cause empty-
		// session cleanup to delete a populated JSONL file.
		if msgCount <= 0 {
			return nil, errInvalidIndex
		}
		if flags & ^(indexFlagHasCreated|indexFlagHasModified) != 0 {
			return nil, errInvalidIndex
		}

		id, err := readStr()
		if err != nil {
			return nil, err
		}
		cwd, err := readStr()
		if err != nil {
			return nil, err
		}
		displayName, err := readStr()
		if err != nil {
			return nil, err
		}
		parentPath, err := readStr()
		if err != nil {
			return nil, err
		}
		parentID, err := readStr()
		if err != nil {
			return nil, err
		}
		subagentTask, err := readStr()
		if err != nil {
			return nil, err
		}
		firstMsg, err := readStr()
		if err != nil {
			return nil, err
		}

		var created, modified time.Time
		if flags&indexFlagHasCreated != 0 {
			created = time.Unix(0, createdNS).UTC()
		}
		if flags&indexFlagHasModified != 0 {
			modified = time.Unix(0, modifiedNS).UTC()
		}

		entries[name] = indexedSession{
			size:      size,
			modTimeNS: modNS,
			info: SessionInfo{
				Path:              filepath.Join(dir, name),
				ID:                id,
				Cwd:               cwd,
				Name:              displayName,
				ParentSessionPath: parentPath,
				ParentSessionID:   parentID,
				SubagentTask:      subagentTask,
				Created:           created,
				Modified:          modified,
				MessageCount:      msgCount,
				FirstMessage:      firstMsg,
			},
		}
	}
	if pos != len(data) {
		return nil, errInvalidIndex
	}
	return entries, nil
}

// dirScanResult holds the stat'd files, cached index, and any ReadDir error
// for one session directory.
type dirScanResult struct {
	dir    string
	files  []sessionFileStat
	cached map[string]indexedSession
	err    error
}

type sessionFileStat struct {
	name      string
	path      string
	size      int64
	modTimeNS int64
}

// scanSessionDirs reads and stats every .jsonl file across dirs in parallel
// alongside each directory's cached metadata index.
func scanSessionDirs(dirs []string) []dirScanResult {
	if len(dirs) == 0 {
		return nil
	}
	results := make([]dirScanResult, len(dirs))
	workers := max(min(runtime.GOMAXPROCS(0), len(dirs)), 1)
	if workers == 1 {
		for i, dir := range dirs {
			results[i] = scanOneSessionDir(dir)
		}
		return results
	}

	jobs := make(chan int, len(dirs))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				results[i] = scanOneSessionDir(dirs[i])
			}
		})
	}
	for i := range dirs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

func scanOneSessionDir(dir string) dirScanResult {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return dirScanResult{dir: dir}
		}
		return dirScanResult{dir: dir, err: err}
	}
	cached := loadDirIndex(dir)
	files := make([]sessionFileStat, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || len(name) <= 6 || name[len(name)-6:] != ".jsonl" {
			continue
		}
		path := filepath.Join(dir, name)
		var fi os.FileInfo
		if entry.Type()&os.ModeSymlink != 0 {
			// Follow symlinks so the cache key reflects the target file's
			// size and mtime rather than the link's own lstat metadata.
			fi, err = os.Stat(path)
		} else {
			fi, err = entry.Info()
		}
		if err != nil || fi.IsDir() {
			continue
		}
		files = append(files, sessionFileStat{
			name:      name,
			path:      path,
			size:      fi.Size(),
			modTimeNS: fi.ModTime().UnixNano(),
		})
	}
	return dirScanResult{
		dir:    dir,
		files:  files,
		cached: cached,
	}
}
