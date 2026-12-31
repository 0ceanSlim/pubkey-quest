package combat

import (
	"database/sql"
	"fmt"
	"strings"

	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/gametime"
	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/types"
)

// ─── Monster actions ─────────────────────────────────────────────────────────
//
// What a monster does with its action, all of it driven by its stat block
// (types.MonsterAction, types.MonsterMechanic):
//
//   - an attack roll (melee_attack / ranged_attack), with its on-hit riders and
//     extra damage;
//   - Multiattack: a named routine of its other actions, run in order, each
//     against whoever it is after by then;
//   - a save action: a breath weapon, a gaze, a screech or an innate spell —
//     each target saves or takes the damage and the condition;
//   - limited actions (recharge 5–6, uses per fight) that it saves for when
//     they're ready;
//   - traits that run on their own: regeneration, a grip that hurts each turn,
//     a charge, pack tactics, a burning hide, invisibility, Undead Fortitude,
//     Rampage;
//   - hit riders beyond a condition: life drain (hit point maximum, until a
//     long rest), life steal, a harpoon's pull, a stirge's attach, a swarm's
//     weaker bites at half HP.
//
// Monsters spare each other: their areas catch only the party.

// monsterTurn carries what one monster's action needs across its attacks.
type monsterTurn struct {
	db   *sql.DB
	save *types.SaveFile // the fallback save (solo: the player's)
	// acFor is the AC a member has against this monster's attacks; nil uses
	// their worn AC through the database.
	acFor func(p *types.PartyCombatant, s *types.SaveFile) int
	// reflex: the monster won initiative before anyone chose a stance, so a
	// hit target gets an instinctive DEX save to twist away (not if surprised).
	reflex bool
	hits   int // hits landed this turn (riders gated on after_hits)
	dealt  int // damage dealt this turn, all targets
	// dropped: its melee attack took someone to 0 HP this turn (a gnoll's
	// Rampage gives it a bite).
	dropped bool
}

func (t *monsterTurn) ac(cs *types.CombatSession, p *types.PartyCombatant, s *types.SaveFile) int {
	if t.acFor != nil {
		return t.acFor(p, s)
	}
	return computePlayerAC(t.db, cs, s)
}

// ─── Limited actions ─────────────────────────────────────────────────────────

// rechargeMin is the lowest d6 face that readies a recharge action ("5-6" → 5),
// 0 for one that never comes back (once per combat).
func rechargeMin(r string) int {
	switch strings.TrimSpace(r) {
	case "6":
		return 6
	case "5-6":
		return 5
	case "4-6":
		return 4
	case "3-6":
		return 3
	}
	return 0
}

// limitedAction reports whether an action can only be used so often.
func limitedAction(a *types.MonsterAction) bool {
	r := strings.TrimSpace(a.Recharge)
	return a.Uses > 0 || (r != "" && r != "none")
}

// actionReady reports whether a monster can use the action now.
func actionReady(m *types.MonsterInstance, a *types.MonsterAction) bool {
	spent := m.Spent[a.Name]
	if a.Uses > 0 {
		return spent < a.Uses
	}
	if limitedAction(a) {
		return spent == 0
	}
	return true
}

// spendAction marks a limited action used.
func spendAction(m *types.MonsterInstance, a *types.MonsterAction) {
	if !limitedAction(a) {
		return
	}
	if m.Spent == nil {
		m.Spent = map[string]int{}
	}
	m.Spent[a.Name]++
}

// rechargeActions rolls for each spent recharge action at the start of the
// monster's turn; a high enough d6 readies it again.
func rechargeActions(m *types.MonsterInstance) []string {
	var log []string
	for i := range m.Data.Actions {
		a := &m.Data.Actions[i]
		min := rechargeMin(a.Recharge)
		if min == 0 || a.Uses > 0 || m.Spent[a.Name] == 0 {
			continue
		}
		if RollD(6) >= min {
			m.Spent[a.Name] = 0
			log = append(log, fmt.Sprintf("  🔄 %s's %s is ready again.", m.Name, a.Name))
		}
	}
	return log
}

// ─── Choosing the action ─────────────────────────────────────────────────────

// saveRange is how far a single-target save action reaches with no range set.
const saveRange = 6

// rangeOf returns an action's authored range, or def.
func rangeOf(a *types.MonsterAction, def int) int {
	if a.Range != nil && *a.Range > 0 {
		return *a.Range
	}
	return def
}

