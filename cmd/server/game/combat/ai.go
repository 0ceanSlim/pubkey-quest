package combat

import (
	"fmt"
	"strings"

	"pubkey-quest/types"
)

// MonsterDecision describes what a monster will do on its turn.
type MonsterDecision struct {
	Move        int    // Intent: -1 = move closer, 0 = stay, +1 = move farther (away)
	TargetRange int    // Range the monster is trying to reach during movement
	Action      string // "attack", "retreat", "escape", "none"
	ActionIndex int    // Index into monster.Data.Actions to use
}

// fleeMinPlayerRange is the minimum Chebyshev distance to the player required
// before a wounded monster will try to flee. If the player is adjacent/nearby,
// the monster is cornered and fights instead.
const fleeMinPlayerRange = 3

// atGridEdge reports whether the position lies on any outer edge of the grid.
// Wounded monsters escape combat once they reach an edge with the player still far.
func atGridEdge(pos types.Position, gridW, gridH int) bool {
	return pos.X == 0 || pos.Y == 0 || pos.X == gridW-1 || pos.Y == gridH-1
}

// adjustPreferredRange shifts a monster's preferred range based on aggression + HP.
// Aggressive monsters press in at full health; cautious ones back off when wounded.
func adjustPreferredRange(preferred int, aggression string, hpFraction float64) int {
	switch aggression {
	case "berserker":
		// Always crash into melee, regardless of JSON preference.
		return 0
	case "aggressive":
		// At healthy HP, push one step closer than configured preference.
		if hpFraction >= 0.75 && preferred > 0 {
			return preferred - 1
		}
	case "cautious":
		// When wounded (but not fleeing), open up more distance.
		if hpFraction < 0.75 && preferred < 6 {
			return preferred + 1
		}
	}
	return preferred
}

// effectivePreferredRange returns the aggression/HP-adjusted range the monster wants to hold.
func effectivePreferredRange(monster *types.MonsterInstance) int {
	preferred := monster.Data.Behavior.PreferredRange
	if preferred == 0 && monster.Data.PreferredRange != 0 {
		preferred = monster.Data.PreferredRange
	}
	aggression := monster.Data.Behavior.Aggression
	if aggression == "" {
		aggression = "aggressive"
	}
	hpFraction := float64(monster.CurrentHP) / float64(monster.MaxHP)
	return adjustPreferredRange(preferred, aggression, hpFraction)
}

// monsterRange is the range from a monster to the party member it's going after.
func monsterRange(cs *types.CombatSession, monster *types.MonsterInstance) int {
	t := aiTarget(cs, monster)
	if t == nil {
		return noTargetRange
	}
	return chebyshev(monster.Pos, t.Pos)
}

// DecideMonsterAction runs the monster AI decision tree and returns its chosen turn.
// Movement is chosen here; the final attack is resolved *after* ApplyMonsterMove runs
// via RefreshAttackDecision, so monsters that can cover multiple cells this turn still
// pick a valid attack at their actual post-move range.
func DecideMonsterAction(cs *types.CombatSession, monster *types.MonsterInstance) MonsterDecision {
	// Flee when badly wounded (berserkers never flee, cornered monsters can't).
	hpFraction := float64(monster.CurrentHP) / float64(monster.MaxHP)
	aggression := monster.Data.Behavior.Aggression
	if aggression == "" {
		aggression = "aggressive"
	}
	r := monsterRange(cs, monster)
	wantsToFlee := hpFraction <= monster.Data.Behavior.FleeThreshold && aggression != "berserker" &&
		!HasCondition(monster.Conditions, "dueled") // a compelled duel holds it to the fight
	if wantsToFlee && r >= fleeMinPlayerRange {
		// Already at an edge → escape this turn.
		if atGridEdge(monster.Pos, cs.GridWidth, cs.GridHeight) {
			return MonsterDecision{Move: 0, Action: "escape"}
		}
		// Otherwise break toward the edge (away from the player). TargetRange=6 lets
		// ApplyMonsterMove run the monster the full length of its speed until it
		// bumps the grid boundary.
		return MonsterDecision{Move: 1, TargetRange: 6, Action: "retreat"}
	}

	preferred := effectivePreferredRange(monster)
	if preferred < 1 {
		preferred = 1 // adjacent is as close as two combatants get
	}

	move := 0
	switch {
	case r > preferred:
		move = -1
	case r < preferred:
		move = 1
	}

	// Already where it wants to be with an attack it can make (in range and in
	// sight)? Attack without moving. In range but cut off by cover? Close in to
	// find a line.
	if move == 0 {
		if idx := selectActionFor(cs, monster); idx >= 0 {
			return MonsterDecision{Move: 0, TargetRange: preferred, Action: "attack", ActionIndex: idx}
		}
		move = -1
	}

	// Commit to movement; the attack is resolved post-move once the actual range is known.
	return MonsterDecision{Move: move, TargetRange: preferred, Action: "none"}
}

