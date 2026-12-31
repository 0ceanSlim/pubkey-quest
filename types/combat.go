package types

import "strings"

// MonsterStats represents the six base ability scores for a monster
type MonsterStats struct {
	Strength     int `json:"strength"`
	Dexterity    int `json:"dexterity"`
	Constitution int `json:"constitution"`
	Intelligence int `json:"intelligence"`
	Wisdom       int `json:"wisdom"`
	Charisma     int `json:"charisma"`
}

// MonsterSpeed represents movement speeds
type MonsterSpeed struct {
	Walk  int `json:"walk"`
	Fly   int `json:"fly"`
	Swim  int `json:"swim"`
	Climb int `json:"climb"`
}

// MonsterSenses represents sensory abilities
type MonsterSenses struct {
	Darkvision        int `json:"darkvision"`
	PassivePerception int `json:"passive_perception"`
}

// MonsterHit represents the damage roll for a monster attack
type MonsterHit struct {
	Dice    string             `json:"dice"`
	Mod     int                `json:"mod"`
	Type    string             `json:"type"`
	Special *MonsterHitSpecial `json:"special,omitempty"`
	// Extra is damage of another type the hit adds (a hell hound's bite burns,
	// a wyvern's sting poisons). One with a save is halved on a success.
	Extra []MonsterExtraDamage `json:"extra,omitempty"`
}

// MonsterExtraDamage is a hit's added damage of another type.
type MonsterExtraDamage struct {
	Dice string       `json:"dice"`
	Mod  int          `json:"mod,omitempty"`
	Type string       `json:"type"`
	Save *MonsterSave `json:"save,omitempty"`
}

// MonsterHitSpecial is an on-hit rider authored in the monster data (§15/§23):
//
//	save         the target saves (Ability vs DC) or gains the condition in Effect
//	poison_save  a Constitution save or poisoned
//	grapple      no save: the target is held (Effect, default "grappled") until it
//	             escapes (DC, rolled with Strength or Dexterity at the end of its
//	             turns) or the monster lets go. Dice/DamageType hurt it at the
//	             start of each of the monster's turns while held.
//
// AfterHits gates a rider on the hits the monster has already landed this turn
// (a shambling mound engulfs only when both slams hit). Rounds overrides how
// long a save rider's condition lasts. Other types (pull, life_steal, …) are
// ignored by the engine.
type MonsterHitSpecial struct {
	Type       string `json:"type"`
	Ability    string `json:"ability,omitempty"`
	DC         int    `json:"dc,omitempty"`
	Effect     string `json:"effect,omitempty"`
	Rounds     int    `json:"rounds,omitempty"`
	Dice       string `json:"dice,omitempty"`
	DamageType string `json:"damage_type,omitempty"`
	AfterHits  int    `json:"after_hits,omitempty"`
	// Distance is how far a "pull" drags the target toward the monster, in feet.
	Distance int `json:"distance,omitempty"`
	// BelowHalfDice replace the attack's dice once the monster is at half its
	// hit points or fewer ("half_hp_damage": a swarm with fewer mouths).
	BelowHalfDice string `json:"below_half_dice,omitempty"`
	// ExtraDice/ExtraType: a "life_steal" bite's extra damage, which the
	// monster drinks and takes off the target's hit point maximum.
	ExtraDice string `json:"extra_dice,omitempty"`
	ExtraType string `json:"extra_type,omitempty"`
	HealOnHit bool   `json:"heal_on_hit,omitempty"`
}

// MonsterSave is a saving throw a monster forces: Ability vs DC. Half: the
// damage is halved on a success instead of avoided.
type MonsterSave struct {
	Ability string `json:"ability"`
	DC      int    `json:"dc"`
	Half    bool   `json:"half,omitempty"`
}

// MonsterCondition is the condition a monster's save action lands on a failed
// save. Rounds 0 with Repeat set lasts until the target saves at the end of one
// of its turns; Hold marks a grip or engulfing that ends when the monster dies
// or is no longer beside the target, and whose Dice hurt the target at the
// start of each of the monster's turns.
type MonsterCondition struct {
	Name       string `json:"name"`
	Rounds     int    `json:"rounds,omitempty"`
	Repeat     bool   `json:"repeat,omitempty"`
	Hold       bool   `json:"hold,omitempty"`
	EscapeDC   int    `json:"escape_dc,omitempty"`
	Dice       string `json:"dice,omitempty"`
	DamageType string `json:"damage_type,omitempty"`
}

