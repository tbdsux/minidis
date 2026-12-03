package node

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFFmpegInput(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dir, "song.mp3"), nil, 0o644)
	outside := filepath.Join(t.TempDir(), "secret.mp3")
	os.WriteFile(outside, nil, 0o644)
	os.Symlink(outside, filepath.Join(dir, "link.mp3"))
	f := &FFmpeg{LocalDir: dir}

	ok := map[string]string{
		"song.mp3":                      "file:" + filepath.Join(dir, "song.mp3"),
		filepath.Join(dir, "song.mp3"):  "file:" + filepath.Join(dir, "song.mp3"),
		"https://example.com/a.mp3?x=1": "https://example.com/a.mp3?x=1",
	}
	for id, want := range ok {
		if got, _, err := f.input(id); err != nil || got != want {
			t.Errorf("input(%q) = %q, %v; want %q", id, got, err, want)
		}
	}
	for _, id := range []string{"../" + filepath.Base(filepath.Dir(outside)) + "/secret.mp3", outside, "link.mp3",
		"ftp://example.com/a.mp3", "file:///etc/passwd", "concat:song.mp3", "-i", "http:///nohost"} {
		if got, _, err := f.input(id); err == nil {
			t.Errorf("input(%q) = %q, want rejected", id, got)
		}
	}
	if _, _, err := (&FFmpeg{}).input("song.mp3"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("local file with no LocalDir = %v", err)
	}
}

func TestFFmpegArgs(t *testing.T) {
	args := ffmpegArgs("file:/m/a.mp3", "local", 1500*time.Millisecond, 50, Filters{})
	joined := strings.Join(args, " ")
	for _, want := range []string{"-protocol_whitelist file ", "-ss 1.500 -i file:/m/a.mp3", "-af volume=0.50", "-frame_duration 20", "-f ogg"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q: %s", want, joined)
		}
	}
	if got := ffmpegArgs("https://x/a", "http", 0, 100, Filters{}); slices.Contains(got, "-ss") || slices.Contains(got, "-af") ||
		!slices.Contains(got, "http,https,tcp,tls,crypto") {
		t.Errorf("http args = %v", got)
	}
}

// TestFFmpegIntegration plays a generated 1s tone from disk and over HTTP.
func TestFFmpegIntegration(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	tone := filepath.Join(dir, "tone.wav")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-metadata", "title=Tone", tone).CombinedOutput(); err != nil {
		t.Fatalf("make tone: %v %s", err, out)
	}
	web := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer web.Close()

	f := &FFmpeg{LocalDir: dir}
	ctx := context.Background()
	for _, id := range []string{"tone.wav", web.URL + "/tone.wav"} {
		t.Run(id, func(t *testing.T) {
			info, err := f.Load(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if info.Length < 900 || info.Length > 1100 || !info.IsSeekable || info.IsStream {
				t.Fatalf("info = %+v", info)
			}
			for _, tc := range []struct {
				pos      time.Duration
				min, max int
			}{{0, 48, 52}, {500 * time.Millisecond, 23, 27}} {
				fr, err := f.Open(ctx, info, tc.pos, 80, Filters{})
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for {
					frame, err := fr.ReadFrame()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if len(frame) == 0 || len(frame) > 1275 {
						t.Fatalf("frame size %d", len(frame))
					}
					n++
				}
				fr.Close()
				if n < tc.min || n > tc.max {
					t.Errorf("from %v: %d frames, want %d-%d", tc.pos, n, tc.min, tc.max)
				}
			}
		})
	}

	if _, err := f.Load(ctx, web.URL+"/missing.wav"); err == nil {
		t.Error("missing HTTP file loaded")
	}
}

func TestYouTubeInput(t *testing.T) {
	f := &FFmpeg{}
	for id, want := range map[string]string{
		"https://www.youtube.com/watch?v=abc": "ytdlp",
		"https://youtu.be/abc":                "ytdlp",
		"https://music.youtube.com/watch?v=x": "ytdlp",
		"https://youtube.com.example/v":       "http",
		"https://example.com/youtube.com":     "http",
	} {
		if _, got, err := f.input(id); err != nil || got != want {
			t.Errorf("input(%q) source = %q, %v; want %q", id, got, err, want)
		}
	}
	args := strings.Join(ffmpegArgs("pipe:0", "ytdlp", 0, 100, Filters{}), " ")
	if !strings.Contains(args, "-protocol_whitelist pipe -i pipe:0") {
		t.Errorf("youtube ffmpeg args = %s", args)
	}
	if got := ytdlpArgs("-x", "-J"); got[len(got)-2] != "--" || got[len(got)-1] != "-x" {
		t.Errorf("yt-dlp args = %v, want the URL after --", got)
	}
}

