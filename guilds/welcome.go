package guilds

import (
	"encoding/json"

	"github.com/discord-go/discord.go/snowflake"
)

// GuildHomeSettings is a guild's new-member welcome configuration.
type GuildHomeSettings struct {
	GuildID          snowflake.ID      `json:"guild_id,string"`
	Enabled          bool              `json:"enabled"`
	WelcomeMessage   *WelcomeMessage   `json:"welcome_message,omitempty"`
	NewMemberActions []NewMemberAction `json:"new_member_actions"`
	ResourceChannels []ResourceChannel `json:"resource_channels"`
}

// WelcomeMessage is the message shown to new members. AuthorIDs identifies the
// users who may edit the message.
type WelcomeMessage struct {
	AuthorIDs []snowflake.ID `json:"author_ids"`
	Message   string         `json:"message"`
}

// UnmarshalJSON parses the array of snowflake strings in author_ids.
func (w *WelcomeMessage) UnmarshalJSON(data []byte) error {
	type Alias WelcomeMessage
	aux := &struct {
		AuthorIDs []string `json:"author_ids"`
		*Alias
	}{
		Alias: (*Alias)(w),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.AuthorIDs == nil {
		w.AuthorIDs = nil
		return nil
	}
	w.AuthorIDs = make([]snowflake.ID, len(aux.AuthorIDs))
	for i, authorID := range aux.AuthorIDs {
		id, err := snowflake.Parse(authorID)
		if err != nil {
			return err
		}
		w.AuthorIDs[i] = id
	}
	return nil
}

// NewMemberActionType describes what a new member should do in a channel.
type NewMemberActionType int

const (
	// NewMemberActionView directs the member to view the channel.
	NewMemberActionView NewMemberActionType = 0
	// NewMemberActionTalk directs the member to talk in the channel.
	NewMemberActionTalk NewMemberActionType = 1
)

// NewMemberAction is a suggested action for new members.
type NewMemberAction struct {
	ChannelID   snowflake.ID        `json:"channel_id,string"`
	ActionType  NewMemberActionType `json:"action_type"`
	Title       string              `json:"title"`
	Description string              `json:"description"`
	Emoji       *SettingsEmoji      `json:"emoji,omitempty"`
	Icon        string              `json:"icon,omitempty"`
}

// ResourceChannel is a channel recommended to new members.
type ResourceChannel struct {
	ChannelID   snowflake.ID   `json:"channel_id,string"`
	Title       string         `json:"title"`
	Emoji       *SettingsEmoji `json:"emoji,omitempty"`
	Icon        string         `json:"icon,omitempty"`
	Description string         `json:"description"`
}

// SettingsEmoji is the emoji attached to a guild home setting. ID and Name are
// nullable: a custom emoji has an ID, while a unicode emoji has a Name.
type SettingsEmoji struct {
	ID       *snowflake.ID `json:"id,string"`
	Name     *string       `json:"name"`
	Animated bool          `json:"animated"`
}
