package types

import "strings"

// Magic items (docs/draft/magic-items.md): what kind of weapon an item is,
// for buffs limited to a kind (types.SpellBuff.WeaponKinds), and whether a
// worn piece counts as armour.

// WeaponFamilies groups the mundane weapons by kind. A magic weapon names its
// mundane item in "base", and is of that item's family.
var WeaponFamilies = map[string][]string{
	"bow":      {"longbow", "shortbow"},
	"crossbow": {"crossbow-hand", "crossbow-light", "crossbow-heavy"},
	"axe":      {"battleaxe", "greataxe", "handaxe"},
	"dagger":   {"dagger"},
	"sword":    {"longsword", "shortsword", "greatsword", "rapier", "scimitar"},
	"mace":     {"mace", "morningstar"},
	"hammer":   {"light-hammer", "warhammer", "maul"},
	"club":     {"club", "greatclub"},
	"staff":    {"quarterstaff"},
	"polearm":  {"glaive", "halberd", "pike", "lance"},
	"spear":    {"spear", "javelin", "trident"},
}

// WeaponKindWords are the kinds a weapon is besides its families, ids and
// tags.
var WeaponKindWords = []string{"melee", "ranged"}

// WeaponKinds lists every kind an attack with this weapon item is: its id,
// its base item's id, their families, "melee" or "ranged", and its tags. An
// unarmed blow (nil item) is "unarmed" and "melee".
func WeaponKinds(item map[string]interface{}, ranged bool) []string {
	if item == nil {
		return []string{"unarmed", "melee"}
	}
	var kinds []string
	for _, k := range []string{"id", "base"} {
		id, _ := item[k].(string)
		if id == "" {
			continue
		}
		kinds = append(kinds, id)
		for fam, ids := range WeaponFamilies {
			for _, x := range ids {
				if x == id {
					kinds = append(kinds, fam)
				}
			}
		}
	}
	if ranged {
		kinds = append(kinds, "ranged")
	} else {
		kinds = append(kinds, "melee")
	}
	if tags, ok := item["tags"].([]interface{}); ok {
		for _, t := range tags {
			if s, ok := t.(string); ok {
				kinds = append(kinds, s)
			}
		}
	}
	return kinds
}

// KindMatches reports whether an attack of these kinds is one a buff limited
// to want covers (an empty want covers every weapon attack).
func KindMatches(want, kinds []string) bool {
	if len(want) == 0 {
		return true
	}
	for _, w := range want {
		for _, k := range kinds {
			if strings.EqualFold(w, k) {
				return true
			}
		}
	}
	return false
}

// CountsAsArmor reads a worn item's "counts_as_armor" mark. Body armour, leg
// armour, shields and armoured helms count; cloaks, boots, gloves, rings and
// neck pieces don't. Every "no armour" rule (unarmored defense, mage armor,
// Bracers of Defense) reads this one mark.
func CountsAsArmor(item map[string]interface{}) bool {
	b, _ := item["counts_as_armor"].(bool)
	return b
}
