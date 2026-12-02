package lavalink

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func tracks(names ...string) []*Track {
	ts := make([]*Track, len(names))
	for i, n := range names {
		ts[i] = &Track{Encoded: n}
	}
	return ts
}

// names lists the guild's tracks as "a b c".
func names(q *Queue, guildID string) string {
	var s []string
	for _, t := range q.List(guildID) {
		s = append(s, t.Encoded)
	}
	return strings.Join(s, " ")
}

func encoded(t *Track) string {
	if t == nil {
		return "<nil>"
	}
	return t.Encoded
}

func ended(t *Track, reason string) *Event {
	return &Event{Type: TrackEndEvent, GuildID: "g", Track: t, Reason: reason}
}

func TestQueueAdd(t *testing.T) {
	var q Queue
	ts := tracks("a", "b", "c")
	if q.Add("g") || q.guilds["g"] != nil {
		t.Error("Add of no tracks to an empty queue reports start or keeps a queue")
	}
	if !q.Add("g", ts[0]) {
		t.Error("first Add doesn't report start")
	}
	if q.Add("g", ts[1:]...) {
		t.Error("second Add reports start")
	}
	if got := names(&q, "g"); got != "a b c" {
		t.Errorf("List = %q", got)
	}
	if q.Current("g") != ts[0] || q.Current("other") != nil || q.List("other") != nil {
		t.Error("Current or List is wrong")
	}
	l := q.List("g")
	l[0] = nil
	if q.Current("g") != ts[0] {
		t.Error("changing List's slice changed the queue")
	}
}

func TestQueueNext(t *testing.T) {
	for _, tc := range []struct {
		loop          Loop
		reason        string
		want, wantAll string
	}{
		{LoopOff, EndFinished, "b", "b c"},
		{LoopTrack, EndFinished, "a", "a b c"},
		{LoopQueue, EndFinished, "b", "b c a"},
		{LoopOff, EndLoadFailed, "b", "b c"},
		{LoopTrack, EndLoadFailed, "b", "b c"},
		{LoopQueue, EndLoadFailed, "b", "b c"},
		{LoopQueue, EndCleanup, "a", "a b c"},
		{LoopQueue, EndStopped, "<nil>", "a b c"},
		{LoopQueue, EndReplaced, "<nil>", "a b c"},
	} {
		var q Queue
		ts := tracks("a", "b", "c")
		q.Add("g", ts...)
		q.SetLoop("g", tc.loop)
		got := q.Next(ended(&Track{Encoded: "a"}, tc.reason))
		if encoded(got) != tc.want || names(&q, "g") != tc.wantAll {
			t.Errorf("loop %d, %s: Next = %s, queue %q; want %s, %q", tc.loop, tc.reason, encoded(got), names(&q, "g"), tc.want, tc.wantAll)
		}
	}
}

func TestQueueNextEnds(t *testing.T) {
	var q Queue
	q.Add("g", tracks("a", "b")...)
	q.Next(ended(&Track{Encoded: "a"}, EndFinished))
	if got := q.Next(ended(&Track{Encoded: "b"}, EndFinished)); got != nil || q.Current("g") != nil {
		t.Errorf("after the last track: Next = %s, Current = %s", encoded(got), encoded(q.Current("g")))
	}
	// An empty queue, another guild and other events don't play anything.
	if q.Next(ended(nil, EndCleanup)) != nil || q.Next(&Event{Type: TrackEndEvent, GuildID: "x", Reason: EndFinished}) != nil {
		t.Error("Next of an empty or unknown queue returned a track")
	}
	q.Add("g", tracks("c")...)
	if q.Next(&Event{Type: TrackStartEvent, GuildID: "g", Track: &Track{Encoded: "c"}}) != nil {
		t.Error("Next of a TrackStartEvent returned a track")
	}
}

// A track that finishes while a Skip already moved past it must not move the
// queue again.
func TestQueueNextAfterSkip(t *testing.T) {
	var q Queue
	q.Add("g", tracks("a", "b", "c")...)
	if got := q.Skip("g"); encoded(got) != "b" {
		t.Fatalf("Skip = %s", encoded(got))
	}
	if got := q.Next(ended(&Track{Encoded: "a"}, EndFinished)); got != nil {
		t.Errorf("Next after Skip = %s", encoded(got))
	}
	if got := names(&q, "g"); got != "b c" {
		t.Errorf("queue = %q", got)
	}
	// Nor must the cleanup of a lost session's track restart the one after it.
	if got := q.Next(ended(&Track{Encoded: "a"}, EndCleanup)); got != nil {
		t.Errorf("Next of a stale cleanup = %s", encoded(got))
	}
}

