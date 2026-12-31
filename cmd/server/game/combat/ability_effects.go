package combat

import (
	"fmt"
	"math/rand"
	"strings"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/types"
)

// ─── Martial abilities past the alpha set ────────────────────────────────────
//
// The mechanics behind the abilities in game-data/systems/abilities/<class>/,
// following each tier's summary. Abilities that strike ("attack" in
// abilityMechanics) make an ordinary weapon attack through playerAttack with
// an abilityStrike riding it, so range, sight, advantage and conditions all
// apply as for any swing. Lasting effects live on types.PlayerCombatState and
// are shown by AbilityBuffs; the hooks below are called from the attack, damage
// and turn code.

// abilityStrike is what a class ability adds to the weapon attack it makes.
type abilityStrike struct {
	name        string
	damagePct   int  // the hit's weapon damage becomes this % (0 = unchanged)
	ignoreArmor bool // rolled against AC 10: armour doesn't turn it
	cleave      bool // the blow carries on into another foe beside you
	executePct  int  // a foe below this % of its max HP dies on the hit

	disarmPct, disarmRounds int // the hit disarms: −pct% damage for rounds (0 = the fight)

	stunRounds, stunDC, stunTakenPct int // the hit stuns unless the foe makes a CON save
	stunThenSkip                     bool
}

// advancementNow loads the XP table for hooks that aren't handed it. Tests
// replace it; with no database it is nil (everyone is level 1).
var advancementNow = func() []types.AdvancementEntry {
	db := serverdb.GetDB()
	if db == nil {
		return nil
	}
	adv, _ := character.LoadAdvancement(db)
	return adv
}

// kiDC is a monk's save DC: 8 + proficiency + Wisdom modifier.
func kiDC(save *types.SaveFile, level int) int {
	return 8 + proficiencyBonus(level) + StatMod(GetStatFromMap(effectiveStats(save), "wisdom"))
}

// typedDamage applies a monster's immunity, vulnerability or resistance to a
// flat amount of damage of one type.
func typedDamage(m *types.MonsterInstance, dtype string, n int) int {
	for _, t := range m.Data.DamageImmunities {
		if strings.EqualFold(t, dtype) {
			return 0
		}
	}
	for _, t := range m.Data.DamageVulnerabilities {
		if strings.EqualFold(t, dtype) {
			return n * 2
		}
	}
	for _, t := range m.Data.DamageResistances {
		if strings.EqualFold(t, dtype) {
			return n / 2
		}
	}
	return n
}

// heal restores HP to a fighter, up to their max; returns what it restored.
func heal(st *types.PlayerCombatState, n int) int {
	before := st.CurrentHP
	st.CurrentHP = min(st.CurrentHP+max(n, 0), st.MaxHP)
	return st.CurrentHP - before
}

// landingCell is the free cell next to m where a leap or a step through the
// wind sets the member down: the nearest one, or with crowd (a leap that hits
// everything around it) the one beside the most foes. Cells on fire are a
// last resort.
func landingCell(cs *types.CombatSession, me *types.PartyCombatant, m *types.MonsterInstance, crowd bool) (types.Position, bool) {
	var best types.Position
	bestScore := -1
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			p := types.Position{X: m.Pos.X + dx, Y: m.Pos.Y + dy}
			if (dx == 0 && dy == 0) || !passable(cs, p) || occupied(cs, p, me.ID) {
				continue
			}
			score := chebyshev(me.Pos, p)
			if crowd {
				for _, o := range activeMonsters(cs) {
					if chebyshev(p, o.Pos) <= 1 {
						score -= 50 // each foe in reach of the landing outweighs any distance
					}
				}
				score += 50 * len(cs.Monsters) // keep it positive
			}
			if dice, _, _ := hazardAt(cs, p); dice != "" {
				score += 1000
			}
			if bestScore < 0 || score < bestScore {
				best, bestScore = p, score
			}
		}
	}
	return best, bestScore >= 0
}

// mainHandDamage rolls the member's main-hand weapon damage against m (unarmed
// with nothing in hand), with its resistances and a magic weapon's own bonus.
func mainHandDamage(c *abilityCtx, m *types.MonsterInstance) int {
	item, unarmed, err := loadWeaponItem(c.db, c.save.Inventory, "mainhand")
	if err != nil {
		item, unarmed = nil, true
	}
	dmg := resolvePlayerDamage(item, effectiveStats(c.save), m, unarmed, isOffhandEmpty(c.save.Inventory), false, false)
	return dmg + weaponOwnDamage(c.state, m, types.WeaponKinds(item, false), sideWeaponType(item, unarmed))
}

