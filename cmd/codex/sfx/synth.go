// Package sfx renders game-data/systems/sfx.json into the game's sound effect
// files (www/res/sfx/<id>.wav + manifest.json). See docs/draft/sound-effects.md.
//
// Three kinds of sound: an sfxr-style synth (synth.go), a GBC-style tune
// (tune.go), and layers of either. Everything renders at 44.1 kHz in float,
// then is mixed, peak-normalized and written at the file format's rate and
// bit depth (wav.go), which is where the 8-bit crunch comes from.
package sfx

import (
	"math"
	"math/rand"

	"pubkey-quest/types"
)

// synthRate is the internal render rate (sfxr's own).
const synthRate = 44100

// maxSynthSamples caps a synth at 4 seconds (a sound that never ends).
const maxSynthSamples = synthRate * 4

// synthState is one running sfxr voice: our own Go implementation of the
// algorithm sfxr (DrPetter) and jsfxr use, so their parameters mean the same
// thing here.
type synthState struct {
	p   types.SfxSynth
	rng *rand.Rand

	phase       int
	fperiod     float64
	fmaxperiod  float64
	fslide      float64
	fdslide     float64
	period      int
	squareDuty  float64
	squareSlide float64

	envStage  int
	envTime   int
	envLength [3]int
	envVol    float64

	fphase  float64
	fdphase float64
	iphase  int
	phaser  [1024]float64
	ipp     int
	noise   [32]float64

	fltp, fltdp, fltw, fltwD, fltdmp, fltphp, flthp, flthpD float64

	vibPhase, vibSpeed, vibAmp float64

	repTime, repLimit int
	arpTime, arpLimit int
	arpMod            float64

	playing bool
}

// renderSynth renders an sfxr sound at synthRate.
func renderSynth(p types.SfxSynth, rng *rand.Rand) []float64 {
	s := &synthState{p: p, rng: rng, playing: true}
	s.reset(false)
	out := make([]float64, 0, synthRate)
	for s.playing && len(out) < maxSynthSamples {
		out = append(out, s.sample())
	}
	return out
}

func (s *synthState) reset(restart bool) {
	p := &s.p
	if !restart {
		s.phase = 0
	}
	s.fperiod = 100.0 / (p.BaseFreq*p.BaseFreq + 0.001)
	s.period = int(s.fperiod)
	s.fmaxperiod = 100.0 / (p.FreqLimit*p.FreqLimit + 0.001)
	s.fslide = 1.0 - math.Pow(p.FreqRamp, 3)*0.01
	s.fdslide = -math.Pow(p.FreqDramp, 3) * 0.000001
	s.squareDuty = 0.5 - p.Duty*0.5
	s.squareSlide = -p.DutyRamp * 0.00005
	if p.ArpMod >= 0 {
		s.arpMod = 1.0 - p.ArpMod*p.ArpMod*0.9
	} else {
		s.arpMod = 1.0 + p.ArpMod*p.ArpMod*10.0
	}
	s.arpTime = 0
	s.arpLimit = int(math.Pow(1.0-p.ArpSpeed, 2)*20000 + 32)
	if p.ArpSpeed == 1.0 {
		s.arpLimit = 0
	}
	if restart {
		return
	}

	s.fltp, s.fltdp = 0, 0
	s.fltw = math.Pow(p.LpfFreq, 3) * 0.1
	s.fltwD = 1.0 + p.LpfRamp*0.0001
	s.fltdmp = 5.0 / (1.0 + p.LpfResonance*p.LpfResonance*20.0) * (0.01 + s.fltw)
	if s.fltdmp > 0.8 {
		s.fltdmp = 0.8
	}
	s.fltphp = 0
	s.flthp = p.HpfFreq * p.HpfFreq * 0.1
	s.flthpD = 1.0 + p.HpfRamp*0.0003

	s.vibPhase = 0
	s.vibSpeed = p.VibSpeed * p.VibSpeed * 0.01
	s.vibAmp = p.VibStrength * 0.5

	s.envVol = 0
	s.envStage = 0
	s.envTime = 0
	s.envLength[0] = int(p.EnvAttack * p.EnvAttack * 100000.0)
	s.envLength[1] = int(p.EnvSustain * p.EnvSustain * 100000.0)
	s.envLength[2] = int(p.EnvDecay * p.EnvDecay * 100000.0)

	s.fphase = p.PhaOffset * p.PhaOffset * 1020.0
	if p.PhaOffset < 0 {
		s.fphase = -s.fphase
	}
	s.fdphase = p.PhaRamp * p.PhaRamp * 1.0
	if p.PhaRamp < 0 {
		s.fdphase = -s.fdphase
	}
	s.iphase = absInt(int(s.fphase))
	s.ipp = 0
	for i := range s.phaser {
		s.phaser[i] = 0
	}
	s.fillNoise()

	s.repTime = 0
	s.repLimit = int(math.Pow(1.0-p.RepeatSpeed, 2)*20000 + 32)
	if p.RepeatSpeed == 0 {
		s.repLimit = 0
	}
}

