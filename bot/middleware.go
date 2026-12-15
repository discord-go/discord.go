package bot

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/discord-go/discord.go/permissions"
	"github.com/discord-go/discord.go/snowflake"
)

// Validate runs application validation before a command handler. A non-nil
// error is returned to the user as an ephemeral message.
func Validate(check func(*InteractionContext) error) Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if check == nil {
				next(ctx)
				return
			}
			if err := check(ctx); err != nil {
				replyEphemeral(ctx, err.Error())
				return
			}
			next(ctx)
		}
	}
}

// RequirePermissions creates middleware that checks that the invoking member
// has all specified Discord permissions before executing the command.
func RequirePermissions(perms permissions.Permission) Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if ctx.Member == nil {
				replyEphemeral(ctx, "You must use this command in a server.")
				return
			}
			if !ctx.Member.Permissions.HasAll(perms) {
				replyEphemeral(ctx, "You do not have permission to use this command.")
				return
			}
			next(ctx)
		}
	}
}

// RequireAnyPermissions allows a command when the member has at least one of
// the supplied permission bits.
func RequireAnyPermissions(perms permissions.Permission) Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if ctx.Member == nil {
				replyEphemeral(ctx, "You must use this command in a server.")
				return
			}
			if !ctx.Member.Permissions.Has(perms) {
				replyEphemeral(ctx, "You do not have permission to use this command.")
				return
			}
			next(ctx)
		}
	}
}

// RequireBotPermissions checks the permissions Discord granted to the bot for
// the invoking interaction. If the bot's permissions were not included in
// the interaction payload (empty AppPermissions string), the middleware
// fails closed with a message indicating the permissions were unavailable
// rather than that the bot genuinely lacks them.
func RequireBotPermissions(perms permissions.Permission) Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if ctx.AppPermissions == "" {
				replyEphemeral(ctx, "Bot permissions were not provided in this interaction. Ensure the bot has the required permissions and the applications.commands scope.")
				return
			}
			actual, err := strconv.ParseUint(ctx.AppPermissions, 10, 64)
			if err != nil || !permissions.Permission(actual).HasAll(perms) {
				replyEphemeral(ctx, "The bot does not have permission to complete this command.")
				return
			}
			next(ctx)
		}
	}
}

// RequireRole creates middleware that ensures the invoking member has a
// specific role before the command executes.
func RequireRole(roleID snowflake.ID) Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if ctx.Member == nil {
				replyEphemeral(ctx, "You must use this command in a server.")
				return
			}
			for _, role := range ctx.Member.Roles {
				if role == roleID {
					next(ctx)
					return
				}
			}
			replyEphemeral(ctx, "You do not have the required role to use this command.")
		}
	}
}

// RequireAnyRole allows a command when the member has at least one role.
func RequireAnyRole(roleIDs ...snowflake.ID) Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if ctx.Member == nil {
				replyEphemeral(ctx, "You must use this command in a server.")
				return
			}
			for _, memberRole := range ctx.Member.Roles {
				for _, requiredRole := range roleIDs {
					if memberRole == requiredRole {
						next(ctx)
						return
					}
				}
			}
			replyEphemeral(ctx, "You do not have a required role to use this command.")
		}
	}
}

// RequireOwners restricts a command to a configured owner allowlist.
func RequireOwners(ownerIDs ...snowflake.ID) Middleware {
	allowed := make(map[snowflake.ID]struct{}, len(ownerIDs))
	for _, id := range ownerIDs {
		allowed[id] = struct{}{}
	}
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			userID := snowflake.ID(0)
			if u := ctx.User(); u != nil {
				userID = u.ID
			}
			if _, ok := allowed[userID]; !ok {
				replyEphemeral(ctx, "Only a bot owner can use this command.")
				return
			}
			next(ctx)
		}
	}
}

// PrefixGuildOnly restricts a prefix command to guild messages.
func PrefixGuildOnly() PrefixMiddleware {
	return func(next PrefixHandler) PrefixHandler {
		return func(ctx *MessageContext, args []string) {
			if ctx.GuildID == 0 {
				_, _ = ctx.Reply("This command can only be used in a server.")
				return
			}
			next(ctx, args)
		}
	}
}

// RequirePrefixPermissions checks the author's effective permissions,
// computed from cached guild roles and channel overwrites. Configure
// WithCache and the GuildMembers intent for this middleware to resolve
// members; when the data is missing it fails closed.
func RequirePrefixPermissions(perms permissions.Permission) PrefixMiddleware {
	return func(next PrefixHandler) PrefixHandler {
		return func(ctx *MessageContext, args []string) {
			if ctx.GuildID == 0 || ctx.Author == nil || ctx.Bot == nil {
				_, _ = ctx.Reply("You do not have permission to use this command.")
				return
			}
			if !ctx.MemberPermissions().HasAll(perms) {
				_, _ = ctx.Reply("You do not have permission to use this command.")
				return
			}
			next(ctx, args)
		}
	}
}