// strikeMonster deals an ability's damage to m: HP, damage XP to the member,
// and a log line with the XP. Reports whether it dropped. The caller pays the
// kill (killRewards) and checks for victory.
func strikeMonster(c *abilityCtx, m *types.MonsterInstance, dmg int) ([]string, bool) {
	dealt := applyDamageToMonster(m, dmg)
	log := monsterNote(m)
	if xp := awardDamageXP(c.cs, m, dealt, c.save.TimeOfDay, c.level, c.advancement); xp > 0 {
		log = append(log, fmt.Sprintf("  +%d XP", xp))
	}
	return log, !m.IsAlive
}

// payKills pays each kill and checks for victory once.
func payKills(c *abilityCtx, kills []*types.MonsterInstance) []string {
	var log []string
	for _, m := range kills {
		log = append(log, killRewards(c.cs, m, c.save, c.advancement)...)
	}
	if len(kills) > 0 {
		log = append(log, checkVictory(c.cs)...)
	}
	return log
}

// ─── Barbarian ───────────────────────────────────────────────────────────────

// recklessAttack: an attack that lands as a critical hit (×3 from tier 2, ×4
// at tier 4; tiers 3–4 bank more auto-crits for later swings), paid for with
// extra damage taken until your next turn.
func recklessAttack(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 4)
	c.state.AutoCrits = max(c.state.AutoCrits, []int{1, 1, 2, 3}[i])
	c.state.CritMultiplier = max(c.state.CritMultiplier, []int{2, 3, 3, 4}[i])
	log, err := c.attack(nil)
	if err != nil {
		return nil, err
	}
	if v := []int{50, 30, 20, 0}[i]; v > 0 {
		c.state.VulnerablePct = max(c.state.VulnerablePct, v)
		log = append(log, fmt.Sprintf("  You've left yourself open — +%d%% damage taken until your next turn.", v))
	}
	if c.state.AutoCrits > 0 {
		log = append(log, fmt.Sprintf("  %d more reckless critical(s) to come.", c.state.AutoCrits))
	}
	return log, nil
}

// savageLeap: leap to the foe and crash down with the main-hand weapon (no
// roll): 100% of its damage; from tier 2 every foe beside the landing takes
// 150/200/250%, knocked prone from tier 3 and stunned for a turn at tier 4.
func savageLeap(c *abilityCtx) ([]string, error) {
	m, err := c.target()
	if err != nil {
		return nil, err
	}
	if visible, _ := Sight(c.cs, c.me.Pos, m.Pos); !visible {
		return nil, fmt.Errorf("you can't see %s to leap at it", m.Name)
	}
	cell, ok := landingCell(c.cs, c.me, m, c.tier >= 1)
	if !ok {
		return nil, fmt.Errorf("there's nowhere to land beside %s", m.Name)
	}
	i := clampIdx(c.tier, 4)
	pct := []int{100, 150, 200, 250}[i]
	c.me.Pos = cell
	log := []string{fmt.Sprintf("  You leap at %s and crash down!", m.Name)}

	hit := []*types.MonsterInstance{m}
	if i >= 1 {
		hit = nil
		for _, o := range activeMonsters(c.cs) {
			if chebyshev(cell, o.Pos) <= 1 {
				hit = append(hit, o)
			}
		}
	}
	var kills []*types.MonsterInstance
	for _, o := range hit {
		dmg := mainHandDamage(c, o) * pct / 100
		dmg += dmg * damageBonusPct(c.state) / 100
		log = append(log, fmt.Sprintf("  %s takes %d damage (%d%% weapon damage).", o.Name, dmg, pct))
		xpLog, dead := strikeMonster(c, o, dmg)
		log = append(log, xpLog...)
		if dead {
			kills = append(kills, o)
			continue
		}
		if i >= 2 && !containsFold(o.Data.ConditionImmunities, "prone") {
			ApplyCondition(&o.Conditions, types.CombatCondition{Name: "prone", DurationRounds: 1, Source: "savage-leap"})
			log = append(log, fmt.Sprintf("  %s is knocked prone.", o.Name))
		}
		if i >= 3 && !containsFold(o.Data.ConditionImmunities, "stunned") {
			ApplyCondition(&o.Conditions, types.CombatCondition{Name: "stunned", DurationRounds: 1, Source: "savage-leap"})
			log = append(log, fmt.Sprintf("  %s is stunned.", o.Name))
		}
	}
	return append(log, payKills(c, kills)...), nil
}

// berserkerMode: a huge damage bonus and a few turns in which nothing drops
// you below 1 HP; from tier 2 each hit heals, at tier 3 crowd control can't
// take hold (and what's on you breaks).
func berserkerMode(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 3)
	c.state.BerserkTurns = []int{4, 5, 6}[i]
	c.state.BerserkDamagePct = []int{100, 125, 150}[i]
	c.state.BerserkHealPerHit = []int{0, 10, 15}[i]
	c.state.BerserkCCImmune = i >= 2
	log := []string{fmt.Sprintf("  You go berserk — +%d%% damage, and nothing will put you down for %d turns.", c.state.BerserkDamagePct, c.state.BerserkTurns)}
	if c.state.BerserkCCImmune {
		var broke []string
		kept := c.state.Conditions[:0]
		for _, cond := range c.state.Conditions {
			if crowdControl[strings.ToLower(cond.Name)] {
				broke = append(broke, cond.Name)
				continue
			}
			kept = append(kept, cond)
		}
		c.state.Conditions = kept
		if len(broke) > 0 {
			log = append(log, fmt.Sprintf("  You break free: no longer %s.", strings.Join(broke, ", ")))
		}
	}
	return log, nil
}

