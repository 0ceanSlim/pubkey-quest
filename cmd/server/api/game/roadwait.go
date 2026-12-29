package game

import (
	"math/rand"
	"time"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/encounter"
	"pubkey-quest/cmd/server/game/gametime"
	"pubkey-quest/cmd/server/game/travel"
	"pubkey-quest/cmd/server/social"
	"pubkey-quest/types"
)

// roadWait is a wait out on the road whose road fight was rolled before the
// clock moved, so that when something finds you the wait stops there rather
// than running its full length first.
type roadWait struct {
	asked int  // the minutes asked for
	cut   int  // the minutes waited: asked, or when something found you
	fight bool // something finds you at the end of the (cut) wait
}

// interrupted is whether the wait was cut short by a fight.
func (w *roadWait) interrupted() bool { return w != nil && w.fight && w.cut < w.asked }

// planRoadWait rolls a road wait's fight before the wait runs. nil when the
// wait isn't out on the road (or isn't a valid wait): the action then runs as
// any other. On a hit it rewrites params["minutes"] to when the fight comes.
func planRoadWait(sess *GameSession, params map[string]any) *roadWait {
	return planRoadWaitWith(sess, params, roadWaitDice())
}

// roadWaitDice are the dice a road wait rolls (tests seed them).
var roadWaitDice = func() *rand.Rand { return rand.New(rand.NewSource(time.Now().UnixNano())) }

// planRoadWaitWith is planRoadWait with the dice passed in (tests). One roll
// covers the whole wait, at the odds a travel tick of that length has
// (encounter.RoadChance, more at night), so waiting is no more dangerous than
// it was. A monster turns up on one of the wait's 15-minute steps, never
// inside the road's cooldown, and only when the road has something abroad at
// that hour.
func planRoadWaitWith(sess *GameSession, params map[string]any, rng *rand.Rand) *roadWait {
	state := &sess.SaveData
	asked := waitMinutesAsked(params)
	if asked == 0 || !onTheRoad(sess) {
		return nil
	}
	w := &roadWait{asked: asked, cut: asked}

	start := state.CurrentDay*1440 + state.TimeOfDay
	earliest := 0 // minutes into the wait before the road's cooldown lifts
	if last := state.Lim().LastEncounter; last > 0 {
		earliest = max(0, last+encounter.CooldownMinutes-start)
	}
	if earliest > asked {
		return w // still too soon after the last fight
	}
	rate := 1.0
	if types.IsNight(state.TimeOfDay) {
		rate = gametime.Config().NightEncounterMultiplier
	}
	if rng.Float64() >= encounter.RoadChance(asked-earliest, rate) {
		return w
	}
	at := earliest + rng.Intn(asked-earliest+1)
	at = min(asked, max(waitStepMinutes, (at+waitStepMinutes-1)/waitStepMinutes*waitStepMinutes))
	if !roadMonstersAbroad(state.Location, (start+at)%1440) {
		return w
	}
	w.cut, w.fight = at, true
	params["minutes"] = float64(at)
	return w
}

// waitMinutesAsked is a wait action's length in minutes, 0 when it isn't one
// the wait accepts (gametime.HandleWaitAction rejects those itself).
func waitMinutesAsked(params map[string]any) int {
	if m, ok := params["minutes"].(float64); ok {
		if n := int(m); n >= waitStepMinutes && n <= waitMaxMinutes {
			return n
		}
		return 0
	}
	if h, ok := params["hours"].(float64); ok {
		if n := int(h); n >= 1 && n <= 6 {
			return n * 60
		}
	}
	return 0
}

// onTheRoad is whether a road fight can find this player: out in a travel
// environment, not at a point of interest, not already in a fight or an
// encounter, and not following a party leader (theirs is the roll).
func onTheRoad(sess *GameSession) bool {
	state := &sess.SaveData
	if sess.ActiveCombat != nil || sess.PendingEncounter != nil || sess.ActivePOI != nil || state.Building != "" {
		return false
	}
	if social.IsFollower(sess.Npub) {
		return false
	}
	env := travel.GetEnvironmentData(state.Location)
	return env != nil && env.TravelTime > 0
}

// roadMonstersAbroad is whether the road's biome has a monster out at this
// time of day (night monsters after dark, day monsters by day).
func roadMonstersAbroad(location string, timeOfDay int) bool {
	biome, err := serverdb.GetEnvironmentType(location)
	if err != nil || biome == "" {
		return false
	}
	refs, err := serverdb.GetMonstersByBiome(biome)
	if err != nil {
		return false
	}
	for _, r := range refs {
		if gametime.MonsterActiveAt(r.Active, timeOfDay) {
			return true
		}
	}
	return false
}
