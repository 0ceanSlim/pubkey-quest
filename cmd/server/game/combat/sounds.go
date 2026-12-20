package combat

import (
	"strings"

	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/cmd/server/game/spells"
	"pubkey-quest/types"
)

// Sound cues on log lines (docs/draft/sound-effects.md). A cue rides its
// line through every helper; buildStateResponse strips it for the client.

// damageCue is the sound of damage of a type landing on a monster: the
// blow glancing off when it resists or is immune, else the type's hit.
func damageCue(dtype string, m *types.MonsterInstance) string {
	if m != nil {
		for _, list := range [][]string{m.Data.DamageImmunities, m.Data.DamageResistances} {
			for _, r := range list {
				if strings.EqualFold(r, dtype) {
					return sfx.Resist
				}
			}
		}
	}
	return sfx.ForDamage(dtype)
}

// weaponCue is damageCue for a weapon (bare fists bludgeon).
func weaponCue(item map[string]interface{}, isUnarmed bool, m *types.MonsterInstance) string {
	if isUnarmed || item == nil {
		return damageCue("bludgeoning", m)
	}
	return damageCue(WeaponDamageType(item), m)
}

// shotCue is the loosing sound of a ranged or thrown attack ("" for melee).
func shotCue(item map[string]interface{}, isUnarmed, thrown bool) string {
	if thrown || (!isUnarmed && item != nil && isRangedWeapon(item)) {
		return sfx.Shot
	}
	return ""
}

// hurtCues are the sounds of a member taking a hit: everyone hears the blow,
// only they hear their own grunt. A nil member is the acting one.
func hurtCues(cs *types.CombatSession, who *types.PartyCombatant, dtype string) []string {
	if who == nil && len(cs.Party) > 0 {
		who = actor(cs)
	}
	if who == nil {
		return []string{sfx.ForDamage(dtype)}
	}
	return []string{sfx.ForDamage(dtype), sfx.For(sfx.Hurt, who.ID)}
}

// CastCues are a cast's sounds after its "cast" sweep: the element landing
// (or glancing off), a fizzle when nothing landed, a heal by the HP it
// restores, a buff. Out of a fight they ride the action response instead.
func CastCues(res *spells.CastResult, target *types.MonsterInstance) []string {
	if res == nil {
		return nil
	}
	var cues []string
	damage := res.Damage
	first := target
	for _, t := range res.Targets {
		damage += t.Damage
		if first == nil {
			first = t.Monster
		}
	}
	switch res.Shape {
	case "attack", "auto", "save":
		switch {
		case damage > 0:
			cues = append(cues, damageCue(res.DamageType, first))
		case res.Shape == "attack" && !res.Hit, res.Shape == "save" && res.SaveMade && len(res.Targets) == 0:
			cues = append(cues, sfx.SpellFizzle)
		}
	case "buff":
		cues = append(cues, sfx.Buff)
	}
	if res.Heal > 0 {
		cues = append(cues, sfx.Amount(sfx.Heal, res.Heal))
	} else if len(res.Cures) > 0 && res.Shape != "buff" {
		cues = append(cues, sfx.Buff)
	}
	return cues
}

// tagCast puts a cast's sounds on its lines: the sweep on the first, the
// outcome on the last.
func tagCast(lines []string, res *spells.CastResult, target *types.MonsterInstance) []string {
	out := append([]string(nil), lines...)
	if len(out) == 0 {
		return out
	}
	out[0] = sfx.Tag(out[0], sfx.Cast)
	return sfx.TagLast(out, CastCues(res, target)...)
}

// abilityCue is a class ability's sound: Rage's roar, a monk's ki, and for
// the rest a buff, unless its own lines already sound (a strike's hit).
func abilityCue(id, resource string, lines []string) string {
	switch {
	case strings.Contains(id, "rage"):
		return sfx.Rage
	case resource == "ki":
		return sfx.Ki
	case sfx.HasCue(lines):
		return ""
	}
	return sfx.Buff
}