// crowdControl are the conditions Berserker Mode's top tier shrugs off.
var crowdControl = map[string]bool{
	"stunned": true, "paralyzed": true, "frightened": true, "charmed": true,
	"restrained": true, "grappled": true, "prone": true,
}

// ccImmune reports whether a condition can't take hold on the fighter.
func ccImmune(st *types.PlayerCombatState, cond string) bool {
	return st.BerserkTurns > 0 && st.BerserkCCImmune && crowdControl[strings.ToLower(cond)]
}

// ─── Fighter ─────────────────────────────────────────────────────────────────

// powerStrike: an attack for 150/200/250/300% damage; from tier 3 it ignores
// armour, at tier 4 it cleaves into a second foe beside you.
func powerStrike(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 4)
	return c.attack(&abilityStrike{
		name:        "Power Strike",
		damagePct:   []int{150, 200, 250, 300}[i],
		ignoreArmor: i >= 2,
		cleave:      i >= 3,
	})
}

// disarmingBlow: an attack whose hit knocks the foe's weapon away: −50% damage
// for 2 turns, −60% for 3, and at tier 3 −75% and you keep the weapon, so it
// fights bare-handed for the rest of the fight.
func disarmingBlow(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 3)
	return c.attack(&abilityStrike{
		name:         "Disarming Blow",
		disarmPct:    []int{50, 60, 75}[i],
		disarmRounds: []int{2, 3, 0}[i],
	})
}

// rally: a heal of 10/15/20% of max HP at the end of each of your next 3/4/5
// turns (this one included); at tier 3, +20% damage while it lasts.
func rally(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 3)
	c.state.RallyTurns = []int{3, 4, 5}[i]
	c.state.RallyHealPct = []int{10, 15, 20}[i]
	c.state.RallyDamagePct = []int{0, 0, 20}[i]
	line := fmt.Sprintf("  You rally — %d%% of your max HP back at the end of each of your next %d turns", c.state.RallyHealPct, c.state.RallyTurns)
	if c.state.RallyDamagePct > 0 {
		line += fmt.Sprintf(", +%d%% damage", c.state.RallyDamagePct)
	}
	return []string{line + "."}, nil
}

// indomitable: you can't drop below 1 HP for 2/3/4 turns; from tier 2 you heal
// 5% (10% at tier 3) at the end of each of your turns, and at tier 3 deal
// double damage.
func indomitable(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 3)
	c.state.IndomitableTurns = []int{2, 3, 4}[i]
	c.state.IndomitableHealPct = []int{0, 5, 10}[i]
	c.state.IndomitableDamagePct = []int{0, 0, 100}[i]
	return []string{fmt.Sprintf("  You refuse to fall — nothing will put you down for %d turns.", c.state.IndomitableTurns)}, nil
}

// ─── Monk ────────────────────────────────────────────────────────────────────

// stunningStrike: an attack whose hit stuns the foe for 1/2/2/3 turns unless
// it makes a Constitution save; from tier 3 it takes double damage from blows
// while stunned (triple at tier 4, which also leaves it dazed a turn after).
func stunningStrike(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 4)
	return c.attack(&abilityStrike{
		name:         "Stunning Strike",
		stunRounds:   []int{1, 2, 2, 3}[i],
		stunDC:       kiDC(c.save, c.level),
		stunTakenPct: []int{0, 0, 100, 200}[i],
		stunThenSkip: i >= 3,
	})
}

// stepOfTheWind: vanish and reappear beside the chosen foe (no opportunity
// attacks this turn); from tier 2 the next attack deals +50% (+100% and a
// crit at tier 3; the next two at +150% with crits at tier 4).
func stepOfTheWind(c *abilityCtx) ([]string, error) {
	m, err := c.target()
	if err != nil {
		return nil, err
	}
	cell, ok := landingCell(c.cs, c.me, m, false)
	if !ok {
		return nil, fmt.Errorf("there's no room beside %s", m.Name)
	}
	i := clampIdx(c.tier, 4)
	c.me.Pos = cell
	c.state.Disengaged = true
	log := []string{fmt.Sprintf("  You step through the wind and appear beside %s.", m.Name)}
	if n := []int{0, 1, 1, 2}[i]; n > 0 {
		c.state.WindStrikes = n
		c.state.WindDamagePct = []int{0, 50, 100, 150}[i]
		c.state.WindAutoCrit = i >= 2
		log = append(log, fmt.Sprintf("  Your next %d attack(s) deal +%d%% damage%s.", n, c.state.WindDamagePct,
			map[bool]string{true: " and land as critical hits", false: ""}[c.state.WindAutoCrit]))
	}
	return log, nil
}

