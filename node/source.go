package node

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Source resolves identifiers into tracks and streams them as Opus frames,
// at volume percent through filters. Open must validate info.Identifier
// itself: encoded tracks come from clients.
type Source interface {
	Load(ctx context.Context, identifier string) (TrackInfo, error)
	Open(ctx context.Context, info TrackInfo, position time.Duration, volume int, filters Filters) (FrameReader, error)
}

// Searcher is a Source that also answers searches, such as "ytsearch:query".
// Search returns ErrUnsupported for identifiers that aren't searches, which
// then go to Load.
type Searcher interface {
	Search(ctx context.Context, identifier string) ([]TrackInfo, error)
}

// Playlister is a Source that also loads playlists, such as YouTube playlist
// links. LoadPlaylist returns ErrUnsupported for identifiers that aren't
// playlists, which then go to Search and Load.
type Playlister interface {
	LoadPlaylist(ctx context.Context, identifier string) (name string, tracks []TrackInfo, err error)
}

// FrameReader yields 20ms Opus frames until io.EOF.
type FrameReader interface {
	ReadFrame() ([]byte, error)
	Close() error
}

// ErrUnsupported is returned by Load for identifiers no source handles.
var ErrUnsupported = errors.New("unsupported identifier: want an http(s) URL or a file under the local directory")

// FFmpeg plays http(s) audio URLs and local files through ffmpeg and
// ffprobe, and YouTube links, searches and links to other sites yt-dlp
// supports, such as SoundCloud, through yt-dlp piped into ffmpeg.
type FFmpeg struct {
	// LocalDir is the only directory local files may be played from.
	// Empty disables local files.
	LocalDir string
	// FFmpeg, FFprobe and YTDLP are the binaries; empty means "ffmpeg",
	// "ffprobe" and "yt-dlp". yt-dlp is only needed for searches and
	// links that aren't audio files.
	FFmpeg, FFprobe, YTDLP string
}

// youTubeHosts are the hosts whose links always play through yt-dlp.
var youTubeHosts = map[string]bool{"youtube.com": true, "www.youtube.com": true, "m.youtube.com": true,
	"music.youtube.com": true, "youtu.be": true}

// whitelist limits the protocols ffmpeg may open for each source, so an
// HTTP playlist can't reach local files and a local file can't reach the network.
func whitelist(kind string) string {
	switch kind {
	case "local":
		return "file"
	case "ytdlp":
		return "pipe" // yt-dlp does the network part
	}
	return "http,https,tcp,tls,crypto"
}

// input maps an identifier to an ffmpeg input and its kind ("local", "http"
// or "ytdlp" for YouTube links), or rejects it. Local paths are pinned with
// the "file:" protocol so ffmpeg never reads them as another protocol or option.
func (f *FFmpeg) input(id string) (in, kind string, err error) {
	if u, err := url.Parse(id); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		if youTubeHosts[strings.ToLower(u.Hostname())] {
			return id, "ytdlp", nil
		}
		return id, "http", nil
	}
	if f.LocalDir == "" || strings.Contains(id, "://") {
		return "", "", ErrUnsupported
	}
	root, err := filepath.EvalSymlinks(f.LocalDir)
	if err != nil {
		return "", "", fmt.Errorf("local directory: %w", err)
	}
	if root, err = filepath.Abs(root); err != nil {
		return "", "", err
	}
	p := id
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	// shortcut: a symlink swapped in after this check is followed; fine while LocalDir is trusted.
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", "", fmt.Errorf("file not found: %s", id)
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", ErrUnsupported
	}
	return "file:" + real, "local", nil
}

func (f *FFmpeg) bin(name, override string) string {
	if override != "" {
		return override
	}
	return name
}

