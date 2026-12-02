package ratelimit

import (
	"context"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter manages Discord API rate limits, blocking requests when buckets are exhausted.
type Limiter interface {
	// Wait blocks until a request can be made for the given bucket.
	Wait(ctx context.Context, bucket string) error

	// Update updates the rate limit information from a response.
	Update(bucket string, info Info)
}

// StateReader is implemented by Limiters that can report the current state
// of a bucket. The concrete limiter returned by NewLimiter implements it;
// custom limiters may opt in.
type StateReader interface {
	// State returns the current state of a bucket, if known.
	State(bucket string) (BucketState, bool)
}

// RouteLimiter lets a REST client distinguish HTTP methods while retaining
// compatibility with implementations of Limiter that accept only a path.
type RouteLimiter interface {
	WaitRoute(ctx context.Context, method, path string) error
	UpdateRoute(method, path string, info Info)
}

// RouteReserver coordinates a request from admission through response handling.
// The returned function must be called once the response has been recorded,
// or immediately if the request fails before a response is available.
type RouteReserver interface {
	AcquireRoute(ctx context.Context, method, path string) (release func(), err error)
}

// ContextRouteUpdater lets limiters report failures while recording a response.
// REST clients propagate these failures rather than continuing with stale limits.
type ContextRouteUpdater interface {
	UpdateRouteContext(ctx context.Context, method, path string, info Info) error
}

type limiter struct {
	store Store

	globalMu    sync.RWMutex
	globalReset time.Time

	// globalLimiter enforces Discord's 50 requests/second global limit
	// using a token bucket. This is more efficient than a mutex-protected
	// ring buffer because Wait does not hold a lock while sleeping —
	// concurrent goroutines can reserve tokens in parallel.
	globalLimiter *rate.Limiter

	// Fixed lock stripes avoid retaining a mutex for every route ever seen.
	// Collisions serialize state operations, not in-flight HTTP requests.
	bucketLocks [256]sync.Mutex
	routeToHash sync.Map // map[string]string
	lastRoute   sync.Map // map[path]route, for the legacy State method
	probes      sync.Map // map[bucket]chan struct{}; only live while a probe is in flight
}

// NewLimiter creates a new rate limiter using the provided store.
func NewLimiter(store Store) Limiter {
	if store == nil {
		store = NewMemoryStore()
	}
	return &limiter{
		store:         store,
		globalLimiter: rate.NewLimiter(rate.Limit(50), 50),
	}
}

func (l *limiter) bucketLockIndex(bucket string) uint64 {
	// FNV-1a hashes without allocation and maps the same key to the same lock.
	var hash uint64 = 14695981039346656037
	for i := 0; i < len(bucket); i++ {
		hash ^= uint64(bucket[i])
		hash *= 1099511628211
	}
	return hash % uint64(len(l.bucketLocks))
}

func (l *limiter) getBucketLock(bucket string) *sync.Mutex {
	return &l.bucketLocks[l.bucketLockIndex(bucket)]
}

// lockBucketPair locks both stripes in a consistent order, including when
// two keys happen to share a stripe. This makes route-to-bucket migration
// atomic with reservations using either key.
func (l *limiter) lockBucketPair(first, second string) (uint64, uint64) {
	a, b := l.bucketLockIndex(first), l.bucketLockIndex(second)
	if a > b {
		a, b = b, a
	}
	l.bucketLocks[a].Lock()
	if a != b {
		l.bucketLocks[b].Lock()
	}
	return a, b
}

func (l *limiter) unlockBucketPair(a, b uint64) {
	if a != b {
		l.bucketLocks[b].Unlock()
	}
	l.bucketLocks[a].Unlock()
}

func (l *limiter) Wait(ctx context.Context, bucket string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// Recheck the global cooldown after waiting for a token: another response
	// may have imposed or extended a cooldown while this request was queued.
	if err := l.waitGlobalAdmission(ctx); err != nil {
		return err
	}

	if bucket == "" {
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		key := bucket
		if hash, ok := l.routeToHash.Load(bucket); ok {
			key = hash.(string)
		}
		mu := l.getBucketLock(key)
		mu.Lock()
		if hash, ok := l.routeToHash.Load(bucket); ok && hash.(string) != key {
			mu.Unlock()
			continue
		}
		l.globalMu.RLock()
		globalReset := l.globalReset
		l.globalMu.RUnlock()
		if delay := time.Until(globalReset); delay > 0 {
			mu.Unlock()
			if err := waitDuration(ctx, delay); err != nil {
				return err
			}
			continue
		}
		state, ok := l.store.Get(key)
		if !ok {
			mu.Unlock()
			return nil
		}
		now := time.Now()
		if state.Remaining > 0 || !state.Reset.After(now) {
			if state.Remaining > 0 {
				state.Remaining--
			}
			l.store.Put(key, state)
			mu.Unlock()
			return nil
		}
		delay := state.Reset.Sub(now)
		mu.Unlock()
		if err := waitDuration(ctx, delay); err != nil {
			return err
		}
	}
}

// State returns the current state of a bucket, if known.
func (l *limiter) State(bucket string) (BucketState, bool) {
	if bucket == "" {
		return BucketState{}, false
	}
	storeKey := bucket
	if route, ok := l.lastRoute.Load(bucket); ok {
		storeKey = route.(string)
	}
	if hash, ok := l.routeToHash.Load(storeKey); ok {
		storeKey = hash.(string)
	}
	return l.store.Get(storeKey)
}

func (l *limiter) Update(bucket string, info Info) {
	l.update(bucket, majorResource(bucket), info)
}

// WaitRoute waits for the method and path's rate limit bucket.
func (l *limiter) WaitRoute(ctx context.Context, method, path string) error {
	return l.Wait(ctx, strings.ToUpper(method)+" "+path)
}

// AcquireRoute permits one discovery request for an unknown or expired bucket.
// Other requests wait until it records a response or releases the reservation.
func (l *limiter) AcquireRoute(ctx context.Context, method, path string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	route := strings.ToUpper(method) + " " + path
	for {
		if err := l.waitGlobalReset(ctx); err != nil {
			return nil, err
		}
		key := route
		if hash, ok := l.routeToHash.Load(route); ok {
			key = hash.(string)
		}
		mu := l.getBucketLock(key)
		mu.Lock()
		// A response may have associated this route with a bucket while we
		// were acquiring its old lock. Retry using the new bucket key.
		if hash, ok := l.routeToHash.Load(route); ok && hash.(string) != key {
			mu.Unlock()
			continue
		}
		state, known := l.store.Get(key)
		if !known || !state.Reset.After(time.Now()) {
			if pending, ok := l.probes.Load(key); ok {
				mu.Unlock()
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-pending.(chan struct{}):
					continue
				}
			}
			pending := make(chan struct{})
			l.probes.Store(key, pending)
			mu.Unlock()
			var once sync.Once
			release := func() {
				once.Do(func() {
					mu.Lock()
					l.probes.Delete(key)
					close(pending)
					mu.Unlock()
				})
			}
			if err := l.waitGlobalAdmission(ctx); err != nil {
				release()
				return nil, err
			}
			return release, nil
		}
		if state.Remaining > 0 {
			state.Remaining--
			l.store.Put(key, state)
			mu.Unlock()
			if err := l.waitGlobalAdmission(ctx); err != nil {
				return nil, err
			}
			// A global wait may have carried this reservation into a new
			// route window. Discover that window before sending the request.
			if !state.Reset.After(time.Now()) {
				continue
			}
			return func() {}, nil
		}
		delay := time.Until(state.Reset)
		mu.Unlock()
		if err := waitDuration(ctx, delay); err != nil {
			return nil, err
		}
	}
}