// deflectMissiles: ready your reaction until your next turn. The first ranged
// attack that hits you is caught and thrown back for 150% of its damage (200%
// at 2 foes; at tier 3 any attack, 300% at every foe).
func deflectMissiles(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 3)
	c.state.DeflectReady = true
	c.state.DeflectPct = []int{150, 200, 300}[i]
	c.state.DeflectTargets = []int{1, 2, 0}[i]
	c.state.DeflectAny = i >= 2
	what := "missile"
	if c.state.DeflectAny {
		what = "blow"
	}
	return []string{fmt.Sprintf("  You watch for the next %s — you'll catch it and send it back.", what)}, nil
}

// quiveringPalm: touch a foe and set vibrations in it. After 3 of your turns
// (2 from tier 2) it makes a Constitution save: 300/500/800 damage on a
// failure, 10d10 on a success. At tier 3 a foe under 30% HP dies at the touch.
func quiveringPalm(c *abilityCtx) ([]string, error) {
	m, err := c.target()
	if err != nil {
		return nil, err
	}
	if r := rangeTo(c.cs, m); r > 1 {
		return nil, fmt.Errorf("Quivering Palm takes a touch — get next to %s", m.Name)
	}
	i := clampIdx(c.tier, 3)
	if i >= 2 && m.CurrentHP*100 < m.MaxHP*30 {
		log := []string{fmt.Sprintf("  Your palm stops %s's heart.", m.Name)}
		xpLog, dead := strikeMonster(c, m, m.CurrentHP)
		log = append(log, xpLog...)
		if dead {
			log = append(log, payKills(c, []*types.MonsterInstance{m})...)
		}
		return log, nil
	}
	mark := types.PalmMark{MonsterID: m.InstanceID, Turns: []int{3, 2, 2}[i], Damage: []int{300, 500, 800}[i], DC: kiDC(c.save, c.level)}
	palms := c.state.Palms[:0]
	for _, p := range c.state.Palms {
		if p.MonsterID != m.InstanceID {
			palms = append(palms, p)
		}
	}
	c.state.Palms = append(palms, mark)
	ApplyCondition(&m.Conditions, types.CombatCondition{Name: "quivering", DurationRounds: -1, Source: "quivering-palm", CasterID: c.me.ID})
	return []string{fmt.Sprintf("  You touch %s — the vibrations will tear through it in %d turns.", m.Name, mark.Turns)}, nil
}

// tickPalms counts the member's Quivering Palms down at the start of their
// turn and sets off the ones that are due.
func tickPalms(cs *types.CombatSession, me *types.PartyCombatant, save *types.SaveFile) []string {
	st := &me.CombatState
	var log []string
	kept := st.Palms[:0]
	for _, p := range st.Palms {
		m := FindMonster(cs, p.MonsterID)
		if m == nil || !m.Active() {
			continue
		}
		p.Turns--
		if p.Turns > 0 {
			kept = append(kept, p)
			continue
		}
		RemoveCondition(&m.Conditions, "quivering")
		total := monsterSaveTotal(m, "constitution")
		dmg := p.Damage
		if total >= p.DC {
			dmg = RollDice("10d10", false)
			log = append(log, fmt.Sprintf("  💥 Quivering Palm: %s shudders but holds together (CON save %d vs DC %d) — %d damage.", m.Name, total, p.DC, dmg))
		} else {
			log = append(log, fmt.Sprintf("  💥 Quivering Palm: the vibrations tear through %s (CON save %d vs DC %d) — %d damage!", m.Name, total, p.DC, dmg))
		}
		log = append(log, spellDamageToMonster(cs, me, save, m, dmg)...)
	}
	st.Palms = kept
	return log
}

// deflectAttack catches a monster's attack that hit a member with Deflect
// Missiles ready: no damage to them, and dmg×pct thrown back. Returns false
// when the stance doesn't cover this attack.
func deflectAttack(cs *types.CombatSession, target *types.PartyCombatant, save *types.SaveFile, m *types.MonsterInstance, action types.MonsterAction, dmg int) (bool, []string) {
	st := &target.CombatState
	if !st.DeflectReady || (!IsRangedAction(action.Type) && !st.DeflectAny) {
		return false, nil
	}
	st.DeflectReady = false
	who := whoName(cs, target)
	back := dmg * st.DeflectPct / 100
	log := []string{fmt.Sprintf("  🥋 %s %s %s's %s and %s it back!", who, verbFor(who, "catch", "catches"), m.Name, action.Name, verbFor(who, "send", "sends"))}
	victims := []*types.MonsterInstance{m}
	switch st.DeflectTargets {
	case 0:
		victims = activeMonsters(cs)
	case 1:
	default:
		for _, o := range activeMonsters(cs) {
			if len(victims) >= st.DeflectTargets {
				break
			}
			if o != m {
				victims = append(victims, o)
			}
		}
	}
	for _, o := range victims {
		if !o.Active() {
			continue
		}
		d := typedDamage(o, action.Hit.Type, back)
		log = append(log, fmt.Sprintf("  %s takes %d %s damage.", o.Name, d, action.Hit.Type))
		log = append(log, spellDamageToMonster(cs, target, save, o, d)...)
	}
	return true, log
}

