package rest

import (
	"context"

	"github.com/discord-go/discord.go/guilds"
	"github.com/discord-go/discord.go/json"
	"github.com/discord-go/discord.go/snowflake"
)

// GetGuildNewMemberWelcome returns a guild's new-member welcome settings. A
// guild that has not configured one returns HTTP 204 with no body; this method
// reports that case as (nil, nil). Request does not decode an empty response
// body, so the raw response is decoded here only when it is non-empty.
func (c *Client) GetGuildNewMemberWelcome(ctx context.Context, guildID snowflake.ID) (*guilds.GuildHomeSettings, error) {
	var raw json.RawMessage
	if err := c.Request(ctx, "GET", "/guilds/"+guildID.String()+"/new-member-welcome", nil, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var settings guilds.GuildHomeSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, err
	}
	return &settings, nil
}
