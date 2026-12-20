package sfx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"pubkey-quest/types"
)

// Paths, relative to the repo root (codex runs from there).
const (
	DataPath = "game-data/systems/sfx.json"
	OutDir   = "www/res/sfx"
)

// peak is where every render's loudest sample sits.
const peak = 0.95

// Load reads sfx.json.
func Load(path string) (*types.SfxFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f types.SfxFile
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if f.Format.Rate == 0 {
		f.Format.Rate = 22050
	}
	if f.Format.Bits == 0 {
		f.Format.Bits = 8
	}
	if f.Format.Bits != 8 && f.Format.Bits != 16 {
		return nil, fmt.Errorf("format.bits must be 8 or 16")
	}
	f.SampleDir = filepath.Join(filepath.Dir(filepath.Dir(path)), "sfx-samples")
	return &f, nil
}

// ManifestEntry is what the client needs to play one sound.
type ManifestEntry struct {
	File     string            `json:"file,omitempty"`     // /res/sfx/<id>.wav?v=<hash>
	Variants map[string]string `json:"variants,omitempty"` // name → file, for a sound with takes
	Group    string            `json:"group"`
	Volume   float64           `json:"volume"`
	Jitter   float64           `json:"jitter"`
	Priority int               `json:"priority,omitempty"`
	Duck     bool              `json:"duck,omitempty"`
	Repeat   *types.SfxRepeat  `json:"repeat,omitempty"`
	Seconds  float64           `json:"seconds"` // the longest take
}

// Manifest is www/res/sfx/manifest.json.
type Manifest struct {
	Version string                   `json:"version"` // hash of every file
	Sounds  map[string]ManifestEntry `json:"sounds"`
}

// Rendered is one file: a sound, or one take of it.
type Rendered struct {
	WAV     []byte
	Seconds float64
}

// FileKey names a sound's file: its id, or "<id>.<variant>" for a take.
func FileKey(id, variant string) string {
	if variant == "" {
		return id
	}
	return id + "." + variant
}

// RenderAll renders every sound (each take of a sound with variants), in
// memory, keyed by FileKey.
func RenderAll(f *types.SfxFile) (map[string]Rendered, error) {
	out := map[string]Rendered{}
	for id, s := range f.Sounds {
		bodies := map[string]types.SfxBody{"": s.SfxBody}
		if len(s.Variants) > 0 {
			if bodyKinds(s.SfxBody) != 0 {
				return nil, fmt.Errorf("sound %q: has variants, so no body of its own", id)
			}
			bodies = s.Variants
		}
		for name, body := range bodies {
			if strings.ContainsAny(name, "./ "+string(rune(92))) {
				return nil, fmt.Errorf("sound %q: bad variant name %q", id, name)
			}
			key := FileKey(id, name)
			buf, err := renderBody(f, key, body, s.Seed, map[string]bool{id: true})
			if err != nil {
				return nil, fmt.Errorf("sound %q: %v", key, err)
			}
			buf = resample(buf, f.Format.Rate)
			if len(buf) == 0 {
				return nil, fmt.Errorf("sound %q renders silent (no samples)", key)
			}
			normalize(buf, peak)
			bits := f.Format.Bits
			if s.Bits != 0 {
				if s.Bits != 8 && s.Bits != 16 {
					return nil, fmt.Errorf("sound %q: bits must be 8 or 16", id)
				}
				bits = s.Bits
			}
			out[key] = Rendered{
				WAV:     encodeWAV(buf, f.Format.Rate, bits),
				Seconds: float64(len(buf)) / float64(f.Format.Rate),
			}
		}
	}
	return out, nil
}

func bodyKinds(b types.SfxBody) int {
	n := 0
	for _, has := range []bool{b.Synth != nil, b.Tune != nil, len(b.Layers) > 0, b.Noise != nil, b.Voice != nil, b.Ring != nil, b.Sample != nil} {
		if has {
			n++
		}
	}
	return n
}

