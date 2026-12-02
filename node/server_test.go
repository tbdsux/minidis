package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tbdsux/minidis/voice"
)

// fakeSource: "short" plays 3 frames, "long" never ends, "stuck" never
// yields, "fail" can't open, "bad" can't load, "nope" is unsupported.
type fakeSource struct{ opens chan string }

func (f *fakeSource) Load(_ context.Context, id string) (TrackInfo, error) {
	switch id {
	case "bad":
		return TrackInfo{}, errors.New("probe failed")
	case "nope":
		return TrackInfo{}, ErrUnsupported
	}
	return TrackInfo{Identifier: id, Title: id, Length: 60000, IsSeekable: true, SourceName: "fake"}, nil
}

// Search answers "find:q" with q-1 and q-2, and "find:none" with nothing.
func (f *fakeSource) Search(_ context.Context, id string) ([]TrackInfo, error) {
	q, ok := strings.CutPrefix(id, "find:")
	switch {
	case !ok:
		return nil, ErrUnsupported
	case q == "none":
		return nil, nil
	case q == "broken":
		return nil, errors.New("search failed")
	}
	return []TrackInfo{{Identifier: q + "-1", Title: q + "-1"}, {Identifier: q + "-2", Title: q + "-2"}}, nil
}

// LoadPlaylist answers "list:q" with playlist q, whose tracks Search finds for "find:q".
func (f *fakeSource) LoadPlaylist(ctx context.Context, id string) (string, []TrackInfo, error) {
	q, ok := strings.CutPrefix(id, "list:")
	if !ok {
		return "", nil, ErrUnsupported
	}
	infos, err := f.Search(ctx, "find:"+q)
	return q, infos, err
}

// Open records "id@position vVolume", and the filters as JSON when there are some.
func (f *fakeSource) Open(ctx context.Context, info TrackInfo, pos time.Duration, volume int, filters Filters) (FrameReader, error) {
	open := fmt.Sprintf("%s@%d v%d", info.Identifier, pos.Milliseconds(), volume)
	if b, _ := json.Marshal(filters); string(b) != "{}" {
		open += " " + string(b)
	}
	f.opens <- open
	switch info.Identifier {
	case "fail":
		return nil, errors.New("cannot open")
	case "short":
		return &fakeReader{left: 3}, nil
	case "stuck":
		return &fakeReader{block: make(chan struct{})}, nil
	}
	return &fakeReader{left: -1}, nil
}

type fakeReader struct {
	left  int
	block chan struct{}
	once  sync.Once
}

func (r *fakeReader) ReadFrame() ([]byte, error) {
	if r.block != nil {
		<-r.block
		return nil, io.EOF
	}
	if r.left == 0 {
		return nil, io.EOF
	}
	r.left--
	return []byte("frame"), nil
}

func (r *fakeReader) Close() error {
	if r.block != nil {
		r.once.Do(func() { close(r.block) })
	}
	return nil
}

type fakeConn struct {
	frames   chan []byte
	speaking chan bool
	done     chan struct{}
	once     sync.Once
	err      error
}

func newFakeConn() *fakeConn {
	return &fakeConn{frames: make(chan []byte, 1000), speaking: make(chan bool, 100), done: make(chan struct{})}
}

func (c *fakeConn) WriteOpus(f []byte) error { c.frames <- f; return nil }
func (c *fakeConn) Speaking(on bool) error   { c.speaking <- on; return nil }
func (c *fakeConn) Ping() int64              { return 7 }
func (c *fakeConn) Done() <-chan struct{}    { return c.done }
func (c *fakeConn) Err() error               { return c.err }
func (c *fakeConn) Close() error             { c.closeWith(nil); return nil }
func (c *fakeConn) closeWith(err error)      { c.once.Do(func() { c.err = err; close(c.done) }) }

type harness struct {
	t      *testing.T
	node   *Server
	url    string
	ws     *websocket.Conn
	sid    string
	src    *fakeSource
	dials  chan voice.Params
	conns  chan *fakeConn
	dialFn func() (VoiceConn, error)
}

