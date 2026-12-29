package combat_test

// Road-fight simulation: plays the fights encounter.Build makes for each level,
// alone and as a party, through the real combat engine. A measuring tool, not a
// regression test; skipped unless asked for:
//
//	PQ_ENC_SIM=1 go test ./tests/combat/ -run TestEncounterSim -v -count=1 -timeout 120m
//
// Knobs (environment variables):
//
//	PQ_ENC_LEVELS  comma list of levels (default 1,3,5,8,11,14,17,20)
//	PQ_ENC_PARTY   comma list of party sizes (default 1,3)
//	PQ_ENC_SCALES  comma list of budget multipliers to try (default 1)
//	PQ_ENC_N       fights built per (level, party size, scale, biome) (default 30)
//	PQ_ENC_BAND    build every fight in this band (fair, tough, deadly; default fair)
//	PQ_ENC_BANDHI  try another top (× budget) for that band
//	PQ_ENC_FLEE    1 = lone heroes try to flee on their first turn, fight on if it fails
//	PQ_ENC_HERO    real = heroes with their level's gear, potions, abilities and spells (hero_sim_test.go)
//	PQ_ENC_MIXED   1 = every fight is a company, a leader and its followers (road-groups.json)
//	PQ_SIM_OUT     also write the report to this file
//
// PQ_ENC_VARIETY=1 (TestEncounterVariety) prints, with no fights, which monsters
// each band can bring per road biome at levels 4, 7, 12 and 16.
//
// Every road biome's real monster pool is used (day and night together). A
// lone hero's fight is played by each of the eight builds; a party's by four
// random line-ups of three different builds, all of the party's level. The
// sim heroes are the balance sim's: starting gear, weapon attacks only.

import (
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/combat"
	"pubkey-quest/cmd/server/game/encounter"
	"pubkey-quest/types"
)

// partySaves holds the live saves of the sim's party fights, by member id, for
// combat.MemberSave.
var partySaves sync.Map

type encKey struct {
	Level int
	Party int
	Scale float64
}

type encStats struct {
	Fights, Survived, Downs, Members int
	Escaped                          int
	Monsters, Packs, Groups          int
	ByBiome                          map[string][2]int // biome → survived, fights
	Kinds                            map[string]int    // "3×wolf" → times built
}

func (e *encStats) merge(o encStats) {
	e.Fights += o.Fights
	e.Survived += o.Survived
	e.Downs += o.Downs
	e.Members += o.Members
	e.Escaped += o.Escaped
	e.Monsters += o.Monsters
	e.Packs += o.Packs
	e.Groups += o.Groups
	if e.ByBiome == nil {
		e.ByBiome, e.Kinds = map[string][2]int{}, map[string]int{}
	}
	for b, v := range o.ByBiome {
		w := e.ByBiome[b]
		e.ByBiome[b] = [2]int{w[0] + v[0], w[1] + v[1]}
	}
	for k, v := range o.Kinds {
		e.Kinds[k] += v
	}
}

func envList(name string, def []float64) []float64 {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	var out []float64
	for _, s := range strings.Split(v, ",") {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			out = append(out, f)
		}
	}
	return out
}

