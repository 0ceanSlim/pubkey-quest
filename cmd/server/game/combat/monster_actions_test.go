package combat

import (
	"strings"
	"testing"

	"pubkey-quest/types"
)

// Unit tests for monster actions (monster_actions.go): multiattack routines,
// save actions and their areas, recharge, regeneration, grips, invisibility
// and charm. No database: AC comes from monsterTurn.acFor.

func ip(n int) *int { return &n }

func trollData() types.MonsterData {
	return types.MonsterData{
		ID: "troll", Name: "Troll", HitPoints: 84,
		Speed: types.MonsterSpeed{Walk: 30},
		Stats: types.MonsterStats{Strength: 18, Dexterity: 13, Constitution: 20},
		Actions: []types.MonsterAction{
			{Name: "Multiattack", Type: "multiattack", Sequences: [][]string{{"Bite", "Claw", "Claw"}}},
			{Name: "Bite", Type: "melee_attack", AttackBonus: 7, Hit: types.MonsterHit{Dice: "1d6", Mod: 4, Type: "piercing"}},
			{Name: "Claw", Type: "melee_attack", AttackBonus: 7, Hit: types.MonsterHit{Dice: "2d6", Mod: 4, Type: "slashing"}},
		},
		SpecialAbilities: []types.MonsterSpecialAbility{{
			Name: "Regeneration", Type: "passive",
			Mechanic: &types.MonsterMechanic{Type: "regeneration", HPPerTurn: 10, DisabledBy: []string{"acid", "fire"}},
		}},
	}
}

func instance(d types.MonsterData, hp int) types.MonsterInstance {
	m := types.MonsterInstance{TemplateID: d.ID, InstanceID: d.ID, Name: d.Name, IsAlive: true, CurrentHP: hp, MaxHP: d.HitPoints, Data: d}
	spawnTraits(&m)
	return m
}

// testSave is a bare save with ability scores of 10.
func testSave() *types.SaveFile {
	return &types.SaveFile{Class: "Fighter", Stats: map[string]interface{}{
		"Strength": 10.0, "Dexterity": 10.0, "Constitution": 10.0, "Intelligence": 10.0, "Wisdom": 10.0, "Charisma": 10.0,
	}}
}

func turnAt(ac int) *monsterTurn {
	return &monsterTurn{save: testSave(), acFor: func(*types.PartyCombatant, *types.SaveFile) int { return ac }}
}

// bigHP gives every member a deep pool so a test's hits never down them.
func bigHP(cs *types.CombatSession) {
	for i := range cs.Party {
		cs.Party[i].CombatState.CurrentHP, cs.Party[i].CombatState.MaxHP = 500, 500
	}
}

