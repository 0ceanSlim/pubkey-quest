// Package encounter rolls random monster encounters by environment biome,
// built to the level of whoever meets them (budget.go). This is the generic, scheduled travel-combat
// source — distinct from the hand-authored encounter vignettes — and the thing
// that finally gives organic combat entry: while travelling a forest you might
// just get jumped by a wolf. The roller is pure and RNG-injectable; the call
// site (the travel tick) supplies the biome's monster pool and starts combat.
package encounter

// Candidate is a monster eligible to be rolled for a biome encounter.
type Candidate struct {
	ID   string
	Name string
	CR   float64
}

// Difficulty tunables — alpha-rough on purpose. The roadmap defers full scaling
// math to beta, so these are meant to be adjusted by feel after playtesting;
// they should season travel, not dominate it.
const (
	// CooldownMinutes is the minimum in-game time between encounters of any kind
	// — biome fights and authored vignettes share it — so they can't land
	// back-to-back. The roll is skipped within this window of the last encounter
	// (enforced at the call site, which has the session timing). In-game time
	// runs 144x real time, so this is about four real minutes of quiet.
	CooldownMinutes = 360
	// chancePerMinute is the per-in-game-minute encounter probability. At ~0.006
	// (with the cooldown above) travel averages a couple of fights per crossing.
	chancePerMinute = 0.006
	// maxTickChance caps a single tick so one large time jump can't guarantee a
	// fight (e.g. resuming travel after a long idle).
	maxTickChance = 0.5
	// ChanceWindow is the in-game stretch an *authored* encounter Chance
	// describes. A vignette's Chance is the odds of meeting it over a span of
	// travel, not per server tick — ticks arrive many times a minute, so rolling
	// the raw value each one made a 15% peddler near-certain the moment you left
	// town. Over this many minutes, Chance 0.15 is roughly a 15% shot.
	ChanceWindow = 240
	// MaxVignetteChance caps a single authored roll, so resuming travel after a
	// long idle (one tick carrying hours of elapsed time) can't guarantee a
	// meeting. Same role as maxTickChance for biome fights.
	MaxVignetteChance = 0.25
	// PlaceDwellMinutes is how long the player must have been in a district or
	// building before an event-driven encounter there can roll. Long enough that
	// walking in is never instantly interrupted; short enough to still catch
	// someone who lingers.
	PlaceDwellMinutes = 20
	// minCRCap keeps a usable pool even for odd inputs (level 0).
	minCRCap = 0.125
)

// CRCap is the strongest single monster a road fight sends against a lone
// hero of this level: the CR whose XP, at the lone-hero multiplier, fits the
// level's budget (Budget). Levels 1–4 come to CR ⅛, ¼, ½ and 1. Exposed so
// callers (and the "deadly fight" warning) can reason about it.
func CRCap(level int) float64 {
	if level < 1 {
		return minCRCap
	}
	return max(CRForXP(Budget(level)/Multiplier(1, 1)), minCRCap)
}

// Difficulty classifies a lone monster against a lone hero of this level, by
// its adjusted XP against the level's road-fight budget (Budget). Road fights
// stay inside the budget (≤ "fair"); hand-authored / POI monsters can exceed
// it, which is exactly when
// the "deadly fight" warning earns its keep (M5 §22). Bands are alpha-rough on
// purpose — the roadmap defers full encounter math to beta.
func Difficulty(cr float64, level int) string {
	return GroupDifficulty([]float64{cr}, level, 1)
}

// difficultyOf bands a fight by its adjusted XP against the budget it's
// measured by: up to the budget is fair, twice it tough, beyond deadly.
func difficultyOf(cost, budget float64) string {
	if budget <= 0 {
		budget = Budget(1)
	}
	switch r := cost / budget; {
	case r <= 0.3:
		return "trivial"
	case r <= 0.6:
		return "easy"
	case r <= 1.05:
		return "fair"
	case r <= 2.05:
		return "tough"
	default:
		return "deadly"
	}
}

// IsDeadly reports whether a monster meaningfully outclasses the player's level.
func IsDeadly(cr float64, level int) bool { return Difficulty(cr, level) == "deadly" }

// TickChance is the probability an encounter fires given how much in-game time
// elapsed this tick, capped so a big jump can't guarantee one.
func TickChance(minutesElapsed int) float64 {
	if minutesElapsed <= 0 {
		return 0
	}
	ch := chancePerMinute * float64(minutesElapsed)
	if ch > maxTickChance {
		ch = maxTickChance
	}
	return ch
}

// VignetteChance scales an authored encounter's Chance by how much in-game time
// the check covers, so a long crossing meets people at a steady rate instead of
// front-loading them all into the first tick after you leave town. Returns 0
// when no time passed, and never exceeds MaxVignetteChance.
//
// This is the authored-vignette counterpart to TickChance: same reasoning, but
// keyed off each encounter's own authored odds rather than one global rate.
func VignetteChance(authored float64, minutesElapsed int) float64 {
	if minutesElapsed <= 0 || authored <= 0 {
		return 0
	}
	ch := authored * float64(minutesElapsed) / ChanceWindow
	if ch > MaxVignetteChance {
		ch = MaxVignetteChance
	}
	return ch
}
