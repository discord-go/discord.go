package guilds

import (
	"github.com/discord-go/discord.go/snowflake"
	"github.com/discord-go/discord.go/users"
)

// ScheduledEventUserResponse values represent a user's RSVP status for a
// scheduled event or scheduled event exception.
const (
	ScheduledEventUserResponseUninterested = 0
	ScheduledEventUserResponseInterested   = 1
)

// ScheduledEventUser represents a user subscribed to a guild scheduled event or
// scheduled event exception, matching Discord's ScheduledEventUserResponse.
type ScheduledEventUser struct {
	GuildScheduledEventID          snowflake.ID  `json:"guild_scheduled_event_id,string"`
	GuildScheduledEventExceptionID *snowflake.ID `json:"guild_scheduled_event_exception_id,string,omitempty"`
	UserID                         snowflake.ID  `json:"user_id,string"`
	User                           *users.User   `json:"user,omitempty"`
	Member                         *users.Member `json:"member,omitempty"`
	Response                       int           `json:"response"`
}

// GuildScheduledEventException is an overridden or canceled occurrence of a
// recurring scheduled event. Like ScheduledEvent, its timestamps are RFC3339
// strings; a nil time pointer means Discord returned null for that field.
type GuildScheduledEventException struct {
	EventID            snowflake.ID `json:"event_id,string"`
	EventExceptionID   snowflake.ID `json:"event_exception_id,string"`
	ScheduledStartTime *string      `json:"scheduled_start_time"`
	ScheduledEndTime   *string      `json:"scheduled_end_time"`
	IsCanceled         bool         `json:"is_canceled"`
}
