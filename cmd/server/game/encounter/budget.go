package encounter

import "math/rand"

// Road fights are built to fit whoever meets them (2026-12-20). Each character
// brings an XP budget for their level; a party's budget is the sum of its
// members', so it follows the party's average level and its size. The fight is
// one kind of monster from the biome's pool: a single strong one, or a pack of
// weaker ones, priced the 5e way (XP × a multiplier for how many there are,
// shifted for a lone hero or a big party). Most road fights stay inside the
// budget; some are tough and a few deadly (Bands), and those can be run from
// on the first turn (combat.ProcessPlayerFlee). The balance simulation
// (tests/combat/encounter_sim_test.go) sets the budgets.

// budgetXP is the XP a road fight is built to for one character, by level
// (index 0 = level 1; past the end the last entry holds). The simulation set
// it (2026-12-29) for a lone hero with the gear, potions and spells of their
// level (tests/combat/hero_sim_test.go), who comes through 92–99% of fair
// fights, 78–95% of tough ones and, past the first levels, about half the
// deadly ones. Someone still in starting gear has it a good deal harder.
var budgetXP = []float64{
	37.5, 75, 188, 263, // 1–4: CR ⅛, ¼, ½ alone, then two or three weak ones
	394, 463, 525, 594, 788, 1015, 1260, 1370, 1470, 1580, 1680, 1820, 1960, 2100, 2240, 2380,
}

// Budget is the XP a road fight is built to for one character of this level.
func Budget(level int) float64 {
	if level < 1 {
		level = 1
	}
	return budgetXP[min(level, len(budgetXP))-1]
}

// PartyBudget is the XP a road fight is built to for a party of these levels:
// the sum of each member's budget.
func PartyBudget(levels []int) float64 {
	total := 0.0
	for _, l := range levels {
		total += Budget(l)
	}
	return total
}

const (
	// maxPack is the most monsters a road fight sends.
	maxPack = 6
	// minFill is the least of the budget a fight must use, so a level-10 hero
	// isn't sent one rat (unless the road has nothing stronger that fits).
	minFill = 0.25
)

// multiplierSteps are 5e's encounter multipliers for 1, 2, 3–6, 7–10, 11–14
// and 15+ monsters, with a step below and above for party size.
var multiplierSteps = []float64{0.5, 1, 1.5, 2, 2.5, 3, 4, 5}

// Multiplier is 5e's encounter multiplier for count monsters against a party
// of partySize: a step up for fewer than three characters (one ogre against
// one hero costs like two), a step down for six or more.
func Multiplier(count, partySize int) float64 {
	i := 1
	switch {
	case count <= 1:
	case count == 2:
		i = 2
	case count <= 6:
		i = 3
	case count <= 10:
		i = 4
	case count <= 14:
		i = 5
	default:
		i = 6
	}
	switch {
	case partySize < 3:
		i++
	case partySize >= 6:
		i--
	}
	return multiplierSteps[i]
}

// Cost is the adjusted XP of count monsters of this CR against a party of
// partySize: what they take from the budget.
func Cost(cr float64, count, partySize int) float64 {
	return XPForCR(cr) * float64(count) * Multiplier(count, partySize)
}

// Band is a slice of road fights by how hard they are: their cost between Lo
// and Hi times the budget. The bands line up with the difficulty labels
// (difficultyOf), so a fight built tough or deadly is shown as one.
type Band struct {
	Name   string
	Weight int
	Lo, Hi float64
}

// Bands are the road's difficulty roll: easy and fair fights most of the
// time, some tough (about even odds fought out, per the simulation), a few
// deadly: monsters well above the hero's level. A tough or deadly fight warns
// as it opens, and its first turn is the time to run.
var Bands = []Band{
	{Name: "easy", Weight: 25, Lo: 0.31, Hi: 0.6},
	{Name: "fair", Weight: 40, Lo: 0.61, Hi: 1.05},
	{Name: "tough", Weight: 25, Lo: 1.06, Hi: 2},
	{Name: "deadly", Weight: 10, Lo: 2.06, Hi: 4},
}

