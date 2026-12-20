package combat

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	gamedata "pubkey-quest/cmd/server/api/data"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/types"
)

// ─── Class abilities (M5 §12) ────────────────────────────────────────────────
//
// Martial classes (barbarian/fighter/monk/rogue) spend a combat-scoped resource
// pool (Rage/Stamina/Ki/Cunning) on abilities via POST /api/combat/ability. The
// pool is seeded at combat start from class + level, regenerates during the fight
// (per turn / per hit taken / per crit — see class-resources.json), and is never
// persisted. Ability definitions (unlock level, cost, cooldown, scaling tiers)
// load from the migrated `abilities` table; the mechanical effect of each is a
// Go handler in abilityMechanics, keyed by ability id. Abilities without a handler
// return a graceful "not usable in combat yet" rather than a no-op button.

// classResourceCfg mirrors game-data/systems/class-resources.json for the four
// martial classes. Kept in Go so combat has no file dependency at runtime; the
// two must stay in sync (there are only four rows).
type classResourceCfg struct {
	Type        string
	Label       string
	Max         int    // fixed pool; 0 → use maxFormula
	MaxFormula  string // "wisdom_mod + level" (monk ki)
	PerTurn     int
	PerHitTaken int
	PerCrit     int
	StartAtMax  bool // combat_start "max" vs 0
}

var classResources = map[string]classResourceCfg{
	"fighter":   {Type: "stamina", Label: "Stamina", Max: 10, PerTurn: 2, StartAtMax: true},
	"barbarian": {Type: "rage", Label: "Rage", Max: 100, PerHitTaken: 10, StartAtMax: false},
	"monk":      {Type: "ki", Label: "Ki", MaxFormula: "wisdom_mod + level", PerTurn: 1, StartAtMax: true},
	"rogue":     {Type: "cunning", Label: "Cunning", Max: 10, PerTurn: 2, PerCrit: 1, StartAtMax: true},
}

// InitResourcePool seeds a martial class's combat resource pool on the player's
// combat state. Casters (no entry) get no pool. Called once at combat start.
func InitResourcePool(state *types.PlayerCombatState, class string, level int, stats map[string]interface{}) {
	cfg, ok := classResources[strings.ToLower(class)]
	if !ok {
		return // caster — surfaces mana instead, no ability pool
	}
	max := cfg.Max
	if cfg.MaxFormula == "wisdom_mod + level" {
		max = StatMod(GetStatFromMap(stats, "wisdom")) + level
		if max < 1 {
			max = 1
		}
	}
	cur := 0
	if cfg.StartAtMax {
		cur = max
	}
	state.Resource = &types.ResourcePool{
		Type: cfg.Type, Label: cfg.Label, Current: cur, Max: max,
		PerTurn: cfg.PerTurn, PerHitTaken: cfg.PerHitTaken, PerCrit: cfg.PerCrit,
	}
}

// growResourcePool raises a pool's max by pct percent (at least 1), and a pool
// that starts full starts at the new max: alexandrite's Heart of Change.
func growResourcePool(p *types.ResourcePool, pct int) {
	if p == nil || pct <= 0 {
		return
	}
	full := p.Current == p.Max
	p.Max += max(1, p.Max*pct/100)
	if full {
		p.Current = p.Max
	}
}

// regenResource adds to a pool, clamped to its max. Nil-safe.
func regenResource(p *types.ResourcePool, amount int) {
	if p == nil || amount <= 0 {
		return
	}
	p.Current += amount
	if p.Current > p.Max {
		p.Current = p.Max
	}
}

// tickPlayerAbilities runs at the end of the player's turn: per-turn resource
// regen, the rage duration countdown (rage clears when it hits 0), and Rally's
// and Indomitable's heals. Returns
// log lines for anything the player should see.
func tickPlayerAbilities(state *types.PlayerCombatState) []string {
	var log []string
	if state.Resource != nil {
		regenResource(state.Resource, state.Resource.PerTurn)
	}
	if state.RageTurnsLeft > 0 {
		state.RageTurnsLeft--
		if state.RageTurnsLeft == 0 {
			state.RageDamageBonusPct = 0
			state.RageResistPct = 0
			log = append(log, "  Your rage subsides.")
		}
	}
	return append(log, abilityTurnEnd(state)...)
}

