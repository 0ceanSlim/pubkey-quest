package combat

import (
	"testing"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/types"
)

// The half-built mechanics finished for the release: magic weapon bonuses on
// every weapon path, and the monster abilities the validator used to flag.

// swordSave holds a longsword in the main hand.
func swordSave() *types.SaveFile {
	return &types.SaveFile{
		Class: "Fighter", HP: 1000, MaxHP: 1000,
		Stats: map[string]interface{}{"strength": 10, "dexterity": 10, "constitution": 10, "intelligence": 10, "wisdom": 10, "charisma": 10},
		Inventory: map[string]interface{}{
			"general_slots": []interface{}{},
			"gear_slots": map[string]interface{}{
				"mainhand": map[string]interface{}{"item": "longsword", "quantity": 1},
				"offhand":  map[string]interface{}{"item": nil, "quantity": 0},
			},
		},
	}
}

// tough is a goblin that can take anything and is easy to hit.
func tough() *types.CombatSession {
	cs := boardWith(goblins(1))
	cs.Monsters[0].CurrentHP, cs.Monsters[0].MaxHP, cs.Monsters[0].ArmorClass = 5000, 5000, -50
	cs.Monsters[0].Pos = types.Position{X: 2, Y: 3}
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 1000, 1000
	return cs
}

// firstHit repeats an attack until it lands (a natural 1 always misses) and
// returns the damage dealt by the hit.
func firstHit(t *testing.T, cs *types.CombatSession, attack func()) int {
	t.Helper()
	m := &cs.Monsters[0]
	for i := 0; i < 50; i++ {
		before := m.CurrentHP
		attack()
		if m.CurrentHP < before {
			return before - m.CurrentHP
		}
	}
	t.Fatal("never hit")
	return 0
}

// A magic weapon's bonus rides opportunity and readied attacks too.
func TestWeaponBuffsOnSideAttacks(t *testing.T) {
	wornDB(t)
	db := serverdb.GetDB()
	buff := types.SpellBuff{Name: "Longsword +100", HitBonus: 100, WeaponKinds: []string{"longsword"}}
	cs := tough()
	save := swordSave()
	cs.Party[0].CombatState.SpellBuffs = []types.SpellBuff{buff}
	oa := firstHit(t, cs, func() {
		cs.Party[0].CombatState.ReactionUsed = false
		executePlayerOA(cs, save, db, &cs.Monsters[0])
	})
	if oa < 100 {
		t.Errorf("opportunity attack dealt %d, want the +100", oa)
	}
	if ready := firstHit(t, cs, func() { executeReadiedAttack(db, cs, save, &cs.Monsters[0]) }); ready < 100 {
		t.Errorf("readied attack dealt %d, want the +100", ready)
	}
	// With a dagger in hand, the sword's bonus stays off.
	save.Inventory["gear_slots"].(map[string]interface{})["mainhand"] = map[string]interface{}{"item": "dagger", "quantity": 1}
	if d := firstHit(t, cs, func() { executeReadiedAttack(db, cs, save, &cs.Monsters[0]) }); d >= 100 {
		t.Errorf("a dagger got the sword's bonus: %d", d)
	}
}

// A thrown flask gets buffs on every attack (bless-like), never a weapon's own.
func TestThrownItemBuffs(t *testing.T) {
	wornDB(t)
	cs := tough()
	save := swordSave()
	item := map[string]interface{}{"id": "acid", "range": float64(4), "range_long": float64(12)}
	throw := map[string]interface{}{"damage": "1d1", "damage_type": "acid"}
	throwOnce := func() {
		cs.Party[0].CombatState.ActionUsed = false
		slot := map[string]interface{}{"item": "acid", "quantity": 1}
		if _, err := throwItem(cs, save, item, throw, "acid", "Acid", slot, false, ""); err != nil {
			t.Fatal(err)
		}
	}
	cs.Party[0].CombatState.SpellBuffs = []types.SpellBuff{{Name: "Everything +50", HitBonus: 50}}
	if d := firstHit(t, cs, throwOnce); d < 51 || d > 52 { // 52 on a critical
		t.Errorf("acid with an all-attacks +50: %d damage, want 51", d)
	}
	cs.Party[0].CombatState.SpellBuffs = []types.SpellBuff{{Name: "Longsword +50", HitBonus: 50, WeaponKinds: []string{"longsword"}}}
	if d := firstHit(t, cs, throwOnce); d > 2 {
		t.Errorf("acid took a sword's bonus: %d damage, want 1", d)
	}
}

