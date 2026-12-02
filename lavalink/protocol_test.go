package lavalink

import (
	"encoding/json"
	"testing"
)

func TestFiltersDefaults(t *testing.T) {
	var f Filters
	if err := json.Unmarshal([]byte(`{"volume":0.5,"equalizer":[{"band":2,"gain":0.1}],"timescale":{"speed":1.5},
		"karaoke":{},"tremolo":{"depth":0.2},"distortion":{"offset":0.1},"channelMix":{"leftToRight":0.5},"lowPass":{},
		"vibrato":null,"pluginFilters":{"echo":{"delay":1}}}`), &f); err != nil {
		t.Fatal(err)
	}
	if *f.Volume != 0.5 || f.Equalizer[0] != (Band{Band: 2, Gain: 0.1}) || *f.Timescale != (Timescale{Speed: 1.5, Pitch: 1, Rate: 1}) ||
		*f.Karaoke != (Karaoke{Level: 1, MonoLevel: 1, FilterBand: 220, FilterWidth: 100}) || *f.Tremolo != (Tremolo{Frequency: 2, Depth: 0.2}) ||
		*f.Distortion != (Distortion{SinScale: 1, CosScale: 1, TanScale: 1, Offset: 0.1, Scale: 1}) ||
		*f.ChannelMix != (ChannelMix{LeftToLeft: 1, LeftToRight: 0.5, RightToRight: 1}) || *f.LowPass != (LowPass{Smoothing: 20}) ||
		f.Vibrato != nil || f.Rotation != nil || string(f.PluginFilters["echo"]) != `{"delay":1}` {
		t.Fatalf("filters = %+v, want Lavalink's defaults for the fields left out", f)
	}
	if err := json.Unmarshal([]byte(`{"timescale":{"speed":"fast"}}`), &f); err == nil {
		t.Error("bad timescale decoded")
	}
	if b, _ := json.Marshal(Filters{Timescale: &Timescale{Pitch: 1.2}}); string(b) != `{"timescale":{"pitch":1.2}}` {
		t.Errorf("marshal = %s, want the zero speed and rate left out", b)
	}
	b, _ := json.Marshal(Filters{Karaoke: &Karaoke{Level: 1}, Tremolo: &Tremolo{Frequency: 4}, Vibrato: &Vibrato{Frequency: 4}})
	if want := `{"karaoke":{"level":1,"monoLevel":0},"tremolo":{"frequency":4},"vibrato":{"frequency":4}}`; string(b) != want {
		t.Errorf("marshal = %s, want %s: zero depths and karaoke band left to the node's defaults", b, want)
	}
	// Keys match the fields as encoding/json matches them, whatever their case.
	if err := json.Unmarshal([]byte(`{"Timescale":{"pitch":2}}`), &f); err != nil || *f.Timescale != (Timescale{Speed: 1, Pitch: 2, Rate: 1}) {
		t.Errorf("Timescale = %+v, %v", f.Timescale, err)
	}
}
