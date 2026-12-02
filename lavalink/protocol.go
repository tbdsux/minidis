package lavalink

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Lavalink v4 wire types, shared by this client and the minidis node.

type TrackInfo struct {
	Identifier string  `json:"identifier"`
	IsSeekable bool    `json:"isSeekable"`
	Author     string  `json:"author"`
	Length     int64   `json:"length"` // ms
	IsStream   bool    `json:"isStream"`
	Position   int64   `json:"position"` // ms
	Title      string  `json:"title"`
	URI        *string `json:"uri"`
	ArtworkURL *string `json:"artworkUrl"`
	ISRC       *string `json:"isrc"`
	SourceName string  `json:"sourceName"`
}

// Track is a playable track. Encoded is what the node plays; pass the whole
// Track back to Client.Play.
type Track struct {
	Encoded    string          `json:"encoded"`
	Info       TrackInfo       `json:"info"`
	PluginInfo json.RawMessage `json:"pluginInfo"`
	UserData   json.RawMessage `json:"userData"`
}

// Exception is a node error about a track. It is an error.
type Exception struct {
	Message  string `json:"message"`
	Severity string `json:"severity"` // common, suspicious or fault
	Cause    string `json:"cause"`
}

func (e *Exception) Error() string {
	return fmt.Sprintf("lavalink: %s (%s)", e.Message, e.Severity)
}

// VoiceState is what the node needs from Discord to join a voice channel.
type VoiceState struct {
	Token     string `json:"token"`
	Endpoint  string `json:"endpoint"`
	SessionID string `json:"sessionId"`
	ChannelID string `json:"channelId"`
}

type PlayerState struct {
	Time      int64 `json:"time"`     // unix ms
	Position  int64 `json:"position"` // ms
	Connected bool  `json:"connected"`
	Ping      int64 `json:"ping"` // ms, -1 when not connected
}

type PlayerInfo struct {
	GuildID string      `json:"guildId"`
	Track   *Track      `json:"track"`
	Volume  int         `json:"volume"`
	Paused  bool        `json:"paused"`
	State   PlayerState `json:"state"`
	Voice   VoiceState  `json:"voice"`
	Filters Filters     `json:"filters"`
}

// UpdatePlayer is the body of Client.UpdatePlayer. Nil fields are left as
// they are. To stop the track, use Client.Stop.
type UpdatePlayer struct {
	Track    *UpdateTrack `json:"track,omitempty"`
	Position *int64       `json:"position,omitempty"` // ms
	// EndTime finishes the track at this position in ms, with EndFinished.
	// It applies to the new Track, or else to the playing one; a track
	// played later has none. Client.ClearEndTime removes it.
	EndTime *int64      `json:"endTime,omitempty"`
	Volume  *int        `json:"volume,omitempty"` // 0-1000, 100 is unchanged
	Paused  *bool       `json:"paused,omitempty"`
	Voice   *VoiceState `json:"voice,omitempty"`
	Filters *Filters    `json:"filters,omitempty"` // replaces all the filters
}

// UpdateTrack sets the track by Encoded, or by an Identifier the node loads.
type UpdateTrack struct {
	Encoded    string          `json:"encoded,omitempty"`
	Identifier string          `json:"identifier,omitempty"`
	UserData   json.RawMessage `json:"userData,omitempty"`
}

// Filters are a player's audio filters. Nil fields are off, so Filters{}
// turns them all off.
type Filters struct {
	Volume        *float64                   `json:"volume,omitempty"` // 0 to 5, 1 is unchanged
	Equalizer     []Band                     `json:"equalizer,omitempty"`
	Karaoke       *Karaoke                   `json:"karaoke,omitempty"`
	Timescale     *Timescale                 `json:"timescale,omitempty"`
	Tremolo       *Tremolo                   `json:"tremolo,omitempty"`
	Vibrato       *Vibrato                   `json:"vibrato,omitempty"`
	Distortion    *Distortion                `json:"distortion,omitempty"`
	Rotation      *Rotation                  `json:"rotation,omitempty"`
	ChannelMix    *ChannelMix                `json:"channelMix,omitempty"`
	LowPass       *LowPass                   `json:"lowPass,omitempty"`
	PluginFilters map[string]json.RawMessage `json:"pluginFilters,omitempty"` // by plugin, for Lavalink's plugins
}

// Band is one of the equalizer's 15 bands, from 0 (25 Hz) to 14 (16 kHz).
// Gain is from -0.25, which mutes the band, to 1; 0 leaves it and 0.25
// doubles it.
type Band struct {
	Band int     `json:"band"`
	Gain float64 `json:"gain"`
}

// Karaoke cuts the sound in the center, usually the vocals, but keeps
// MonoLevel of the band FilterWidth Hz wide around FilterBand Hz. A zero
// FilterBand or FilterWidth is left out, so the node takes it as 220 or 100.
type Karaoke struct {
	Level       float64 `json:"level"`     // 0 to 1
	MonoLevel   float64 `json:"monoLevel"` // 0 to 1
	FilterBand  float64 `json:"filterBand,omitempty"`
	FilterWidth float64 `json:"filterWidth,omitempty"`
}

// Timescale changes the speed, the pitch, or the rate (both). Zero fields
// are left out, so the node takes them as 1.
type Timescale struct {
	Speed float64 `json:"speed,omitempty"`
	Pitch float64 `json:"pitch,omitempty"`
	Rate  float64 `json:"rate,omitempty"`
}

// Tremolo makes the volume oscillate. Zero fields are left out, so the node
// takes them as 2 Hz and a depth of 0.5.
type Tremolo struct {
	Frequency float64 `json:"frequency,omitempty"`
	Depth     float64 `json:"depth,omitempty"` // above 0, up to 1
}