// Savage Leap's weapon damage counts the weapon's own bonus and dice.
func TestWeaponOwnDamage(t *testing.T) {
	st := &types.PlayerCombatState{SpellBuffs: []types.SpellBuff{
		{Name: "Flame Tongue", HitDice: "2d1", HitType: "fire", WeaponKinds: []string{"longsword"}},
		{Name: "Bless", HitBonus: 9},
	}}
	m := &goblins(1)[0]
	if d := weaponOwnDamage(st, m, types.WeaponKinds(map[string]interface{}{"id": "longsword"}, false), "slashing"); d != 2 {
		t.Errorf("own damage %d, want the flame tongue's 2 and not the unlimited buff", d)
	}
}

// monster builds a monster with one attack.
func monster(name string, hp int, a types.MonsterAction, traits ...types.MonsterSpecialAbility) types.MonsterInstance {
	d := types.MonsterData{ID: name, Name: name, HitPoints: hp, Speed: types.MonsterSpeed{Walk: 30},
		Stats: types.MonsterStats{Strength: 10, Dexterity: 10, Constitution: 10}, Actions: []types.MonsterAction{a}, SpecialAbilities: traits}
	return types.MonsterInstance{TemplateID: name, InstanceID: name, Name: name, IsAlive: true, CurrentHP: hp, MaxHP: hp, Data: d, Pos: types.Position{X: 2, Y: 3}}
}

// noCrits keeps a monster's natural 20 from doubling its dice, so damage in
// these tests is exact.
var noCrits = types.SpellBuff{Name: "Adamantine", NoCrits: true}

// hitUntil runs the monster's attack until it lands (never a critical).
func hitUntil(t *testing.T, cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance) (*monsterTurn, []string) {
	t.Helper()
	cs.Party[0].CombatState.SpellBuffs = []types.SpellBuff{noCrits}
	for i := 0; i < 50; i++ {
		mt := &monsterTurn{save: save, acFor: func(*types.PartyCombatant, *types.SaveFile) int { return -50 }}
		before := cs.Party[0].CombatState.CurrentHP
		log := monsterAttack(mt, cs, m, &m.Data.Actions[0], &cs.Party[0])
		if cs.Party[0].CombatState.CurrentHP < before || mt.hits > 0 {
			return mt, log
		}
	}
	t.Fatal("never hit")
	return nil, nil
}

func plainSave() *types.SaveFile {
	return &types.SaveFile{HP: 100, MaxHP: 100, Stats: map[string]interface{}{"strength": 10, "dexterity": 10, "constitution": 10}, Inventory: map[string]interface{}{}}
}

func TestSwarmBitesSofterAtHalfHP(t *testing.T) {
	bites := types.MonsterAction{Name: "Bites", Type: "melee_attack", AttackBonus: 100, Hit: types.MonsterHit{Dice: "10d1", Type: "piercing",
		Special: &types.MonsterHitSpecial{Type: "half_hp_damage", BelowHalfDice: "1d1"}}}
	for _, c := range []struct{ hp, want int }{{20, 10}, {10, 1}} {
		cs := boardWith([]types.MonsterInstance{monster("swarm", 20, bites)})
		cs.Monsters[0].CurrentHP = c.hp
		cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 100, 100
		hitUntil(t, cs, plainSave(), &cs.Monsters[0])
		if got := 100 - cs.Party[0].CombatState.CurrentHP; got != c.want {
			t.Errorf("swarm on %d/20 HP bit for %d, want %d", c.hp, got, c.want)
		}
	}
}