func waitDuration(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (l *limiter) waitGlobalReset(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.globalMu.RLock()
		delay := time.Until(l.globalReset)
		l.globalMu.RUnlock()
		if delay <= 0 {
			return nil
		}
		if err := waitDuration(ctx, delay); err != nil {
			return err
		}
	}
}

func (l *limiter) waitGlobalAdmission(ctx context.Context) error {
	for {
		if err := l.waitGlobalReset(ctx); err != nil {
			return err
		}
		if err := l.globalLimiter.Wait(ctx); err != nil {
			return err
		}
		l.globalMu.RLock()
		blocked := l.globalReset.After(time.Now())
		l.globalMu.RUnlock()
		if !blocked {
			return nil
		}
	}
}

// UpdateRoute records response limits for the method and path.
func (l *limiter) UpdateRoute(method, path string, info Info) {
	route := strings.ToUpper(method) + " " + path
	l.update(route, majorResource(path), info)
	l.lastRoute.Store(path, route)
}

func majorResource(path string) string {
	if i := strings.IndexByte(path, ' '); i >= 0 {
		path = path[i+1:]
	}
	path = strings.TrimPrefix(path, "/")
	kind, rest, ok := strings.Cut(path, "/")
	if !ok {
		return ""
	}
	switch kind {
	case "channels", "guilds":
		if end := strings.IndexByte(rest, '/'); end >= 0 {
			return path[:len(kind)+1+end]
		}
		return path
	case "webhooks":
		if token := strings.IndexByte(rest, '/'); token >= 0 {
			tail := rest[token+1:]
			if end := strings.IndexByte(tail, '/'); end >= 0 {
				return path[:len(kind)+1+token+1+end]
			}
		}
		return path
	}
	return ""
}

func (l *limiter) update(bucket, major string, info Info) {
	reset := info.Reset
	if info.ResetAfter > 0 {
		reset = time.Now().Add(info.ResetAfter)
	}
	if info.Global {
		l.globalMu.Lock()
		if reset.After(l.globalReset) {
			l.globalReset = reset
		}
		l.globalMu.Unlock()
	}

	if bucket != "" {
		for {
			oldKey := bucket
			if hash, ok := l.routeToHash.Load(bucket); ok {
				oldKey = hash.(string)
			}
			storeKey := oldKey
			if info.Bucket != "" {
				storeKey = "bucket:" + info.Bucket + ":" + major
			}
			first, second := l.lockBucketPair(oldKey, storeKey)
			// Another response may have changed the mapping while we waited.
			currentKey := bucket
			if hash, ok := l.routeToHash.Load(bucket); ok {
				currentKey = hash.(string)
			}
			if currentKey != oldKey {
				l.unlockBucketPair(first, second)
				continue
			}
			state := BucketState{Remaining: info.Remaining, Reset: reset}
			now := time.Now()
			// In-flight responses can arrive out of order. Keep the most
			// restrictive live state, including when the bucket ID changes.
			for i, key := range []string{oldKey, storeKey} {
				if i == 1 && oldKey == storeKey {
					continue
				}
				if previous, ok := l.store.Get(key); ok && previous.Reset.After(now) {
					if previous.Remaining < state.Remaining {
						state.Remaining = previous.Remaining
					}
					if previous.Reset.After(state.Reset) {
						state.Reset = previous.Reset
					}
				}
			}
			l.store.Put(storeKey, state)
			if info.Bucket != "" {
				l.routeToHash.Store(bucket, storeKey)
			}
			l.unlockBucketPair(first, second)
			break
		}
	}
}