func countLines(log []string, sub string) int {
	n := 0
	for _, l := range log {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func TestMultiattackRunsTheWholeRoutine(t *testing.T) {
	cs := boardWith([]types.MonsterInstance{instance(trollData(), 84)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3} // beside the player at (1,3)

	idx := selectActionFor(cs, m)
	if idx != 0 {
		t.Fatalf("troll beside its prey chose action %d, want Multiattack (0)", idx)
	}
	log := monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: idx})
	if got := countLines(log, "attacks with"); got != 3 {
		t.Fatalf("multiattack made %d attacks, want 3:\n%s", got, strings.Join(log, "\n"))
	}
	if countLines(log, "attacks with Bite") != 1 || countLines(log, "attacks with Claw") != 2 {
		t.Errorf("routine should be bite + two claws:\n%s", strings.Join(log, "\n"))
	}
}

func TestMultiattackPicksTheRoutineThatReaches(t *testing.T) {
	d := types.MonsterData{
		ID: "manticore", Name: "Manticore", HitPoints: 68, Speed: types.MonsterSpeed{Walk: 30},
		Actions: []types.MonsterAction{
			{Name: "Multiattack", Type: "multiattack", Sequences: [][]string{{"Bite", "Claw", "Claw"}, {"Tail Spike", "Tail Spike", "Tail Spike"}}},
			{Name: "Bite", Type: "melee_attack", AttackBonus: 5, Hit: types.MonsterHit{Dice: "1d8", Mod: 3, Type: "piercing"}},
			{Name: "Claw", Type: "melee_attack", AttackBonus: 5, Hit: types.MonsterHit{Dice: "1d6", Mod: 3, Type: "slashing"}},
			{Name: "Tail Spike", Type: "ranged_attack", AttackBonus: 5, Range: ip(5), RangeLong: ip(6), Hit: types.MonsterHit{Dice: "1d8", Mod: 3, Type: "piercing"}},
		},
	}
	cs := boardWith([]types.MonsterInstance{instance(d, 68)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 5, Y: 3} // four cells off: only the spikes reach
	routine := pickRoutine(cs, m, &m.Data.Actions[0], &cs.Party[0], chebyshev(m.Pos, cs.Party[0].Pos))
	if len(routine) != 3 || routine[0] != "Tail Spike" {
		t.Fatalf("at range 4 the routine = %v, want three tail spikes", routine)
	}
	log := monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: 0})
	if got := countLines(log, "attacks with Tail Spike"); got != 3 {
		t.Errorf("made %d tail spike attacks, want 3", got)
	}
}

// breather is a monster with a cone breath (recharge 5–6) and a bite.
func breather(dc int) types.MonsterData {
	return types.MonsterData{
		ID: "wyrmling", Name: "Wyrmling", HitPoints: 75, Speed: types.MonsterSpeed{Walk: 30},
		Actions: []types.MonsterAction{
			{Name: "Bite", Type: "melee_attack", AttackBonus: 6, Hit: types.MonsterHit{Dice: "1d10", Mod: 4, Type: "piercing"}},
			{Name: "Fire Breath", Type: "save", Recharge: "5-6",
				Area: &types.SpellArea{Shape: "cone", Radius: 3},
				Save: &types.MonsterSave{Ability: "dexterity", DC: dc, Half: true},
				Hit:  types.MonsterHit{Dice: "6d6", Type: "fire"}},
		},
	}
}

func TestBreathWeaponCatchesTheConeAndRecharges(t *testing.T) {
	cs := partyBoard([]types.MonsterInstance{instance(breather(99), 75)})
	cs.Party = append(cs.Party, types.PartyCombatant{Type: "player", ID: "c", Name: "Cy"})
	bigHP(cs)
	m := &cs.Monsters[0]
	// The wyrmling at (5,3) breathes west: (4,3) and (3,3) are in the cone,
	// (5,6) is not.
	m.Pos = types.Position{X: 5, Y: 3}
	cs.Party[0].Pos = types.Position{X: 4, Y: 3}
	cs.Party[1].Pos = types.Position{X: 3, Y: 3}
	cs.Party[2].Pos = types.Position{X: 5, Y: 6}
	idx := selectActionFor(cs, m)
	if m.Data.Actions[idx].Name != "Fire Breath" {
		t.Fatalf("a ready breath should come first, got %s", m.Data.Actions[idx].Name)
	}
	log := monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: idx})
	for i, want := range []bool{true, true, false} {
		hurt := cs.Party[i].CombatState.CurrentHP < 500
		if hurt != want {
			t.Errorf("member %d at %+v hurt=%v, want %v:\n%s", i, cs.Party[i].Pos, hurt, want, strings.Join(log, "\n"))
		}
	}
	if actionReady(m, &m.Data.Actions[1]) {
		t.Fatal("breath should be spent after use")
	}
	if idx := selectActionFor(cs, m); idx >= 0 && m.Data.Actions[idx].Name == "Fire Breath" {
		t.Fatal("a spent breath was chosen again")
	}
	for i := 0; i < 200 && !actionReady(m, &m.Data.Actions[1]); i++ {
		rechargeActions(m)
	}
	if !actionReady(m, &m.Data.Actions[1]) {
		t.Fatal("breath never recharged in 200 rolls")
	}
}

