package sfx

import (
	"fmt"
	"math"
	"math/rand"

	"pubkey-quest/types"
)

// renderRing renders struck metal (types.SfxRing): a short click, then each
// partial as a sine ringing down exponentially.
func renderRing(r types.SfxRing, rng *rand.Rand) ([]float64, error) {
	if r.Hz <= 0 || len(r.Partials) == 0 {
		return nil, fmt.Errorf("ring needs hz and partials")
	}
	detune := math.Pow(2, r.Spread*(rng.Float64()*2-1)/12)
	longest := 0.0
	for _, p := range r.Partials {
		if p[1] <= 0 || p[1] > 4 {
			return nil, fmt.Errorf("ring partial decay must be 0–4 seconds")
		}
		longest = math.Max(longest, p[1])
	}
	out := make([]float64, int(longest*synthRate))
	for _, p := range r.Partials {
		hz := r.Hz * p[0] * detune
		if hz >= synthRate/2 {
			continue
		}
		phase := rng.Float64() * 2 * math.Pi
		k := math.Log(1000) / p[1] // 60 dB down after p[1] seconds
		for i := range out {
			t := float64(i) / synthRate
			out[i] += p[2] * math.Exp(-k*t) * math.Sin(2*math.Pi*hz*t+phase)
		}
	}
	strike := r.Strike
	if strike == 0 {
		strike = 0.5
	}
	var hp svf
	for i := 0; i < len(out) && float64(i) < 0.004*synthRate; i++ {
		_, _, high := hp.step(rng.Float64()*2-1, 4000, 0.7)
		out[i] += high * strike * (1 - float64(i)/(0.004*synthRate))
	}
	return out, nil
}
