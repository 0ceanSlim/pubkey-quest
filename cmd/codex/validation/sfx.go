package validation

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	codexsfx "pubkey-quest/cmd/codex/sfx"
	"pubkey-quest/cmd/server/game/sfx"
)

const (
	sfxFile   = "game-data/systems/sfx.json"
	sfxOutDir = "www/res/sfx"
)

// ValidateSfx checks sfx.json against the cues (docs/draft/sound-effects.md):
// every cue the server or client sends has a sound and the takes it names,
// every sound is a cue or used by another, every recording is there with a
// source and a CC0 licence, and www/res/sfx matches a fresh render.
func ValidateSfx() ([]Issue, error) {
	if _, err := os.Stat(sfxFile); os.IsNotExist(err) {
		return nil, nil
	}
	var issues []Issue
	add := func(field, msg string, args ...any) {
		issues = append(issues, Issue{Type: "error", Category: "sfx", File: filepath.Base(sfxFile), Field: field, Message: fmt.Sprintf(msg, args...)})
	}
	f, err := codexsfx.Load(sfxFile)
	if err != nil {
		add("", "%v", err)
		return issues, nil
	}
	cues := append(slices.Clone(sfx.Server), sfx.Client...)
	for _, id := range cues {
		if _, ok := f.Sounds[id]; !ok {
			add(id, "the cue %s has no sound", id)
		}
	}
	takes := func(id, kind string) bool {
		for v := range f.Sounds[id].Variants {
			if v == kind || strings.HasPrefix(v, kind+"-") {
				return true
			}
		}
		return false
	}
	for id, kinds := range map[string][]string{sfx.CryOther: sfx.OtherKinds, sfx.CryHumanoid: sfx.HumanoidKinds, sfx.FightStart: sfx.FightStartTakes} {
		for _, k := range kinds {
			if !takes(id, k) {
				add(id, "%s has no %q take, which the server sends", id, k)
			}
		}
	}
	used := map[string]bool{}
	for _, s := range f.Sounds {
		for _, l := range s.Layers {
			used[l.Sound] = true
		}
		for _, v := range s.Variants {
			for _, l := range v.Layers {
				used[l.Sound] = true
			}
		}
	}
	for id, s := range f.Sounds {
		if !slices.Contains(cues, id) && !used[id] {
			add(id, "the sound %s is no cue and no other sound uses it", id)
		}
		if s.Sample != nil {
			add(id, "a recording goes in variants, so its file name says which take it is")
		}
	}
	// A fresh render must match the committed files (codex --render-sfx).
	files, err := codexsfx.RenderAll(f)
	if err != nil {
		add("", "render: %v", err)
		return issues, nil
	}
	stale := 0
	for key, r := range files {
		b, err := os.ReadFile(filepath.Join(sfxOutDir, key+".wav"))
		if err != nil || !bytes.Equal(b, r.WAV) {
			stale++
		}
	}
	old, _ := filepath.Glob(filepath.Join(sfxOutDir, "*.wav"))
	if stale > 0 || len(old) != len(files) {
		add("", "www/res/sfx is out of date (%d of %d files differ, %d on disk): run codex --render-sfx", stale, len(files), len(old))
	}
	return issues, nil
}
