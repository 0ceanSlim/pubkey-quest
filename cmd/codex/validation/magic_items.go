package validation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"pubkey-quest/types"
)

// Magic items (docs/draft/magic-items.md): the "counts as armor" mark on every
// wearable, the keys magic items use ("base", "casts", "counts_as"), the
// combat buffs on worn effects, and magic-drops.json.

const magicDropsFile = "game-data/systems/magic-drops.json"

// wearableSlots are the gear slots whose items carry the counts_as_armor mark.
var wearableSlots = map[string]bool{
	"chest": true, "legs": true, "head": true, "boots": true, "gloves": true,
	"neck": true, "ring": true, "bag": true, "offhand": true,
}

// armorSlots are the slots where a piece may count as armour: body and leg
// armour, helms and shields. Boots, gloves, rings, neck pieces and bags never do.
var armorSlots = map[string]bool{"chest": true, "legs": true, "head": true, "offhand": true}

// magicValueCap is the most a magic item may be worth over its mundane base,
// by rarity: a trader pays up to 0.95× value, and a magic item mustn't become a
// new way to get rich.
var magicValueCap = map[string]int{"uncommon": 3000, "rare": 8000, "legendary": 15000, "mythic": 20000}

// ValidateMagicItems checks the item files' magic-item keys and magic-drops.json.
func ValidateMagicItems() ([]Issue, error) {
	var issues []Issue
	files, err := filepath.Glob(filepath.Join("game-data", "items", "*.json"))
	if err != nil {
		return nil, err
	}
	items := map[string]map[string]any{}
	for _, f := range files {
		var it map[string]any
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &it) == nil {
			if id, _ := it["id"].(string); id != "" {
				items[id] = it
			}
		}
	}
	for id, it := range items {
		for _, p := range MagicItemProblems(it, items) {
			issues = append(issues, Issue{Type: "error", Category: "items", File: id + ".json", Message: p})
		}
	}
	more, err := validateMagicDrops(items)
	if err != nil {
		return nil, err
	}
	return append(issues, more...), nil
}

// MagicItemProblems is what's wrong with one item's magic-item keys.
func MagicItemProblems(it map[string]any, items map[string]map[string]any) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	slot, _ := it["gear_slot"].(string)
	mark, has := it["counts_as_armor"]
	switch {
	case wearableSlots[slot] && !has:
		bad("a worn item (gear_slot %q) needs \"counts_as_armor\": true or false", slot)
	case !wearableSlots[slot] && has:
		bad("counts_as_armor is only for worn items (gear_slot %q)", slot)
	case has:
		b, ok := mark.(bool)
		if !ok {
			bad("counts_as_armor must be true or false")
		} else if b && !armorSlots[slot] {
			bad("a %s piece never counts as armor", slot)
		} else if b && slot == "offhand" && !hasTagValue(it, "shield") {
			bad("only a shield counts as armor in the off hand")
		}
	}
	if base, _ := it["base"].(string); base != "" {
		b, ok := items[base]
		if !ok {
			bad("base %q isn't an item", base)
		} else if rarity, _ := it["rarity"].(string); hasTagValue(it, "magic") {
			if limit, ok := magicValueCap[rarity]; ok {
				v, _ := it["value"].(float64)
				bv, _ := b["value"].(float64)
				if int(v-bv) > limit {
					bad("worth %d over its base %s: a %s magic item may be worth at most %d more (low trader value)", int(v-bv), base, rarity, limit)
				}
			}
		}
	} else if rarity, _ := it["rarity"].(string); hasTagValue(it, "magic") {
		if limit, ok := magicValueCap[rarity]; ok {
			if v, _ := it["value"].(float64); int(v) > limit {
				bad("worth %d: a %s magic item may be worth at most %d (low trader value)", int(v), rarity, limit)
			}
		}
	}
	if hasTagValue(it, "magic") {
		if notes, _ := it["notes"].([]any); len(notes) == 0 {
			bad("a magic item needs notes that say what it does")
		}
		if r, _ := it["rarity"].(string); r == "common" || r == "" {
			bad("a magic item is uncommon or better")
		}
	}
	if spell, _ := it["casts"].(string); spell != "" {
		if _, err := os.Stat(filepath.Join("game-data", "magic", "spells", spell+".json")); err != nil {
			bad("casts %q: no such spell", spell)
		}
		ch, _ := it["charges"].(map[string]any)
		if mx, _ := ch["max"].(float64); mx <= 0 {
			bad("an item that casts needs charges (\"charges\": {\"max\": N, \"refill\": \"dawn\"})")
		}
		if slot != "hands" && slot != "mainhand" {
			bad("an item that casts is held: gear_slot hands or mainhand")
		}
	}
	if ch, ok := it["charges"].(map[string]any); ok {
		switch r, _ := ch["refill"].(string); r {
		case "", "water", "dawn":
		default:
			bad("charges.refill %q (none, \"water\" or \"dawn\")", r)
		}
	}
	if list, ok := it["counts_as"].([]any); ok {
		for _, raw := range list {
			if id, _ := raw.(string); items[id] == nil {
				bad("counts_as %q isn't an item", id)
			}
		}
	}
	return out
}

func hasTagValue(it map[string]any, tag string) bool {
	tags, _ := it["tags"].([]any)
	return slices.ContainsFunc(tags, func(t any) bool { s, _ := t.(string); return s == tag })
}

// knownWeaponKind reports whether a weapon_kinds entry names something an
// attack can be (types.WeaponKinds): an item id, a family, melee/ranged, a tag.
func knownWeaponKind(k string, items map[string]bool, tags map[string]bool) bool {
	if items[k] || tags[k] || slices.Contains(types.WeaponKindWords, k) || k == "unarmed" {
		return true
	}
	_, fam := types.WeaponFamilies[k]
	return fam
}

