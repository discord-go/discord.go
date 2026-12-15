package cache

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestMemoryCache_GetSetDeleteClear(t *testing.T) {
	c := NewMemoryCache()

	// Test Get empty
	if _, ok := c.Get("test"); ok {
		t.Error("Expected false, got true")
	}

	// Test Set and Get
	c.Set("test", "value")
	val, ok := c.Get("test")
	if !ok {
		t.Error("Expected true, got false")
	}
	if val != "value" {
		t.Errorf("Expected 'value', got %v", val)
	}

	// Test Delete
	c.Delete("test")
	if _, ok := c.Get("test"); ok {
		t.Error("Expected false, got true")
	}

	// Test Clear
	c.Set("test2", "value2")
	c.Clear()
	if _, ok := c.Get("test2"); ok {
		t.Error("Expected false after Clear, got true")
	}
}

func TestMemoryCache_StartCleanup(t *testing.T) {
	c := NewMemoryCache(WithTTL(25 * time.Millisecond))
	c.Set("expiring", "value")

	stop, err := c.StartCleanup(context.Background(), 2*time.Millisecond)
	if err != nil {
		t.Fatalf("StartCleanup: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	stop()

	c.mu.RLock()
	remaining := len(c.items)
	c.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("cleanup left %d expired items", remaining)
	}
}

func TestMemoryCache_StartCleanupRejectsInvalidInterval(t *testing.T) {
	if _, err := NewMemoryCache().StartCleanup(context.Background(), 0); err == nil {
		t.Fatal("StartCleanup accepted a zero interval")
	}
}

func TestMemoryCache_Expiration(t *testing.T) {
	c := NewMemoryCache(WithTTL(50 * time.Millisecond))
	c.Set("test", "value")

	// Should exist immediately
	if _, ok := c.Get("test"); !ok {
		t.Error("Expected true immediately after Set")
	}

	// Wait for expiration
	time.Sleep(100 * time.Millisecond)

	// Should not exist after TTL
	if _, ok := c.Get("test"); ok {
		t.Error("Expected false after TTL expiration")
	}

	// Test CleanUp
	c.Set("test2", "value2")
	time.Sleep(100 * time.Millisecond)
	c.CleanUp()
	c.mu.RLock()
	if len(c.items) != 0 {
		t.Error("Expected items to be empty after CleanUp")
	}
	c.mu.RUnlock()
}

func TestMemoryCacheExpiredReadPreservesReplacement(t *testing.T) {
	c := NewMemoryCache()
	c.items["test"] = item{value: "expired", expiration: time.Now().Add(-time.Second).UnixNano()}
	if _, ok := c.Get("test"); ok {
		t.Fatal("expired entry was returned")
	}
	if _, exists := c.items["test"]; exists {
		t.Fatal("expired entry was not removed")
	}
	// Model a Set after an expired read and before the deletion lock is taken.
	c.Set("test", "fresh")
	if value, ok := c.getAfterExpiration("test"); !ok || value != "fresh" {
		t.Fatalf("replacement was lost: %v, %v", value, ok)
	}
	if value, ok := c.Get("test"); !ok || value != "fresh" {
		t.Fatalf("replacement was deleted: %v, %v", value, ok)
	}
}

func TestMemoryCache_MaxSize(t *testing.T) {
	c := NewMemoryCache(WithMaxSize(2))
	c.Set("1", "one")
	c.Set("2", "two")
	c.Set("3", "three")

	c.mu.RLock()
	l := len(c.items)
	c.mu.RUnlock()

	if l > 2 {
		t.Errorf("Expected max size 2, got %d", l)
	}

	// Check that we can update existing key without exceeding size
	c.Set("3", "three-new")
	c.mu.RLock()
	l2 := len(c.items)
	c.mu.RUnlock()

	if l2 > 2 {
		t.Errorf("Expected max size 2 after update, got %d", l2)
	}
}

func TestMemoryCacheEvictionPrefersExpiredEntries(t *testing.T) {
	c := NewMemoryCache(WithMaxSize(2))
	now := time.Now().UnixNano()
	c.items["expired"] = item{value: "expired", expiration: now - int64(time.Second)}
	c.items["live"] = item{value: "live", expiration: now + int64(time.Hour)}

	c.Set("new", "new")

	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.items["expired"]; ok {
		t.Fatal("expired entry was not evicted first")
	}
	if _, ok := c.items["live"]; !ok {
		t.Fatal("live entry was evicted while an expired entry was present")
	}
	if _, ok := c.items["new"]; !ok {
		t.Fatal("new entry was not stored")
	}
	if len(c.items) != 2 {
		t.Fatalf("cache size = %d, want 2", len(c.items))
	}
}

func TestMemoryCache_Concurrency(t *testing.T) {
	c := NewMemoryCache()
	var wg sync.WaitGroup
	workers := 100

	// Concurrent Set
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			c.Set(fmt.Sprintf("key%d", id), id)
		}(i)
	}
	wg.Wait()

	// Concurrent Get and Set
	wg.Add(workers * 2)
	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			c.Get(fmt.Sprintf("key%d", id))
		}(i)
		go func(id int) {
			defer wg.Done()
			c.Set(fmt.Sprintf("key%d", id), id*10)
		}(i)
	}
	wg.Wait()

	// Concurrent Delete
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			c.Delete(fmt.Sprintf("key%d", id))
		}(i)
	}
	wg.Wait()

	// Test concurrent CleanUp and Clear just to ensure no deadlocks or panics
	wg.Add(workers * 2)
	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			c.Set(fmt.Sprintf("key_extra_%d", id), id)
		}(i)
		go func(id int) {
			defer wg.Done()
			if id%2 == 0 {
				c.CleanUp()
			} else {
				c.Clear()
			}
		}(i)
	}
	wg.Wait()
}
