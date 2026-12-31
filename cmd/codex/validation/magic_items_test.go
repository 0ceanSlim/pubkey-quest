package validation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every worn item says whether it counts as armor, and only armor slots may.
func TestCountsAsArmorMark(t *testing.T) {
	items := map[string]map[string]any{"shield": {"id": "shield"}}
	cases := []struct {
		item map[string]any
		want string // "" = fine
	}{
		{map[string]any{"gear_slot": "boots"}, "needs \"counts_as_armor\""},
		{map[string]any{"gear_slot": "boots", "counts_as_armor": false}, ""},
		{map[string]any{"gear_slot": "boots", "counts_as_armor": true}, "never counts as armor"},
		{map[string]any{"gear_slot": "head", "counts_as_armor": true}, ""},
		{map[string]any{"gear_slot": "offhand", "counts_as_armor": true}, "only a shield"},
		{map[string]any{"gear_slot": "offhand", "counts_as_armor": true, "tags": []any{"shield"}}, ""},
		{map[string]any{"gear_slot": "hands", "counts_as_armor": false}, "only for worn items"},
		{map[string]any{"gear_slot": "ring", "counts_as_armor": false, "tags": []any{"magic"}, "rarity": "uncommon", "value": float64(9000), "notes": []any{"x"}}, "low trader value"},
		{map[string]any{"gear_slot": "hands", "casts": "no-such-spell"}, "no such spell"},
		{map[string]any{"gear_slot": "offhand", "counts_as_armor": true, "tags": []any{"shield"}, "base": "nothing"}, "isn't an item"},
	}
	for i, c := range cases {
		got := strings.Join(MagicItemProblems(c.item, items), "; ")
		if (c.want == "") != (got == "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Errorf("case %d: problems %q, want %q", i, got, c.want)
		}
	}
}

// The new monster riders and traits are checked, not warned about.
func TestMonsterRidersValidate(t *testing.T) {
	attack := func(special map[string]any) map[string]any {
		return map[string]any{"actions": []any{map[string]any{"name": "Bite", "type": "melee_attack", "attack_bonus": float64(4),
			"hit": map[string]any{"dice": "1d6", "type": "piercing", "special": special}}}}
	}
	cases := []struct {
		special map[string]any
		want    string // "" = fine
	}{
		{map[string]any{"type": "pull", "distance": float64(20), "ability": "strength", "dc": float64(14)}, ""},
		{map[string]any{"type": "pull", "distance": float64(20)}, "a pull needs"},
		{map[string]any{"type": "half_hp_damage", "below_half_dice": "1d6"}, ""},
		{map[string]any{"type": "half_hp_damage"}, "below_half_dice"},
		{map[string]any{"type": "life_steal", "extra_dice": "2d6", "extra_type": "necrotic"}, ""},
		{map[string]any{"type": "life_steal"}, "extra_dice"},
		{map[string]any{"type": "save", "ability": "constitution", "dc": float64(13), "effect": "max_hp_reduction"}, ""},
		{map[string]any{"type": "save", "effect": "max_hp_reduction"}, "life drain needs"},
		{map[string]any{"type": "attach"}, ""},
		{map[string]any{"type": "lycanthropy_curse"}, "isn't run"},
	}
	for i, c := range cases {
		var msgs []string
		for _, is := range validateMonsterMechanics(attack(c.special), "m.json") {
			msgs = append(msgs, is.Message)
		}
		got := strings.Join(msgs, "; ")
		if (c.want == "") != (got == "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
	rampage := map[string]any{"actions": []any{map[string]any{"name": "Bite", "type": "melee_attack", "attack_bonus": float64(4), "hit": map[string]any{"dice": "1d6", "type": "piercing"}}},
		"special_abilities": []any{map[string]any{"name": "Rampage", "description": "x", "type": "passive", "mechanic": map[string]any{"type": "bonus_attack_on_kill", "attack": "Claw"}}}}
	if issues := validateMonsterMechanics(rampage, "m.json"); len(issues) != 1 || !strings.Contains(issues[0].Message, "rampage names") {
		t.Errorf("a rampage naming a missing attack: %+v", issues)
	}
}

// A consumable used through throw/scatter/heal/a scroll no longer warns; one
// with nothing to use it does. A quest-only monster (empty environment, named
// by a place) doesn't warn either.
func TestStaleWarningsGone(t *testing.T) {
	chdirRoot(t)
	warns := func(issues []Issue, part string) bool {
		for _, is := range issues {
			if is.Type == "warning" && strings.Contains(is.Message, part) {
				return true
			}
		}
		return false
	}
	for _, f := range []string{"acid", "caltrops", "healers-kit", "scroll-of-fire-bolt"} {
		if warns(validateItemFile(filepath.Join("game-data", "items", f+".json"), nil), "consumable") {
			t.Errorf("%s still warns as a consumable with no use", f)
		}
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "mystery.json")
	os.WriteFile(bad, []byte(`{"id":"mystery","name":"Mystery","type":"Adventuring Gear","tags":["consumable"],"value":1,"weight":1,"rarity":"common","stack":1,"image":"/res/img/items/acid.png","description":"x"}`), 0o644)
	if !warns(validateItemFile(bad, nil), "consumable") {
		t.Error("a consumable with no use should warn")
	}
	if !placedMonsters()["wraith"] || !placedMonsters()["rat-king-boss"] || placedMonsters()["no-such-monster"] {
		t.Error("placedMonsters should know the catacombs' wraith and the Rat King")
	}
}

// chdirRoot moves to the repository root (where game-data is) for the test.
func chdirRoot(t *testing.T) {
	t.Helper()
	wd, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(wd) })
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			os.Chdir(dir)
			return
		}
		if filepath.Dir(dir) == dir {
			t.Fatal("no go.mod above the test")
		}
	}
}
