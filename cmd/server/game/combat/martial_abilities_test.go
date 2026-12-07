package combat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pubkey-quest/types"
)

// Tests for the martial abilities past the alpha set: each one loads its real
// definition from game-data/systems/abilities/ (tiers, cost, cooldown) and is
// used through useAbility, as /api/combat/ability does, minus the database.

// abilityFromData reads an ability's JSON the way loadAbility reads the table.
func abilityFromData(t *testing.T, class, id string) *abilityDef {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "game-data", "systems", "abilities", class, id+".json"))
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	var raw struct {
		ID           string        `json:"id"`
		Name         string        `json:"name"`
		Class        string        `json:"class"`
		UnlockLevel  int           `json:"unlock_level"`
		ResourceCost int           `json:"resource_cost"`
		Cooldown     string        `json:"cooldown"`
		Tiers        []abilityTier `json:"scaling_tiers"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("parse %s: %v", id, err)
	}
	return &abilityDef{ID: raw.ID, Name: raw.Name, Class: raw.Class, UnlockLevel: raw.UnlockLevel,
		ResourceCost: raw.ResourceCost, Cooldown: raw.Cooldown, Tiers: raw.Tiers}
}

// toughGoblins are goblins that won't die from a test's blows.
func toughGoblins(positions ...types.Position) []types.MonsterInstance {
	ms := goblins(len(positions))
	for i := range ms {
		ms[i].Pos = positions[i]
		ms[i].CurrentHP, ms[i].MaxHP = 999, 999
		ms[i].InstanceID = "goblin#" + string(rune('1'+i))
		ms[i].Name = "Goblin " + string(rune('1'+i))
	}
	return ms
}

// martialFight is a solo fight for a class at a level, its pool full.
func martialFight(class string, level int, monsters []types.MonsterInstance) (*types.CombatSession, *types.SaveFile) {
	cs := boardWith(monsters)
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 100, 100
	save := &types.SaveFile{Class: class, CurrentDay: 3, Inventory: map[string]interface{}{},
		Stats: statMap(16, 16, 14, 10, 20, 10)}
	InitResourcePool(&cs.Party[0].CombatState, class, level, save.Stats)
	cs.Party[0].CombatState.Resource.Current = cs.Party[0].CombatState.Resource.Max
	return cs, save
}

// use activates an ability as the fight's actor.
func use(t *testing.T, cs *types.CombatSession, save *types.SaveFile, a *abilityDef, level int, target string) []string {
	t.Helper()
	log, err := useAbility(nil, cs, save, a, level, target, nil)
	if err != nil {
		t.Fatalf("%s at level %d: %v", a.ID, level, err)
	}
	return log
}

func logHas(log []string, s string) bool {
	return strings.Contains(strings.Join(log, "\n"), s)
}

// Every ability in the data now has mechanics (or fires as a passive).
func TestEveryMartialAbilityWorks(t *testing.T) {
	for _, class := range []string{"barbarian", "fighter", "monk", "rogue"} {
		files, _ := filepath.Glob(filepath.Join("..", "..", "..", "..", "game-data", "systems", "abilities", class, "*.json"))
		if len(files) == 0 {
			t.Fatalf("no %s abilities found", class)
		}
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".json")
			if !AbilityWorks(id) {
				t.Errorf("%s/%s has no mechanics", class, id)
			}
		}
	}
}

// ── Barbarian ──

func TestRecklessAttack(t *testing.T) {
	a := abilityFromData(t, "barbarian", "reckless-attack")
	cs, save := martialFight("barbarian", 3, toughGoblins(types.Position{X: 2, Y: 3}))
	st := &cs.Party[0].CombatState
	log := use(t, cs, save, a, 3, "goblin#1")
	if !logHas(log, "CRITICAL HIT") || cs.Monsters[0].CurrentHP >= 999 {
		t.Errorf("reckless should land a critical hit: %v", log)
	}
	if !st.ActionUsed || st.Resource.Current != 80 || st.VulnerablePct != 50 {
		t.Errorf("action %v, rage %d, vulnerable %d — want spent, 80, 50", st.ActionUsed, st.Resource.Current, st.VulnerablePct)
	}
	applyDamageToPlayer(cs, 10)
	if st.CurrentHP != 85 {
		t.Errorf("open to +50%%: 10 damage took %d HP, want 15", 100-st.CurrentHP)
	}
	abilityTurnStart(cs, &cs.Party[0], save)
	if st.VulnerablePct != 0 {
		t.Error("the opening should close at the start of the next turn")
	}

	// Tier 4: three ×4 crits, one spent now, no penalty.
	cs, save = martialFight("barbarian", 17, toughGoblins(types.Position{X: 2, Y: 3}))
	st = &cs.Party[0].CombatState
	use(t, cs, save, a, 17, "")
	if st.AutoCrits != 2 || st.CritMultiplier != 4 || st.VulnerablePct != 0 || st.Resource.Current != 70 {
		t.Errorf("t4: crits %d ×%d, vulnerable %d, rage %d — want 2 ×4, 0, 70", st.AutoCrits, st.CritMultiplier, st.VulnerablePct, st.Resource.Current)
	}
}

func TestSavageLeap(t *testing.T) {
	a := abilityFromData(t, "barbarian", "savage-leap")
	cs, save := martialFight("barbarian", 7, toughGoblins(types.Position{X: 6, Y: 3}, types.Position{X: 7, Y: 3}))
	use(t, cs, save, a, 7, "goblin#1")
	me := cs.Party[0]
	if chebyshev(me.Pos, cs.Monsters[0].Pos) != 1 {
		t.Errorf("should land beside the goblin, at %+v", me.Pos)
	}
	if cs.Monsters[0].CurrentHP >= 999 || cs.Monsters[1].CurrentHP != 999 {
		t.Errorf("t1 hits only the target: %d / %d", cs.Monsters[0].CurrentHP, cs.Monsters[1].CurrentHP)
	}
	if !me.CombatState.ActionUsed {
		t.Error("the leap is an action")
	}

	// Tier 4: everything beside the landing takes it, prone and stunned.
	cs, save = martialFight("barbarian", 20, toughGoblins(types.Position{X: 6, Y: 3}, types.Position{X: 6, Y: 4}))
	use(t, cs, save, a, 20, "goblin#1")
	for _, m := range cs.Monsters {
		if m.CurrentHP >= 999 || !HasCondition(m.Conditions, "prone") || !HasCondition(m.Conditions, "stunned") {
			t.Errorf("t4 %s: HP %d, conditions %v", m.Name, m.CurrentHP, m.Conditions)
		}
	}
}

// A leap with nowhere to land changes nothing and costs nothing.
func TestSavageLeapNowhereToLand(t *testing.T) {
	a := abilityFromData(t, "barbarian", "savage-leap")
	// The target is ringed by its friends.
	var ring []types.Position
	ring = append(ring, types.Position{X: 5, Y: 3})
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			if dx != 0 || dy != 0 {
				ring = append(ring, types.Position{X: 5 + dx, Y: 3 + dy})
			}
		}
	}
	cs, save := martialFight("barbarian", 7, toughGoblins(ring...))
	if _, err := useAbility(nil, cs, save, a, 7, "goblin#1", nil); err == nil {
		t.Fatal("leapt with nowhere to land")
	}
	if st := cs.Party[0].CombatState; st.Resource.Current != 100 || st.ActionUsed {
		t.Errorf("a refused leap spent rage %d / action %v", st.Resource.Current, st.ActionUsed)
	}
}

func TestBerserkerMode(t *testing.T) {
	a := abilityFromData(t, "barbarian", "berserker-mode")
	cs, save := martialFight("barbarian", 12, toughGoblins(types.Position{X: 2, Y: 3}))
	st := &cs.Party[0].CombatState
	use(t, cs, save, a, 12, "")
	if st.BerserkTurns != 4 || st.BerserkDamagePct != 100 || !st.BonusActionUsed {
		t.Errorf("t1: %+v", st)
	}
	if got, _ := applyPlayerDamageRiders(st, 10, false); got != 20 {
		t.Errorf("+100%% of 10 = %d, want 20", got)
	}
	applyDamageToPlayer(cs, 500)
	if st.CurrentHP != 1 || st.IsUnconscious || cs.Phase != "active" {
		t.Errorf("berserk should hold at 1 HP: HP %d, down %v, phase %s", st.CurrentHP, st.IsUnconscious, cs.Phase)
	}
	st.BonusActionUsed = false
	if _, err := useAbility(nil, cs, save, a, 12, "", nil); err == nil {
		t.Error("once per fight at tier 1")
	}
	if !containsString(st.AbilitiesSpent, "berserker-mode") {
		t.Error("a spent ability should be listed as spent")
	}
	for i := 0; i < 4; i++ {
		abilityTurnStart(cs, &cs.Party[0], save)
	}
	if st.BerserkTurns != 0 || st.BerserkDamagePct != 0 {
		t.Errorf("berserk should burn out after 4 turns: %d", st.BerserkTurns)
	}

	// Tier 3: crowd control breaks and can't take hold; twice a fight.
	cs, save = martialFight("barbarian", 20, toughGoblins(types.Position{X: 2, Y: 3}))
	st = &cs.Party[0].CombatState
	st.Conditions = []types.CombatCondition{{Name: "frightened", DurationRounds: 3}, {Name: "poisoned", DurationRounds: 3}}
	use(t, cs, save, a, 20, "")
	if HasCondition(st.Conditions, "frightened") || !HasCondition(st.Conditions, "poisoned") {
		t.Errorf("t3 should break fear (not poison): %v", st.Conditions)
	}
	if !ccImmune(st, "stunned") || ccImmune(st, "poisoned") {
		t.Error("t3 should be immune to stuns, not poison")
	}
	st.BonusActionUsed, st.Resource.Current = false, 100
	use(t, cs, save, a, 20, "")
	st.BonusActionUsed, st.Resource.Current = false, 100
	if _, err := useAbility(nil, cs, save, a, 20, "", nil); err == nil {
		t.Error("tier 3 is twice a fight, not three times")
	}
}

// ── Fighter ──

func TestPowerStrike(t *testing.T) {
	a := abilityFromData(t, "fighter", "power-strike")
	cs, save := martialFight("fighter", 3, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Party[0].CombatState.AutoCrits = 1 // make sure it lands
	log := use(t, cs, save, a, 3, "goblin#1")
	if !logHas(log, "Power Strike: 150% damage") || !cs.Party[0].CombatState.ActionUsed {
		t.Errorf("t1 should hit for 150%%: %v", log)
	}
	if cs.Party[0].CombatState.Resource.Current != 8 {
		t.Errorf("stamina %d, want 8", cs.Party[0].CombatState.Resource.Current)
	}

	// Tier 3 ignores armour: a goblin in plate (AC 30) is hit nearly every time.
	hits := 0
	for i := 0; i < 40; i++ {
		cs, save = martialFight("fighter", 12, toughGoblins(types.Position{X: 2, Y: 3}))
		cs.Monsters[0].ArmorClass = 30
		use(t, cs, save, a, 12, "goblin#1")
		if cs.Monsters[0].CurrentHP < 999 {
			hits++
		}
	}
	if hits < 25 {
		t.Errorf("armour-ignoring strikes hit %d/40 times against AC 30", hits)
	}

	// Tier 4 cleaves into a second goblin beside you.
	cs, save = martialFight("fighter", 17, toughGoblins(types.Position{X: 2, Y: 3}, types.Position{X: 2, Y: 4}))
	cs.Party[0].CombatState.AutoCrits = 1
	use(t, cs, save, a, 17, "goblin#1")
	if cs.Monsters[0].CurrentHP >= 999 || cs.Monsters[1].CurrentHP >= 999 {
		t.Errorf("t4 should cleave: %d / %d", cs.Monsters[0].CurrentHP, cs.Monsters[1].CurrentHP)
	}
}

func TestDisarmingBlow(t *testing.T) {
	a := abilityFromData(t, "fighter", "disarming-blow")
	cs, save := martialFight("fighter", 7, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Party[0].CombatState.AutoCrits = 1
	use(t, cs, save, a, 7, "goblin#1")
	m := &cs.Monsters[0]
	if !HasCondition(m.Conditions, "disarmed") {
		t.Fatalf("not disarmed: %v", m.Conditions)
	}
	if got, _ := weakenedDamage(m, 10); got != 5 {
		t.Errorf("disarmed −50%%: 10 → %d, want 5", got)
	}
	tickMonsterConditions(m)
	tickMonsterConditions(m)
	if HasCondition(m.Conditions, "disarmed") {
		t.Error("t1 disarm should last 2 turns")
	}

	// Tier 3 keeps the weapon: −75% for the rest of the fight.
	cs, save = martialFight("fighter", 17, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Party[0].CombatState.AutoCrits = 1
	use(t, cs, save, a, 17, "goblin#1")
	m = &cs.Monsters[0]
	for i := 0; i < 10; i++ {
		tickMonsterConditions(m)
	}
	if got, _ := weakenedDamage(m, 100); got != 25 {
		t.Errorf("t3 −75%% for good: 100 → %d, want 25", got)
	}
}

func TestRally(t *testing.T) {
	a := abilityFromData(t, "fighter", "rally")
	cs, save := martialFight("fighter", 10, nil)
	st := &cs.Party[0].CombatState
	st.CurrentHP = 50
	use(t, cs, save, a, 10, "")
	if !st.BonusActionUsed || st.RallyTurns != 3 {
		t.Fatalf("t1: %+v", st)
	}
	for i := 0; i < 4; i++ {
		tickPlayerAbilities(st)
	}
	if st.CurrentHP != 80 || st.RallyTurns != 0 {
		t.Errorf("3 heals of 10%%: HP %d (want 80), turns left %d", st.CurrentHP, st.RallyTurns)
	}

	cs, save = martialFight("fighter", 20, nil)
	st = &cs.Party[0].CombatState
	use(t, cs, save, a, 20, "")
	if got, _ := applyPlayerDamageRiders(st, 10, false); got != 12 {
		t.Errorf("t3 +20%% damage: 10 → %d, want 12", got)
	}
}

func TestIndomitableOncePerDay(t *testing.T) {
	a := abilityFromData(t, "fighter", "indomitable")
	cs, save := martialFight("fighter", 15, nil)
	st := &cs.Party[0].CombatState
	use(t, cs, save, a, 15, "")
	if st.IndomitableTurns != 2 || st.ActionUsed || st.BonusActionUsed {
		t.Errorf("t1: %d turns; it should cost no action", st.IndomitableTurns)
	}
	applyDamageToPlayer(cs, 500)
	if st.CurrentHP != 1 || st.IsUnconscious {
		t.Errorf("indomitable should hold at 1 HP, got %d", st.CurrentHP)
	}
	if save.Limits.AbilityUses("indomitable", 3) != 1 || !containsString(st.AbilitiesSpent, "indomitable") {
		t.Error("the day's use should be recorded on the save and marked spent")
	}
	// A new fight the same day: still spent.
	cs2, _ := martialFight("fighter", 15, nil)
	if _, err := useAbility(nil, cs2, save, a, 15, "", nil); err == nil {
		t.Error("used twice in a day")
	}
	// Tomorrow it's back.
	save.CurrentDay++
	use(t, cs2, save, a, 15, "")

	// Tier 3: twice a day, heals 10% a turn and doubles damage.
	cs, save = martialFight("fighter", 20, nil)
	st = &cs.Party[0].CombatState
	st.CurrentHP = 50
	use(t, cs, save, a, 20, "")
	tickPlayerAbilities(st)
	if st.CurrentHP != 60 {
		t.Errorf("t3 heal 10%%: HP %d, want 60", st.CurrentHP)
	}
	if got, _ := applyPlayerDamageRiders(st, 10, false); got != 20 {
		t.Errorf("t3 double damage: 10 → %d", got)
	}
	cs, _ = martialFight("fighter", 20, nil)
	use(t, cs, save, a, 20, "")
	if _, err := useAbility(nil, cs, save, a, 20, "", nil); err == nil {
		t.Error("tier 3 is twice a day")
	}
}

// ── Monk ──

func TestStunningStrike(t *testing.T) {
	a := abilityFromData(t, "monk", "stunning-strike")
	// WIS 20 at level 5: DC 8+3+5 = 16; a goblin (CON 0, −5) can't make it.
	cs, save := martialFight("monk", 5, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Party[0].CombatState.AutoCrits = 1
	use(t, cs, save, a, 5, "goblin#1")
	m := &cs.Monsters[0]
	if !HasCondition(m.Conditions, "stunned") || !IsIncapacitated(m.Conditions) {
		t.Fatalf("not stunned: %v", m.Conditions)
	}
	tickMonsterConditions(m)
	if HasCondition(m.Conditions, "stunned") {
		t.Error("t1 stun lasts 1 turn")
	}

	// Tier 4: triple damage while stunned, then a dazed turn after 3.
	cs, save = martialFight("monk", 20, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Party[0].CombatState.AutoCrits = 1
	use(t, cs, save, a, 20, "goblin#1")
	m = &cs.Monsters[0]
	if exposedPct(m) != 200 {
		t.Errorf("t4 exposure %d%%, want 200", exposedPct(m))
	}
	for i := 0; i < 3; i++ {
		tickMonsterConditions(m)
	}
	if HasCondition(m.Conditions, "stunned") || !HasCondition(m.Conditions, "dazed") || !IsIncapacitated(m.Conditions) {
		t.Errorf("t4 should leave it dazed after the stun: %v", m.Conditions)
	}
	tickMonsterConditions(m)
	if len(m.Conditions) != 0 {
		t.Errorf("dazed lasts one turn: %v", m.Conditions)
	}
}

func TestStepOfTheWind(t *testing.T) {
	a := abilityFromData(t, "monk", "step-of-the-wind")
	cs, save := martialFight("monk", 12, toughGoblins(types.Position{X: 7, Y: 5}))
	st := &cs.Party[0].CombatState
	use(t, cs, save, a, 12, "goblin#1")
	if chebyshev(cs.Party[0].Pos, cs.Monsters[0].Pos) != 1 || !st.Disengaged || !st.BonusActionUsed {
		t.Errorf("should appear beside the goblin, disengaged: pos %+v", cs.Party[0].Pos)
	}
	if st.WindStrikes != 1 || st.WindDamagePct != 50 || st.WindAutoCrit {
		t.Errorf("t2: %d strikes +%d%% crit %v", st.WindStrikes, st.WindDamagePct, st.WindAutoCrit)
	}

	// Tier 4: the next two attacks crit with +150%, spent as they're made.
	cs, save = martialFight("monk", 20, toughGoblins(types.Position{X: 7, Y: 5}))
	st = &cs.Party[0].CombatState
	use(t, cs, save, a, 20, "goblin#1")
	log, err := ProcessPlayerAttack(nil, cs, save, "goblin#1", "unarmed", "main", false, nil)
	if err != nil || !logHas(log, "CRITICAL HIT") || !logHas(log, "Step of the Wind +") {
		t.Errorf("empowered attack: %v %v", err, log)
	}
	if st.WindStrikes != 1 {
		t.Errorf("one empowered attack left, got %d", st.WindStrikes)
	}
}

func TestDeflectMissiles(t *testing.T) {
	a := abilityFromData(t, "monk", "deflect-missiles")
	cs, save := martialFight("monk", 10, toughGoblins(types.Position{X: 5, Y: 3}, types.Position{X: 6, Y: 3}))
	st := &cs.Party[0].CombatState
	use(t, cs, save, a, 10, "")
	if !st.DeflectReady || !st.ReactionUsed {
		t.Fatalf("deflect should ready on the reaction: %+v", st)
	}
	if _, err := useAbility(nil, cs, save, a, 10, "", nil); err == nil {
		t.Error("one reaction a round")
	}
	melee := types.MonsterAction{Name: "Scimitar", Type: "melee_attack", Hit: types.MonsterHit{Type: "slashing"}}
	if caught, _ := deflectAttack(cs, &cs.Party[0], save, &cs.Monsters[0], melee, 10); caught {
		t.Error("t1 catches missiles only")
	}
	bow := types.MonsterAction{Name: "Shortbow", Type: "ranged_attack", Hit: types.MonsterHit{Type: "piercing"}}
	if caught, _ := deflectAttack(cs, &cs.Party[0], save, &cs.Monsters[0], bow, 10); !caught {
		t.Fatal("the arrow should be caught")
	}
	if cs.Monsters[0].CurrentHP != 999-15 || cs.Monsters[1].CurrentHP != 999 || st.DeflectReady {
		t.Errorf("thrown back for 150%% at the archer only: %d / %d", cs.Monsters[0].CurrentHP, cs.Monsters[1].CurrentHP)
	}

	// Tier 3: any blow, 300% to every foe.
	cs, save = martialFight("monk", 20, toughGoblins(types.Position{X: 5, Y: 3}, types.Position{X: 6, Y: 3}))
	use(t, cs, save, a, 20, "")
	if caught, _ := deflectAttack(cs, &cs.Party[0], save, &cs.Monsters[0], melee, 10); !caught {
		t.Fatal("t3 catches any attack")
	}
	if cs.Monsters[0].CurrentHP != 999-30 || cs.Monsters[1].CurrentHP != 999-30 {
		t.Errorf("t3 300%% to all: %d / %d", cs.Monsters[0].CurrentHP, cs.Monsters[1].CurrentHP)
	}
}

func TestQuiveringPalm(t *testing.T) {
	a := abilityFromData(t, "monk", "quivering-palm")
	cs, save := martialFight("monk", 15, toughGoblins(types.Position{X: 5, Y: 3}))
	if _, err := useAbility(nil, cs, save, a, 15, "goblin#1", nil); err == nil {
		t.Fatal("Quivering Palm needs a touch")
	}
	cs.Monsters[0].Pos = types.Position{X: 2, Y: 3}
	use(t, cs, save, a, 15, "goblin#1")
	m := &cs.Monsters[0]
	if !HasCondition(m.Conditions, "quivering") || len(cs.Party[0].CombatState.Palms) != 1 {
		t.Fatalf("the palm should be set: %v", m.Conditions)
	}
	// WIS 20 at 15: DC 8+5+5 = 18; a goblin's CON save (−5) always fails.
	for i := 0; i < 2; i++ {
		abilityTurnStart(cs, &cs.Party[0], save)
	}
	if m.CurrentHP != 999 {
		t.Fatal("went off early")
	}
	log := abilityTurnStart(cs, &cs.Party[0], save)
	if m.CurrentHP != 699 || HasCondition(m.Conditions, "quivering") || len(cs.Party[0].CombatState.Palms) != 0 {
		t.Errorf("after 3 turns: 300 damage → HP %d; %v", m.CurrentHP, log)
	}

	// Tier 3: a foe under 30% dies at the touch.
	cs, save = martialFight("monk", 20, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Monsters[0].CurrentHP, cs.Monsters[0].MaxHP = 20, 100
	use(t, cs, save, a, 20, "goblin#1")
	if cs.Monsters[0].IsAlive || cs.Phase != "loot" {
		t.Errorf("t3 should kill outright: HP %d, phase %s", cs.Monsters[0].CurrentHP, cs.Phase)
	}
}

// ── Rogue ──

func TestHideInShadows(t *testing.T) {
	a := abilityFromData(t, "rogue", "hide-in-shadows")
	cs, save := martialFight("rogue", 3, toughGoblins(types.Position{X: 2, Y: 3}))
	st := &cs.Party[0].CombatState
	use(t, cs, save, a, 3, "")
	if st.HiddenTurns != 2 || !st.BonusActionUsed {
		t.Fatalf("t1: %+v", st)
	}
	if adv, _, _, _ := attackDefense(cs, &cs.Party[0], &cs.Monsters[0], false); adv != -1 {
		t.Errorf("attacks at a hidden rogue: advantage %d, want −1", adv)
	}
	if _, err := ProcessPlayerAttack(nil, cs, save, "goblin#1", "unarmed", "main", false, nil); err != nil {
		t.Fatal(err)
	}
	if st.HiddenTurns != 0 {
		t.Error("attacking should give a tier-1 rogue away")
	}

	// Tier 3: the first attack doesn't.
	cs, save = martialFight("rogue", 12, toughGoblins(types.Position{X: 2, Y: 3}))
	st = &cs.Party[0].CombatState
	use(t, cs, save, a, 12, "")
	ProcessPlayerAttack(nil, cs, save, "goblin#1", "unarmed", "main", false, nil)
	if st.HiddenTurns != 4 || st.HiddenFreeAttacks != 0 {
		t.Errorf("t3 stays hidden after one attack: %d turns, %d free", st.HiddenTurns, st.HiddenFreeAttacks)
	}
	for i := 0; i < 4; i++ {
		abilityTurnStart(cs, &cs.Party[0], save)
	}
	if st.HiddenTurns != 0 {
		t.Error("hiding wears off after its turns")
	}
}

func TestPoisonBlade(t *testing.T) {
	a := abilityFromData(t, "rogue", "poison-blade")
	cs, save := martialFight("rogue", 5, toughGoblins(types.Position{X: 2, Y: 3}))
	st := &cs.Party[0].CombatState
	use(t, cs, save, a, 5, "")
	if st.PoisonHits != 3 || st.PoisonDamage != 15 || !st.BonusActionUsed {
		t.Fatalf("t1: %+v", st)
	}
	st.AutoCrits = 1
	log, _ := ProcessPlayerAttack(nil, cs, save, "goblin#1", "unarmed", "main", false, nil)
	if !logHas(log, "Poison Blade: +15 poison") || cs.Monsters[0].CurrentHP > 999-16 || st.PoisonHits != 2 {
		t.Errorf("a coated hit adds 15 poison: HP %d, %v", cs.Monsters[0].CurrentHP, log)
	}

	// Poison-proof foes take none of it.
	undead := toughGoblins(types.Position{X: 2, Y: 3})[0]
	undead.Data.DamageImmunities = []string{"poison"}
	if d, _ := poisonHit(st, &undead); d != 0 {
		t.Errorf("poison immune took %d", d)
	}

	// Tier 4: slows and burns.
	cs, save = martialFight("rogue", 20, toughGoblins(types.Position{X: 2, Y: 3}))
	st = &cs.Party[0].CombatState
	use(t, cs, save, a, 20, "")
	st.AutoCrits = 1
	ProcessPlayerAttack(nil, cs, save, "goblin#1", "unarmed", "main", false, nil)
	m := &cs.Monsters[0]
	if !HasCondition(m.Conditions, "slowed") || !HasCondition(m.Conditions, "envenomed") || st.PoisonHits != 9 {
		t.Fatalf("t4 riders: %v, %d hits left", m.Conditions, st.PoisonHits)
	}
	if got, _ := weakenedDamage(m, 10); got != 7 {
		t.Errorf("slowed −30%%: 10 → %d", got)
	}
	before := m.CurrentHP
	conditionDamage(cs, save, m)
	if before-m.CurrentHP != 5 {
		t.Errorf("the burn does 5 a turn, did %d", before-m.CurrentHP)
	}
}

func TestAssassinate(t *testing.T) {
	a := abilityFromData(t, "rogue", "assassinate")
	cs, save := martialFight("rogue", 10, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Monsters[0].CurrentHP, cs.Monsters[0].MaxHP = 200, 1000 // 20% < 25%
	cs.Party[0].CombatState.AutoCrits = 1
	use(t, cs, save, a, 10, "goblin#1")
	if cs.Monsters[0].IsAlive {
		t.Errorf("a weakened foe should die: HP %d", cs.Monsters[0].CurrentHP)
	}

	cs, save = martialFight("rogue", 10, toughGoblins(types.Position{X: 2, Y: 3}))
	cs.Party[0].CombatState.AutoCrits = 1
	log := use(t, cs, save, a, 10, "goblin#1")
	if !logHas(log, "Assassinate: 250% damage") || !cs.Monsters[0].IsAlive {
		t.Errorf("a healthy foe takes 250%%: %v", log)
	}
	cs.Party[0].CombatState.ActionUsed = false
	if _, err := useAbility(nil, cs, save, a, 10, "goblin#1", nil); err == nil {
		t.Error("once per fight")
	}
}

func TestEvasion(t *testing.T) {
	old := advancementNow
	t.Cleanup(func() { advancementNow = old })
	advancementNow = func() []types.AdvancementEntry {
		var adv []types.AdvancementEntry
		for l := 1; l <= 20; l++ {
			adv = append(adv, types.AdvancementEntry{Level: l, ExperiencePoints: (l - 1) * 1000})
		}
		return adv
	}
	cs, save := martialFight("rogue", 8, toughGoblins(types.Position{X: 2, Y: 3}))
	st := &cs.Party[0].CombatState
	st.Resource.Current = 0
	save.Experience = 7000 // level 8
	if dmg, log := evasion(cs, save, 12); dmg != 0 || len(log) == 0 {
		t.Errorf("evasion: %d damage left", dmg)
	}
	save.Experience = 6000 // level 7: not yet
	if dmg, _ := evasion(cs, save, 12); dmg != 12 {
		t.Errorf("level 7 has no evasion, %d left", dmg)
	}
	save.Experience = 12000 // level 13: +2 Cunning
	evasion(cs, save, 12)
	if st.Resource.Current != 2 {
		t.Errorf("t2 cunning %d, want 2", st.Resource.Current)
	}
	save.Experience = 17000 // level 18: +3, half thrown at the goblin beside you
	evasion(cs, save, 12)
	if st.Resource.Current != 5 || cs.Monsters[0].CurrentHP != 999-6 {
		t.Errorf("t3: cunning %d, goblin HP %d", st.Resource.Current, cs.Monsters[0].CurrentHP)
	}
	save.Class = "fighter"
	if dmg, _ := evasion(cs, save, 12); dmg != 12 {
		t.Error("only rogues evade")
	}
}

// ── Party fights ──

// In a party fight an ability acts as whoever's turn it is: the second
// member leaps, the first stays put, and the leaper's palm ticks on their turn.
func TestAbilitiesActAsTheActor(t *testing.T) {
	cs := partyBoard(toughGoblins(types.Position{X: 6, Y: 3}))
	cs.Actor = 1
	save := &types.SaveFile{Class: "barbarian", Inventory: map[string]interface{}{}, Stats: statMap(16, 10, 14, 10, 10, 10)}
	InitResourcePool(&cs.Party[1].CombatState, "barbarian", 7, save.Stats)
	cs.Party[1].CombatState.Resource.Current = 100
	use(t, cs, save, abilityFromData(t, "barbarian", "savage-leap"), 7, "goblin#1")
	if cs.Party[0].Pos != (types.Position{X: 1, Y: 3}) || chebyshev(cs.Party[1].Pos, cs.Monsters[0].Pos) != 1 {
		t.Errorf("Bo should leap, Ann stay: %+v / %+v", cs.Party[0].Pos, cs.Party[1].Pos)
	}
	if !cs.Party[1].CombatState.ActionUsed || cs.Party[0].CombatState.ActionUsed {
		t.Error("the leap spends Bo's action, not Ann's")
	}

	monk := &types.SaveFile{Class: "monk", Inventory: map[string]interface{}{}, Stats: statMap(10, 10, 10, 10, 20, 10)}
	InitResourcePool(&cs.Party[1].CombatState, "monk", 15, monk.Stats)
	cs.Party[1].CombatState.ActionUsed = false
	use(t, cs, monk, abilityFromData(t, "monk", "quivering-palm"), 15, "goblin#1")
	if len(cs.Party[1].CombatState.Palms) != 1 || len(cs.Party[0].CombatState.Palms) != 0 {
		t.Error("the palm belongs to Bo")
	}
}

// Lasting ability state is listed for the combat HUD.
func TestAbilityBuffsShowInHUD(t *testing.T) {
	cs := boardWith(toughGoblins(types.Position{X: 2, Y: 3}))
	st := &types.PlayerCombatState{BerserkTurns: 3, BerserkDamagePct: 100, HiddenTurns: 2, PoisonHits: 3, PoisonDamage: 15,
		RallyTurns: 2, RallyHealPct: 10, IndomitableTurns: 1, WindStrikes: 1, WindDamagePct: 50, DeflectReady: true, DeflectPct: 150,
		AutoCrits: 1, CritMultiplier: 3, VulnerablePct: 30,
		Palms: []types.PalmMark{{MonsterID: "goblin#1", Turns: 2, Damage: 300, DC: 18}}}
	names := map[string]bool{}
	for _, b := range AbilityBuffs(cs, st) {
		names[b.Name] = true
		if b.Summary == "" {
			t.Errorf("%s has no summary", b.Name)
		}
	}
	for _, want := range []string{"Berserker Mode", "Hidden", "Poison Blade", "Rally", "Indomitable", "Step of the Wind",
		"Deflect Missiles", "Quivering Palm", "Reckless Attack", "Reckless"} {
		if !names[want] {
			t.Errorf("%s missing from the HUD", want)
		}
	}
}
