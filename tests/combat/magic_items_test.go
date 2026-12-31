package combat_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/combat"
	"pubkey-quest/cmd/server/game/condition"
	"pubkey-quest/cmd/server/game/effects"
	"pubkey-quest/cmd/server/game/magic"
	"pubkey-quest/cmd/server/game/status"
	"pubkey-quest/types"
)

// Magic items (docs/draft/magic-items.md) against the migrated game.db: run
// `go run ./cmd/codex --migrate` first.

// magicItems reads every item file tagged "magic".
func magicItems(t *testing.T) map[string]map[string]any {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join("game-data", "items", "*.json"))
	out := map[string]map[string]any{}
	for _, f := range files {
		var it map[string]any
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &it) != nil {
			continue
		}
		tags, _ := it["tags"].([]any)
		if slices.Contains(tags, any("magic")) {
			out[it["id"].(string)] = it
		}
	}
	return out
}

// geared is a save wearing these items, by gear slot, its worn effects synced.
func geared(race, class string, gear map[string]string) *types.SaveFile {
	s := fighterSave()
	s.Race, s.Class = race, class
	s.Stats = map[string]interface{}{"strength": 12, "dexterity": 14, "constitution": 12, "intelligence": 10, "wisdom": 14, "charisma": 10}
	slots := map[string]interface{}{}
	for _, name := range []string{"mainhand", "offhand", "chest", "legs", "head", "gloves", "boots", "neck", "ring1", "ring2", "bag"} {
		slots[name] = map[string]interface{}{"item": nil, "quantity": 0}
	}
	for slot, id := range gear {
		slots[slot] = map[string]interface{}{"item": id, "quantity": 1}
	}
	s.Inventory = map[string]interface{}{"general_slots": []interface{}{}, "gear_slots": slots}
	effects.SyncWorn(s)
	return s
}

// gearSlotFor is where an item goes on the body.
func gearSlotFor(slot string) string {
	switch slot {
	case "hands":
		return "mainhand"
	case "ring":
		return "ring1"
	}
	return slot
}

// Every magic item worn where it goes puts its effects on, and they come off
// with it.
func TestMagicItemsGrantTheirEffects(t *testing.T) {
	combatSetup(t)
	items := magicItems(t)
	if len(items) != 42 {
		t.Errorf("%d magic items, want the approved list's 42", len(items))
	}
	for id, it := range items {
		worn, _ := it["effects_when_worn"].([]any)
		if len(worn) == 0 {
			continue
		}
		slot := gearSlotFor(it["gear_slot"].(string))
		s := geared("Human", "Fighter", map[string]string{slot: id})
		for _, e := range worn {
			if !effects.HasActiveEffect(s, e.(string)) {
				t.Errorf("%s in %s: effect %s not on", id, slot, e)
			}
		}
		s.Inventory["gear_slots"].(map[string]interface{})[slot] = map[string]interface{}{"item": nil, "quantity": 0}
		effects.SyncWorn(s)
		if len(s.ActiveEffects) != 0 {
			t.Errorf("%s taken off, effects left: %+v", id, s.ActiveEffects)
		}
	}
}

// Gauntlets of Ogre Power and the Amulet of Health set a score, never lower one.
func TestSetAScore(t *testing.T) {
	combatSetup(t)
	s := geared("Human", "Fighter", map[string]string{"gloves": "gauntlets-of-ogre-power", "neck": "amulet-of-health"})
	if str, con := effects.Ability(s, "strength"), effects.Ability(s, "constitution"); str != 19 || con != 19 {
		t.Errorf("STR %d, CON %d with gauntlets and amulet, want 19 and 19", str, con)
	}
	s.Stats["strength"] = 20
	if str := effects.Ability(s, "strength"); str != 20 {
		t.Errorf("STR 20 with gauntlets became %d", str)
	}
}

// The Berserker Axe raises max HP, never current HP: taking it off clamps you,
// putting it back on doesn't heal.
func TestMaxHPFromGear(t *testing.T) {
	combatSetup(t)
	s := geared("Human", "Barbarian", nil)
	base := s.MaxHP
	s.HP = base
	gear := s.Inventory["gear_slots"].(map[string]interface{})
	gear["mainhand"] = map[string]interface{}{"item": "berserker-axe", "quantity": 1}
	gear["offhand"] = map[string]interface{}{"item": "berserker-axe", "quantity": 1}
	effects.SyncWorn(s)
	if s.MaxHP != base+15 || s.HP != base {
		t.Fatalf("axe on: HP %d/%d, want %d/%d", s.HP, s.MaxHP, base, base+15)
	}
	s.HP = s.MaxHP
	gear["mainhand"] = map[string]interface{}{"item": nil, "quantity": 0}
	gear["offhand"] = map[string]interface{}{"item": nil, "quantity": 0}
	effects.SyncWorn(s)
	if s.MaxHP != base || s.HP != base {
		t.Errorf("axe off: HP %d/%d, want %d/%d", s.HP, s.MaxHP, base, base)
	}
}