// ─── Rogue ───────────────────────────────────────────────────────────────────

// hideInShadows: unseen for 2/3/4/5 turns or until you attack — attacks
// against you have disadvantage and yours have advantage. From tier 2 a hit
// has +25/50/75% chance to be a critical; from tier 3 the first attack (two at
// tier 4) doesn't give you away.
func hideInShadows(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 4)
	c.state.HiddenTurns = []int{2, 3, 4, 5}[i]
	c.state.HiddenCritPct = []int{0, 25, 50, 75}[i]
	c.state.HiddenFreeAttacks = []int{0, 0, 1, 2}[i]
	return []string{fmt.Sprintf("  You melt into the shadows — unseen for %d turns, or until you strike.", c.state.HiddenTurns)}, nil
}

// poisonBlade: the next 3/5/7/10 weapon hits deal +15/25/40/60 poison; from
// tier 2 they slow the foe (−30% damage), and at tier 4 the poison burns 5 a
// turn. (Monsters don't heal, so the tiers' healing cuts have nothing to cut.)
func poisonBlade(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 4)
	c.state.PoisonHits = []int{3, 5, 7, 10}[i]
	c.state.PoisonDamage = []int{15, 25, 40, 60}[i]
	c.state.PoisonSlowPct = []int{0, 30, 30, 30}[i]
	c.state.PoisonDoT = []int{0, 0, 0, 5}[i]
	return []string{fmt.Sprintf("  You coat your weapon — the next %d hits deal +%d poison damage.", c.state.PoisonHits, c.state.PoisonDamage)}, nil
}

// poisonHit spends one coated hit on m: the extra damage, and the slow and
// burn riders (which land after the blow if m lives: poisonRiders).
func poisonHit(st *types.PlayerCombatState, m *types.MonsterInstance) (int, []string) {
	if st.PoisonHits <= 0 {
		return 0, nil
	}
	st.PoisonHits--
	d := typedDamage(m, "poison", st.PoisonDamage)
	log := []string{fmt.Sprintf("  🧪 Poison Blade: +%d poison damage.", d)}
	if st.PoisonHits == 0 {
		log = append(log, "  The poison on your blade is spent.")
	}
	return d, log
}

// poisonRiders slows and burns a foe the coated blade hit (unless poison
// can't touch it).
func poisonRiders(me *types.PartyCombatant, m *types.MonsterInstance, slowPct, dot int) []string {
	if !m.IsAlive || containsFold(m.Data.ConditionImmunities, "poisoned") || containsFold(m.Data.DamageImmunities, "poison") {
		return nil
	}
	var log []string
	if slowPct > 0 {
		ApplyCondition(&m.Conditions, types.CombatCondition{Name: "slowed", DurationRounds: 2, Source: "poison-blade", CasterID: me.ID, DealtPct: slowPct})
		log = append(log, fmt.Sprintf("  %s is slowed by the poison (−%d%% damage).", m.Name, slowPct))
	}
	if dot > 0 {
		ApplyCondition(&m.Conditions, types.CombatCondition{Name: "envenomed", DurationRounds: 3, Source: "poison-blade", CasterID: me.ID,
			DamageDice: fmt.Sprint(dot), DamageType: "poison"})
	}
	return log
}

// assassinate: an attack whose hit kills a foe under 25/35/50% HP outright,
// and otherwise deals 250/350/500%.
func assassinate(c *abilityCtx) ([]string, error) {
	i := clampIdx(c.tier, 3)
	return c.attack(&abilityStrike{
		name:       "Assassinate",
		executePct: []int{25, 35, 50}[i],
		damagePct:  []int{250, 350, 500}[i],
	})
}