func TestSaveForHalf(t *testing.T) {
	cs := boardWith([]types.MonsterInstance{instance(breather(-50), 75)}) // can't fail
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 3, Y: 3}
	log := runSaveAction(turnAt(10), cs, m, &m.Data.Actions[1], &cs.Party[0])
	lost := 500 - cs.Party[0].CombatState.CurrentHP
	if lost < 3 || lost > 18 { // half of 6d6
		t.Errorf("a made save took %d, want half of 6d6 (3–18):\n%s", lost, strings.Join(log, "\n"))
	}
}

func TestDropToZeroOnAFailedSave(t *testing.T) {
	wail := types.MonsterAction{Name: "Wail", Type: "save", Recharge: "once_per_combat",
		Area: &types.SpellArea{Shape: "self_radius", Radius: 4},
		Save: &types.MonsterSave{Ability: "constitution", DC: 99}, OnFail: "drop_to_zero",
		Hit: types.MonsterHit{Dice: "3d6", Mod: 3, Type: "psychic"}}
	d := types.MonsterData{ID: "banshee", Name: "Banshee", HitPoints: 58, Actions: []types.MonsterAction{wail}}
	cs := boardWith([]types.MonsterInstance{instance(d, 58)})
	bigHP(cs)
	cs.Monsters[0].Pos = types.Position{X: 3, Y: 3}
	runSaveAction(turnAt(10), cs, &cs.Monsters[0], &cs.Monsters[0].Data.Actions[0], &cs.Party[0])
	if cs.Party[0].CombatState.CurrentHP != 0 || cs.Phase != "death_saves" {
		t.Errorf("failed wail: HP %d phase %q, want 0 and death saves", cs.Party[0].CombatState.CurrentHP, cs.Phase)
	}
}

func TestGazeLandsARepeatingCondition(t *testing.T) {
	glare := types.MonsterAction{Name: "Dreadful Glare", Type: "save", Range: ip(6),
		Save:      &types.MonsterSave{Ability: "wisdom", DC: 99},
		Condition: &types.MonsterCondition{Name: "frightened", Repeat: true}}
	d := types.MonsterData{ID: "mummy", Name: "Mummy", HitPoints: 58, Actions: []types.MonsterAction{
		glare,
		{Name: "Fist", Type: "melee_attack", AttackBonus: 5, Hit: types.MonsterHit{Dice: "2d6", Mod: 3, Type: "bludgeoning"}},
	}}
	cs := boardWith([]types.MonsterInstance{instance(d, 58)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3}
	idx := selectActionFor(cs, m)
	if m.Data.Actions[idx].Name != "Dreadful Glare" {
		t.Fatalf("glare should come before the fist on an unafraid target, got %s", m.Data.Actions[idx].Name)
	}
	monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: idx})
	var got *types.CombatCondition
	for i, c := range cs.Party[0].CombatState.Conditions {
		if c.Name == "frightened" {
			got = &cs.Party[0].CombatState.Conditions[i]
		}
	}
	if got == nil || got.SaveDC != 99 || got.SaveStat != "wisdom" {
		t.Fatalf("frightened with a wisdom re-save expected, got %+v", cs.Party[0].CombatState.Conditions)
	}
	if idx := selectActionFor(cs, m); m.Data.Actions[idx].Name != "Fist" {
		t.Errorf("once frightened, it should punch, chose %s", m.Data.Actions[idx].Name)
	}
}

func TestRegenerationAndFireStopsIt(t *testing.T) {
	cs := boardWith([]types.MonsterInstance{instance(trollData(), 50)})
	m := &cs.Monsters[0]
	save := testSave()
	regenerate(cs, save, m)
	if m.CurrentHP != 60 {
		t.Fatalf("regenerated to %d, want 60", m.CurrentHP)
	}
	ResolveDamageToMonster("1d6", 0, "fire", false, m)
	before := m.CurrentHP
	regenerate(cs, save, m)
	if m.CurrentHP != before {
		t.Errorf("fire should stop the next regeneration: %d → %d", before, m.CurrentHP)
	}
	regenerate(cs, save, m)
	if m.CurrentHP != before+10 {
		t.Errorf("regeneration should resume the turn after: %d → %d", before, m.CurrentHP)
	}
}

