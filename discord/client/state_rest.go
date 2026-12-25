package client

import (
	"context"
	"fmt"

	"github.com/tbdsux/minidis/discord"
)

// The methods below take what Session.State has, and ask Discord for what it
// does not, so that code works whether or not the state has it, and without
// a State at all. What they return may be the state's, so it is read-only.

// GuildCached returns a guild from Session.State, or asks Discord for it if
// the state does not have it or it is unavailable. A guild from Discord has
// its roles, emojis and stickers, but not what only GUILD_CREATE sends, such
// as MemberCount.
func (s *Session) GuildCached(ctx context.Context, guildID string) (*discord.Guild, error) {
	if s.State != nil {
		if g := s.State.Guild(guildID); g != nil && !g.Unavailable {
			return g, nil
		}
	}
	return s.Guild(ctx, guildID)
}

// ChannelCached returns a channel or thread from Session.State, or asks
// Discord for it, as for an archived thread, which the state does not keep. A
// channel the bot cannot view is in the state with its details hidden, marked
// with discord.ChannelFlagObfuscated; asking Discord for it would fail.
func (s *Session) ChannelCached(ctx context.Context, channelID string) (*discord.Channel, error) {
	if s.State != nil {
		if c := s.State.Channel(channelID); c != nil {
			return c, nil
		}
	}
	return s.Channel(ctx, channelID)
}

// GuildRoleCached returns a role from Session.State, or asks Discord for it.
func (s *Session) GuildRoleCached(ctx context.Context, guildID, roleID string) (*discord.Role, error) {
	if s.State != nil {
		if r := s.State.Role(guildID, roleID); r != nil {
			return r, nil
		}
	}
	return s.GuildRole(ctx, guildID, roleID)
}

// GuildMemberCached returns a member from Session.State, or asks Discord for
// it. A copy of a member from Discord is then kept in the state if its
// options keep that member, so that the next call finds it there; the one
// returned is the caller's. One from the state is shared and read-only.
func (s *Session) GuildMemberCached(ctx context.Context, guildID, userID string) (*discord.Member, error) {
	var removals uint64
	if s.State != nil {
		if m := s.State.Member(guildID, userID); m != nil {
			return m, nil
		}
		removals = s.State.memberRemovals(guildID)
	}
	m, err := s.GuildMember(ctx, guildID, userID)
	if err != nil {
		return nil, err
	}
	if s.State != nil {
		s.State.fetchedMember(s.logger(), guildID, m, removals)
	}
	return m, nil
}

// ChannelMessageCached returns a message from Session.State, or asks Discord
// for it.
func (s *Session) ChannelMessageCached(ctx context.Context, channelID, messageID string) (*discord.Message, error) {
	if s.State != nil {
		if m := s.State.Message(channelID, messageID); m != nil {
			return m, nil
		}
	}
	return s.ChannelMessage(ctx, channelID, messageID)
}

// ChannelMemberPermissionsCached computes the permissions of a member in a
// guild channel or thread, as State.Permissions does, getting the channel,
// guild and member it needs with ChannelCached, GuildCached and
// GuildMemberCached. With all of them in the state, it makes no request. For
// another member in a channel the bot cannot view, other than the owner and
// administrators, it asks Discord, which can refuse, as the channel's
// overwrites are hidden from the bot.
func (s *Session) ChannelMemberPermissionsCached(ctx context.Context, channelID, userID string) (int64, error) {
	if s.State != nil {
		if perms, ok := s.State.Permissions(channelID, userID); ok {
			return perms, nil
		}
	}

	c, err := s.ChannelCached(ctx, channelID)
	if err != nil {
		return 0, err
	}
	if c.GuildID == "" {
		return 0, fmt.Errorf("discord: channel %s is not in a guild", channelID)
	}
	hidden := c.Flags&discord.ChannelFlagObfuscated != 0
	if c.IsThread() {
		parent, err := s.ChannelCached(ctx, c.ParentID)
		if err != nil {
			return 0, err
		}
		hidden = hidden || parent.Flags&discord.ChannelFlagObfuscated != 0
		thread := *c
		thread.PermissionOverwrites = parent.PermissionOverwrites
		c = &thread
	}
	g, err := s.GuildCached(ctx, c.GuildID)
	if err != nil {
		return 0, err
	}
	m, err := s.GuildMemberCached(ctx, c.GuildID, userID)
	if err != nil {
		return 0, err
	}
	if hidden && discord.MemberPermissions(g, nil, m) != discord.PermissionAll {
		return s.ChannelMemberPermissions(ctx, channelID, userID)
	}
	return discord.MemberPermissions(g, c, m), nil
}
