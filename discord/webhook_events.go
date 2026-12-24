package discord

import (
	"encoding/json"
	"fmt"
	"time"
)

// WebhookEventPayloadType is the kind of a WebhookEventPayload.
type WebhookEventPayloadType int

const (
	// WebhookEventPayloadPing checks that the Webhook Events URL works.
	WebhookEventPayloadPing WebhookEventPayloadType = 0

	// WebhookEventPayloadEvent carries an Event.
	WebhookEventPayloadEvent WebhookEventPayloadType = 1
)

// WebhookEventPayload is a request Discord sends to the app's Webhook Events
// URL.
type WebhookEventPayload struct {
	Version       int                     `json:"version"` // 1
	ApplicationID string                  `json:"application_id"`
	Type          WebhookEventPayloadType `json:"type"`
	Event         *WebhookEvent           `json:"event"` // not set on a ping
}

// WebhookEvent is an event sent to the app's Webhook Events URL.
type WebhookEvent struct {
	// Type is the name of the event, such as "APPLICATION_AUTHORIZED".
	Type string `json:"type"`

	// Timestamp is when the event happened, in ISO 8601. Discord sends it
	// without a time zone.
	Timestamp string `json:"timestamp"`

	// Data is a pointer to the event type of this package named after Type,
	// such as *ApplicationAuthorized or *EntitlementCreate. It is the raw
	// json.RawMessage for event types this package does not know.
	Data any `json:"-"`
}

// UnmarshalJSON decodes Data according to the event type.
func (e *WebhookEvent) UnmarshalJSON(data []byte) error {
	type alias WebhookEvent
	aux := struct {
		*alias
		Data json.RawMessage `json:"data"`
	}{alias: (*alias)(e)}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	var d any
	switch e.Type {
	case "APPLICATION_AUTHORIZED":
		d = &ApplicationAuthorized{}
	case "APPLICATION_DEAUTHORIZED":
		d = &ApplicationDeauthorized{}
	case "ENTITLEMENT_CREATE":
		d = &EntitlementCreate{}
	case "ENTITLEMENT_UPDATE":
		d = &EntitlementUpdate{}
	case "ENTITLEMENT_DELETE":
		d = &EntitlementDelete{}
	case "LOBBY_MESSAGE_CREATE":
		d = &LobbyMessageCreate{}
	case "LOBBY_MESSAGE_UPDATE":
		d = &LobbyMessageUpdate{}
	case "LOBBY_MESSAGE_DELETE":
		d = &LobbyMessageDelete{}
	case "GAME_DIRECT_MESSAGE_CREATE":
		d = &GameDirectMessageCreate{}
	case "GAME_DIRECT_MESSAGE_UPDATE":
		d = &GameDirectMessageUpdate{}
	case "GAME_DIRECT_MESSAGE_DELETE":
		d = &GameDirectMessageDelete{}
	default:
		e.Data = aux.Data
		return nil
	}

	if jsonNull(aux.Data) {
		return nil
	}
	if err := json.Unmarshal(aux.Data, d); err != nil {
		return fmt.Errorf("discord: decode %s webhook event: %w", e.Type, err)
	}
	e.Data = d
	return nil
}

// ApplicationAuthorized is the APPLICATION_AUTHORIZED webhook event: a user
// added the app to a guild or to their account.
type ApplicationAuthorized struct {
	IntegrationType *ApplicationIntegrationType `json:"integration_type"`
	User            *User                       `json:"user"`
	Scopes          []string                    `json:"scopes"`
	Guild           *Guild                      `json:"guild"` // for a guild install
}

// ApplicationDeauthorized is the APPLICATION_DEAUTHORIZED webhook event: a
// user removed the app from their account.
type ApplicationDeauthorized struct {
	User *User `json:"user"`
}

// LobbyMessage is a message in a lobby of the Social SDK.
type LobbyMessage struct {
	ID            string            `json:"id"`
	Type          MessageType       `json:"type"`
	Content       string            `json:"content"`
	LobbyID       string            `json:"lobby_id"`
	ChannelID     string            `json:"channel_id"`
	Author        *User             `json:"author"`
	Metadata      map[string]string `json:"metadata"`
	Flags         MessageFlags      `json:"flags"`
	ApplicationID string            `json:"application_id"` // during an active Social SDK session

	// LobbyMember only has the author's AdditionalName, and is nil without one.
	LobbyMember *LobbyMember `json:"lobby_member"`

	// ModerationMetadata is what Session.LobbyMessageModerate set.
	ModerationMetadata map[string]string `json:"moderation_metadata"`
}

// LobbyMessageCreate is the LOBBY_MESSAGE_CREATE webhook event.
type LobbyMessageCreate struct {
	*LobbyMessage
}

// LobbyMessageUpdate is the LOBBY_MESSAGE_UPDATE webhook event.
type LobbyMessageUpdate struct {
	*LobbyMessage
	Timestamp       time.Time  `json:"timestamp"`
	EditedTimestamp *time.Time `json:"edited_timestamp"`
}

// LobbyMessageDelete is the LOBBY_MESSAGE_DELETE webhook event.
type LobbyMessageDelete struct {
	ID      string `json:"id"`
	LobbyID string `json:"lobby_id"`
}

// GameDirectMessage is a direct message sent while at least one of the users
// is in an active Social SDK session.
type GameDirectMessage struct {
	*Message
	LobbyID     string   `json:"lobby_id"`     // in a linked channel
	Channel     *Channel `json:"channel"`      // with its Recipients
	RecipientID string   `json:"recipient_id"` // undocumented; in Discord's GAME_DIRECT_MESSAGE_UPDATE example
}

// GameDirectMessageCreate is the GAME_DIRECT_MESSAGE_CREATE webhook event.
type GameDirectMessageCreate struct {
	*GameDirectMessage
}

// GameDirectMessageUpdate is the GAME_DIRECT_MESSAGE_UPDATE webhook event.
type GameDirectMessageUpdate struct {
	*GameDirectMessage
}

// GameDirectMessageDelete is the GAME_DIRECT_MESSAGE_DELETE webhook event.
type GameDirectMessageDelete struct {
	*GameDirectMessage
}
