package ratelimit

import (
	"sync"
	"time"
)

// MemoryStore is a thread-safe, in-memory implementation of Store.
type MemoryStore struct {
	mu      sync.RWMutex
	buckets map[string]BucketState
}

// NewMemoryStore creates and returns a new MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		buckets: make(map[string]BucketState),
	}
}

// Get retrieves a bucket state from memory.
func (s *MemoryStore) Get(bucketID string) (BucketState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, ok := s.buckets[bucketID]
	return state, ok
}

// Put saves a bucket state to memory.
func (s *MemoryStore) Put(bucketID string, state BucketState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buckets[bucketID] = state
}

// PruneExpired removes bucket states whose reset time has passed and returns
// the number removed. Active cooldowns are retained. This does not remove the
// limiter's route mappings; it may be called periodically by the application.
func (s *MemoryStore) PruneExpired() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	removed := 0
	for key, state := range s.buckets {
		if !state.Reset.After(now) {
			delete(s.buckets, key)
			removed++
		}
	}
	return removed
}
