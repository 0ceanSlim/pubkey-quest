package validation

import (
	"encoding/json"
	"fmt"
	"strings"

	"pubkey-quest/types"
)

// Monster mechanics (game/combat/monster_actions.go): every action must be one
// the engine runs, its routine must name real actions, a save action must say
// what is saved against and what it does, and traits that carry a mechanic
// must use one the engine knows.

var monsterActionTypes = map[string]bool{"melee_attack": true, "ranged_attack": true, "multiattack": true, "save": true}

var monsterRecharges = map[string]bool{"": true, "none": true, "6": true, "5-6": true, "4-6": true, "3-6": true, "once_per_combat": true}

// monsterRiderEffects are the hit.special effects the conditions engine maps.
var monsterRiderEffects = map[string]bool{
	"knocked_prone": true, "prone": true, "paralyzed": true, "restrained": true, "poisoned": true,
	"blinded": true, "frightened": true, "stunned": true, "grappled": true, "engulfed": true, "charmed": true,
}

// monsterMechanicsRun are the trait mechanics the engine runs; monsterMechanicsKnown
// are authored ones it doesn't run yet (warned, not refused).
var monsterMechanicsRun = map[string]bool{
	"regeneration": true, "surprise_bonus_damage": true, "extra_damage": true, "pack_tactics": true,
	"charge": true, "heated_body": true, "invisible": true,
	"bonus_attack_on_kill": true, "death_save_replacement": true,
}
var monsterMechanicsKnown = map[string]bool{}

var areaShapes = map[string]bool{"sphere": true, "self_radius": true, "cone": true, "line": true}

