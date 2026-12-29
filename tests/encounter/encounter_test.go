package encounter_test

import (
	"fmt"
	"math"
	"math/rand"
	"testing"

	"pubkey-quest/cmd/server/game/encounter"
)

func pool() []encounter.Candidate {
	return []encounter.Candidate{
		{ID: "giant-rat", CR: 0.125},
		{ID: "wolf", CR: 0.25},
		{ID: "bugbear", CR: 1},
		{ID: "owlbear", CR: 3},
		{ID: "ancient-dragon", CR: 20},
	}
}

func TestBuildFitsTheBudget(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, size := range []int{1, 3} {
		for lvl := 1; lvl <= 20; lvl++ {
			levels := make([]int, size)
			for i := range levels {
				levels[i] = lvl
			}
			budget := encounter.PartyBudget(levels)
			for i := 0; i < 200; i++ {
				group, ok := encounter.Build(pool(), levels, rng, "")
				if !ok {
					t.Fatalf("level %d ×%d: no fight built", lvl, size)
				}
				if len(group) < 1 || len(group) > 6 {
					t.Fatalf("level %d ×%d: %d monsters", lvl, size, len(group))
				}
				for _, m := range group {
					if m.ID != group[0].ID {
						t.Fatalf("level %d ×%d: mixed group %v", lvl, size, group)
					}
				}
				if cost := encounter.Cost(group[0].CR, len(group), size); cost > budget {
					t.Fatalf("level %d ×%d: %d× %s costs %v over the budget %v", lvl, size, len(group), group[0].ID, cost, budget)
				}
				if d := encounter.GroupDifficulty(crsOf(group), lvl, size); d == "tough" || d == "deadly" {
					t.Fatalf("level %d ×%d: a built fight rated %s", lvl, size, d)
				}
			}
		}
	}
}

func crsOf(group []encounter.Candidate) []float64 {
	out := make([]float64, len(group))
	for i, c := range group {
		out[i] = c.CR
	}
	return out
}

func TestBuildSendsPacksOrOneStrongMonster(t *testing.T) {
	// A lone level-5 hero: two or three wolves, or one bugbear; never more.
	road := []encounter.Candidate{{ID: "wolf", CR: 0.25}, {ID: "bugbear", CR: 1}, {ID: "troll", CR: 5}}
	rng := rand.New(rand.NewSource(1))
	seen := map[string]bool{}
	for i := 0; i < 300; i++ {
		group, _ := encounter.Build(road, []int{5}, rng, "")
		key := fmt.Sprintf("%d×%s", len(group), group[0].ID)
		seen[key] = true
		if group[0].ID == "troll" || len(group) > 3 {
			t.Fatalf("a lone level-5 hero met %s", key)
		}
	}
	for _, want := range []string{"2×wolf", "3×wolf", "1×bugbear"} {
		if !seen[want] {
			t.Errorf("never built %s; built %v", want, seen)
		}
	}
	// Three level-5 heroes: two bugbears, or a pack of five or six wolves.
	seen = map[string]bool{}
	for i := 0; i < 300; i++ {
		group, _ := encounter.Build(road, []int{5, 5, 5}, rng, "")
		seen[fmt.Sprintf("%d×%s", len(group), group[0].ID)] = true
	}
	for _, want := range []string{"2×bugbear", "5×wolf", "6×wolf"} {
		if !seen[want] {
			t.Errorf("party of three: never built %s; built %v", want, seen)
		}
	}
}

func TestPartyBudgetFollowsTheMembers(t *testing.T) {
	if got, want := encounter.PartyBudget([]int{4, 6}), encounter.Budget(4)+encounter.Budget(6); got != want {
		t.Errorf("PartyBudget(4, 6) = %v, want %v", got, want)
	}
	if encounter.Budget(10) <= encounter.Budget(5) || encounter.Budget(20) <= encounter.Budget(10) {
		t.Error("the budget should grow with level")
	}
	if encounter.Budget(30) != encounter.Budget(20) {
		t.Error("past level 20 the budget holds")
	}
}

func TestBuildFallsBackToTheBiggestFightThatFits(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	rats := []encounter.Candidate{{ID: "giant-rat", CR: 0.125}}
	group, ok := encounter.Build(rats, []int{20}, rng, "")
	if !ok || len(group) != 6 {
		t.Errorf("a level-20 hero on a rats-only road: want 6 rats, got %v", group)
	}
	dragon := []encounter.Candidate{{ID: "ancient-dragon", CR: 20}}
	if _, ok := encounter.Build(dragon, []int{1}, rng, ""); ok {
		t.Error("a level-1 hero met an ancient dragon")
	}
}

