package combat

import (
	"testing"

	"pubkey-quest/types"
)

// Magic items' combat rules (docs/draft/magic-items.md): bonuses limited to a
// kind of weapon, damage against a creature type, a critical hit's extra, a
// chance on hit, and crits against you becoming hits.

func longsword1() map[string]interface{} {
	return map[string]interface{}{"id": "longsword-plus-1", "base": "longsword", "tags": []interface{}{"weapon", "martial-melee"}}
}

func longbow1() map[string]interface{} {
	return map[string]interface{}{"id": "longbow-plus-1", "base": "longbow", "tags": []interface{}{"weapon", "martial-ranged"}}
}

func TestWeaponKinds(t *testing.T) {
	kinds := types.WeaponKinds(longbow1(), true)
	for _, want := range []string{"longbow-plus-1", "longbow", "bow", "ranged", "martial-ranged"} {
		if !types.KindMatches([]string{want}, kinds) {
			t.Errorf("a longbow +1 shot should be %q: %v", want, kinds)
		}
	}
	if types.KindMatches([]string{"axe", "melee"}, kinds) {
		t.Errorf("a bow shot isn't an axe or melee: %v", kinds)
	}
	if !types.KindMatches(nil, kinds) {
		t.Error("an unlimited buff covers every weapon")
	}
	if !types.KindMatches([]string{"unarmed"}, types.WeaponKinds(nil, false)) {
		t.Error("an empty hand is unarmed")
	}
}

// A +1 sword's bonus rides only that sword; a ranger's bracers only bows.
func TestBonusLimitedToAWeapon(t *testing.T) {
	st := &types.PlayerCombatState{SpellBuffs: []types.SpellBuff{
		{Name: "Longsword +1", AttackBonus: 1, HitBonus: 1, WeaponKinds: []string{"longsword-plus-1"}},
		{Name: "Bracers of Archery", HitBonus: 2, WeaponKinds: []string{"bow"}},
	}}
	sword := types.WeaponKinds(longsword1(), false)
	dagger := types.WeaponKinds(map[string]interface{}{"id": "dagger"}, false)
	if b, _, _ := buffAttackRoll(st, true, sword); b != 1 {
		t.Errorf("sword attack bonus %d, want 1", b)
	}
	if b, _, _ := buffAttackRoll(st, true, dagger); b != 0 {
		t.Errorf("dagger attack bonus %d, want 0", b)
	}
	if b, _, _ := buffAttackRoll(st, false, nil); b != 0 {
		t.Errorf("spell attack bonus %d, want 0 (no attack_spells)", b)
	}

	cs := boardWith(goblins(1))
	me := &cs.Party[0]
	me.CombatState = *st
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[0], true, false, false, "slashing", sword); extra != 1 {
		t.Errorf("sword hit extra %d, want 1", extra)
	}
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[0], false, false, false, "piercing", types.WeaponKinds(longbow1(), true)); extra != 2 {
		t.Errorf("bow hit extra %d, want 2 (bracers only)", extra)
	}
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[0], false, true, false, "fire", nil); extra != 0 {
		t.Errorf("spell hit extra %d, want 0", extra)
	}
}

// Holy Avenger: the flat +2 on every hit, its 2d10 radiant only on the unholy.
func TestDiceAgainstACreatureType(t *testing.T) {
	ms := goblins(2)
	ms[1].InstanceID, ms[1].Data.Type = "ghoul", "Undead"
	cs := boardWith(ms)
	me := &cs.Party[0]
	me.CombatState.SpellBuffs = []types.SpellBuff{{Name: "Holy Avenger", HitBonus: 2, HitDice: "1d1", HitType: "radiant", HitVs: []string{"undead", "fiend"}}}
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[0], true, false, false, "slashing", nil); extra != 2 {
		t.Errorf("on a goblin: extra %d, want the flat 2", extra)
	}
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[1], true, false, false, "slashing", nil); extra != 3 {
		t.Errorf("on an undead: extra %d, want 1d1+2 = 3", extra)
	}
}

// Sword of Life Stealing: only a critical hit drinks, and it heals as much.
func TestCriticalHitHeals(t *testing.T) {
	cs := boardWith(goblins(1))
	cs.Monsters[0].CurrentHP, cs.Monsters[0].MaxHP = 30, 30
	me := &cs.Party[0]
	me.CombatState.CurrentHP = 5
	me.CombatState.SpellBuffs = []types.SpellBuff{{Name: "Sword of Life Stealing", CritDice: "3d1", CritType: "necrotic", CritHeal: true}}
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[0], true, false, false, "slashing", nil); extra != 0 || me.CombatState.CurrentHP != 5 {
		t.Errorf("a normal hit: extra %d, HP %d", extra, me.CombatState.CurrentHP)
	}
	if extra, _ := buffHitDamage(cs, me, &cs.Monsters[0], true, false, true, "slashing", nil); extra != 3 || me.CombatState.CurrentHP != 8 {
		t.Errorf("a critical: extra %d (want 3), HP %d (want 8)", extra, me.CombatState.CurrentHP)
	}
}