// TestYouTubeSearch runs Search and LoadPlaylist against a fake yt-dlp that
// prints a flat list: a video, a live stream, a YouTube Music song, a
// channel and a SoundCloud track.
func TestYouTubeSearch(t *testing.T) {
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	script := filepath.Join(dir, "yt-dlp")
	os.WriteFile(script, []byte(`#!/bin/sh
printf '%s\n' "$@" > "`+args+`"
echo '{"_type":"playlist","title":"Mix","entries":[
 {"_type":"url","ie_key":"Youtube","url":"https://www.youtube.com/watch?v=a1","title":"Song","channel":"Band","duration":212.0,
  "thumbnails":[{"url":"https://i.ytimg.com/small.jpg"},{"url":"https://i.ytimg.com/big.jpg"}]},
 {"_type":"url","ie_key":"Youtube","url":"https://www.youtube.com/watch?v=l1","title":"Radio","uploader":"Live","duration":null,"live_status":"is_live"},
 {"_type":"url","ie_key":"Youtube","url":"https://music.youtube.com/watch?v=m1","title":"Tune"},
 {"_type":"url","ie_key":"YoutubeTab","url":"https://www.youtube.com/@band","title":"Band"},
 {"_type":"url","ie_key":"Soundcloud","url":"https://api.soundcloud.com/tracks/1","webpage_url":"https://soundcloud.com/band/song",
  "title":"Cloud","uploader":"Band","duration":30.5}]}'
`), 0o755)
	f := &FFmpeg{YTDLP: script}
	ctx := context.Background()

	infos, err := f.Search(ctx, "ytsearch: -x never gonna ")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(args)
	if lines := strings.Split(strings.TrimSpace(string(got)), "\n"); lines[len(lines)-2] != "--" || lines[len(lines)-1] != "ytsearch10:-x never gonna" {
		t.Fatalf("yt-dlp args = %q, want the query after --", lines)
	}
	if len(infos) != 3 {
		t.Fatalf("results = %+v, want the three videos", infos)
	}
	if v := infos[0]; v.Identifier != "https://www.youtube.com/watch?v=a1" || v.Title != "Song" || v.Author != "Band" ||
		v.Length != 212000 || !v.IsSeekable || v.SourceName != "youtube" || *v.ArtworkURL != "https://i.ytimg.com/big.jpg" {
		t.Errorf("video = %+v", v)
	}
	if v := infos[1]; !v.IsStream || v.IsSeekable || v.Author != "Live" {
		t.Errorf("live = %+v", v)
	}
	if v := infos[2]; !v.IsStream {
		t.Errorf("YouTube result without duration = %+v, want a stream", v)
	}

	infos, err = f.Search(ctx, "scsearch:cloud")
	got, _ = os.ReadFile(args)
	if err != nil || !strings.HasSuffix(string(got), "--\nscsearch10:cloud\n") {
		t.Fatalf("scsearch = %v, yt-dlp args %q", err, got)
	}
	if len(infos) != 1 || infos[0].Identifier != "https://soundcloud.com/band/song" || infos[0].SourceName != "soundcloud" ||
		infos[0].Length != 30500 || infos[0].Author != "Band" {
		t.Fatalf("scsearch results = %+v, want the SoundCloud track by its page", infos)
	}
	infos, err = f.Search(ctx, "ytmsearch:a&b")
	got, _ = os.ReadFile(args)
	if err != nil || len(infos) != 3 || !strings.HasSuffix(string(got), "--\nhttps://music.youtube.com/search?q=a%26b#songs\n") {
		t.Fatalf("ytmsearch = %d results, %v, yt-dlp args %q", len(infos), err, got)
	}
	if v := infos[2]; v.IsStream || !v.IsSeekable || v.Length != 0 || v.Author != "Unknown artist" {
		t.Errorf("YouTube Music song = %+v, want a song of unknown length", v)
	}

	for _, id := range []string{"https://youtu.be/abc", "ytsearch", "spsearch:song"} {
		if _, err := f.Search(ctx, id); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q searched: %v", id, err)
		}
	}
	if infos, err := f.Search(ctx, "ytsearch:  "); err != nil || len(infos) != 0 {
		t.Errorf("empty query = %v, %v", infos, err)
	}

	name, infos, err := f.LoadPlaylist(ctx, "https://music.youtube.com/playlist?list=PL1")
	if err != nil || name != "Mix" || len(infos) != 3 || infos[0].Title != "Song" {
		t.Fatalf("playlist = %q, %+v, %v; want Mix with the three videos", name, infos, err)
	}
	got, _ = os.ReadFile(args)
	if !strings.HasSuffix(string(got), "--\nhttps://music.youtube.com/playlist?list=PL1\n") {
		t.Errorf("yt-dlp args = %q, want the link after --", got)
	}
	for _, id := range []string{"https://www.youtube.com/watch?v=a1&list=PL1", "https://www.youtube.com/playlist",
		"https://example.com/playlist?list=PL1", "ytsearch:song"} {
		if _, _, err := f.LoadPlaylist(ctx, id); !errors.Is(err, ErrUnsupported) {
			t.Errorf("LoadPlaylist(%q) = %v, want ErrUnsupported", id, err)
		}
	}
}