func (f *FFmpeg) Load(ctx context.Context, id string) (TrackInfo, error) {
	in, sourceName, err := f.input(id)
	if err != nil {
		return TrackInfo{}, err
	}
	if sourceName == "ytdlp" {
		return f.loadYTDLP(ctx, id)
	}
	out, err := exec.CommandContext(ctx, f.bin("ffprobe", f.FFprobe), "-v", "error",
		"-protocol_whitelist", whitelist(sourceName),
		"-show_entries", "format=duration:format_tags=title,artist,TITLE,ARTIST",
		"-of", "json", in).Output()
	if err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			err = fmt.Errorf("ffprobe: %s", bytes.TrimSpace(ee.Stderr))
		}
		if sourceName == "http" {
			// Not audio ffmpeg reads, so maybe a page yt-dlp knows, such as a SoundCloud track.
			info, ytErr := f.loadYTDLP(ctx, id)
			if ytErr == nil {
				return info, nil
			}
			err = errors.Join(err, ytErr)
		}
		return TrackInfo{}, err
	}
	var probe struct {
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return TrackInfo{}, fmt.Errorf("ffprobe: %w", err)
	}
	tags := map[string]string{}
	for k, v := range probe.Format.Tags {
		tags[strings.ToLower(k)] = v
	}
	info := TrackInfo{
		Identifier: id,
		Author:     tags["artist"],
		Title:      tags["title"],
		URI:        &id,
		SourceName: sourceName,
	}
	if info.Author == "" {
		info.Author = "Unknown artist"
	}
	if info.Title == "" {
		info.Title = path.Base(strings.SplitN(id, "?", 2)[0])
	}
	if secs, err := strconv.ParseFloat(probe.Format.Duration, 64); err == nil && secs > 0 {
		info.Length = int64(secs * 1000)
		info.IsSeekable = true
	} else {
		info.IsStream = true
	}
	return info, nil
}

// ytdlpArgs are the options every yt-dlp run gets: no user config, one
// video even from a playlist link, and the URL after "--" so it is never
// read as an option.
func ytdlpArgs(id string, args ...string) []string {
	return append(append([]string{"--ignore-config", "--no-playlist", "--no-warnings"}, args...), "--", id)
}

// ytdlpJSON runs yt-dlp with args and decodes its JSON output into v.
func (f *FFmpeg) ytdlpJSON(ctx context.Context, args []string, v any) error {
	out, err := exec.CommandContext(ctx, f.bin("yt-dlp", f.YTDLP), args...).Output()
	if err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			return fmt.Errorf("yt-dlp: %s", bytes.TrimSpace(ee.Stderr))
		}
		return fmt.Errorf("yt-dlp: %w", err)
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("yt-dlp: %w", err)
	}
	return nil
}

// ytVideo is a video or track as yt-dlp describes it, in full or as a flat
// search result, which has url and thumbnails instead of thumbnail, and
// ie_key instead of extractor_key.
type ytVideo struct {
	Type         string  `json:"_type"`
	IEKey        string  `json:"ie_key"` // "Youtube" for a video in search results
	ExtractorKey string  `json:"extractor_key"`
	Title        string  `json:"title"`
	Uploader     string  `json:"uploader"`
	Channel      string  `json:"channel"`
	Duration     float64 `json:"duration"`
	IsLive       bool    `json:"is_live"`
	LiveStatus   string  `json:"live_status"`
	URL          string  `json:"url"`
	WebpageURL   string  `json:"webpage_url"`
	Thumbnail    string  `json:"thumbnail"`
	Thumbnails   []struct {
		URL string `json:"url"`
	} `json:"thumbnails"`
}

// info is the video as a track played from id. Its source is the yt-dlp
// extractor, such as "youtube" or "soundcloud".
func (v *ytVideo) info(id string) TrackInfo {
	uri := cmp.Or(v.WebpageURL, id)
	info := TrackInfo{Identifier: id, Title: v.Title, Author: cmp.Or(v.Channel, v.Uploader, "Unknown artist"),
		URI: &uri, SourceName: strings.ToLower(cmp.Or(v.ExtractorKey, v.IEKey))}
	if n := len(v.Thumbnails); v.Thumbnail == "" && n > 0 {
		v.Thumbnail = v.Thumbnails[n-1].URL // yt-dlp lists them smallest first
	}
	if v.Thumbnail != "" {
		info.ArtworkURL = &v.Thumbnail
	}
	if v.IsLive || v.LiveStatus == "is_live" || v.Duration <= 0 {
		info.IsStream = true
	} else {
		info.Length = int64(v.Duration * 1000)
		info.IsSeekable = true
	}
	return info
}

func (f *FFmpeg) loadYTDLP(ctx context.Context, id string) (TrackInfo, error) {
	var v ytVideo
	if err := f.ytdlpJSON(ctx, ytdlpArgs(id, "--dump-single-json"), &v); err != nil {
		return TrackInfo{}, err
	}
	if v.Type == "playlist" {
		return TrackInfo{}, errors.New("playlists are not supported; link one video")
	}
	return v.info(id), nil
}

// searchResults is how many tracks a search returns.
const searchResults = 10