// newHarness starts a node, applying opts before it serves, and connects.
func newHarness(t *testing.T, opts ...func(*Server)) *harness {
	h := &harness{t: t, src: &fakeSource{opens: make(chan string, 100)},
		dials: make(chan voice.Params, 10), conns: make(chan *fakeConn, 10)}
	h.dialFn = func() (VoiceConn, error) {
		c := newFakeConn()
		h.conns <- c
		return c, nil
	}
	h.node = New(Config{
		Password: "pw", Source: h.src,
		Dial: func(_ context.Context, p voice.Params) (VoiceConn, error) {
			h.dials <- p
			return h.dialFn()
		},
		StuckThreshold: 100 * time.Millisecond, PlayerUpdateInterval: 30 * time.Millisecond, StatsInterval: time.Hour,
		Logger: slog.New(slog.DiscardHandler),
	})
	for _, o := range opts {
		o(h.node)
	}
	srv := httptest.NewServer(h.node)
	t.Cleanup(srv.Close)
	h.url = srv.URL

	if ready := h.connect(""); ready["resumed"] != false {
		t.Fatalf("ready = %v", ready)
	}
	return h
}

// connect opens the WebSocket, resuming sessionID if set, and returns the
// ready message.
func (h *harness) connect(sessionID string) map[string]any {
	h.t.Helper()
	hdr := http.Header{"Authorization": {"pw"}, "User-Id": {"555"}, "Client-Name": {"test/1"}}
	if sessionID != "" {
		hdr.Set("Session-Id", sessionID)
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.url, "http")+"/v4/websocket", hdr)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { ws.Close() })
	h.ws = ws
	ready := h.next("ready")
	h.sid = ready["sessionId"].(string)
	return ready
}

// next reads WebSocket messages until one with op (or event type) want.
func (h *harness) next(want string) map[string]any {
	h.t.Helper()
	for {
		h.ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m map[string]any
		if err := h.ws.ReadJSON(&m); err != nil {
			h.t.Fatalf("waiting for %s: %v", want, err)
		}
		if m["op"] == want || m["type"] == want {
			return m
		}
		if m["op"] == "event" {
			h.t.Fatalf("got event %v while waiting for %s", m["type"], want)
		}
	}
}

func (h *harness) do(method, path string, body any) (int, map[string]any) {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.url+path, r)
	req.Header.Set("Authorization", "pw")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (h *harness) patch(body any) map[string]any {
	h.t.Helper()
	code, out := h.do("PATCH", "/v4/sessions/"+h.sid+"/players/42", body)
	if code != 200 {
		h.t.Fatalf("PATCH = %d %v", code, out)
	}
	return out
}

func (h *harness) wantOpen(want string) {
	h.t.Helper()
	select {
	case got := <-h.src.opens:
		if got != want {
			h.t.Fatalf("open = %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		h.t.Fatalf("no open, want %q", want)
	}
}

func encoded(id string) string { return newTrack(TrackInfo{Identifier: id}).Encoded }

var testVoice = map[string]any{"token": "tok", "endpoint": "ep.discord.media", "sessionId": "vs", "channelId": "99"}

// join connects voice and returns the fake connection.
func (h *harness) join() *fakeConn {
	h.t.Helper()
	h.patch(map[string]any{"voice": testVoice})
	p := <-h.dials
	if p.UserID != "555" || p.GuildID != "42" || p.ChannelID != "99" || p.SessionID != "vs" || p.Token != "tok" || p.Endpoint != "ep.discord.media" {
		h.t.Fatalf("dial params = %+v", p)
	}
	c := <-h.conns
	for h.next("playerUpdate")["state"].(map[string]any)["connected"] != true {
	}
	return c
}

func TestAuth(t *testing.T) {
	h := newHarness(t)
	resp, _ := http.Get(h.url + "/v4/info")
	if resp.StatusCode != 401 {
		t.Fatalf("no password = %d", resp.StatusCode)
	}
	if _, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.url, "http")+"/v4/websocket",
		http.Header{"Authorization": {"wrong"}, "User-Id": {"1"}}); err == nil {
		t.Fatal("websocket with wrong password connected")
	}
	if code, info := h.do("GET", "/v4/info", nil); code != 200 || info["version"].(map[string]any)["major"] != 4.0 {
		t.Fatalf("info = %d %v", code, info)
	}
	if code, st := h.do("GET", "/v4/stats", nil); code != 200 || st["players"] != 0.0 {
		t.Fatalf("stats = %d %v", code, st)
	}
	if code, _ := h.do("GET", "/v4/sessions/nope/players", nil); code != 404 {
		t.Fatalf("unknown session = %d", code)
	}
}

