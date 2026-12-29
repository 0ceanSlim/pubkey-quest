package npc

import (
	"fmt"
	"log"
	"math"

	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/building"
	"pubkey-quest/cmd/server/game/condition"
	"pubkey-quest/cmd/server/game/effects"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/status"
	"pubkey-quest/cmd/server/game/survival"
	"pubkey-quest/types"
)

// Sleeping on the ground: out in the wild at night with nothing to sleep on,
// you can't have a night's sleep (that takes bedding: a bedroll, a blanket or a
// party's camp set). You can lie down on the bare ground, and you wake after a
// few hours, cold and stiff, having got back very little. Lie down again if you
// like. The night still goes on around you: the cold or the heat, and whatever
// finds you on the road (a road fight wakes you; see api/game/roadwait.go).
const (
	// GroundSleepMinutes is the longest you sleep on the ground before you wake.
	GroundSleepMinutes = 180
	// comfortGround is the ground's comfort, against a bedroll's 0.75: three
	// hours on it give back 1 fatigue (a bedroll's full night gives back 8).
	comfortGround = 0.25
)

// GroundSleepFor is how long a sleep on the ground lasts if it starts now:
// up to GroundSleepMinutes, never past the 6 AM wake time; 0 when it isn't
// time to sleep.
func GroundSleepFor(timeOfDay int) int {
	if !CanSleepNow(timeOfDay) {
		return 0
	}
	left := sleepWakeTime - timeOfDay
	if left <= 0 {
		left += 1440
	}
	return min(GroundSleepMinutes, left)
}

// CanSleepOnGround reports whether the player can sleep on the ground here and
// now: outdoors in the wild, at night, with no bedding (with bedding, make
// camp instead).
func CanSleepOnGround(state *types.SaveFile) bool {
	return state.Building == "" && isEnvironmentLocation(state.Location) &&
		GroundSleepFor(state.TimeOfDay) > 0 && !HasBedding(state)
}

// HandleGroundSleepAction sleeps on the ground for minutes (at most
// GroundSleepFor now: a road fight can cut it shorter). fire: a fire is going
// (survival: the cold).
func HandleGroundSleepAction(state *types.SaveFile, minutes int, fire bool, session SleepSessionProvider, npcIdsFunc func(location, district, building, room string, day, timeOfDay int) []string) (*types.GameActionResponse, error) {
	switch {
	case state.Building != "" || !isEnvironmentLocation(state.Location):
		return &types.GameActionResponse{Success: false, Message: "There's no sleeping on the ground here — that's for the wild.", Color: "yellow"}, nil
	case HasBedding(state):
		return &types.GameActionResponse{Success: false, Message: "You have bedding: make camp instead.", Color: "yellow"}, nil
	case GroundSleepFor(state.TimeOfDay) == 0:
		return &types.GameActionResponse{Success: false, Message: "It's not time to sleep yet — after 9 PM.", Color: "yellow"}, nil
	}
	if limit := GroundSleepFor(state.TimeOfDay); minutes <= 0 || minutes > limit {
		minutes = limit
	}
	return SleepOnGround(state, minutes, fire, session, npcIdsFunc)
}

// SleepOnGround sleeps minutes on the bare ground, unchecked: the leader's
// HandleGroundSleepAction checked it, and a party follower lies down beside them
// for as long as they did, bedding or not.
func SleepOnGround(state *types.SaveFile, minutes int, fire bool, session SleepSessionProvider, npcIdsFunc func(location, district, building, room string, day, timeOfDay int) []string) (*types.GameActionResponse, error) {
	if minutes <= 0 {
		return &types.GameActionResponse{Success: false, Message: "It's not time to sleep yet — after 9 PM.", Color: "yellow"}, nil
	}
	from := state.CurrentDay*1440 + state.TimeOfDay
	to := from + minutes
	state.CurrentDay, state.TimeOfDay = to/1440, to%1440
	state.TravelStopped = true // you lie down: nobody walks in their sleep

	// Time passes as in a wait: hunger builds, effects run their course
	// (fatigue doesn't build: you're asleep).
	ticked := effects.TickEffects(state, minutes, false)
	spoiled := condition.SpoilSlots(gameutil.CarriedSlotArrays(state), condition.Now(state))
	var vaultSpoiled []string
	state.Vault, vaultSpoiled = condition.SpoilVault(state.Vault, condition.Now(state))
	spoiled = append(spoiled, vaultSpoiled...)
	spoiled = append(spoiled, condition.BurnHeld(state, minutes)...)

	hpGain, manaGain := status.RestoreVitalsForRest(state, minutes)
	frac := min(float64(minutes)/float64(status.FullRestMinutes), 1)
	fatigueBack := int(math.Round(10.0 * comfortGround * frac))
	fatigueBack = min(fatigueBack, state.Fatigue)
	state.Fatigue -= fatigueBack
	weather := survival.Sleep(state, from, to, fire)
	status.UpdateFatiguePenaltyEffects(state)

	log.Printf("😴 slept on the ground %dm → +%d HP +%d mana, -%d fatigue (now %d)", minutes, hpGain, manaGain, fatigueBack, state.Fatigue)

	if database := db.GetDB(); database != nil {
		if states, err := building.GetAllBuildingStatesForDistrict(database, state.Location, state.District, state.TimeOfDay); err == nil && len(states) > 0 {
			session.UpdateBuildingStates(states, state.TimeOfDay)
		}
		session.UpdateNPCsAtLocation(npcIdsFunc(state.Location, state.District, state.Building, state.Room, state.CurrentDay, state.TimeOfDay), state.TimeOfDay/60)
	}
	delta := session.UpdateSnapshotAndCalculateDeltaProvider()

	h, m := minutes/60, minutes%60
	slept := fmt.Sprintf("%dh", h)
	if m > 0 {
		slept = fmt.Sprintf("%dh %dm", h, m)
	}
	msg := fmt.Sprintf("You sleep fitfully on the bare ground and wake after %s, cold and stiff.", slept)
	if fatigueBack > 0 {
		msg += fmt.Sprintf(" You feel a little less tired (fatigue -%d).", fatigueBack)
	} else {
		msg += " It hardly helped."
	}
	if hpGain > 0 || manaGain > 0 {
		msg += fmt.Sprintf(" (+%d HP, +%d mana)", hpGain, manaGain)
	}
	if CanSleepNow(state.TimeOfDay) {
		msg += " You could lie down again."
	}
	for _, s := range spoiled {
		msg += " 🍂 " + s
	}
	status.UpdateHungerPenaltyEffects(state)
	for _, w := range append(ticked, weather...) {
		if w.Message != "" && !w.Silent {
			msg += "\n" + w.Message
		}
	}
	return &types.GameActionResponse{
		Success: true,
		Message: msg,
		Color:   "yellow",
		Delta:   delta.ToMap(),
		Data: map[string]interface{}{
			"time_of_day": state.TimeOfDay,
			"current_day": state.CurrentDay,
			"fatigue":     state.Fatigue,
			"hunger":      state.Hunger,
			"hp":          state.HP,
			"max_hp":      state.MaxHP,
			"mana":        state.Mana,
			"max_mana":    state.MaxMana,
		},
	}, nil
}
