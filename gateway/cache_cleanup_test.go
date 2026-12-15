package gateway

import (
	"testing"

	"github.com/discord-go/discord.go/cache"
)

func TestCacheHydration_GuildDeleteCleansRelatedEntries(t *testing.T) {
	store := cache.NewMemoryCache()
	c := NewClient(&sequenceConnection{}, NewDispatcher())
	c.Cache = store

	// Seed the role cache the way GUILD_ROLE_CREATE would.
	store.SetRole("55", struct{}{})

	runPayloads(t, c,
		[]byte(`{"t":"GUILD_CREATE","s":1,"op":0,"d":{"id":"123","name":"g","channels":[{"id":"777","type":0}],"threads":[{"id":"888","type":11}],"members":[{"user":{"id":"42","username":"a"},"roles":[]}],"roles":[{"id":"55","name":"r"}]}}`),
		[]byte(`{"t":"GUILD_DELETE","s":2,"op":0,"d":{"id":"123"}}`),
	)

	if _, ok := store.GetGuild("123"); ok {
		t.Error("guild 123 still cached after GUILD_DELETE")
	}
	for _, id := range []string{"777", "888"} {
		if _, ok := store.GetChannel(id); ok {
			t.Errorf("channel/thread %s still cached after GUILD_DELETE", id)
		}
	}
	if _, ok := store.GetMember("123", "42"); ok {
		t.Error("member 123/42 still cached after GUILD_DELETE")
	}
	if _, ok := store.GetRole("55"); ok {
		t.Error("role 55 still cached after GUILD_DELETE")
	}
}

func TestCacheHydration_MessageDeleteBulk(t *testing.T) {
	store := cache.NewMemoryCache()
	c := NewClient(&sequenceConnection{}, NewDispatcher())
	c.Cache = store

	store.SetMessage("1", "m1")
	store.SetMessage("2", "m2")
	store.SetMessage("3", "m3")

	runPayloads(t, c,
		[]byte(`{"t":"MESSAGE_DELETE_BULK","s":1,"op":0,"d":{"ids":["1","2"],"channel_id":"777","guild_id":"123"}}`),
	)

	for _, id := range []string{"1", "2"} {
		if _, ok := store.GetMessage(id); ok {
			t.Errorf("message %s still cached after MESSAGE_DELETE_BULK", id)
		}
	}
	if _, ok := store.GetMessage("3"); !ok {
		t.Error("message 3 was deleted even though it was not in the bulk delete")
	}
}
