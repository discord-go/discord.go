package application

import (
	"encoding/json"
	"strconv"

	"github.com/discord-go/discord.go/permissions"
	"github.com/discord-go/discord.go/snowflake"
	"github.com/discord-go/discord.go/users"
)

// Application represents a Discord application.
type Application struct {
	ID          snowflake.ID `json:"id,string"`
	Name        string       `json:"name"`
	Icon        *string      `json:"icon"`
	IconHash    *string      `json:"icon_hash,omitempty"`
	Description string       `json:"description"`
	// Type is the application's type, such as 4 for guild role subscriptions.
	// The API returns null when the application has no specific type.
	Type                              *int           `json:"type,omitempty"`
	RPCOrigins                        []string       `json:"rpc_origins,omitempty"`
	BotPublic                         bool           `json:"bot_public"`
	BotRequireCodeGrant               bool           `json:"bot_require_code_grant"`
	Bot                               *users.User    `json:"bot,omitempty"`
	TermsOfServiceURL                 string         `json:"terms_of_service_url,omitempty"`
	PrivacyPolicyURL                  string         `json:"privacy_policy_url,omitempty"`
	Owner                             *users.User    `json:"owner,omitempty"`
	VerifyKey                         string         `json:"verify_key"`
	MaxParticipants                   *int           `json:"max_participants,omitempty"`
	Team                              *Team          `json:"team"`
	GuildID                           snowflake.ID   `json:"guild_id,string,omitempty"`
	PrimarySKUID                      snowflake.ID   `json:"primary_sku_id,string,omitempty"`
	Slug                              string         `json:"slug,omitempty"`
	ConjureProjectID                  snowflake.ID   `json:"conjure_project_id,string,omitempty"`
	VibegrationsProjectID             snowflake.ID   `json:"vibegrations_project_id,string,omitempty"`
	CoverImage                        *string        `json:"cover_image,omitempty"`
	Flags                             int            `json:"flags,omitempty"`
	ApproximateGuildCount             int            `json:"approximate_guild_count,omitempty"`
	RedirectURIs                      []string       `json:"redirect_uris,omitempty"`
	InteractionsEndpointURL           string         `json:"interactions_endpoint_url,omitempty"`
	RoleConnectionsVerificationURL    string         `json:"role_connections_verification_url,omitempty"`
	Tags                              []string       `json:"tags,omitempty"`
	CustomInstallURL                  string         `json:"custom_install_url,omitempty"`
	ApproximateUserInstallCount       int            `json:"approximate_user_install_count,omitempty"`
	ApproximateUserAuthorizationCount int            `json:"approximate_user_authorization_count,omitempty"`
	IntegrationTypes                  []int          `json:"integration_types,omitempty"`
	InstallParams                     *InstallParams `json:"install_params,omitempty"`
	ExplicitContentFilter             int            `json:"explicit_content_filter,omitempty"`
	Summary                           string         `json:"summary,omitempty"`
	Guild                             *struct{}      `json:"guild,omitempty"`
	// FlagsNew is the legacy, platform-sized representation of flags_new.
	// Use FlagsNewValue to read the complete bitfield on all architectures.
	FlagsNew int `json:"flags_new,omitempty"`
	// FlagsNew64 contains the complete value last decoded or set with SetFlagsNew.
	// Direct changes to FlagsNew do not update this field; use FlagsNewValue.
	FlagsNew64             uint64                           `json:"-"`
	IntegrationTypesConfig map[string]IntegrationTypeConfig `json:"integration_types_config,omitempty"`
	EventWebhooksURL       string                           `json:"event_webhooks_url,omitempty"`
	EventWebhooksStatus    int                              `json:"event_webhooks_status,omitempty"`
	EligibleOAuth2Scopes   []string                         `json:"eligible_oauth2_scopes,omitempty"`
	// EventWebhooksTypes contains legacy numeric event values.
	// Deprecated: Discord sends event type names; use EventWebhookTypeNames.
	EventWebhooksTypes []int `json:"event_webhooks_types,omitempty"`
	// EventWebhookTypeNames contains the string event types sent by Discord.
	EventWebhookTypeNames []string `json:"-"`
}

