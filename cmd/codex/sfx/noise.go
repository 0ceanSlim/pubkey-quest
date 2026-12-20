package sfx

import (
	"fmt"
	"math"
	"math/rand"

	"pubkey-quest/types"
)

// svf is a state-variable filter (the trapezoidal form), stable while its
// cutoff moves every sample: what makes a swept-noise swoosh.
type svf struct{ ic1, ic2 float64 }

// step filters one sample at centre fc (Hz) and resonance q, giving the low,
// band (unity at the peak) and high outputs.
func (f *svf) step(x, fc, q float64) (low, band, high float64) {
	fc = math.Min(math.Max(fc, 20), synthRate*0.45)
	if q <= 0 {
		q = 1
	}
	g := math.Tan(math.Pi * fc / synthRate)
	k := 1 / q
	a1 := 1 / (1 + g*(g+k))
	a2 := g * a1
	a3 := g * a2
	v3 := x - f.ic2
	v1 := a1*f.ic1 + a2*v3
	v2 := f.ic2 + a2*f.ic1 + a3*v3
	f.ic1 = 2*v1 - f.ic1
	f.ic2 = 2*v2 - f.ic2
	return v2, v1 * k, x - k*v1 - v2
}

// renderNoise renders filtered noise (types.SfxNoise).
func renderNoise(n types.SfxNoise, rng *rand.Rand) ([]float64, error) {
	if n.FromHz <= 0 {
		return nil, fmt.Errorf("noise needs from_hz")
	}
	total := n.Attack + n.Hold + n.Release
	if total <= 0 || total > 4 {
		return nil, fmt.Errorf("noise must last 0–4 seconds (attack + hold + release)")
	}
	to := n.ToHz
	if to <= 0 {
		to = n.FromHz
	}
	curve := n.Curve
	if curve <= 0 {
		curve = 1
	}
	count := int(total * synthRate)
	out := make([]float64, count)
	var f svf
	for i := range out {
		t := float64(i) / synthRate
		fc := n.FromHz * math.Pow(to/n.FromHz, t/total)
		low, band, high := f.step(rng.Float64()*2-1, fc, n.Q)
		s := band
		switch n.Mode {
		case "low":
			s = low
		case "high":
			s = high
		case "", "band":
		default:
			return nil, fmt.Errorf("noise mode %q: want band, low or high", n.Mode)
		}
		var e float64
		switch {
		case t < n.Attack:
			e = t / n.Attack
		case t < n.Attack+n.Hold:
			e = 1
		default:
			e = math.Pow(1-(t-n.Attack-n.Hold)/math.Max(n.Release, 1e-6), curve)
		}
		out[i] = s * math.Max(e, 0)
	}
	return out, nil
}
