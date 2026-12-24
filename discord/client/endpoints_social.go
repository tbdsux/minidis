package client

import (
	"context"
	"net/http"

	"github.com/tbdsux/minidis/discord"
)

// The lobbies, moderation metadata and application identities below are for
// the servers of games that use Discord's Social SDK. They act as the bot,
// except where they need a Session with the Bearer token of a player, granted
// the sdk.social_layer scope.

func lobbyPath(lobbyID string) string { return "/lobbies/" + esc(lobbyID) }

func lobbyMemberPath(lobbyID, userID string) string {
	return lobbyPath(lobbyID) + "/members/" + esc(userID)
}

// LobbyCreate creates a lobby. params may be nil.
func (s *Session) LobbyCreate(ctx context.Context, params *discord.LobbyParams) (*discord.Lobby, error) {
	if params == nil {
		params = &discord.LobbyParams{}
	}
	return call[*discord.Lobby](ctx, s, http.MethodPost, "/lobbies", params)
}

// LobbyJoin adds the session's user to the lobby with a secret, creating it if
// there is none. It needs a Bearer token.
func (s *Session) LobbyJoin(ctx context.Context, params *discord.LobbyJoinParams) (*discord.Lobby, error) {
	return call[*discord.Lobby](ctx, s, http.MethodPut, "/lobbies", params)
}

// Lobby fetches a lobby.
func (s *Session) Lobby(ctx context.Context, lobbyID string) (*discord.Lobby, error) {
	return fetch[*discord.Lobby](ctx, s, lobbyPath(lobbyID))
}

// LobbyEdit changes a lobby.
func (s *Session) LobbyEdit(ctx context.Context, lobbyID string, params *discord.LobbyParams) (*discord.Lobby, error) {
	return call[*discord.Lobby](ctx, s, http.MethodPatch, lobbyPath(lobbyID), params)
}

// LobbyDelete deletes a lobby, if it exists.
func (s *Session) LobbyDelete(ctx context.Context, lobbyID string) error {
	return s.Request(ctx, http.MethodDelete, lobbyPath(lobbyID), nil, nil)
}

// LobbyMemberSet adds a user to a lobby, or changes them if they are in it.
// params may be nil.
func (s *Session) LobbyMemberSet(ctx context.Context, lobbyID, userID string, params *discord.LobbyMemberParams) (*discord.LobbyMember, error) {
	if params == nil {
		params = &discord.LobbyMemberParams{}
	}
	return call[*discord.LobbyMember](ctx, s, http.MethodPut, lobbyMemberPath(lobbyID, userID), params)
}

// LobbyMembersEdit adds, changes and removes up to 25 members of a lobby, and
// returns those it added or changed. Users who are not allowed in the lobby,
// or are in too many, are left out without an error.
func (s *Session) LobbyMembersEdit(ctx context.Context, lobbyID string, members []discord.LobbyMemberParams) ([]*discord.LobbyMember, error) {
	return call[[]*discord.LobbyMember](ctx, s, http.MethodPost, lobbyPath(lobbyID)+"/members/bulk", members)
}

// LobbyMemberRemove removes a user from a lobby, if they are in it.
func (s *Session) LobbyMemberRemove(ctx context.Context, lobbyID, userID string) error {
	return s.Request(ctx, http.MethodDelete, lobbyMemberPath(lobbyID, userID), nil, nil)
}

// LobbyLeave removes the session's user from a lobby. It needs a Bearer token.
func (s *Session) LobbyLeave(ctx context.Context, lobbyID string) error {
	return s.LobbyMemberRemove(ctx, lobbyID, "@me")
}

// LobbyChannelLink links a text channel to a lobby, or unlinks the one it has
// if channelID is empty. It needs the Bearer token of a member with
// discord.LobbyMemberFlagCanLinkLobby.
func (s *Session) LobbyChannelLink(ctx context.Context, lobbyID, channelID string) (*discord.Lobby, error) {
	body := struct {
		ChannelID string `json:"channel_id,omitempty"`
	}{channelID}
	return call[*discord.Lobby](ctx, s, http.MethodPatch, lobbyPath(lobbyID)+"/channel-linking", body)
}

// LobbyInviteCreate creates an invite to the channel linked to a lobby for one
// of its members, and returns its code. It works once, for an hour. An empty
// userID means the session's user, which needs a Bearer token.
func (s *Session) LobbyInviteCreate(ctx context.Context, lobbyID, userID string) (string, error) {
	if userID == "" {
		userID = "@me"
	}
	out, err := call[struct {
		Code string `json:"code"`
	}](ctx, s, http.MethodPost, lobbyMemberPath(lobbyID, userID)+"/invites", nil)
	return out.Code, err
}

