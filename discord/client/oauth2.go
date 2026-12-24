package client

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tbdsux/minidis/discord"
)

// authorizeURL is where a user authorizes an app.
const authorizeURL = "https://discord.com/oauth2/authorize"

// OAuth2Config is an app's OAuth2 client: see
// https://docs.discord.com/developers/topics/oauth2. AuthorizeURL makes the
// link a user follows, and the Session methods OAuth2Exchange, OAuth2Refresh,
// OAuth2Revoke and OAuth2ClientCredentials call the token endpoints with it.
//
// An access token calls the API as its user through a Session of its own:
//
//	user := client.New("Bearer " + token.AccessToken)
//	me, err := user.CurrentUser(ctx)
type OAuth2Config struct {
	ClientID string

	// ClientSecret never leaves the token endpoints. It can be empty for
	// OAuth2ExchangePKCE, and for OAuth2Refresh if Public Client is enabled for
	// the app in the developer portal.
	ClientSecret string

	// RedirectURI is where Discord sends the user back with a code. It must
	// be one registered for the app. Leave it empty for the bot flow, which
	// returns no code.
	RedirectURI string

	Scopes []string // such as "identify" and "guilds"
}

// AuthorizeOptions are the optional parameters of an authorization URL.
type AuthorizeOptions struct {
	// Prompt is "consent" to ask a user who already authorized the scopes
	// again, or "none" to skip asking them. The bot and webhook.incoming
	// scopes are always asked for.
	Prompt string

	// IntegrationType is where to install the app, with the
	// applications.commands scope: a guild or the user.
	IntegrationType discord.Optional[discord.ApplicationIntegrationType]

	// For the bot scope: the bot's permissions, and the guild selected in
	// the list, which DisableGuildSelect stops the user from changing.
	Permissions        int64
	GuildID            string
	DisableGuildSelect bool

	// Verifier, from OAuth2Verifier, protects the code with PKCE: only
	// OAuth2ExchangePKCE with the same verifier can use it. The URL only has a
	// hash of it. Discord refuses it with the role_connections.write scope.
	Verifier string
}

// OAuth2Verifier returns a new PKCE verifier for AuthorizeOptions.Verifier.
// Make one for each authorization, and keep it with the state until the
// exchange, out of the user's reach.
func OAuth2Verifier() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// AuthorizeURL returns the link that asks a user to authorize the app for
// c.Scopes. state comes back with the code; make it unguessable and tie it
// to the user's browser session, and check it in the redirect to stop
// cross-site request forgery. opts may be nil.
func (c *OAuth2Config) AuthorizeURL(state string, opts *AuthorizeOptions) string {
	q := url.Values{"client_id": {c.ClientID}}
	if len(c.Scopes) > 0 {
		q.Set("scope", strings.Join(c.Scopes, " "))
	}
	if c.RedirectURI != "" || needsCode(c.Scopes) {
		q.Set("response_type", "code")
	}
	set := func(name, value string) {
		if value != "" {
			q.Set(name, value)
		}
	}
	set("redirect_uri", c.RedirectURI)
	set("state", state)

	if opts != nil {
		set("prompt", opts.Prompt)
		if it, ok := opts.IntegrationType.Get(); ok {
			q.Set("integration_type", strconv.Itoa(int(it)))
		}
		if opts.Permissions != 0 {
			q.Set("permissions", strconv.FormatInt(opts.Permissions, 10))
		}
		set("guild_id", opts.GuildID)
		if opts.DisableGuildSelect {
			q.Set("disable_guild_select", "true")
		}
		if opts.Verifier != "" {
			hash := sha256.Sum256([]byte(opts.Verifier))
			q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(hash[:]))
			q.Set("code_challenge_method", "S256")
		}
	}

	// url.Values encodes spaces as "+", which Discord reads as a space too.
	return authorizeURL + "?" + q.Encode()
}

// needsCode reports whether scopes go beyond the bot flow, which makes
// response_type mandatory.
func needsCode(scopes []string) bool {
	for _, s := range scopes {
		if s != "bot" && s != "applications.commands" {
			return true
		}
	}
	return false
}

// OAuth2Exchange trades the code from an authorization redirect for the
// user's access token. Check the redirect's state before calling it.
func (s *Session) OAuth2Exchange(ctx context.Context, c *OAuth2Config, code string) (*discord.OAuth2Token, error) {
	return s.OAuth2ExchangePKCE(ctx, c, code, "")
}

// OAuth2ExchangePKCE is OAuth2Exchange for a code from an authorization URL
// made with AuthorizeOptions.Verifier, which it needs too.
func (s *Session) OAuth2ExchangePKCE(ctx context.Context, c *OAuth2Config, code, verifier string) (*discord.OAuth2Token, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}}
	if c.RedirectURI != "" {
		form.Set("redirect_uri", c.RedirectURI)
	}
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	return s.oauth2Token(ctx, c, form)
}