func TestCPULoad(t *testing.T) {
	busy, total := parseProcStat([]byte("cpu  100 20 30 800 50 0 0 0 7 0\ncpu0 1 2 3 4 5\n"))
	if busy != 150 || total != 1000 {
		t.Errorf("busy, total = %d, %d; want 150, 1000 without idle, iowait and guest", busy, total)
	}
	if busy, total := parseProcStat([]byte("intr 1 2 3 4 5")); busy != 0 || total != 0 {
		t.Errorf("no cpu line = %d, %d", busy, total)
	}

	s := New(Config{})
	s.cpu.at = s.cpu.at.Add(-time.Second)
	for start := time.Now(); time.Since(start) < 50*time.Millisecond; {
	}
	st := s.stats()
	if processCPU() > 0 && (st.CPU.LavalinkLoad <= 0 || st.CPU.LavalinkLoad > 1) {
		t.Errorf("node load = %v, want some after busy work", st.CPU.LavalinkLoad)
	}
	if st.CPU.SystemLoad < 0 || st.CPU.SystemLoad > 1 {
		t.Errorf("system load = %v", st.CPU.SystemLoad)
	}
	if again := s.stats(); again.CPU != st.CPU {
		t.Errorf("stats a moment later = %+v, want the same loads as %+v", again.CPU, st.CPU)
	}
}

func TestLoadAndDecode(t *testing.T) {
	h := newHarness(t)
	_, res := h.do("GET", "/v4/loadtracks?identifier=song", nil)
	if res["loadType"] != "track" {
		t.Fatalf("load = %v", res)
	}
	track := res["data"].(map[string]any)
	if track["info"].(map[string]any)["title"] != "song" {
		t.Fatalf("track = %v", track)
	}
	_, dec := h.do("GET", "/v4/decodetrack?encodedTrack="+track["encoded"].(string), nil)
	if dec["info"].(map[string]any)["identifier"] != "song" {
		t.Fatalf("decode = %v", dec)
	}
	if _, res := h.do("GET", "/v4/loadtracks?identifier=nope", nil); res["loadType"] != "empty" {
		t.Fatalf("unsupported = %v", res)
	}
	if _, res := h.do("GET", "/v4/loadtracks?identifier=bad", nil); res["loadType"] != "error" ||
		res["data"].(map[string]any)["message"] != "probe failed" {
		t.Fatalf("error = %v", res)
	}
	if code, _ := h.do("GET", "/v4/decodetrack?encodedTrack=!!!", nil); code != 400 {
		t.Fatalf("bad decode = %d", code)
	}
}

func TestPlayToEnd(t *testing.T) {
	h := newHarness(t)
	c := h.join()
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("short"), "userData": map[string]any{"by": "me"}}})
	h.wantOpen("short@0 v100")
	start := h.next("TrackStartEvent")
	if start["guildId"] != "42" || start["track"].(map[string]any)["userData"].(map[string]any)["by"] != "me" {
		t.Fatalf("start = %v", start)
	}
	end := h.next("TrackEndEvent")
	if end["reason"] != "finished" {
		t.Fatalf("end = %v", end)
	}
	if <-c.speaking != true || <-c.speaking != false {
		t.Fatal("speaking not toggled on then off")
	}
	var frames []string
	for len(c.frames) > 0 {
		frames = append(frames, string(<-c.frames))
	}
	if len(frames) != 8 || frames[0] != "frame" || frames[3] != string(voice.SilenceFrame) {
		t.Fatalf("frames = %q, want 3 frames then 5 silence", frames)
	}
	if _, p := h.do("GET", "/v4/sessions/"+h.sid+"/players/42", nil); p["track"] != nil {
		t.Fatalf("player after end = %v", p)
	}
}