// RefreshAttackDecision picks the best attack for the actual range after movement.
// Upgrades a "none" decision to "attack" when an action is now usable at the post-move range.
// Upgrades a "retreat" decision to "escape" when the monster reached an edge with the
// player still at least fleeMinPlayerRange cells away.
func RefreshAttackDecision(cs *types.CombatSession, monster *types.MonsterInstance, decision MonsterDecision) MonsterDecision {
	switch decision.Action {
	case "escape":
		return decision
	case "retreat":
		if monsterRange(cs, monster) >= fleeMinPlayerRange &&
			atGridEdge(monster.Pos, cs.GridWidth, cs.GridHeight) {
			decision.Action = "escape"
		}
		return decision
	}
	idx := selectActionFor(cs, monster)
	if idx >= 0 {
		decision.Action = "attack"
		decision.ActionIndex = idx
	} else {
		decision.Action = "none"
	}
	return decision
}

// actionReaches reports whether an attack action can reach currentRange.
func actionReaches(action types.MonsterAction, currentRange int) bool {
	switch action.Type {
	case "melee_attack":
		reach := 1 // Default melee = adjacent (Range 0–1)
		if action.Reach != nil && *action.Reach > 0 {
			reach = *action.Reach
		}
		return currentRange <= reach
	case "ranged_attack":
		maxRange := 3 // Fallback
		if action.RangeLong != nil {
			maxRange = *action.RangeLong
		} else if action.Range != nil {
			maxRange = *action.Range
		}
		return currentRange <= maxRange
	}
	return false
}

// selectActionFor returns the index of the action the monster takes against
// its target from where it stands (in sight; see chooseMonsterAction), or -1.
func selectActionFor(cs *types.CombatSession, monster *types.MonsterInstance) int {
	t := aiTarget(cs, monster)
	if t == nil {
		return -1
	}
	if visible, _ := Sight(cs, monster.Pos, t.Pos); !visible {
		return -1
	}
	return chooseMonsterAction(cs, monster, t, chebyshev(monster.Pos, t.Pos))
}

// MonsterMeleeReach returns the max reach among the monster's melee actions.
// Returns 0 if the monster has no melee actions.
func MonsterMeleeReach(monster *types.MonsterInstance) int {
	max := 0
	for _, a := range monster.Data.Actions {
		if a.Type != "melee_attack" {
			continue
		}
		reach := 1
		if a.Reach != nil && *a.Reach > 0 {
			reach = *a.Reach
		}
		if reach > max {
			max = reach
		}
	}
	return max
}

// ApplyMonsterMove moves the monster on the grid toward or away from its target.
// It routes by terrain cost (around cover, through rough ground only when it's
// worth it) to the best cell for what it wants this turn — see pickMonsterGoal —
// and walks as far along that route as its speed allows. It can pass through
// other monsters but never through a player, and never ends on an occupied cell.
// Movement budget is monster.Data.Speed.Walk / 5 (falls back to 6 if unset).
//
// oaTrigger, if non-nil, is called at most once — on the first step that takes
// the monster from within the player's melee reach to outside it. The callback
// must itself enforce reaction/disengage rules; its returned log entries are
// appended to the move log.
func ApplyMonsterMove(cs *types.CombatSession, monster *types.MonsterInstance, decision MonsterDecision, playerMeleeReach int, oaTrigger func() []string) []string {
	return applyMonsterMove(cs, monster, decision, playerMeleeReach, oaTrigger, nil)
}