// A drained queue is dropped, unless it keeps a Loop.
func TestQueueForgetsEmpty(t *testing.T) {
	var q Queue
	q.SetLoop("g", LoopTrack)
	q.Add("g", tracks("a")...)
	if q.Skip("g") != nil || q.guilds["g"] == nil {
		t.Fatal("a drained queue with a Loop isn't kept")
	}
	q.SetLoop("g", LoopOff)
	q.Add("g", tracks("b")...)
	q.Next(ended(&Track{Encoded: "b"}, EndFinished))
	if q.guilds["g"] != nil {
		t.Error("a drained LoopOff queue is kept")
	}
}

func TestQueueLoop(t *testing.T) {
	var q Queue
	if q.Loop("g") != LoopOff {
		t.Error("Loop of an unknown guild isn't LoopOff")
	}
	q.SetLoop("g", LoopQueue)
	if q.Loop("g") != LoopQueue {
		t.Error("Loop doesn't return what SetLoop set")
	}
}

func TestQueueSkip(t *testing.T) {
	var q Queue
	if q.Skip("g") != nil {
		t.Error("Skip of an empty queue returned a track")
	}
	q.Add("g", tracks("a", "b", "c")...)
	q.SetLoop("g", LoopTrack)
	if got := q.Skip("g"); encoded(got) != "b" || names(&q, "g") != "b c" {
		t.Errorf("LoopTrack: Skip = %s, queue %q", encoded(got), names(&q, "g"))
	}
	q.SetLoop("g", LoopQueue)
	if got := q.Skip("g"); encoded(got) != "c" || names(&q, "g") != "c b" {
		t.Errorf("LoopQueue: Skip = %s, queue %q", encoded(got), names(&q, "g"))
	}
	q.SetLoop("g", LoopOff)
	q.Skip("g")
	if got := q.Skip("g"); got != nil || names(&q, "g") != "" {
		t.Errorf("Skip of the last track = %s, queue %q", encoded(got), names(&q, "g"))
	}
}

func TestQueueRemoveClear(t *testing.T) {
	var q Queue
	q.Add("g", tracks("a", "b", "c")...)
	for _, i := range []int{0, -1, 3} {
		if q.Remove("g", i) != nil {
			t.Errorf("Remove(%d) removed a track", i)
		}
	}
	if got := q.Remove("g", 1); encoded(got) != "b" || names(&q, "g") != "a c" {
		t.Errorf("Remove(1) = %s, queue %q", encoded(got), names(&q, "g"))
	}
	if q.Remove("other", 1) != nil {
		t.Error("Remove of an unknown guild removed a track")
	}
	q.SetLoop("g", LoopTrack)
	q.Clear("g")
	if q.Current("g") != nil {
		t.Error("Clear left a track")
	}
	q.Add("g", tracks("d", "e")...)
	if got := q.Next(ended(&Track{Encoded: "d"}, EndFinished)); encoded(got) != "e" {
		t.Errorf("Clear kept LoopTrack: Next = %s", encoded(got))
	}
}

func TestQueueShuffle(t *testing.T) {
	var q Queue
	q.Shuffle("g") // empty
	ts := tracks("a", "b", "c", "d", "e", "f", "g", "h")
	q.Add("g", ts...)
	moved := false
	for range 20 {
		q.Shuffle("g")
		l := q.List("g")
		if l[0] != ts[0] {
			t.Fatalf("Shuffle moved the current track: %q", names(&q, "g"))
		}
		if !slices.Equal(l, ts) {
			moved = true
		}
		slices.SortFunc(l, func(a, b *Track) int { return strings.Compare(a.Encoded, b.Encoded) })
		if !slices.Equal(l, ts) {
			t.Fatalf("Shuffle lost or added tracks: %q", names(&q, "g"))
		}
	}
	if !moved {
		t.Error("20 Shuffles never changed the order")
	}
}

func TestQueueConcurrent(t *testing.T) {
	var q Queue
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			g := fmt.Sprint(i % 2)
			for j := range 100 {
				q.Add(g, &Track{Encoded: fmt.Sprint(j)})
				q.Shuffle(g)
				q.Next(&Event{Type: TrackEndEvent, GuildID: g, Reason: EndFinished})
				q.Skip(g)
				q.List(g)
				q.Remove(g, 1)
				q.SetLoop(g, Loop(j%3))
			}
		})
	}
	wg.Wait()
}
