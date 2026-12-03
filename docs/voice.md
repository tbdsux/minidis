# Voice and music

minidis plays audio through a separate **audio node**, the way Lavalink works. The bot sends the node commands over HTTP. The node joins the voice channel, decodes the audio and streams it to Discord. Audio work never runs in the bot process, and several bots can share one node.

There are three parts:

| Part | Module | What it is |
| --- | --- | --- |
| `minidis/lavalink` | the core module | The client the bot uses. It speaks the Lavalink v4 protocol, so it also works with Lavalink itself. |
| `minidis/node` | its own module | The audio node: a subset of the Lavalink v4 REST and WebSocket API. It decodes audio with ffmpeg. |
| `minidis/voice` | its own module | The Discord voice connection the node uses: voice gateway v8, UDP and RTP, `aead_aes256_gcm_rtpsize` / `aead_xchacha20_poly1305_rtpsize` encryption, and DAVE end-to-end encryption. |

The node and voice modules are separate so that the core module keeps its one dependency. They need Go 1.26 or newer; the core module needs Go 1.25. The repository's `go.work` asks for Go 1.26 too, so on Go 1.25 build the core module with `GOWORK=off`.

## Running the node

The node needs `ffmpeg` and `ffprobe` on its `PATH`, built with libopus. Most builds have it. For searches and for YouTube, SoundCloud and other sites it also needs [`yt-dlp`](https://github.com/yt-dlp/yt-dlp). Keep yt-dlp up to date (`yt-dlp -U`, or your package manager), because YouTube changes often and old versions stop working.

Install it with Go and run it:

```sh
go install github.com/tbdsux/minidis/node/cmd/minidis-node@latest
MINIDIS_NODE_PASSWORD=secret minidis-node -addr :2333 -local-dir ~/Music
```

In a checkout of the repository, `cd node && go run ./cmd/minidis-node` runs it from source instead. The repository's `go.work` builds it against the `voice` module and the core module in the checkout.

- Every request must send the password as its `Authorization` header.
- The node plays `http(s)` audio URLs, YouTube links, YouTube playlist links (`youtube.com/playlist?list=`; a video link with `&list=` plays its video), SoundCloud sets (`soundcloud.com/user/sets/name`), Bandcamp albums (`name.bandcamp.com/album/name`), links to the other [sites yt-dlp supports](https://github.com/yt-dlp/yt-dlp/blob/master/supportedsites.md), such as SoundCloud, and files inside `-local-dir`. A URL that ffprobe can't read as audio goes to yt-dlp. A SoundCloud set loads track by track, about a second each, because yt-dlp's quick listing of a set has no titles; Bandcamp album tracks have no length. Without `-local-dir`, local files are disabled. Paths that lead outside the directory are refused, including through symlinks.
- Searches return the first 10 results: `ytsearch:` searches YouTube, `ytmsearch:` YouTube Music and `scsearch:` SoundCloud, such as `ytsearch:never gonna give you up`. yt-dlp lists YouTube Music results with only their title, so their artist, length and artwork are unknown.
- The node has all of Lavalink's audio filters: volume, equalizer, karaoke, timescale, tremolo, vibrato, distortion, rotation, channelMix and lowPass. It turns them into ffmpeg filters, so the equalizer and karaoke sound close to Lavalink's but not the same, and values ffmpeg doesn't take are clamped, such as timescale fields to 0.1 to 10. Changing the filters restarts ffmpeg at the track's position. For a link played through yt-dlp, that downloads the track again up to the position.
- The node fetches any URL a bot gives it, so anyone with the password can make it request addresses on its network. Keep the port and the password private.

## Using it from a bot

```go
bot := minidis.New(os.Getenv("TOKEN"))
bot.Session.State = client.NewState(client.StateOptions{VoiceStates: true}) // to find the user's channel

ll := lavalink.New("http://localhost:2333", "secret")
ll.Attach(bot.Session) // before the bot starts

bot.AddCommand(&minidis.Command{
	Name: "play", Description: "Plays a URL.",
	Options: []*discord.ApplicationCommandOption{{
		Type: discord.ApplicationCommandOptionString, Name: "url", Description: "What to play", Required: true,
	}},
	Execute: func(c *minidis.Context) error {
		vs := c.Session.State.VoiceState(c.GuildID, c.Author.ID)
		if vs == nil {
			return c.Reply("Join a voice channel first.")
		}
		c.DeferReply(false)
		track, err := ll.LoadTrack(c, c.String("url"))
		if err != nil {
			return c.Edit("Can't play that: " + err.Error())
		}
		ll.Join(c.GuildID, vs.ChannelID)
		if err := ll.Play(c, c.GuildID, track); err != nil {
			return err
		}
		return c.Edit("Playing **" + track.Info.Title + "**.")
	},
})
```

`Attach` does three things:
- It asks for the voice states intent.
- It opens the node's WebSocket when the bot is ready.
- It forwards Discord's `VOICE_STATE_UPDATE` and `VOICE_SERVER_UPDATE` for the bot to the node.

`Join` only asks Discord to move the bot. The node connects when those events arrive. A track played before that starts once the node is connected.

The player methods all take the guild ID:

| Method | Does |
| --- | --- |
| `LoadTrack(ctx, identifier)` | Resolves a URL, a link to a site yt-dlp supports, a search such as `ytsearch:` (to its first result) or a file name to a `*Track`. Returns `ErrNoMatches` when nothing is found, and an `*Exception` when loading fails. |
| `LoadTracks(ctx, identifier)` | Like `LoadTrack`, but returns every track: all the results of a search, such as to let someone pick one, or all the tracks of a playlist on nodes that have them. |
| `Play(ctx, guild, track)` | Plays the track, replacing the current one. |
| `Stop`, `Pause(…, bool)`, `Seek(…, time.Duration)`, `SetVolume(…, percent)` | Control the player. |
| `SetFilters(ctx, guild, Filters)` | Replaces the player's audio filters, such as `Filters{Timescale: &lavalink.Timescale{Speed: 1.25}}`. `Filters{}` turns them off. |
| `Player(ctx, guild)` | Returns the player's track, position, volume and connection state. |
| `Leave(ctx, guild)` | Leaves the voice channel and destroys the player. |
| `UpdatePlayer(ctx, guild, *UpdatePlayer, noReplace)` | Changes several things in one request, such as a track and its `EndTime`, the position where it finishes. |

## Events and queues

The node keeps no queue. That is the bot's job, as with Lavalink. `OnEvent` receives the node's events:

| Type | When |
| --- | --- |
| `TrackStartEvent` | A track starts playing. |
| `TrackEndEvent` | A track ends. `Reason` is one of `finished`, `loadFailed`, `stopped`, `replaced`, or `cleanup` when the node lost the session it played on. |
| `TrackExceptionEvent` | A track failed. `Exception` says why. |
| `TrackStuckEvent` | No audio for `ThresholdMs` (10 seconds). |
| `WebSocketClosedEvent` | The node's Discord voice connection closed. `Code` is Discord's voice close code. |

Play the next track when `e.MayStartNext()` is true: the track finished or failed to load, not stopped or replaced. `lavalink.Queue` does that for you.

## Queues

`lavalink.Queue` keeps each guild's tracks. The first is the current track, the one playing. It is safe for concurrent use, and its zero value is ready to use:

```go
var q lavalink.Queue
ll.OnEvent(func(e *lavalink.Event) {
	if t := q.Next(e); t != nil {
		ll.Play(ctx, e.GuildID, t)
	}
})

// In /play:
if q.Add(c.GuildID, track) { // the queue was empty
	ll.Play(c, c.GuildID, track)
}
```

`Next` moves to the next track when `MayStartNext` is true, and returns the current track again after an `EndCleanup`, so the bot plays it again on the node's new session. It ignores the end of a track that is no longer current, as when it finished while a `/skip` ran.

| Method | Does |
| --- | --- |
| `Add(guild, tracks...)` | Queues tracks. Reports whether the first of them should start now. |
| `Next(event)` | Returns the track to play after a `TrackEndEvent`, or nil. |
| `Skip(guild)` | Moves past the current track and returns the new one, or nil. Play it, or `Stop` on nil. |
| `Current(guild)`, `List(guild)` | Return the current track and all the tracks, the current one first. |
| `Remove(guild, i)` | Removes the track at index `i` of `List`, but not the current one. |
| `Shuffle(guild)` | Shuffles the tracks after the current one. |
| `SetLoop(guild, loop)` | `LoopOff`, `LoopTrack` plays the track again, `LoopQueue` moves finished tracks to the end. `Skip` and tracks that fail to load move on either way. |
| `Clear(guild)` | Forgets the tracks and the loop, as when the bot leaves. |

[`example/music`](../example/music/main.go) is a bot with a queue and `/play`, `/pause`, `/resume`, `/skip`, `/shuffle`, `/loop` and `/leave`.

## Reconnecting

Connections drop, and both of them recover on their own. That includes connections that go silent without failing, as after a network change: the voice connection counts as dead when Discord stops acknowledging its heartbeats, and the client and the node ping each other.

- **The node's voice connection to Discord.** When it drops, or Discord closes it with 4015 (voice server crashed), the node reconnects and resumes the voice session, up to 5 times in a row. Audio keeps going meanwhile. Other close codes end the connection with a `WebSocketClosedEvent`, such as 4014 when the bot is removed from the channel, or 4006 when the session is no longer valid.
- **The bot's WebSocket to the node.** When it drops, the client reconnects, waiting longer after each failure, up to 30 seconds. The client turns on resuming when it connects, so the node keeps the session's players playing for 60 seconds, queues their events, and sends them once the client is back. Player methods keep working while the client reconnects.

If the node restarted, or the client took longer than 60 seconds, the node starts a new session. The client then sends the node the bot's voice state for each guild again, so the players reconnect to voice, and sends `OnEvent` a `TrackEndEvent` with the reason `EndCleanup` for each track that was playing. `MayStartNext` is false for it: a bot that keeps a queue should play its current track again, as [`example/music`](../example/music/main.go) does.

`Close` turns resuming off and stops reconnecting, so the node ends the players at once.

## End-to-end encryption

Discord has required DAVE, its end-to-end encryption for voice, since March 2026. The node does DAVE with [dave-go](https://github.com/thomas-vilte/dave-go), a pure Go implementation, so it needs no cgo or system libraries. dave-go hasn't had a third-party security audit. `voice.Params.Dave` takes any `godave.SessionCreateFunc`, so another implementation can replace it.

## Not supported yet

- **Sources and filters:** playlists from sites other than YouTube, SoundCloud and Bandcamp, and plugin filters (`pluginFilters`), which the node ignores.
- **Spotify, Apple Music and Deezer** links. These services don't let bots stream their songs, so Lavalink plays them with the [LavaSrc](https://github.com/topi314/LavaSrc) plugin, which finds each song on YouTube. For them, run Lavalink with LavaSrc; `lavalink.Client` works with it unchanged.
- **Receiving audio** from Discord.
- **Track decoding.** Encoded tracks from the minidis node are base64 JSON rather than Lavalink's binary format. Lavalink clients that decode tracks themselves can't read them; clients that treat them as opaque strings work.
- **CPU load:** the node's stats leave out the CPU that ffmpeg and yt-dlp use, and have the system's load only on Linux.
