package game

import (
	"pubkey-quest/cmd/server/game/fishing"
	"pubkey-quest/cmd/server/game/sfx"
)

// Fishing sounds (game/sfx). Each cue rides the response that shows what it
// sounds, so a bite or an escape is never heard before the window draws it.
// The client plays a response's fishing sounds one after another (the plop as
// the cast ends, the escape after the snap).

// fishActCues are the sounds of one Cast & Reel move: before and float are the
// session's phase and float before the move.
func fishActCues(before fishing.Phase, float fishing.Float, act string, fs *fishing.Session, out fishing.Outcome) []string {
	switch {
	case out.Monster != "":
		return nil // the fight that starts has its own sounds
	case out.Escaped && out.LureLost:
		return []string{sfx.FishSnap, sfx.FishEscape}
	case out.Escaped:
		return []string{sfx.FishEscape}
	case out.Landed != nil || out.Find != "":
		return []string{sfx.FishLand}
	case before == fishing.PhaseWatch && fs.Phase == fishing.PhaseFight:
		return []string{sfx.FishReel} // hooked: the line runs
	case before == fishing.PhaseFight && fs.Phase == fishing.PhaseFight && (act == "reel" || act == "give"):
		return []string{sfx.FishReel}
	case act == "recast" && fs.Phase == fishing.PhaseWatch:
		return fishCastCues(fs.Cond.Barehand)
	case fs.Phase == fishing.PhaseWatch && fs.Float == fishing.FloatDive && float != fishing.FloatDive:
		return []string{sfx.FishBite}
	case fs.Phase == fishing.PhaseWatch && act == "wait" && fs.Float == fishing.FloatTwitch:
		return []string{sfx.FishBob}
	}
	return nil
}

// fishCastCues: a rod's cast and the lure landing (wading in barehanded makes neither).
func fishCastCues(barehand bool) []string {
	if barehand {
		return nil
	}
	return []string{sfx.FishCast, sfx.FishPlop}
}

// fishLandCues: a one-roll catch (Quick fish, the net) comes out of the water.
func fishLandCues() []string { return []string{sfx.FishLand} }