// GuildOnly restricts a command to guild channels.
func GuildOnly() Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if !ctx.InGuild() {
				replyEphemeral(ctx, "This command can only be used in a server.")
				return
			}
			next(ctx)
		}
	}
}

// OwnerOnly restricts a command to the current guild owner.
func OwnerOnly() Middleware {
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if ctx.Member == nil || !ctx.InGuild() || ctx.Guild == nil || ctx.Member.User == nil {
				replyEphemeral(ctx, "This command can only be used by the server owner.")
				return
			}
			if ctx.Member.User.ID != ctx.Guild.OwnerID {
				replyEphemeral(ctx, "Only the server owner can use this command.")
				return
			}
			next(ctx)
		}
	}
}

// Cooldown allows one invocation per user during the supplied duration. The
// returned middleware is safe to share across commands and bot instances.
func Cooldown(duration time.Duration) Middleware {
	if duration <= 0 {
		return func(next CommandHandler) CommandHandler { return next }
	}
	tracker := newCooldownTracker(duration)
	return func(next CommandHandler) CommandHandler {
		return func(ctx *InteractionContext) {
			if allowed, remaining := tracker.allow(cooldownKey(ctx), time.Now()); !allowed {
				replyEphemeral(ctx, fmt.Sprintf("Please wait %s before using this command again.", remaining.Round(time.Second)))
				return
			}
			next(ctx)
		}
	}
}

// PrefixCooldown limits a prefix command per author and guild.
func PrefixCooldown(duration time.Duration) PrefixMiddleware {
	if duration <= 0 {
		return func(next PrefixHandler) PrefixHandler { return next }
	}
	tracker := newCooldownTracker(duration)
	return func(next PrefixHandler) PrefixHandler {
		return func(ctx *MessageContext, args []string) {
			if allowed, remaining := tracker.allow(prefixCooldownKey(ctx), time.Now()); !allowed {
				_, _ = ctx.Reply(fmt.Sprintf("Please wait %s before using this command again.", remaining.Round(time.Second)))
				return
			}
			next(ctx, args)
		}
	}
}

const maxCooldownEntries = 4096

// cooldownTracker records the last use of each cooldown key. Its map is
// bounded: expired entries are pruned first and, if it is still at the limit,
// the oldest entries are evicted so a long-lived bot cannot grow it forever.
type cooldownTracker struct {
	mu         sync.Mutex
	duration   time.Duration
	lastUsed   map[string]time.Time
	maxEntries int
}

func newCooldownTracker(duration time.Duration) *cooldownTracker {
	return &cooldownTracker{
		duration:   duration,
		lastUsed:   make(map[string]time.Time),
		maxEntries: maxCooldownEntries,
	}
}

// allow reports whether key is outside its cooldown. When allowed it records
// now as the key's last use. remaining is how long the caller must wait when
// not allowed.
func (t *cooldownTracker) allow(key string, now time.Time) (allowed bool, remaining time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, exists := t.lastUsed[key]; exists {
		if elapsed := now.Sub(last); elapsed < t.duration {
			return false, t.duration - elapsed
		}
	}
	t.lastUsed[key] = now
	if len(t.lastUsed) > t.maxEntries {
		t.prune(now)
	}
	return true, 0
}

func (t *cooldownTracker) prune(now time.Time) {
	for key, last := range t.lastUsed {
		if now.Sub(last) >= t.duration {
			delete(t.lastUsed, key)
		}
	}
	for len(t.lastUsed) > t.maxEntries {
		oldestKey := ""
		var oldest time.Time
		first := true
		for key, last := range t.lastUsed {
			if first || last.Before(oldest) {
				oldestKey, oldest, first = key, last, false
			}
		}
		if first {
			return
		}
		delete(t.lastUsed, oldestKey)
	}
}

// prefixCooldownKey hashes the full message content so the cooldown map does
// not retain arbitrarily large message bodies.
func prefixCooldownKey(ctx *MessageContext) string {
	userID := snowflake.ID(0)
	if ctx.Author != nil {
		userID = ctx.Author.ID
	}
	return userID.String() + ":" + ctx.GuildID.String() + ":" + fmt.Sprintf("%x", sha256.Sum256([]byte(ctx.Content)))
}

func cooldownKey(ctx *InteractionContext) string {
	userID := snowflake.ID(0)
	if u := ctx.User(); u != nil {
		userID = u.ID
	}
	return userID.String() + ":" + ctx.GuildID().String() + ":" + ctx.CommandName()
}

func replyEphemeral(ctx *InteractionContext, content string) {
	if err := ctx.ReplyEphemeral(content); err != nil && ctx.Bot != nil {
		ctx.Bot.reportError(err)
	}
}