// Dagger of Venom: about half its hits poison; a new poisoning restarts the
// three turns, never stacks; a poison-proof foe shrugs it off.
func TestChanceOnHitPoisons(t *testing.T) {
	venom := types.SpellBuff{Name: "Dagger of Venom", HitCondition: &types.SpellCondition{
		Condition: "envenomed", Rounds: 3, DamageDice: "1d6", DamageType: "poison", Chance: 50}}
	landed := 0
	const tries = 4000
	for i := 0; i < tries; i++ {
		cs := boardWith(goblins(1))
		cs.Party[0].CombatState.SpellBuffs = []types.SpellBuff{venom}
		buffHitDamage(cs, &cs.Party[0], &cs.Monsters[0], true, false, false, "piercing", nil)
		if HasCondition(cs.Monsters[0].Conditions, "envenomed") {
			landed++
		}
	}
	if landed < tries*45/100 || landed > tries*55/100 {
		t.Errorf("venom landed %d of %d hits, want about half", landed, tries)
	}

	always := venom
	c := *venom.HitCondition
	c.Chance = 100
	always.HitCondition = &c
	cs := boardWith(goblins(1))
	me := &cs.Party[0]
	me.CombatState.SpellBuffs = []types.SpellBuff{always}
	m := &cs.Monsters[0]
	buffHitDamage(cs, me, m, true, false, false, "piercing", nil)
	m.Conditions[0].DurationRounds = 1 // two turns gone
	buffHitDamage(cs, me, m, true, false, false, "piercing", nil)
	if len(m.Conditions) != 1 || m.Conditions[0].DurationRounds != 3 {
		t.Errorf("a second poisoning should restart, not stack: %+v", m.Conditions)
	}

	cs = boardWith(goblins(1))
	cs.Party[0].CombatState.SpellBuffs = []types.SpellBuff{always}
	cs.Monsters[0].Data.DamageImmunities = []string{"poison"}
	buffHitDamage(cs, &cs.Party[0], &cs.Monsters[0], true, false, false, "piercing", nil)
	if len(cs.Monsters[0].Conditions) != 0 {
		t.Errorf("a poison-proof foe took the venom: %+v", cs.Monsters[0].Conditions)
	}
}

// Adamantine: a critical against you lands as a normal hit.
func TestNoCrits(t *testing.T) {
	st := &types.PlayerCombatState{SpellBuffs: []types.SpellBuff{{Name: "Adamantine Breastplate", NoCrits: true}}}
	r := AttackResult{IsHit: true, IsCrit: true}
	if log := blunted(st, &r); r.IsCrit || !r.IsHit || len(log) != 1 {
		t.Errorf("crit not blunted: %+v %v", r, log)
	}
	plain := &types.PlayerCombatState{}
	r = AttackResult{IsHit: true, IsCrit: true}
	if blunted(plain, &r); !r.IsCrit {
		t.Error("without adamantine a crit stays a crit")
	}
}

// Dragonborn and Tieflings take half fire, Dwarves half poison.
func TestRacialResistance(t *testing.T) {
	for race, dtype := range map[string]string{"Dragonborn": "fire", "Tiefling": "fire", "Dwarf": "poison"} {
		st := &types.PlayerCombatState{SpellBuffs: raceBuffs(&types.SaveFile{Race: race})}
		if got, _ := resistDamage(st, dtype, 10); got != 5 {
			t.Errorf("%s takes %d of 10 %s, want 5", race, got, dtype)
		}
		if got, _ := resistDamage(st, "cold", 10); got != 10 {
			t.Errorf("%s resists cold too: %d", race, got)
		}
	}
	if b := raceBuffs(&types.SaveFile{Race: "Human"}); len(b) != 0 {
		t.Errorf("humans resist nothing: %+v", b)
	}
}

// Two of the same magic weapon don't double its power (wornBuffs' extra dice
// are for jewellery).
func TestDamageOnlyKeepsTheCreatureLimit(t *testing.T) {
	b := damageOnly(types.SpellBuff{HitDice: "2d6", HitVs: []string{"undead"}})
	if len(b.HitVs) != 1 {
		t.Errorf("a second piece's dice lost their creature limit: %+v", b)
	}
}