// evasion is the rogue's passive (abilities/rogue/evasion.json): area damage
// (a hazard's flames, a trap sprung underfoot) misses them entirely. From tier
// 2 it gives 2 Cunning (3 at tier 3, which also throws half the avoided damage
// at a foe beside them). Returns the damage left and the log.
func evasion(cs *types.CombatSession, save *types.SaveFile, dmg int) (int, []string) {
	if dmg <= 0 || save == nil || len(cs.Party) == 0 || !strings.EqualFold(save.Class, "rogue") {
		return dmg, nil
	}
	level := character.GetLevelFromXP(save.Experience, advancementNow())
	if level < 8 {
		return dmg, nil
	}
	me := actor(cs)
	who := whoName(cs, me)
	log := []string{fmt.Sprintf("  🌀 Evasion: %s %s clear (%d damage avoided).", who, verbFor(who, "twist", "twists"), dmg)}
	switch {
	case level >= 18:
		regenResource(me.CombatState.Resource, 3)
		for _, m := range activeMonsters(cs) {
			if chebyshev(me.Pos, m.Pos) <= 1 {
				back := max(dmg/2, 1)
				log = append(log, fmt.Sprintf("  %s takes %d of it instead.", m.Name, back))
				log = append(log, spellDamageToMonster(cs, me, save, m, back)...)
				break
			}
		}
	case level >= 13:
		regenResource(me.CombatState.Resource, 2)
	}
	return 0, log
}

// ─── Hooks the attack and turn code call ─────────────────────────────────────

// damageBonusPct is the % the fighter's lasting ability buffs add to their
// weapon damage (rage, berserker mode, rally, indomitable).
func damageBonusPct(st *types.PlayerCombatState) int {
	pct := 0
	if st.RageTurnsLeft > 0 {
		pct += st.RageDamageBonusPct
	}
	if st.BerserkTurns > 0 {
		pct += st.BerserkDamagePct
	}
	if st.RallyTurns > 0 {
		pct += st.RallyDamagePct
	}
	if st.IndomitableTurns > 0 {
		pct += st.IndomitableDamagePct
	}
	return pct
}

// undying reports whether something keeps the fighter from dropping below 1 HP.
func undying(st *types.PlayerCombatState) (string, bool) {
	switch {
	case st.BerserkTurns > 0:
		return "Berserker Mode", true
	case st.IndomitableTurns > 0:
		return "Indomitable", true
	}
	return "", false
}

// abilityCritRoll applies the fighter's crit riders to an attack roll: banked
// reckless crits and Step of the Wind force a critical hit, and while hidden a
// hit can become one (a readied Sneak Attack from the shadows always does).
// Returns the damage multiplier for the crit (2 = an ordinary crit).
func abilityCritRoll(st *types.PlayerCombatState, result *AttackResult) (int, []string) {
	force := func() {
		result.IsHit, result.IsCrit, result.IsCritMiss = true, true, false
	}
	switch {
	case st.AutoCrits > 0:
		st.AutoCrits--
		mult := max(st.CritMultiplier, 2)
		if st.AutoCrits == 0 {
			st.CritMultiplier = 0
		}
		force()
		return mult, []string{"  🪓 Reckless — it lands as a critical hit!"}
	case st.WindStrikes > 0 && st.WindAutoCrit:
		force()
		return 2, []string{"  🌬 Out of the wind — a critical hit!"}
	}
	if st.HiddenTurns > 0 && result.IsHit && !result.IsCrit {
		if st.PendingSneakDice != "" {
			force()
			return 2, []string{"  🌑 From the shadows — a critical hit!"}
		}
		if st.HiddenCritPct > 0 && rand.Intn(100) < st.HiddenCritPct {
			force()
			return 2, []string{"  🌑 Unseen, you find the gap — a critical hit!"}
		}
	}
	return 2, nil
}

// exposedPct is the % more damage weapon blows do to m (a stunning strike's
// opening).
func exposedPct(m *types.MonsterInstance) int {
	pct := 0
	for _, c := range m.Conditions {
		pct = max(pct, c.TakenPct)
	}
	return pct
}

// weakenedDamage cuts a monster's damage by its disarm or slow.
func weakenedDamage(m *types.MonsterInstance, dmg int) (int, []string) {
	pct := 0
	why := ""
	for _, c := range m.Conditions {
		if c.DealtPct > pct {
			pct, why = c.DealtPct, c.Name
		}
	}
	if pct <= 0 || dmg <= 0 {
		return dmg, nil
	}
	cut := dmg * min(pct, 100) / 100
	return dmg - cut, []string{fmt.Sprintf("  %s is %s — %d less damage.", m.Name, why, cut)}
}

