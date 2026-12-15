package rest

import (
	"context"

	"github.com/discord-go/discord.go/channels"
	"github.com/discord-go/discord.go/snowflake"
)

// AddGroupDMRecipientParams contains the parameters for adding a recipient to
// a group DM. Both fields are optional; when set, AccessToken is the OAuth2
// access token of the user being added and Nick is the nickname to show for
// that user.
type AddGroupDMRecipientParams struct {
	AccessToken *string `json:"access_token,omitempty"`
	Nick        *string `json:"nick,omitempty"`
}

// AddGroupDMRecipient adds a recipient to a group DM channel.
//
// Discord historically requires OAuth2 user-token authorization for this
// endpoint (with the gdm.join scope). The REST client supports that through
// SetBearerToken; this method does not change how the Authorization header is
// selected. Discord may respond with either the updated channel object (201)
// or no content (204); in the latter case the returned channel is nil.
func (c *Client) AddGroupDMRecipient(ctx context.Context, channelID, userID snowflake.ID, params AddGroupDMRecipientParams) (*channels.Channel, error) {
	var result *channels.Channel
	err := c.Request(ctx, "PUT", "/channels/"+channelID.String()+"/recipients/"+userID.String(), params, &result)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// RemoveGroupDMRecipient removes a recipient from a group DM channel.
//
// Like AddGroupDMRecipient, Discord historically requires OAuth2 user-token
// authorization for this endpoint. The client's configured authentication
// mode (for example via SetBearerToken) is used unchanged.
func (c *Client) RemoveGroupDMRecipient(ctx context.Context, channelID, userID snowflake.ID) error {
	return c.Request(ctx, "DELETE", "/channels/"+channelID.String()+"/recipients/"+userID.String(), nil, nil)
}