// MonsterAction represents an action a monster can take in combat.
//
//	melee_attack / ranged_attack  an attack roll against AC, Hit on a hit
//	multiattack                   Sequences: the actions it takes in one turn, by
//	                              name (the first routine that suits the range)
//	save                          no attack roll: each target makes Save against
//	                              Hit's damage (and Condition on a failure). Area
//	                              (cone, line, sphere, self_radius) catches every
//	                              party member in it; without one it's a single
//	                              target within Range. OnlyHeld: only a creature
//	                              this monster is holding.
//
// Recharge ("5-6", "4-6", "6") readies a spent action again on that d6 at the
// start of the monster's turn; "once_per_combat" never. Uses caps it per fight.
type MonsterAction struct {
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	Description string     `json:"description,omitempty"`
	AttackBonus int        `json:"attack_bonus"`
	Reach       *int       `json:"reach"`
	Range       *int       `json:"range"`
	RangeLong   *int       `json:"range_long"`
	Hit         MonsterHit `json:"hit"`

	Sequences [][]string `json:"sequences,omitempty"`
	// DistinctTargets: each part of the routine goes at a different creature
	// (a tyrannosaurus can't bite and tail-whip the same one).
	DistinctTargets bool              `json:"distinct_targets,omitempty"`
	Recharge        string            `json:"recharge,omitempty"`
	Uses            int               `json:"uses,omitempty"`
	Area            *SpellArea        `json:"area,omitempty"`
	Save            *MonsterSave      `json:"save,omitempty"`
	Condition       *MonsterCondition `json:"condition,omitempty"`
	OnlyHeld        bool              `json:"only_held,omitempty"`
	// OnFail "drop_to_zero": a failed save drops the target to 0 HP (a banshee's
	// wail); Hit's damage then lands only on a success.
	OnFail string `json:"on_fail,omitempty"`
}

// MonsterSpecialAbility represents a passive or active special trait. Mechanic,
// when present, is what the engine does with it (see MonsterMechanic).
type MonsterSpecialAbility struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Type        string           `json:"type"` // "passive", "active"
	Mechanic    *MonsterMechanic `json:"mechanic,omitempty"`
}

// MonsterMechanic is a trait the combat engine runs:
//
//	regeneration           HPPerTurn at the start of its turn, unless it took
//	                       damage of a DisabledBy type since its last turn or is
//	                       in sunlight (DisabledByCondition "sunlight")
//	surprise_bonus_damage  Dice extra on a hit in the first round of a fight that
//	                       caught the party by surprise
//	extra_damage           Dice extra once per turn on a hit, when Condition
//	                       ("ally_adjacent_to_target") holds
//	pack_tactics           advantage on attacks when another of its side is
//	                       beside the target
//	charge                 moved at least MinMove cells and hit with Attack:
//	                       Dice extra, and the target saves (Save) or is
//	                       knocked prone
//	heated_body            a creature that hits it in melee takes Dice
//	                       (DamageType)
//	invisible              always unseen: advantage on its attacks, disadvantage
//	                       on attacks against it
//
// Magic Resistance needs no mechanic: the trait's name gives advantage on saves
// against spells.
type MonsterMechanic struct {
	Type                string       `json:"type"`
	HPPerTurn           int          `json:"hp_per_turn,omitempty"`
	DisabledBy          []string     `json:"disabled_by,omitempty"`
	DisabledByCondition []string     `json:"disabled_by_condition,omitempty"`
	Dice                string       `json:"dice,omitempty"`
	DamageType          string       `json:"damage_type,omitempty"`
	Condition           string       `json:"condition,omitempty"`
	OncePerTurn         bool         `json:"once_per_turn,omitempty"`
	FirstRoundOnly      bool         `json:"first_round_only,omitempty"`
	Attack              string       `json:"attack,omitempty"`
	MinMove             int          `json:"min_move,omitempty"`
	Save                *MonsterSave `json:"save,omitempty"`
	// Rampage (gnoll: movement_allowed) and Undead Fortitude (zombie: the
	// DC is dc_base, plus the damage with dc_adds_damage; bypass_* skip it).
	MovementAllowed   bool     `json:"movement_allowed,omitempty"`
	DCBase            int      `json:"dc_base,omitempty"`
	DCAddsDamage      bool     `json:"dc_adds_damage,omitempty"`
	BypassDamageTypes []string `json:"bypass_damage_types,omitempty"`
	BypassOnCrit      bool     `json:"bypass_on_crit,omitempty"`
}

// Mechanic returns the monster's first trait running the given mechanic, or nil.
func (d *MonsterData) Mechanic(kind string) *MonsterMechanic {
	for i := range d.SpecialAbilities {
		if m := d.SpecialAbilities[i].Mechanic; m != nil && m.Type == kind {
			return m
		}
	}
	return nil
}

// HasTrait reports whether the monster has a special ability by that name.
func (d *MonsterData) HasTrait(name string) bool {
	for _, a := range d.SpecialAbilities {
		if strings.EqualFold(a.Name, name) {
			return true
		}
	}
	return false
}

// ActionByName returns the monster's action with that name (case-insensitive).
func (d *MonsterData) ActionByName(name string) (int, *MonsterAction) {
	for i := range d.Actions {
		if strings.EqualFold(d.Actions[i].Name, name) {
			return i, &d.Actions[i]
		}
	}
	return -1, nil
}

