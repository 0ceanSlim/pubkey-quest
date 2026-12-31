package combat_test

// Every spell a player can learn does something when cast (GitHub issue #13):
// each one is cast the real way (known, prepared, mana, components at hand) in
// a fight, and out of one if it has an out-of-combat use, and the test fails
// if the cast changes nothing: no damage, healing, condition, buff, effect,
// item, cure, push or concentration. Each spell's scroll, where it has one,
// is read in a fight the same way.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	gamedata "pubkey-quest/cmd/server/api/data"
	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/combat"
	"pubkey-quest/cmd/server/game/spells"
	"pubkey-quest/types"
)

// walkSpellIDs lists every spell file's id.
func walkSpellIDs(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("game-data", "magic", "spells", "*.json"))
	if err != nil || len(files) == 0 {
		wd, _ := os.Getwd()
		t.Fatalf("no spell files from %s: %v", wd, err)
	}
	var ids []string
	for _, f := range files {
		ids = append(ids, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	sort.Strings(ids)
	return ids
}

// casterFor builds a level-20 caster of one of the spell's classes who knows
// it, has it prepared, full mana and 40 of each component in a general slot.
func casterFor(t *testing.T, spell map[string]interface{}, id string, adv []types.AdvancementEntry) *types.SaveFile {
	t.Helper()
	class := "Wizard"
	if cl, _ := spell["classes"].([]interface{}); len(cl) > 0 {
		if c, _ := cl[0].(string); c != "" {
			class = strings.ToUpper(c[:1]) + c[1:]
		}
	}
	s := fighterSave()
	s.Class = class
	s.Experience = levelXP(20, adv)
	s.Stats = map[string]interface{}{"strength": 16, "dexterity": 16, "constitution": 16, "intelligence": 16, "wisdom": 16, "charisma": 16}
	s.HP, s.MaxHP = 50, 100
	s.Mana, s.MaxMana = 999, 999
	s.KnownSpells = []string{id}
	slot := "cantrips"
	if l := intOf(spell["level"]); l > 0 {
		slot = fmt.Sprintf("level_%d", l)
	}
	s.SpellSlots = map[string]interface{}{slot: []interface{}{map[string]interface{}{"slot": float64(0), "spell": id, "quantity": float64(1)}}}
	general := []interface{}{}
	if mc, ok := spell["material_component"].(map[string]interface{}); ok {
		req, _ := mc["required"].([]interface{})
		for _, r := range req {
			if rm, ok := r.(map[string]interface{}); ok {
				if c, _ := rm["component"].(string); c != "" {
					general = append(general, map[string]interface{}{"slot": float64(len(general)), "item": c, "quantity": 40})
				}
			}
		}
	}
	for len(general) < 8 {
		general = append(general, map[string]interface{}{"slot": float64(len(general)), "item": nil, "quantity": 0})
	}
	gear := map[string]interface{}{}
	for _, name := range []string{"mainhand", "offhand", "chest", "legs", "head", "gloves", "boots", "neck", "ring1", "ring2", "bag"} {
		gear[name] = map[string]interface{}{"item": nil, "quantity": 0}
	}
	s.Inventory = map[string]interface{}{"general_slots": general, "gear_slots": gear}
	return s
}

// dummy is a feeble, tough target: it fails most saves and is easy to hit.
// It is of the kind the spell works on (a beast for animal friendship).
func dummy(spell map[string]interface{}) types.MonsterInstance {
	kind := "humanoid"
	if c, _ := spell["applies_condition"].(map[string]interface{}); c != nil {
		if list, _ := c["creature_types"].([]interface{}); len(list) > 0 {
			kind, _ = list[0].(string)
		}
	}
	d := types.MonsterData{ID: "dummy", Name: "Dummy", Type: kind, HitPoints: 1000, ArmorClass: 1, Speed: types.MonsterSpeed{Walk: 30},
		Stats: types.MonsterStats{Strength: 1, Dexterity: 1, Constitution: 1, Intelligence: 1, Wisdom: 1, Charisma: 1},
		Actions: []types.MonsterAction{{Name: "Slap", Type: "melee_attack", AttackBonus: 0, Hit: types.MonsterHit{Dice: "1d1", Type: "bludgeoning"}}}}
	return types.MonsterInstance{TemplateID: "dummy", InstanceID: "dummy", Name: "Dummy", IsAlive: true, CurrentHP: 1000, MaxHP: 1000, ArmorClass: 1, Data: d, Pos: types.Position{X: 3, Y: 4}}
}

// walkBoard: you at (2,4), a hurt ally behind you at (1,4), the dummy beside you.
func walkBoard(spell map[string]interface{}) *types.CombatSession {
	var cures []types.CombatCondition
	if list, _ := spell["cures"].([]interface{}); len(list) > 0 {
		for _, c := range list {
			if s, _ := c.(string); s != "" {
				cures = append(cures, types.CombatCondition{Name: s, DurationRounds: 5})
			}
		}
	}
	return &types.CombatSession{
		Phase: "active", GridWidth: 12, GridHeight: 9,
		Party: []types.PartyCombatant{
			{Type: "player", ID: "npub_me", Name: "You", Pos: types.Position{X: 2, Y: 4},
				CombatState: types.PlayerCombatState{CurrentHP: 50, MaxHP: 100}},
			{Type: "player", ID: "npub_ally", Name: "Ally", Pos: types.Position{X: 1, Y: 4},
				CombatState: types.PlayerCombatState{CurrentHP: 50, MaxHP: 100, Conditions: append([]types.CombatCondition(nil), cures...)}},
		},
		Monsters: []types.MonsterInstance{dummy(spell)},
	}
}

// fingerprint is everything a cast could change, minus its costs.
func fingerprint(cs *types.CombatSession, save *types.SaveFile) string {
	type member struct {
		HP, MaxHP, Temp int
		Pos             types.Position
		Conds           []types.CombatCondition
		Buffs           []types.SpellBuff
		Conc            *types.ConcentrationState
	}
	var party []member
	for _, p := range cs.Party {
		party = append(party, member{p.CombatState.CurrentHP, p.CombatState.MaxHP, p.CombatState.TempHP, p.Pos, p.CombatState.Conditions, p.CombatState.SpellBuffs, p.Concentration})
	}
	var mons []interface{}
	for _, m := range cs.Monsters {
		mons = append(mons, []interface{}{m.CurrentHP, m.IsAlive, m.Pos, m.Conditions})
	}
	b, _ := json.Marshal([]interface{}{party, mons, save.ActiveEffects, gainedItems(save), save.HP})
	return string(b)
}

// gainedItems counts the non-component items in the general slots.
func gainedItems(save *types.SaveFile) map[string]int {
	out := map[string]int{}
	gen, _ := save.Inventory["general_slots"].([]interface{})
	for _, raw := range gen {
		if s, ok := raw.(map[string]interface{}); ok {
			if id, _ := s["item"].(string); id != "" && intOf(s["quantity"]) != 40 && intOf(s["quantity"]) < 39 {
				out[id] += intOf(s["quantity"])
			}
		}
	}
	return out
}

func TestEveryVisibleSpellDoesSomething(t *testing.T) {
	combatSetup(t)
	database := db.GetDB()
	adv, err := character.LoadAdvancement(database)
	if err != nil {
		t.Fatal(err)
	}
	var ally *types.SaveFile
	combat.MemberSave = func(p *types.PartyCombatant) *types.SaveFile {
		if p.ID == "npub_ally" {
			return ally
		}
		return nil
	}
	defer func() { combat.MemberSave = nil }()

	checked := 0
	for _, id := range walkSpellIDs(t) {
		spell, err := gamedata.LoadSpellByID(database, id)
		if err != nil {
			t.Errorf("%s: not in the database: %v", id, err)
			continue
		}
		checked++
		if spells.IsReaction(spell) {
			// Reactions fire on their own (spellbuffs.go): the trigger must be one the engine runs.
			if tr, _ := spell["reaction_trigger"].(string); tr != "hit" && tr != "damaged" {
				t.Errorf("%s: reaction trigger %q isn't run", id, tr)
			}
			continue
		}
		cost := intOf(spell["mana_cost"])
		did, why := false, ""
		for try := 0; try < 12 && !did; try++ {
			save := casterFor(t, spell, id, adv)
			ally = casterFor(t, spell, id, adv)
			cs := walkBoard(spell)
			aim := walkAim(database, spell, id)
			before := fingerprint(cs, save)
			_, err := combat.ProcessPlayerCast(database, cs, save, id, aim, adv)
			if err != nil {
				why = err.Error()
				break
			}
			if spent := 999 - save.Mana; spent != cost {
				t.Errorf("%s: spent %d mana, costs %d", id, spent, cost)
			}
			did = fingerprint(cs, save) != before
		}
		if !did {
			t.Errorf("%s: casting it in a fight changes nothing %s", id, why)
		}

		// Its scroll, read in a fight, does it too (no mana, no components).
		scroll := "scroll-of-" + id
		if _, err := gamedata.LoadItemByID(database, scroll); err == nil {
			did, why = false, ""
			for try := 0; try < 12 && !did; try++ {
				save := casterFor(t, spell, id, adv)
				ally = casterFor(t, spell, id, adv)
				save.KnownSpells, save.SpellSlots = nil, nil
				gen := save.Inventory["general_slots"].([]interface{})
				gen[len(gen)-1] = map[string]interface{}{"slot": float64(len(gen) - 1), "item": scroll, "quantity": 1}
				cs := walkBoard(spell)
				aim := walkAim(database, spell, id)
				before := fingerprint(cs, save)
				if _, err := combat.ProcessPlayerUseItem(database, cs, save, scroll, aim); err != nil {
					why = err.Error()
					break
				}
				did = fingerprint(cs, save) != before
			}
			if !did {
				t.Errorf("%s: reading it in a fight changes nothing %s", scroll, why)
			}
		}

		// Out of a fight, a spell with an out-of-combat use must do it.
		if spells.HasOutOfCombatUse(spell) {
			save := casterFor(t, spell, id, adv)
			if list, _ := spell["cures"].([]interface{}); len(list) > 0 {
				save.ActiveEffects = append(save.ActiveEffects, types.ActiveEffect{EffectID: "poison"})
			}
			before := fingerprint(walkBoard(spell), save)
			res, err := spells.Cast(database, spells.Deps{RollD20: combat.RollD20, RollDice: combat.RollDice, ResolveMonsterDamage: combat.ResolveDamageToMonster}, save, id, 20, nil)
			if err != nil {
				t.Errorf("%s: out of a fight: %v", id, err)
				continue
			}
			if res.Heal == 0 && fingerprint(walkBoard(spell), save) == before {
				t.Errorf("%s: out of a fight it changes nothing", id)
			}
		}
	}
	if checked < 50 {
		t.Fatalf("walked only %d spells", checked)
	}
	t.Logf("walked %d visible spells", checked)
}

// walkAim is who a spell is cast at: the dummy for a hostile spell, the ally
// for a cure or an ally buff, else yourself.
func walkAim(database *sql.DB, spell map[string]interface{}, id string) string {
	b, _ := spell["combat_buff"].(map[string]interface{})
	switch {
	case spells.TargetsEnemy(database, id) || spell["applies_condition"] != nil || (b != nil && b["target"] == "enemy"):
		return "dummy"
	case b != nil && b["target"] == "ally":
		return "npub_ally"
	}
	if list, _ := spell["cures"].([]interface{}); len(list) > 0 {
		return "npub_ally" // the ally carries what it cures
	}
	return "npub_me"
}

// Thorn whip drags its target toward you; spiritual weapon keeps striking at
// the start of the target's turns; a healing scroll read on an ally heals the
// ally, not you.
func TestSpellPromisesKept(t *testing.T) {
	combatSetup(t)
	database := db.GetDB()
	adv, _ := character.LoadAdvancement(database)
	var ally *types.SaveFile
	combat.MemberSave = func(p *types.PartyCombatant) *types.SaveFile {
		if p.ID == "npub_ally" {
			return ally
		}
		return nil
	}
	defer func() { combat.MemberSave = nil }()
	load := func(id string) map[string]interface{} {
		s, err := gamedata.LoadSpellByID(database, id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	whip := load("thorn-whip")
	pulled := false
	for i := 0; i < 20 && !pulled; i++ {
		save, cs := casterFor(t, whip, "thorn-whip", adv), walkBoard(whip)
		cs.Monsters[0].Pos = types.Position{X: 4, Y: 4}
		if _, err := combat.ProcessPlayerCast(database, cs, save, "thorn-whip", "dummy", adv); err != nil {
			t.Fatal(err)
		}
		pulled = cs.Monsters[0].Pos == types.Position{X: 3, Y: 4}
	}
	if !pulled {
		t.Error("thorn whip should drag the dummy beside you")
	}

	sw := load("spiritual-weapon")
	for i := 0; i < 20; i++ {
		save, cs := casterFor(t, sw, "spiritual-weapon", adv), walkBoard(sw)
		if _, err := combat.ProcessPlayerCast(database, cs, save, "spiritual-weapon", "dummy", adv); err != nil {
			t.Fatal(err)
		}
		landed := false
		for _, c := range cs.Monsters[0].Conditions {
			if c.Name == "spectral" {
				landed = true
				if c.DamageDice != "1d8+3" || c.DurationRounds != 10 {
					t.Errorf("the spectral weapon should strike for 1d8+3 each turn for 10 rounds: %+v", c)
				}
			}
		}
		if landed {
			break
		}
	}

	cure := load("cure-wounds")
	save, cs := casterFor(t, cure, "cure-wounds", adv), walkBoard(cure)
	ally = casterFor(t, cure, "cure-wounds", adv)
	save.KnownSpells, save.SpellSlots = nil, nil
	gen := save.Inventory["general_slots"].([]interface{})
	gen[0] = map[string]interface{}{"slot": float64(0), "item": "scroll-of-cure-wounds", "quantity": 1}
	if _, err := combat.ProcessPlayerUseItem(database, cs, save, "scroll-of-cure-wounds", "npub_ally"); err != nil {
		t.Fatal(err)
	}
	if cs.Party[1].CombatState.CurrentHP <= 50 || cs.Party[0].CombatState.CurrentHP != 50 {
		t.Errorf("the scroll should heal the ally: you %d, ally %d", cs.Party[0].CombatState.CurrentHP, cs.Party[1].CombatState.CurrentHP)
	}
}
