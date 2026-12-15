package guilds

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestGuildHomeSettingsJSONRoundTrip(t *testing.T) {
	data := []byte(`{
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

	var settings GuildHomeSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if settings.GuildID != 42 || !settings.Enabled {
		t.Errorf("settings = %+v", settings)
	}
	if settings.WelcomeMessage == nil || settings.WelcomeMessage.Message != "Welcome!" {
		t.Fatalf("welcome_message = %+v", settings.WelcomeMessage)
	}
	if len(settings.WelcomeMessage.AuthorIDs) != 2 || settings.WelcomeMessage.AuthorIDs[0] != 1 || settings.WelcomeMessage.AuthorIDs[1] != 2 {
		t.Errorf("author_ids = %v", settings.WelcomeMessage.AuthorIDs)
	}
	if len(settings.NewMemberActions) != 1 {
		t.Fatalf("new_member_actions = %+v", settings.NewMemberActions)
	}
	action := settings.NewMemberActions[0]
	if action.ChannelID != 10 || action.ActionType != NewMemberActionTalk || action.Title != "Say hello" || action.Description != "Introduce yourself" || action.Icon != "icon_hash" {
		t.Errorf("action = %+v", action)
	}
	if action.Emoji == nil || action.Emoji.ID == nil || *action.Emoji.ID != 99 || action.Emoji.Name != nil || action.Emoji.Animated {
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

	encoded, err := json.Marshal(settings)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var roundTrip GuildHomeSettings
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("round-trip unmarshal: %v", err)
	}
	if !reflect.DeepEqual(settings, roundTrip) {
		t.Errorf("round trip changed settings:\n got %+v\nwant %+v", roundTrip, settings)
	}
}

func TestGuildHomeSettingsOptionalFields(t *testing.T) {
	data := []byte(`{
		"guild_id": "42",
		"enabled": false,
		"welcome_message": null,
		"new_member_actions": [],
		"resource_channels": []
	}`)
	var settings GuildHomeSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if settings.Enabled {
		t.Error("enabled = true, want false")
	}
	if settings.WelcomeMessage != nil {
		t.Errorf("welcome_message = %+v, want nil", settings.WelcomeMessage)
	}
	if len(settings.NewMemberActions) != 0 || len(settings.ResourceChannels) != 0 {
		t.Errorf("actions=%v resources=%v, want empty", settings.NewMemberActions, settings.ResourceChannels)
	}
	if NewMemberActionView != 0 || NewMemberActionTalk != 1 {
		t.Errorf("new member action constants = %d, %d", NewMemberActionView, NewMemberActionTalk)
	}
}

func TestWelcomeMessageNullableAuthorIDs(t *testing.T) {
	var message WelcomeMessage
	if err := json.Unmarshal([]byte(`{"message":"hi","author_ids":null}`), &message); err != nil {
		t.Fatalf("unmarshal null author_ids: %v", err)
	}
	if message.AuthorIDs != nil {
		t.Errorf("author_ids = %v, want nil", message.AuthorIDs)
	}
	if err := json.Unmarshal([]byte(`{"author_ids":["1","2"],"message":"hi"}`), &message); err != nil {
		t.Fatalf("unmarshal author_ids: %v", err)
	}
	if len(message.AuthorIDs) != 2 || message.AuthorIDs[0] != 1 || message.AuthorIDs[1] != 2 {
		t.Errorf("author_ids = %v", message.AuthorIDs)
	}
	if err := json.Unmarshal([]byte(`{"author_ids":["invalid"],"message":"hi"}`), &message); err == nil {
		t.Error("expected error for invalid author_ids")
	}
}