// applyMonsterMove is ApplyMonsterMove with a kill handler for a trap that
// finishes the monster on the way (loot, XP). Without one, a trap leaves it on
// 1 HP.
func applyMonsterMove(cs *types.CombatSession, monster *types.MonsterInstance, decision MonsterDecision, playerMeleeReach int, oaTrigger func() []string, onTrapKill func() []string) []string {
	if decision.Move == 0 {
		return nil
	}
	if IsSpeedZero(monster.Conditions) {
		return []string{fmt.Sprintf("  %s is held fast and can't move.", monster.Name)}
	}
	target := aiTarget(cs, monster)
	if target == nil {
		return nil
	}

	speed := monster.Data.Speed.Walk
	if speed <= 0 {
		speed = 30
	}
	budget := speed / 5

	pm := shortestPaths(cs, monster.Pos, moveRules{moverID: monster.InstanceID, planCost: monsterPlanCost(cs, monster)})
	goal, ok := pickMonsterGoal(cs, monster, target, decision, pm)
	if !ok {
		return nil
	}
	path := pm.pathTo(goal)

	// How far along the route this turn's movement reaches, backing off to the
	// last cell it may actually stop on (it can't end inside another monster).
	stop := -1
	spent := 0
	for i, p := range path {
		prev := monster.Pos
		if i > 0 {
			prev = path[i-1]
		}
		c, ok := stepCost(cs, prev, p)
		if !ok || spent+c > budget {
			break
		}
		spent += c
		stop = i
	}
	for stop >= 0 && !endable(cs, path[stop], monster.InstanceID) {
		stop--
	}
	if stop < 0 {
		return nil
	}

	var oaLog, trapLog []string
	oaFired := false
	player := playerPos(cs)
	for _, p := range path[:stop+1] {
		prevPR := chebyshev(player, monster.Pos)
		monster.Pos = p

		// A trap: a failed save can hurt it, knock it down, or stop it here
		// (only where it may stand — it can't stop inside another monster).
		if l, d, halt := monsterTrap(cs, monster, p); l != nil {
			trapLog = append(trapLog, l...)
			if d > 0 {
				if onTrapKill == nil && d >= monster.CurrentHP {
					d = monster.CurrentHP - 1
				}
				applyDamageToMonster(monster, d)
				if !monster.IsAlive {
					trapLog = append(trapLog, onTrapKill()...)
					break
				}
			}
			if halt && endable(cs, p, monster.InstanceID) {
				break
			}
		}

		// Opportunity attack check: monster left the player's melee reach.
		newPR := chebyshev(player, monster.Pos)
		if !oaFired && oaTrigger != nil && playerMeleeReach > 0 &&
			prevPR <= playerMeleeReach && newPR > playerMeleeReach {
			if entries := oaTrigger(); entries != nil {
				oaLog = append(oaLog, entries...)
			}
			oaFired = true
			// If the OA killed the monster, stop moving.
			if !monster.IsAlive {
				break
			}
		}
	}

	dir := "toward you"
	if decision.Move > 0 {
		dir = "away from you"
	}
	out := []string{fmt.Sprintf("  %s moves %s. (range: %d)", monster.Name, dir, chebyshev(player, monster.Pos))}
	if t := terrainAt(cs, monster.Pos); t == "high_ground" || t == "deep_water" {
		out[0] = fmt.Sprintf("  %s moves %s, onto the %s. (range: %d)", monster.Name, dir,
			strings.ToLower(terrainName(cs, t)), chebyshev(player, monster.Pos))
	}
	out = append(out, trapLog...)
	return append(out, oaLog...)
}

