package rest

import (
	"context"
	"net/url"
	"strconv"

	"github.com/discord-go/discord.go/guilds"
	"github.com/discord-go/discord.go/snowflake"
)

// GuildJoinRequestListParams filters and paginates guild join requests.
type GuildJoinRequestListParams struct {
	// Status filters by application status. Discord defaults to SUBMITTED when
	// this is empty.
	Status guilds.GuildJoinRequestApplicationStatus
	// Limit is the maximum number of join requests to return (1..100).
	Limit int
	// Before and After paginate by join request ID.
	Before *snowflake.ID
	After  *snowflake.ID
}

func (p GuildJoinRequestListParams) query() string {
	values := url.Values{}
	if p.Status != "" {
		values.Set("status", string(p.Status))
	}
	if p.Limit > 0 {
		values.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Before != nil {
		values.Set("before", p.Before.String())
	}
	if p.After != nil {
		values.Set("after", p.After.String())
	}
	if encoded := values.Encode(); encoded != "" {
		return "?" + encoded
	}
	return ""
}

// GuildJoinRequestList is the response from GetGuildJoinRequests.
type GuildJoinRequestList struct {
	Total             int                       `json:"total"`
	GuildJoinRequests []guilds.GuildJoinRequest `json:"guild_join_requests"`
}

// GuildJoinRequestActionParams is the body for ActionGuildJoinRequest. Discord
// only accepts APPROVED and REJECTED for Action; RejectionReason is only used
// with REJECTED and has a maximum length of 160 characters.
type GuildJoinRequestActionParams struct {
	Action          guilds.GuildJoinRequestApplicationStatus `json:"action"`
	RejectionReason *string                                  `json:"rejection_reason,omitempty"`
}

// GetGuildJoinRequests lists a guild's join requests. When Status is empty,
// Discord returns SUBMITTED requests.
func (c *Client) GetGuildJoinRequests(ctx context.Context, guildID snowflake.ID, params GuildJoinRequestListParams) (*GuildJoinRequestList, error) {
	var result GuildJoinRequestList
	if err := c.Request(ctx, "GET", "/guilds/"+guildID.String()+"/requests"+params.query(), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActionGuildJoinRequest approves or rejects a guild join request and returns
// the updated request. Set Action to guilds.GuildJoinRequestStatusApproved or
// guilds.GuildJoinRequestStatusRejected.
func (c *Client) ActionGuildJoinRequest(ctx context.Context, guildID, requestID snowflake.ID, params GuildJoinRequestActionParams) (*guilds.GuildJoinRequest, error) {
	var result guilds.GuildJoinRequest
	if err := c.Request(ctx, "PATCH", "/guilds/"+guildID.String()+"/requests/"+requestID.String(), params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