// MonsterBehavior controls AI decision making
type MonsterBehavior struct {
	Aggression     string  `json:"aggression"`      // "aggressive", "defensive", "cautious", "berserker"
	FleeThreshold  float64 `json:"flee_threshold"`  // HP fraction to flee at (0.25 = 25%)
	PreferredRange int     `json:"preferred_range"` // 0-6
	TargetPriority string  `json:"target_priority"` // "lowest_hp", "highest_threat", "random"
	Relentless     bool    `json:"relentless"`
}

// LootGuaranteed is a drop that always appears after combat
type LootGuaranteed struct {
	Item     string `json:"item"`
	Quantity [2]int `json:"quantity"` // [min, max]
}

// LootEntry is one option within a loot tier
type LootEntry struct {
	Item     string  `json:"item"`
	Weight   int     `json:"weight"`
	Quantity *[2]int `json:"quantity,omitempty"`
	// Scroll narrows a "random-scroll" entry (Item = RandomScrollItem).
	Scroll *ScrollFilter `json:"scroll,omitempty"`
}

// LootTier is a named tier with weighted entries
type LootTier struct {
	Name    string      `json:"name"`
	Weight  int         `json:"weight"`
	Entries []LootEntry `json:"entries"`
}

// LootTable defines the full drop table for a monster
type LootTable struct {
	Guaranteed []LootGuaranteed `json:"guaranteed"`
	Rolls      int              `json:"rolls"`
	Tiers      []LootTier       `json:"tiers"`
}

// MonsterData is the full monster stat block loaded from the database
type MonsterData struct {
	ID                    string                  `json:"id"`
	Name                  string                  `json:"name"`
	ChallengeRating       float64                 `json:"challenge_rating"`
	XP                    int                     `json:"xp"`
	KillBonusXP           int                     `json:"kill_bonus_xp,omitempty"` // Flat bonus XP for the kill itself (tougher monsters / set by a POI step); 0 = none
	Type                  string                  `json:"type"`
	Size                  string                  `json:"size"`
	ArmorClass            int                     `json:"armor_class"`
	HitPoints             int                     `json:"hit_points"`
	HPDice                string                  `json:"hp_dice"`
	Alignment             string                  `json:"alignment"`
	Tags                  []string                `json:"tags"`
	Img                   string                  `json:"img"`
	Environment           []string                `json:"environment"`
	Speed                 MonsterSpeed            `json:"speed"`
	Stats                 MonsterStats            `json:"stats"`
	SavingThrows          map[string]int          `json:"saving_throws"`
	Skills                map[string]int          `json:"skills"`
	DamageResistances     []string                `json:"damage_resistances"`
	DamageImmunities      []string                `json:"damage_immunities"`
	DamageVulnerabilities []string                `json:"damage_vulnerabilities"`
	ConditionImmunities   []string                `json:"condition_immunities"`
	Senses                MonsterSenses           `json:"senses"`
	PreferredRange        int                     `json:"preferred_range"`
	Actions               []MonsterAction         `json:"actions"`
	SpecialAbilities      []MonsterSpecialAbility `json:"special_abilities"`
	BonusActions          []interface{}           `json:"bonus_actions"`
	Reactions             []interface{}           `json:"reactions"`
	LegendaryActions      []interface{}           `json:"legendary_actions"`
	LootTable             LootTable               `json:"loot_table"`
	Behavior              MonsterBehavior         `json:"behavior"`

	// GemChance overrides the gem roll's CR curve (gems.json drops): 0 for a
	// creature that carries none, more for a hoarder.
	GemChance *float64 `json:"gem_chance,omitempty"`
}

// AdvancementEntry is one row of the XP progression table
type AdvancementEntry struct {
	ExperiencePoints int     `json:"ExperiencePoints"`
	Level            int     `json:"Level"`
	XPMultiplier     float64 `json:"XPMultiplier"`
	AbilityPoints    int     `json:"AbilityPoints"` // Ability points granted at this level (spend on stats; feats consume one — see docs/draft/feats-progression.md)
}

// LootDrop is a single item drop result after combat
type LootDrop struct {
	Item     string                 `json:"item"`
	Quantity int                    `json:"quantity"`
	State    map[string]interface{} `json:"state,omitempty"` // condition kept through death (wear, freshness, charges)
}