// TestOtherPlaylists loads a SoundCloud set, listed in full, and a Bandcamp
// album, listed flat without lengths, from a fake yt-dlp.
func TestOtherPlaylists(t *testing.T) {
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	script := filepath.Join(dir, "yt-dlp")
	os.WriteFile(script, []byte(`#!/bin/sh
printf '%s\n' "$@" > "`+args+`"
for a; do url=$a; done
case "$url" in
*soundcloud*) echo '{"_type":"playlist","title":"EP","entries":[
 {"extractor_key":"Soundcloud","url":"https://cf-media.sndcdn.com/a.mp3","webpage_url":"https://soundcloud.com/band/a","title":"A","uploader":"Band","duration":205.2}]}';;
*) echo '{"_type":"playlist","title":"Album","entries":[
 {"_type":"url","ie_key":"Bandcamp","url":"https://band.bandcamp.com/track/b","title":"B"}]}';;
esac
`), 0o755)
	f := &FFmpeg{YTDLP: script}
	ctx := context.Background()

	name, infos, err := f.LoadPlaylist(ctx, "https://m.soundcloud.com/band/sets/ep")
	got, _ := os.ReadFile(args)
	if err != nil || name != "EP" || len(infos) != 1 || strings.Contains(string(got), "--flat-playlist") {
		t.Fatalf("set = %q, %+v, %v, yt-dlp args %q; want EP looked up in full", name, infos, err, got)
	}
	if v := infos[0]; v.Identifier != "https://soundcloud.com/band/a" || v.Title != "A" || v.Author != "Band" ||
		v.Length != 205200 || v.IsStream || !v.IsSeekable || v.SourceName != "soundcloud" {
		t.Errorf("set track = %+v", v)
	}

	name, infos, err = f.LoadPlaylist(ctx, "https://band.bandcamp.com/album/lp")
	got, _ = os.ReadFile(args)
	if err != nil || name != "Album" || len(infos) != 1 || !strings.Contains(string(got), "--flat-playlist") {
		t.Fatalf("album = %q, %+v, %v, yt-dlp args %q; want Album listed flat", name, infos, err, got)
	}
	if v := infos[0]; v.Identifier != "https://band.bandcamp.com/track/b" || v.Title != "B" ||
		v.IsStream || !v.IsSeekable || v.SourceName != "bandcamp" {
		t.Errorf("album track = %+v, want a seekable song of unknown length", v)
	}

	for _, id := range []string{"https://soundcloud.com/band/sets", "https://soundcloud.com/band/a",
		"https://example.com/band/sets/ep", "https://band.bandcamp.com/track/b", "https://bandcamp.com/album/lp"} {
		if _, _, err := f.LoadPlaylist(ctx, id); !errors.Is(err, ErrUnsupported) {
			t.Errorf("LoadPlaylist(%q) = %v, want ErrUnsupported", id, err)
		}
	}
}