// Vibrato makes the pitch oscillate. Zero fields are left out, so the node
// takes them as 2 Hz and a depth of 0.5.
type Vibrato struct {
	Frequency float64 `json:"frequency,omitempty"` // up to 14
	Depth     float64 `json:"depth,omitempty"`     // above 0, up to 1
}

// Distortion sets each sample s to Offset + Scale ×
// (SinOffset + sin(s×SinScale)) × (CosOffset + cos(s×CosScale)) ×
// (TanOffset + tan(s×TanScale)).
type Distortion struct {
	SinOffset float64 `json:"sinOffset"`
	SinScale  float64 `json:"sinScale"`
	CosOffset float64 `json:"cosOffset"`
	CosScale  float64 `json:"cosScale"`
	TanOffset float64 `json:"tanOffset"`
	TanScale  float64 `json:"tanScale"`
	Offset    float64 `json:"offset"`
	Scale     float64 `json:"scale"`
}

// Rotation pans the sound around the listener, RotationHz times a second.
type Rotation struct {
	RotationHz float64 `json:"rotationHz"`
}

// ChannelMix mixes the channels: each factor, 0 to 1, is how much of one
// goes into the other. All 0.5 makes both channels the same.
type ChannelMix struct {
	LeftToLeft   float64 `json:"leftToLeft"`
	LeftToRight  float64 `json:"leftToRight"`
	RightToLeft  float64 `json:"rightToLeft"`
	RightToRight float64 `json:"rightToRight"`
}

// LowPass suppresses high frequencies. Smoothing above 1 turns it on; the
// higher, the lower the frequencies cut.
type LowPass struct {
	Smoothing float64 `json:"smoothing"`
}

// UnmarshalJSON gives the fields a filter leaves out Lavalink's defaults.
func (f *Filters) UnmarshalJSON(b []byte) error {
	type plain Filters
	*f = Filters{}
	if err := json.Unmarshal(b, (*plain)(f)); err != nil {
		return err
	}
	// A struct, not a map, so keys match the fields as loosely as they did above.
	var raw struct{ Karaoke, Timescale, Tremolo, Vibrato, Distortion, ChannelMix, LowPass json.RawMessage }
	json.Unmarshal(b, &raw)
	return errors.Join(
		withDefaults(raw.Karaoke, &f.Karaoke, Karaoke{Level: 1, MonoLevel: 1, FilterBand: 220, FilterWidth: 100}),
		withDefaults(raw.Timescale, &f.Timescale, Timescale{Speed: 1, Pitch: 1, Rate: 1}),
		withDefaults(raw.Tremolo, &f.Tremolo, Tremolo{Frequency: 2, Depth: 0.5}),
		withDefaults(raw.Vibrato, &f.Vibrato, Vibrato{Frequency: 2, Depth: 0.5}),
		withDefaults(raw.Distortion, &f.Distortion, Distortion{SinScale: 1, CosScale: 1, TanScale: 1, Scale: 1}),
		withDefaults(raw.ChannelMix, &f.ChannelMix, ChannelMix{LeftToLeft: 1, RightToRight: 1}),
		withDefaults(raw.LowPass, &f.LowPass, LowPass{Smoothing: 20}),
	)
}

// withDefaults decodes b over def into *dst, if *dst was set from b.
func withDefaults[T any](b json.RawMessage, dst **T, def T) error {
	if *dst == nil {
		return nil
	}
	*dst = &def
	return json.Unmarshal(b, *dst)
}

type Stats struct {
	Players        int   `json:"players"`
	PlayingPlayers int   `json:"playingPlayers"`
	Uptime         int64 `json:"uptime"` // ms
	Memory         struct {
		Free       uint64 `json:"free"`
		Used       uint64 `json:"used"`
		Allocated  uint64 `json:"allocated"`
		Reservable uint64 `json:"reservable"`
	} `json:"memory"`
	CPU struct {
		Cores        int     `json:"cores"`
		SystemLoad   float64 `json:"systemLoad"`
		LavalinkLoad float64 `json:"lavalinkLoad"`
	} `json:"cpu"`
	FrameStats any `json:"frameStats"`
}

// Event types.
const (
	TrackStartEvent      = "TrackStartEvent"
	TrackEndEvent        = "TrackEndEvent"
	TrackExceptionEvent  = "TrackExceptionEvent"
	TrackStuckEvent      = "TrackStuckEvent"
	WebSocketClosedEvent = "WebSocketClosedEvent"
)

// Track end reasons. MayStartNext tells which ones leave the player free
// for the next track of a queue.
const (
	EndFinished   = "finished"
	EndLoadFailed = "loadFailed"
	EndStopped    = "stopped"
	EndReplaced   = "replaced"
	EndCleanup    = "cleanup"
)

// Event is a player event from the node. Which fields are set depends on Type.
type Event struct {
	Type    string `json:"type"`
	GuildID string `json:"guildId"`
	Track   *Track `json:"track"`

	Reason      string     `json:"reason"`      // TrackEndEvent and WebSocketClosedEvent
	Exception   *Exception `json:"exception"`   // TrackExceptionEvent
	ThresholdMs int64      `json:"thresholdMs"` // TrackStuckEvent
	Code        int        `json:"code"`        // WebSocketClosedEvent: Discord's voice close code
	ByRemote    bool       `json:"byRemote"`    // WebSocketClosedEvent
}

// MayStartNext reports a TrackEndEvent after which a queue should play its
// next track: the track finished or failed to load.
func (e *Event) MayStartNext() bool {
	return e.Type == TrackEndEvent && (e.Reason == EndFinished || e.Reason == EndLoadFailed)
}