// CombatCondition is a condition applied to a combatant
type CombatCondition struct {
	Name           string `json:"name"`
	DurationRounds int    `json:"duration_rounds"` // -1 = permanent until removed
	SaveDC         int    `json:"save_dc,omitempty"`
	SaveStat       string `json:"save_stat,omitempty"`
	// Set when a spell imposed it: the spell and the member who cast it. A
	// concentration spell's conditions end with the concentration; a compelled
	// duel's target is held to its caster.
	Source   string `json:"source,omitempty"`
	CasterID string `json:"caster_id,omitempty"`
	// Damage dealt to the afflicted creature at the start of each of its turns
	// (searing smite's flames, acid arrow's burn). "" for none.
	DamageDice string `json:"damage_dice,omitempty"`
	DamageType string `json:"damage_type,omitempty"`
	// Class-ability riders. DealtPct cuts the afflicted creature's own damage
	// by that % (disarmed, slowed); TakenPct raises the damage weapon blows do
	// to it by that % (a stunning strike's opening); ThenSkip: when it wears
	// off, the creature is dazed for one more turn.
	DealtPct int  `json:"dealt_pct,omitempty"`
	TakenPct int  `json:"taken_pct,omitempty"`
	ThenSkip bool `json:"then_skip,omitempty"`
	// Hold: a monster's grip or engulfing (Source is its instance id): it ends
	// when that monster dies, flees or is no longer beside the creature.
	Hold bool `json:"hold,omitempty"`
	// Drained is the blood an attached stirge has drawn (it lets go at 10).
	Drained int `json:"drained,omitempty"`
}

// PalmMark is a monk's Quivering Palm set in a foe: after Turns more of the
// monk's turns it makes a Constitution save against DC, taking Damage on a
// failure (10d10 on a success).
type PalmMark struct {
	MonsterID string `json:"monster_id"`
	Turns     int    `json:"turns"`
	Damage    int    `json:"damage"`
	DC        int    `json:"dc"`
}

// SpellArea is a save spell's area of effect, authored on the spell JSON as
// `aoe`. Every enemy caught in it makes its own save. Radius is in grid cells
// (5 ft each): a sphere's or self_radius's radius, a cone's or line's length.
type SpellArea struct {
	// Shape: "sphere" (centred on the target's cell), "self_radius" (around
	// the caster, who is spared), "cone" or "line" (from the caster toward
	// the target).
	Shape  string `json:"shape"`
	Radius int    `json:"radius"`
}

// SpellCondition is a spell's condition rider, authored on the spell JSON as
// `applies_condition` (lands on the target of a save or attack spell) or as a
// combat buff's `hit_condition` (lands on whoever the next weapon hit strikes).
type SpellCondition struct {
	Condition string `json:"condition"`
	// Rounds the condition lasts; 0 = the rest of the fight.
	Rounds int `json:"rounds,omitempty"`
	// SaveEachTurn names the stat the creature saves with at the end of each
	// of its turns to shake it off (entangle: strength). "" = no re-save.
	SaveEachTurn string `json:"save_each_turn,omitempty"`
	// Save is the stat a hit_condition is resisted with when the hit lands
	// (a smite's rider). Ignored on applies_condition: there the spell's own
	// save_type already decided it.
	Save string `json:"save,omitempty"`
	// CreatureTypes limits the rider to these monster types ("beast",
	// "humanoid"); others shrug it off. Empty = any creature.
	CreatureTypes []string `json:"creature_types,omitempty"`
	DamageDice    string   `json:"damage_dice,omitempty"`
	DamageType    string   `json:"damage_type,omitempty"`
	// Chance is the percent of hits a hit_condition lands on (a Dagger of
	// Venom's 50); 0 = every hit.
	Chance int `json:"chance,omitempty"`
}

