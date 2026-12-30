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