func TestEncounterSim(t *testing.T) {
	if os.Getenv("PQ_ENC_SIM") != "1" {
		t.Skip("road-fight simulation: set PQ_ENC_SIM=1 to run")
	}
	combatSetup(t)
	adv, err := character.LoadAdvancement(db.GetDB())
	if err != nil {
		t.Fatalf("load advancement: %v", err)
	}
	combat.MemberSave = func(p *types.PartyCombatant) *types.SaveFile {
		if s, ok := partySaves.Load(p.ID); ok {
			return s.(*types.SaveFile)
		}
		return nil
	}
	defer func() { combat.MemberSave = nil }()

	levels := envList("PQ_ENC_LEVELS", []float64{1, 3, 5, 8, 11, 14, 17, 20})
	sizes := envList("PQ_ENC_PARTY", []float64{1, 3})
	scales := envList("PQ_ENC_SCALES", []float64{1})
	n := envInt("PQ_ENC_N", 30)
	band := encounter.Bands[0]
	for _, b := range encounter.Bands {
		if b.Name == os.Getenv("PQ_ENC_BAND") {
			band = b
		}
	}
	if v, err := strconv.ParseFloat(os.Getenv("PQ_ENC_BANDHI"), 64); err == nil {
		band.Hi = v // try another top for the band
	}
	flee := os.Getenv("PQ_ENC_FLEE") == "1"
	hero := "new"
	if os.Getenv("PQ_ENC_HERO") == "real" {
		hero = "real"
		simSave, simTurn = realSimSave, realTurn
		defer func() { simSave, simTurn = newSimSave, playerTurn }()
	}
	var companies []encounter.Company
	if os.Getenv("PQ_ENC_MIXED") == "1" {
		var raw string
		if err := db.GetDB().QueryRow("SELECT properties FROM systems WHERE id = 'road-groups'").Scan(&raw); err != nil {
			t.Fatalf("road-groups: %v", err)
		}
		cs, err := encounter.ParseCompanies([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		companies = cs.Companies
	}
	sc := simScenarios[len(simScenarios)-1] // all-fixes

	// One location per road biome (its battlefield) and the biome's pool.
	opps := loadOpponents(t, 30)
	biomeLoc := map[string]string{}
	pools := map[string][]encounter.Candidate{}
	for _, o := range opps {
		if !o.Travel {
			continue
		}
		for _, b := range o.Biomes {
			pools[b] = append(pools[b], encounter.Candidate{ID: o.Label, Name: o.Label, CR: o.CR})
		}
	}
	var biomes []string
	for b := range pools {
		biomes = append(biomes, b)
	}
	sort.Strings(biomes)
	for _, o := range opps {
		for _, b := range o.Biomes {
			if _, ok := biomeLoc[b]; !ok && o.Location != "" {
				biomeLoc[b] = o.Location
			}
		}
	}

	type job struct {
		key   encKey
		biome string
		seed  int64
	}
	var jobs []job
	for _, l := range levels {
		for _, s := range sizes {
			for _, f := range scales {
				for _, b := range biomes {
					for i := 0; i < n; i++ {
						jobs = append(jobs, job{encKey{int(l), int(s), f}, b, int64(len(jobs))})
					}
				}
			}
		}
	}
	t.Logf("encounter sim: %d built fights (levels %v, party sizes %v, scales %v, %d biomes)", len(jobs), levels, sizes, scales, len(biomes))

	start := time.Now()
	results := map[encKey]*encStats{}
	var mu sync.Mutex
	ch := make(chan job)
	var wg sync.WaitGroup
	base := time.Now().UnixNano()
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				rng := rand.New(rand.NewSource(base + j.seed))
				party := make([]int, j.key.Party)
				for i := range party {
					party[i] = j.key.Level
				}
				budget := encounter.PartyBudget(party) * j.key.Scale
				group, ok := encounter.BuildBand(pools[j.biome], budget, j.key.Party, band.Lo, band.Hi, band.Name == "fair", rng)
				if companies != nil {
					group, ok = encounter.BuildCompany(pools[j.biome], companies, budget, j.key.Party, band.Lo, band.Hi, rng)
				}
				if !ok {
					continue
				}
				ids := make([]string, len(group))
				for i, c := range group {
					ids[i] = c.ID
				}
				st := encStats{ByBiome: map[string][2]int{}, Kinds: map[string]int{}}
				st.Groups, st.Monsters = 1, len(ids)
				if len(ids) > 1 {
					st.Packs = 1
				}
				kind := fmt.Sprintf("%d×%s", len(ids), ids[0])
				if ids[len(ids)-1] != ids[0] {
					kind = fmt.Sprintf("%s+%d", ids[0], len(ids)-1)
				}
				st.Kinds[kind]++
				loc := biomeLoc[j.biome]
				record := func(survived bool, downs, members int) {
					st.Fights++
					st.Members += members
					st.Downs += downs
					v := st.ByBiome[j.biome]
					v[1]++
					if survived {
						st.Survived++
						v[0]++
					}
					st.ByBiome[j.biome] = v
				}
				if j.key.Party == 1 {
					for _, b := range simBuilds {
						r := runFight(t, b, j.key.Level, sc, simOpponent{Label: ids[0], MonsterIDs: ids, Location: loc, Travel: true, FleeFirst: flee}, adv, rng)
						if r.Escaped {
							st.Escaped++
						}
						downs := 0
						if r.DroppedOnce {
							downs = 1
						}
						record(r.Outcome == "win" || r.Outcome == "monster_fled" || r.Outcome == "escaped", downs, 1)
					}
				} else {
					for rep := 0; rep < 4; rep++ {
						perm := rng.Perm(len(simBuilds))[:j.key.Party]
						builds := make([]simBuild, len(perm))
						for i, p := range perm {
							builds[i] = simBuilds[p]
						}
						survived, downs := runPartyFight(t, builds, j.key.Level, sc, ids, loc, adv, rng, fmt.Sprintf("%d-%d", j.seed, rep))
						record(survived, downs, len(builds))
					}
				}
				mu.Lock()
				if results[j.key] == nil {
					results[j.key] = &encStats{}
				}
				results[j.key].merge(st)
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	wg.Wait()
	t.Logf("encounter sim: done in %s", time.Since(start).Round(time.Second))

	var out strings.Builder
	fmt.Fprintf(&out, "\n=== %s road fights, %.2f-%.2f x budget (survival = win, foes fled or escaped; party = no wipe; flee first: %v; heroes: %s; mixed: %v) ===\n", band.Name, band.Lo, band.Hi, flee, hero, companies != nil)
	fmt.Fprintf(&out, "%-3s %-5s %-5s %7s %6s %6s %7s %6s %6s %6s %6s  %s\n",
		"lvl", "party", "scale", "budget", "surv%", "worst", "biome", "down%", "esc%", "foes", "packs%", "most built")
	var keys []encKey
	for k := range results {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Party != b.Party {
			return a.Party < b.Party
		}
		if a.Level != b.Level {
			return a.Level < b.Level
		}
		return a.Scale < b.Scale
	})
	for _, k := range keys {
		r := results[k]
		worst, worstB := 101.0, ""
		var means []float64
		for b, v := range r.ByBiome {
			s := pct(v[0], v[1])
			means = append(means, s)
			if s < worst {
				worst, worstB = s, b
			}
		}
		type kc struct {
			k string
			c int
		}
		var kinds []kc
		for kk, c := range r.Kinds {
			kinds = append(kinds, kc{kk, c})
		}
		sort.Slice(kinds, func(i, j int) bool {
			return kinds[i].c > kinds[j].c || kinds[i].c == kinds[j].c && kinds[i].k < kinds[j].k
		})
		var top []string
		for i := 0; i < len(kinds) && i < 4; i++ {
			top = append(top, kinds[i].k)
		}
		party := make([]int, k.Party)
		for i := range party {
			party[i] = k.Level
		}
		fmt.Fprintf(&out, "%-3d %-5d %-5.2f %7.0f %6.0f %6.0f %7s %6.0f %6.0f %6.1f %6.0f  %s\n",
			k.Level, k.Party, k.Scale, encounter.PartyBudget(party)*k.Scale, mean(means), worst, worstB,
			pct(r.Downs, r.Members), pct(r.Escaped, r.Fights), div(float64(r.Monsters), float64(r.Groups)), pct(r.Packs, r.Groups), strings.Join(top, ", "))
	}
	fmt.Print(out.String())
	if path := os.Getenv("PQ_SIM_OUT"); path != "" {
		_ = os.WriteFile(path, []byte(out.String()), 0o644)
	}
}

// runPartyFight plays one road fight for a party of these builds, each member
// on the balance sim's policy in their own turn. It reports whether the party
// came through (won, or the foes fled) and how many members went down.
func runPartyFight(t *testing.T, builds []simBuild, level int, sc simScenario, ids []string, loc string, adv []types.AdvancementEntry, rng *rand.Rand, tag string) (bool, int) {
	database := db.GetDB()
	saves := map[string]*types.SaveFile{}
	weapons := map[string]simWeapon{}
	var fms []combat.FightMember
	for i, b := range builds {
		id := fmt.Sprintf("sim-%s-%d", tag, i)
		s := simSave(rng, b, level, sc, simOpponent{Location: loc}, adv)
		s.D = fmt.Sprintf("%s %d", b.Label, i+1)
		saves[id] = s
		partySaves.Store(id, s)
		weapons[id] = loadSimWeapon(t, s)
		fms = append(fms, combat.FightMember{Npub: id, SaveID: id, Save: s})
	}
	defer func() {
		for id := range saves {
			partySaves.Delete(id)
		}
	}()
	cs, err := combat.StartPartyEncounter(database, fms, combat.EncounterSpec{MonsterIDs: ids, EnvironmentID: loc}, adv)
	if err != nil {
		t.Errorf("StartPartyEncounter %v: %v", ids, err)
		return false, 0
	}
	defer combat.ForgetFight(cs)
	if sc.FixHPDice {
		for i := range cs.Monsters {
			m := &cs.Monsters[i]
			hp := rollHPDice(m.Data.HPDice, m.Data.HitPoints)
			m.MaxHP, m.CurrentHP = hp, hp
		}
	}
	downed := map[string]bool{}
	noteDowns := func() {
		for _, p := range cs.Party {
			if p.CombatState.IsUnconscious || p.CombatState.CurrentHP <= 0 {
				downed[p.ID] = true
			}
		}
	}
	leader := saves[fms[0].Npub]
play:
	for steps := 0; steps < 40*simMaxRounds && cs.Round <= simMaxRounds; steps++ {
		noteDowns()
		switch cs.Phase {
		case "active":
			m := combat.CurrentMember(cs)
			if m == nil {
				break play
			}
			simTurn(cs, saves[m.ID], weapons[m.ID], adv)
		case "death_saves":
			combat.ProcessDeathSave(cs, leader)
		default:
			break play
		}
	}
	noteDowns()
	return cs.Phase == "loot", len(downed)
}

// newMonsters are the CR 3–8 batch of 2026-12-20, starred in the variety table.
var newMonsters = map[string]bool{}

func init() {
	for _, id := range strings.Fields(`winter-wolf mummy hell-hound green-hag minotaur doppelganger ankylosaurus
		knight ettin chuul lamia ghost red-dragon-wyrmling hill-giant young-remorhaz water-elemental
		shambling-mound half-red-dragon-veteran bulette gladiator wyvern chimera young-white-dragon drider
		vrock invisible-stalker mage stone-giant oni young-black-dragon frost-giant hydra young-green-dragon
		tyrannosaurus-rex chain-devil assassin`) {
		newMonsters[id] = true
	}
}

// TestEncounterVariety lists, without fighting, the monster kinds each band
// can bring on each road biome (day and night pools together).
func TestEncounterVariety(t *testing.T) {
	if os.Getenv("PQ_ENC_VARIETY") != "1" {
		t.Skip("encounter variety table: set PQ_ENC_VARIETY=1 to run")
	}
	combatSetup(t)
	pools := map[string][]encounter.Candidate{}
	for _, o := range loadOpponents(t, 30) {
		for _, b := range o.Biomes {
			pools[b] = append(pools[b], encounter.Candidate{ID: o.Label, Name: o.Label, CR: o.CR})
		}
	}
	var biomes []string
	for b := range pools {
		biomes = append(biomes, b)
	}
	sort.Strings(biomes)

	var out strings.Builder
	fmt.Fprintf(&out, "Kinds each band can bring (count range; * = new CR 3–8 monster). Bands: ")
	for _, b := range encounter.Bands {
		fmt.Fprintf(&out, "%s %d%% (%.2f–%.2f× budget)  ", b.Name, b.Weight, b.Lo, b.Hi)
	}
	fmt.Fprintln(&out)
	for _, size := range []int{1, 3} {
		for _, lvl := range []int{4, 7, 12, 16} {
			levels := make([]int, size)
			for i := range levels {
				levels[i] = lvl
			}
			budget := encounter.PartyBudget(levels)
			fmt.Fprintf(&out, "\n=== level %d, party of %d (budget %.0f) ===\n", lvl, size, budget)
			totals := map[string]map[string]bool{}
			for _, biome := range biomes {
				fmt.Fprintf(&out, "%-10s", biome)
				for bi, b := range encounter.Bands {
					var kinds []string
					for _, c := range pools[biome] {
						lo, hi := 0, 0
						for n := 1; n <= 6; n++ {
							cost := encounter.Cost(c.CR, n, size)
							if cost >= b.Lo*budget && cost <= b.Hi*budget {
								if lo == 0 {
									lo = n
								}
								hi = n
							}
						}
						if lo == 0 {
							continue
						}
						star := ""
						if newMonsters[c.ID] {
							star = "*"
						}
						cnt := fmt.Sprint(lo)
						if hi > lo {
							cnt = fmt.Sprintf("%d-%d", lo, hi)
						}
						kinds = append(kinds, fmt.Sprintf("%s×%s%s", cnt, c.ID, star))
						if totals[b.Name] == nil {
							totals[b.Name] = map[string]bool{}
						}
						totals[b.Name][c.ID] = true
					}
					if bi > 0 {
						fmt.Fprintf(&out, "\n%-10s", "")
					}
					fmt.Fprintf(&out, " %-6s (%2d) %s", b.Name, len(kinds), strings.Join(kinds, ", "))
				}
				fmt.Fprintln(&out)
			}
			fmt.Fprintf(&out, "distinct kinds over all roads:")
			for _, b := range encounter.Bands {
				nw := 0
				for id := range totals[b.Name] {
					if newMonsters[id] {
						nw++
					}
				}
				fmt.Fprintf(&out, "  %s %d (%d new)", b.Name, len(totals[b.Name]), nw)
			}
			fmt.Fprintln(&out)
		}
	}
	fmt.Print(out.String())
	if path := os.Getenv("PQ_SIM_OUT"); path != "" {
		_ = os.WriteFile(path, []byte(out.String()), 0o644)
	}
}