// SpellBuff is a spell's effect on one combatant for the rest of a fight
// (bless, shield, a smite waiting on its hit, hex on a foe). It is authored on
// the spell JSON as `combat_buff` with these same keys and copied onto the
// target's combat state when the spell is cast. Memory-only, like all combat.
type SpellBuff struct {
	SpellID  string `json:"spell_id,omitempty"`
	Name     string `json:"name,omitempty"`
	CasterID string `json:"caster_id,omitempty"`
	// Target (authored): "self" (default), "ally" (self or the chosen ally),
	// "party" (the caster and up to two allies) or "enemy" (the buff stays on
	// the caster and marks the chosen foe — hex, hunter's mark).
	Target string `json:"target,omitempty"`
	// Rounds counts down at the start of the holder's turn; 0 = the rest of the fight.
	Rounds int `json:"rounds,omitempty"`

	ACBonus      int    `json:"ac_bonus,omitempty"`
	ACFloor      int    `json:"ac_floor,omitempty"`      // AC can't be lower than this (barkskin)
	AttackBonus  int    `json:"attack_bonus,omitempty"`  // flat, to weapon attack rolls (magic weapon)
	AttackSpells bool   `json:"attack_spells,omitempty"` // AttackBonus counts on spell attacks too
	AttackDice   string `json:"attack_dice,omitempty"`   // rolled and added to attack rolls (bless)
	SaveDice     string `json:"save_dice,omitempty"`     // rolled and added to saving throws (bless, resistance)

	// Extra damage when the holder hits. HitOnce spends the buff on the first
	// hit (smites); MeleeOnly limits it to melee weapon hits; HitSpells lets it
	// ride spell-attack hits too (hex). MarkedID limits it to one foe.
	HitDice  string `json:"hit_dice,omitempty"`
	HitType  string `json:"hit_type,omitempty"`
	HitBonus int    `json:"hit_bonus,omitempty"`
	HitOnce  bool   `json:"hit_once,omitempty"`
	// Hits spends the hit damage after this many hits (a weapon coating's
	// "next 3 hits"); 0 = every hit while the buff lasts.
	Hits         int             `json:"hits,omitempty"`
	MeleeOnly    bool            `json:"melee_only,omitempty"`
	HitSpells    bool            `json:"hit_spells,omitempty"`
	HitCondition *SpellCondition `json:"hit_condition,omitempty"`
	MarkedID     string          `json:"marked_id,omitempty"`

	// Defence.
	Resist                []string `json:"resist,omitempty"`                 // halve damage of these types
	AttackersDisadvantage bool     `json:"attackers_disadvantage,omitempty"` // blur, invisibility
	RangedDefense         bool     `json:"ranged_defense,omitempty"`         // ranged attacks at the holder have disadvantage (fog)
	WardTypes             []string `json:"ward_types,omitempty"`             // creatures of these types attack the holder at disadvantage
	Immune                []string `json:"immune,omitempty"`                 // conditions that can't take hold (heroism: frightened)
	Decoys                int      `json:"decoys,omitempty"`                 // illusory doubles: each takes one attack that would have hit
	Sanctuary             bool     `json:"sanctuary,omitempty"`              // an attacker must pass a WIS save or lose the attack
	SanctuaryOnce         bool     `json:"sanctuary_once,omitempty"`         // only the first attack of the fight is checked
	EndsOnAttack          bool     `json:"ends_on_attack,omitempty"`         // drops when the holder attacks or casts at a foe
	DeathWard             bool     `json:"death_ward,omitempty"`             // the first drop to 0 HP leaves the holder at 1
	EasyEscape            bool     `json:"easy_escape,omitempty"`            // fleeing needs no distance and always works

	// Temporary hit points: TempHP is rolled when the spell lands;
	// TempHPEachTurn grants the caster's spellcasting modifier (min 1) at the
	// start of each of the holder's turns (heroism).
	TempHP         string `json:"temp_hp,omitempty"`
	TempHPEachTurn int    `json:"temp_hp_each_turn,omitempty"`

	// Retaliate deals damage back to a melee attacker that hits the holder;
	// RetaliateWhileTempHP limits it to while temporary hit points remain
	// (armor of agathys).
	Retaliate            string `json:"retaliate,omitempty"`
	RetaliateType        string `json:"retaliate_type,omitempty"`
	RetaliateWhileTempHP bool   `json:"retaliate_while_temp_hp,omitempty"`

	// Offence and movement.
	NextAttackAdvantage bool     `json:"next_attack_advantage,omitempty"` // spent on the next attack roll
	MeleeStat           string   `json:"melee_stat,omitempty"`            // "spellcasting": melee weapon attacks use the casting ability
	WeaponDice          string   `json:"weapon_dice,omitempty"`           // replaces the weapon's damage die
	Weapons             []string `json:"weapons,omitempty"`               // item ids MeleeStat/WeaponDice apply to (empty = any melee)
	ExtraMove           int      `json:"extra_move,omitempty"`            // extra grid cells of movement per turn
	Revive              bool     `json:"revive,omitempty"`                // cast on a downed ally: they get up at 1 HP

	// Magic items (docs/draft/magic-items.md). WeaponKinds limits the buff's
	// weapon-attack bonus and its hit damage to attacks made with these
	// weapons: an item id (the magic weapon itself), a base item id, a family
	// ("bow", "axe", "dagger", "sword"…, types.WeaponFamilies), "melee",
	// "ranged" or a weapon tag ("finesse"). Spell attacks still follow
	// AttackSpells/HitSpells. HitVs limits HitDice to creatures of these types
	// ("undead", "fiend", "dragon"); HitBonus still counts on every hit.
	WeaponKinds []string `json:"weapon_kinds,omitempty"`
	HitVs       []string `json:"hit_vs,omitempty"`
	// On a critical hit: CritDice more damage of CritType (not doubled), and
	// CritHeal heals the holder by as much (Sword of Life Stealing).
	CritDice string `json:"crit_dice,omitempty"`
	CritType string `json:"crit_type,omitempty"`
	CritHeal bool   `json:"crit_heal,omitempty"`
	// NoCrits turns critical hits against the holder into normal hits
	// (adamantine armour).
	NoCrits bool `json:"no_crits,omitempty"`

	SaveDC int `json:"save_dc,omitempty"` // the caster's spell save DC, filled in at cast (sanctuary)
}

