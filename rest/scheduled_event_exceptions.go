package rest

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/discord-go/discord.go/guilds"
	"github.com/discord-go/discord.go/snowflake"
)

// CreateScheduledEventExceptionParams is the body for creating an exception for
// one occurrence of a recurring scheduled event. A nil optional field is
// omitted from the request.
type CreateScheduledEventExceptionParams struct {
	OriginalScheduledStartTime time.Time  `json:"original_scheduled_start_time"`
	ScheduledStartTime         *time.Time `json:"scheduled_start_time,omitempty"`
	ScheduledEndTime           *time.Time `json:"scheduled_end_time,omitempty"`
	IsCanceled                 *bool      `json:"is_canceled,omitempty"`
}

// ModifyScheduledEventExceptionParams is the partial update body for a
// scheduled event exception. Discord distinguishes an omitted field from an
// explicit null on this PATCH, so each field is a pointer to a pointer: a nil
// outer pointer omits the field, a non-nil outer pointer to a nil inner value
// sends null (clearing the override), and a non-nil outer pointer to a
// non-nil inner value sends that value. This is the same pattern as
// ModifyGuildIncidentActionsParams.
type ModifyScheduledEventExceptionParams struct {
	ScheduledStartTime **time.Time `json:"scheduled_start_time,omitempty"`
	ScheduledEndTime   **time.Time `json:"scheduled_end_time,omitempty"`
	IsCanceled         **bool      `json:"is_canceled,omitempty"`
}

// ScheduledEventUserCounts is the response from GetScheduledEventUserCounts.
// Exception counts are keyed by exception ID.
type ScheduledEventUserCounts struct {
	GuildScheduledEventCount           int            `json:"guild_scheduled_event_count"`
	GuildScheduledEventExceptionCounts map[string]int `json:"guild_scheduled_event_exception_counts"`
}

// ScheduledEventExceptionUsersParams controls listing the users subscribed to
// one occurrence of a recurring scheduled event. Limit is capped by Discord at
// 100. It mirrors ScheduledEventUsersParams and adds the before cursor accepted
// by the exception users route.
type ScheduledEventExceptionUsersParams struct {
	Limit      int
	WithMember bool
	Before     *snowflake.ID
	After      *snowflake.ID
}

func (p ScheduledEventExceptionUsersParams) query() string {
	values := url.Values{}
	if p.Limit > 0 {
		values.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.WithMember {
		values.Set("with_member", "true")
	}
	if p.Before != nil {
		values.Set("before", p.Before.String())
	}
	if p.After != nil {
		values.Set("after", p.After.String())
	}
	encoded := values.Encode()
	if encoded == "" {
		return ""
	}
	return "?" + encoded
}

// CreateScheduledEventException creates an exception for one occurrence of a
// recurring scheduled event.
func (c *Client) CreateScheduledEventException(ctx context.Context, guildID, eventID snowflake.ID, params CreateScheduledEventExceptionParams) (*guilds.GuildScheduledEventException, error) {
	var result guilds.GuildScheduledEventException
	if err := c.Request(ctx, "POST", "/guilds/"+guildID.String()+"/scheduled-events/"+eventID.String()+"/exceptions", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ModifyScheduledEventException updates an exception for one occurrence of a
// recurring scheduled event.
func (c *Client) ModifyScheduledEventException(ctx context.Context, guildID, eventID, exceptionID snowflake.ID, params ModifyScheduledEventExceptionParams) (*guilds.GuildScheduledEventException, error) {
	var result guilds.GuildScheduledEventException
	if err := c.Request(ctx, "PATCH", "/guilds/"+guildID.String()+"/scheduled-events/"+eventID.String()+"/exceptions/"+exceptionID.String(), params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteScheduledEventException deletes an exception for one occurrence of a
// recurring scheduled event.
func (c *Client) DeleteScheduledEventException(ctx context.Context, guildID, eventID, exceptionID snowflake.ID) error {
	return c.Request(ctx, "DELETE", "/guilds/"+guildID.String()+"/scheduled-events/"+eventID.String()+"/exceptions/"+exceptionID.String(), nil, nil)
}

// GetScheduledEventUserCounts returns the number of users subscribed to a
// scheduled event and, optionally, to specific event exceptions. exceptionIDs
// is limited to 10 IDs; the IDs are sent comma-separated, matching the other
// snowflake list query parameters in this package.
func (c *Client) GetScheduledEventUserCounts(ctx context.Context, guildID, eventID snowflake.ID, exceptionIDs []snowflake.ID) (*ScheduledEventUserCounts, error) {
	path := "/guilds/" + guildID.String() + "/scheduled-events/" + eventID.String() + "/users/counts"
	if len(exceptionIDs) > 0 {
		ids := make([]string, len(exceptionIDs))
		for i, id := range exceptionIDs {
			ids[i] = id.String()
		}
		values := url.Values{}
		values.Set("guild_scheduled_event_exception_ids", strings.Join(ids, ","))
		path += "?" + values.Encode()
	}
	var result ScheduledEventUserCounts
	if err := c.Request(ctx, "GET", path, nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListScheduledEventExceptionUsers lists the users subscribed to one exception
// of a recurring scheduled event. Note that Discord's exception users route
// omits the "exceptions" path segment used by the exception create/update/
// delete routes.
func (c *Client) ListScheduledEventExceptionUsers(ctx context.Context, guildID, eventID, exceptionID snowflake.ID, params ScheduledEventExceptionUsersParams) ([]guilds.ScheduledEventUser, error) {
	var eventUsers []guilds.ScheduledEventUser
	err := c.Request(ctx, "GET", "/guilds/"+guildID.String()+"/scheduled-events/"+eventID.String()+"/"+exceptionID.String()+"/users"+params.query(), nil, &eventUsers)
	return eventUsers, err
}
