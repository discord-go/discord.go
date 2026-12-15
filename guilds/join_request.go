package guilds

import (
	"time"

	"github.com/discord-go/discord.go/snowflake"
	"github.com/discord-go/discord.go/users"
)

// GuildJoinRequestApplicationStatus is the lifecycle state of a guild join
// request. Discord's "Action Guild Join Request" endpoint only accepts
// GuildJoinRequestStatusApproved and GuildJoinRequestStatusRejected; the other
// values appear on returned requests.
type GuildJoinRequestApplicationStatus string

const (
	// GuildJoinRequestStatusStarted means the applicant started but has not
	// yet submitted the request.
	GuildJoinRequestStatusStarted GuildJoinRequestApplicationStatus = "STARTED"
	// GuildJoinRequestStatusSubmitted means the request is awaiting review.
	GuildJoinRequestStatusSubmitted GuildJoinRequestApplicationStatus = "SUBMITTED"
	// GuildJoinRequestStatusRejected means the request was rejected.
	GuildJoinRequestStatusRejected GuildJoinRequestApplicationStatus = "REJECTED"
	// GuildJoinRequestStatusApproved means the request was approved.
	GuildJoinRequestStatusApproved GuildJoinRequestApplicationStatus = "APPROVED"
)

// GuildJoinRequestFormFieldType identifies the kind of field an applicant
// answered on a guild join request form.
type GuildJoinRequestFormFieldType string

const (
	GuildJoinRequestFormFieldTerms          GuildJoinRequestFormFieldType = "TERMS"
	GuildJoinRequestFormFieldTextInput      GuildJoinRequestFormFieldType = "TEXT_INPUT"
	GuildJoinRequestFormFieldParagraph      GuildJoinRequestFormFieldType = "PARAGRAPH"
	GuildJoinRequestFormFieldMultipleChoice GuildJoinRequestFormFieldType = "MULTIPLE_CHOICE"
)

// GuildJoinRequest represents an application to join a guild.
type GuildJoinRequest struct {
	ID                snowflake.ID                       `json:"id,string"`
	CreatedAt         time.Time                          `json:"created_at"`
	ReviewedAt        *time.Time                         `json:"reviewed_at"`
	ApplicationStatus *GuildJoinRequestApplicationStatus `json:"application_status"`
	RejectionReason   *string                            `json:"rejection_reason"`
	GuildID           snowflake.ID                       `json:"guild_id,string"`
	UserID            snowflake.ID                       `json:"user_id,string"`
	User              *users.User                        `json:"user,omitempty"`
	ActionedByUser    *users.User                        `json:"actioned_by_user,omitempty"`
	FormResponses     []GuildJoinRequestFormResponse     `json:"form_responses,omitempty"`
}

// GuildJoinRequestFormResponse is an applicant's answer to one field on a join
// request form. Discord returns four shapes selected by FieldType:
//
//   - TERMS: Values lists the terms and Response is a bool indicating whether
//     they were accepted.
//   - TEXT_INPUT and PARAGRAPH: Response is a string, and Placeholder may be
//     set.
//   - MULTIPLE_CHOICE: Choices lists the choices and Response is the JSON
//     number of the selected choice index (a float64 after decoding into any).
//
// Optional fields use pointers so an omitted field can be distinguished from
// an empty value.
type GuildJoinRequestFormResponse struct {
	FieldType   GuildJoinRequestFormFieldType `json:"field_type"`
	Label       *string                       `json:"label,omitempty"`
	Description *string                       `json:"description,omitempty"`
	Required    *bool                         `json:"required,omitempty"`
	Placeholder *string                       `json:"placeholder,omitempty"`
	Choices     []string                      `json:"choices,omitempty"`
	Values      []string                      `json:"values,omitempty"`
	Response    any                           `json:"response,omitempty"`
}
