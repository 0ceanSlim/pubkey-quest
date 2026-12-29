package game

import (
	"slices"
	"testing"

	"pubkey-quest/cmd/server/game/fishing"
	"pubkey-quest/cmd/server/game/sfx"
)

// Each Cast & Reel move sounds what it shows, and nothing it doesn't.
func TestFishActCues(t *testing.T) {
	watch := func(f fishing.Float) *fishing.Session { return &fishing.Session{Phase: fishing.PhaseWatch, Float: f} }
	fight := &fishing.Session{Phase: fishing.PhaseFight}
	done := &fishing.Session{Phase: fishing.PhaseDone}
	cases := []struct {
		name   string
		before fishing.Phase
		float  fishing.Float
		act    string
		fs     *fishing.Session
		out    fishing.Outcome
		want   []string
	}{
		{"still water", fishing.PhaseWatch, fishing.FloatStill, "wait", watch(fishing.FloatStill), fishing.Outcome{}, nil},
		{"a nibble", fishing.PhaseWatch, fishing.FloatStill, "wait", watch(fishing.FloatTwitch), fishing.Outcome{}, []string{sfx.FishBob}},
		{"another nibble", fishing.PhaseWatch, fishing.FloatTwitch, "wait", watch(fishing.FloatTwitch), fishing.Outcome{}, []string{sfx.FishBob}},
		{"it bites", fishing.PhaseWatch, fishing.FloatTwitch, "wait", watch(fishing.FloatDive), fishing.Outcome{}, []string{sfx.FishBite}},
		{"still down", fishing.PhaseWatch, fishing.FloatDive, "wait", watch(fishing.FloatDive), fishing.Outcome{}, nil},
		{"hooked", fishing.PhaseWatch, fishing.FloatDive, "strike", fight, fishing.Outcome{}, []string{sfx.FishReel}},
		{"reel", fishing.PhaseFight, fishing.FloatDive, "reel", fight, fishing.Outcome{}, []string{sfx.FishReel}},
		{"give line", fishing.PhaseFight, fishing.FloatDive, "give", fight, fishing.Outcome{}, []string{sfx.FishReel}},
		{"hold", fishing.PhaseFight, fishing.FloatDive, "hold", fight, fishing.Outcome{}, nil},
		{"landed", fishing.PhaseFight, fishing.FloatDive, "reel", done, fishing.Outcome{Landed: &fishing.Fish{}}, []string{sfx.FishLand}},
		{"a snag", fishing.PhaseWatch, fishing.FloatDive, "strike", done, fishing.Outcome{Find: "old-boot"}, []string{sfx.FishLand}},
		{"snap", fishing.PhaseFight, fishing.FloatDive, "reel", done, fishing.Outcome{Escaped: true, LureLost: true}, []string{sfx.FishSnap, sfx.FishEscape}},
		{"thrown hook", fishing.PhaseFight, fishing.FloatDive, "give", done, fishing.Outcome{Escaped: true}, []string{sfx.FishEscape}},
		{"a monster", fishing.PhaseWatch, fishing.FloatDive, "strike", &fishing.Session{Phase: fishing.PhaseOver}, fishing.Outcome{Monster: "giant-crab"}, nil},
		{"recast", fishing.PhaseDone, fishing.FloatStill, "recast", watch(fishing.FloatStill), fishing.Outcome{}, []string{sfx.FishCast, sfx.FishPlop}},
	}
	for _, c := range cases {
		if got := fishActCues(c.before, c.float, c.act, c.fs, c.out); !slices.Equal(got, c.want) {
			t.Errorf("%s: cues %v, want %v", c.name, got, c.want)
		}
	}
	wade := watch(fishing.FloatStill)
	wade.Cond.Barehand = true
	if got := fishActCues(fishing.PhaseDone, fishing.FloatStill, "recast", wade, fishing.Outcome{}); got != nil {
		t.Errorf("wading in again: cues %v, want none", got)
	}
}
