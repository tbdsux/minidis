package node

import (
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tbdsux/minidis/lavalink"
)

func ptr[T any](v T) *T { return &v }

// allFilters sets every filter Lavalink has.
var allFilters = Filters{
	Volume:     ptr(0.8),
	Equalizer:  []lavalink.Band{{Band: 1, Gain: 0.25}, {Band: 2, Gain: -0.25}, {Band: 99, Gain: 1}},
	Karaoke:    &lavalink.Karaoke{Level: 1, MonoLevel: 0.5, FilterBand: 220, FilterWidth: 100},
	Timescale:  &lavalink.Timescale{Speed: 2, Pitch: 1.1, Rate: 1},
	Tremolo:    &lavalink.Tremolo{Frequency: 4, Depth: 0.5},
	Vibrato:    &lavalink.Vibrato{Frequency: 30, Depth: 0.5},
	Distortion: &lavalink.Distortion{SinOffset: 0.1, SinScale: -2, CosScale: 1, TanScale: 1, Scale: 1},
	Rotation:   &lavalink.Rotation{RotationHz: -0.2},
	ChannelMix: &lavalink.ChannelMix{LeftToLeft: 0.5, LeftToRight: 0.5, RightToLeft: 0.5, RightToRight: 0.5},
	LowPass:    &lavalink.LowPass{Smoothing: 20},
}

func TestAudioFilters(t *testing.T) {
	joined := audioFilters(allFilters, 50)
	for _, want := range []string{
		"aformat=sample_rates=48000:channel_layouts=stereo,volume=0.8,firequalizer=gain_entry='entry(25,0);entry(40,6.020599913279624);entry(63,-60);entry(100,0);",
		";entry(16000,0)',asplit[ka][kb];[kb]pan=mono|c0=0.5*c0+0.5*c1,",
		"bandpass=f=220:width_type=h:w=100,volume=0.5,",
		"[ka]pan=stereo|c0=c0-1*c1|c1=c1-1*c0[kd];[kd][kc]amerge=inputs=2,pan=stereo|c0=c0+c2|c1=c1+c3,",
		",asetrate=52800,aresample=48000,atempo=1.8181818181818181,",
		",tremolo=f=4:d=0.5,vibrato=f=14:d=0.5,",
		",aeval=exprs='clip((0)+(1)*((0.1)+sin(val(ch)*(-2)))*((0)+cos(val(ch)*(1)))*((0)+tan(val(ch)*(1))),-1,1)':channel_layout=same,",
		",apulsator=hz=0.2,pan=stereo|c0=0.5*c0+0.5*c1|c1=0.5*c0+0.5*c1,",
		",lowpass=f=391.8",
		":p=1,volume=0.50",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("filters missing %q:\n%s", want, joined)
		}
	}

	if got := audioFilters(Filters{Timescale: &lavalink.Timescale{Speed: 0.2, Pitch: 1, Rate: 1}}, 100); !strings.HasSuffix(got,
		",asetrate=48000,aresample=48000,atempo=0.5,atempo=0.5,atempo=0.8") {
		t.Errorf("slow timescale = %q, want atempo chained down to 0.2", got)
	}
	off := Filters{Volume: ptr(1.0), Equalizer: []lavalink.Band{{Band: 3}}, Karaoke: &lavalink.Karaoke{Level: -1}, Timescale: &lavalink.Timescale{Speed: 1, Pitch: 1, Rate: 1},
		Tremolo: &lavalink.Tremolo{Frequency: 2, Depth: -1}, Vibrato: &lavalink.Vibrato{Frequency: 2, Depth: -1}, Rotation: &lavalink.Rotation{}, LowPass: &lavalink.LowPass{Smoothing: 1},
		Distortion: &lavalink.Distortion{SinScale: 1, CosScale: 1, TanScale: 1, Scale: 1}, ChannelMix: &lavalink.ChannelMix{LeftToLeft: 1, RightToRight: 1}}
	if got := audioFilters(off, 100); got != "" {
		t.Errorf("filters that change nothing = %q, want none", got)
	}
}

// TestFiltersPlay runs every filter through real ffmpeg on a 1s tone: at
// speed 2, it lasts half as long.
func TestFiltersPlay(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-ac", "1",
		filepath.Join(dir, "tone.wav")).CombinedOutput(); err != nil {
		t.Fatalf("make tone: %v %s", err, out)
	}
	f := &FFmpeg{LocalDir: dir}
	fr, err := f.Open(context.Background(), TrackInfo{Identifier: "tone.wav"}, 0, 50, allFilters)
	if err != nil {
		t.Fatal(err)
	}
	defer fr.Close()
	n := 0
	for {
		if _, err := fr.ReadFrame(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n < 22 || n > 30 {
		t.Fatalf("%d frames, want about 25", n)
	}
}