func (s *synthState) fillNoise() {
	for i := range s.noise {
		s.noise[i] = s.rng.Float64()*2 - 1
	}
}

// sample advances one output sample (8× supersampled, as sfxr does).
func (s *synthState) sample() float64 {
	p := &s.p

	s.repTime++
	if s.repLimit != 0 && s.repTime >= s.repLimit {
		s.repTime = 0
		s.reset(true)
	}

	s.arpTime++
	if s.arpLimit != 0 && s.arpTime >= s.arpLimit {
		s.arpLimit = 0
		s.fperiod *= s.arpMod
	}

	s.fslide += s.fdslide
	s.fperiod *= s.fslide
	if s.fperiod > s.fmaxperiod {
		s.fperiod = s.fmaxperiod
		if p.FreqLimit > 0 {
			s.playing = false
		}
	}
	rfperiod := s.fperiod
	if s.vibAmp > 0 {
		s.vibPhase += s.vibSpeed
		rfperiod = s.fperiod * (1.0 + math.Sin(s.vibPhase)*s.vibAmp)
	}
	s.period = int(rfperiod)
	if s.period < 8 {
		s.period = 8
	}

	s.squareDuty += s.squareSlide
	if s.squareDuty < 0 {
		s.squareDuty = 0
	}
	if s.squareDuty > 0.5 {
		s.squareDuty = 0.5
	}

	// Envelope: attack, sustain (with punch), decay.
	s.envTime++
	for s.envStage < 3 && s.envTime > s.envLength[s.envStage] {
		s.envTime = 0
		s.envStage++
	}
	if s.envStage >= 3 {
		s.playing = false
		return 0
	}
	l := float64(maxInt(s.envLength[s.envStage], 1))
	switch s.envStage {
	case 0:
		s.envVol = float64(s.envTime) / l
	case 1:
		s.envVol = 1.0 + (1.0-float64(s.envTime)/l)*2.0*p.EnvPunch
	case 2:
		s.envVol = 1.0 - float64(s.envTime)/l
	}

	// Phaser step.
	s.fphase += s.fdphase
	s.iphase = absInt(int(s.fphase))
	if s.iphase > 1023 {
		s.iphase = 1023
	}

	if s.flthpD != 0 {
		s.flthp *= s.flthpD
		if s.flthp < 0.00001 {
			s.flthp = 0.00001
		}
		if s.flthp > 0.1 {
			s.flthp = 0.1
		}
	}

	ssample := 0.0
	for si := 0; si < 8; si++ {
		s.phase++
		if s.phase >= s.period {
			s.phase %= s.period
			if p.WaveType == 3 {
				s.fillNoise()
			}
		}
		fp := float64(s.phase) / float64(s.period)
		var v float64
		switch p.WaveType {
		case 0:
			if fp < s.squareDuty {
				v = 0.5
			} else {
				v = -0.5
			}
		case 1:
			v = 1.0 - fp*2
		case 2:
			v = math.Sin(fp * 2 * math.Pi)
		default:
			v = s.noise[s.phase*32/s.period]
		}

		// Low-pass.
		pp := s.fltp
		s.fltw *= s.fltwD
		if s.fltw < 0 {
			s.fltw = 0
		}
		if s.fltw > 0.1 {
			s.fltw = 0.1
		}
		if p.LpfFreq != 1.0 {
			s.fltdp += (v - s.fltp) * s.fltw
			s.fltdp -= s.fltdp * s.fltdmp
		} else {
			s.fltp = v
			s.fltdp = 0
		}
		s.fltp += s.fltdp

		// High-pass.
		s.fltphp += s.fltp - pp
		s.fltphp -= s.fltphp * s.flthp
		v = s.fltphp

		// Phaser.
		s.phaser[s.ipp&1023] = v
		v += s.phaser[(s.ipp-s.iphase+1024)&1023]
		s.ipp = (s.ipp + 1) & 1023

		ssample += v * s.envVol
	}
	ssample = ssample / 8 * 0.05 * 2.0 * p.SoundVol
	return clamp1(ssample)
}

func clamp1(v float64) float64 {
	if v > 1 {
		return 1
	}
	if v < -1 {
		return -1
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