// BuildRoad makes a road fight for a party of these levels: it rolls a band,
// then builds inside it, skipping the kinds met recently when there's another.
// A band the road can't fill falls back to the best fight inside the budget
// (BuildFor). It returns the monsters met and their difficulty label.
func BuildRoad(candidates []Candidate, levels []int, rng *rand.Rand, recent []string) ([]Candidate, string, bool) {
	total := 0
	for _, b := range Bands {
		total += b.Weight
	}
	roll := rng.Intn(total)
	band := Bands[0]
	for _, b := range Bands {
		if roll < b.Weight {
			band = b
			break
		}
		roll -= b.Weight
	}
	budget := PartyBudget(levels)
	if g, ok := roadCompany(candidates, budget, len(levels), band, rng, recent); ok {
		return g, band.Name, true // a leader and its followers (companies.go)
	}
	if g, ok := BuildBand(candidates, budget, len(levels), band.Lo, band.Hi, false, rng, recent...); ok {
		return g, band.Name, true
	}
	g, ok := BuildFor(candidates, budget, len(levels), rng, recent...)
	if !ok {
		return nil, "", false
	}
	return g, difficultyOf(Cost(g[0].CR, len(g), len(levels)), budget), true
}

// Build makes a fair road fight for a party of these levels (one level: a
// lone hero) from the biome's candidates, avoiding the kinds met recently
// when there's another. It returns the monsters met (the same candidate
// repeated for a pack), or false when nothing in the pool fits the budget.
func Build(candidates []Candidate, levels []int, rng *rand.Rand, recent ...string) ([]Candidate, bool) {
	return BuildFor(candidates, PartyBudget(levels), len(levels), rng, recent...)
}

// BuildFor is Build with the budget given: every kind that can fill at least
// minFill of it without going over (alone or in a pack of up to maxPack) is a
// choice, and one kind and a fitting count are drawn at random. When no kind
// fills enough, the biggest fight that still fits comes (a level-20 hero on a
// road of rats meets a whole pack).
func BuildFor(candidates []Candidate, budget float64, partySize int, rng *rand.Rand, recent ...string) ([]Candidate, bool) {
	return BuildBand(candidates, budget, partySize, minFill, 1, true, rng, recent...)
}

// BuildBand builds a fight costing between lo and hi times the budget. With
// fallback, when nothing lands in the band the biggest fight under hi comes.
func BuildBand(candidates []Candidate, budget float64, partySize int, lo, hi float64, fallback bool, rng *rand.Rand, recent ...string) ([]Candidate, bool) {
	if partySize < 1 {
		partySize = 1
	}
	type choice struct {
		c      Candidate
		counts []int
	}
	var choices []choice
	var best []choice // the biggest fights that fit, for when nothing fills
	bestCost := 0.0
	for _, c := range candidates {
		var counts []int
		for n := 1; n <= maxPack; n++ {
			cost := Cost(c.CR, n, partySize)
			if cost > hi*budget {
				break
			}
			if cost >= lo*budget {
				counts = append(counts, n)
			}
			switch {
			case cost > bestCost:
				best, bestCost = []choice{{c, []int{n}}}, cost
			case cost == bestCost:
				best = append(best, choice{c, []int{n}})
			}
		}
		if len(counts) > 0 {
			choices = append(choices, choice{c, counts})
		}
	}
	if len(choices) == 0 && fallback {
		choices = best
	}
	if len(choices) == 0 {
		return nil, false
	}
	if len(recent) > 0 && len(choices) > 1 {
		seen := map[string]bool{}
		for _, id := range recent {
			seen[id] = true
		}
		fresh := choices[:0:0]
		for _, ch := range choices {
			if !seen[ch.c.ID] {
				fresh = append(fresh, ch)
			}
		}
		if len(fresh) > 0 {
			choices = fresh
		}
	}
	ch := choices[rng.Intn(len(choices))]
	n := ch.counts[rng.Intn(len(ch.counts))]
	out := make([]Candidate, n)
	for i := range out {
		out[i] = ch.c
	}
	return out, true
}

// RoadChance is the chance a road fight comes over this many minutes, scaled
// by rate (more at night), capped like a tick.
func RoadChance(minutes int, rate float64) float64 {
	return min(TickChance(minutes)*rate, maxTickChance)
}

// RollGroup decides whether a road fight comes this tick (the tick's chance
// scaled by rate, more at night) and, if so, builds it for the party with a
// difficulty roll (BuildRoad).
func RollGroup(candidates []Candidate, levels []int, minutesElapsed int, rate float64, rng *rand.Rand, recent ...string) ([]Candidate, bool) {
	if rng.Float64() >= RoadChance(minutesElapsed, rate) {
		return nil, false
	}
	g, _, ok := BuildRoad(candidates, levels, rng, recent)
	return g, ok
}
