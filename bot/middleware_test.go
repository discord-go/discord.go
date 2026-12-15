package bot

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/discord-go/discord.go/events"
	"github.com/discord-go/discord.go/messages"
	"github.com/discord-go/discord.go/users"
)

func TestCooldownTrackerRejectsWithinDuration(t *testing.T) {
	tracker := newCooldownTracker(time.Minute)
	now := time.Now()
	if allowed, _ := tracker.allow("user-1", now); !allowed {
		t.Fatal("first use was rejected")
	}
	allowed, remaining := tracker.allow("user-1", now.Add(time.Second))
	if allowed {
		t.Fatal("second use inside the cooldown was allowed")
	}
	if remaining <= 0 || remaining > time.Minute {
		t.Fatalf("remaining = %v, want in (0, 1m]", remaining)
	}
	if allowed, _ := tracker.allow("user-1", now.Add(2*time.Minute)); !allowed {
		t.Fatal("use after the cooldown was rejected")
	}
}

func TestCooldownTrackerPrunesExpiredBeforeEvictingLive(t *testing.T) {
	tracker := newCooldownTracker(time.Hour)
	tracker.maxEntries = 2
	now := time.Now()
	tracker.lastUsed["expired"] = now.Add(-2 * time.Hour)
	tracker.lastUsed["live"] = now
	if allowed, _ := tracker.allow("new", now); !allowed {
		t.Fatal("new key was rejected")
	}

	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if _, ok := tracker.lastUsed["expired"]; ok {
		t.Fatal("expired entry was not pruned")
	}
	if _, ok := tracker.lastUsed["live"]; !ok {
		t.Fatal("live entry was evicted while an expired entry was present")
	}
	if _, ok := tracker.lastUsed["new"]; !ok {
		t.Fatal("new entry was not recorded")
	}
}

func TestCooldownTrackerBoundsEntries(t *testing.T) {
	tracker := newCooldownTracker(time.Hour)
	tracker.maxEntries = 4
	now := time.Now()
	for i := 0; i < 100; i++ {
		if allowed, _ := tracker.allow(fmt.Sprintf("user-%d", i), now); !allowed {
			t.Fatalf("new key %d was rejected", i)
		}
	}
	tracker.mu.Lock()
	size := len(tracker.lastUsed)
	tracker.mu.Unlock()
	if size > tracker.maxEntries {
		t.Fatalf("cooldown map size = %d, want <= %d", size, tracker.maxEntries)
	}
}

func TestPrefixCooldownKeyHashesContent(t *testing.T) {
	content := strings.Repeat("x", 8192)
	ctx := &MessageContext{MessageCreate: &events.MessageCreate{
		Message: messages.Message{Content: content, Author: &users.User{ID: 5}},
		GuildID: 7,
	}}
	key := prefixCooldownKey(ctx)
	if strings.Contains(key, content) {
		t.Fatal("prefix cooldown key contains the full message content")
	}
	if len(key) > 128 {
		t.Fatalf("prefix cooldown key length = %d, want <= 128", len(key))
	}
	if again := prefixCooldownKey(ctx); again != key {
		t.Fatal("prefix cooldown key is not stable")
	}
	other := &MessageContext{MessageCreate: &events.MessageCreate{
		Message: messages.Message{Content: content + "!", Author: &users.User{ID: 5}},
		GuildID: 7,
	}}
	if prefixCooldownKey(other) == key {
		t.Fatal("different message content produced the same prefix cooldown key")
	}
}