// strikeRiders lands an ability strike's on-hit riders on a foe that lived:
// the disarm and the stun.
func strikeRiders(me *types.PartyCombatant, m *types.MonsterInstance, s *abilityStrike) []string {
	if s == nil || !m.IsAlive {
		return nil
	}
	var log []string
	if s.disarmPct > 0 {
		rounds := s.disarmRounds
		if rounds <= 0 {
			rounds = -1
		}
		ApplyCondition(&m.Conditions, types.CombatCondition{Name: "disarmed", DurationRounds: rounds, Source: "disarming-blow", CasterID: me.ID, DealtPct: s.disarmPct})
		if s.disarmRounds <= 0 {
			log = append(log, fmt.Sprintf("  You wrench away %s's weapon — it fights bare-handed (−%d%% damage) for the rest of the fight.", m.Name, s.disarmPct))
		} else {
			log = append(log, fmt.Sprintf("  You knock %s's weapon away — −%d%% damage for %d turns.", m.Name, s.disarmPct, s.disarmRounds))
		}
	}
	if s.stunRounds > 0 {
		if containsFold(m.Data.ConditionImmunities, "stunned") {
			return append(log, fmt.Sprintf("  %s can't be stunned.", m.Name))
		}
		total := monsterSaveTotal(m, "constitution")
		if total >= s.stunDC {
			return append(log, fmt.Sprintf("  %s shakes off the strike (CON save %d vs DC %d).", m.Name, total, s.stunDC))
		}
		ApplyCondition(&m.Conditions, types.CombatCondition{Name: "stunned", DurationRounds: s.stunRounds, Source: "stunning-strike",
			CasterID: me.ID, TakenPct: s.stunTakenPct, ThenSkip: s.stunThenSkip})
		line := fmt.Sprintf("  ✘ %s is stunned for %d turn(s) (CON save %d vs DC %d)", m.Name, s.stunRounds, total, s.stunDC)
		if s.stunTakenPct > 0 {
			line += fmt.Sprintf(" — blows deal ×%d damage to it", 1+s.stunTakenPct/100)
		}
		log = append(log, line+".")
	}
	return log
}

// cleaveTarget is another foe beside the fighter for a cleaving blow to carry
// into, or nil.
func cleaveTarget(cs *types.CombatSession, me *types.PartyCombatant, hit *types.MonsterInstance) *types.MonsterInstance {
	for _, m := range activeMonsters(cs) {
		if m != hit && chebyshev(me.Pos, m.Pos) <= 1 {
			return m
		}
	}
	return nil
}

// abilityTurnStart runs as a member's turn starts: the turn-counted ability
// effects tick down and Reckless Attack's opening and a readied Deflect
// Missiles end; Quivering Palms come due.
func abilityTurnStart(cs *types.CombatSession, me *types.PartyCombatant, save *types.SaveFile) []string {
	st := &me.CombatState
	who := whoName(cs, me)
	var log []string
	st.VulnerablePct = 0
	st.DeflectReady = false
	if st.BerserkTurns > 0 {
		if st.BerserkTurns--; st.BerserkTurns == 0 {
			st.BerserkDamagePct, st.BerserkHealPerHit, st.BerserkCCImmune = 0, 0, false
			log = append(log, fmt.Sprintf("  %s berserker fury burns out.", possessive(who)))
		}
	}
	if st.IndomitableTurns > 0 {
		if st.IndomitableTurns--; st.IndomitableTurns == 0 {
			st.IndomitableHealPct, st.IndomitableDamagePct = 0, 0
			log = append(log, fmt.Sprintf("  %s will to stand fades — %s can fall again.", possessive(who), strings.ToLower(verbFor(who, "you", "they"))))
		}
	}
	if st.HiddenTurns > 0 {
		if st.HiddenTurns--; st.HiddenTurns == 0 {
			st.HiddenCritPct, st.HiddenFreeAttacks = 0, 0
			log = append(log, fmt.Sprintf("  %s no longer hidden.", verbFor(who, "You're", who+" is")))
		}
	}
	return append(log, tickPalms(cs, me, save)...)
}

// possessive is "Your" for the player, "Name's" for an ally.
func possessive(who string) string {
	if who == "You" {
		return "Your"
	}
	return who + "'s"
}

// abilityTurnEnd heals what heals at the end of the fighter's turn (Rally,
// Indomitable) and counts Rally down.
func abilityTurnEnd(st *types.PlayerCombatState) []string {
	var log []string
	if st.RallyTurns > 0 {
		if got := heal(st, max(st.MaxHP*st.RallyHealPct/100, 1)); got > 0 {
			log = append(log, fmt.Sprintf("  ⚑ Rally: +%d HP.", got))
		}
		if st.RallyTurns--; st.RallyTurns == 0 {
			st.RallyHealPct, st.RallyDamagePct = 0, 0
		}
	}
	if st.IndomitableTurns > 0 && st.IndomitableHealPct > 0 {
		if got := heal(st, max(st.MaxHP*st.IndomitableHealPct/100, 1)); got > 0 {
			log = append(log, fmt.Sprintf("  ⚑ Indomitable: +%d HP.", got))
		}
	}
	return log
}

// hiddenBreak ends Hide in Shadows as the fighter attacks, unless the tier
// lets this attack stay unseen.
func hiddenBreak(st *types.PlayerCombatState) []string {
	if st.HiddenTurns <= 0 {
		return nil
	}
	if st.HiddenFreeAttacks > 0 {
		st.HiddenFreeAttacks--
		return []string{"  🌑 You strike and stay hidden."}
	}
	st.HiddenTurns, st.HiddenCritPct = 0, 0
	return []string{"  You step out of the shadows."}
}

