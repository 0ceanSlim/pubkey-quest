package sfx

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"testing"
)

const testData = "../../../game-data/systems/sfx.json"

// Every sound renders, deterministically, to a playable WAV of a sane length
// that isn't near-silent.
func TestRenderAllSounds(t *testing.T) {
	f, err := Load(testData)
	if err != nil {
		t.Fatal(err)
	}
	a, err := RenderAll(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RenderAll(f)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(a))
	for id := range a {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		r := a[id]
		if !bytes.Equal(r.WAV, b[id].WAV) {
			t.Errorf("%s: two renders differ", id)
		}
		if string(r.WAV[0:4]) != "RIFF" || string(r.WAV[8:16]) != "WAVEfmt " || string(r.WAV[36:40]) != "data" {
			t.Errorf("%s: bad WAV header", id)
		}
		if n := binary.LittleEndian.Uint32(r.WAV[40:44]); int(n) != len(r.WAV)-44 {
			t.Errorf("%s: data size %d, file holds %d", id, n, len(r.WAV)-44)
		}
		max := 4.0
		if f.Sounds[strings.SplitN(id, ".", 2)[0]].Group == "music" {
			max = 60
		}
		if r.Seconds < 0.02 || r.Seconds > max { // a footfall on stone is barely 0.03s
			t.Errorf("%s: %.2fs long", id, r.Seconds)
		}
		rms, loud := level(r.WAV[44:], int(binary.LittleEndian.Uint16(r.WAV[34:36])))
		if loud < 0.02 {
			t.Errorf("%s: almost silent (%.0f%% of it above -30 dB)", id, loud*100)
		}
		t.Logf("%-16s %5.2fs  rms %.2f  loud %3.0f%%  %5d bytes", id, r.Seconds, rms, loud*100, len(r.WAV))
	}
}

// level is a PCM buffer's RMS and the share of it louder than -30 dB.
func level(pcm []byte, bits int) (rms, loud float64) {
	var vals []float64
	if bits == 16 {
		for i := 0; i+1 < len(pcm); i += 2 {
			vals = append(vals, float64(int16(binary.LittleEndian.Uint16(pcm[i:])))/32767)
		}
	} else {
		for _, b := range pcm {
			vals = append(vals, (float64(b)-128)/127)
		}
	}
	sum, n := 0.0, 0
	for _, v := range vals {
		sum += v * v
		if math.Abs(v) > 0.0316 {
			n++
		}
	}
	return math.Sqrt(sum / float64(len(vals))), float64(n) / float64(len(vals))
}

func TestNoteFreq(t *testing.T) {
	for name, want := range map[string]float64{"A4": 440, "C5": 523.25, "F#4": 369.99, "Bb3": 233.08} {
		got, err := noteFreq(name)
		if err != nil || math.Abs(got-want) > 0.05 {
			t.Errorf("%s = %.2f (%v), want %.2f", name, got, err, want)
		}
	}
	if _, err := parseNotes("C5/8 r/16. k/4", true); err != nil {
		t.Error(err)
	}
	if _, err := parseNotes("C5", false); err == nil {
		t.Error("a note with no length should fail")
	}
}