func TestCRCapFollowsTheBudget(t *testing.T) {
	for lvl, want := range map[int]float64{1: 0.125, 2: 0.25} {
		if got := encounter.CRCap(lvl); math.Abs(got-want) > 1e-9 {
			t.Errorf("CRCap(%d) = %v, want %v", lvl, got, want)
		}
	}
	if c := encounter.CRCap(3); c < 0.5 || c >= 1 {
		t.Errorf("CRCap(3) = %v, want a CR ½ monster and not a CR 1", c)
	}
	if encounter.CRCap(0) < 0.125 {
		t.Errorf("CR cap should never fall below ⅛, got %v", encounter.CRCap(0))
	}
	for lvl := 2; lvl <= 20; lvl++ {
		if encounter.CRCap(lvl) < encounter.CRCap(lvl-1) {
			t.Errorf("CRCap(%d) < CRCap(%d)", lvl, lvl-1)
		}
	}
}

func TestDifficultyBands(t *testing.T) {
	// Budgets: level 1 a lone CR ⅛, level 3 a lone CR ½.
	cases := []struct {
		cr    float64
		level int
		want  string
	}{
		{0.125, 1, "fair"},    // rat at level 1: right at the budget
		{0.25, 1, "tough"},    // wolf at level 1: twice it
		{0.5, 1, "deadly"},    // CR ½ alone at level 1: deadly, as in 5e
		{0.125, 3, "trivial"}, // rat at level 3
		{0.25, 3, "easy"},     // wolf at level 3
		{0.5, 3, "fair"},      // CR ½ at level 3: in budget
		{20, 5, "deadly"},     // dragon vs level 5 → deadly
	}
	for _, c := range cases {
		if got := encounter.Difficulty(c.cr, c.level); got != c.want {
			t.Errorf("Difficulty(CR %v, lvl %d) = %q, want %q", c.cr, c.level, got, c.want)
		}
	}
	if !encounter.IsDeadly(3, 1) {
		t.Error("CR 3 at level 1 should be deadly")
	}
	if encounter.IsDeadly(0.25, 1) {
		t.Error("a wolf at level 1 should not be deadly")
	}
}

func TestTickChanceScalesAndCaps(t *testing.T) {
	if encounter.TickChance(0) != 0 {
		t.Error("no elapsed time should mean zero chance")
	}
	if encounter.TickChance(30) <= 0 || encounter.TickChance(30) >= 1 {
		t.Errorf("30-minute chance should be a sensible probability, got %v", encounter.TickChance(30))
	}
	if encounter.TickChance(100000) > 0.5001 {
		t.Errorf("chance should be capped, got %v", encounter.TickChance(100000))
	}
}

func TestRollNeverFiresWithoutElapsedTime(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	if _, ok := encounter.RollGroup(pool(), []int{5}, 0, 1, rng, ""); ok {
		t.Error("an encounter fired with zero elapsed time")
	}
}

func TestRollEventuallyFires(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	fired := false
	for i := 0; i < 200 && !fired; i++ {
		_, fired = encounter.RollGroup(pool(), []int{1}, 30, 1, rng, "")
	}
	if !fired {
		t.Error("expected at least one encounter over 200 rolls")
	}
}

func TestBuildAvoidsImmediateRepeat(t *testing.T) {
	// Level 2: a lone wolf or two rats. Avoiding the wolf always yields rats.
	road := []encounter.Candidate{{ID: "giant-rat", CR: 0.125}, {ID: "wolf", CR: 0.25}}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		if g, ok := encounter.Build(road, []int{2}, rng, "wolf"); ok && g[0].ID == "wolf" {
			t.Fatalf("Build returned the avoided monster despite an alternative")
		}
	}
	// With only one kind, avoid is ignored: there's nothing else.
	single := []encounter.Candidate{{ID: "wolf", CR: 0.25}}
	if g, ok := encounter.Build(single, []int{2}, rng, "wolf"); !ok || g[0].ID != "wolf" {
		t.Fatalf("single-kind pool should still return the wolf, got %v", g)
	}
}

// Authored vignettes used to roll their raw Chance on every tick. Ticks arrive
// many times a minute, so the 15% peddler was a near-certainty the moment you
// left town — "going off right on entrance". VignetteChance spreads those odds
// over elapsed in-game time instead.

