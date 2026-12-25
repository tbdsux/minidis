package discord

import "time"

// OAuth2Token is an OAuth2 access token, from an authorization code, a refresh
// token or the client credentials grant. Keep it secret: it lets anyone call
// the API as the user who authorized the app.
type OAuth2Token struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`              // "Bearer"
	ExpiresIn    int    `json:"expires_in"`              // seconds from when it was issued
	RefreshToken string `json:"refresh_token,omitempty"` // empty for client credentials
	Scope        string `json:"scope"`                   // space-separated; bot is never listed

	// Expiry is when the access token expires, set from ExpiresIn when the
	// token is received.
	Expiry time.Time `json:"expiry,omitzero"`

	Guild   *Guild   `json:"guild,omitempty"`   // the guild the bot was added to, with the bot scope
	Webhook *Webhook `json:"webhook,omitempty"` // the webhook created, with the webhook.incoming scope
}

// OAuth2Authorization is what an access token was granted.
type OAuth2Authorization struct {
	Application *Application `json:"application"` // partial
	Scopes      []string     `json:"scopes"`
	Expires     time.Time    `json:"expires"`
	User        *User        `json:"user"` // only with the identify scope
}

// Connection is an account on another service that a user linked to Discord.
type Connection struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Type         string         `json:"type"` // the service, such as "github" or "steam"
	Revoked      bool           `json:"revoked"`
	Integrations []*Integration `json:"integrations"` // partial
	Verified     bool           `json:"verified"`
	FriendSync   bool           `json:"friend_sync"`
	ShowActivity bool           `json:"show_activity"`
	TwoWayLink   bool           `json:"two_way_link"`
	Visibility   int            `json:"visibility"` // 0 for only the user, 1 for everyone
}

// ApplicationRoleConnection is what an app reports about a user for its
// linked roles.
type ApplicationRoleConnection struct {
	PlatformName     string `json:"platform_name,omitempty"`     // up to 50 characters
	PlatformUsername string `json:"platform_username,omitempty"` // up to 100 characters

	// Metadata maps the keys of the app's RoleConnectionMetadata to values
	// of up to 100 characters: "1" or "0" for booleans, ISO 8601 for dates.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// GuildMemberAddParams is the body of an Add Guild Member request.
// AccessToken is the user's, with the guilds.join scope; the others are
// optional and each need the matching permission.
type GuildMemberAddParams struct {
	AccessToken string   `json:"access_token"`
	Nick        string   `json:"nick,omitempty"`
	Roles       []string `json:"roles,omitempty"`
	Mute        bool     `json:"mute,omitempty"`
	Deaf        bool     `json:"deaf,omitempty"`
}

// UserGuildsQuery selects the guilds of the session's user. Shard, from 0 to
// the MaxConcurrency of SessionStartLimit minus 1, limits them to those of one
// shard, and Discord requires it of bots with large bot sharding. It is not
// the number of a gateway shard.
type UserGuildsQuery struct {
	Before string // a guild ID
	After  string // a guild ID
	Limit  int    // up to 200, the default
	Shard  *int
}
