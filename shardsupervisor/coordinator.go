package shardsupervisor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Coordinator serializes shard ownership and Identify starts across
// supervisors. Implementations must be safe for concurrent use.
type Coordinator interface {
	// Acquire claims a shard. It blocks until the shard is free or ctx is
	// done. The returned release function must be called when the child exits.
	Acquire(ctx context.Context, shardID int) (release func(), err error)
	// WaitIdentify blocks until this process may start the next Identify.
	WaitIdentify(ctx context.Context) error
}

// Refresher is implemented by coordinators that can keep a shard claim alive
// while its child is running. The supervisor calls Refresh from its health
// loop so a long-running child is not mistaken for a stale claim.
type Refresher interface {
	Refresh(shardID int) error
}

// FileCoordinator coordinates supervisors that share a directory. Shard
// claims are O_CREATE|O_EXCL lock files containing a unique owner token;
// Identify starts are serialized by a timestamp file and a short-lived lock.
// Stale claims older than StaleAfter are reclaimed, so a crashed supervisor
// does not block a shard forever. Reclaiming and releasing move the lock to a
// unique temporary name first and verify the owner token and timestamp, so a
// fresh lock owned by another supervisor is never removed.
type FileCoordinator struct {
	Dir string
	// IdentifyGap is the minimum time between Identify starts across all
	// supervisors sharing Dir. Defaults to 5s.
	IdentifyGap time.Duration
	// StaleAfter is how old a lock file may be before it is treated as stale.
	// Defaults to 2m. The supervisor refreshes live claims from its health
	// loop.
	StaleAfter time.Duration
}

func (c *FileCoordinator) identifyGap() time.Duration {
	if c.IdentifyGap > 0 {
		return c.IdentifyGap
	}
	return 5 * time.Second
}

func (c *FileCoordinator) staleAfter() time.Duration {
	if c.StaleAfter > 0 {
		return c.StaleAfter
	}
	return 2 * time.Minute
}

func (c *FileCoordinator) ensureDir() error {
	if c.Dir == "" {
		return errors.New("shardsupervisor: coordinator directory is required")
	}
	return os.MkdirAll(c.Dir, 0o700)
}

func (c *FileCoordinator) shardPath(shardID int) string {
	return filepath.Join(c.Dir, fmt.Sprintf("shard-%d.lock", shardID))
}

// Acquire claims shardID. A second supervisor sharing Dir waits until the
// first releases the claim or the claim becomes stale.
func (c *FileCoordinator) Acquire(ctx context.Context, shardID int) (func(), error) {
	if err := c.ensureDir(); err != nil {
		return nil, err
	}
	return acquireLock(ctx, c.shardPath(shardID), c.staleAfter())
}

// Refresh updates the claim's modification time.
func (c *FileCoordinator) Refresh(shardID int) error {
	if err := c.ensureDir(); err != nil {
		return err
	}
	now := time.Now()
	return os.Chtimes(c.shardPath(shardID), now, now)
}

// WaitIdentify serializes Identify starts across supervisors sharing Dir.
func (c *FileCoordinator) WaitIdentify(ctx context.Context) error {
	if err := c.ensureDir(); err != nil {
		return err
	}
	unlock, err := acquireLock(ctx, filepath.Join(c.Dir, "identify.lock"), c.staleAfter())
	if err != nil {
		return err
	}
	defer unlock()

	timestampPath := filepath.Join(c.Dir, "identify.timestamp")
	var last time.Time
	if data, readErr := os.ReadFile(timestampPath); readErr == nil {
		if parsed, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(data))); parseErr == nil {
			last = parsed
		}
	}
	if wait := time.Until(last.Add(c.identifyGap())); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return os.WriteFile(timestampPath, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600)
}

var lockTokenCounter atomic.Uint64

// newLockToken returns a token unique across processes and acquisitions.
func newLockToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("%d-%d-%d", os.Getpid(), time.Now().UnixNano(), lockTokenCounter.Add(1))
}

// createLockFile atomically creates a lock file containing owner.
func createLockFile(path, owner string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(owner + "\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// observeLock returns the owner token and modification time of the lock file
// from a single open file.
func observeLock(path string) (token string, modTime time.Time, err error) {
	file, err := os.Open(path)
	if err != nil {
		return "", time.Time{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", time.Time{}, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return "", time.Time{}, err
	}
	return strings.TrimSpace(string(data)), info.ModTime(), nil
}

// restoreLock puts a lock that was moved aside back at path without
// overwriting a newer lock. The hard link preserves the token and timestamp;
// the exclusive-create fallback keeps the token if links are unsupported.
func restoreLock(tempPath, path string) {
	if err := os.Link(tempPath, path); err != nil {
		if data, readErr := os.ReadFile(tempPath); readErr == nil {
			if file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); createErr == nil {
				if _, writeErr := file.Write(data); writeErr != nil {
					_ = os.Remove(path)
				}
				_ = file.Close()
			}
		}
	}
	_ = os.Remove(tempPath)
}

// reclaimStaleLock atomically moves the lock aside and verifies that it is
// still the stale lock observed at token and modTime. A lock that was
// refreshed or replaced in the meantime is restored untouched.
func reclaimStaleLock(path string, staleAfter time.Duration, token string, modTime time.Time) bool {
	tempPath := fmt.Sprintf("%s.%s.tmp", path, newLockToken())
	if err := os.Rename(path, tempPath); err != nil {
		return false
	}
	currentToken, currentModTime, err := observeLock(tempPath)
	if err == nil && currentToken == token && currentModTime.Equal(modTime) && time.Since(currentModTime) > staleAfter {
		_ = os.Remove(tempPath)
		return true
	}
	restoreLock(tempPath, path)
	return false
}

// releaseLock removes path only if it still contains owner.
func releaseLock(path, owner string) {
	token, _, err := observeLock(path)
	if err != nil || token != owner {
		return
	}
	tempPath := fmt.Sprintf("%s.%s.tmp", path, newLockToken())
	if err := os.Rename(path, tempPath); err != nil {
		return
	}
	token, _, err = observeLock(tempPath)
	if err == nil && token == owner {
		_ = os.Remove(tempPath)
		return
	}
	restoreLock(tempPath, path)
}

func acquireLock(ctx context.Context, path string, staleAfter time.Duration) (func(), error) {
	owner := newLockToken()
	for {
		err := createLockFile(path, owner)
		if err == nil {
			var once sync.Once
			return func() { once.Do(func() { releaseLock(path, owner) }) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if staleAfter > 0 {
			token, modTime, observeErr := observeLock(path)
			if observeErr == nil && time.Since(modTime) > staleAfter {
				if reclaimStaleLock(path, staleAfter, token, modTime) {
					continue
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
