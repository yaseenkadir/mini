package response

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)


type Store struct {
	dir         string
	ttl         time.Duration
	budgetBytes int64
	usedBytes   int64
	mu          sync.Mutex
	closeOnce   sync.Once
	files       []storedFile
	done        chan struct{}
}

type storedFile struct {
	path    string
	rawPath string // paired .raw.json file, empty if none
	size    int64
	expires time.Time
}

func NewStore(dir string, ttl time.Duration, budgetMB int, cleanupInterval time.Duration) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create response dir: %w", err)
	}
	// Enforce 0700 even if dir already existed with looser permissions
	// (e.g. response_dir overridden to a world-readable location like /tmp).
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, fmt.Errorf("secure response dir: %w", err)
	}
	s := &Store{
		dir:         dir,
		ttl:         ttl,
		budgetBytes: int64(budgetMB) * 1024 * 1024,
		done:        make(chan struct{}),
	}
	s.loadExisting()
	go s.cleanupLoop(cleanupInterval)
	return s, nil
}

func (s *Store) Close() {
	s.closeOnce.Do(func() { close(s.done) })
}

func (s *Store) loadExisting() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	now := time.Now()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".json" || strings.Contains(name, ".raw.") {
			continue // skip dirs, non-json, and raw files (loaded as part of slim entry)
		}
		created, ok := parseTimestamp(name)
		if !ok {
			continue
		}
		path := filepath.Join(s.dir, name)
		expires := created.Add(s.ttl)
		rawPath := strings.TrimSuffix(path, ".json") + ".raw.json"
		if expires.Before(now) {
			os.Remove(path)
			os.Remove(rawPath)
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		size := info.Size() + fileSize(rawPath)
		actualRaw := rawPath
		if fileSize(rawPath) == 0 {
			actualRaw = ""
		}
		s.files = append(s.files, storedFile{path: path, rawPath: actualRaw, size: size, expires: expires})
		s.usedBytes += size
	}
}

// WriteRaw writes already-marshalled JSON bytes to disk as pretty-printed JSON.
func (s *Store) WriteRaw(raw []byte) (string, error) {
	return s.writeBytes(prettyJSON(raw))
}

// Stats returns current usage for status reporting.
func (s *Store) Stats() (fileCount int, usedBytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.files), s.usedBytes
}

func (s *Store) writeBytes(b []byte) (string, error) {
	s.evictIfNeeded(int64(len(b)))

	now := time.Now().UTC()
	base := fmt.Sprintf("%s%03d", now.Format(tsLayout), now.Nanosecond()/1_000_000)
	path, err := s.openUnique(base, b)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	s.files = append(s.files, storedFile{path: path, size: int64(len(b)), expires: time.Now().Add(s.ttl)})
	s.usedBytes += int64(len(b))
	s.mu.Unlock()

	return path, nil
}

func (s *Store) evictIfNeeded(incoming int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.budgetBytes == 0 {
		return
	}
	for s.usedBytes+incoming > s.budgetBytes && len(s.files) > 0 {
		oldest := s.files[0]
		s.files = s.files[1:]
		s.usedBytes -= oldest.size
		os.Remove(oldest.path)
		if oldest.rawPath != "" {
			os.Remove(oldest.rawPath)
		}
	}
}

func (s *Store) cleanupLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.evictExpired()
		case <-s.done:
			return
		}
	}
}

func (s *Store) evictExpired() {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	kept := s.files[:0]
	for _, f := range s.files {
		if f.expires.After(now) {
			kept = append(kept, f)
		} else {
			s.usedBytes -= f.size
			os.Remove(f.path)
			if f.rawPath != "" {
				os.Remove(f.rawPath)
			}
		}
	}
	s.files = kept
}

// WritePair writes a slim .json file and a full .raw.json file atomically.
// The slim file's _meta.raw is set to the raw path before marshaling.
// Returns the slim path (what agents should read).
func (s *Store) WritePair(slimData map[string]any, rawJSON []byte) (string, error) {
	rawJSON = prettyJSON(rawJSON)
	s.evictIfNeeded(int64(len(rawJSON)))

	now := time.Now().UTC()
	base := fmt.Sprintf("%s%03d", now.Format(tsLayout), now.Nanosecond()/1_000_000)
	return s.openPair(base, slimData, rawJSON)
}

func (s *Store) openPair(base string, slimData map[string]any, rawJSON []byte) (string, error) {
	for _, b := range []string{base, fmt.Sprintf("%s%d", base, time.Now().Nanosecond())} {
		slimPath := filepath.Join(s.dir, b+".json")
		rawPath := filepath.Join(s.dir, b+".raw.json")
		if meta, ok := slimData["_meta"].(map[string]any); ok {
			meta["raw"] = rawPath
		}
		slimJSON, err := json.MarshalIndent(slimData, "", "  ")
		if err != nil {
			return "", fmt.Errorf("marshal slim: %w", err)
		}
		size, err := s.writePairFiles(slimPath, rawPath, slimJSON, rawJSON)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		s.mu.Lock()
		s.files = append(s.files, storedFile{path: slimPath, rawPath: rawPath, size: size, expires: time.Now().Add(s.ttl)})
		s.usedBytes += size
		s.mu.Unlock()
		return slimPath, nil
	}
	return "", fmt.Errorf("write pair: name collision for %s", base)
}

func (s *Store) writePairFiles(slimPath, rawPath string, slimJSON, rawJSON []byte) (int64, error) {
	f, err := os.OpenFile(slimPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	if _, werr := f.Write(slimJSON); werr != nil {
		f.Close()
		os.Remove(slimPath)
		return 0, fmt.Errorf("write slim: %w", werr)
	}
	f.Close()
	if err := os.WriteFile(rawPath, rawJSON, 0600); err != nil {
		os.Remove(slimPath)
		return 0, fmt.Errorf("write raw: %w", err)
	}
	return int64(len(slimJSON) + len(rawJSON)), nil
}

func prettyJSON(b []byte) []byte {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return b
	}
	pretty, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return b
	}
	return pretty
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

const tsLayout = "20060102150405"

// openUnique writes b to base+".json", suffixing with nanoseconds if the
// millisecond-level name is already taken (extremely unlikely but handled).
func (s *Store) openUnique(base string, b []byte) (string, error) {
	for _, name := range []string{base, fmt.Sprintf("%s%d", base, time.Now().Nanosecond())} {
		path := filepath.Join(s.dir, name+".json")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("write response file: %w", err)
		}
		_, err = f.Write(b)
		f.Close()
		if err != nil {
			os.Remove(path)
			return "", fmt.Errorf("write response file: %w", err)
		}
		return path, nil
	}
	return "", fmt.Errorf("write response file: name collision for %s", base)
}

// parseTimestamp extracts the creation time from a timestamp-named file.
// Expects names like "20260313142530123.json" (17 chars base + .json).
// The leading 14 chars are YYYYMMDDHHMMSS; next 3 are milliseconds.
func parseTimestamp(name string) (time.Time, bool) {
	base := name[:len(name)-len(filepath.Ext(name))]
	if len(base) < 17 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(tsLayout, base[:14], time.UTC)
	return t, err == nil
}
