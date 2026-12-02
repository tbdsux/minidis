package lavalink

import (
	"math/rand/v2"
	"slices"
	"sync"
)

// Loop is what a Queue plays after a track finishes.
type Loop int

const (
	LoopOff   Loop = iota // the next track; the queue ends after the last one
	LoopTrack             // the same track again
	LoopQueue             // the next track; the finished one goes to the end
)

// Queue keeps each guild's tracks: the current one, which is playing, and
// the ones after it. It is safe for concurrent use, and the zero Queue is
// ready to use. The bot plays what Add, Skip and Next say to play:
//
//	ll.OnEvent(func(e *lavalink.Event) {
//		if t := q.Next(e); t != nil {
//			ll.Play(ctx, e.GuildID, t)
//		}
//	})
type Queue struct {
	mu     sync.Mutex
	guilds map[string]*guildQueue
}

type guildQueue struct {
	tracks []*Track // tracks[0] is the current track
	loop   Loop
}

// guild returns the guild's queue, creating it if create is set; else it
// may return nil.
func (q *Queue) guild(guildID string, create bool) *guildQueue {
	g := q.guilds[guildID]
	if g == nil && create {
		if q.guilds == nil {
			q.guilds = map[string]*guildQueue{}
		}
		g = &guildQueue{}
		q.guilds[guildID] = g
	}
	return g
}

// Add queues tracks and reports whether the queue was empty, so that the
// first of them is now the current track and should start playing.
func (q *Queue) Add(guildID string, tracks ...*Track) bool {
	if len(tracks) == 0 {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	g := q.guild(guildID, true)
	start := len(g.tracks) == 0
	g.tracks = append(g.tracks, tracks...)
	return start
}

// Current returns the guild's current track, or nil.
func (q *Queue) Current(guildID string) *Track {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.guild(guildID, false).current()
}

// List returns the guild's tracks, the current one first.
func (q *Queue) List(guildID string) []*Track {
	q.mu.Lock()
	defer q.mu.Unlock()
	if g := q.guild(guildID, false); g != nil {
		return slices.Clone(g.tracks)
	}
	return nil
}

// Remove removes the track at index i of List and returns it. It returns
// nil when i is out of range, or 0: to remove the current track, Skip it.
func (q *Queue) Remove(guildID string, i int) *Track {
	q.mu.Lock()
	defer q.mu.Unlock()
	g := q.guild(guildID, false)
	if g == nil || i < 1 || i >= len(g.tracks) {
		return nil
	}
	t := g.tracks[i]
	g.tracks = slices.Delete(g.tracks, i, i+1)
	return t
}

// Clear removes the guild's tracks and sets its Loop back to LoopOff, as
// when the bot leaves.
func (q *Queue) Clear(guildID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.guilds, guildID)
}

// Shuffle shuffles the tracks after the current one.
func (q *Queue) Shuffle(guildID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if g := q.guild(guildID, false); g != nil && len(g.tracks) > 2 {
		next := g.tracks[1:]
		rand.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
	}
}

// SetLoop sets what the guild plays after a track finishes.
func (q *Queue) SetLoop(guildID string, l Loop) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.guild(guildID, true).loop = l
}

// Loop returns what the guild plays after a track finishes.
func (q *Queue) Loop(guildID string) Loop {
	q.mu.Lock()
	defer q.mu.Unlock()
	if g := q.guild(guildID, false); g != nil {
		return g.loop
	}
	return LoopOff
}

// Skip moves past the current track, even with LoopTrack, and returns the
// new current track, or nil when the queue is empty. With LoopQueue the
// skipped track goes to the end.
func (q *Queue) Skip(guildID string) *Track {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.advance(guildID)
}

// Next updates the queue for an event from the node and returns the track
// to play now, or nil:
//   - When e.MayStartNext, it moves to the next track as the guild's Loop
//     says. A track that failed to load is dropped even with LoopTrack or
//     LoopQueue, so that it isn't retried forever.
//   - After EndCleanup, when the node lost the session the track played on,
//     it keeps the current track, to play it again.
//
// Other events change nothing, and so does the end of a track that is no
// longer the current one, as when it finished while a Skip ran.
func (q *Queue) Next(e *Event) *Track {
	q.mu.Lock()
	defer q.mu.Unlock()
	g := q.guild(e.GuildID, false)
	if g.current() == nil || e.Type != TrackEndEvent {
		return nil
	}
	switch {
	// shortcut: tracks have no ID, so two copies of a track in a row look the same here.
	case e.Track != nil && e.Track.Encoded != g.tracks[0].Encoded:
		return nil
	case e.Reason == EndCleanup:
		return g.tracks[0]
	case !e.MayStartNext():
		return nil
	case e.Reason == EndLoadFailed:
		g.tracks = slices.Delete(g.tracks, 0, 1)
		q.forgetEmpty(e.GuildID)
		return g.current()
	case g.loop == LoopTrack:
		return g.tracks[0]
	}
	return q.advance(e.GuildID)
}

// current returns the current track, or nil; g may be nil.
func (g *guildQueue) current() *Track {
	if g == nil || len(g.tracks) == 0 {
		return nil
	}
	return g.tracks[0]
}

// advance drops the guild's current track, or moves it to the end with
// LoopQueue, and returns the new current track.
func (q *Queue) advance(guildID string) *Track {
	g := q.guild(guildID, false)
	if g.current() == nil {
		return nil
	}
	done := g.tracks[0]
	g.tracks = slices.Delete(g.tracks, 0, 1) // unlike [1:], frees the slot of a dropped track
	if g.loop == LoopQueue {
		g.tracks = append(g.tracks, done)
	}
	q.forgetEmpty(guildID)
	return g.current()
}

// forgetEmpty drops the guild's queue once it holds nothing a new one
// wouldn't, so bots that never Clear don't keep one per guild.
func (q *Queue) forgetEmpty(guildID string) {
	if g := q.guild(guildID, false); g != nil && len(g.tracks) == 0 && g.loop == LoopOff {
		delete(q.guilds, guildID)
	}
}