// Constitution from gear raises max HP like a real score: an Amulet of Health
// on CON 12 is +3 a level. Taking it off clamps HP, never below 1; a meal's,
// a poison's or rage's Constitution doesn't move the maximum.
func TestConstitutionFromGearRaisesMaxHP(t *testing.T) {
	combatSetup(t)
	s := geared("Human", "Fighter", nil)
	s.Experience = 1445000 // level 17
	effects.SyncWorn(s)
	base := s.MaxHP
	gear := s.Inventory["gear_slots"].(map[string]interface{})
	gear["neck"] = map[string]interface{}{"item": "amulet-of-health", "quantity": 1}
	effects.SyncWorn(s)
	if s.MaxHP-base != 3*17 {
		t.Fatalf("amulet on CON 12: max HP %d → %d, want +51 (+3 a level at 17)", base, s.MaxHP)
	}
	if s.HP > base {
		t.Errorf("putting it on healed: HP %d", s.HP)
	}
	s.HP = s.MaxHP
	gear["neck"] = map[string]interface{}{"item": nil, "quantity": 0}
	effects.SyncWorn(s)
	if s.MaxHP != base || s.HP != base {
		t.Errorf("amulet off: HP %d/%d, want %d/%d", s.HP, s.MaxHP, base, base)
	}
	s.HP = 1
	gear["neck"] = map[string]interface{}{"item": "amulet-of-health", "quantity": 1}
	effects.SyncWorn(s)
	gear["neck"] = map[string]interface{}{"item": nil, "quantity": 0}
	effects.SyncWorn(s)
	if s.HP != 1 {
		t.Errorf("on and off at 1 HP left %d", s.HP)
	}
	// Temporary Constitution doesn't move the maximum.
	if err := effects.ApplyEffect(s, "meal-hearty"); err != nil {
		t.Fatal(err)
	}
	effects.SyncWorn(s)
	if s.MaxHP != base {
		t.Errorf("a hearty meal moved max HP %d → %d", base, s.MaxHP)
	}
}

// Armor class: the counts-as-armor mark decides every "no armor" rule.
func TestArmorClassWithMagicItems(t *testing.T) {
	combatSetup(t)
	d := db.GetDB()
	cases := []struct {
		name, race, class string
		gear              map[string]string
		want              int
	}{
		{"nothing", "Human", "Fighter", nil, 12},
		{"bracers of defense, no armor", "Human", "Fighter", map[string]string{"gloves": "bracers-of-defense"}, 14},
		{"bracers of defense and a cloak (not armor)", "Human", "Fighter", map[string]string{"gloves": "bracers-of-defense", "chest": "cloak-of-elvenkind"}, 14},
		{"bracers of defense and a shield", "Human", "Fighter", map[string]string{"gloves": "bracers-of-defense", "offhand": "shield"}, 14},
		{"bracers of defense and leg armor", "Human", "Fighter", map[string]string{"gloves": "bracers-of-defense", "legs": "leather-leggings"}, 16},
		{"shield +1", "Human", "Fighter", map[string]string{"offhand": "shield-plus-1"}, 15},
		{"defender", "Human", "Fighter", map[string]string{"mainhand": "defender"}, 14},
		{"mithral chain shirt", "Human", "Fighter", map[string]string{"chest": "mithral-chain-shirt"}, 16},
		{"dragon scale mail and greaves", "Human", "Fighter", map[string]string{"chest": "dragon-scale-mail", "legs": "scalemail-greaves"}, 17},
		{"monk, bracers", "Human", "Monk", map[string]string{"gloves": "bracers-of-defense"}, 16},
		{"barbarian unarmored", "Human", "Barbarian", nil, 13},
		{"barbarian in greaves: armor, no unarmored defense", "Human", "Barbarian", map[string]string{"legs": "leather-leggings"}, 16},
		{"barbarian with a shield keeps it", "Human", "Barbarian", map[string]string{"offhand": "shield"}, 15},
	}
	for _, c := range cases {
		s := geared(c.race, c.class, c.gear)
		if got := combat.PlayerAC(d, s); got != c.want {
			t.Errorf("%s: AC %d, want %d", c.name, got, c.want)
		}
	}
}

// Stone of Good Luck: +1 to saves. Rings and boots of cold, and racial fire,
// keep the weather off.
func TestSavesAndResistance(t *testing.T) {
	combatSetup(t)
	if n := effects.SaveBonus(geared("Human", "Fighter", map[string]string{"neck": "stone-of-good-luck"})); n != 1 {
		t.Errorf("stone of good luck: save bonus %d, want 1", n)
	}
	if !effects.Resists(geared("Human", "Fighter", map[string]string{"ring1": "ring-of-warmth"}), "cold") {
		t.Error("a ring of warmth should resist cold")
	}
	if !effects.Resists(geared("Human", "Fighter", map[string]string{"boots": "boots-of-the-winterlands"}), "cold") {
		t.Error("boots of the winterlands should resist cold")
	}
	if !effects.Resists(geared("Tiefling", "Warlock", nil), "fire") || !effects.Resists(geared("Dwarf", "Fighter", nil), "poison") {
		t.Error("tieflings resist fire, dwarves poison")
	}
	if effects.Resists(geared("Human", "Fighter", nil), "fire") {
		t.Error("a bare human resists nothing")
	}
}