// OAuth2Refresh trades a refresh token for a new access token. Discord
// returns a new refresh token with it, so store that one.
func (s *Session) OAuth2Refresh(ctx context.Context, c *OAuth2Config, refreshToken string) (*discord.OAuth2Token, error) {
	return s.oauth2Token(ctx, c, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

// OAuth2ClientCredentials returns an access token for the app's owner, or
// for a team-owned app, one limited to the identify and
// applications.commands.update scopes. It asks for c.Scopes and comes
// without a refresh token.
func (s *Session) OAuth2ClientCredentials(ctx context.Context, c *OAuth2Config) (*discord.OAuth2Token, error) {
	form := url.Values{"grant_type": {"client_credentials"}}
	if len(c.Scopes) > 0 {
		form.Set("scope", strings.Join(c.Scopes, " "))
	}
	return s.oauth2Token(ctx, c, form)
}

// OAuth2Revoke revokes an access or refresh token, and with it every token
// of the same authorization.
func (s *Session) OAuth2Revoke(ctx context.Context, c *OAuth2Config, token string) error {
	return s.oauth2Post(ctx, c, "/oauth2/token/revoke", url.Values{"token": {token}}, nil)
}

func (s *Session) oauth2Token(ctx context.Context, c *OAuth2Config, form url.Values) (*discord.OAuth2Token, error) {
	issued := time.Now() // before the request, so that Expiry is never late
	tok := &discord.OAuth2Token{}
	if err := s.oauth2Post(ctx, c, "/oauth2/token", form, tok); err != nil {
		return nil, err
	}
	if tok.ExpiresIn > 0 {
		tok.Expiry = issued.Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	return tok, nil
}

// clientAuthKey carries the Authorization value of a request that the app's
// client credentials authenticate, in place of the session's token. It is
// empty for an app without a secret, whose ID is in the body.
type clientAuthKey struct{}

// oauth2Post sends form to an OAuth2 endpoint, authenticated with HTTP Basic
// as RFC 6749 section 2.3.1 describes, or without a secret, with the client ID
// in the form.
func (s *Session) oauth2Post(ctx context.Context, c *OAuth2Config, path string, form url.Values, out any) error {
	auth := ""
	if c.ClientSecret != "" {
		auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(c.ClientID)+":"+url.QueryEscape(c.ClientSecret)))
	} else {
		form.Set("client_id", c.ClientID)
	}
	ctx = context.WithValue(ctx, clientAuthKey{}, auth)

	err := s.send(ctx, http.MethodPost, path, "application/x-www-form-urlencoded", []byte(form.Encode()), out)

	// OAuth2 errors have the RFC 6749 shape rather than Discord's.
	var e *RESTError
	if errors.As(err, &e) && e.Message == "" {
		var body struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(e.Body, &body) == nil && body.Error != "" {
			e.Message = body.Error
			if body.Description != "" {
				e.Message += ": " + body.Description
			}
		}
	}
	return err
}

// CurrentAuthorization returns what the session's Bearer token was granted:
// its app, scopes and expiry, and with the identify scope, its user.
func (s *Session) CurrentAuthorization(ctx context.Context) (*discord.OAuth2Authorization, error) {
	return fetch[*discord.OAuth2Authorization](ctx, s, "/oauth2/@me")
}

// CurrentUserConnections lists the accounts the session's user linked to
// Discord. It needs a Bearer token with the connections scope.
func (s *Session) CurrentUserConnections(ctx context.Context) ([]*discord.Connection, error) {
	return fetch[[]*discord.Connection](ctx, s, "/users/@me/connections")
}

// CurrentUserGuildMember returns the session's user as a member of a guild. It
// needs a Bearer token with the guilds.members.read scope.
func (s *Session) CurrentUserGuildMember(ctx context.Context, guildID string) (*discord.Member, error) {
	return fetch[*discord.Member](ctx, s, "/users/@me/guilds/"+esc(guildID)+"/member")
}

func roleConnectionPath(appID string) string {
	return "/users/@me/applications/" + esc(appID) + "/role-connection"
}

// CurrentUserRoleConnection returns what an app reports about the session's
// user for its linked roles. It needs a Bearer token for that app with the
// role_connections.write scope.
func (s *Session) CurrentUserRoleConnection(ctx context.Context, appID string) (*discord.ApplicationRoleConnection, error) {
	return fetch[*discord.ApplicationRoleConnection](ctx, s, roleConnectionPath(appID))
}

// CurrentUserRoleConnectionSet replaces what an app reports about the
// session's user for its linked roles. It needs a Bearer token for that app
// with the role_connections.write scope.
func (s *Session) CurrentUserRoleConnectionSet(ctx context.Context, appID string, conn *discord.ApplicationRoleConnection) (*discord.ApplicationRoleConnection, error) {
	return call[*discord.ApplicationRoleConnection](ctx, s, http.MethodPut, roleConnectionPath(appID), conn)
}

// CurrentUserRoleConnectionDelete removes what an app reports about the
// session's user for its linked roles. It needs a Bearer token for that app
// with the role_connections.write scope.
func (s *Session) CurrentUserRoleConnectionDelete(ctx context.Context, appID string) error {
	return s.Request(ctx, http.MethodDelete, roleConnectionPath(appID), nil, nil)
}