// monsterPlanCost is the extra route cost a monster puts on cells it would
// rather avoid: hazards, and deep water when it can't swim.
func monsterPlanCost(cs *types.CombatSession, m *types.MonsterInstance) func(types.Position) int {
	swims := m.Data.Speed.Swim > 0 || m.Data.Speed.Fly > 0
	return func(p types.Position) int {
		t := terrainTypeAt(cs, p)
		extra := 0
		if t.Damage != "" {
			extra += 6
		}
		if t.Swim && !swims {
			extra += 3
		}
		if t.Trap != nil && m.Data.Speed.Fly <= 0 {
			extra += trapPlanCost
		}
		return extra
	}
}

// pickMonsterGoal chooses where the monster heads this turn, from every cell it
// can route to:
//   - retreating: the nearest board edge, preferring ones far from its target;
//   - closing in: a cell within its preferred range that has a line of sight
//     to the target. Ranged monsters favour cells where the target would see
//     them through cover, and high ground; cautious ones care about cover more;
//   - backing off: a cell at least its preferred range away, again favouring cover.
//
// When no such cell can be reached, it settles for the reachable cell nearest
// (or farthest, when backing off) the target. Scores are route cost × 10 plus
// preferences; lowest wins, ties to the top-left for determinism.
func pickMonsterGoal(cs *types.CombatSession, m *types.MonsterInstance, target *types.PartyCombatant, decision MonsterDecision, pm pathMap) (types.Position, bool) {
	preferred := decision.TargetRange
	if preferred < 1 {
		preferred = 1
	}
	ranged := preferred > 1
	cautious := m.Data.Behavior.Aggression == "cautious"

	var best types.Position
	bestScore, found := 0, false
	consider := func(p types.Position, score int) {
		if !found || score < bestScore || (score == bestScore && (p.Y < best.Y || (p.Y == best.Y && p.X < best.X))) {
			best, bestScore, found = p, score, true
		}
	}
	preference := func(p types.Position) int {
		bonus := 0
		if ranged || cautious {
			if visible, cover := Sight(cs, target.Pos, p); visible && cover > 0 {
				w := 3
				if cautious {
					w = 5
				}
				bonus -= w * cover / 2
			}
		}
		if ranged && terrainTypeAt(cs, p).RangedBonus > 0 {
			bonus -= 8
		}
		return bonus
	}

	for p, plan := range pm.plan {
		if p != m.Pos && !endable(cs, p, m.InstanceID) {
			continue
		}
		r := chebyshev(p, target.Pos)
		switch {
		case decision.Action == "retreat" || decision.Action == "escape":
			if atGridEdge(p, cs.GridWidth, cs.GridHeight) {
				consider(p, plan*10-3*r)
			}
		case decision.Move < 0:
			if r <= preferred && r >= 1 {
				if visible, _ := Sight(cs, p, target.Pos); visible {
					consider(p, plan*10+preference(p)-r)
				}
			}
		default:
			if r >= preferred {
				consider(p, plan*10+preference(p))
			}
		}
	}
	if found {
		return best, best != m.Pos
	}

	// Nothing ideal is reachable: just make progress.
	for p, plan := range pm.plan {
		if p != m.Pos && !endable(cs, p, m.InstanceID) {
			continue
		}
		r := chebyshev(p, target.Pos)
		if decision.Move < 0 {
			if r >= 1 {
				consider(p, r*100+plan)
			}
		} else {
			consider(p, -r*100+plan)
		}
	}
	return best, found && best != m.Pos
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// formatModifier turns an integer into "+N" or "-N" string.
func formatModifier(mod int) string {
	if mod >= 0 {
		return fmt.Sprintf("+%d", mod)
	}
	return fmt.Sprintf("%d", mod)
}

// IsRangedAction returns true if the action type indicates a ranged attack.
func IsRangedAction(actionType string) bool {
	return strings.Contains(strings.ToLower(actionType), "ranged")
}
