// Command music is a music bot that plays through an audio node: the
// minidis node (in the node module: cd node && go run ./cmd/minidis-node) or Lavalink. The node joins
// voice and plays; the bot only sends it commands and keeps the queue.
//
//	cd node && MINIDIS_NODE_PASSWORD=secret go run ./cmd/minidis-node -local-dir ~/Music
//	TOKEN=... GUILD=... NODE_URL=http://localhost:2333 NODE_PASSWORD=secret go run ./example/music
//
// Then, in a voice channel, /play never gonna give you up (a YouTube search),
// /play https://youtu.be/..., /play https://example.com/song.mp3 or /play song.mp3
// (a file in the node's -local-dir).
package main

import (
	"cmp"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tbdsux/minidis"
	"github.com/tbdsux/minidis/discord"
	"github.com/tbdsux/minidis/discord/client"
	"github.com/tbdsux/minidis/lavalink"
)

func main() {
	bot := minidis.New(os.Getenv("TOKEN"))
	bot.SetGuilds(os.Getenv("GUILD"))
	// The voice states tell which channel the person running /play is in.
	bot.Session.State = client.NewState(client.StateOptions{VoiceStates: true})

	ll := lavalink.New(cmp.Or(os.Getenv("NODE_URL"), "http://localhost:2333"), os.Getenv("NODE_PASSWORD"))
	ll.Attach(bot.Session)

	var q lavalink.Queue
	ll.OnEvent(func(e *lavalink.Event) {
		if e.Type == lavalink.TrackExceptionEvent {
			log.Printf("guild %s: %s failed: %v", e.GuildID, e.Track.Info.Title, e.Exception)
		}
		// The next track when one finished, or the same one again when the node
		// restarted or dropped the session.
		if t := q.Next(e); t != nil {
			// Handlers run on the client's reading goroutine: don't let a stalled node hold it.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := ll.Play(ctx, e.GuildID, t); err != nil {
				log.Printf("guild %s: play %s: %v", e.GuildID, t.Info.Title, err)
				q.Clear(e.GuildID) // else the queue waits on a track that isn't playing
			}
		}
	})

	bot.AddCommand(&minidis.Command{
		Name:        "play",
		Description: "Plays a YouTube search, a URL or a file on the node, or queues it.",
		Options: []*discord.ApplicationCommandOption{{
			Type: discord.ApplicationCommandOptionString, Name: "track", Description: "Words to search YouTube for, a link or a file name", Required: true,
		}},
		Execute: func(c *minidis.Context) error {
			vs := c.Session.State.VoiceState(c.GuildID, c.Author.ID)
			if c.GuildID == "" || vs == nil || vs.ChannelID == "" {
				return c.ReplyWith(minidis.Message{Content: "Join a voice channel first.", Ephemeral: true})
			}
			// Loading a URL can take longer than Discord's 3 seconds to reply.
			if err := c.DeferReply(false); err != nil {
				return err
			}
			query := c.String("track")
			if !strings.Contains(query, "://") && filepath.Ext(query) == "" {
				query = "ytsearch:" + query // words, not a link or a file name
			}
			track, err := ll.LoadTrack(c, query)
			if err != nil {
				return c.Edit("Can't play that: " + err.Error())
			}
			if err := ll.Join(c.GuildID, vs.ChannelID); err != nil {
				return err
			}
			if !q.Add(c.GuildID, track) {
				return c.Edit("Queued **" + track.Info.Title + "**.")
			}
			if err := ll.Play(c, c.GuildID, track); err != nil {
				q.Clear(c.GuildID)
				return err
			}
			return c.Edit("Playing **" + track.Info.Title + "**.")
		},
	})

	bot.AddCommand(&minidis.Command{
		Name:        "loop",
		Description: "Repeats the track or the queue.",
		Options: []*discord.ApplicationCommandOption{{
			Type: discord.ApplicationCommandOptionInteger, Name: "mode", Description: "What to repeat", Required: true,
			Choices: []*discord.ApplicationCommandOptionChoice{
				{Name: "off", Value: lavalink.LoopOff}, {Name: "track", Value: lavalink.LoopTrack}, {Name: "queue", Value: lavalink.LoopQueue},
			},
		}},
		Execute: func(c *minidis.Context) error {
			q.SetLoop(c.GuildID, lavalink.Loop(c.Int("mode")))
			return c.Reply("Loop set.")
		},
	})

	for _, cmd := range []struct {
		name, description, reply string
		run                      func(ctx context.Context, guildID string) error
	}{
		{"pause", "Pauses the music.", "Paused.", func(ctx context.Context, g string) error { return ll.Pause(ctx, g, true) }},
		{"resume", "Resumes the music.", "Resumed.", func(ctx context.Context, g string) error { return ll.Pause(ctx, g, false) }},
		{"skip", "Plays the next track in the queue.", "Skipped.", func(ctx context.Context, g string) error {
			if t := q.Skip(g); t != nil {
				if err := ll.Play(ctx, g, t); err != nil {
					q.Clear(g) // as in /play: a current track that never played would block the queue
					return err
				}
				return nil
			}
			return ll.Stop(ctx, g)
		}},
		{"shuffle", "Shuffles the queue.", "Shuffled.", func(_ context.Context, g string) error { q.Shuffle(g); return nil }},
		{"leave", "Stops and leaves the voice channel.", "Bye!", func(ctx context.Context, g string) error {
			q.Clear(g)
			return ll.Leave(ctx, g)
		}},
	} {
		bot.AddCommand(&minidis.Command{
			Name:        cmd.name,
			Description: cmd.description,
			Execute: func(c *minidis.Context) error {
				if err := cmd.run(c, c.GuildID); err != nil {
					return c.ReplyWith(minidis.Message{Content: "Can't do that: " + err.Error(), Ephemeral: true})
				}
				return c.Reply(cmd.reply)
			},
		})
	}

	err := bot.Start()
	ll.Close() // ends the node's players now, rather than after its resume timeout
	if err != nil {
		log.Fatalln("Bot stopped with an error:", err)
	}
}
