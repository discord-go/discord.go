package rest

import (
	"context"

	"github.com/discord-go/discord.go/application"
	"github.com/discord-go/discord.go/messages"
	"github.com/discord-go/discord.go/snowflake"
)

// ApplicationDescription is the localized description object accepted by
// UpdateApplication. Localizations is a pointer to a map so callers can omit
// it (nil), clear it with an explicit null (pointer to a nil map), or set
// localized descriptions (pointer to a non-nil map).
type ApplicationDescription struct {
	Default       string             `json:"default"`
	Localizations *map[string]string `json:"localizations,omitempty"`
}

// UpdateApplicationParams is the partial update body for an application. Every
// field is optional and nullable in Discord's ApplicationUpdateFormPartial
// schema, so each field is a pointer to a pointer: a nil outer pointer omits
// the field, a non-nil outer pointer to a nil inner value sends null (clearing
// the field), and a non-nil outer pointer to a non-nil inner value sends that
// value. This is the same pattern as ModifyScheduledEventExceptionParams.
type UpdateApplicationParams struct {
	Description                    **ApplicationDescription                        `json:"description,omitempty"`
	Icon                           **string                                        `json:"icon,omitempty"`
	CoverImage                     **string                                        `json:"cover_image,omitempty"`
	TeamID                         **snowflake.ID                                  `json:"team_id,omitempty"`
	Flags                          **int                                           `json:"flags,omitempty"`
	InteractionsEndpointURL        **string                                        `json:"interactions_endpoint_url,omitempty"`
	ExplicitContentFilter          **int                                           `json:"explicit_content_filter,omitempty"`
	MaxParticipants                **int                                           `json:"max_participants,omitempty"`
	Type                           **int                                           `json:"type,omitempty"`
	Tags                           **[]string                                      `json:"tags,omitempty"`
	CustomInstallURL               **string                                        `json:"custom_install_url,omitempty"`
	InstallParams                  **application.InstallParams                     `json:"install_params,omitempty"`
	RoleConnectionsVerificationURL **string                                        `json:"role_connections_verification_url,omitempty"`
	IntegrationTypesConfig         **map[string]*application.IntegrationTypeConfig `json:"integration_types_config,omitempty"`
	EventWebhooksStatus            **int                                           `json:"event_webhooks_status,omitempty"`
	EventWebhooksURL               **string                                        `json:"event_webhooks_url,omitempty"`
	EventWebhooksTypes             **[]string                                      `json:"event_webhooks_types,omitempty"`
}

// GetApplication fetches a Discord application by its ID.
func (c *Client) GetApplication(ctx context.Context, applicationID snowflake.ID) (*application.Application, error) {
	var result application.Application
	err := c.Request(ctx, "GET", "/applications/"+applicationID.String(), nil, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateApplication updates an application by its ID. It requires BotToken
// authentication. A nil optional field is omitted from the request; see
// UpdateApplicationParams for how to send explicit nulls.
func (c *Client) UpdateApplication(ctx context.Context, applicationID snowflake.ID, params UpdateApplicationParams) (*application.Application, error) {
	var result application.Application
	if err := c.Request(ctx, "PATCH", "/applications/"+applicationID.String(), params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ActivitiesAttachmentResponse is the response returned when uploading an
// application attachment.
type ActivitiesAttachmentResponse struct {
	Attachment messages.Attachment `json:"attachment"`
}

// UploadApplicationAttachment uploads an attachment for an application.
//
// Discord's API requires the application to have the EMBEDDED flag enabled;
// this condition is intentionally not enforced client-side and the API error
// is returned to the caller. The upload is sent as multipart/form-data with a
// single file field named "file" (there is no payload_json part).
func (c *Client) UploadApplicationAttachment(ctx context.Context, applicationID snowflake.ID, file File) (*messages.Attachment, error) {
	var result ActivitiesAttachmentResponse
	err := c.RequestMultipartFormNamedFile(ctx, "POST", "/applications/"+applicationID.String()+"/attachment", nil, "file", []File{file}, &result)
	if err != nil {
		return nil, err
	}
	return &result.Attachment, nil
}
