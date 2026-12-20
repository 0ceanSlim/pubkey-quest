package types

import "encoding/json"

// SfxFile is game-data/systems/sfx.json: every sound effect as numbers, which
// codex renders to www/res/sfx/<id>.wav (docs/draft/sound-effects.md). A
// sound's id is the cue the server sends.
type SfxFile struct {
	Version  int                 `json:"version"`
	Format   SfxFormat           `json:"format"`
	Defaults SfxDefaults         `json:"defaults"`
	Sounds   map[string]SfxSound `json:"sounds"`

	SampleDir string `json:"-"` // where Sample files live (game-data/sfx-samples), set on load
}

// SfxFormat is the rendered files' format: mono PCM WAV.
type SfxFormat struct {
	Rate int `json:"rate"` // samples per second (22050)
	Bits int `json:"bits"` // 8 or 16
}

// SfxDefaults fill in a sound's playback numbers when it leaves them out.
type SfxDefaults struct {
	Volume float64 `json:"volume"`
	Jitter float64 `json:"jitter"`
}

// SfxSound is one sound: a body of its own, or Variants (several takes the
// client picks between).
type SfxSound struct {
	Group   string `json:"group"`             // load group: combat, jingle, ui
	Trigger string `json:"trigger,omitempty"` // what plays it, for people (review sheet, wiki)

	Volume   *float64   `json:"volume,omitempty"`   // playback gain 0–1 (renders are peak-normalized)
	Jitter   *float64   `json:"jitter,omitempty"`   // ± random playback-rate change
	Priority int        `json:"priority,omitempty"` // jingles: the highest of a response plays
	Duck     bool       `json:"duck,omitempty"`     // jingles: dip the music while it plays
	Seed     int64      `json:"seed,omitempty"`     // noise seed; 0 = from the id
	Repeat   *SfxRepeat `json:"repeat,omitempty"`   // played several times by amount (heal: per HP)
	Bits     int        `json:"bits,omitempty"`     // 16 for a sound 8-bit hiss would spoil (voices, ringing metal); 0 = the file format's

	Source  string `json:"source,omitempty"`  // "synth" (default) or where a sample came from
	License string `json:"license,omitempty"` // "own" (default) for synths

	SfxBody
	// Variants are takes of one cue, rendered to <id>.<name>.wav. The client
	// plays the one the cue names (fight-start.forest) or else a random one.
	Variants map[string]SfxBody `json:"variants,omitempty"`
}

// SfxBody is what a sound is made of: exactly one of Synth, Tune, Layers,
// Noise, Voice, Ring or Sample.
type SfxBody struct {
	Synth  *SfxSynth  `json:"synth,omitempty"`
	Tune   *SfxTune   `json:"tune,omitempty"`
	Layers []SfxLayer `json:"layers,omitempty"`
	Noise  *SfxNoise  `json:"noise,omitempty"`
	Voice  *SfxVocal  `json:"voice,omitempty"`
	Ring   *SfxRing   `json:"ring,omitempty"`
	Sample *SfxSample `json:"sample,omitempty"`
}

// SfxSample is a recording: a mono PCM WAV in game-data/sfx-samples/, with
// where it came from and its licence (CC0 only, so nothing is owed).
type SfxSample struct {
	File    string  `json:"file"`
	Source  string  `json:"source"`          // the page it was downloaded from
	License string  `json:"license"`         // CC0
	Start   float64 `json:"start,omitempty"` // seconds to skip
	End     float64 `json:"end,omitempty"`   // seconds to stop at (0 = the end)
}

// SfxRing is struck metal: a click, then partials ringing down (modal
// synthesis). Each partial is [ratio to Hz, seconds to fall 60 dB, gain].
// Spread detunes the whole strike by up to ± that many semitones at random,
// so repeats (a handful of coins) don't ring alike.
type SfxRing struct {
	Hz       float64      `json:"hz"`
	Partials [][3]float64 `json:"partials"`
	Spread   float64      `json:"spread,omitempty"`
	Strike   float64      `json:"strike,omitempty"` // click gain (default 0.5)
}

