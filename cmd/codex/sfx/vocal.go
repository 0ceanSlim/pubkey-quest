package sfx

import (
	"fmt"
	"math"
	"math/rand"
	"strings"

	"pubkey-quest/types"
)

// A vocal is formant synthesis, the trick old speech chips used: a buzz at
// the voice's pitch (plus breath noise) through three band-pass filters set
// to a vowel's resonances. Sliding pitch and vowel makes a grunt, a shout, a
// roar or a moan.

// formants are a vowel's first three resonances (Hz), an adult's.
var formants = map[string][3]float64{
	"a":  {730, 1090, 2440}, // father
	"e":  {530, 1840, 2480}, // bed
	"i":  {270, 2290, 3010}, // see
	"o":  {570, 840, 2410},  // law/go
	"u":  {300, 870, 2240},  // boot
	"uh": {640, 1190, 2390}, // cup
	"er": {490, 1350, 1690}, // bird
	"ae": {660, 1720, 2410}, // cat
	"aw": {590, 880, 2540},  // caught
}

// formantGain and formantQ weigh and sharpen the three resonances.
var (
	formantGain = [3]float64{1, 0.5, 0.25}
	formantBW   = [3]float64{90, 110, 160}
)

func renderVocal(v types.SfxVocal, rng *rand.Rand) ([]float64, error) {
	var out []float64
	var err error
	switch v.Model {
	case "":
		out, err = renderBuzz(v, rng)
	case "glottal":
		out, err = renderGlottal(v, rng)
	default:
		return nil, fmt.Errorf("unknown voice model %q", v.Model)
	}
	if err != nil || v.Room <= 0 {
		return out, err
	}
	return addRoom(out, v.Room), nil
}

// renderBuzz is the first voice model: a saw through three parallel formants.
func renderBuzz(v types.SfxVocal, rng *rand.Rand) ([]float64, error) {
	if v.Seconds <= 0 || v.Seconds > 4 {
		return nil, fmt.Errorf("voice seconds must be 0–4")
	}
	if len(v.Pitch) == 0 {
		return nil, fmt.Errorf("voice needs a pitch curve")
	}
	var vowels [][3]float64
	for _, name := range strings.Fields(v.Vowels) {
		f, ok := formants[name]
		if !ok {
			return nil, fmt.Errorf("unknown vowel %q", name)
		}
		vowels = append(vowels, f)
	}
	if len(vowels) == 0 {
		return nil, fmt.Errorf("voice needs vowels")
	}
	shift := v.Shift
	if shift <= 0 {
		shift = 1
	}
	attack, release := v.Attack, v.Release
	if attack <= 0 {
		attack = 0.02
	}
	if release <= 0 {
		release = 0.08
	}

	voiced := int(v.Seconds * synthRate)
	hiss := int(v.Hiss * synthRate)
	out := make([]float64, voiced+hiss)
	var filters [3]svf
	var hissF svf
	phase, sub, wobble := 0.0, 1.0, 0.0
	for i := 0; i < voiced; i++ {
		t := float64(i) / synthRate
		k := t / v.Seconds

		// Pitch: the curve, a vibrato, and a slow random wobble.
		hz := curveAt(v.Pitch, k)
		if v.VibRate > 0 {
			hz *= math.Pow(2, v.VibDepth*math.Sin(2*math.Pi*v.VibRate*t)/12)
		}
		if v.Jitter > 0 {
			wobble += (rng.Float64()*2 - 1) * 0.02
			wobble *= 0.995
			hz *= 1 + wobble*v.Jitter
		}

		// The buzz: a saw (softened with polyBLEP), rough with a growl that
		// flips every other cycle's level (a subharmonic), breathy with noise.
		dt := hz / synthRate
		phase += dt
		if phase >= 1 {
			phase--
			if rng.Float64() < 0.5+v.Growl*0.5 {
				sub = -sub
			}
		}
		buzz := 2*phase - 1 - polyBLEP(phase, dt)
		buzz *= 1 - v.Growl*0.6*(1+sub)/2
		breath := rng.Float64()*2 - 1
		src := buzz*(1-v.Breath) + breath*v.Breath*1.5
		if t < v.Aspirate {
			src = breath * 1.2 // an "h": breath alone through the vowel
		}

		// The throat: three resonances, gliding vowel to vowel.
		f := vowelAt(vowels, k)
		s := 0.0
		for j := range filters {
			fc := f[j] * shift
			_, band, _ := filters[j].step(src, fc, fc/formantBW[j])
			s += band * formantGain[j]
		}

		e := 1.0
		if t < attack {
			e = t / attack
		}
		if left := v.Seconds - t; left < release {
			e *= left / release
		}
		out[i] = s * e
	}
	// A trailing hiss: an "f" (oof) or "s".
	for i := 0; i < hiss; i++ {
		t := float64(i) / float64(hiss)
		_, _, high := hissF.step(rng.Float64()*2-1, 2500, 0.7)
		out[voiced+i] = high * 0.35 * (1 - t) * math.Min(1, float64(i)/(0.01*synthRate))
	}
	return out, nil
}

