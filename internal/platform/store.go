package platform

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Each record is published atomically on disk. Reports and events are written
// once and never changed, yet scoring and the console read all of them on
// every request; they are also kept in memory, loaded on first use and
// extended by each write. Other kinds are read from disk every time.
type Store struct {
	Root  string
	mu    sync.Mutex
	cache map[string]map[string]any // kind -> file name -> decoded record
}

var cachedKinds = map[string]func([]byte) (any, error){
	"reports": decodeAs[Report],
	"events":  decodeAs[Event],
}

func decodeAs[T any](b []byte) (any, error) {
	var v T
	err := json.Unmarshal(b, &v)
	return v, err
}

func Open(root string) (*Store, error) {
	for _, name := range []string{"apps", "reports", "events", "policies", "outcomes", "reviews", "security", "challenges", "enrollments", "device-keys", "revoked-keys", "resolutions", "claims", "executions", "registrations", "device-identities", "identity-keys", "links", "link-keys", "admin-users", "admin-sessions", "teams", "invites", "settings", "recovery", "appattest-counters", "behavior"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			return nil, err
		}
	}
	return &Store{Root: root}, nil
}
func token() string { return hex.EncodeToString(randomBytes(24)) }
func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
func digest(v string) string                 { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func (s *Store) path(kind, id string) string { return filepath.Join(s.Root, kind, digest(id)+".json") }
func (s *Store) put(kind, id string, v any) error {
	return s.publish(kind, id, v, false)
}

// A hard link publishes a complete immutable record only if its ID is absent.
// The temporary file and destination stay on the same filesystem.
func (s *Store) create(kind, id string, v any) error {
	return s.publish(kind, id, v, true)
}

func (s *Store) publish(kind, id string, v any, exclusive bool) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Join(s.Root, kind), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if exclusive {
		err = os.Link(f.Name(), s.path(kind, id))
	} else {
		err = os.Rename(f.Name(), s.path(kind, id))
	}
	if err != nil {
		return err
	}
	return s.remember(kind, filepath.Base(s.path(kind, id)), b)
}

// remember adds a published record to its kind's cache once that is loaded;
// a cache loaded later reads the file itself.
func (s *Store) remember(kind, name string, b []byte) error {
	decode := cachedKinds[kind]
	if decode == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache[kind] == nil {
		return nil
	}
	v, err := decode(b)
	if err != nil {
		return err
	}
	s.cache[kind][name] = v
	return nil
}

// cached returns a cached kind's records in file name order, loading the
// kind on first use. ok is false for kinds that are not cached.
func (s *Store) cached(kind string) (values []any, ok bool, err error) {
	decode := cachedKinds[kind]
	if decode == nil {
		return nil, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache[kind] == nil {
		loaded := map[string]any{}
		entries, err := os.ReadDir(filepath.Join(s.Root, kind))
		if err != nil {
			return nil, true, err
		}
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			b, err := os.ReadFile(filepath.Join(s.Root, kind, entry.Name()))
			if err != nil {
				return nil, true, err
			}
			if loaded[entry.Name()], err = decode(b); err != nil {
				return nil, true, fmt.Errorf("%s/%s: %w", kind, entry.Name(), err)
			}
		}
		if s.cache == nil {
			s.cache = map[string]map[string]any{}
		}
		s.cache[kind] = loaded
	}
	names := make([]string, 0, len(s.cache[kind]))
	for name := range s.cache[kind] {
		names = append(names, name)
	}
	sort.Strings(names)
	values = make([]any, len(names))
	for i, name := range names {
		values[i] = s.cache[kind][name]
	}
	return values, true, nil
}
func (s *Store) get(kind, id string, v any) error {
	b, err := os.ReadFile(s.path(kind, id))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// records returns every record of a kind. Records of cached kinds share
// their maps, slices and pointers with the cache: callers must not modify them.
func records[T any](s *Store, kind string) ([]T, error) {
	if values, ok, err := s.cached(kind); ok {
		if err != nil {
			return nil, err
		}
		result := make([]T, len(values))
		for i, v := range values {
			result[i] = v.(T)
		}
		return result, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.Root, kind))
	if err != nil {
		return nil, err
	}
	result := []T{}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.Root, kind, entry.Name()))
		if err != nil {
			return nil, err
		}
		var value T
		if err = json.Unmarshal(b, &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}