func TestVignetteChanceSpreadsOverTime(t *testing.T) {
	// Over the full window, an authored chance comes through roughly intact.
	if got := encounter.VignetteChance(0.15, encounter.ChanceWindow); got < 0.149 || got > 0.151 {
		t.Errorf("VignetteChance(0.15, window) = %v, want ~0.15", got)
	}
	// Over a single minute it must be a small fraction of that — the actual fix.
	oneMinute := encounter.VignetteChance(0.15, 1)
	if oneMinute >= 0.01 {
		t.Errorf("VignetteChance(0.15, 1) = %v, want well under 1%% for one minute", oneMinute)
	}
	// And it scales with the time covered.
	if encounter.VignetteChance(0.15, 60) <= oneMinute {
		t.Error("a longer stretch should carry a higher chance than one minute")
	}
}

func TestVignetteChanceZeroWithoutElapsedTime(t *testing.T) {
	if got := encounter.VignetteChance(0.15, 0); got != 0 {
		t.Errorf("VignetteChance with no elapsed time = %v, want 0", got)
	}
	if got := encounter.VignetteChance(0.15, -30); got != 0 {
		t.Errorf("VignetteChance with negative time = %v, want 0", got)
	}
}

func TestVignetteChanceCapsOneRoll(t *testing.T) {
	// Resuming travel after a long idle hands one tick many hours of time; it
	// must not become a guaranteed meeting.
	if got := encounter.VignetteChance(0.15, 100*encounter.ChanceWindow); got != encounter.MaxVignetteChance {
		t.Errorf("VignetteChance over a huge jump = %v, want the %v cap", got, encounter.MaxVignetteChance)
	}
}

// The shared cooldown is in-game minutes, and in-game time runs 144x real time.
// It has to be long enough to actually separate encounters in play.
func TestSharedCooldownIsMeaningfulInRealTime(t *testing.T) {
	realSeconds := float64(encounter.CooldownMinutes) * 60 / 144
	if realSeconds < 120 {
		t.Errorf("cooldown is only %.0fs of real play; encounters will bunch", realSeconds)
	}
}

func TestBuildRoadRollsBandsThatMatchTheirLabels(t *testing.T) {
	road := []encounter.Candidate{
		{ID: "wolf", CR: 0.25}, {ID: "bugbear", CR: 1}, {ID: "ogre", CR: 2},
		{ID: "owlbear", CR: 3}, {ID: "troll", CR: 5}, {ID: "frost-giant", CR: 8},
	}
	rng := rand.New(rand.NewSource(3))
	got := map[string]int{}
	const n = 4000
	for i := 0; i < n; i++ {
		g, band, ok := encounter.BuildRoad(road, []int{16}, rng, nil)
		if !ok {
			t.Fatal("no road fight built at level 16")
		}
		got[band]++
		if d := encounter.GroupDifficulty(crsOf(g), 16, 1); d != band {
			t.Fatalf("a %s fight (%d× %s) is labelled %s", band, len(g), g[0].ID, d)
		}
	}
	for _, b := range encounter.Bands {
		share := float64(got[b.Name]) / n * 100
		if math.Abs(share-float64(b.Weight)) > 4 {
			t.Errorf("%s fights: %.0f%% of rolls, want about %d%%", b.Name, share, b.Weight)
		}
	}
}

func TestBuildRoadFallsBackToTheBestFightThatFits(t *testing.T) {
	rats := []encounter.Candidate{{ID: "giant-rat", CR: 0.125}}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		// Five or six rats (the most a road sends): a level-20 hero meets them as
		// whatever band they are (trivial), never as a tough fight.
		g, band, ok := encounter.BuildRoad(rats, []int{20}, rng, nil)
		if !ok || len(g) < 5 || band != encounter.GroupDifficulty(crsOf(g), 20, 1) {
			t.Fatalf("rats only at level 20: got %d rats, band %q, ok=%v", len(g), band, ok)
		}
	}
}

func TestBuildAvoidsTheLastFewKinds(t *testing.T) {
	road := []encounter.Candidate{{ID: "wolf", CR: 0.25}, {ID: "goblin", CR: 0.25}, {ID: "orc", CR: 0.5}, {ID: "gnoll", CR: 0.5}}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		g, ok := encounter.Build(road, []int{3}, rng, "wolf", "goblin", "orc")
		if !ok || g[0].ID != "gnoll" {
			t.Fatalf("recent wolf, goblin, orc: want gnoll, got %v", g)
		}
	}
}