// SfxRepeat plays a sound once per Per of an amount (heal: HP restored), at
// least once and at most Max times, each Gap seconds after the last.
type SfxRepeat struct {
	Per float64 `json:"per"`
	Max int     `json:"max"`
	Gap float64 `json:"gap"`
}

// SfxNoise is white noise through a swept filter: swooshes, scrapes, steps,
// clinks. The envelope is Attack, Hold, then Release seconds; the filter's
// centre slides from FromHz to ToHz (exponentially) over the whole sound.
type SfxNoise struct {
	Attack  float64 `json:"attack"`
	Hold    float64 `json:"hold,omitempty"`
	Release float64 `json:"release"`
	FromHz  float64 `json:"from_hz"`
	ToHz    float64 `json:"to_hz,omitempty"` // default FromHz
	Q       float64 `json:"q,omitempty"`     // resonance (default 1)
	Mode    string  `json:"mode,omitempty"`  // band (default), low, high
	Curve   float64 `json:"curve,omitempty"` // release shape: 1 linear (default), >1 falls faster
}

// SfxVocal is a formant voice: a pitched buzz (with breath) shaped by a
// throat's resonances, the way old speech chips talked. It makes grunts,
// shouts, roars and moans.
//
// Pitch is [[t, hz], ...] with t from 0 to 1 across the sound. Vowels is a
// space-separated list (a e i o u uh er ae aw) spread evenly across it.
//
// Model "glottal" is the natural one: a glottal pulse with per-cycle jitter
// and shimmer through a five-formant cascade (as Klatt's synthesizer does).
// The default ("") is the buzzier saw through three parallel formants.
type SfxVocal struct {
	Model    string       `json:"model,omitempty"`
	Room     float64      `json:"room,omitempty"` // 0–1 short room reflections
	Seconds  float64      `json:"seconds"`
	Pitch    [][2]float64 `json:"pitch"`
	Vowels   string       `json:"vowels"`
	Shift    float64      `json:"shift,omitempty"`    // formant scale: <1 bigger throat (default 1)
	Breath   float64      `json:"breath,omitempty"`   // 0–1 noise in the buzz (rasp)
	Growl    float64      `json:"growl,omitempty"`    // 0–1 rough subharmonic (snarl, roar)
	Jitter   float64      `json:"jitter,omitempty"`   // 0–1 random pitch wobble
	VibRate  float64      `json:"vib_rate,omitempty"` // Hz
	VibDepth float64      `json:"vib_depth,omitempty"`
	Aspirate float64      `json:"aspirate,omitempty"` // seconds of breath-only onset (an "h")
	Attack   float64      `json:"attack,omitempty"`   // default 0.02
	Release  float64      `json:"release,omitempty"`  // default 0.08
	Hiss     float64      `json:"hiss,omitempty"`     // seconds of "f"/"s" hiss after the voice
}

// SfxSynth is an sfxr sound, in jsfxr's own parameter names and ranges, so a
// sound roughed out in a jsfxr page can be pasted in. wave_type: 0 square,
// 1 sawtooth, 2 sine, 3 noise. The ramps and arp_mod/pha_* run -1..1, the
// rest 0..1.
type SfxSynth struct {
	WaveType     int     `json:"wave_type"`
	EnvAttack    float64 `json:"p_env_attack"`
	EnvSustain   float64 `json:"p_env_sustain"`
	EnvPunch     float64 `json:"p_env_punch"`
	EnvDecay     float64 `json:"p_env_decay"`
	BaseFreq     float64 `json:"p_base_freq"`
	FreqLimit    float64 `json:"p_freq_limit"`
	FreqRamp     float64 `json:"p_freq_ramp"`
	FreqDramp    float64 `json:"p_freq_dramp"`
	VibStrength  float64 `json:"p_vib_strength"`
	VibSpeed     float64 `json:"p_vib_speed"`
	ArpMod       float64 `json:"p_arp_mod"`
	ArpSpeed     float64 `json:"p_arp_speed"`
	Duty         float64 `json:"p_duty"`
	DutyRamp     float64 `json:"p_duty_ramp"`
	RepeatSpeed  float64 `json:"p_repeat_speed"`
	PhaOffset    float64 `json:"p_pha_offset"`
	PhaRamp      float64 `json:"p_pha_ramp"`
	LpfFreq      float64 `json:"p_lpf_freq"`
	LpfRamp      float64 `json:"p_lpf_ramp"`
	LpfResonance float64 `json:"p_lpf_resonance"`
	HpfFreq      float64 `json:"p_hpf_freq"`
	HpfRamp      float64 `json:"p_hpf_ramp"`
	SoundVol     float64 `json:"sound_vol"`
}