// ─── What the combat HUD shows ───────────────────────────────────────────────

// AbilityBuff is a class ability in effect on a fighter, for the combat HUD
// and the Stats tab's Active Effects.
type AbilityBuff struct {
	Name    string
	Rounds  int // turns left; 0 = until used / the rest of the fight
	Summary string
}

// AbilityBuffs lists the class abilities in effect on a fighter.
func AbilityBuffs(cs *types.CombatSession, st *types.PlayerCombatState) []AbilityBuff {
	var out []AbilityBuff
	add := func(name string, rounds int, format string, a ...interface{}) {
		out = append(out, AbilityBuff{Name: name, Rounds: rounds, Summary: fmt.Sprintf(format, a...)})
	}
	if st.RageTurnsLeft > 0 {
		rounds := st.RageTurnsLeft
		if rounds > 50 {
			rounds = 0 // Blood Frenzy at 20: the rest of the fight
		}
		add("Rage", rounds, "+%d%% weapon damage, %d%% less damage taken", st.RageDamageBonusPct, st.RageResistPct)
	}
	if st.BerserkTurns > 0 {
		s := fmt.Sprintf("+%d%% weapon damage, can't drop below 1 HP", st.BerserkDamagePct)
		if st.BerserkHealPerHit > 0 {
			s += fmt.Sprintf(", +%d HP per hit", st.BerserkHealPerHit)
		}
		if st.BerserkCCImmune {
			s += ", immune to stuns, fear, charms and holds"
		}
		add("Berserker Mode", st.BerserkTurns, "%s", s)
	}
	if st.AutoCrits > 0 {
		add("Reckless Attack", 0, "next %d attack(s) land as critical hits (×%d damage)", st.AutoCrits, max(st.CritMultiplier, 2))
	}
	if st.VulnerablePct > 0 {
		add("Reckless", 1, "+%d%% damage taken until your next turn", st.VulnerablePct)
	}
	if st.RallyTurns > 0 {
		s := fmt.Sprintf("+%d%% max HP at the end of each turn", st.RallyHealPct)
		if st.RallyDamagePct > 0 {
			s += fmt.Sprintf(", +%d%% weapon damage", st.RallyDamagePct)
		}
		add("Rally", st.RallyTurns, "%s", s)
	}
	if st.IndomitableTurns > 0 {
		s := "can't drop below 1 HP"
		if st.IndomitableHealPct > 0 {
			s += fmt.Sprintf(", +%d%% max HP at the end of each turn", st.IndomitableHealPct)
		}
		if st.IndomitableDamagePct > 0 {
			s += ", double weapon damage"
		}
		add("Indomitable", st.IndomitableTurns, "%s", s)
	}
	if st.WindStrikes > 0 {
		s := fmt.Sprintf("next %d attack(s) +%d%% damage", st.WindStrikes, st.WindDamagePct)
		if st.WindAutoCrit {
			s += " and critical"
		}
		add("Step of the Wind", 0, "%s", s)
	}
	if st.DeflectReady {
		what := "the next missile that hits you"
		if st.DeflectAny {
			what = "the next attack that hits you"
		}
		add("Deflect Missiles", 1, "catch %s and throw it back (%d%%)", what, st.DeflectPct)
	}
	for _, p := range st.Palms {
		name := p.MonsterID
		if m := FindMonster(cs, p.MonsterID); m != nil {
			name = m.Name
		}
		add("Quivering Palm", p.Turns, "%s: %d damage on a failed CON save (DC %d)", name, p.Damage, p.DC)
	}
	if st.HiddenTurns > 0 {
		s := "attacks against you have disadvantage, yours have advantage"
		if st.HiddenCritPct > 0 {
			s += fmt.Sprintf(", +%d%% crit chance", st.HiddenCritPct)
		}
		if st.HiddenFreeAttacks > 0 {
			s += fmt.Sprintf(", %d attack(s) without being seen", st.HiddenFreeAttacks)
		}
		add("Hidden", st.HiddenTurns, "%s", s)
	}
	if st.PoisonHits > 0 {
		s := fmt.Sprintf("+%d poison on the next %d hit(s)", st.PoisonDamage, st.PoisonHits)
		if st.PoisonSlowPct > 0 {
			s += fmt.Sprintf(", slows (−%d%% damage)", st.PoisonSlowPct)
		}
		if st.PoisonDoT > 0 {
			s += fmt.Sprintf(", %d poison a turn", st.PoisonDoT)
		}
		add("Poison Blade", 0, "%s", s)
	}
	if st.PendingSneakDice != "" {
		add("Sneak Attack", 1, "+%s on your next hit", st.PendingSneakDice)
	}
	if st.ExtraActions > 0 {
		add("Extra action", 1, "%d more attack action(s) this turn", st.ExtraActions)
	}
	return out
}
