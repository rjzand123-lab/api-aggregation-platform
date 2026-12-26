package ext

import (
	"strings"
	"sync"
)

// Registry preserves registration order and rejects alias collisions before mutation.
type Registry[T any] struct {
	mu      sync.RWMutex
	names   map[string]int
	entries []T
}

func (r *Registry[T]) Register(name string, aliases []string, v T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names == nil {
		r.names = map[string]int{}
	}
	seen := map[string]bool{}
	for _, k := range append([]string{name}, aliases...) {
		k = strings.ToLower(strings.TrimSpace(k))
		if _, ok := r.names[k]; ok || seen[k] || k == "" {
			panic("duplicate or empty extension: " + k)
		}
		seen[k] = true
	}
	for k := range seen {
		r.names[k] = len(r.entries)
	}
	r.entries = append(r.entries, v)
}
func (r *Registry[T]) Lookup(name string) (T, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	i, ok := r.names[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		var z T
		return z, false
	}
	return r.entries[i], true
}
func (r *Registry[T]) All() []T {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]T(nil), r.entries...)
}