// LobbyMessageSend sends a message to a lobby as the session's user, who must
// be in it. It needs a Bearer token.
func (s *Session) LobbyMessageSend(ctx context.Context, lobbyID string, params *discord.LobbyMessageParams) (*discord.LobbyMessage, error) {
	return call[*discord.LobbyMessage](ctx, s, http.MethodPost, lobbyPath(lobbyID)+"/messages", params)
}

// LobbyMessages lists the latest messages of a lobby the session's user is in:
// up to limit (200 at most, Discord's default of 50 when 0). It needs a Bearer
// token.
func (s *Session) LobbyMessages(ctx context.Context, lobbyID string, limit int) ([]*discord.LobbyMessage, error) {
	return fetch[[]*discord.LobbyMessage](ctx, s, new(query).num("limit", limit).on(lobbyPath(lobbyID)+"/messages"))
}

// LobbyMessageModerate attaches metadata to a message of a lobby, such as
// {"action": "hide"}, which Discord passes on to the game to act on: up to 5
// keys of 1024 characters, with values of 2000.
func (s *Session) LobbyMessageModerate(ctx context.Context, lobbyID, messageID string, metadata map[string]string) error {
	return s.Request(ctx, http.MethodPut, lobbyPath(lobbyID)+"/messages/"+esc(messageID)+"/moderation-metadata", metadata, nil)
}

// GameDirectMessageModerate is LobbyMessageModerate for a direct message
// between two players, in either order.
func (s *Session) GameDirectMessageModerate(ctx context.Context, userID1, userID2, messageID string, metadata map[string]string) error {
	path := "/partner-sdk/dms/" + esc(userID1) + "/" + esc(userID2) + "/messages/" + esc(messageID) + "/moderation-metadata"
	return s.Request(ctx, http.MethodPut, path, metadata, nil)
}

func identityProfilePath(appID, userID, externalUserID string) string {
	return appPath(appID) + "/users/" + esc(userID) + "/identities/" + esc(externalUserID) + "/profile"
}

// ApplicationIdentityProfile fetches what the bot's app stores about a user for
// its game stats widgets. externalUserID is the user's ID in the app's own
// system. The user must have authorized the app with the
// application_identities.write scope, for this and the methods below.
func (s *Session) ApplicationIdentityProfile(ctx context.Context, appID, userID, externalUserID string) (*discord.ApplicationIdentityProfile, error) {
	return fetch[*discord.ApplicationIdentityProfile](ctx, s, identityProfilePath(appID, userID, externalUserID))
}

// ApplicationIdentityProfileEdit changes what the bot's app stores about a
// user. The first one for a user links them to externalUserID, and later ones
// must use the same, or that of another of their identities.
func (s *Session) ApplicationIdentityProfileEdit(ctx context.Context, appID, userID, externalUserID string, params *discord.ApplicationIdentityProfileParams) error {
	return s.Request(ctx, http.MethodPatch, identityProfilePath(appID, userID, externalUserID), params, nil)
}

func (s *Session) identities(ctx context.Context, path string) ([]*discord.ApplicationIdentity, error) {
	out, err := fetch[struct {
		Identities []*discord.ApplicationIdentity `json:"identities"`
	}](ctx, s, path)
	return out.Identities, err
}

// UserApplicationIdentities lists the accounts a user has in the bot's app.
func (s *Session) UserApplicationIdentities(ctx context.Context, userID, appID string) ([]*discord.ApplicationIdentity, error) {
	return s.identities(ctx, "/users/"+esc(userID)+"/application-identities/"+esc(appID))
}

// ApplicationIdentities finds the Discord user of an account in the bot's app,
// and lists all of their accounts in it. It is empty if there is none.
// providerID is only needed to tell accounts with the same ID apart.
func (s *Session) ApplicationIdentities(ctx context.Context, appID, providerType, externalUserID, providerID string) ([]*discord.ApplicationIdentity, error) {
	path := appPath(appID) + "/application-identities/" + esc(providerType) + "/" + esc(externalUserID)
	return s.identities(ctx, new(query).str("provider_id", providerID).on(path))
}

// ApplicationIdentityDelete deletes an account of a user in the bot's app, one
// of those UserApplicationIdentities lists, and its profile. Discord refuses to
// delete the last one that links the user to the app.
func (s *Session) ApplicationIdentityDelete(ctx context.Context, appID string, identity *discord.ApplicationIdentity) error {
	path := "/users/" + esc(identity.UserID) + "/application-identities/" + esc(appID) + "/" +
		esc(identity.ProviderType) + "/" + esc(identity.ProviderIssuedUserID) + "/delete"
	body := struct {
		ProviderID string `json:"provider_id,omitempty"`
	}{identity.ProviderID}
	return s.Request(ctx, http.MethodPost, path, body, nil)
}
