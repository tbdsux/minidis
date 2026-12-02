package node

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/tbdsux/minidis/lavalink"
)

// eqBands are the equalizer bands' frequencies in Hz.
var eqBands = [...]float64{25, 40, 63, 100, 160, 250, 400, 630, 1000, 1600, 2500, 4000, 6300, 10000, 16000}

// audioFilters maps Lavalink's filters, in Lavalink's order, and then the
// player's volume onto an ffmpeg -af filter graph, or "" for none. Values
// are clamped to what ffmpeg takes, so a filter never fails a track.
func audioFilters(f Filters, volume int) string {
	var af []string
	add := func(format string, args ...any) { af = append(af, fmt.Sprintf(format, args...)) }
	if f.Volume != nil && *f.Volume != 1 {
		add("volume=%s", num(clamp(*f.Volume, 0, 5)))
	}
	var gains [len(eqBands)]float64
	for _, b := range f.Equalizer {
		if b.Band >= 0 && b.Band < len(gains) {
			gains[b.Band] = clamp(b.Gain, -0.25, 1)
		}
	}
	if gains != [len(eqBands)]float64{} {
		entries := make([]string, len(gains))
		for i, g := range gains {
			// Lavaplayer adds each band 4×gain times, so a band's level is 1+4×gain.
			entries[i] = fmt.Sprintf("entry(%s,%s)", num(eqBands[i]), num(20*math.Log10(max(1+4*g, 0.001))))
		}
		add("firequalizer=gain_entry='%s'", strings.Join(entries, ";"))
	}
	if k := f.Karaoke; k != nil && k.Level != 0 {
		// Each channel loses Level of the other, and gets back the middle's band around FilterBand.
		l := num(clamp(k.Level, 0, 1))
		add("asplit[ka][kb];[kb]pan=mono|c0=0.5*c0+0.5*c1,bandpass=f=%s:width_type=h:w=%s,volume=%s,pan=stereo|c0=c0|c1=c0[kc];"+
			"[ka]pan=stereo|c0=c0-%s*c1|c1=c1-%s*c0[kd];[kd][kc]amerge=inputs=2,pan=stereo|c0=c0+c2|c1=c1+c3",
			num(clamp(k.FilterBand, 1, 23999)), num(clamp(k.FilterWidth, 1, 99999)), num(clamp(k.Level, 0, 1)*clamp(k.MonoLevel, 0, 1)), l, l)
	}
	if speed, pitch, rate := timescale(f); speed != 1 || pitch != 1 || rate != 1 {
		// asetrate raises pitch and tempo by pitch×rate, then atempo sets the tempo to speed×rate.
		add("asetrate=%d,aresample=48000", int(math.Round(48000*pitch*rate)))
		t := speed / pitch
		for ; t < 0.5; t /= 0.5 {
			add("atempo=0.5") // atempo's lowest
		}
		if t != 1 {
			add("atempo=%s", num(t))
		}
	}
	if t := f.Tremolo; t != nil && t.Depth != 0 {
		add("tremolo=f=%s:d=%s", num(clamp(t.Frequency, 0.1, 20000)), num(clamp(t.Depth, 0, 1)))
	}
	if v := f.Vibrato; v != nil && v.Depth != 0 {
		add("vibrato=f=%s:d=%s", num(clamp(v.Frequency, 0.1, 14)), num(clamp(v.Depth, 0, 1)))
	}
	if d := f.Distortion; d != nil && *d != (lavalink.Distortion{SinScale: 1, CosScale: 1, TanScale: 1, Scale: 1}) {
		add("aeval=exprs='clip(%s+%s*(%s+sin(val(ch)*%s))*(%s+cos(val(ch)*%s))*(%s+tan(val(ch)*%s)),-1,1)':channel_layout=same",
			par(d.Offset), par(d.Scale), par(d.SinOffset), par(d.SinScale), par(d.CosOffset), par(d.CosScale), par(d.TanOffset), par(d.TanScale))
	}
	if r := f.Rotation; r != nil && r.RotationHz != 0 {
		add("apulsator=hz=%s", num(clamp(math.Abs(r.RotationHz), 0.01, 100)))
	}
	if m := f.ChannelMix; m != nil && *m != (lavalink.ChannelMix{LeftToLeft: 1, RightToRight: 1}) {
		add("pan=stereo|c0=%s*c0+%s*c1|c1=%s*c0+%s*c1", num(clamp(m.LeftToLeft, 0, 1)), num(clamp(m.RightToLeft, 0, 1)),
			num(clamp(m.LeftToRight, 0, 1)), num(clamp(m.RightToRight, 0, 1)))
	}
	if lp := f.LowPass; lp != nil && lp.Smoothing > 1 {
		// Lavaplayer's low pass moves 1/Smoothing of the way to each sample: a one-pole filter at this cutoff.
		add("lowpass=f=%s:p=1", num(min(-48000*math.Log(1-1/lp.Smoothing)/(2*math.Pi), 999999)))
	}
	if len(af) > 0 {
		af = append([]string{"aformat=sample_rates=48000:channel_layouts=stereo"}, af...)
	}
	if volume != 100 {
		add("volume=%s", strconv.FormatFloat(float64(volume)/100, 'f', 2, 64))
	}
	return strings.Join(af, ",")
}

// timescale is f's speed, pitch and rate, clamped to 0.1 to 10.
func timescale(f Filters) (speed, pitch, rate float64) {
	if t := f.Timescale; t != nil {
		return clamp(t.Speed, 0.1, 10), clamp(t.Pitch, 0.1, 10), clamp(t.Rate, 0.1, 10)
	}
	return 1, 1, 1
}

func clamp(v, lo, hi float64) float64 { return min(max(v, lo), hi) }

// num formats v without an exponent, which ffmpeg's options and expressions all read.
func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// par is num in parentheses, so a negative v is safe inside an expression.
func par(v float64) string { return "(" + num(v) + ")" }