func TestPauseReplaceStop(t *testing.T) {
	h := newHarness(t)
	c := h.join()
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("long")}})
	h.wantOpen("long@0 v100")
	h.next("TrackStartEvent")
	<-c.frames

	if p := h.patch(map[string]any{"paused": true}); p["paused"] != true {
		t.Fatalf("pause = %v", p)
	}
	for on := range c.speaking {
		if !on {
			break
		}
	}
	time.Sleep(60 * time.Millisecond)
	for len(c.frames) > 0 {
		<-c.frames
	}
	time.Sleep(60 * time.Millisecond)
	if n := len(c.frames); n != 0 {
		t.Fatalf("%d frames sent while paused", n)
	}
	h.patch(map[string]any{"paused": false})
	<-c.frames

	h.patch(map[string]any{"encodedTrack": encoded("other")}) // deprecated field still works
	if end := h.next("TrackEndEvent"); end["reason"] != "replaced" || end["track"].(map[string]any)["info"].(map[string]any)["identifier"] != "long" {
		t.Fatalf("replace end = %v", end)
	}
	h.wantOpen("other@0 v100")
	h.next("TrackStartEvent")

	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("x")}}) // noReplace keeps "other"
	// The position is for "y" only, so it doesn't seek "x" either.
	code, _ := h.do("PATCH", "/v4/sessions/"+h.sid+"/players/42?noReplace=true", map[string]any{"track": map[string]any{"encoded": encoded("y")}, "position": 5000})
	if code != 200 {
		t.Fatal(code)
	}
	h.next("TrackEndEvent")
	h.wantOpen("x@0 v100")
	h.next("TrackStartEvent")

	h.patch(map[string]any{"track": map[string]any{"encoded": nil}})
	if end := h.next("TrackEndEvent"); end["reason"] != "stopped" {
		t.Fatalf("stop = %v", end)
	}
	if len(h.src.opens) != 0 {
		t.Fatalf("unexpected open %q", <-h.src.opens)
	}
}

func TestSeekAndVolumeRestart(t *testing.T) {
	h := newHarness(t)
	h.join()
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("long")}, "position": 1000})
	h.wantOpen("long@1000 v100")
	h.next("TrackStartEvent")

	h.patch(map[string]any{"position": 5000})
	h.wantOpen("long@5000 v100")
	time.Sleep(100 * time.Millisecond)
	h.patch(map[string]any{"volume": 50})
	select {
	case got := <-h.src.opens:
		var pos int
		if _, err := fmt.Sscanf(got, "long@%d v50", &pos); err != nil || pos <= 5000 {
			t.Fatalf("volume restart = %q, want position past 5000 and volume 50", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("volume change did not restart the stream")
	}
	_, p := h.do("GET", "/v4/sessions/"+h.sid+"/players/42", nil)
	if p["volume"] != 50.0 || p["state"].(map[string]any)["position"].(float64) <= 5000 {
		t.Fatalf("player = %v", p)
	}
	h.patch(map[string]any{"track": map[string]any{"encoded": nil}})
	h.next("TrackEndEvent") // and no TrackStart/End came from the restarts
}

func TestEndTime(t *testing.T) {
	h := newHarness(t)
	h.join()
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("long")}, "endTime": 100})
	h.wantOpen("long@0 v100")
	h.next("TrackStartEvent")
	if end := h.next("TrackEndEvent"); end["reason"] != "finished" {
		t.Fatalf("end = %v, want finished at the end time", end)
	}

	// A new track drops the end time of the one it replaces, and null clears
	// the playing track's.
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("long")}, "endTime": 300})
	h.wantOpen("long@0 v100")
	h.next("TrackStartEvent")
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("other")}})
	if end := h.next("TrackEndEvent"); end["reason"] != "replaced" {
		t.Fatalf("end = %v", end)
	}
	h.wantOpen("other@0 v100")
	h.next("TrackStartEvent")
	h.patch(map[string]any{"endTime": 300})
	h.patch(map[string]any{"endTime": nil})
	for h.next("playerUpdate")["state"].(map[string]any)["position"].(float64) < 400 { // fails on a TrackEndEvent
	}
	h.patch(map[string]any{"endTime": 1}) // already passed
	if end := h.next("TrackEndEvent"); end["reason"] != "finished" {
		t.Fatalf("end = %v, want finished at once", end)
	}

	for _, v := range []int{0, -1} {
		if code, _ := h.do("PATCH", "/v4/sessions/"+h.sid+"/players/42", map[string]any{"endTime": v}); code != 400 {
			t.Errorf("endTime %d = %d, want 400", v, code)
		}
	}
}