// Position is an X,Y coordinate on the combat grid.
type Position struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// ResourcePool is a martial class's combat-scoped resource (Rage/Stamina/Ki/
// Cunning) used to pay for class abilities (M5 §12). Memory-only — the max is
// re-derived from class + level each fight (mirrors game-data/systems/
// class-resources.json), and the current value never persists to the save.
// The regen rates are carried here so the combat loop needn't reload the config.
type ResourcePool struct {
	Type        string `json:"type"`  // rage / stamina / ki / cunning
	Label       string `json:"label"` // display name ("Rage")
	Current     int    `json:"current"`
	Max         int    `json:"max"`
	PerTurn     int    `json:"-"` // regained at the end of your turn
	PerHitTaken int    `json:"-"` // regained when you take a hit (barbarian rage builds this way)
	PerCrit     int    `json:"-"` // regained when you land a crit (rogue cunning)
}

// PlayerCombatState tracks per-turn resource usage and status for the player
type PlayerCombatState struct {
	CurrentHP          int               `json:"current_hp"`
	MaxHP              int               `json:"max_hp"`
	ActionUsed         bool              `json:"action_used"`
	BonusActionUsed    bool              `json:"bonus_action_used"`
	MovementBudget     int               `json:"movement_budget"` // Max cells per turn (Speed / 5)
	MovementSpent      int               `json:"movement_spent"`  // Cells used this turn
	HeldPosition       bool              `json:"held_position"`   // True when player didn't move this turn (readied attack)
	Dodging            bool              `json:"dodging"`         // True until start of next turn — monster attacks at disadvantage
	DeathSaveSuccesses int               `json:"death_save_successes"`
	DeathSaveFailures  int               `json:"death_save_failures"`
	IsUnconscious      bool              `json:"is_unconscious"`
	IsStable           bool              `json:"is_stable"`
	ReactionUsed       bool              `json:"reaction_used"` // Reaction consumed this round (OA)
	Disengaged         bool              `json:"disengaged"`    // Used Disengage action this turn — no OAs provoked
	Conditions         []CombatCondition `json:"conditions"`

	// Class-ability state (M5 §12) — all memory-only, initialised at combat start.
	Resource           *ResourcePool `json:"resource,omitempty"`              // martial resource pool; nil for casters
	RageTurnsLeft      int           `json:"rage_turns_left,omitempty"`       // barbarian rage: turns remaining (0 = not raging)
	RageDamageBonusPct int           `json:"rage_damage_bonus_pct,omitempty"` // % bonus to weapon damage while raging
	RageResistPct      int           `json:"rage_resist_pct,omitempty"`       // % reduction to incoming damage while raging
	ExtraActions       int           `json:"extra_actions,omitempty"`         // granted by Action Surge / Flurry — extra attack actions this turn
	Ambushing          bool          `json:"ambushing,omitempty"`             // Opened with a sneak attack: advantage on attacks this first turn
	PendingSneakDice   string        `json:"pending_sneak_dice,omitempty"`    // rogue Sneak Attack rider ("2d6") applied to the next hit
	AbilitiesUsed      []string      `json:"abilities_used,omitempty"`        // once-per-combat abilities already spent this fight
	// AbilitiesSpent: abilities with no uses left (this fight, or today for a
	// once-per-day one), so the fight menu can grey them out.
	AbilitiesSpent []string `json:"abilities_spent,omitempty"`

	// Barbarian. Reckless Attack: the next AutoCrits weapon attacks land as
	// critical hits doing CritMultiplier× damage (2 = an ordinary crit), and
	// VulnerablePct more damage is taken until the start of your next turn.
	AutoCrits      int `json:"auto_crits,omitempty"`
	CritMultiplier int `json:"crit_multiplier,omitempty"`
	VulnerablePct  int `json:"vulnerable_pct,omitempty"`
	// Berserker Mode: turns left (counted at the start of your turns), the
	// damage bonus, HP healed per weapon hit, and immunity to crowd control.
	// While it lasts you can't drop below 1 HP.
	BerserkTurns      int  `json:"berserk_turns,omitempty"`
	BerserkDamagePct  int  `json:"berserk_damage_pct,omitempty"`
	BerserkHealPerHit int  `json:"berserk_heal_per_hit,omitempty"`
	BerserkCCImmune   bool `json:"berserk_cc_immune,omitempty"`

	// Fighter. Rally: heals left (one at the end of each of your turns), the
	// % of max HP each heals, and a damage bonus while it runs.
	RallyTurns     int `json:"rally_turns,omitempty"`
	RallyHealPct   int `json:"rally_heal_pct,omitempty"`
	RallyDamagePct int `json:"rally_damage_pct,omitempty"`
	// Indomitable: turns you can't drop below 1 HP (counted at the start of
	// your turns), a heal at the end of each of your turns, a damage bonus.
	IndomitableTurns     int `json:"indomitable_turns,omitempty"`
	IndomitableHealPct   int `json:"indomitable_heal_pct,omitempty"`
	IndomitableDamagePct int `json:"indomitable_damage_pct,omitempty"`

	// Monk. Step of the Wind: the next WindStrikes weapon attacks deal
	// WindDamagePct more damage (and land as crits with WindAutoCrit).
	WindStrikes   int  `json:"wind_strikes,omitempty"`
	WindDamagePct int  `json:"wind_damage_pct,omitempty"`
	WindAutoCrit  bool `json:"wind_auto_crit,omitempty"`
	// Deflect Missiles: readied until your next turn. The first ranged attack
	// that hits you (any attack with DeflectAny) is caught and thrown back for
	// DeflectPct% of its damage at DeflectTargets foes (0 = every foe).
	DeflectReady   bool `json:"deflect_ready,omitempty"`
	DeflectPct     int  `json:"deflect_pct,omitempty"`
	DeflectTargets int  `json:"deflect_targets,omitempty"`
	DeflectAny     bool `json:"deflect_any,omitempty"`
	// Quivering Palm: the vibrations set in foes, each going off after a
	// number of your turns.
	Palms []PalmMark `json:"palms,omitempty"`

	// Rogue. Hide in Shadows: turns hidden (counted at the start of your
	// turns), the extra % chance a hit is a critical, and how many attacks can
	// be made before the shadows give you away.
	HiddenTurns       int `json:"hidden_turns,omitempty"`
	HiddenCritPct     int `json:"hidden_crit_pct,omitempty"`
	HiddenFreeAttacks int `json:"hidden_free_attacks,omitempty"`
	// Poison Blade: coated weapon hits left, the poison damage each adds, the
	// slow it leaves (% less damage the foe deals) and its damage per turn.
	PoisonHits    int `json:"poison_hits,omitempty"`
	PoisonDamage  int `json:"poison_damage,omitempty"`
	PoisonSlowPct int `json:"poison_slow_pct,omitempty"`
	PoisonDoT     int `json:"poison_dot,omitempty"`

	// Helped: an ally used Help on you — your next attack has advantage.
	Helped bool `json:"helped,omitempty"`
	// Spell effects on this combatant: buffs from their own spells or an
	// ally's, and temporary hit points, which soak damage before HP does.
	SpellBuffs []SpellBuff `json:"spell_buffs,omitempty"`
	TempHP     int         `json:"temp_hp,omitempty"`
}

