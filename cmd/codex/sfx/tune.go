package sfx

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"pubkey-quest/types"
)

// A tune is a GBC-style jingle: pulse voices with a duty cycle, a 4-bit
// triangle (the wave channel), and a noise voice from a 15-bit LFSR, each
// playing a note list; or an AdLib-style FM voice (two operators) for brass,
// bells and organ.

// note is one parsed token of a voice.
type note struct {
	freq  float64 // Hz; 0 = rest
	drum  string  // noise voice: k, s, h, or "" (a pitched noise clock)
	beats float64 // length in quarter-note beats
}

var semitone = map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}

// parseNotes reads a voice's note list (see types.SfxVoice).
func parseNotes(s string, noise bool) ([]note, error) {
	var out []note
	for _, tok := range strings.Fields(s) {
		pitch, lenPart, ok := strings.Cut(tok, "/")
		if !ok {
			return nil, fmt.Errorf("note %q: want <pitch>/<len>", tok)
		}
		dotted := strings.HasSuffix(lenPart, ".")
		lenPart = strings.TrimSuffix(lenPart, ".")
		den, err := strconv.Atoi(lenPart)
		if err != nil || den <= 0 || den > 64 {
			return nil, fmt.Errorf("note %q: bad length", tok)
		}
		n := note{beats: 4.0 / float64(den)}
		if dotted {
			n.beats *= 1.5
		}
		switch {
		case pitch == "r":
		case noise && (pitch == "k" || pitch == "s" || pitch == "h"):
			n.drum = pitch
		default:
			f, err := noteFreq(pitch)
			if err != nil {
				return nil, fmt.Errorf("note %q: %v", tok, err)
			}
			n.freq = f
		}
		out = append(out, n)
	}
	return out, nil
}

// noteFreq turns "C5", "F#4" or "Bb3" into Hz (A4 = 440).
func noteFreq(name string) (float64, error) {
	if len(name) < 2 {
		return 0, fmt.Errorf("bad pitch")
	}
	base, ok := semitone[name[0]]
	if !ok {
		return 0, fmt.Errorf("bad pitch")
	}
	rest := name[1:]
	switch {
	case strings.HasPrefix(rest, "#"):
		base++
		rest = rest[1:]
	case strings.HasPrefix(rest, "b"):
		base--
		rest = rest[1:]
	}
	oct, err := strconv.Atoi(rest)
	if err != nil || oct < 0 || oct > 8 {
		return 0, fmt.Errorf("bad octave")
	}
	midi := (oct+1)*12 + base
	return 440 * math.Pow(2, float64(midi-69)/12), nil
}

// renderTune renders a tune at synthRate.
func renderTune(t types.SfxTune) ([]float64, error) {
	if t.BPM <= 0 {
		return nil, fmt.Errorf("tune needs a bpm")
	}
	beat := 60.0 / t.BPM
	var mix []float64
	for vi, v := range t.Voices {
		notes, err := parseNotes(v.Notes, v.Wave == "noise")
		if err != nil {
			return nil, fmt.Errorf("voice %d: %v", vi, err)
		}
		buf, err := renderVoice(v, notes, beat)
		if err != nil {
			return nil, fmt.Errorf("voice %d: %v", vi, err)
		}
		mix = mixInto(mix, buf, 0, 1)
	}
	return mix, nil
}

func renderVoice(v types.SfxVoice, notes []note, beat float64) ([]float64, error) {
	switch v.Wave {
	case "square", "triangle", "saw", "noise", "fm":
	default:
		return nil, fmt.Errorf("unknown wave %q", v.Wave)
	}
	duty := v.Duty
	if duty <= 0 {
		duty = 0.5
	}
	vol := v.Volume
	if vol <= 0 {
		vol = 0.6
	}
	gate := v.Gate
	if gate <= 0 {
		gate = 0.9
	}

	ratio := pick(v.Ratio, 1)
	index := pick(v.Index, 2)
	indexEnd := 1.0
	if v.IndexEnd != nil {
		indexEnd = *v.IndexEnd
	}

	start := int(v.Delay * synthRate)
	out := make([]float64, start)
	lfsr := uint16(0x7fff)
	for _, n := range notes {
		total := int(n.beats * beat * synthRate)
		on := int(float64(total) * gate)
		seg := make([]float64, total)
		if n.freq > 0 || n.drum != "" {
			freq, decay, short := n.freq, v.Decay, false
			if v.Wave == "noise" {
				// The noise clock: a drum preset, or the note's pitch × 16.
				switch n.drum {
				case "k":
					freq, decay = 700, pick(decay, 0.09)
				case "s":
					freq, decay = 6000, pick(decay, 0.14)
				case "h":
					freq, decay, short = 16000, pick(decay, 0.04), true
				default:
					freq *= 16
				}
			}
			phase, clock, held := 0.0, 0.0, 1.0
			mphase, fb := 0.0, 0.0
			for i := 0; i < on; i++ {
				t := float64(i) / synthRate
				var s float64
				switch v.Wave {
				case "square":
					if phase < duty {
						s = 1
					} else {
						s = -1
					}
				case "triangle":
					tri := 1 - 4*math.Abs(phase-0.5) // -1..1
					s = math.Round(tri*7.5) / 7.5    // 4-bit steps, like the wave channel
				case "saw":
					s = 1 - 2*phase
				case "fm":
					// The modulator (with feedback) bends the carrier's phase;
					// its depth falls from Index toward IndexEnd × Index.
					idx := index
					if v.IndexDecay > 0 {
						k := math.Min(t/v.IndexDecay, 1)
						idx *= 1 - (1-indexEnd)*k
					}
					m := math.Sin(2*math.Pi*mphase + v.Feedback*math.Pi*fb)
					fb = m
					s = math.Sin(2*math.Pi*phase + idx*m)
					mphase += n.freq * ratio / synthRate
					mphase -= math.Floor(mphase)
				case "noise":
					clock += freq / synthRate
					for clock >= 1 {
						clock--
						bit := (lfsr ^ (lfsr >> 1)) & 1
						lfsr = (lfsr >> 1) | (bit << 14)
						if short {
							lfsr = (lfsr &^ (1 << 6)) | (bit << 6)
						}
					}
					if lfsr&1 == 0 {
						held = 1
					} else {
						held = -1
					}
					s = held
				}
				phase += n.freq / synthRate
				phase -= math.Floor(phase)
				seg[i] = s * vol * noteEnv(t, float64(on)/synthRate, decay, v.Sustain)
			}
		}
		out = append(out, seg...)
	}
	return out, nil
}

// noteEnv is a note's volume: a 2 ms attack, an optional fall to sustain, and
// an 8 ms release at the end of the sounding part.
func noteEnv(t, length, decay, sustain float64) float64 {
	const attack, release = 0.002, 0.008
	e := 1.0
	if t < attack {
		e = t / attack
	}
	if decay > 0 {
		k := t / decay
		if k > 1 {
			k = 1
		}
		e *= 1 - (1-sustain)*k
	}
	if left := length - t; left < release {
		e *= left / release
	}
	if e < 0 {
		return 0
	}
	return e
}

func pick(v, def float64) float64 {
	if v > 0 {
		return v
	}
	return def
}