// A Wand of Fireballs has 3 charges a day: spent, it's empty until dawn.
func TestWandChargesComeBackAtDawn(t *testing.T) {
	combatSetup(t)
	condition.ResetChargeCache()
	slot := map[string]interface{}{"item": "wand-of-fireballs", "quantity": 1}
	if n := condition.ChargesLeftOn(slot, 5); n != 3 {
		t.Fatalf("a new wand has %d charges, want 3", n)
	}
	for want := 2; want >= 0; want-- {
		if left := condition.UseChargeOn(slot, 5); left != want {
			t.Fatalf("spent one: %d left, want %d", left, want)
		}
	}
	if left := condition.UseChargeOn(slot, 5); left != -1 {
		t.Errorf("an empty wand fired: %d", left)
	}
	if n := condition.ChargesLeftOn(slot, 6); n != 3 {
		t.Errorf("the next day: %d charges, want 3", n)
	}
	if left := condition.UseChargeOn(slot, 6); left != 2 {
		t.Errorf("the next day's first: %d left, want 2", left)
	}
}

// Drops: exact per-kill chances by rarity, apart from the loot table.
func TestMagicDropChances(t *testing.T) {
	combatSetup(t)
	d := magic.Config()
	if d == nil {
		t.Fatal("magic-drops.json isn't in the systems table: migrate")
	}
	cases := []struct {
		monster, item string
		want          float64
	}{
		{"chain-devil", "flame-tongue", 1.0 / 200},
		{"frost-giant", "frost-brand", 1.0 / 1000},
		{"frost-giant", "boots-of-the-winterlands", 1.0 / 50},
		{"oni", "bag-of-holding", 1.0 / 50},
		{"knight", "longsword-plus-1", 1.0 / 50 / 4},
		{"knight", "shield-plus-1", 1.0 / 50},
		{"assassin", "dagger-of-venom", 1.0 / 200},
		{"assassin", "boots-of-speed", 1.0 / 200},
		{"goblin", "flame-tongue", 0},
	}
	for _, c := range cases {
		if got := d.Chance(c.monster, c.item, magic.Rarity); got < c.want*0.999 || got > c.want*1.001 {
			t.Errorf("%s drops %s %.5f of kills, want %.5f", c.monster, c.item, got, c.want)
		}
	}
	// No mythic item ever drops.
	for _, e := range d.Entries {
		for _, id := range e.Items {
			if magic.Rarity(id) == "mythic" {
				t.Errorf("mythic %s drops from %v", id, e.Monsters)
			}
		}
	}
}

// An effect that works only through its combat buff (a whetstone's honed edge,
// basic poison) is on once applied, and lasts its timer. It used to leave
// nothing on the save, so the coating never reached the fight.
func TestBuffOnlyEffectsStick(t *testing.T) {
	combatSetup(t)
	s := fighterSave()
	for _, id := range []string{"honed-edge", "poisoned-blade"} {
		if err := effects.ApplyEffect(s, id); err != nil {
			t.Fatal(err)
		}
		if !effects.HasActiveEffect(s, id) {
			t.Errorf("%s applied but not on", id)
		}
	}
	effects.TickEffects(s, 10, false)
	if !effects.HasActiveEffect(s, "honed-edge") {
		t.Error("honed edge gone after 10 minutes of its 240")
	}
}

// Life drain lasts until a long rest: Hydrate (every load) keeps the maximum
// down, 6 hours of sleep gives it back, a shorter nap doesn't.
func TestDrainLastsUntilALongRest(t *testing.T) {
	combatSetup(t)
	s := geared("Human", "Fighter", nil)
	base := s.MaxHP
	s.Limits = &types.Limits{Drained: 5}
	effects.SyncWorn(s) // re-derives the maxima, as a load does
	if s.MaxHP != base-5 {
		t.Fatalf("drained 5: max %d, want %d", s.MaxHP, base-5)
	}
	status.EndDrain(s, 180)
	if s.MaxHP != base-5 {
		t.Errorf("a 3-hour nap gave the drain back: max %d", s.MaxHP)
	}
	status.EndDrain(s, status.LongRestMinutes)
	effects.SyncWorn(s)
	if s.MaxHP != base || s.Limits.Drained != 0 {
		t.Errorf("after a long rest: max %d (want %d), drained %d", s.MaxHP, base, s.Limits.Drained)
	}
}