// MonsterInstance is a live monster in the current combat encounter
type MonsterInstance struct {
	TemplateID   string            `json:"template_id"` // ID from monster JSON
	InstanceID   string            `json:"instance_id"` // Unique per-combat ID ("goblin", "goblin#2", …)
	Name         string            `json:"name"`
	CurrentHP    int               `json:"current_hp"`
	MaxHP        int               `json:"max_hp"`
	ArmorClass   int               `json:"armor_class"`
	Initiative   int               `json:"initiative"`
	Conditions   []CombatCondition `json:"conditions"`
	IsAlive      bool              `json:"is_alive"`
	ReactionUsed bool              `json:"reaction_used"` // Reaction consumed this round (OA)
	Disengaged   bool              `json:"disengaged"`    // Monster used Disengage this turn
	Fled         bool              `json:"fled"`          // Escaped off the grid edge — out of the fight, no kill
	// WaitingOnDowned: it has stopped attacking a downed player and is standing
	// over them (said once, so the log doesn't repeat it every round).
	WaitingOnDowned bool `json:"waiting_on_downed,omitempty"`
	Surprised       bool `json:"surprised,omitempty"` // Caught unaware by a sneak attack: loses its first turn
	// Spent counts uses of each limited action this fight (recharge, uses,
	// once per combat), by action name; a recharge action at 0 is ready.
	Spent map[string]int `json:"spent,omitempty"`
	// RegenBlocked: it took damage that stops its regeneration next turn.
	RegenBlocked bool `json:"regen_blocked,omitempty"`
	// MovedThisTurn is how many cells it moved this turn (a charge needs some);
	// OncePerTurnUsed: its once-per-turn extra damage is spent.
	MovedThisTurn   int      `json:"-"`
	OncePerTurnUsed bool     `json:"-"`
	Pos             Position `json:"pos"` // Grid cell
	// SpawnPos is set only for the opening response of an encounter when this
	// monster won initiative and moved before the player ever saw the board, so
	// the client can animate the step from where it appeared. Cleared via
	// combat.ClearSpawnPositions once the opening response has been built.
	SpawnPos *Position   `json:"-"`
	Data     MonsterData `json:"data"` // Full stat block
	// Threat is damage taken from each party member (by member id): monsters
	// favour whoever hurt them most, so a tank can hold their attention.
	Threat map[string]int `json:"-"`
	// HitTypes and HitCrit are what the damage being dealt to it right now
	// was (its types, a critical hit), for Undead Fortitude; Note is that
	// save's log line, picked up by whoever logs the hit.
	HitTypes []string `json:"-"`
	HitCrit  bool     `json:"-"`
	Note     string   `json:"-"`
}