// FlagsNewValue returns the full flags_new bitfield. If FlagsNew differs from
// the representable bits of the saved value, the legacy field takes precedence.
// Use SetFlagsNew to replace or clear a bitfield that exceeds int's range.
func (a Application) FlagsNewValue() uint64 {
	maxInt := uint64(^uint(0) >> 1)
	if a.FlagsNew64 > maxInt && a.FlagsNew == int(a.FlagsNew64&maxInt) {
		return a.FlagsNew64
	}
	return uint64(a.FlagsNew)
}

// SetFlagsNew sets the full bitfield and updates the representable legacy bits.
func (a *Application) SetFlagsNew(flags uint64) {
	a.FlagsNew64 = flags
	a.FlagsNew = int(flags & uint64(^uint(0)>>1))
}

// UnmarshalJSON accepts Discord's string-encoded flags_new as well as the
// numeric representation accepted by earlier versions of this package.
func (a *Application) UnmarshalJSON(data []byte) error {
	type alias Application
	aux := struct {
		FlagsNew     json.RawMessage `json:"flags_new"`
		WebhookTypes json.RawMessage `json:"event_webhooks_types"`
		*alias
	}{alias: (*alias)(a)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if len(aux.WebhookTypes) > 0 {
		if string(aux.WebhookTypes) == "null" {
			a.EventWebhookTypeNames = nil
			a.EventWebhooksTypes = nil
		} else {
			var names []string
			if err := json.Unmarshal(aux.WebhookTypes, &names); err == nil {
				a.EventWebhookTypeNames = names
				a.EventWebhooksTypes = nil
				if len(names) == 0 {
					a.EventWebhooksTypes = []int{}
				}
			} else {
				var legacy []int
				if err := json.Unmarshal(aux.WebhookTypes, &legacy); err != nil {
					return err
				}
				a.EventWebhooksTypes = legacy
				a.EventWebhookTypeNames = nil
			}
		}
	}
	if len(aux.FlagsNew) == 0 || string(aux.FlagsNew) == "null" {
		return nil
	}
	value := string(aux.FlagsNew)
	if aux.FlagsNew[0] == '"' {
		if err := json.Unmarshal(aux.FlagsNew, &value); err != nil {
			return err
		}
	}
	if len(value) > 0 && value[0] == '-' {
		flags, err := strconv.ParseInt(value, 10, strconv.IntSize)
		if err != nil {
			return err
		}
		a.FlagsNew = int(flags)
		a.FlagsNew64 = uint64(flags)
		return nil
	}
	flags, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return err
	}
	a.SetFlagsNew(flags)
	return nil
}

// MarshalJSON retains legacy numeric webhook values while preferring string
// event names when they are provided.
func (a Application) MarshalJSON() ([]byte, error) {
	type alias Application
	var flags any
	if a.FlagsNew < 0 {
		flags = a.FlagsNew
	} else if value := a.FlagsNewValue(); value != 0 {
		flags = value
	}
	var webhookTypes any
	if a.EventWebhookTypeNames != nil {
		if len(a.EventWebhookTypeNames) != 0 {
			webhookTypes = a.EventWebhookTypeNames
		}
	} else if len(a.EventWebhooksTypes) != 0 {
		webhookTypes = a.EventWebhooksTypes
	}
	return json.Marshal(struct {
		FlagsNew     any `json:"flags_new,omitempty"`
		WebhookTypes any `json:"event_webhooks_types,omitempty"`
		*alias
	}{FlagsNew: flags, WebhookTypes: webhookTypes, alias: (*alias)(&a)})
}

type InstallParams struct {
	Scopes      []string               `json:"scopes"`
	Permissions permissions.Permission `json:"permissions,string"`
}

type IntegrationTypeConfig struct {
	OAuth2InstallParams *InstallParams `json:"oauth2_install_params,omitempty"`
}

type ActivityLocation struct {
	Kind      string `json:"kind"`
	GuildID   string `json:"guild_id,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
}

type ActivityInstance struct {
	ID            string             `json:"id"`
	ApplicationID snowflake.ID       `json:"application_id,string"`
	Activity      map[string]any     `json:"activity,omitempty"`
	Participants  []users.User       `json:"participants,omitempty"`
	Locations     []ActivityLocation `json:"locations,omitempty"`
}
