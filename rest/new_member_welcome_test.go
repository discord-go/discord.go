package rest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/discord-go/discord.go/snowflake"
)

func TestGetGuildNewMemberWelcomeRequestAndDecode(t *testing.T) {
	var got *http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, `{
			"guild_id": "42",
			"enabled": true,
			"welcome_message": {"author_ids": ["1", "2"], "message": "Welcome!"},
			"new_member_actions": [{
				"channel_id": "10",
				"action_type": 1,
				"title": "Say hello",
				"description": "Introduce yourself",
				"emoji": {"id": "99", "name": null, "animated": false},
				"icon": "icon_hash"
			}],
			"resource_channels": [{
				"channel_id": "11",
				"title": "General",
				"emoji": {"id": null, "name": "wave", "animated": true},
				"icon": "other_hash",
				"description": "Chat here"
			}]
		}`)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	settings, err := c.GetGuildNewMemberWelcome(context.Background(), snowflake.ID(42))
	if err != nil {
		t.Fatalf("GetGuildNewMemberWelcome returned error: %v", err)
	}
	if got == nil {
		t.Fatal("server did not receive a request")
	}
	if got.Method != http.MethodGet {
		t.Errorf("method = %s, want GET", got.Method)
	}
	if got.URL.EscapedPath() != "/guilds/42/new-member-welcome" {
		t.Errorf("path = %s", got.URL.EscapedPath())
	}
	if got.Header.Get("Authorization") != "Bot token" {
		t.Errorf("authorization = %q", got.Header.Get("Authorization"))
	}
	if settings == nil {
		t.Fatal("settings = nil, want settings")
	}
	if settings.GuildID != 42 || !settings.Enabled {
		t.Errorf("settings = %+v", settings)
	}
	if settings.WelcomeMessage == nil || settings.WelcomeMessage.Message != "Welcome!" || len(settings.WelcomeMessage.AuthorIDs) != 2 {
		t.Fatalf("welcome_message = %+v", settings.WelcomeMessage)
	}
	if settings.WelcomeMessage.AuthorIDs[0] != 1 || settings.WelcomeMessage.AuthorIDs[1] != 2 {
		t.Errorf("author_ids = %v", settings.WelcomeMessage.AuthorIDs)
	}
	if len(settings.NewMemberActions) != 1 {
		t.Fatalf("new_member_actions = %+v", settings.NewMemberActions)
	}
	action := settings.NewMemberActions[0]
	if action.ChannelID != 10 || action.ActionType != 1 || action.Title != "Say hello" || action.Description != "Introduce yourself" || action.Icon != "icon_hash" {
		t.Errorf("action = %+v", action)
	}
	if action.Emoji == nil || action.Emoji.ID == nil || *action.Emoji.ID != 99 || action.Emoji.Name != nil {
		t.Errorf("action emoji = %+v", action.Emoji)
	}
	if len(settings.ResourceChannels) != 1 {
		t.Fatalf("resource_channels = %+v", settings.ResourceChannels)
	}
	resource := settings.ResourceChannels[0]
	if resource.ChannelID != 11 || resource.Title != "General" || resource.Description != "Chat here" || resource.Icon != "other_hash" {
		t.Errorf("resource = %+v", resource)
	}
	if resource.Emoji == nil || resource.Emoji.ID != nil || resource.Emoji.Name == nil || *resource.Emoji.Name != "wave" || !resource.Emoji.Animated {
		t.Errorf("resource emoji = %+v", resource.Emoji)
	}
}

func TestGetGuildNewMemberWelcomeNoContent(t *testing.T) {
	var got *http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c := New("token", nil, server.Client())
	c.BaseURL = server.URL

	settings, err := c.GetGuildNewMemberWelcome(context.Background(), snowflake.ID(42))
	if err != nil {
		t.Fatalf("GetGuildNewMemberWelcome returned error: %v", err)
	}
	if got == nil || got.Method != http.MethodGet || got.URL.EscapedPath() != "/guilds/42/new-member-welcome" {
		t.Errorf("request = %+v", got)
	}
	if settings != nil {
		t.Errorf("settings = %+v, want nil for 204", settings)
	}
}
