package encounter_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"pubkey-quest/cmd/server/game/encounter"
)

type roadMonster struct {
	ID          string   `json:"id"`
	CR          float64  `json:"challenge_rating"`
	Environment []string `json:"environment"`
}

// gameData finds game-data/ from the test's folder.
func gameData(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for range 5 {
		if _, err := os.Stat(filepath.Join(dir, "game-data")); err == nil {
			return filepath.Join(dir, "game-data")
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("game-data not found")
	return ""
}

func loadRoad(t *testing.T) (*encounter.Companies, map[string]roadMonster) {
	t.Helper()
	root := gameData(t)
	raw, err := os.ReadFile(filepath.Join(root, "systems", "road-groups.json"))
	if err != nil {
		t.Fatal(err)
	}
	cs, err := encounter.ParseCompanies(raw)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(root, "monsters", "*.json"))
	mons := map[string]roadMonster{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var m roadMonster
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		mons[m.ID] = m
	}
	return cs, mons
}

// Every company makes sense: real monsters, followers weaker than their
// leader and living where it does, and no quest boss (a monster with no road
// biome) among them.
func TestRoadCompaniesMakeSense(t *testing.T) {
	cs, mons := loadRoad(t)
	if cs.Chance <= 0 || cs.Chance > 1 {
		t.Errorf("chance %v, want (0, 1]", cs.Chance)
	}
	leaders := map[string]bool{}
	for _, co := range cs.Companies {
		l, ok := mons[co.Leader]
		switch {
		case !ok:
			t.Errorf("leader %q isn't a monster", co.Leader)
			continue
		case len(l.Environment) == 0:
			t.Errorf("leader %q has no road biome (a quest foe)", co.Leader)
		case leaders[co.Leader]:
			t.Errorf("leader %q leads two companies", co.Leader)
		}
		leaders[co.Leader] = true
		if len(co.Followers) == 0 {
			t.Errorf("%s leads nobody", co.Leader)
		}
		for _, id := range co.Followers {
			f, ok := mons[id]
			switch {
			case !ok:
				t.Errorf("%s: follower %q isn't a monster", co.Leader, id)
			case len(f.Environment) == 0:
				t.Errorf("%s: follower %q has no road biome (a quest foe)", co.Leader, id)
			case f.CR >= l.CR:
				t.Errorf("%s (CR %v): follower %s is CR %v, not weaker", co.Leader, l.CR, id, f.CR)
			case !slices.ContainsFunc(f.Environment, func(e string) bool { return slices.Contains(l.Environment, e) }):
				t.Errorf("%s (%v): follower %s (%v) shares no biome", co.Leader, l.Environment, id, f.Environment)
			}
		}
	}
}

// pools are the road pools by biome (day and night together).
func pools(mons map[string]roadMonster) (map[string][]encounter.Candidate, []string) {
	out := map[string][]encounter.Candidate{}
	for _, m := range mons {
		for _, b := range m.Environment {
			out[b] = append(out[b], encounter.Candidate{ID: m.ID, Name: m.ID, CR: m.CR})
		}
	}
	var biomes []string
	for b := range out {
		sort.Slice(out[b], func(i, j int) bool { return out[b][i].ID < out[b][j].ID })
		biomes = append(biomes, b)
	}
	sort.Strings(biomes)
	return out, biomes
}

// A company fight is the leader first, then followers of at most two kinds,
// six at most, all from the road's pool, costed inside the band.
func TestBuildCompanyFitsTheBand(t *testing.T) {
	cs, mons := loadRoad(t)
	byBiome, biomes := pools(mons)
	rng := rand.New(rand.NewSource(7))
	built := 0
	for _, biome := range biomes {
		pool := byBiome[biome]
		for _, lvl := range []int{3, 7, 12, 16} {
			for _, size := range []int{1, 3} {
				levels := slices.Repeat([]int{lvl}, size)
				budget := encounter.PartyBudget(levels)
				for _, b := range encounter.Bands {
					g, ok := encounter.BuildCompany(pool, cs.Companies, budget, size, b.Lo, b.Hi, rng)
					if !ok {
						continue
					}
					built++
					if len(g) < 2 || len(g) > 6 {
						t.Fatalf("%s L%d: %d monsters", biome, lvl, len(g))
					}
					kinds := map[string]bool{}
					for _, c := range g[1:] {
						kinds[c.ID] = true
						if c.CR >= g[0].CR {
							t.Fatalf("%s: follower %s isn't weaker than %s", biome, c.ID, g[0].ID)
						}
						if !slices.ContainsFunc(pool, func(p encounter.Candidate) bool { return p.ID == c.ID }) {
							t.Fatalf("%s: follower %s isn't on this road", biome, c.ID)
						}
					}
					if len(kinds) > 2 {
						t.Fatalf("%s: %d follower kinds", biome, len(kinds))
					}
					if cost := encounter.GroupCost(g, size); cost < b.Lo*budget || cost > b.Hi*budget {
						t.Fatalf("%s L%d %s: cost %.0f outside %.0f–%.0f", biome, lvl, b.Name, cost, b.Lo*budget, b.Hi*budget)
					}
				}
			}
		}
	}
	if built == 0 {
		t.Fatal("no company fits any road")
	}
}

// BuildRoad sends companies only when there are any, at about their chance.
func TestBuildRoadSendsCompanies(t *testing.T) {
	cs, mons := loadRoad(t)
	byBiome, _ := pools(mons)
	old := encounter.CompanySource
	t.Cleanup(func() { encounter.CompanySource = old })

	rng := rand.New(rand.NewSource(3))
	mixed := func() int {
		n := 0
		for range 2000 {
			g, _, ok := encounter.BuildRoad(byBiome["forest"], []int{7}, rng, nil)
			if ok && g[0].ID != g[len(g)-1].ID {
				n++
			}
		}
		return n
	}
	encounter.CompanySource = nil
	if n := mixed(); n != 0 {
		t.Fatalf("%d mixed fights with no companies", n)
	}
	encounter.CompanySource = func() *encounter.Companies { return cs }
	if n := mixed(); n < 200 || n > 900 {
		t.Errorf("%d of 2000 forest fights at level 7 were mixed, want about %.0f%%", n, cs.Chance*100)
	}
}

// TestRoadCompanyExamples prints example companies per biome at levels 7 and
// 16 (go test -run TestRoadCompanyExamples -v ./tests/encounter/).
func TestRoadCompanyExamples(t *testing.T) {
	if !testing.Verbose() {
		t.Skip("examples: run with -v")
	}
	cs, mons := loadRoad(t)
	byBiome, biomes := pools(mons)
	rng := rand.New(rand.NewSource(11))
	for _, lvl := range []int{7, 16} {
		budget := encounter.Budget(lvl)
		t.Logf("=== level %d, alone (budget %.0f) ===", lvl, budget)
		for _, biome := range biomes {
			// One example per leader per band.
			seen := map[string]bool{}
			var ex []string
			for _, b := range encounter.Bands {
				for range 60 {
					g, ok := encounter.BuildCompany(byBiome[biome], cs.Companies, budget, 1, b.Lo, b.Hi, rng)
					if !ok {
						break
					}
					if key := b.Name + g[0].ID; !seen[key] {
						seen[key] = true
						ex = append(ex, fmt.Sprintf("%s: %s", b.Name, describe(g)))
					}
				}
			}
			if len(ex) == 0 {
				ex = []string{"(none fits)"}
			}
			t.Logf("%-10s %s", biome, strings.Join(ex, " | "))
		}
	}
}

func describe(g []encounter.Candidate) string {
	counts := map[string]int{}
	var order []string
	for _, c := range g {
		if counts[c.ID] == 0 {
			order = append(order, c.ID)
		}
		counts[c.ID]++
	}
	parts := make([]string, len(order))
	for i, id := range order {
		parts[i] = fmt.Sprintf("%d %s", counts[id], id)
	}
	return strings.Join(parts, " + ")
}