func TestGripHoldsHurtsAndLetsGo(t *testing.T) {
	d := types.MonsterData{ID: "mound", Name: "Shambling Mound", HitPoints: 136, Speed: types.MonsterSpeed{Walk: 20}}
	cs := boardWith([]types.MonsterInstance{instance(d, 136)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3}
	p := &cs.Party[0]
	applyGrip(cs, m, p, &types.MonsterHitSpecial{Type: "grapple", Effect: "engulfed", DC: 14, Dice: "2d8+4", DamageType: "bludgeoning"})
	if !HasCondition(p.CombatState.Conditions, "engulfed") || !IsSpeedZero(p.CombatState.Conditions) {
		t.Fatalf("engulfed should hold the player fast: %+v", p.CombatState.Conditions)
	}
	holdTick(cs, testSave(), m)
	if lost := 500 - p.CombatState.CurrentHP; lost < 6 || lost > 20 {
		t.Errorf("engulfed took %d at the mound's turn, want 2d8+4", lost)
	}
	m.Pos = types.Position{X: 6, Y: 3} // shoved away: it can't keep hold
	holdTick(cs, testSave(), m)
	if HasCondition(p.CombatState.Conditions, "engulfed") {
		t.Error("a grip should end when the monster is no longer beside its prey")
	}

	m.Pos = types.Position{X: 2, Y: 3}
	applyGrip(cs, m, p, &types.MonsterHitSpecial{Type: "grapple", DC: 14})
	m.IsAlive = false
	releaseLostHolds(cs, p)
	if HasCondition(p.CombatState.Conditions, "grappled") {
		t.Error("a dead monster's grip should end as the player's turn starts")
	}
}

func TestAfterHitsGatesARider(t *testing.T) {
	slam := types.MonsterAction{Name: "Slam", Type: "melee_attack", AttackBonus: 7,
		Hit: types.MonsterHit{Dice: "2d8", Mod: 4, Type: "bludgeoning",
			Special: &types.MonsterHitSpecial{Type: "grapple", Effect: "engulfed", DC: 14, AfterHits: 2}}}
	d := types.MonsterData{ID: "mound", Name: "Mound", HitPoints: 136, Actions: []types.MonsterAction{slam}}
	cs := boardWith([]types.MonsterInstance{instance(d, 136)})
	bigHP(cs)
	m := &cs.Monsters[0]
	mt := turnAt(10)
	mt.hits = 1
	monsterRider(mt, cs, mt.save, m, &m.Data.Actions[0])
	if HasCondition(cs.Party[0].CombatState.Conditions, "engulfed") {
		t.Fatal("one hit shouldn't engulf")
	}
	mt.hits = 2
	monsterRider(mt, cs, mt.save, m, &m.Data.Actions[0])
	if !HasCondition(cs.Party[0].CombatState.Conditions, "engulfed") {
		t.Fatal("the second hit should engulf")
	}
}

func TestInvisibleFlipsAdvantage(t *testing.T) {
	d := types.MonsterData{ID: "stalker", Name: "Invisible Stalker", HitPoints: 104,
		SpecialAbilities: []types.MonsterSpecialAbility{{Name: "Invisibility", Mechanic: &types.MonsterMechanic{Type: "invisible"}}}}
	m := instance(d, 104)
	if got := ConditionAttackAdvantage(m.Conditions, nil); got != 1 {
		t.Errorf("an invisible attacker's advantage = %d, want +1", got)
	}
	if got := ConditionAttackAdvantage(nil, m.Conditions); got != -1 {
		t.Errorf("attacking the invisible = %d, want −1", got)
	}
}

func TestCharmBlocksAttacksUntilTheCharmerHurtsYou(t *testing.T) {
	d := types.MonsterData{ID: "oni", Name: "Oni", HitPoints: 110}
	cs := boardWith([]types.MonsterInstance{instance(d, 110)})
	bigHP(cs)
	m := &cs.Monsters[0]
	p := &cs.Party[0]
	applyActionCondition(cs, m, p, &types.MonsterCondition{Name: "charmed", Repeat: true}, "wisdom", 13)
	if !charmedBy(&p.CombatState, m) {
		t.Fatal("charmed by the oni expected")
	}
	landOnMember(turnAt(10), cs, m, p, testSave(), 5, false)
	if charmedBy(&p.CombatState, m) {
		t.Error("being hurt by the charmer should break the charm")
	}
}

func TestExtraDamageWithASave(t *testing.T) {
	sting := types.MonsterAction{Name: "Stinger", Type: "melee_attack", AttackBonus: 7,
		Hit: types.MonsterHit{Dice: "2d6", Mod: 4, Type: "piercing",
			Extra: []types.MonsterExtraDamage{{Dice: "7d6", Type: "poison", Save: &types.MonsterSave{Ability: "constitution", DC: 99, Half: true}}}}}
	d := types.MonsterData{ID: "wyvern", Name: "Wyvern", HitPoints: 110, Actions: []types.MonsterAction{sting}}
	cs := boardWith([]types.MonsterInstance{instance(d, 110)})
	bigHP(cs)
	m := &cs.Monsters[0]
	extra, _ := hitExtras(cs, testSave(), m, &m.Data.Actions[0], &cs.Party[0], false)
	if extra < 7 || extra > 42 {
		t.Errorf("failed poison save added %d, want 7d6", extra)
	}
}

func TestChargeUsesTheGoreAfterARun(t *testing.T) {
	d := types.MonsterData{ID: "minotaur", Name: "Minotaur", HitPoints: 76, Speed: types.MonsterSpeed{Walk: 40},
		Actions: []types.MonsterAction{
			{Name: "Greataxe", Type: "melee_attack", AttackBonus: 6, Hit: types.MonsterHit{Dice: "2d12", Mod: 4, Type: "slashing"}},
			{Name: "Gore", Type: "melee_attack", AttackBonus: 6, Hit: types.MonsterHit{Dice: "2d8", Mod: 4, Type: "piercing"}},
		},
		SpecialAbilities: []types.MonsterSpecialAbility{{Name: "Charge", Type: "passive",
			Mechanic: &types.MonsterMechanic{Type: "charge", Attack: "Gore", MinMove: 2, Dice: "2d8", DamageType: "piercing"}}},
	}
	cs := boardWith([]types.MonsterInstance{instance(d, 76)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3}

	if idx := selectActionFor(cs, m); idx != 0 {
		t.Fatalf("standing minotaur chose action %d, want the greataxe (0)", idx)
	}
	m.MovedThisTurn = 1
	if idx := selectActionFor(cs, m); idx != 0 {
		t.Fatalf("minotaur that stepped once chose action %d, want the greataxe (0)", idx)
	}
	m.MovedThisTurn = 3
	idx := selectActionFor(cs, m)
	if idx != 1 {
		t.Fatalf("minotaur after a run chose action %d, want the gore (1)", idx)
	}
	var log []string
	for try := 0; try < 20 && countLines(log, "the charge") == 0; try++ { // a natural 1 misses
		log = monsterAct(turnAt(1), cs, m, MonsterDecision{Action: "attack", ActionIndex: idx})
	}
	if countLines(log, "the charge") == 0 {
		t.Fatalf("a charging gore dealt no charge damage:\n%s", strings.Join(log, "\n"))
	}
}

func rexData() types.MonsterData {
	return types.MonsterData{ID: "rex", Name: "Rex", HitPoints: 136, Speed: types.MonsterSpeed{Walk: 50},
		Actions: []types.MonsterAction{
			{Name: "Multiattack", Type: "multiattack", Sequences: [][]string{{"Bite", "Tail"}}, DistinctTargets: true},
			{Name: "Bite", Type: "melee_attack", AttackBonus: 10, Reach: ip(2), Hit: types.MonsterHit{Dice: "4d12", Mod: 7, Type: "piercing"}},
			{Name: "Tail", Type: "melee_attack", AttackBonus: 10, Reach: ip(2), Hit: types.MonsterHit{Dice: "3d8", Mod: 7, Type: "bludgeoning"}},
		}}
}

func TestDistinctTargetsSpreadsTheRoutine(t *testing.T) {
	// Alone, the rex only bites: its tail can't go at the one it bit.
	cs := boardWith([]types.MonsterInstance{instance(rexData(), 136)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3}
	log := monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: selectActionFor(cs, m)})
	if got := countLines(log, "attacks with"); got != 1 {
		t.Fatalf("against one foe the rex made %d attacks, want 1:\n%s", got, strings.Join(log, "\n"))
	}

	// With two in reach it bites one and tail-whips the other.
	cs = partyBoard([]types.MonsterInstance{instance(rexData(), 136)})
	bigHP(cs)
	m = &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3}
	log = monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: selectActionFor(cs, m)})
	if got := countLines(log, "attacks with"); got != 2 {
		t.Fatalf("against two foes the rex made %d attacks, want 2:\n%s", got, strings.Join(log, "\n"))
	}
}