func TestFilters(t *testing.T) {
	h := newHarness(t)
	h.join()
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("long")}})
	h.wantOpen("long@0 v100")
	h.next("TrackStartEvent")
	time.Sleep(100 * time.Millisecond)

	p := h.patch(map[string]any{"filters": map[string]any{"timescale": map[string]any{"speed": 2},
		"pluginFilters": map[string]any{"echo": map[string]any{}}}})
	if got, _ := json.Marshal(p["filters"]); string(got) != `{"timescale":{"pitch":1,"rate":1,"speed":2}}` {
		t.Fatalf("filters = %s, want the timescale with its defaults and no plugin filters", got)
	}
	select {
	case got := <-h.src.opens:
		var pos int
		if _, err := fmt.Sscanf(got, `long@%d v100 {"timescale":{"speed":2,"pitch":1,"rate":1}}`, &pos); err != nil || pos <= 0 {
			t.Fatalf("filter restart = %q, want the timescale from the position reached", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("new filters did not restart the stream")
	}
	h.patch(map[string]any{"filters": map[string]any{"timescale": map[string]any{"speed": 2}, "equalizer": []any{}}})
	if p := h.patch(map[string]any{"filters": map[string]any{}}); fmt.Sprint(p["filters"]) != "map[]" {
		t.Fatalf("cleared filters = %v", p["filters"])
	}
	select {
	case got := <-h.src.opens:
		if strings.Contains(got, "{") {
			t.Fatalf("restart = %q, want no filters", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("clearing the filters did not restart the stream")
	}
	if len(h.src.opens) != 0 {
		t.Fatalf("unexpected open %q: the same filters again restarted the stream", <-h.src.opens)
	}

	st := &stream{start: time.Second, tempo: 2}
	st.sent.Store(10)
	if got := st.position(); got != 1400*time.Millisecond {
		t.Errorf("position at speed 2 = %v, want 1.4s", got)
	}
}

func TestLoadFailedAndStuck(t *testing.T) {
	h := newHarness(t)
	h.join()
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("fail")}})
	if ex := h.next("TrackExceptionEvent"); ex["exception"].(map[string]any)["message"] != "cannot open" {
		t.Fatalf("exception = %v", ex)
	}
	if end := h.next("TrackEndEvent"); end["reason"] != "loadFailed" {
		t.Fatalf("end = %v", end)
	}

	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("stuck")}})
	h.next("TrackStartEvent")
	if st := h.next("TrackStuckEvent"); st["thresholdMs"] != 100.0 {
		t.Fatalf("stuck = %v", st)
	}

	if code, _ := h.do("PATCH", "/v4/sessions/"+h.sid+"/players/42", map[string]any{"track": map[string]any{"identifier": "bad"}}); code != 400 {
		t.Fatalf("bad identifier = %d", code)
	}
}