// A vampire's bite: it drinks the necrotic, which comes off your maximum until
// a long rest.
func TestLifeSteal(t *testing.T) {
	bite := types.MonsterAction{Name: "Bite", Type: "melee_attack", AttackBonus: 100, Hit: types.MonsterHit{Dice: "1d1", Type: "piercing",
		Special: &types.MonsterHitSpecial{Type: "life_steal", ExtraDice: "5d1", ExtraType: "necrotic", HealOnHit: true}}}
	cs := boardWith([]types.MonsterInstance{monster("vampire-spawn", 50, bite)})
	cs.Monsters[0].CurrentHP = 10
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 100, 100
	save := plainSave()
	hitUntil(t, cs, save, &cs.Monsters[0])
	st := cs.Party[0].CombatState
	if st.CurrentHP != 94 || st.MaxHP != 95 || cs.Monsters[0].CurrentHP != 15 {
		t.Errorf("after the bite: you %d/%d (want 94/95), it %d (want 15)", st.CurrentHP, st.MaxHP, cs.Monsters[0].CurrentHP)
	}
	if save.Limits == nil || save.Limits.Drained != 5 || save.MaxHP != 95 {
		t.Errorf("the save should carry the drain until a long rest: %+v, max %d", save.Limits, save.MaxHP)
	}
}

// A wight's touch: a failed save takes the damage off your maximum; drained
// to 0, you die.
func TestLifeDrainSave(t *testing.T) {
	touch := types.MonsterAction{Name: "Life Drain", Type: "melee_attack", AttackBonus: 100, Hit: types.MonsterHit{Dice: "4d1", Type: "necrotic",
		Special: &types.MonsterHitSpecial{Type: "save", Ability: "constitution", DC: 100, Effect: "max_hp_reduction"}}}
	cs := boardWith([]types.MonsterInstance{monster("wight", 50, touch)})
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 100, 100
	save := plainSave()
	hitUntil(t, cs, save, &cs.Monsters[0])
	if st := cs.Party[0].CombatState; st.MaxHP != 96 || save.Limits.Drained != 4 {
		t.Errorf("max %d (want 96), drained %d (want 4)", st.MaxHP, save.Limits.Drained)
	}
	// An easy save shrugs it off.
	cs.Monsters[0].Data.Actions[0].Hit.Special.DC = 1
	hitUntil(t, cs, save, &cs.Monsters[0])
	if save.Limits.Drained != 4 {
		t.Errorf("a made save still drained: %d", save.Limits.Drained)
	}
	// Drained to nothing: dead.
	cs.Monsters[0].Data.Actions[0].Hit.Special.DC = 100
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 3, 3
	hitUntil(t, cs, save, &cs.Monsters[0])
	if cs.Phase != "defeat" || cs.Party[0].CombatState.DeathSaveFailures != 3 {
		t.Errorf("drained to 0: phase %q, failures %d", cs.Phase, cs.Party[0].CombatState.DeathSaveFailures)
	}
}

// A merrow's harpoon drags you toward it on a failed save, stopping beside it.
func TestHarpoonPull(t *testing.T) {
	harpoon := types.MonsterAction{Name: "Harpoon", Type: "ranged_attack", AttackBonus: 100, Range: intp(6), Hit: types.MonsterHit{Dice: "1d1", Type: "piercing",
		Special: &types.MonsterHitSpecial{Type: "pull", Distance: 20, Ability: "strength", DC: 100}}}
	cs := boardWith([]types.MonsterInstance{monster("merrow", 50, harpoon)})
	cs.Monsters[0].Pos = types.Position{X: 7, Y: 3}
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 100, 100
	hitUntil(t, cs, plainSave(), &cs.Monsters[0])
	if p := cs.Party[0].Pos; p != (types.Position{X: 5, Y: 3}) {
		t.Errorf("pulled to %+v, want 20 ft closer, to (5,3)", p)
	}
	// Close in, it stops beside the merrow.
	cs.Party[0].Pos = types.Position{X: 5, Y: 3}
	hitUntil(t, cs, plainSave(), &cs.Monsters[0])
	if p := cs.Party[0].Pos; p != (types.Position{X: 6, Y: 3}) {
		t.Errorf("pulled to %+v, want beside it at (6,3)", p)
	}
}

func intp(n int) *int { return &n }