// TestYouTubePipeline runs real ffmpeg behind a fake yt-dlp that prints
// metadata for -J and streams a tone file for -o -, for a YouTube link and
// for a web page ffprobe can't read.
func TestYouTubePipeline(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	tone := filepath.Join(dir, "tone.webm")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "libopus", tone).CombinedOutput(); err != nil {
		t.Fatalf("make tone: %v %s", err, out)
	}
	script := filepath.Join(dir, "yt-dlp")
	os.WriteFile(script, []byte(`#!/bin/sh
for a; do url=$a; done
case "$url" in *gone*) echo "ERROR: Video unavailable" >&2; exit 1;; esac
case " $* " in
*" --dump-single-json "*)
  case "$url" in *list=*) echo '{"_type":"playlist","entries":[]}';;
  *page*) echo '{"title":"Page","uploader":"Cloud","duration":1.0,"extractor_key":"Soundcloud"}';;
  *) echo '{"title":"Tone","channel":"Test Channel","duration":1.0,"webpage_url":"https://www.youtube.com/watch?v=abc","thumbnail":"https://i.ytimg.com/a.jpg","extractor_key":"Youtube"}';; esac;;
*" -o - "*) pwd > "`+filepath.Join(dir, "cwd")+`"; echo frag > ./--Frag1; cat "`+tone+`";;
esac
`), 0o755)
	f := &FFmpeg{YTDLP: script}
	ctx := context.Background()

	info, err := f.Load(ctx, "https://youtu.be/abc")
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Tone" || info.Author != "Test Channel" || info.Length != 1000 || !info.IsSeekable ||
		info.SourceName != "youtube" || *info.URI != "https://www.youtube.com/watch?v=abc" || *info.ArtworkURL != "https://i.ytimg.com/a.jpg" {
		t.Fatalf("info = %+v", info)
	}
	play := func(info TrackInfo) {
		t.Helper()
		fr, err := f.Open(ctx, info, 0, 100, Filters{})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for {
			if _, err := fr.ReadFrame(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			n++
		}
		fr.Close()
		if n < 48 || n > 52 {
			t.Fatalf("%d frames, want about 50", n)
		}
	}
	play(info)
	cwd, _ := os.ReadFile(filepath.Join(dir, "cwd"))
	if wd, _ := os.Getwd(); len(cwd) == 0 || strings.TrimSpace(string(cwd)) == wd {
		t.Fatalf("yt-dlp ran in %q, want a directory of its own", cwd)
	}
	if _, err := os.Stat(strings.TrimSpace(string(cwd))); !os.IsNotExist(err) {
		t.Fatalf("yt-dlp's directory left behind: %v", err)
	}

	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html><body>a song page</body></html>"))
	}))
	defer web.Close()
	info, err = f.Load(ctx, web.URL+"/page")
	if err != nil || info.Title != "Page" || info.SourceName != "soundcloud" || info.Identifier != web.URL+"/page" {
		t.Fatalf("page = %+v, %v; want it loaded through yt-dlp", info, err)
	}
	play(info) // through yt-dlp: the fake streams the tone, the page has no audio

	if _, err := f.Load(ctx, "https://www.youtube.com/playlist?list=PL1"); err == nil || !strings.Contains(err.Error(), "playlists") {
		t.Errorf("playlist = %v", err)
	}
	if _, err := f.Load(ctx, "https://youtu.be/gone"); err == nil || !strings.Contains(err.Error(), "Video unavailable") {
		t.Errorf("unavailable load = %v", err)
	}
	fr, err := f.Open(ctx, TrackInfo{Identifier: "https://youtu.be/gone"}, 0, 100, Filters{})
	if err != nil {
		t.Fatal(err)
	}
	defer fr.Close()
	if _, err := fr.ReadFrame(); err == nil || !strings.Contains(err.Error(), "yt-dlp") || !strings.Contains(err.Error(), "Video unavailable") {
		t.Errorf("unavailable play = %v, want yt-dlp's error", err)
	}
}

// TestFFmpegFailureStopsYTDLP checks that a read returns ffmpeg's error when
// ffmpeg fails while yt-dlp, downloading, writes nothing.
func TestFFmpegFailureStopsYTDLP(t *testing.T) {
	dir := t.TempDir()
	ffmpeg, ytdlp := filepath.Join(dir, "ffmpeg"), filepath.Join(dir, "yt-dlp")
	os.WriteFile(ffmpeg, []byte("#!/bin/sh\necho 'bad filter' >&2\nexit 1\n"), 0o755)
	os.WriteFile(ytdlp, []byte("#!/bin/sh\necho 'WARNING: slow' >&2\nexec sleep 30\n"), 0o755)
	f := &FFmpeg{FFmpeg: ffmpeg, YTDLP: ytdlp}
	fr, err := f.Open(context.Background(), TrackInfo{Identifier: "https://youtu.be/abc"}, 0, 100, Filters{})
	if err != nil {
		t.Fatal(err)
	}
	defer fr.Close()
	start := time.Now()
	if _, err := fr.ReadFrame(); err == nil || !strings.Contains(err.Error(), "bad filter") || time.Since(start) > 10*time.Second {
		t.Errorf("read = %v after %v, want ffmpeg's error at once", err, time.Since(start))
	}
}

func TestTailKeepsTheEnd(t *testing.T) {
	var tl tail
	tl.Write(bytes.Repeat([]byte("x"), tailSize))
	tl.Write([]byte("the error"))
	if len(tl.b) != tailSize || !bytes.HasSuffix(tl.b, []byte("the error")) {
		t.Fatalf("tail = %d bytes ending %q", len(tl.b), tl.b[len(tl.b)-9:])
	}
}
