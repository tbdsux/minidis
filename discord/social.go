package discord

import "encoding/json"

// LobbyMemberFlagCanLinkLobby is set in LobbyMember.Flags for a member who may
// link a channel to the lobby.
const LobbyMemberFlagCanLinkLobby = 1 << 0

// Lobby is a group of players of a game that uses the Social SDK.
type Lobby struct {
	ID            string            `json:"id"`
	ApplicationID string            `json:"application_id"`
	Metadata      map[string]string `json:"metadata"`
	Members       []*LobbyMember    `json:"members"`
	LinkedChannel *Channel          `json:"linked_channel"`
}

// LobbyMember is a user in a Lobby.
type LobbyMember struct {
	ID             string            `json:"id"` // of the user
	Metadata       map[string]string `json:"metadata"`
	Flags          int               `json:"flags"`
	AdditionalName string            `json:"additional_name"` // such as the name of their character
}

// LobbyParams is the body of a request that creates or changes a lobby. Nil
// fields are left unchanged. Members, up to 25, replace those of a lobby that
// exists; Session.LobbyMembersEdit adds more.
type LobbyParams struct {
	Metadata           map[string]string   `json:"metadata,omitzero"` // up to 1000 characters in all
	Members            []LobbyMemberParams `json:"members,omitzero"`
	IdleTimeoutSeconds int                 `json:"idle_timeout_seconds,omitempty"` // from 5 to 604800
}

// LobbyMemberParams adds or changes a member of a lobby. Unset fields are left
// unchanged.
type LobbyMemberParams struct {
	ID             string            `json:"id,omitempty"`             // of the user; not for Session.LobbyMemberSet
	Metadata       map[string]string `json:"metadata,omitzero"`        // up to 1000 characters in all
	Flags          Optional[int]     `json:"flags,omitzero"`           // LobbyMemberFlagCanLinkLobby; Null takes it away
	AdditionalName Optional[string]  `json:"additional_name,omitzero"` // up to 80 characters; Null removes it

	// Remove takes the member out of the lobby instead. It is only for
	// Session.LobbyMembersEdit.
	Remove bool `json:"remove_member,omitempty"`
}

// LobbyJoinParams is the body of a Create or Join Lobby request. Secret, of up
// to 250 characters, says which lobby to join, or to create if there is none.
type LobbyJoinParams struct {
	Secret             string            `json:"secret"`
	IdleTimeoutSeconds int               `json:"idle_timeout_seconds,omitempty"` // from 5 to 604800
	LobbyMetadata      map[string]string `json:"lobby_metadata,omitzero"`
	MemberMetadata     map[string]string `json:"member_metadata,omitzero"` // of the user who joins
}

// LobbyMessageParams is the body of a Send Lobby Message request.
type LobbyMessageParams struct {
	Content  string            `json:"content"`
	Metadata map[string]string `json:"metadata,omitempty"` // sent along to the game
	Flags    MessageFlags      `json:"flags,omitempty"`
}

// ApplicationIdentity is a user's account in an app's own system, such as a
// game's.
type ApplicationIdentity struct {
	UserID               string `json:"user_id"`       // on Discord
	ProviderType         string `json:"provider_type"` // "NONE" for one made by Session.ApplicationIdentityProfileEdit
	ProviderID           string `json:"provider_id"`   // empty unless it is needed to tell identities apart
	ProviderIssuedUserID string `json:"provider_issued_user_id"`
}

// ApplicationIdentityProfile is what an app stores about a user, which game
// stats widgets show on their Discord profile.
type ApplicationIdentityProfile struct {
	Username string          `json:"username"` // in the app's system
	Metadata json.RawMessage `json:"metadata"` // for the app's own use
	Data     *ProfileData    `json:"data"`
}

// ApplicationIdentityProfileParams is the body of an Update Application
// Identity Profile request. Unset fields are left unchanged, but Data is
// replaced as a whole, so include all of it. It can be up to 10 KB.
type ApplicationIdentityProfileParams struct {
	Username string       `json:"username,omitempty"`
	Data     *ProfileData `json:"data,omitempty"`
}

// ProfileData are the game stats of an ApplicationIdentityProfile.
type ProfileData struct {
	Primary *PrimaryProfileData    `json:"primary,omitempty"`
	Dynamic []*DynamicProfileField `json:"dynamic,omitempty"` // up to 30
}

// ProfileMedia is an image by its public URL.
type ProfileMedia struct {
	URL string `json:"url"`
}

// PrimaryProfileData are the stats that many games have. Use Int and Float64
// for the numbers. A period is, for example, a season.
type PrimaryProfileData struct {
	Season                       string        `json:"season,omitempty"`
	RankName                     string        `json:"rank_name,omitempty"`
	RankImage                    *ProfileMedia `json:"rank_image,omitempty"`
	HighestRank                  string        `json:"highest_rank,omitempty"`
	HighestRankImage             *ProfileMedia `json:"highest_rank_image,omitempty"`
	FeaturedPlayedCharacter      string        `json:"featured_played_character,omitempty"`
	FeaturedPlayedCharacterImage *ProfileMedia `json:"featured_played_character_image,omitempty"`
	PlaytimeHours                *float64      `json:"playtime_hours,omitempty"`
	TotalWins                    *int          `json:"total_wins,omitempty"`
	CurrentPeriodWins            *int          `json:"current_period_wins,omitempty"`
	TotalGames                   *int          `json:"total_games,omitempty"`
	CurrentPeriodGames           *int          `json:"current_period_games,omitempty"`
	TotalKills                   *int          `json:"total_kills,omitempty"`
	CurrentPeriodKills           *int          `json:"current_period_kills,omitempty"`
	TotalAssists                 *int          `json:"total_assists,omitempty"`
	CurrentPeriodAssists         *int          `json:"current_period_assists,omitempty"`
	TotalDeaths                  *int          `json:"total_deaths,omitempty"`
	CurrentPeriodDeaths          *int          `json:"current_period_deaths,omitempty"`
}

// DynamicProfileFieldType is the kind of value a DynamicProfileField has.
type DynamicProfileFieldType int

const (
	DynamicProfileString DynamicProfileFieldType = 1
	DynamicProfileNumber DynamicProfileFieldType = 2
	DynamicProfileMedia  DynamicProfileFieldType = 3
)

// DynamicProfileField is a stat of the app's own.
type DynamicProfileField struct {
	Type DynamicProfileFieldType `json:"type"`
	Name string                  `json:"name"`

	// Value is a string, a number or a ProfileMedia, by Type. A received
	// number is a float64, and received media a map with a "url".
	Value any `json:"value"`
}