// monsterTypes are the creature types monsters have, lowercased.
func monsterTypes() map[string]bool {
	out := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join("game-data", "monsters", "*.json"))
	wip, _ := filepath.Glob(filepath.Join("game-data", "monsters", "wip", "*.json"))
	for _, f := range append(files, wip...) {
		var m struct {
			Type string `json:"type"`
		}
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &m) == nil && m.Type != "" {
			out[strings.ToLower(m.Type)] = true
		}
	}
	return out
}

// weaponTags are every tag a weapon item has.
func weaponTags() map[string]bool {
	out := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join("game-data", "items", "*.json"))
	for _, f := range files {
		var it struct {
			Tags []string `json:"tags"`
		}
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &it) == nil && slices.Contains(it.Tags, "weapon") {
			for _, t := range it.Tags {
				out[t] = true
			}
		}
	}
	return out
}

// EffectBuffProblems checks an effect's combat_buff: known keys, and the
// magic items' limits (weapon_kinds, hit_vs) naming real things.
func EffectBuffProblems(raw any) []string {
	var b types.SpellBuff
	if err := strictDecode(raw, &b); err != nil {
		return []string{fmt.Sprintf("combat_buff: %v", err)}
	}
	var out []string
	if len(b.WeaponKinds) > 0 {
		items, tags := knownItemIDs(), weaponTags()
		for _, k := range b.WeaponKinds {
			if !knownWeaponKind(k, items, tags) {
				out = append(out, fmt.Sprintf("combat_buff.weapon_kinds: %q isn't an item, a weapon family, melee/ranged or a weapon tag", k))
			}
		}
	}
	if len(b.HitVs) > 0 {
		mt := monsterTypes()
		for _, t := range b.HitVs {
			if !mt[strings.ToLower(t)] {
				out = append(out, fmt.Sprintf("combat_buff.hit_vs: no monster is of type %q", t))
			}
		}
		if b.HitDice == "" {
			out = append(out, "combat_buff.hit_vs limits hit_dice, and there are none")
		}
	}
	if (b.CritType != "" || b.CritHeal) && b.CritDice == "" {
		out = append(out, "combat_buff: crit_type and crit_heal need crit_dice")
	}
	if b.HitCondition != nil {
		for _, is := range checkSpellCondition(*b.HitCondition, "combat_buff.hit_condition", "") {
			out = append(out, is.Message)
		}
	}
	return out
}

// validateMagicDrops checks magic-drops.json: real items and monsters, every
// entry's items of one rarity with a chance, and never a mythic.
func validateMagicDrops(items map[string]map[string]any) ([]Issue, error) {
	data, err := os.ReadFile(magicDropsFile)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		OneIn map[string]int `json:"one_in"`
		Drops []struct {
			Items    []string `json:"items"`
			Monsters []string `json:"monsters"`
		} `json:"drops"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("magic-drops.json: %w", err)
	}
	var issues []Issue
	add := func(kind, field, format string, a ...any) {
		issues = append(issues, Issue{Type: kind, Category: "items", File: filepath.Base(magicDropsFile), Field: field, Message: fmt.Sprintf(format, a...)})
	}
	if _, ok := cfg.OneIn["mythic"]; ok {
		add("error", "one_in.mythic", "mythic items never drop")
	}
	for i, d := range cfg.Drops {
		field := fmt.Sprintf("drops[%d]", i)
		if len(d.Items) == 0 || len(d.Monsters) == 0 {
			add("error", field, "needs items and monsters")
			continue
		}
		rarity := ""
		for _, id := range d.Items {
			it, ok := items[id]
			if !ok {
				add("error", field, "%q isn't an item", id)
				continue
			}
			r, _ := it["rarity"].(string)
			if rarity == "" {
				rarity = r
			} else if r != rarity {
				add("error", field, "%s is %s, the entry's other items %s: one roll, one rarity", id, r, rarity)
			}
		}
		if rarity != "" && cfg.OneIn[rarity] <= 0 {
			add("error", field, "no chance for %s items in one_in", rarity)
		}
		for _, m := range d.Monsters {
			if _, err := os.Stat(filepath.Join("game-data", "monsters", m+".json")); err == nil {
				continue
			}
			if _, err := os.Stat(filepath.Join("game-data", "monsters", "wip", m+".json")); err == nil {
				add("warning", field, "%s is still in monsters/wip: it drops nothing until it's live", m)
				continue
			}
			add("error", field, "%q isn't a monster", m)
		}
	}
	return issues, nil
}

var (
	placedOnce sync.Once
	placed     map[string]bool
)

// placedMonsters are the ids POIs, authored encounters and quests name (every
// string value in their files, so any field that names a monster counts).
func placedMonsters() map[string]bool {
	placedOnce.Do(func() {
		placed = map[string]bool{}
		var files []string
		for _, pat := range []string{
			filepath.Join("game-data", "locations", "poi-draft", "*.json"),
			filepath.Join("game-data", "systems", "encounters-draft", "*.json"),
			filepath.Join("game-data", "quests-drafts", "*", "*.json"),
			filepath.Join("game-data", "quests-drafts", "*.json"),
		} {
			m, _ := filepath.Glob(pat)
			files = append(files, m...)
		}
		var walk func(v interface{})
		walk = func(v interface{}) {
			switch t := v.(type) {
			case string:
				placed[t] = true
			case []interface{}:
				for _, x := range t {
					walk(x)
				}
			case map[string]interface{}:
				for _, x := range t {
					walk(x)
				}
			}
		}
		for _, f := range files {
			var v interface{}
			if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &v) == nil {
				walk(v)
			}
		}
	})
	return placed
}