// consumePlayerAction marks the player's action as spent — unless an Action Surge
// / Flurry granted an extra action, in which case it burns one of those and leaves
// the action available so the next attack still lands this turn.
func consumePlayerAction(state *types.PlayerCombatState) {
	if state.ExtraActions > 0 {
		state.ExtraActions--
		return
	}
	state.ActionUsed = true
}

// applyPlayerDamageRiders folds the ability-driven damage riders into a weapon
// hit: barbarian rage's % bonus and the rogue's readied Sneak Attack dice (once,
// consumed on the first hit). Returns the modified damage and log lines.
func applyPlayerDamageRiders(state *types.PlayerCombatState, dmg int, isCrit bool) (int, []string) {
	var log []string
	base := dmg
	for _, b := range []struct {
		on   bool
		pct  int
		line string
	}{
		{state.RageTurnsLeft > 0, state.RageDamageBonusPct, "  🪓 Rage +%d damage."},
		{state.BerserkTurns > 0, state.BerserkDamagePct, "  🪓 Berserker Mode +%d damage."},
		{state.RallyTurns > 0, state.RallyDamagePct, "  ⚑ Rally +%d damage."},
		{state.IndomitableTurns > 0, state.IndomitableDamagePct, "  ⚑ Indomitable +%d damage."},
	} {
		if bonus := base * b.pct / 100; b.on && bonus > 0 {
			dmg += bonus
			log = append(log, fmt.Sprintf(b.line, bonus))
		}
	}
	if state.PendingSneakDice != "" {
		sneak := RollDice(state.PendingSneakDice, isCrit)
		dmg += sneak
		log = append(log, sfx.Tag(fmt.Sprintf("  🗡️ Sneak Attack +%d (%s).", sneak, state.PendingSneakDice), sfx.SneakAttack))
		state.PendingSneakDice = "" // consumed on the first hit of the turn
	}
	return dmg, log
}

// ─── Ability definitions loaded from the DB ──────────────────────────────────

type abilityTier struct {
	MinLevel     int  `json:"min_level"`
	MaxLevel     int  `json:"max_level"`
	OverrideCost *int `json:"override_cost"`
	// OverrideCooldown raises a once-per-combat / once-per-day ability's uses
	// at this tier ("usable twice").
	OverrideCooldown *int `json:"override_cooldown"`
}

type abilityDef struct {
	ID           string
	Name         string
	Class        string
	UnlockLevel  int
	ResourceCost int
	Cooldown     string
	Tiers        []abilityTier
}

// loadAbility reads one ability (with its scaling tiers) from the abilities table.
func loadAbility(db *sql.DB, id string) (*abilityDef, error) {
	var a abilityDef
	var props string
	err := db.QueryRow(
		"SELECT id, name, class, unlock_level, resource_cost, COALESCE(cooldown, ''), COALESCE(properties, '') FROM abilities WHERE id = ?",
		id,
	).Scan(&a.ID, &a.Name, &a.Class, &a.UnlockLevel, &a.ResourceCost, &a.Cooldown, &props)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("unknown ability %q", id)
	}
	if err != nil {
		return nil, fmt.Errorf("loadAbility %s: %w", id, err)
	}
	if props != "" {
		var full struct {
			Tiers []abilityTier `json:"scaling_tiers"`
		}
		if json.Unmarshal([]byte(props), &full) == nil {
			a.Tiers = full.Tiers
		}
	}
	return &a, nil
}

// tierIndexFor returns the 0-based index of the scaling tier that applies at the
// given level (clamped to the last tier once the character is past all bands).
func tierIndexFor(a *abilityDef, level int) int {
	for i, t := range a.Tiers {
		if level >= t.MinLevel && level <= t.MaxLevel {
			return i
		}
	}
	if len(a.Tiers) > 0 {
		return len(a.Tiers) - 1
	}
	return 0
}