func validateMonsterMechanics(monster map[string]interface{}, filename string) []Issue {
	var issues []Issue
	add := func(kind, field, format string, a ...interface{}) {
		issues = append(issues, Issue{Type: kind, Category: "monsters", File: filename, Field: field, Message: fmt.Sprintf(format, a...)})
	}
	rawActions, _ := monster["actions"].([]interface{})
	actions := make([]types.MonsterAction, len(rawActions))
	names := map[string]string{} // lower name → type
	for i, raw := range rawActions {
		// Riders carry prose and leftovers (description, duration, …): decode
		// the action strictly but its hit.special leniently.
		strict, special := withoutSpecial(raw)
		if err := strictDecode(strict, &actions[i]); err != nil {
			add("error", fmt.Sprintf("actions[%d]", i), "action doesn't fit the engine's shape: %v", err)
			continue
		}
		if special != nil {
			var sp types.MonsterHitSpecial
			if b, err := json.Marshal(special); err == nil && json.Unmarshal(b, &sp) == nil {
				actions[i].Hit.Special = &sp
			}
		}
		names[strings.ToLower(actions[i].Name)] = actions[i].Type
	}
	for i, a := range actions {
		field := fmt.Sprintf("actions[%d]", i)
		if a.Name == "" {
			continue // reported by the shape checks
		}
		if !monsterActionTypes[a.Type] {
			add("error", field+".type", "%q isn't an action type the engine runs (melee_attack, ranged_attack, multiattack, save)", a.Type)
		}
		if !monsterRecharges[strings.TrimSpace(a.Recharge)] {
			add("error", field+".recharge", "unknown recharge %q (6, 5-6, 4-6, 3-6, once_per_combat)", a.Recharge)
		}
		if a.Uses < 0 {
			add("error", field+".uses", "uses can't be negative")
		}
		switch a.Type {
		case "multiattack":
			if len(a.Sequences) == 0 {
				add("error", field+".sequences", "a multiattack needs at least one routine")
			}
			for _, seq := range a.Sequences {
				if len(seq) == 0 {
					add("error", field+".sequences", "empty routine")
				}
				for _, n := range seq {
					t, ok := names[strings.ToLower(n)]
					switch {
					case !ok:
						add("error", field+".sequences", "routine names %q, which isn't one of this monster's actions", n)
					case t == "multiattack":
						add("error", field+".sequences", "a routine can't contain a multiattack")
					}
				}
			}
		case "save":
			if a.Save == nil || !abilityNames[strings.ToLower(a.Save.Ability)] || a.Save.DC <= 0 {
				add("error", field+".save", "a save action needs save.ability (an ability score) and save.dc")
			}
			if a.Hit.Dice == "" && a.Condition == nil {
				add("error", field, "a save action must deal damage (hit) or land a condition")
			}
			if a.Hit.Dice != "" && a.Hit.Type == "" {
				add("error", field+".hit.type", "damage needs a type")
			}
			if a.Area != nil && (!areaShapes[a.Area.Shape] || a.Area.Radius < 1) {
				add("error", field+".area", "area needs a shape (sphere, self_radius, cone, line) and radius ≥ 1")
			}
			if c := a.Condition; c != nil {
				if !spellConditions[strings.ToLower(c.Name)] {
					add("error", field+".condition.name", "unknown condition %q", c.Name)
				}
				if (c.Dice == "") != (c.DamageType == "") {
					add("error", field+".condition", "dice and damage_type go together")
				}
			}
			if a.OnFail != "" && a.OnFail != "drop_to_zero" {
				add("error", field+".on_fail", "unknown on_fail %q (drop_to_zero)", a.OnFail)
			}
		case "melee_attack", "ranged_attack":
			if sp := a.Hit.Special; sp != nil {
				switch strings.ToLower(sp.Type) {
				case "save":
					if strings.EqualFold(sp.Effect, "max_hp_reduction") {
						if !abilityNames[strings.ToLower(sp.Ability)] || sp.DC <= 0 {
							add("error", field+".hit.special", "a life drain needs ability and dc")
						}
						break
					}
					if !monsterRiderEffects[strings.ToLower(sp.Effect)] {
						add("warning", field+".hit.special.effect", "effect %q isn't a condition the engine lands — the rider does nothing", sp.Effect)
					}
				case "grapple":
					if sp.Effect != "" && !monsterRiderEffects[strings.ToLower(sp.Effect)] {
						add("error", field+".hit.special.effect", "unknown grip condition %q", sp.Effect)
					}
					if (sp.Dice == "") != (sp.DamageType == "") {
						add("error", field+".hit.special", "dice and damage_type go together")
					}
				case "poison_save":
				case "attach":
				case "pull":
					if sp.Distance < 5 || !abilityNames[strings.ToLower(sp.Ability)] || sp.DC <= 0 {
						add("error", field+".hit.special", "a pull needs distance (feet, 5 or more), ability and dc")
					}
				case "half_hp_damage":
					if sp.BelowHalfDice == "" {
						add("error", field+".hit.special.below_half_dice", "half_hp_damage needs below_half_dice")
					}
				case "life_steal":
					if sp.ExtraDice == "" || sp.ExtraType == "" {
						add("error", field+".hit.special", "life_steal needs extra_dice and extra_type")
					}
				default:
					add("warning", field+".hit.special.type", "rider %q isn't run by the engine yet", sp.Type)
				}
			}
			for j, x := range a.Hit.Extra {
				if x.Dice == "" || x.Type == "" {
					add("error", fmt.Sprintf("%s.hit.extra[%d]", field, j), "extra damage needs dice and type")
				}
			}
		}
	}

	rawTraits, _ := monster["special_abilities"].([]interface{})
	for i, raw := range rawTraits {
		var t types.MonsterSpecialAbility
		field := fmt.Sprintf("special_abilities[%d]", i)
		if err := strictDecode(raw, &t); err != nil {
			add("error", field, "trait doesn't fit the engine's shape: %v", err)
			continue
		}
		m := t.Mechanic
		if m == nil {
			continue
		}
		switch {
		case monsterMechanicsKnown[m.Type]:
			add("warning", field+".mechanic.type", "%q isn't run by the engine yet", m.Type)
		case !monsterMechanicsRun[m.Type]:
			add("error", field+".mechanic.type", "unknown mechanic %q", m.Type)
		}
		if m.Type == "charge" {
			if _, ok := names[strings.ToLower(m.Attack)]; !ok {
				add("error", field+".mechanic.attack", "charge names %q, which isn't one of this monster's actions", m.Attack)
			}
		}
		if m.Type == "bonus_attack_on_kill" {
			if _, ok := names[strings.ToLower(m.Attack)]; !ok {
				add("error", field+".mechanic.attack", "rampage names %q, which isn't one of this monster's actions", m.Attack)
			}
		}
		if m.Type == "regeneration" && m.HPPerTurn <= 0 {
			add("error", field+".mechanic.hp_per_turn", "regeneration needs hp_per_turn")
		}
	}
	return issues
}

// withoutSpecial returns a copy of an action with its hit.special taken out,
// and the special.
func withoutSpecial(raw interface{}) (interface{}, interface{}) {
	a, ok := raw.(map[string]interface{})
	if !ok {
		return raw, nil
	}
	hit, ok := a["hit"].(map[string]interface{})
	if !ok || hit["special"] == nil {
		return raw, nil
	}
	cp := map[string]interface{}{}
	for k, v := range a {
		cp[k] = v
	}
	h := map[string]interface{}{}
	for k, v := range hit {
		if k != "special" {
			h[k] = v
		}
	}
	cp["hit"] = h
	return cp, hit["special"]
}
