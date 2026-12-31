package effects

import (
	"slices"
	"strings"

	"pubkey-quest/types"
)

// Magic items and racial traits (docs/draft/magic-items.md).

// raceResists are the damage types a race takes half from.
var raceResists = map[string][]string{
	"dragonborn": {"fire"},
	"tiefling":   {"fire"},
	"dwarf":      {"poison"},
}

// RaceResists is the damage types a race resists (nil for none).
func RaceResists(race string) []string {
	return raceResists[strings.ToLower(race)]
}

// Resists reports whether you resist a damage type: by race, or by a worn or
// lasting effect's combat buff (a Ring of Warmth, an enchanted diamond).
// Out of a fight it decides the weather: resisting cold keeps the Frozen
// Wastes off you, resisting fire the desert's heat.
func Resists(state *types.SaveFile, damage string) bool {
	if state == nil || damage == "" {
		return false
	}
	if slices.ContainsFunc(RaceResists(state.Race), func(r string) bool { return strings.EqualFold(r, damage) }) {
		return true
	}
	seen := map[string]bool{}
	for _, a := range state.ActiveEffects {
		if seen[a.EffectID] {
			continue
		}
		seen[a.EffectID] = true
		if d, err := LoadEffectData(a.EffectID); err == nil && d.CombatBuff != nil &&
			slices.ContainsFunc(d.CombatBuff.Resist, func(r string) bool { return strings.EqualFold(r, damage) }) {
			return true
		}
	}
	return false
}

// scoreFloors are the "<ability>_set" modifiers on you, the highest per
// ability: Gauntlets of Ogre Power make Strength 19, never lower.
func scoreFloors(state *types.SaveFile) map[string]int {
	var out map[string]int
	for _, ae := range state.ActiveEffects {
		if ae.DelayRemaining > 0 {
			continue
		}
		stat, value, _, _, err := GetEffectTemplate(ae.EffectID, ae.EffectIndex)
		if err != nil {
			continue
		}
		ability, ok := strings.CutSuffix(stat, "_set")
		if !ok || !isAbility(ability) {
			continue
		}
		if out == nil {
			out = map[string]int{}
		}
		out[ability] = max(out[ability], value)
	}
	return out
}

// SaveBonus is what effects add to every saving throw ("saving_throws": a
// Stone of Good Luck).
func SaveBonus(state *types.SaveFile) int {
	return ModifierTotal(state, "saving_throws")
}

// GearMax is what worn effects add to max HP and max mana ("max_hp",
// "max_mana": a Berserker Axe, a Rod of the Pact Keeper).
func GearMax(state *types.SaveFile) (hp, mana int) {
	return ModifierTotal(state, "max_hp"), ModifierTotal(state, "max_mana")
}

// WornStats is your ability scores with only what worn gear adds: its
// modifiers (a Clan's Endurance, a bloodstone) and the scores it sets (an
// Amulet of Health), capped like EffectiveStats. Max HP reads Constitution
// from here: gear raises it while worn, but a meal, a poison, rage or a heavy
// pack never moves your maximum (character.Hydrate).
func WornStats(state *types.SaveFile) map[string]interface{} {
	out := make(map[string]interface{}, len(state.Stats))
	for k, v := range state.Stats {
		out[strings.ToLower(k)] = v
	}
	floors := map[string]int{}
	for _, ae := range state.ActiveEffects {
		d, err := LoadEffectData(ae.EffectID)
		if err != nil || d.Removal.Type != "equipment" || ae.EffectIndex >= len(d.Modifiers) {
			continue
		}
		m := d.Modifiers[ae.EffectIndex]
		if m.Type != "constant" && m.Type != "" {
			continue
		}
		stat := strings.ToLower(m.Stat)
		if ability, ok := strings.CutSuffix(stat, "_set"); ok && isAbility(ability) {
			floors[ability] = max(floors[ability], m.Value)
		} else if isAbility(stat) {
			out[stat] = scoreOf(out[stat]) + m.Value
		}
	}
	for ability, floor := range floors {
		out[ability] = max(scoreOf(out[ability]), floor)
	}
	for k, v := range out {
		if isAbility(k) {
			out[k] = types.CapScore(scoreOf(v))
		}
	}
	return out
}

// scoreOf reads an ability score held as an int or a JSON float.
func scoreOf(v interface{}) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// Rehydrate recomputes max HP and mana after a gear change, never healing.
// The character package sets it (it knows levels); without it SyncWorn moves
// the maxima by the gear's max_hp/max_mana alone.
var Rehydrate func(state *types.SaveFile)