func TestSearch(t *testing.T) {
	h := newHarness(t)
	_, res := h.do("GET", "/v4/loadtracks?identifier=find:song", nil)
	tracks, _ := res["data"].([]any)
	if res["loadType"] != "search" || len(tracks) != 2 || tracks[1].(map[string]any)["info"].(map[string]any)["title"] != "song-2" {
		t.Fatalf("search = %v", res)
	}
	if _, res := h.do("GET", "/v4/loadtracks?identifier=find:none", nil); res["loadType"] != "empty" {
		t.Fatalf("no results = %v", res)
	}
	if _, res := h.do("GET", "/v4/loadtracks?identifier=find:broken", nil); res["loadType"] != "error" {
		t.Fatalf("failed search = %v", res)
	}

	_, res = h.do("GET", "/v4/loadtracks?identifier=list:song", nil)
	data, _ := res["data"].(map[string]any)
	tracks, _ = data["tracks"].([]any)
	if res["loadType"] != "playlist" || data["info"].(map[string]any)["name"] != "song" || len(tracks) != 2 {
		t.Fatalf("playlist = %v", res)
	}
	if _, res := h.do("GET", "/v4/loadtracks?identifier=list:none", nil); res["loadType"] != "empty" {
		t.Fatalf("empty playlist = %v", res)
	}
	if _, res := h.do("GET", "/v4/loadtracks?identifier=list:broken", nil); res["loadType"] != "error" {
		t.Fatalf("failed playlist = %v", res)
	}

	// A search given to a player plays its first result.
	h.patch(map[string]any{"track": map[string]any{"identifier": "find:song"}})
	h.wantOpen("song-1@0 v100")
	if code, _ := h.do("PATCH", "/v4/sessions/"+h.sid+"/players/42", map[string]any{"track": map[string]any{"identifier": "find:none"}}); code != 400 {
		t.Fatalf("search without results = %d", code)
	}
}

// waitDetached waits until the node has seen session sid's WebSocket drop,
// or the session ended.
func (h *harness) waitDetached(sid string) {
	h.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		h.node.mu.Lock()
		sess := h.node.sessions[sid]
		h.node.mu.Unlock()
		if sess == nil {
			return
		}
		sess.wsMu.Lock()
		gone := sess.ws == nil
		sess.wsMu.Unlock()
		if gone {
			return
		}
	}
	h.t.Fatal("WebSocket drop not seen")
}

func TestResume(t *testing.T) {
	h := newHarness(t)
	sid := h.sid
	if code, res := h.do("PATCH", "/v4/sessions/"+sid, map[string]any{"resuming": true, "timeout": 1}); code != 200 ||
		res["resuming"] != true || res["timeout"] != 1.0 {
		t.Fatalf("update session = %d %v", code, res)
	}
	if code, _ := h.do("PATCH", "/v4/sessions/"+sid, map[string]any{"timeout": 0}); code != 400 {
		t.Fatalf("zero timeout = %d", code)
	}
	c := h.join()

	// While the WebSocket is gone, the player plays on and its events queue.
	h.ws.Close()
	h.waitDetached(sid)
	h.patch(map[string]any{"track": map[string]any{"encoded": encoded("short")}})
	h.wantOpen("short@0 v100")
	if <-c.speaking != true || <-c.speaking != false {
		t.Fatal("track not played while disconnected")
	}
	if ready := h.connect(sid); ready["resumed"] != true || ready["sessionId"] != sid {
		t.Fatalf("resume = %v", ready)
	}
	h.next("TrackStartEvent")
	if end := h.next("TrackEndEvent"); end["reason"] != "finished" {
		t.Fatalf("queued end = %v", end)
	}
	select {
	case <-c.done:
		t.Fatal("voice closed by the drop")
	default:
	}

	// Past the timeout, the session ends with its players.
	h.ws.Close()
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("player kept past the timeout")
	}
	if ready := h.connect(sid); ready["resumed"] != false || ready["sessionId"] == sid {
		t.Fatalf("expired resume = %v", ready)
	}
	if code, _ := h.do("GET", "/v4/sessions/"+sid+"/players", nil); code != 404 {
		t.Fatalf("expired session = %d", code)
	}

	// Without resuming, a drop ends the session at once.
	sid = h.sid
	h.ws.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if code, _ := h.do("GET", "/v4/sessions/"+sid+"/players", nil); code == 404 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("session after drop = %d", code)
		}
	}
}