// clampIdx keeps a tier index inside a magnitude table.
func clampIdx(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

// ─── Ability mechanics ───────────────────────────────────────────────────────

// abilityCtx is what an ability's mechanic works with: the fight, the member
// using it (the actor), their save and level, the scaling tier that applies,
// and the foe they aimed at (targetID; "" = the nearest).
type abilityCtx struct {
	db          *sql.DB
	cs          *types.CombatSession
	me          *types.PartyCombatant
	state       *types.PlayerCombatState
	save        *types.SaveFile
	level, tier int
	targetID    string
	advancement []types.AdvancementEntry
}

// target is the foe the ability is aimed at.
func (c *abilityCtx) target() (*types.MonsterInstance, error) {
	return ResolveTarget(c.cs, c.targetID)
}

// attack makes the ability's weapon attack with the main hand (strike adds the
// ability's riders). It spends the action itself.
func (c *abilityCtx) attack(strike *abilityStrike) ([]string, error) {
	return playerAttack(c.db, c.cs, c.save, c.targetID, "mainHand", "main", false, c.advancement, strike)
}

// abilityMechanic is the combat effect of an ability. action is its cost in
// the turn's economy: "action", "bonus", "reaction", "attack" (it is a weapon
// attack, which spends the action itself) or "" (free). apply changes the
// fight and returns log lines; an error leaves the fight as it was.
type abilityMechanic struct {
	action string
	apply  func(c *abilityCtx) ([]string, error)
}

// abilityMechanics holds every martial ability the engine runs, keyed by id.
// Every entry maps to real combat state so no button is a no-op.
var abilityMechanics = map[string]abilityMechanic{
	// ── Barbarian ──
	"enter-rage": {action: "bonus", apply: func(c *abilityCtx) ([]string, error) {
		i := clampIdx(c.tier, 4)
		dmg := []int{50, 60, 75, 100}[i]
		resist := []int{25, 35, 45, 50}[i]
		turns := []int{4, 5, 6, 8}[i]
		c.state.RageDamageBonusPct = dmg
		c.state.RageResistPct = resist
		c.state.RageTurnsLeft = turns
		return []string{fmt.Sprintf("  You fly into a rage — +%d%% damage, -%d%% damage taken for %d turns.", dmg, resist, turns)}, nil
	}},
	// The roar carries across the whole battlefield: every enemy still in the
	// fight makes its own WIS save.
	"intimidating-roar": {action: "action", apply: func(c *abilityCtx) ([]string, error) {
		foes := activeMonsters(c.cs)
		if len(foes) == 0 {
			return []string{"  You roar, but there's nothing left to frighten."}, nil
		}
		dc := 8 + proficiencyBonus(c.level) + StatMod(GetStatFromMap(effectiveStats(c.save), "strength"))
		rounds := []int{2, 2, 3, 3}[clampIdx(c.tier, 4)]
		log := []string{"  You roar!"}
		for _, m := range foes {
			total := monsterSaveTotal(m, "wisdom")
			if total >= dc {
				log = append(log, fmt.Sprintf("  %s holds its nerve (WIS save %d vs DC %d).", m.Name, total, dc))
				continue
			}
			ApplyCondition(&m.Conditions, types.CombatCondition{Name: "frightened", DurationRounds: rounds})
			log = append(log, fmt.Sprintf("  ✘ %s is frightened for %d rounds (WIS save %d vs DC %d).", m.Name, rounds, total, dc))
		}
		return log, nil
	}},
	"reckless-attack": {action: "attack", apply: recklessAttack},
	"savage-leap":     {action: "action", apply: savageLeap},
	"berserker-mode":  {action: "bonus", apply: berserkerMode},

	// ── Fighter ──
	"second-wind": {action: "bonus", apply: func(c *abilityCtx) ([]string, error) {
		i := clampIdx(c.tier, 4)
		pct := []int{25, 40, 60, 80}[i]
		heal := max(c.state.MaxHP*pct/100, 1)
		before := c.state.CurrentHP
		c.state.CurrentHP = min(c.state.CurrentHP+heal, c.state.MaxHP)
		log := []string{fmt.Sprintf("  You catch your breath and recover %d HP.", c.state.CurrentHP-before)}
		if i >= 2 && len(c.state.Conditions) > 0 { // t3+: shrug off a debuff
			removed := c.state.Conditions[0].Name
			c.state.Conditions = c.state.Conditions[1:]
			log = append(log, fmt.Sprintf("  You shrug off %s.", removed))
		}
		return log, nil
	}},
	"action-surge": {action: "", apply: func(c *abilityCtx) ([]string, error) {
		extra := []int{1, 1, 2, 2}[clampIdx(c.tier, 4)]
		c.state.ExtraActions += extra
		return []string{fmt.Sprintf("  You surge with energy — %d extra action(s) this turn.", extra)}, nil
	}},
	"power-strike":   {action: "attack", apply: powerStrike},
	"disarming-blow": {action: "attack", apply: disarmingBlow},
	"rally":          {action: "bonus", apply: rally},
	"indomitable":    {action: "", apply: indomitable},

	// ── Monk ──
	"flurry-of-blows": {action: "bonus", apply: func(c *abilityCtx) ([]string, error) {
		extra := []int{1, 2, 3, 4}[clampIdx(c.tier, 4)]
		c.state.ExtraActions += extra
		return []string{fmt.Sprintf("  A flurry of blows — %d extra strike(s) this turn.", extra)}, nil
	}},
	"patient-defense": {action: "bonus", apply: func(c *abilityCtx) ([]string, error) {
		c.state.Dodging = true
		return []string{"  You take a patient, defensive stance — attacks against you have disadvantage."}, nil
	}},
	"stunning-strike":  {action: "attack", apply: stunningStrike},
	"step-of-the-wind": {action: "bonus", apply: stepOfTheWind},
	"deflect-missiles": {action: "reaction", apply: deflectMissiles},
	"quivering-palm":   {action: "action", apply: quiveringPalm},

	// ── Rogue ──
	"sneak-attack": {action: "", apply: func(c *abilityCtx) ([]string, error) {
		dice := []string{"2d6", "4d6", "6d6", "10d6"}[clampIdx(c.tier, 4)]
		c.state.PendingSneakDice = dice
		return []string{fmt.Sprintf("  You ready a sneak attack — your next hit deals +%s.", dice)}, nil
	}},
	"shadow-step": {action: "bonus", apply: func(c *abilityCtx) ([]string, error) {
		c.state.Disengaged = true
		c.state.Dodging = true
		return []string{"  You melt into the shadows — no opportunity attacks, and strikes against you have disadvantage."}, nil
	}},
	"hide-in-shadows": {action: "bonus", apply: hideInShadows},
	"poison-blade":    {action: "bonus", apply: poisonBlade},
	"assassinate":     {action: "attack", apply: assassinate},
}

// ProcessPlayerAbility resolves the acting member activating a class ability
// during combat. targetID names the foe a targeted ability is aimed at ("" =
// the nearest). Validates class / unlock level / uses left / resource / action
// economy, applies the ability's mechanic, then spends the resource. Does NOT
// run the monsters' turns — the caller ends the turn (surge/flurry leave the
// action open on purpose).
func ProcessPlayerAbility(db *sql.DB, cs *types.CombatSession, save *types.SaveFile, abilityID, targetID string, advancement []types.AdvancementEntry) ([]string, error) {
	a, err := loadAbility(db, abilityID)
	if err != nil {
		return nil, err
	}
	return useAbility(db, cs, save, a, character.GetLevelFromXP(save.Experience, advancement), targetID, advancement)
}

// usesAllowed is how many times a limited ability can be used (per fight or
// per day) at the given tier: once, unless the tier says otherwise.
func usesAllowed(a *abilityDef, tierIdx int) int {
	if len(a.Tiers) > 0 {
		if n := a.Tiers[clampIdx(tierIdx, len(a.Tiers))].OverrideCooldown; n != nil && *n > 0 {
			return *n
		}
	}
	return 1
}

// timesWord says a use count for an error message.
func timesWord(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

// useAbility is ProcessPlayerAbility with the ability already loaded and the
// user's level known.
func useAbility(db *sql.DB, cs *types.CombatSession, save *types.SaveFile, a *abilityDef, level int, targetID string, advancement []types.AdvancementEntry) ([]string, error) {
	if cs.Phase != "active" {
		return nil, fmt.Errorf("cannot use ability: combat phase is %q", cs.Phase)
	}
	if len(cs.Party) == 0 {
		return nil, fmt.Errorf("no player in combat")
	}
	me := actor(cs)
	state := &me.CombatState
	if IsIncapacitated(state.Conditions) {
		return nil, fmt.Errorf("you are %s and can't act", incapacitatingConditionName(state.Conditions))
	}
	if !strings.EqualFold(a.Class, save.Class) {
		return nil, fmt.Errorf("%s is a %s ability — your class can't use it", a.Name, a.Class)
	}
	if level < a.UnlockLevel {
		return nil, fmt.Errorf("%s unlocks at level %d", a.Name, a.UnlockLevel)
	}
	mech, ok := abilityMechanics[a.ID]
	if !ok {
		if passiveAbilities[a.ID] {
			return nil, fmt.Errorf("%s works on its own — there's nothing to activate", a.Name)
		}
		return nil, fmt.Errorf("%s isn't usable in combat yet", a.Name)
	}

	tierIdx := tierIndexFor(a, level)
	allowed := usesAllowed(a, tierIdx)
	switch a.Cooldown {
	case "once_per_combat":
		if countFold(state.AbilitiesUsed, a.ID) >= allowed {
			return nil, fmt.Errorf("%s can only be used %s per fight", a.Name, timesWord(allowed))
		}
	case "once_per_day":
		if save.Limits.AbilityUses(a.ID, save.CurrentDay) >= allowed {
			return nil, fmt.Errorf("%s can only be used %s a day — it comes back tomorrow", a.Name, timesWord(allowed))
		}
	}

	// Action economy — check before spending anything.
	switch mech.action {
	case "action", "attack":
		if state.ActionUsed && state.ExtraActions == 0 {
			return nil, fmt.Errorf("you've already taken your action this turn")
		}
	case "bonus":
		if state.BonusActionUsed {
			return nil, fmt.Errorf("you've already used your bonus action this turn")
		}
	case "reaction":
		if state.ReactionUsed {
			return nil, fmt.Errorf("you've already used your reaction this round")
		}
	}

	// Resource cost (tier can override).
	cost := a.ResourceCost
	if len(a.Tiers) > 0 && a.Tiers[clampIdx(tierIdx, len(a.Tiers))].OverrideCost != nil {
		cost = *a.Tiers[clampIdx(tierIdx, len(a.Tiers))].OverrideCost
	}
	if state.Resource == nil {
		return nil, fmt.Errorf("your class has no ability resource")
	}
	if state.Resource.Current < cost {
		return nil, fmt.Errorf("not enough %s (%d/%d needed)", state.Resource.Label, state.Resource.Current, cost)
	}

	// Apply, then spend. A mechanic that fails (out of reach, no line of
	// sight) leaves the fighter as they were.
	before := *state
	c := &abilityCtx{db: db, cs: cs, me: me, state: state, save: save, level: level, tier: tierIdx, targetID: targetID, advancement: advancement}
	lines, err := mech.apply(c)
	if err != nil {
		*state = before
		return nil, err
	}
	log := append([]string{sfx.Tag(fmt.Sprintf("✦ %s!", a.Name), abilityCue(a.ID, state.Resource.Type, lines))}, lines...)

	state.Resource.Current = max(state.Resource.Current-cost, 0)
	switch a.Cooldown {
	case "once_per_combat":
		state.AbilitiesUsed = append(state.AbilitiesUsed, a.ID)
		if countFold(state.AbilitiesUsed, a.ID) >= allowed {
			state.AbilitiesSpent = append(state.AbilitiesSpent, a.ID)
		}
	case "once_per_day":
		save.Lim().UseAbility(a.ID, save.CurrentDay)
		if save.Limits.AbilityUses(a.ID, save.CurrentDay) >= allowed {
			state.AbilitiesSpent = append(state.AbilitiesSpent, a.ID)
		}
	}
	switch mech.action {
	case "action":
		consumePlayerAction(state)
	case "bonus":
		state.BonusActionUsed = true
	case "reaction":
		state.ReactionUsed = true
	}
	return log, nil
}

// seedSpentAbilities marks the once-per-day abilities a fighter has already
// used up today, as a fight starts.
func seedSpentAbilities(db *sql.DB, state *types.PlayerCombatState, save *types.SaveFile, level int) {
	if db == nil || save.Limits == nil {
		return
	}
	for id := range save.Limits.Abilities {
		a, err := loadAbility(db, id)
		if err != nil || a.Cooldown != "once_per_day" {
			continue
		}
		if save.Limits.AbilityUses(id, save.CurrentDay) >= usesAllowed(a, tierIndexFor(a, level)) {
			state.AbilitiesSpent = append(state.AbilitiesSpent, id)
		}
	}
}

// countFold counts how often s appears in the list (case-insensitive).
func countFold(list []string, s string) int {
	n := 0
	for _, v := range list {
		if strings.EqualFold(v, s) {
			n++
		}
	}
	return n
}

// containsString reports whether s is in the slice (case-insensitive).
func containsString(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// passiveAbilities are the passives the engine runs on its own.
var passiveAbilities = map[string]bool{"blood-frenzy": true, "evasion": true}

// AbilityWorks: the game has the ability's mechanics (a combat button in
// abilityMechanics, or a passive that fires).
func AbilityWorks(id string) bool {
	_, ok := abilityMechanics[id]
	return ok || passiveAbilities[id]
}

func init() { gamedata.AbilityWorks = AbilityWorks }

// bloodFrenzy is the barbarian's passive (abilities/barbarian/blood-frenzy.json):
// a kill heals the one who made it (20/30/40/50% of max HP by tier), and from
// tier 2 a rage burns on (+2/+3 turns; at 20 it lasts the fight) with Rage
// points back (+20/+30 from tier 3).
func bloodFrenzy(cs *types.CombatSession, save *types.SaveFile, advancement []types.AdvancementEntry) []string {
	killer := actor(cs)
	if killer == nil {
		return nil
	}
	ks := saveOf(killer, nil)
	if ks == nil {
		ks = save
	}
	if ks == nil || !strings.EqualFold(ks.Class, "barbarian") {
		return nil
	}
	state := &killer.CombatState
	if state.CurrentHP <= 0 {
		return nil
	}
	level := character.GetLevelFromXP(ks.Experience, advancement)
	if level < 8 {
		return nil
	}
	i := 0
	switch {
	case level >= 20:
		i = 3
	case level >= 16:
		i = 2
	case level >= 12:
		i = 1
	}
	pct := []int{20, 30, 40, 50}[i]
	heal := state.MaxHP * pct / 100
	before := state.CurrentHP
	state.CurrentHP += heal
	if state.CurrentHP > state.MaxHP {
		state.CurrentHP = state.MaxHP
	}
	var log []string
	if got := state.CurrentHP - before; got > 0 {
		log = append(log, fmt.Sprintf("  🩸 Blood Frenzy: +%d HP.", got))
	}
	if state.RageTurnsLeft > 0 {
		if more := []int{0, 2, 3, 99}[i]; more > 0 {
			state.RageTurnsLeft += more
			log = append(log, "  🩸 Your rage burns on.")
		}
	}
	if pts := []int{0, 0, 20, 30}[i]; pts > 0 && state.Resource != nil {
		regenResource(state.Resource, pts)
	}
	return log
}
