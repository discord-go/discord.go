package shardsupervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func writeLockFile(t *testing.T, path, token string, age time.Duration) {
	t.Helper()
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if age > 0 {
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFileCoordinatorLockContainsUniqueOwnerToken(t *testing.T) {
	coordinator := &FileCoordinator{Dir: t.TempDir()}
	path := coordinator.shardPath(0)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	releaseFirst, err := coordinator.Acquire(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if strings.TrimSpace(string(first)) == "" {
		t.Fatal("lock file has no owner token")
	}
	releaseFirst()

	releaseSecond, err := coordinator.Acquire(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSecond()
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if strings.TrimSpace(string(second)) == "" {
		t.Fatal("lock file has no owner token")
	}
	if string(first) == string(second) {
		t.Fatal("a new acquisition reused the previous owner token")
	}
}

func TestFileCoordinatorDoesNotRemoveFreshLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shard-1.lock")
	writeLockFile(t, path, "fresh-owner", 0)
	coordinator := &FileCoordinator{Dir: dir, StaleAfter: time.Hour}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := coordinator.Acquire(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire on a fresh lock = %v, want DeadlineExceeded", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("fresh lock was removed: %v", err)
	}
	if strings.TrimSpace(string(data)) != "fresh-owner" {
		t.Fatalf("fresh lock content = %q, want fresh-owner", data)
	}
}

func TestReclaimStaleLockRestoresDifferentOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shard-0.lock")
	writeLockFile(t, path, "new-owner", 0)

	if reclaimStaleLock(path, time.Minute, "old-owner", time.Now().Add(-time.Hour)) {
		t.Fatal("reclaimed a lock owned by a different token")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("new owner's lock is missing: %v", err)
	}
	if strings.TrimSpace(string(data)) != "new-owner" {
		t.Fatalf("lock content = %q, want new-owner", data)
	}
}

func TestReclaimStaleLockRestoresRefreshedLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shard-0.lock")
	writeLockFile(t, path, "same-owner", time.Hour)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	observed := info.ModTime()

	// The owner refreshes its claim before the takeover runs.
	refreshed := time.Now()
	if err := os.Chtimes(path, refreshed, refreshed); err != nil {
		t.Fatal(err)
	}
	if reclaimStaleLock(path, time.Minute, "same-owner", observed) {
		t.Fatal("reclaimed a lock that had been refreshed by its owner")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("refreshed lock is missing: %v", err)
	}
	if strings.TrimSpace(string(data)) != "same-owner" {
		t.Fatalf("lock content = %q, want same-owner", data)
	}
}

func TestFileCoordinatorStaleTakeoverRace(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "shard-0.lock")
	writeLockFile(t, lockPath, "dead-owner", time.Hour)

	const racers = 2
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successes atomic.Int32
	var mu sync.Mutex
	var releases []func()

	for i := 0; i < racers; i++ {
		coordinator := &FileCoordinator{Dir: dir, StaleAfter: time.Minute}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			<-start
			release, err := coordinator.Acquire(ctx, 0)
			if err != nil {
				return
			}
			successes.Add(1)
			mu.Lock()
			releases = append(releases, release)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("stale takeover race produced %d owners, want 1", got)
	}

	mu.Lock()
	for _, release := range releases {
		release()
	}
	mu.Unlock()

	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lock remained after its owner released it: %v", err)
	}
}

func TestFileCoordinatorReleaseDoesNotRemoveNewOwner(t *testing.T) {
	dir := t.TempDir()
	staleAfter := 40 * time.Millisecond
	first := &FileCoordinator{Dir: dir, StaleAfter: staleAfter}
	second := &FileCoordinator{Dir: dir, StaleAfter: staleAfter}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	releaseFirst, err := first.Acquire(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * staleAfter)

	releaseSecond, err := second.Acquire(ctx, 0)
	if err != nil {
		t.Fatalf("second acquire after stale timeout: %v", err)
	}
	defer releaseSecond()

	path := first.shardPath(0)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read new owner lock: %v", err)
	}
	releaseFirst()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("old owner's release removed the new owner's lock: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("lock changed after old owner release: %q -> %q", before, after)
	}

	releaseSecond()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("owner release left the lock behind: %v", err)
	}
}