func TestRoutineKeepsItsBreath(t *testing.T) {
	d := types.MonsterData{ID: "chimera", Name: "Chimera", HitPoints: 114, Speed: types.MonsterSpeed{Walk: 30},
		Actions: []types.MonsterAction{
			{Name: "Multiattack", Type: "multiattack", Sequences: [][]string{{"Fire Breath", "Horns", "Claws"}, {"Bite", "Horns", "Claws"}}},
			{Name: "Bite", Type: "melee_attack", AttackBonus: 7, Hit: types.MonsterHit{Dice: "2d6", Mod: 4, Type: "piercing"}},
			{Name: "Horns", Type: "melee_attack", AttackBonus: 7, Hit: types.MonsterHit{Dice: "1d12", Mod: 4, Type: "bludgeoning"}},
			{Name: "Claws", Type: "melee_attack", AttackBonus: 7, Hit: types.MonsterHit{Dice: "2d6", Mod: 4, Type: "slashing"}},
			{Name: "Fire Breath", Type: "save", Recharge: "5-6", Area: &types.SpellArea{Shape: "cone", Radius: 3},
				Save: &types.MonsterSave{Ability: "dexterity", DC: 15, Half: true}, Hit: types.MonsterHit{Dice: "7d8", Type: "fire"}},
		}}
	cs := boardWith([]types.MonsterInstance{instance(d, 114)})
	bigHP(cs)
	m := &cs.Monsters[0]
	m.Pos = types.Position{X: 2, Y: 3}
	idx := selectActionFor(cs, m)
	if m.Data.Actions[idx].Type != "multiattack" {
		t.Fatalf("chimera chose %s, want its multiattack (the breath rides in it)", m.Data.Actions[idx].Name)
	}
	log := monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: idx})
	if countLines(log, "Fire Breath") == 0 || countLines(log, "attacks with") != 2 {
		t.Fatalf("want the breath then two attacks:\n%s", strings.Join(log, "\n"))
	}
	if actionReady(m, &m.Data.Actions[4]) {
		t.Fatal("the breath should be spent")
	}
	log = monsterAct(turnAt(10), cs, m, MonsterDecision{Action: "attack", ActionIndex: selectActionFor(cs, m)})
	if got := countLines(log, "attacks with"); got != 3 {
		t.Fatalf("breath spent: want bite, horns and claws, got %d attacks:\n%s", got, strings.Join(log, "\n"))
	}
}