// renderBody renders one body at synthRate. key seeds its noise; seen
// catches a layer cycle through sounds named by id.
func renderBody(f *types.SfxFile, key string, b types.SfxBody, seed int64, seen map[string]bool) ([]float64, error) {
	if bodyKinds(b) != 1 {
		return nil, fmt.Errorf("want exactly one of synth, tune, layers, noise, voice, ring, sample")
	}
	rng := rand.New(rand.NewSource(seedFor(key, seed)))
	switch {
	case b.Synth != nil:
		return renderSynth(*b.Synth, rng), nil
	case b.Tune != nil:
		return renderTune(*b.Tune)
	case b.Noise != nil:
		return renderNoise(*b.Noise, rng)
	case b.Voice != nil:
		return renderVocal(*b.Voice, rng)
	case b.Ring != nil:
		return renderRing(*b.Ring, rng)
	case b.Sample != nil:
		return renderSample(f.SampleDir, *b.Sample)
	}
	var mix []float64
	for i, l := range b.Layers {
		gain := l.Gain
		if gain <= 0 {
			gain = 1
		}
		fade := l.Fade
		if fade <= 0 {
			fade = 1
		}
		times := l.Repeat
		if times < 1 {
			times = 1
		}
		at := l.Delay
		for r := 0; r < times; r++ {
			lkey := fmt.Sprintf("%s#%d", key, i) // the first keeps round 1's seed
			if r > 0 {
				lkey = fmt.Sprintf("%s#%d.%d", key, i, r)
			}
			var buf []float64
			var err error
			switch {
			case l.Sound != "" && bodyKinds(l.SfxBody) == 0:
				if seen[l.Sound] {
					return nil, fmt.Errorf("layer %d: layer cycle through %q", i, l.Sound)
				}
				other, ok := f.Sounds[l.Sound]
				if !ok || len(other.Variants) > 0 {
					return nil, fmt.Errorf("layer %d: no plain sound %q", i, l.Sound)
				}
				seen[l.Sound] = true
				buf, err = renderBody(f, l.Sound, other.SfxBody, other.Seed, seen)
				delete(seen, l.Sound)
			case l.Sound == "":
				buf, err = renderBody(f, lkey, l.SfxBody, seed, seen)
			default:
				err = fmt.Errorf("want a sound or a body, not both")
			}
			if err != nil {
				return nil, fmt.Errorf("layer %d: %v", i, err)
			}
			normalize(buf, peak)
			if l.Detune > 0 {
				dr := rand.New(rand.NewSource(seedFor(lkey+"^", seed)))
				buf = stretch(buf, math.Pow(2, l.Detune*(dr.Float64()*2-1)/12))
			}
			mix = mixInto(mix, buf, int(at*synthRate), gain)
			gain *= fade
			// The next repeat: Every seconds on, ± Scatter of that.
			jit := rand.New(rand.NewSource(seedFor(lkey+"~", seed)))
			at += l.Every * (1 + l.Scatter*(jit.Float64()*2-1))
		}
	}
	return mix, nil
}

// mixInto adds src (× gain) into dst starting at offset, growing dst.
func mixInto(dst, src []float64, offset int, gain float64) []float64 {
	if need := offset + len(src); need > len(dst) {
		dst = append(dst, make([]float64, need-len(dst))...)
	}
	for i, v := range src {
		dst[offset+i] += v * gain
	}
	return dst
}

func seedFor(id string, seed int64) int64 {
	if seed != 0 {
		return seed
	}
	h := fnv.New64a()
	h.Write([]byte(id))
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

// BuildManifest describes the rendered files for the client.
func BuildManifest(f *types.SfxFile, files map[string]Rendered) Manifest {
	m := Manifest{Sounds: map[string]ManifestEntry{}}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	all := sha256.New()
	for _, k := range keys {
		sum := sha256.Sum256(files[k].WAV)
		all.Write(sum[:])
	}
	for id, s := range f.Sounds {
		vol, jit := f.Defaults.Volume, f.Defaults.Jitter
		if s.Volume != nil {
			vol = *s.Volume
		}
		if s.Jitter != nil {
			jit = *s.Jitter
		}
		e := ManifestEntry{Group: s.Group, Volume: vol, Jitter: jit, Priority: s.Priority, Duck: s.Duck, Repeat: s.Repeat}
		url := func(key string) string {
			sum := sha256.Sum256(files[key].WAV)
			if sec := files[key].Seconds; sec > e.Seconds {
				e.Seconds = float64(int(sec*1000)) / 1000
			}
			return "/res/sfx/" + key + ".wav?v=" + hex.EncodeToString(sum[:4])
		}
		if len(s.Variants) == 0 {
			e.File = url(id)
		} else {
			e.Variants = map[string]string{}
			for name := range s.Variants {
				e.Variants[name] = url(FileKey(id, name))
			}
		}
		m.Sounds[id] = e
	}
	m.Version = hex.EncodeToString(all.Sum(nil)[:6])
	return m
}

// Result is what Render wrote.
type Result struct {
	Written, Unchanged, Removed int
}

// Render renders sfx.json into outDir: one .wav per sound plus
// manifest.json. Files whose bytes are unchanged aren't rewritten, and a .wav
// with no sound behind it any more is removed.
func Render(dataPath, outDir string) (Result, error) {
	var res Result
	f, err := Load(dataPath)
	if err != nil {
		return res, err
	}
	files, err := RenderAll(f)
	if err != nil {
		return res, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return res, err
	}
	for id, r := range files {
		changed, err := writeIfChanged(filepath.Join(outDir, id+".wav"), r.WAV)
		if err != nil {
			return res, err
		}
		if changed {
			res.Written++
		} else {
			res.Unchanged++
		}
	}
	old, _ := filepath.Glob(filepath.Join(outDir, "*.wav"))
	for _, p := range old {
		if _, ok := files[strings.TrimSuffix(filepath.Base(p), ".wav")]; !ok {
			if err := os.Remove(p); err != nil {
				return res, err
			}
			res.Removed++
		}
	}
	mb, err := json.MarshalIndent(BuildManifest(f, files), "", "  ")
	if err != nil {
		return res, err
	}
	if _, err := writeIfChanged(filepath.Join(outDir, "manifest.json"), append(mb, '\n')); err != nil {
		return res, err
	}
	return res, nil
}

func writeIfChanged(path string, b []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return false, nil
	}
	return true, os.WriteFile(path, b, 0o644)
}

// stretch replays buf at rate × its speed (higher and shorter above 1),
// interpolating linearly.
func stretch(buf []float64, rate float64) []float64 {
	n := int(float64(len(buf)) / rate)
	out := make([]float64, n)
	for i := range out {
		x := float64(i) * rate
		j := int(x)
		if j+1 >= len(buf) {
			break
		}
		fr := x - float64(j)
		out[i] = buf[j]*(1-fr) + buf[j+1]*fr
	}
	return out
}