// Search answers Lavalink's searches with their first results, through
// yt-dlp: "ytsearch:" (YouTube), "ytmsearch:" (YouTube Music) and
// "scsearch:" (SoundCloud). Other identifiers get ErrUnsupported.
func (f *FFmpeg) Search(ctx context.Context, id string) ([]TrackInfo, error) {
	prefix, q, ok := strings.Cut(id, ":")
	q = strings.TrimSpace(q)
	var target, ieKey string
	switch {
	case ok && prefix == "ytsearch":
		target, ieKey = fmt.Sprintf("ytsearch%d:%s", searchResults, q), "Youtube"
	case ok && prefix == "scsearch":
		target, ieKey = fmt.Sprintf("scsearch%d:%s", searchResults, q), "Soundcloud"
	case ok && prefix == "ytmsearch":
		// yt-dlp has no YouTube Music search prefix, only its search pages.
		target, ieKey = "https://music.youtube.com/search?q="+url.QueryEscape(q)+"#songs", "Youtube"
	default:
		return nil, ErrUnsupported
	}
	if q == "" {
		return nil, nil
	}
	var res ytList
	args := ytdlpArgs(target, "--flat-playlist", "--playlist-end", strconv.Itoa(searchResults), "--dump-single-json")
	if err := f.ytdlpJSON(ctx, args, &res); err != nil {
		return nil, err
	}
	infos := f.tracks(res.Entries, ieKey)
	if prefix == "ytmsearch" {
		for i := range infos { // songs, though yt-dlp lists them without a duration
			infos[i].IsStream, infos[i].IsSeekable = false, true
		}
	}
	return infos, nil
}

// LoadPlaylist answers a playlist link with its tracks, through yt-dlp: a
// YouTube playlist (youtube.com/playlist?list=...), a SoundCloud set
// (soundcloud.com/user/sets/name) or a Bandcamp album
// (name.bandcamp.com/album/name). Other identifiers get ErrUnsupported: a
// video link with &list= plays its one video.
func (f *FFmpeg) LoadPlaylist(ctx context.Context, id string) (string, []TrackInfo, error) {
	u, err := url.Parse(id)
	if err != nil {
		return "", nil, ErrUnsupported
	}
	_, kind, _ := f.input(id)
	host, parts := strings.ToLower(u.Hostname()), strings.Split(strings.Trim(u.Path, "/"), "/")
	args := []string{"--flat-playlist", "--dump-single-json"}
	var ieKey string
	switch {
	case kind == "ytdlp" && u.Path == "/playlist" && u.Query().Get("list") != "":
		ieKey = "Youtube"
	case kind == "http" && strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.") == "soundcloud.com" &&
		len(parts) >= 3 && parts[1] == "sets":
		// Looked up track by track, about a second each: yt-dlp's flat list of a set has no titles.
		ieKey, args = "Soundcloud", args[1:]
	case kind == "http" && strings.HasSuffix(host, ".bandcamp.com") && len(parts) == 2 && parts[0] == "album":
		ieKey = "Bandcamp"
	default:
		return "", nil, ErrUnsupported
	}
	var res ytList
	if err := f.ytdlpJSON(ctx, ytdlpArgs(id, args...), &res); err != nil {
		return "", nil, err
	}
	infos := f.tracks(res.Entries, ieKey)
	if ieKey != "Youtube" {
		for i := range infos { // songs, though Bandcamp lists them without a length
			infos[i].IsStream, infos[i].IsSeekable = false, true
		}
	}
	return res.Title, infos, nil
}

// ytList is a search or a playlist as yt-dlp lists it with --flat-playlist.
type ytList struct {
	Title   string    `json:"title"`
	Entries []ytVideo `json:"entries"`
}

// tracks are the entries from extractor ieKey with an http(s) link Open
// plays: searches list channels and playlists too. Entries yt-dlp listed in
// full have extractor_key instead of ie_key.
func (f *FFmpeg) tracks(entries []ytVideo, ieKey string) []TrackInfo {
	infos := make([]TrackInfo, 0, len(entries))
	for _, v := range entries {
		id := cmp.Or(v.WebpageURL, v.URL) // SoundCloud's url is an API link
		if _, kind, err := f.input(id); err == nil && kind != "local" && cmp.Or(v.IEKey, v.ExtractorKey) == ieKey {
			infos = append(infos, v.info(id))
		}
	}
	return infos
}