// heldBy lists the standing members the monster is holding.
func heldBy(cs *types.CombatSession, m *types.MonsterInstance) []*types.PartyCombatant {
	var out []*types.PartyCombatant
	for _, p := range standingMembers(cs) {
		for _, c := range p.CombatState.Conditions {
			if c.Hold && c.Source == m.InstanceID {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// saveTargets lists the party members a save action aimed at aim would catch.
// A pure control action (no damage) skips anyone already under its condition.
func saveTargets(cs *types.CombatSession, m *types.MonsterInstance, a *types.MonsterAction, aim *types.PartyCombatant) []*types.PartyCombatant {
	if aim == nil {
		return nil
	}
	already := func(p *types.PartyCombatant) bool {
		return a.Hit.Dice == "" && a.Condition != nil && HasCondition(p.CombatState.Conditions, a.Condition.Name)
	}
	var caught []*types.PartyCombatant
	switch {
	case a.OnlyHeld:
		for _, p := range heldBy(cs, m) {
			if !already(p) {
				caught = append(caught, p)
			}
		}
	case a.Area != nil:
		area := a.Area
		if area.Shape == "sphere" && chebyshev(m.Pos, aim.Pos) > rangeOf(a, saveRange) {
			return nil
		}
		origin := areaOrigin(area, m.Pos, aim.Pos)
		for _, p := range standingMembers(cs) {
			if !inArea(area, m.Pos, aim.Pos, p.Pos) || already(p) {
				continue
			}
			if visible, _ := Sight(cs, origin, p.Pos); visible {
				caught = append(caught, p)
			}
		}
	default:
		if chebyshev(m.Pos, aim.Pos) > rangeOf(a, saveRange) || already(aim) || !aim.Standing() {
			return nil
		}
		if visible, _ := Sight(cs, m.Pos, aim.Pos); visible {
			caught = append(caught, aim)
		}
	}
	return caught
}

// attackReaches reports whether an attack action reaches a target at range r.
func attackReaches(a *types.MonsterAction, r int) bool {
	return (a.Type == "melee_attack" || a.Type == "ranged_attack") && actionReaches(*a, r)
}

// pickRoutine chooses the multiattack routine for a target at range r: the
// first whose every part reaches, else the first that has any part that does.
func pickRoutine(cs *types.CombatSession, m *types.MonsterInstance, a *types.MonsterAction, t *types.PartyCombatant, r int) []string {
	reaches := func(name string) bool {
		_, sub := m.Data.ActionByName(name)
		if sub == nil || sub.Type == "multiattack" {
			return false
		}
		if sub.Type == "save" {
			return actionReady(m, sub) && len(saveTargets(cs, m, sub, t)) > 0
		}
		return attackReaches(sub, r) && actionReady(m, sub)
	}
	for _, seq := range a.Sequences {
		all := len(seq) > 0
		for _, n := range seq {
			if !reaches(n) {
				all = false
				break
			}
		}
		if all {
			return seq
		}
	}
	for _, seq := range a.Sequences {
		for _, n := range seq {
			if reaches(n) {
				return seq
			}
		}
	}
	return nil
}

// chooseMonsterAction picks the monster's action against target t at range r:
//
//  1. a ready limited save action (breath, screech, a spell) that catches the
//     most of the party, unless a routine uses it (a chimera breathes in
//     place of a bite, and still gores and claws);
//     then, after a run of at least its charge's MinMove, the charge attack;
//  2. Multiattack, when a routine reaches;
//  3. a control action whose condition the target doesn't have yet (a gaze);
//  4. the first attack that reaches;
//  5. a damaging save action that reaches when nothing else does.
//
// Returns the action's index, or -1.
func chooseMonsterAction(cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant, r int) int {
	acts := m.Data.Actions
	best, bestCaught := -1, 0
	for i := range acts {
		a := &acts[i]
		if a.Type != "save" || !limitedAction(a) || !actionReady(m, a) || inRoutine(m, a.Name) {
			continue
		}
		if n := len(saveTargets(cs, m, a, t)); n > bestCaught {
			best, bestCaught = i, n
		}
	}
	if best >= 0 {
		return best
	}
	if mech := m.Data.Mechanic("charge"); mech != nil && m.MovedThisTurn >= max(mech.MinMove, 1) {
		if i, a := m.Data.ActionByName(mech.Attack); a != nil && attackReaches(a, r) && actionReady(m, a) {
			return i
		}
	}
	for i := range acts {
		if acts[i].Type == "multiattack" && pickRoutine(cs, m, &acts[i], t, r) != nil {
			return i
		}
	}
	for i := range acts {
		a := &acts[i]
		if a.Type == "save" && a.Hit.Dice == "" && a.Condition != nil && actionReady(m, a) && len(saveTargets(cs, m, a, t)) > 0 {
			return i
		}
	}
	for i := range acts {
		if attackReaches(&acts[i], r) && actionReady(m, &acts[i]) {
			return i
		}
	}
	for i := range acts {
		a := &acts[i]
		if a.Type == "save" && actionReady(m, a) && len(saveTargets(cs, m, a, t)) > 0 {
			return i
		}
	}
	return -1
}

// ─── Doing it ────────────────────────────────────────────────────────────────

// monsterAct carries out the monster's decision: its attack, routine or save
// action, or its retreat. Damage lands on each target as it's dealt.
func monsterAct(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance, decision MonsterDecision) []string {
	if IsIncapacitated(m.Conditions) {
		return []string{fmt.Sprintf("  %s is %s and can't act.", m.Name, incapacitatingConditionName(m.Conditions))}
	}
	switch decision.Action {
	case "retreat":
		return []string{fmt.Sprintf("  %s is wounded and tries to flee!", m.Name)}
	case "escape":
		m.Fled = true
		releaseHolds(cs, m)
		return append([]string{fmt.Sprintf("  %s escapes off the edge of the battlefield!", m.Name)}, checkVictory(cs)...)
	case "none":
		return []string{fmt.Sprintf("  %s has no action available.", m.Name)}
	case "attack":
	default:
		return nil
	}
	if decision.ActionIndex < 0 || decision.ActionIndex >= len(m.Data.Actions) {
		return nil
	}
	// A charmed monster can't bring itself to attack the one who charmed it.
	if HasCondition(m.Conditions, "charmed") {
		return []string{fmt.Sprintf("  %s is charmed and won't attack you.", m.Name)}
	}
	// An attached stirge drinks (holdTick) instead of attacking.
	if drinking(cs, m) {
		return []string{fmt.Sprintf("  %s clings on and keeps drinking.", m.Name)}
	}
	a := &m.Data.Actions[decision.ActionIndex]
	switch a.Type {
	case "multiattack":
		return runMultiattack(mt, cs, m, a)
	default:
		return runOneAction(mt, cs, m, a)
	}
}

// runOneAction runs a single attack or save action against the monster's target.
func runOneAction(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance, a *types.MonsterAction) []string {
	t := aiTarget(cs, m)
	if t == nil {
		return nil
	}
	spendAction(m, a)
	if a.Type == "save" {
		return runSaveAction(mt, cs, m, a, t)
	}
	return monsterAttack(mt, cs, m, a, t)
}

// runMultiattack runs a routine: each part in turn, against whoever the monster
// is after by then (the first may have gone down), skipping a part that can't
// reach. It stops when the fight does. With DistinctTargets each attack goes
// at someone not yet attacked this turn, and is skipped when no one is left.
func runMultiattack(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance, a *types.MonsterAction) []string {
	t := aiTarget(cs, m)
	if t == nil {
		return nil
	}
	routine := pickRoutine(cs, m, a, t, chebyshev(m.Pos, t.Pos))
	if routine == nil {
		return nil
	}
	var log []string
	struck := map[string]bool{}
	for _, name := range routine {
		if !m.Active() || cs.Phase != "active" {
			break
		}
		t = aiTarget(cs, m)
		if t == nil || !t.Standing() {
			break
		}
		_, sub := m.Data.ActionByName(name)
		if sub == nil || sub.Type == "multiattack" {
			continue
		}
		if sub.Type == "save" {
			if !actionReady(m, sub) || len(saveTargets(cs, m, sub, t)) == 0 {
				continue
			}
			log = append(log, runOneAction(mt, cs, m, sub)...)
			continue
		}
		if a.DistinctTargets {
			if t = freshTarget(cs, m, sub, t, struck); t == nil {
				continue
			}
		} else if !attackReaches(sub, chebyshev(m.Pos, t.Pos)) || !actionReady(m, sub) {
			continue
		} else if visible, _ := Sight(cs, m.Pos, t.Pos); !visible {
			continue
		}
		struck[t.ID] = true
		spendAction(m, sub)
		log = append(log, monsterAttack(mt, cs, m, sub, t)...)
	}
	return log
}

// freshTarget is who a distinct-targets part goes at: the monster's own target
// if it hasn't been attacked this turn, else the nearest standing member it
// hasn't, that the attack reaches and the monster can see. Nil when there's
// no one.
func freshTarget(cs *types.CombatSession, m *types.MonsterInstance, sub *types.MonsterAction, t *types.PartyCombatant, struck map[string]bool) *types.PartyCombatant {
	if !actionReady(m, sub) {
		return nil
	}
	ok := func(p *types.PartyCombatant) bool {
		if p == nil || !p.Standing() || struck[p.ID] || !attackReaches(sub, chebyshev(m.Pos, p.Pos)) {
			return false
		}
		visible, _ := Sight(cs, m.Pos, p.Pos)
		return visible
	}
	if ok(t) {
		return t
	}
	var best *types.PartyCombatant
	for i := range cs.Party {
		p := &cs.Party[i]
		if ok(p) && (best == nil || chebyshev(m.Pos, p.Pos) < chebyshev(m.Pos, best.Pos)) {
			best = p
		}
	}
	return best
}

// inRoutine reports whether one of the monster's multiattack routines uses the
// named action.
func inRoutine(m *types.MonsterInstance, name string) bool {
	for _, a := range m.Data.Actions {
		if a.Type != "multiattack" {
			continue
		}
		for _, seq := range a.Sequences {
			for _, n := range seq {
				if strings.EqualFold(n, name) {
					return true
				}
			}
		}
	}
	return false
}

// monsterAttack makes one attack roll against member t and lands what hits.
func monsterAttack(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance, action *types.MonsterAction, t *types.PartyCombatant) []string {
	cs.Actor = MemberIndex(cs, t.ID)
	save := saveOf(t, mt.save)
	playerAC := mt.ac(cs, t, save)
	var log []string

	adv := 0
	attackBonus := action.AttackBonus
	if t.CombatState.Dodging {
		adv--
	}
	// Terrain: cover raises your AC, high ground helps its arrows, and a
	// non-swimmer fights badly in deep water.
	if _, cover := Sight(cs, m.Pos, t.Pos); cover > 0 {
		playerAC += cover
		log = append(log, fmt.Sprintf("  🛡 %s %s %s (+%d AC).", whoName(cs, t), verbFor(whoName(cs, t), "have", "has"), coverLabel(cover), cover))
	}
	ranged := IsRangedAction(action.Type)
	if ranged {
		attackBonus += highGroundBonus(cs, m.Pos, t.Pos)
	} else if inDeepWater(cs, m.Pos) && m.Data.Speed.Swim == 0 {
		adv--
	}
	// Conditions: its own (poisoned, frightened, invisible…) and the target's
	// (prone, restrained…).
	adv += ConditionAttackAdvantage(m.Conditions, t.CombatState.Conditions)
	if packTactics(cs, m, t) {
		adv++
		log = append(log, fmt.Sprintf("  🐺 %s has a packmate beside its prey — advantage.", m.Name))
	}
	// Sunlight Sensitivity: the creatures of the dark fight badly by day.
	if sunlightHampers(cs, m, save) {
		adv--
		log = append(log, fmt.Sprintf("  ☀️ %s squints in the sunlight — disadvantage.", m.Data.Name))
	}
	// Spells: the target's wards and what's been cast on the monster.
	dAdv, penalty, lost, defLog := attackDefense(cs, t, m, ranged)
	log = append(log, defLog...)
	if lost {
		return log
	}
	adv += dAdv
	attackBonus -= penalty

	result := ResolveAttackRoll(attackBonus, playerAC, adv)
	log = append(log,
		fmt.Sprintf("  %s attacks with %s: rolled %d%s%s", m.Name, action.Name, result.Roll, formatModifier(attackBonus), AdvNote(result)),
		outcomeLine(result),
	)
	log = append(log, blunted(&t.CombatState, &result)...)
	if !result.IsHit {
		return log
	}
	// A hit can still be turned aside: an illusory double, a shield spell.
	if deflected, defLog := deflectHit(cs, t, save, m, result, playerAC); deflected {
		return append(log, defLog...)
	}
	if mt.reflex {
		reflexRoll := RollD20() + StatMod(GetStatFromMap(effectiveStats(save), "dexterity"))
		log = append(log, fmt.Sprintf("  You react on instinct — reflex save: rolled %d (DC 12).", reflexRoll))
		if reflexRoll >= 12 {
			return append(log, "  You twist away just in time — the attack misses!")
		}
		log = append(log, "  Not quick enough to fully evade!")
	}

	// A swarm at half its hit points or fewer has fewer mouths.
	dice := action.Hit.Dice
	sp := action.Hit.Special
	if sp != nil && strings.EqualFold(sp.Type, "half_hp_damage") && sp.BelowHalfDice != "" && m.CurrentHP*2 <= m.MaxHP {
		dice = sp.BelowHalfDice
	}
	dmg := ResolveDamageToPlayer(dice, action.Hit.Mod, result.IsCrit)
	// A monk with Deflect Missiles ready catches it and sends it back.
	if caught, catchLog := deflectAttack(cs, t, save, m, *action, dmg); caught {
		return append(log, catchLog...)
	}
	critStr := ""
	if result.IsCrit {
		critStr = " CRITICAL HIT!"
	}
	log = append(log, sfx.Tag(fmt.Sprintf("  %s deals %d %s damage (%s).%s",
		m.Name, dmg, action.Hit.Type, DiceLabel(dice, action.Hit.Mod, result.IsCrit), critStr),
		hurtCues(cs, t, action.Hit.Type)...))
	// Disarmed or slowed, it hits softer.
	dmg, weakLog := weakenedDamage(m, dmg)
	log = append(log, weakLog...)
	dmg, resistLog := resistDamage(&t.CombatState, action.Hit.Type, dmg)
	log = append(log, resistLog...)

	// What else the hit carries: burning, poison, a charge, an ambush.
	extra, extraLog := hitExtras(cs, save, m, action, t, result.IsCrit)
	log = append(log, extraLog...)
	dmg += extra
	// A vampire's bite: necrotic it drinks.
	stolen := 0
	if sp != nil && strings.EqualFold(sp.Type, "life_steal") && sp.ExtraDice != "" {
		d := ResolveDamageToPlayer(sp.ExtraDice, 0, result.IsCrit)
		d, rl := resistDamage(&t.CombatState, sp.ExtraType, d)
		log = append(log, fmt.Sprintf("  %s deals %d more %s damage.", m.Name, d, sp.ExtraType))
		log = append(log, rl...)
		dmg += d
		stolen = d
	}

	mt.hits++
	log = append(log, landOnMember(mt, cs, m, t, save, dmg, true)...)
	if !ranged && !t.Standing() {
		mt.dropped = true
	}
	// Life drain takes from the hit point maximum, even from the fallen.
	if stolen > 0 {
		if sp.HealOnHit && m.IsAlive && m.CurrentHP < m.MaxHP {
			got := min(stolen, m.MaxHP-m.CurrentHP)
			m.CurrentHP += got
			log = append(log, fmt.Sprintf("  🩸 %s drinks deep and regains %d HP.", m.Name, got))
		}
		log = append(log, drainMaxHP(cs, t, save, stolen)...)
	} else if sp != nil && strings.EqualFold(sp.Type, "save") && strings.EqualFold(sp.Effect, "max_hp_reduction") && dmg > 0 {
		log = append(log, lifeDrainSave(cs, t, save, m, sp, dmg)...)
	}
	if !t.Standing() || cs.Phase != "active" {
		return log
	}
	// On-hit riders: a save against a condition, or a grip.
	log = append(log, monsterRider(mt, cs, save, m, action)...)
	// Armor of agathys: a melee attacker that hits you pays for it.
	if !ranged {
		log = append(log, retaliate(cs, t, save, m)...)
	}
	return log
}

// landOnMember applies damage to member t: their HP, concentration, armour wear
// on a weapon hit, a charm the monster had on them, and their damaged reaction
// (hellish rebuke).
func landOnMember(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant, save *types.SaveFile, dmg int, weapon bool) []string {
	if dmg <= 0 {
		return nil
	}
	cs.Actor = MemberIndex(cs, t.ID)
	mt.dealt += dmg
	log := damagePlayer(cs, save, dmg)
	if weapon {
		log = append(log, armorWear(save)...) // the hit wears your armour
	}
	// Being hurt by the one who charmed you breaks the charm.
	for _, c := range t.CombatState.Conditions {
		if strings.EqualFold(c.Name, "charmed") && c.CasterID == m.InstanceID {
			RemoveCondition(&t.CombatState.Conditions, "charmed")
			log = append(log, fmt.Sprintf("  The pain breaks %s's hold on %s.", m.Name, strings.ToLower(whoName(cs, t))))
			break
		}
	}
	if cs.Phase == "active" && m.IsAlive {
		log = append(log, tryDamagedReaction(cs, t, save, m)...)
	}
	return log
}

// hitExtras rolls what a hit adds beyond its weapon damage: authored extra
// damage (a save may halve it), the first-round ambush bonus, the once-per-turn
// bonus with an ally beside the target, and a charge's gore and shove.
func hitExtras(cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance, action *types.MonsterAction, t *types.PartyCombatant, crit bool) (int, []string) {
	total := 0
	var log []string
	add := func(dice string, mod int, dtype, why string) {
		d := ResolveDamageToPlayer(dice, mod, crit)
		d, rl := resistDamage(&t.CombatState, dtype, d)
		total += d
		log = append(log, fmt.Sprintf("  %s deals %d more %s damage%s.", m.Name, d, dtype, why))
		log = append(log, rl...)
	}
	for _, x := range action.Hit.Extra {
		if x.Save == nil {
			add(x.Dice, x.Mod, x.Type, "")
			continue
		}
		roll := playerSaveTotal(&t.CombatState, save, x.Save.Ability)
		if roll < x.Save.DC {
			add(x.Dice, x.Mod, x.Type, fmt.Sprintf(" (%s save %d vs DC %d failed)", x.Save.Ability, roll, x.Save.DC))
			continue
		}
		if x.Save.Half {
			d := ResolveDamageToPlayer(x.Dice, x.Mod, crit) / 2
			d, rl := resistDamage(&t.CombatState, x.Type, d)
			total += d
			log = append(log, fmt.Sprintf("  %s deals %d more %s damage (%s save %d vs DC %d: half).", m.Name, d, x.Type, x.Save.Ability, roll, x.Save.DC))
			log = append(log, rl...)
		} else {
			log = append(log, fmt.Sprintf("  You shrug off the %s (%s save %d vs DC %d).", x.Type, x.Save.Ability, roll, x.Save.DC))
		}
	}
	dtype := action.Hit.Type
	if mech := m.Data.Mechanic("surprise_bonus_damage"); mech != nil && mech.Dice != "" && cs.IsSurprised && cs.Round <= 1 {
		add(mech.Dice, 0, dtype, " — caught off guard")
	}
	if mech := m.Data.Mechanic("extra_damage"); mech != nil && mech.Dice != "" && !m.OncePerTurnUsed {
		if mech.Condition != "ally_adjacent_to_target" || allyBeside(cs, m, t) {
			add(mech.Dice, 0, dtype, " — an ally pins you")
			m.OncePerTurnUsed = mech.OncePerTurn
		}
	}
	if mech := m.Data.Mechanic("charge"); mech != nil && strings.EqualFold(mech.Attack, action.Name) && m.MovedThisTurn >= max(mech.MinMove, 1) {
		if mech.Dice != "" {
			ct := mech.DamageType
			if ct == "" {
				ct = dtype
			}
			add(mech.Dice, 0, ct, " — the charge")
		}
		if mech.Save != nil && t.Standing() {
			roll := playerSaveTotal(&t.CombatState, save, mech.Save.Ability)
			if roll < mech.Save.DC {
				ApplyCondition(&t.CombatState.Conditions, types.CombatCondition{Name: "prone", DurationRounds: 1, Source: m.InstanceID})
				log = append(log, sfx.Tag(fmt.Sprintf("  ✘ The charge knocks %s flat! (%s save %d vs DC %d)", strings.ToLower(whoName(cs, t)), mech.Save.Ability, roll, mech.Save.DC), sfx.Condition))
			} else {
				log = append(log, fmt.Sprintf("  %s %s %s ground (%s save %d vs DC %d).", whoName(cs, t), verbFor(whoName(cs, t), "keep", "keeps"), yourOrTheir(whoName(cs, t)), mech.Save.Ability, roll, mech.Save.DC))
			}
		}
	}
	return total, log
}

// yourOrTheir is "your" for You, else "their".
func yourOrTheir(who string) string {
	if who == "You" {
		return "your"
	}
	return "their"
}

// allyBeside reports whether another active monster stands beside member t.
func allyBeside(cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant) bool {
	for _, o := range activeMonsters(cs) {
		if o != m && o.InstanceID != m.InstanceID && chebyshev(o.Pos, t.Pos) <= 1 {
			return true
		}
	}
	return false
}

// packTactics reports whether the monster attacks with its pack's advantage.
func packTactics(cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant) bool {
	return m.Data.Mechanic("pack_tactics") != nil && allyBeside(cs, m, t)
}

// monsterRider resolves an attack's on-hit rider: a save-or-condition (see
// applyMonsterConditionRider) or a grip that needs no save.
func monsterRider(mt *monsterTurn, cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance, action *types.MonsterAction) []string {
	sp := action.Hit.Special
	if sp == nil {
		return nil
	}
	if sp.AfterHits > 0 && mt.hits < sp.AfterHits {
		return nil
	}
	switch strings.ToLower(sp.Type) {
	case "grapple":
		return applyGrip(cs, m, actor(cs), sp)
	case "attach":
		return attach(cs, m, actor(cs), action)
	case "pull":
		return pull(cs, save, m, actor(cs), sp)
	}
	return applyMonsterConditionRider(cs, save, *action)
}

// lifeDrainSave: a wight's or wraith's touch. On a failed Constitution save
// the hit point maximum drops by the damage taken, until a long rest.
func lifeDrainSave(cs *types.CombatSession, t *types.PartyCombatant, save *types.SaveFile, m *types.MonsterInstance, sp *types.MonsterHitSpecial, dmg int) []string {
	ability := sp.Ability
	if ability == "" {
		ability = "constitution"
	}
	dc := sp.DC
	if dc <= 0 {
		dc = 10
	}
	who := whoName(cs, t)
	roll := playerSaveTotal(&t.CombatState, save, ability)
	if roll >= dc {
		return []string{sfx.Tag(fmt.Sprintf("  %s %s the drain (%s save %d vs DC %d).", who, verbFor(who, "resist", "resists"), ability, roll, dc), sfx.For(sfx.SaveOK, t.ID))}
	}
	log := []string{sfx.Tag(fmt.Sprintf("  ✘ %s draws the life out of %s (%s save %d vs DC %d).", m.Name, strings.ToLower(objectOf(who)), ability, roll, dc), sfx.For(sfx.SaveFail, t.ID))}
	return append(log, drainMaxHP(cs, t, save, dmg)...)
}

// drainMaxHP takes n off member t's hit point maximum until a long rest
// (Limits.Drained, which character.Hydrate subtracts). At 0 they die (5e).
func drainMaxHP(cs *types.CombatSession, t *types.PartyCombatant, save *types.SaveFile, n int) []string {
	if n <= 0 {
		return nil
	}
	st := &t.CombatState
	n = min(n, st.MaxHP)
	st.MaxHP -= n
	st.CurrentHP = min(st.CurrentHP, st.MaxHP)
	if save != nil {
		if save.Limits == nil {
			save.Limits = &types.Limits{}
		}
		save.Limits.Drained += n
		save.MaxHP = max(save.MaxHP-n, 0)
		save.HP = min(save.HP, save.MaxHP)
	}
	who := whoName(cs, t)
	log := []string{fmt.Sprintf("  🩸 %s hit point maximum drops by %d, to %d, until %s %s a long rest.", possessive(who), n, st.MaxHP, strings.ToLower(who), verbFor(who, "take", "takes"))}
	if st.MaxHP > 0 {
		return log
	}
	st.CurrentHP, st.IsUnconscious, st.DeathSaveFailures = 0, true, 3
	if PartyFight(cs) && len(standingMembers(cs)) > 0 {
		return append(log, sfx.Tag(fmt.Sprintf("  💀 %s %s drained to nothing.", who, verbFor(who, "are", "is")), sfx.For(sfx.Down, t.ID)))
	}
	cs.Phase = "defeat"
	return append(log, sfx.Tag(fmt.Sprintf("  💀 %s %s drained to nothing.", who, verbFor(who, "are", "is")), sfx.Defeat))
}

// attach: a stirge latches on. It holds on (no speed lost) and drinks its
// bite's damage at the start of each of its turns instead of attacking, until
// it has drunk 10 HP, the target breaks free at the end of their turn (5e:
// an action to pull it off), or it dies.
func attach(cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant, action *types.MonsterAction) []string {
	if conditionBlocked(cs, t, "attached") {
		return nil
	}
	dice := action.Hit.Dice
	if action.Hit.Mod != 0 {
		dice = fmt.Sprintf("%s%+d", dice, action.Hit.Mod)
	}
	dc := 10 + StatMod(m.Data.Stats.Strength)
	ApplyCondition(&t.CombatState.Conditions, types.CombatCondition{
		Name: "attached", DurationRounds: -1, SaveDC: dc, SaveStat: "escape",
		Source: m.InstanceID, Hold: true, DamageDice: dice, DamageType: action.Hit.Type,
	})
	return []string{sfx.Tag(fmt.Sprintf("  ✘ %s attaches to %s and starts to drink! (pull free: DC %d)", m.Name, strings.ToLower(objectOf(whoName(cs, t))), dc), sfx.Condition)}
}

// drinking reports whether a monster is attached to someone (it drinks
// instead of attacking).
func drinking(cs *types.CombatSession, m *types.MonsterInstance) bool {
	for i := range cs.Party {
		for _, c := range cs.Party[i].CombatState.Conditions {
			if c.Hold && c.Name == "attached" && c.Source == m.InstanceID {
				return true
			}
		}
	}
	return false
}

// pull: a merrow's harpoon. A failed Strength save drags the target up to
// the distance toward the monster, stopping beside it or at anything in the way.
func pull(cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance, t *types.PartyCombatant, sp *types.MonsterHitSpecial) []string {
	ability := sp.Ability
	if ability == "" {
		ability = "strength"
	}
	dc := sp.DC
	if dc <= 0 {
		dc = 8 + StatMod(m.Data.Stats.Strength) + 2
	}
	who := whoName(cs, t)
	roll := playerSaveTotal(&t.CombatState, save, ability)
	if roll >= dc {
		return []string{fmt.Sprintf("  %s %s %s ground against the line (%s save %d vs DC %d).", who, verbFor(who, "hold", "holds"), yourOrTheir(who), ability, roll, dc)}
	}
	squares := max(sp.Distance/5, 1)
	moved := 0
	for moved < squares && chebyshev(t.Pos, m.Pos) > 1 {
		next := types.Position{X: t.Pos.X + sign(m.Pos.X-t.Pos.X), Y: t.Pos.Y + sign(m.Pos.Y-t.Pos.Y)}
		if !endable(cs, next, t.ID) {
			break
		}
		t.Pos = next
		moved++
	}
	if moved == 0 {
		return []string{fmt.Sprintf("  ✘ %s yanks on the line, but %s can't be dragged any closer (%s save %d vs DC %d).", m.Name, strings.ToLower(who), ability, roll, dc)}
	}
	return []string{sfx.Tag(fmt.Sprintf("  ✘ %s hauls %s %d ft closer! (%s save %d vs DC %d)", m.Name, strings.ToLower(objectOf(who)), moved*5, ability, roll, dc), sfx.Condition)}
}

// applyGrip puts member t in the monster's grip: grappled (or the authored
// condition — restrained, engulfed) until they escape or it lets go.
func applyGrip(cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant, sp *types.MonsterHitSpecial) []string {
	cond := sp.Effect
	if cond == "" {
		cond = "grappled"
	}
	cond = monsterConditionName(cond)
	if conditionBlocked(cs, t, cond) {
		return []string{fmt.Sprintf("  %s can't be %s.", whoName(cs, t), cond)}
	}
	dc := sp.DC
	if dc <= 0 {
		dc = 10 + StatMod(m.Data.Stats.Strength)
	}
	ApplyCondition(&t.CombatState.Conditions, types.CombatCondition{
		Name: cond, DurationRounds: -1, SaveDC: dc, SaveStat: "escape",
		Source: m.InstanceID, Hold: true, DamageDice: sp.Dice, DamageType: sp.DamageType,
	})
	return []string{sfx.Tag(fmt.Sprintf("  ✘ %s %s %s! (escape DC %d)", m.Name, holdVerb(cond), strings.ToLower(whoName(cs, t)), dc), sfx.Condition)}
}

// holdVerb is how the log says a monster takes hold.
func holdVerb(cond string) string {
	switch cond {
	case "engulfed":
		return "engulfs"
	case "restrained":
		return "pins"
	}
	return "grabs"
}

// monsterConditionName maps an authored condition word to the engine's name.
func monsterConditionName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if c, ok := monsterEffectCondition[n]; ok {
		return c
	}
	return n
}

// conditionBlocked reports whether something keeps member t from gaining cond:
// berserker fury, a spell's immunity.
func conditionBlocked(cs *types.CombatSession, t *types.PartyCombatant, cond string) bool {
	if ccImmune(&t.CombatState, cond) {
		return true
	}
	for _, b := range t.CombatState.SpellBuffs {
		if containsFold(b.Immune, cond) {
			return true
		}
	}
	return false
}

// runSaveAction resolves a save action: each member caught saves; a failure
// takes the damage (and the condition), a success half or none.
func runSaveAction(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance, a *types.MonsterAction, aim *types.PartyCombatant) []string {
	targets := saveTargets(cs, m, a, aim)
	if len(targets) == 0 {
		return nil
	}
	log := []string{sfx.Tag(fmt.Sprintf("  ⚡ %s uses %s!", m.Name, a.Name), sfx.ForDamage(a.Hit.Type))}
	ability, dc, half := "dexterity", 10, false
	if a.Save != nil {
		ability, dc, half = a.Save.Ability, a.Save.DC, a.Save.Half
	}
	// One roll of the damage for everyone caught, as a breath weapon rolls.
	full := 0
	if a.Hit.Dice != "" {
		full = ResolveDamageToPlayer(a.Hit.Dice, a.Hit.Mod, false)
	}
	for _, t := range targets {
		if !t.Standing() || cs.Phase != "active" {
			continue
		}
		cs.Actor = MemberIndex(cs, t.ID)
		save := saveOf(t, mt.save)
		who := whoName(cs, t)
		roll := playerSaveTotal(&t.CombatState, save, ability)
		made := roll >= dc
		dmg := 0
		switch {
		case a.OnFail == "drop_to_zero" && !made:
			dmg = t.CombatState.CurrentHP + t.CombatState.TempHP
			log = append(log, fmt.Sprintf("  ✘ %s %s (%s save %d vs DC %d) — it drops %s!", who, verbFor(who, "fail", "fails"), ability, roll, dc, strings.ToLower(objectOf(who))))
		case !made:
			dmg = full
			log = append(log, fmt.Sprintf("  ✘ %s %s the %s save (%d vs DC %d).", who, verbFor(who, "fail", "fails"), ability, roll, dc))
		case half || a.OnFail == "drop_to_zero":
			dmg = full
			if half {
				dmg = full / 2
			}
			log = append(log, sfx.Tag(fmt.Sprintf("  %s %s the %s save (%d vs DC %d) — %s.", who, verbFor(who, "make", "makes"), ability, roll, dc, halfWord(half)), sfx.For(sfx.SaveOK, t.ID)))
		default:
			log = append(log, sfx.Tag(fmt.Sprintf("  %s %s the %s save (%d vs DC %d).", who, verbFor(who, "make", "makes"), ability, roll, dc), sfx.For(sfx.SaveOK, t.ID)))
		}
		if dmg > 0 && (made || a.OnFail != "drop_to_zero") {
			// A rogue's Evasion clears what a Dexterity save would halve.
			if made && strings.EqualFold(ability, "dexterity") {
				var evLog []string
				dmg, evLog = evasion(cs, save, dmg)
				log = append(log, evLog...)
			}
			if dmg > 0 && a.Hit.Type != "" {
				var rl []string
				dmg, rl = resistDamage(&t.CombatState, a.Hit.Type, dmg)
				log = append(log, rl...)
			}
			if dmg > 0 {
				log = append(log, sfx.Tag(fmt.Sprintf("  %s's %s deals %d %s damage to %s.", m.Name, a.Name, dmg, a.Hit.Type, strings.ToLower(objectOf(who))), hurtCues(cs, t, a.Hit.Type)...))
			}
		}
		log = append(log, landOnMember(mt, cs, m, t, save, dmg, false)...)
		if !made && a.Condition != nil && t.Standing() {
			log = append(log, applyActionCondition(cs, m, t, a.Condition, ability, dc)...)
		}
	}
	return log
}

func halfWord(half bool) string {
	if half {
		return "half damage"
	}
	return "it lands anyway"
}

// objectOf is "you" for You, else the name.
func objectOf(who string) string {
	if who == "You" {
		return "you"
	}
	return who
}

// applyActionCondition lands a save action's condition on member t.
func applyActionCondition(cs *types.CombatSession, m *types.MonsterInstance, t *types.PartyCombatant, c *types.MonsterCondition, ability string, dc int) []string {
	name := monsterConditionName(c.Name)
	if conditionBlocked(cs, t, name) {
		return []string{fmt.Sprintf("  %s can't be %s.", whoName(cs, t), name)}
	}
	cond := types.CombatCondition{Name: name, DurationRounds: c.Rounds, Source: m.InstanceID, CasterID: m.InstanceID,
		DamageDice: c.Dice, DamageType: c.DamageType, Hold: c.Hold}
	if cond.DurationRounds == 0 {
		cond.DurationRounds = -1
	}
	switch {
	case c.Hold:
		cond.SaveDC, cond.SaveStat = c.EscapeDC, "escape"
		if cond.SaveDC <= 0 {
			cond.SaveDC = dc
		}
	case c.Repeat:
		cond.SaveDC, cond.SaveStat = dc, ability
	case cond.DurationRounds < 0:
		cond.DurationRounds = 1 // nothing ends it otherwise
	}
	ApplyCondition(&t.CombatState.Conditions, cond)
	who := whoName(cs, t)
	return []string{sfx.Tag(fmt.Sprintf("  ✘ %s %s %s!", who, verbFor(who, "are", "is"), name), sfx.For(sfx.SaveFail, t.ID), sfx.Condition)}
}

// ─── Start of the monster's turn ─────────────────────────────────────────────

// monsterTurnStart runs what happens as a monster's turn begins: its turn
// flags reset, it regenerates, its recharge actions roll, and those it holds
// suffer (or slip free if it's no longer beside them).
func monsterTurnStart(cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance) []string {
	m.MovedThisTurn = 0
	m.OncePerTurnUsed = false
	log := regenerate(cs, save, m)
	log = append(log, rechargeActions(m)...)
	return append(log, holdTick(cs, save, m)...)
}

// regenerate heals a regenerating monster at the start of its turn, unless fire
// or acid (its disabled_by) hurt it since its last turn, or it stands in
// sunlight it can't abide.
func regenerate(cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance) []string {
	mech := m.Data.Mechanic("regeneration")
	if mech == nil || mech.HPPerTurn <= 0 || !m.IsAlive {
		m.RegenBlocked = false
		return nil
	}
	if m.RegenBlocked {
		m.RegenBlocked = false
		return []string{fmt.Sprintf("  %s's wounds don't knit — the %s stopped them.", m.Name, strings.Join(mech.DisabledBy, " or "))}
	}
	if containsFold(mech.DisabledByCondition, "sunlight") && save != nil && outdoors(cs) && gametime.IsSunlit(save.TimeOfDay) {
		return nil
	}
	if m.CurrentHP >= m.MaxHP {
		return nil
	}
	healed := min(mech.HPPerTurn, m.MaxHP-m.CurrentHP)
	m.CurrentHP += healed
	return []string{fmt.Sprintf("  ♻ %s regenerates %d HP (%d/%d).", m.Name, healed, m.CurrentHP, m.MaxHP)}
}

// noteDamageType records damage of a type that stops the monster's
// regeneration on its next turn.
func noteDamageType(m *types.MonsterInstance, dtype string, dmg int) {
	if m == nil || dmg <= 0 {
		return
	}
	if mech := m.Data.Mechanic("regeneration"); mech != nil && containsFold(mech.DisabledBy, dtype) {
		m.RegenBlocked = true
	}
}

// holdTick hurts the members a monster holds (and those under its lingering
// effects that burn each turn), and lets go of anyone it's no longer beside.
func holdTick(cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance) []string {
	var log []string
	reach := max(MonsterMeleeReach(m), 1)
	for i := range cs.Party {
		p := &cs.Party[i]
		if p.Fled {
			continue
		}
		kept := p.CombatState.Conditions[:0]
		var hurts []types.CombatCondition
		for _, c := range p.CombatState.Conditions {
			if c.Source != m.InstanceID {
				kept = append(kept, c)
				continue
			}
			if c.Hold && chebyshev(m.Pos, p.Pos) > reach {
				log = append(log, fmt.Sprintf("  %s is no longer holding %s.", m.Name, strings.ToLower(objectOf(whoName(cs, p)))))
				continue
			}
			kept = append(kept, c)
			if c.DamageDice != "" && p.Standing() {
				hurts = append(hurts, c)
			}
		}
		p.CombatState.Conditions = kept
		for _, c := range hurts {
			if !p.Standing() || cs.Phase != "active" {
				break
			}
			cs.Actor = i
			s := saveOf(p, save)
			dmg := ResolveDamageToPlayer(c.DamageDice, 0, false)
			dmg, rl := resistDamage(&p.CombatState, c.DamageType, dmg)
			who := whoName(cs, p)
			log = append(log, sfx.Tag(fmt.Sprintf("  %s %s %d %s damage (%s, %s).", who, verbFor(who, "take", "takes"), dmg, c.DamageType, m.Name, c.Name), hurtCues(cs, p, c.DamageType)...))
			log = append(log, rl...)
			log = append(log, damagePlayer(cs, s, dmg)...)
			if c.Name == "attached" {
				log = append(log, drunkFill(cs, p, m, dmg)...)
			}
		}
	}
	return log
}

// drunkFill counts the blood an attached stirge has drawn from p; at 10 it
// lets go (5e).
func drunkFill(cs *types.CombatSession, p *types.PartyCombatant, m *types.MonsterInstance, dmg int) []string {
	conds := p.CombatState.Conditions
	for i := range conds {
		if conds[i].Name != "attached" || conds[i].Source != m.InstanceID {
			continue
		}
		conds[i].Drained += dmg
		if conds[i].Drained < 10 {
			return nil
		}
		p.CombatState.Conditions = append(conds[:i], conds[i+1:]...)
		return []string{fmt.Sprintf("  %s has drunk its fill and lets go of %s.", m.Name, strings.ToLower(objectOf(whoName(cs, p))))}
	}
	return nil
}

// releaseHolds frees everyone a monster was holding (it died or fled).
func releaseHolds(cs *types.CombatSession, m *types.MonsterInstance) {
	for i := range cs.Party {
		conds := &cs.Party[i].CombatState.Conditions
		kept := (*conds)[:0]
		for _, c := range *conds {
			if !(c.Hold && c.Source == m.InstanceID) {
				kept = append(kept, c)
			}
		}
		*conds = kept
	}
}

// releaseLostHolds frees a member from grips whose monster is gone (dead or
// fled), as their turn starts.
func releaseLostHolds(cs *types.CombatSession, p *types.PartyCombatant) []string {
	var log []string
	kept := p.CombatState.Conditions[:0]
	for _, c := range p.CombatState.Conditions {
		if c.Hold {
			if m := FindMonster(cs, c.Source); m == nil || !m.Active() {
				log = append(log, fmt.Sprintf("  %s %s free of the %s.", whoName(cs, p), verbFor(whoName(cs, p), "are", "is"), c.Name))
				continue
			}
		}
		kept = append(kept, c)
	}
	p.CombatState.Conditions = kept
	return log
}

// playerEscapeTotal is a member's roll to break a grip: d20 + the better of
// their Strength and Dexterity (Athletics or Acrobatics).
func playerEscapeTotal(st *types.PlayerCombatState, save *types.SaveFile) int {
	stats := effectiveStats(save)
	mod := max(character.AbilityMod(character.AbilityScore(stats, "strength")), character.AbilityMod(character.AbilityScore(stats, "dexterity")))
	return RollD20() + mod + buffSaveBonus(st)
}

// heatedBody burns a member who hits the monster in melee (a remorhaz's hide).
func heatedBody(cs *types.CombatSession, save *types.SaveFile, m *types.MonsterInstance) []string {
	mech := m.Data.Mechanic("heated_body")
	if mech == nil || mech.Dice == "" || len(cs.Party) == 0 {
		return nil
	}
	p := actor(cs)
	dmg := ResolveDamageToPlayer(mech.Dice, 0, false)
	dmg, rl := resistDamage(&p.CombatState, mech.DamageType, dmg)
	who := whoName(cs, p)
	log := []string{sfx.Tag(fmt.Sprintf("  🔥 %s's hide sears %s: %d %s damage.", m.Name, strings.ToLower(objectOf(who)), dmg, mech.DamageType), hurtCues(cs, p, mech.DamageType)...)}
	log = append(log, rl...)
	return append(log, damagePlayer(cs, save, dmg)...)
}

// spawnTraits sets up what a monster brings into a fight: an invisible one
// starts (and stays) unseen.
func spawnTraits(m *types.MonsterInstance) {
	if m.Data.Mechanic("invisible") != nil {
		ApplyCondition(&m.Conditions, types.CombatCondition{Name: "invisible", DurationRounds: -1, Source: "trait"})
	}
}

// MagicResistant reports whether a monster has advantage on saves against
// spells (the Magic Resistance trait).
func MagicResistant(m *types.MonsterInstance) bool {
	return m != nil && m.Data.HasTrait("Magic Resistance")
}

// charmedBy reports whether a member is charmed by this monster, and so can't
// bring themselves to attack it.
func charmedBy(st *types.PlayerCombatState, m *types.MonsterInstance) bool {
	for _, c := range st.Conditions {
		if strings.EqualFold(c.Name, "charmed") && c.CasterID == m.InstanceID {
			return true
		}
	}
	return false
}

// rampage: when a gnoll's melee attack drops someone on its turn, it may move
// up to half its speed and make its bite against someone else (5e Rampage, a
// bonus action). The move draws no opportunity attack: whoever it dropped is
// the one acting, and they're down.
func rampage(mt *monsterTurn, cs *types.CombatSession, m *types.MonsterInstance) []string {
	mech := m.Data.Mechanic("bonus_attack_on_kill")
	if mech == nil || !mt.dropped || !m.Active() || cs.Phase != "active" || IsIncapacitated(m.Conditions) {
		return nil
	}
	idx := -1
	for i := range m.Data.Actions {
		if strings.EqualFold(m.Data.Actions[i].Name, mech.Attack) {
			idx = i
			break
		}
	}
	next := aiTarget(cs, m)
	if idx < 0 || next == nil {
		return nil
	}
	bite := &m.Data.Actions[idx]
	reach := max(MonsterMeleeReach(m), 1)
	log := []string{fmt.Sprintf("  🐾 %s's kill drives it into a rampage!", m.Name)}
	if mech.MovementAllowed && chebyshev(m.Pos, next.Pos) > reach {
		walk := m.Data.Speed.Walk
		if walk <= 0 {
			walk = 30
		}
		m.Data.Speed.Walk = max(walk/2, 5)
		log = append(log, ApplyMonsterMove(cs, m, MonsterDecision{Move: -1, TargetRange: reach, Action: "attack", ActionIndex: idx}, 1, nil)...)
		m.Data.Speed.Walk = walk
		if !m.Active() || cs.Phase != "active" {
			return log
		}
	}
	t := aiTarget(cs, m)
	if t == nil || !attackReaches(bite, chebyshev(m.Pos, t.Pos)) {
		return append(log, fmt.Sprintf("  %s can't reach anyone to bite.", m.Name))
	}
	mt.dropped = false
	return append(log, monsterAttack(mt, cs, m, bite, t)...)
}