// curveAt reads a [[t, value], ...] curve at k (0–1), linearly.
func curveAt(c [][2]float64, k float64) float64 {
	if k <= c[0][0] {
		return c[0][1]
	}
	for i := 1; i < len(c); i++ {
		if k <= c[i][0] {
			a, b := c[i-1], c[i]
			if b[0] == a[0] {
				return b[1]
			}
			return a[1] + (b[1]-a[1])*(k-a[0])/(b[0]-a[0])
		}
	}
	return c[len(c)-1][1]
}

// vowelAt glides between evenly spread vowels.
func vowelAt(v [][3]float64, k float64) [3]float64 {
	if len(v) == 1 {
		return v[0]
	}
	x := k * float64(len(v)-1)
	i := int(x)
	if i >= len(v)-1 {
		return v[len(v)-1]
	}
	fr := x - float64(i)
	var out [3]float64
	for j := range out {
		out[j] = v[i][j] + (v[i+1][j]-v[i][j])*fr
	}
	return out
}

// polyBLEP smooths a saw's jump so a low buzz doesn't alias to grit.
func polyBLEP(t, dt float64) float64 {
	switch {
	case t < dt:
		t /= dt
		return t + t - t*t - 1
	case t > 1-dt:
		t = (t - 1) / dt
		return t*t + t + t + 1
	}
	return 0
}

// The glottal model's extra resonances (F4, F5) and the five bandwidths.
var (
	upperFormants = [2]float64{3300, 3750}
	cascadeBW     = [5]float64{70, 100, 150, 250, 300}
)

// glottalFlow is one cycle's airflow through the vocal folds (Rosenberg's
// pulse): opening over 40% of the cycle, closing over 16%, then shut.
func glottalFlow(ph float64) float64 {
	const open, close = 0.4, 0.16
	switch {
	case ph < open:
		return 0.5 * (1 - math.Cos(math.Pi*ph/open))
	case ph < open+close:
		return math.Cos(math.Pi / 2 * (ph - open) / close)
	}
	return 0
}

// resonator is Klatt's two-pole resonator, unity gain at 0 Hz, so a cascade
// of them gives each formant its natural level.
type resonator struct{ y1, y2 float64 }

func (r *resonator) step(x, f, bw float64) float64 {
	f = math.Min(f, synthRate*0.45)
	c := -math.Exp(-2 * math.Pi * bw / synthRate)
	b := 2 * math.Exp(-math.Pi*bw/synthRate) * math.Cos(2*math.Pi*f/synthRate)
	y := (1-b-c)*x + b*r.y1 + c*r.y2
	r.y2, r.y1 = r.y1, y
	return y
}