// Active reports whether the monster is still a participant (alive and on the grid).
func (m *MonsterInstance) Active() bool {
	return m.IsAlive && !m.Fled
}

// PartyCombatant is one player (or future companion) in combat. A party fight
// has several; each request acts as one of them (CombatSession.Actor).
type PartyCombatant struct {
	Type               string            `json:"type"` // "player", future: "companion"
	ID                 string            `json:"id"`   // npub
	SaveID             string            `json:"save_id"`
	Name               string            `json:"name"` // the character's name
	IsPlayerControlled bool              `json:"is_player_controlled"`
	Pos                Position          `json:"pos"` // Grid cell
	CombatState        PlayerCombatState `json:"combat_state"`

	// Per-member tallies: each player earns and keeps their own.
	Fled           bool                `json:"fled,omitempty"`  // escaped the fight (out of it, keeps XP so far)
	Ended          bool                `json:"ended,omitempty"` // has collected their outcome (loot screen closed)
	XPEarned       int                 `json:"xp_earned"`
	Loot           []LootDrop          `json:"loot,omitempty"`
	LevelUpPending bool                `json:"level_up_pending"`
	AmmoUsed       int                 `json:"ammo_used"`
	DamageTaken    int                 `json:"damage_taken"` // this fight — caps healing XP (no overheal farming)
	Concentration  *ConcentrationState `json:"concentration,omitempty"`
}

// Standing reports whether the member is still up and in the fight.
func (p *PartyCombatant) Standing() bool {
	return !p.Fled && !p.CombatState.IsUnconscious
}

// InitiativeEntry records a combatant's position in the initiative order
type InitiativeEntry struct {
	ID         string `json:"id"`   // npub for player, instance_id for monster
	Type       string `json:"type"` // "player" or "monster"
	Name       string `json:"name"` // display name for the turn-order strip
	Initiative int    `json:"initiative"`
	DEXScore   int    `json:"dex_score"` // For tie-breaking
}

// ConcentrationState tracks a spell the player is concentrating on during combat.
// Taking damage forces a Constitution save to keep it; failing drops the linked
// ActiveEffect. Never persisted — it lives only inside the memory-only session.
type ConcentrationState struct {
	SpellID   string `json:"spell_id"`
	SpellName string `json:"spell_name"`
	EffectID  string `json:"effect_id"` // ActiveEffect to remove if concentration breaks ("" if none)
}

// CombatSession holds all in-memory state for an active combat encounter.
// This is NEVER written to the save file — it lives only in GameSession memory.
type CombatSession struct {
	Party            []PartyCombatant  `json:"party"`
	Monsters         []MonsterInstance `json:"monsters"`
	Initiative       []InitiativeEntry `json:"initiative"`
	CurrentTurnIndex int               `json:"current_turn_index"` // index into Initiative of whoever is acting
	Round            int               `json:"round"`              // increments each time the turn order wraps
	GridWidth        int               `json:"grid_width"`         // Sized by combatant count (combat.GridSizeFor)
	GridHeight       int               `json:"grid_height"`        // Sized by combatant count (combat.GridSizeFor)
	Log              []string          `json:"log"`
	EnvironmentID    string            `json:"environment_id"`
	Battlefield      string            `json:"battlefield,omitempty"` // terrain profile: "forest", "interior", "cellar", …
	Terrain          []string          `json:"terrain,omitempty"`     // row-major GridWidth×GridHeight terrain ids; "" = open ground
	IsSurprised      bool              `json:"is_surprised"`          // Party was surprised (every monster acts before the party in round 1)
	Phase            string            `json:"phase"`                 // "active", "loot", "victory", "defeat", "death_saves"

	// Actor is the party member the current request acts as (an index into
	// Party). Set per request by the API layer, and to a monster's target
	// during its turn. Always 0 in a solo fight.
	Actor int `json:"-"`
	// TurnDeadline (unix ms) ends a party member's turn: when it passes they
	// take the Dodge action. 0 in solo fights (no timer).
	TurnDeadline int64 `json:"turn_deadline,omitempty"`
	// Retreat: the leader called a retreat and it succeeded — everyone left.
	Retreated bool `json:"retreated,omitempty"`

	// Difficulty rates the fight against the player's level band at combat start
	// ("trivial"…"deadly", see encounter.Difficulty). Surfaced so the client can
	// warn on a fight that outclasses the player (M5 §22). Set once, memory-only.
	Difficulty string `json:"difficulty,omitempty"`
}

// PendingEncounter is an encounter whose monsters haven't noticed the player
// yet: the fight hasn't started, and the player chooses to sneak away, sneak
// attack, or approach (party-combat-plan §7). Server memory only.
type PendingEncounter struct {
	MonsterIDs    []string `json:"monster_ids"`
	EnvironmentID string   `json:"environment_id"`
}