// A client that answers the node's pings stays; one that stops is dropped.
func TestDeadClientDropped(t *testing.T) {
	h := newHarness(t, func(s *Server) { s.pingPeriod, s.pongWait = 20*time.Millisecond, 200*time.Millisecond })
	alive, live := h.sid, h.ws
	go func() { // reading answers pings
		for {
			if _, _, err := live.ReadMessage(); err != nil {
				return
			}
		}
	}()

	h.connect("") // a second client that never reads again
	dead := h.sid
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if code, _ := h.do("GET", "/v4/sessions/"+dead+"/players", nil); code == 404 {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("silent client not dropped")
		}
	}
	if code, _ := h.do("GET", "/v4/sessions/"+alive+"/players", nil); code != 200 {
		t.Fatalf("answering client dropped: %d", code)
	}
}

func TestVoiceClosedAndDestroy(t *testing.T) {
	h := newHarness(t)
	c := h.join()
	c.closeWith(&voice.CloseError{Code: 4014, Reason: "disconnected"})
	if ev := h.next("WebSocketClosedEvent"); ev["code"] != 4014.0 || ev["byRemote"] != true {
		t.Fatalf("closed = %v", ev)
	}

	h.dialFn = func() (VoiceConn, error) { return nil, errors.New("dial failed") }
	h.patch(map[string]any{"voice": map[string]any{"token": "t2", "endpoint": "e2", "sessionId": "s2", "channelId": "98"}})
	<-h.dials
	if ev := h.next("WebSocketClosedEvent"); ev["reason"] != "dial failed" || ev["byRemote"] != false {
		t.Fatalf("dial failure = %v", ev)
	}

	if code, _ := h.do("PATCH", "/v4/sessions/"+h.sid+"/players/42", map[string]any{"voice": map[string]any{"token": "t"}}); code != 400 {
		t.Fatalf("partial voice = %d", code)
	}

	h.dialFn = func() (VoiceConn, error) { c := newFakeConn(); h.conns <- c; return c, nil }
	c = h.join()
	if code, _ := h.do("DELETE", "/v4/sessions/"+h.sid+"/players/42", nil); code != 204 {
		t.Fatalf("delete = %d", code)
	}
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("voice not closed on destroy")
	}
	if code, _ := h.do("GET", "/v4/sessions/"+h.sid+"/players/42", nil); code != 404 {
		t.Fatalf("player after delete = %d", code)
	}
}

// Turning resuming off ends a session waiting to be resumed at once, as a
// client closing while it reconnects asks.
func TestResumingOffEndsWaitingSession(t *testing.T) {
	h := newHarness(t)
	sid := h.sid
	if code, _ := h.do("PATCH", "/v4/sessions/"+sid, map[string]any{"timeout": int64(1) << 62}); code != 400 {
		t.Fatalf("overflowing timeout = %d", code)
	}
	for _, body := range []map[string]any{{"position": -1}, {"position": int64(1) << 62}, {"endTime": int64(1) << 62}} {
		if code, _ := h.do("PATCH", "/v4/sessions/"+sid+"/players/42", body); code != 400 {
			t.Fatalf("%v = %d, want 400", body, code)
		}
	}
	h.do("PATCH", "/v4/sessions/"+sid, map[string]any{"resuming": true, "timeout": 60})
	c := h.join()
	h.ws.Close()
	h.waitDetached(sid)
	if code, res := h.do("PATCH", "/v4/sessions/"+sid, map[string]any{"resuming": false}); code != 200 || res["resuming"] != false {
		t.Fatalf("resuming off = %d %v", code, res)
	}
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("player kept after resuming was turned off")
	}
	if code, _ := h.do("GET", "/v4/sessions/"+sid+"/players", nil); code != 404 {
		t.Fatalf("session after resuming off = %d", code)
	}
}