// renderGlottal is the natural voice model: the airflow pulse's slope (which
// is what the lips radiate) with per-cycle jitter and shimmer and breath that
// rides each opening, through a cascade of five formants.
func renderGlottal(v types.SfxVocal, rng *rand.Rand) ([]float64, error) {
	if v.Seconds <= 0 || v.Seconds > 4 {
		return nil, fmt.Errorf("voice seconds must be 0–4")
	}
	if len(v.Pitch) == 0 {
		return nil, fmt.Errorf("voice needs a pitch curve")
	}
	var vowels [][3]float64
	for _, name := range strings.Fields(v.Vowels) {
		f, ok := formants[name]
		if !ok {
			return nil, fmt.Errorf("unknown vowel %q", name)
		}
		vowels = append(vowels, f)
	}
	if len(vowels) == 0 {
		return nil, fmt.Errorf("voice needs vowels")
	}
	shift := pick(v.Shift, 1)
	attack, release := pick(v.Attack, 0.02), pick(v.Release, 0.08)

	voiced := int(v.Seconds * synthRate)
	hiss := int(v.Hiss * synthRate)
	out := make([]float64, voiced+hiss)
	var cascade [5]resonator
	var hissF svf
	var breathF svf
	ph, prevFlow, emph := 0.0, 0.0, 0.0
	cycleHz, cycleAmp, drift, sub := 0.0, 1.0, 0.0, 1.0
	for i := 0; i < voiced; i++ {
		t := float64(i) / synthRate
		k := t / v.Seconds

		hz := curveAt(v.Pitch, k)
		if v.VibRate > 0 {
			hz *= math.Pow(2, v.VibDepth*math.Sin(2*math.Pi*v.VibRate*t)/12)
		}
		// A slow drift every voice has, more with Jitter.
		drift += rng.NormFloat64() * 0.0004
		drift *= 0.9995
		hz *= 1 + drift*(1+v.Jitter*3)
		if cycleHz == 0 {
			cycleHz = hz
		}

		ph += cycleHz / synthRate
		if ph >= 1 {
			// A new cycle: its own small error in pitch (jitter) and level
			// (shimmer), and for a growl, every other cycle weaker.
			ph--
			cycleHz = hz * (1 + rng.NormFloat64()*0.006*(0.3+v.Jitter))
			cycleAmp = 1 + rng.NormFloat64()*0.04*(0.3+v.Jitter)
			if rng.Float64() < 0.5+v.Growl*0.5 {
				sub = -sub
			}
		}
		flow := glottalFlow(ph)
		slope := (flow - prevFlow) * synthRate / cycleHz / 8
		prevFlow = flow
		amp := cycleAmp * (1 - v.Growl*0.5*(1+sub)/2)

		// Breath: noise, louder while the folds are open, softened a little.
		_, breath, _ := breathF.step(rng.NormFloat64()*0.5, 2500, 0.5)
		src := slope*amp*(1-v.Breath*0.7) + breath*v.Breath*(0.35+0.65*flow)
		if t < v.Aspirate {
			src = breath * 1.5 // an "h": breath alone through the throat
		}

		f := vowelAt(vowels, k)
		freqs := [5]float64{f[0], f[1], f[2], upperFormants[0], upperFormants[1]}
		s := src
		for j := range cascade {
			s = cascade[j].step(s, freqs[j]*shift, cascadeBW[j]*math.Sqrt(shift))
		}
		// Pre-emphasis: lifts the upper formants (presence) the cascade dulls.
		s, emph = s-0.9*emph, s

		e := 1.0
		if t < attack {
			e = t / attack
		}
		if left := v.Seconds - t; left < release {
			e *= left / release
		}
		out[i] = s * e
	}
	for i := 0; i < hiss; i++ {
		t := float64(i) / float64(hiss)
		_, _, high := hissF.step(rng.Float64()*2-1, 2500, 0.7)
		out[voiced+i] = high * 0.05 * (1 - t) * math.Min(1, float64(i)/(0.01*synthRate))
	}
	return out, nil
}

// addRoom adds a small room: a few early reflections and a short damped tail.
func addRoom(in []float64, room float64) []float64 {
	taps := [][2]float64{{0.011, 0.35}, {0.017, 0.28}, {0.023, 0.22}, {0.031, 0.17}, {0.043, 0.12}}
	tail := int(0.25 * synthRate)
	out := make([]float64, len(in)+tail)
	copy(out, in)
	wet := make([]float64, len(out))
	for _, tp := range taps {
		d := int(tp[0] * synthRate)
		for i, x := range in {
			wet[i+d] += x * tp[1]
		}
	}
	// One damped feedback comb for the tail.
	d := 1632 // 37 ms
	lp := 0.0
	for i := d; i < len(wet); i++ {
		lp = lp*0.4 + wet[i-d]*0.6
		wet[i] += lp * 0.45
	}
	for i := range out {
		out[i] += wet[i] * room
	}
	return out
}
