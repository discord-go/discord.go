package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/discord-go/discord.go/cache"
	"github.com/discord-go/discord.go/channels"
	"github.com/discord-go/discord.go/emojis"
	"github.com/discord-go/discord.go/guilds"
	"github.com/discord-go/discord.go/internal/compression"
	"github.com/discord-go/discord.go/roles"
	"github.com/discord-go/discord.go/snowflake"
	"github.com/discord-go/discord.go/users"
)

// GatewayPayload represents a raw payload received from the Discord gateway.
type GatewayPayload struct {
	Op       Opcode          `json:"op"`
	Data     json.RawMessage `json:"d"`
	Sequence *int64          `json:"s,omitempty"`
	Type     *string         `json:"t,omitempty"`
}

// HelloData represents the data in a Hello (op 10) payload.
type HelloData struct {
	HeartbeatInterval int `json:"heartbeat_interval"`
}

// readLoop continuously reads from the Connection, parses opcodes,
// and routes events to the appropriate handler.
func (c *Client) readLoop(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		conn := c.getConn()
		if conn == nil {
			return errors.New("gateway: connection is nil")
		}
		data, err := conn.Read()
		if err != nil {
			if code, ok := extractCloseCode(err); ok {
				switch code {
				case CloseCodeInvalidSeq, CloseCodeSessionTimedOut, CloseCodeInvalidShard, CloseCodeShardingRequired, CloseCodeInvalidAPIVersion, CloseCodeInvalidIntents:
					// Reconnect with a full re-identify
					return ErrInvalidSession
				case CloseCodeAuthenticationFailed, CloseCodeDisallowedIntents:
					// Not reconnect at all
					return fmt.Errorf("%w: %d", ErrFatalClose, code)
				default:
					// Resume
					return err
				}
			}
			return err
		}
		if c.Compressed {
			if c.compression == nil {
				c.compression = compression.NewStream()
			}
			data, err = c.compression.Write(data)
			if err != nil {
				return err
			}
			if len(data) == 0 {
				continue
			}
		}

		var payload GatewayPayload
		if err := json.Unmarshal(data, &payload); err != nil {
			// If it's not valid JSON, dispatch the raw data for
			// backward compatibility with the existing dispatcher.
			c.Dispatcher.Dispatch(data)
			continue
		}

		// Route based on opcode.
		switch payload.Op {
		case OpcodeDispatch:
			// Update sequence number if present.
			if payload.Sequence != nil {
				session := c.ensureSession()
				session.UpdateSequence(*payload.Sequence)
				if c.Heartbeater != nil {
					c.Heartbeater.UpdateSequence(*payload.Sequence)
				}
			}

			// READY establishes the session used for RESUME. RESUMED confirms
			// that an existing session was resumed successfully.
			if payload.Type != nil {
				switch *payload.Type {
				case "READY":
					c.applyReadySession(payload.Data)
				case "RESUMED":
					c.sessionEstablished.Store(true)
				}
			}

			if payload.Type != nil && c.Cache != nil {
				switch *payload.Type {
				case "GUILD_CREATE":
					var guild guilds.Guild
					if err := json.Unmarshal(payload.Data, &guild); err == nil && guild.ID != 0 {
						guild.Unavailable = false
						if gc, ok := c.Cache.(cache.GuildCache); ok {
							gc.SetGuild(guild.ID.String(), &guild)
						}
						// Hydrate the member cache from the GUILD_CREATE
						// members array so permission helpers work without a
						// REST round-trip per member. The array is only
						// populated when the GuildMembers intent is granted.
						if mc, ok := c.Cache.(cache.MemberCache); ok {
							for i := range guild.Members {
								m := guild.Members[i]
								if m.User == nil || m.User.ID == 0 {
									continue
								}
								mc.SetMember(guild.ID.String(), m.User.ID.String(), &m)
							}
						}
						// Hydrate the channel cache from the
						// GUILD_CREATE channels array so
						// CachedChannel works without a REST
						// round-trip for every channel.
						if cc, ok := c.Cache.(cache.ChannelCache); ok {
							for i := range guild.GuildChannels {
								ch := guild.GuildChannels[i]
								cc.SetChannel(ch.ID.String(), &ch)
							}
							for i := range guild.Threads {
								th := guild.Threads[i]
								cc.SetChannel(th.ID.String(), &th)
							}
						}
					}
				case "GUILD_DELETE":
					var data struct {
						ID          string `json:"id"`
						Unavailable bool   `json:"unavailable,omitempty"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.ID != "" {
						if gc, ok := c.Cache.(cache.GuildCache); ok {
							if data.Unavailable {
								if cached, found := gc.GetGuild(data.ID); found {
									if guild, ok := cached.(*guilds.Guild); ok {
										guild.Unavailable = true
										gc.SetGuild(data.ID, guild)
									}
								}
							} else {
								// The guild is gone, so drop the member, channel,
								// thread and role cache entries derived from it.
								if cached, found := gc.GetGuild(data.ID); found {
									if guild, ok := cached.(*guilds.Guild); ok {
										if mc, ok := c.Cache.(cache.MemberCache); ok {
											for i := range guild.Members {
												member := guild.Members[i]
												if member.User != nil && member.User.ID != 0 {
													mc.DeleteMember(data.ID, member.User.ID.String())
												}
											}
										}
										if cc, ok := c.Cache.(cache.ChannelCache); ok {
											for i := range guild.GuildChannels {
												cc.DeleteChannel(guild.GuildChannels[i].ID.String())
											}
											for i := range guild.Threads {
												cc.DeleteChannel(guild.Threads[i].ID.String())
											}
										}
										if rc, ok := c.Cache.(cache.RoleCache); ok {
											for i := range guild.Roles {
												rc.DeleteRole(guild.Roles[i].ID.String())
											}
										}
									}
								}
								gc.DeleteGuild(data.ID)
							}
						}
					}
				case "CHANNEL_CREATE", "CHANNEL_UPDATE":
					var ch channels.Channel
					if err := json.Unmarshal(payload.Data, &ch); err == nil && ch.ID != 0 {
						if cc, ok := c.Cache.(cache.ChannelCache); ok {
							cc.SetChannel(ch.ID.String(), &ch)
						}
					}
				case "CHANNEL_DELETE":
					var data struct {
						ID string `json:"id"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.ID != "" {
						if cc, ok := c.Cache.(cache.ChannelCache); ok {
							cc.DeleteChannel(data.ID)
						}
					}
				case "GUILD_UPDATE":
					// GUILD_UPDATE carries the full guild object including
					// roles and owner_id; refresh the cached guild so owner
					// transfers and role changes are visible without a
					// reconnect.
					var guild guilds.Guild
					if err := json.Unmarshal(payload.Data, &guild); err == nil && guild.ID != 0 {
						if gc, ok := c.Cache.(cache.GuildCache); ok {
							gc.SetGuild(guild.ID.String(), &guild)
						}
					}
				case "GUILD_ROLE_CREATE", "GUILD_ROLE_UPDATE":
					// Merge the role into the cached guild's Roles slice so
					// permission resolution sees new and edited roles.
					var data struct {
						GuildID string     `json:"guild_id"`
						Role    roles.Role `json:"role"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.GuildID != "" && data.Role.ID != 0 {
						if gc, ok := c.Cache.(cache.GuildCache); ok {
							if cached, found := gc.GetGuild(data.GuildID); found {
								if guild, ok := cached.(*guilds.Guild); ok {
									merged := false
									for i := range guild.Roles {
										if guild.Roles[i].ID == data.Role.ID {
											guild.Roles[i] = data.Role
											merged = true
											break
										}
									}
									if !merged {
										guild.Roles = append(guild.Roles, data.Role)
									}
									gc.SetGuild(data.GuildID, guild)
								}
							}
						}
						if rc, ok := c.Cache.(cache.RoleCache); ok {
							rc.SetRole(data.Role.ID.String(), &data.Role)
						}
					}
				case "GUILD_ROLE_DELETE":
					// Remove the role from the cached guild's Roles slice so
					// it stops granting permissions immediately.
					var data struct {
						GuildID string `json:"guild_id"`
						RoleID  string `json:"role_id"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.GuildID != "" && data.RoleID != "" {
						if gc, ok := c.Cache.(cache.GuildCache); ok {
							if cached, found := gc.GetGuild(data.GuildID); found {
								if guild, ok := cached.(*guilds.Guild); ok {
									filtered := guild.Roles[:0]
									for i := range guild.Roles {
										if guild.Roles[i].ID.String() != data.RoleID {
											filtered = append(filtered, guild.Roles[i])
										}
									}
									guild.Roles = filtered
									gc.SetGuild(data.GuildID, guild)
								}
							}
						}
						if rc, ok := c.Cache.(cache.RoleCache); ok {
							rc.DeleteRole(data.RoleID)
						}
					}
				case "MESSAGE_DELETE":
					var data struct {
						ID string `json:"id"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.ID != "" {
						if mc, ok := c.Cache.(cache.MessageCache); ok {
							mc.DeleteMessage(data.ID)
						}
					}
				case "MESSAGE_DELETE_BULK":
					var data struct {
						IDs []string `json:"ids"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil {
						if mc, ok := c.Cache.(cache.MessageCache); ok {
							for _, id := range data.IDs {
								if id != "" {
									mc.DeleteMessage(id)
								}
							}
						}
					}
				case "GUILD_MEMBER_ADD":
					var member users.Member
					if err := json.Unmarshal(payload.Data, &member); err == nil && member.User != nil && member.User.ID != 0 {
						if mc, ok := c.Cache.(cache.MemberCache); ok {
							var aux struct {
								GuildID string `json:"guild_id"`
							}
							if err := json.Unmarshal(payload.Data, &aux); err == nil && aux.GuildID != "" {
								mc.SetMember(aux.GuildID, member.User.ID.String(), &member)
							}
						}
					}
				case "GUILD_MEMBER_UPDATE":
					var member users.Member
					if err := json.Unmarshal(payload.Data, &member); err == nil && member.User != nil && member.User.ID != 0 {
						if mc, ok := c.Cache.(cache.MemberCache); ok {
							var aux struct {
								GuildID string `json:"guild_id"`
							}
							if err := json.Unmarshal(payload.Data, &aux); err == nil && aux.GuildID != "" {
								mc.SetMember(aux.GuildID, member.User.ID.String(), &member)
							}
						}
					}
				case "GUILD_MEMBER_REMOVE":
					var data struct {
						GuildID string     `json:"guild_id"`
						User    users.User `json:"user"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.GuildID != "" && data.User.ID != 0 {
						if mc, ok := c.Cache.(cache.MemberCache); ok {
							mc.DeleteMember(data.GuildID, data.User.ID.String())
						}
					}
				case "GUILD_MEMBERS_CHUNK":
					// Hydrate the member cache from a requested member
					// chunk (requested via RequestGuildMembers). Each
					// member carries its guild_id.
					var chunk struct {
						GuildID string         `json:"guild_id"`
						Members []users.Member `json:"members"`
					}
					if err := json.Unmarshal(payload.Data, &chunk); err == nil && chunk.GuildID != "" {
						if mc, ok := c.Cache.(cache.MemberCache); ok {
							for i := range chunk.Members {
								m := chunk.Members[i]
								if m.User == nil || m.User.ID == 0 {
									continue
								}
								mc.SetMember(chunk.GuildID, m.User.ID.String(), &m)
							}
						}
					}
				case "THREAD_CREATE", "THREAD_UPDATE":
					// Threads are channels; cache them like channels so
					// CachedChannel resolves thread IDs too.
					var th channels.Channel
					if err := json.Unmarshal(payload.Data, &th); err == nil && th.ID != 0 {
						if cc, ok := c.Cache.(cache.ChannelCache); ok {
							cc.SetChannel(th.ID.String(), &th)
						}
					}
				case "THREAD_DELETE":
					var data struct {
						ID      string `json:"id"`
						GuildID string `json:"guild_id"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.ID != "" {
						if cc, ok := c.Cache.(cache.ChannelCache); ok {
							cc.DeleteChannel(data.ID)
						}
					}
				case "GUILD_EMOJIS_UPDATE":
					// Refresh the cached guild's emoji array so emoji
					// lookups stay current without a reconnect.
					var data struct {
						GuildID string         `json:"guild_id"`
						Emojis  []emojis.Emoji `json:"emojis"`
					}
					if err := json.Unmarshal(payload.Data, &data); err == nil && data.GuildID != "" {
						if gc, ok := c.Cache.(cache.GuildCache); ok {
							if cached, found := gc.GetGuild(data.GuildID); found {
								if guild, ok := cached.(*guilds.Guild); ok {
									guild.Emojis = data.Emojis
									gc.SetGuild(data.GuildID, guild)
								}
							}
						}
					}
				case "USER_UPDATE":
					// Refresh the cached user (bot's own profile changes).
					var user users.User
					if err := json.Unmarshal(payload.Data, &user); err == nil && user.ID != 0 {
						if uc, ok := c.Cache.(cache.UserCache); ok {
							uc.SetUser(user.ID.String(), &user)
						}
					}
				case "PRESENCE_UPDATE":
					var p struct {
						User    users.User `json:"user"`
						GuildID string     `json:"guild_id"`
						Roles   []string   `json:"roles"`
					}
					if err := json.Unmarshal(payload.Data, &p); err == nil && p.GuildID != "" && p.User.ID != 0 {
						if mc, ok := c.Cache.(cache.MemberCache); ok {
							if cached, found := mc.GetMember(p.GuildID, p.User.ID.String()); found {
								if member, ok := cached.(*users.Member); ok {
									newMember := *member

									if newMember.User != nil {
										newUser := *newMember.User
										if p.User.Username != "" {
											newUser.Username = p.User.Username
										}
										if p.User.Discriminator != "" {
											newUser.Discriminator = p.User.Discriminator
										}
										if p.User.Avatar != nil {
											newUser.Avatar = p.User.Avatar
										}
										newMember.User = &newUser
									}

									if p.Roles != nil {
										newRoles := make([]snowflake.ID, len(p.Roles))
										for i, r := range p.Roles {
											if id, err := snowflake.Parse(r); err == nil {
												newRoles[i] = id
											}
										}
										newMember.Roles = newRoles
									}

									mc.SetMember(p.GuildID, p.User.ID.String(), &newMember)
								}
							}
						}
					}
				}
			}

			// Dispatch the raw data to handlers.
			c.Dispatcher.Dispatch(data)

		case OpcodeHeartbeat:
			// Gateway is requesting an immediate heartbeat.
			if c.Heartbeater != nil {
				if err := c.Heartbeater.sendHeartbeat(); err != nil {
					return err
				}
			}

		case OpcodeReconnect:
			// Gateway wants us to reconnect.
			c.Dispatcher.Dispatch(data)
			return ErrReconnectRequested

		case OpcodeInvalidSession:
			c.Dispatcher.Dispatch(data)
			var resumable bool
			if len(payload.Data) > 0 {
				if err := json.Unmarshal(payload.Data, &resumable); err != nil {
					resumable = false
				}
			}
			if resumable {
				return ErrInvalidSessionResumable
			}
			return ErrInvalidSession

		case OpcodeHello:
			var hello HelloData
			if err := json.Unmarshal(payload.Data, &hello); err != nil {
				return fmt.Errorf("gateway: decode hello: %w", err)
			} else {
				conn := c.getConn()
				if conn == nil {
					return errors.New("gateway: connection is nil")
				}
				if c.Heartbeater != nil {
					c.Heartbeater.Stop()
				}
				c.Heartbeater = NewHeartbeater(conn, time.Duration(hello.HeartbeatInterval)*time.Millisecond)

				go func(hb *Heartbeater, conn Connection) {
					err := hb.Run(ctx)
					if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
						// Forcefully close the connection to trigger a reconnect
						_ = conn.Close()
					}
				}(c.Heartbeater, conn)

				// Automatically Identify or Resume after receiving HELLO
				if session := c.getSession(); session != nil && session.CanResume() {
					if err := c.sendResume(); err != nil {
						return err
					}
				} else {
					if c.IdentifyTracker != nil {
						if err := c.IdentifyTracker.Wait(ctx); err != nil {
							return err
						}
					}
					if err := c.sendIdentify(); err != nil {
						return err
					}
				}
			}
			c.Dispatcher.Dispatch(data)

		case OpcodeHeartbeatACK:
			if c.Heartbeater != nil {
				c.Heartbeater.AckReceived()
			}

		default:
			// Unknown opcode — dispatch the raw data.
			c.Dispatcher.Dispatch(data)
		}
	}
}

// sendIdentify sends an Identify (op 2) payload to the gateway.
func (c *Client) sendIdentify() error {
	identify := Identify{
		Token:        c.token,
		Intents:      c.Intents,
		Shard:        c.Shard,
		Capabilities: c.Capabilities,
		Properties: IdentifyProperties{
			OS:      "linux",
			Browser: "discord.go",
			Device:  "discord.go",
		},
	}

	data, err := json.Marshal(identify)
	if err != nil {
		return err
	}

	payload := GatewayPayload{
		Op:   OpcodeIdentify,
		Data: data,
	}

	return c.Send(context.Background(), payload)
}

// sendResume sends a Resume (op 6) payload to the gateway.
func (c *Client) sendResume() error {
	session := c.getSession()
	if session == nil {
		return ErrInvalidSession
	}

	resume := session.ToResume(c.token)

	data, err := json.Marshal(resume)
	if err != nil {
		return err
	}

	payload := GatewayPayload{
		Op:   OpcodeResume,
		Data: data,
	}

	return c.Send(context.Background(), payload)
}

// applyReadySession records the session state needed to resume after a
// reconnect. Discord's resume_gateway_url is optional in older gateway
// versions, so an empty value falls back to the current connection URL or the
// configured gateway URL.
func (c *Client) applyReadySession(data json.RawMessage) {
	var ready struct {
		SessionID        string `json:"session_id"`
		ResumeGatewayURL string `json:"resume_gateway_url"`
	}
	if err := json.Unmarshal(data, &ready); err != nil {
		return
	}

	session := c.ensureSession()
	session.SetSessionID(ready.SessionID)
	baseURL := c.currentURL
	if baseURL == "" {
		baseURL = c.GatewayURL
	}
	resumeURL := ready.ResumeGatewayURL
	if resumeURL == "" {
		resumeURL = baseURL
	}
	session.SetResumeURL(normalizeResumeURL(resumeURL, baseURL, c.Compressed))
	c.sessionEstablished.Store(true)
}

// extractCloseCode attempts to extract a websocket close code from an error.
func extractCloseCode(err error) (CloseCode, bool) {
	if err == nil {
		return 0, false
	}
	val := reflect.ValueOf(err)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
	}
	if val.Kind() == reflect.Struct {
		field := val.FieldByName("Code")
		if field.IsValid() && field.CanInt() {
			return CloseCode(field.Int()), true
		}
	}
	return 0, false
}