// A stirge attaches, drinks each turn instead of attacking, and lets go at 10.
func TestStirgeAttaches(t *testing.T) {
	drain := types.MonsterAction{Name: "Blood Drain", Type: "melee_attack", AttackBonus: 100, Hit: types.MonsterHit{Dice: "1d1", Mod: 3, Type: "piercing",
		Special: &types.MonsterHitSpecial{Type: "attach"}}}
	cs := boardWith([]types.MonsterInstance{monster("stirge", 2, drain)})
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 100, 100
	save := plainSave()
	hitUntil(t, cs, save, &cs.Monsters[0])
	m := &cs.Monsters[0]
	if !HasCondition(cs.Party[0].CombatState.Conditions, "attached") || !drinking(cs, m) {
		t.Fatalf("not attached: %+v", cs.Party[0].CombatState.Conditions)
	}
	if log := monsterAct(&monsterTurn{save: save}, cs, m, MonsterDecision{Action: "attack"}); len(log) != 1 {
		t.Errorf("an attached stirge should drink, not attack: %v", log)
	}
	hp := cs.Party[0].CombatState.CurrentHP
	holdTick(cs, save, m)
	holdTick(cs, save, m)
	if got := hp - cs.Party[0].CombatState.CurrentHP; got != 8 {
		t.Errorf("two turns attached drank %d, want 8", got)
	}
	holdTick(cs, save, m) // 12 drunk: it lets go
	if HasCondition(cs.Party[0].CombatState.Conditions, "attached") {
		t.Error("it should let go after drinking 10")
	}
}

// Undead Fortitude: a zombie stays up on 1 HP if it makes the save, never
// against radiant or a critical hit.
func TestUndeadFortitude(t *testing.T) {
	fort := types.MonsterSpecialAbility{Name: "Undead Fortitude", Mechanic: &types.MonsterMechanic{Type: "death_save_replacement",
		DCBase: -100, DCAddsDamage: true, BypassDamageTypes: []string{"radiant"}, BypassOnCrit: true}}
	z := monster("zombie", 22, types.MonsterAction{Name: "Slam", Type: "melee_attack"}, fort)
	noteHit(&z, "slashing", false)
	applyDamageToMonster(&z, 50)
	if !z.IsAlive || z.CurrentHP != 1 || len(monsterNote(&z)) != 1 {
		t.Fatalf("a made save leaves it on 1 HP: alive %v, HP %d", z.IsAlive, z.CurrentHP)
	}
	noteHit(&z, "radiant", false)
	applyDamageToMonster(&z, 50)
	if z.IsAlive {
		t.Error("radiant should put it down")
	}
	z.IsAlive, z.CurrentHP = true, 5
	noteHit(&z, "slashing", true)
	applyDamageToMonster(&z, 50)
	if z.IsAlive {
		t.Error("a critical hit should put it down")
	}
}

// Rampage: a gnoll that drops someone bites the next one.
func TestRampage(t *testing.T) {
	rage := types.MonsterSpecialAbility{Name: "Rampage", Mechanic: &types.MonsterMechanic{Type: "bonus_attack_on_kill", Attack: "Bite", MovementAllowed: true}}
	bite := types.MonsterAction{Name: "Bite", Type: "melee_attack", AttackBonus: 100, Hit: types.MonsterHit{Dice: "1d1", Type: "piercing"}}
	cs := boardWith([]types.MonsterInstance{monster("gnoll", 22, bite, rage)})
	cs.Party = append(cs.Party, types.PartyCombatant{Type: "player", ID: "npub_friend", Name: "Friend",
		Pos: types.Position{X: 3, Y: 3}, CombatState: types.PlayerCombatState{CurrentHP: 50, MaxHP: 50, SpellBuffs: []types.SpellBuff{noCrits}}})
	cs.Party[0].CombatState.CurrentHP, cs.Party[0].CombatState.MaxHP = 1, 10
	save := plainSave()
	var mt *monsterTurn
	for i := 0; i < 50 && cs.Party[0].Standing(); i++ {
		mt = &monsterTurn{save: save, acFor: func(*types.PartyCombatant, *types.SaveFile) int { return -50 }}
		monsterAttack(mt, cs, &cs.Monsters[0], &cs.Monsters[0].Data.Actions[0], &cs.Party[0])
	}
	if !mt.dropped {
		t.Fatal("dropping you should set off the rampage")
	}
	for i := 0; i < 50 && cs.Party[1].CombatState.CurrentHP == 50; i++ {
		mt.dropped = true
		mt.acFor = func(*types.PartyCombatant, *types.SaveFile) int { return -50 }
		rampage(mt, cs, &cs.Monsters[0])
	}
	if cs.Party[1].CombatState.CurrentHP != 49 {
		t.Errorf("the rampage bite should land on the friend: HP %d", cs.Party[1].CombatState.CurrentHP)
	}
}