// UnmarshalJSON starts from sfxr's defaults (the low-pass open, half volume),
// so a sound names only what it changes.
func (s *SfxSynth) UnmarshalJSON(b []byte) error {
	type plain SfxSynth
	p := plain{BaseFreq: 0.3, EnvSustain: 0.3, EnvDecay: 0.4, LpfFreq: 1, SoundVol: 0.5}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*s = SfxSynth(p)
	return nil
}

// SfxTune is a short GBC-style tune: up to a few voices playing note lists.
type SfxTune struct {
	BPM    float64    `json:"bpm"`
	Voices []SfxVoice `json:"voices"`
}

// SfxVoice is one channel of a tune.
//
// Notes is a space-separated list of tokens "<pitch>/<len>[.]": pitch is a
// note name with octave (C5, F#4, Bb3), "r" for a rest, or for a noise voice
// k (kick), s (snare), h (hat) or a note name (the noise clock); len is the
// fraction of a whole note (4, 8, 16, 32), a trailing "." makes it dotted.
type SfxVoice struct {
	Wave    string  `json:"wave"`              // square, triangle, saw, noise, fm
	Duty    float64 `json:"duty,omitempty"`    // square: 0.125, 0.25, 0.5, 0.75 (default 0.5)
	Volume  float64 `json:"volume,omitempty"`  // 0–1 (default 0.6)
	Decay   float64 `json:"decay,omitempty"`   // seconds for a note to fall to Sustain; 0 = held
	Sustain float64 `json:"sustain,omitempty"` // level a decaying note settles at (default 0)
	Gate    float64 `json:"gate,omitempty"`    // share of each note that sounds (default 0.9)
	Delay   float64 `json:"delay,omitempty"`   // seconds before the voice starts (echo)
	Notes   string  `json:"notes"`

	// fm: two-operator FM, as on an AdLib / Sound Blaster card. The
	// modulator runs at Ratio × the note (default 1) with depth Index
	// (default 2), which falls to IndexEnd × Index over IndexDecay seconds;
	// Feedback (0–1) feeds the modulator into itself (brassier, buzzier).
	Ratio      float64  `json:"ratio,omitempty"`
	Index      float64  `json:"index,omitempty"`
	IndexEnd   *float64 `json:"index_end,omitempty"`
	IndexDecay float64  `json:"index_decay,omitempty"`
	Feedback   float64  `json:"feedback,omitempty"`
}

// SfxLayer is one part of a layered sound: another sound by id, or an inline
// body, started Delay seconds in. Repeat > 1 plays it that many times, Every
// seconds apart (± Scatter of that, at random), each Fade × the last's gain.
type SfxLayer struct {
	Sound string `json:"sound,omitempty"`
	SfxBody
	Delay   float64 `json:"delay,omitempty"`
	Gain    float64 `json:"gain,omitempty"` // default 1
	Repeat  int     `json:"repeat,omitempty"`
	Every   float64 `json:"every,omitempty"`
	Scatter float64 `json:"scatter,omitempty"`
	Fade    float64 `json:"fade,omitempty"`   // default 1
	Detune  float64 `json:"detune,omitempty"` // each repeat ± up to this many semitones, at random
}