// ffmpegArgs builds the command line that turns in into 20ms Ogg/Opus pages.
func ffmpegArgs(in, sourceName string, position time.Duration, volume int, filters Filters) []string {
	args := []string{"-nostdin", "-v", "error", "-protocol_whitelist", whitelist(sourceName)}
	if position > 0 {
		args = append(args, "-ss", strconv.FormatFloat(position.Seconds(), 'f', 3, 64))
	}
	args = append(args, "-i", in, "-vn", "-map", "0:a:0")
	if af := audioFilters(filters, volume); af != "" {
		args = append(args, "-af", af)
	}
	return append(args, "-c:a", "libopus", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-frame_duration", "20", "-application", "audio", "-f", "ogg", "-page_duration", "20000", "pipe:1")
}

func (f *FFmpeg) Open(ctx context.Context, info TrackInfo, position time.Duration, volume int, filters Filters) (FrameReader, error) {
	in, sourceName, err := f.input(info.Identifier)
	if err != nil {
		return nil, err
	}
	if sourceName == "http" && info.SourceName != "http" {
		sourceName = "ytdlp" // a page Load found through yt-dlp
	}
	if sourceName == "ytdlp" {
		in = "pipe:0"
	}
	cmd := exec.CommandContext(ctx, f.bin("ffmpeg", f.FFmpeg), ffmpegArgs(in, sourceName, position, volume, filters)...)
	s := &ffStream{cmd: cmd}
	cmd.Stderr = &s.stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	if sourceName == "ytdlp" {
		// shortcut: seeking decodes from the start of the piped audio; fine for songs, slow deep into long videos.
		s.dl = exec.CommandContext(ctx, f.bin("yt-dlp", f.YTDLP),
			ytdlpArgs(info.Identifier, "--quiet", "-f", "bestaudio/best", "-o", "-")...)
		s.dl.Stderr = &s.dlStderr
		// yt-dlp writes HLS fragments, as of SoundCloud, next to its output
		// "-": in a directory of the stream's own, not the node's.
		if s.dl.Dir, err = os.MkdirTemp("", "minidis-yt-dlp-"); err != nil {
			return nil, err
		}
		r, w, err := os.Pipe()
		if err != nil {
			os.RemoveAll(s.dl.Dir)
			return nil, err
		}
		s.dl.Stdout, cmd.Stdin = w, r
		err = s.dl.Start()
		w.Close()
		if err != nil {
			r.Close()
			os.RemoveAll(s.dl.Dir)
			return nil, fmt.Errorf("start yt-dlp: %w", err)
		}
		defer r.Close() // ffmpeg has its own copy once started
	}

	if err := cmd.Start(); err != nil {
		s.Close()
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}
	s.ogg = newOggReader(out)
	return s, nil
}

// ffStream is a running ffmpeg, fed by yt-dlp (dl) for its links.
type ffStream struct {
	cmd      *exec.Cmd
	dl       *exec.Cmd
	ogg      *oggReader
	stderr   tail
	dlStderr tail
	// readMu is held while reading, so Close reaps ffmpeg only after the
	// read it interrupts returned, as Cmd.Wait closes the pipe being read.
	readMu  sync.Mutex
	once    sync.Once
	waitErr error
}

// tailSize is how much of a process's stderr is kept for its error.
const tailSize = 4 << 10

// tail keeps the last tailSize bytes written to it: the error a process
// ends with, without growing on a stream that keeps logging errors.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > tailSize {
		t.b = append(t.b[:0], t.b[len(t.b)-tailSize:]...)
	}
	return len(p), nil
}

// wait reaps both processes. yt-dlp's error comes first: when the download
// fails, ffmpeg only sees its input end.
func (s *ffStream) wait() error {
	s.once.Do(func() {
		var ffErr error
		if s.cmd.Process != nil {
			ffErr = s.cmd.Wait()
		}
		if s.dl != nil {
			if ffErr != nil {
				// yt-dlp learns ffmpeg is gone only when it next writes, which a download or a retry can put off.
				s.dl.Process.Kill()
			}
			err := s.dl.Wait()
			os.RemoveAll(s.dl.Dir)
			// Exited: a yt-dlp that failed on its own, not one killed above or by Close.
			if err != nil && s.dl.ProcessState.Exited() && len(s.dlStderr.b) > 0 {
				s.waitErr = fmt.Errorf("yt-dlp: %v: %s", err, bytes.TrimSpace(s.dlStderr.b))
				return
			}
		}
		if ffErr != nil {
			s.waitErr = fmt.Errorf("ffmpeg: %v: %s", ffErr, bytes.TrimSpace(s.stderr.b))
		}
	})
	return s.waitErr
}

func (s *ffStream) ReadFrame() ([]byte, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	pkt, err := s.ogg.Packet()
	if err == nil {
		return pkt, nil
	}
	if werr := s.wait(); werr != nil {
		return nil, werr
	}
	if err == io.EOF {
		return nil, io.EOF
	}
	return nil, err
}

func (s *ffStream) Close() error {
	for _, c := range []*exec.Cmd{s.cmd, s.dl} {
		if c != nil && c.Process != nil {
			c.Process.Kill()
		}
	}
	s.readMu.Lock() // the kill ends a blocked read with EOF
	defer s.readMu.Unlock()
	s.wait()
	return nil
}
