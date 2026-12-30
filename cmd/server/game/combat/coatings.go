package combat

import (
	"pubkey-quest/cmd/server/game/effects"
	"pubkey-quest/types"
)

// takeCoatings turns the save's weapon coatings (active effects carrying a
// combat_buff: basic poison, a honed edge) into fight buffs and uses the
// effects up. Called when a fight starts, and right after a coating is applied
// mid-fight.
func takeCoatings(save *types.SaveFile) []types.SpellBuff {
	if save == nil {
		return nil
	}
	var buffs []types.SpellBuff
	var spent []string
	seen := map[string]bool{}
	for _, ae := range save.ActiveEffects {
		if seen[ae.EffectID] {
			continue // honed twice is still one honed edge
		}
		data, err := effects.LoadEffectData(ae.EffectID)
		if err != nil || data.CombatBuff == nil || data.Removal.Type == "equipment" {
			continue // a worn piece's buff isn't a coating (wornBuffs)
		}
		seen[ae.EffectID] = true
		b := *data.CombatBuff
		b.SpellID = data.ID
		if b.Name == "" {
			b.Name = data.Name
		}
		buffs = append(buffs, b)
		spent = append(spent, ae.EffectID)
	}
	for _, id := range spent {
		effects.RemoveEffect(save, id)
	}
	return buffs
}

// raceBuffs are a race's lasting defences, as fight buffs: its damage
// resistances (effects.RaceResists: Dragonborn and Tieflings fire, Dwarves
// poison).
func raceBuffs(save *types.SaveFile) []types.SpellBuff {
	if save == nil {
		return nil
	}
	r := effects.RaceResists(save.Race)
	if len(r) == 0 {
		return nil
	}
	return []types.SpellBuff{{SpellID: "race-resistance", Name: save.Race + " resilience", Resist: r}}
}

// wornBuffs are the fight buffs worn gear carries (an enchanted ring's fire on
// a hit, its resistances): every worn effect with a combat_buff, for the whole
// fight, never used up. Every piece adds its own damage dice, so two ruby rings
// burn twice; the rest of a buff (resistances, a ward) counts once per spell_id,
// the higher rank winning. Called when a fight starts.
func wornBuffs(save *types.SaveFile) []types.SpellBuff {
	if save == nil {
		return nil
	}
	type pick struct {
		buff types.SpellBuff
		rank int
	}
	best := map[string]pick{}
	var order []string
	var extra []types.SpellBuff // the other pieces' damage dice
	for _, ae := range save.ActiveEffects {
		data, err := effects.LoadEffectData(ae.EffectID)
		if err != nil || data.CombatBuff == nil || data.Removal.Type != "equipment" {
			continue
		}
		b := *data.CombatBuff
		if b.SpellID == "" {
			b.SpellID = data.ID
		}
		if b.Name == "" {
			b.Name = data.Name
		}
		old, seen := best[b.SpellID]
		if !seen {
			order = append(order, b.SpellID)
		}
		spare := b
		if !seen || data.Rank > old.rank {
			best[b.SpellID] = pick{b, data.Rank}
			spare = old.buff
		}
		// A weapon's own power rides only that weapon: a second one held
		// adds nothing more (its kinds already match the first's).
		if seen && len(spare.WeaponKinds) == 0 && (spare.HitDice != "" || spare.Retaliate != "") {
			extra = append(extra, damageOnly(spare))
		}
	}
	buffs := make([]types.SpellBuff, 0, len(order)+len(extra))
	for _, id := range order {
		buffs = append(buffs, best[id].buff)
	}
	return append(buffs, extra...)
}

// damageOnly is what a second piece of the same gem adds to a fight: its dice
// on a hit and back at melee attackers, and nothing else of the buff.
func damageOnly(b types.SpellBuff) types.SpellBuff {
	return types.SpellBuff{
		SpellID: b.SpellID, Name: b.Name,
		HitDice: b.HitDice, HitType: b.HitType, HitBonus: b.HitBonus, HitVs: b.HitVs,
		MeleeOnly: b.MeleeOnly, HitSpells: b.HitSpells,
		Retaliate: b.Retaliate, RetaliateType: b.RetaliateType,
	}
}
