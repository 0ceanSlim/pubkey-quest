package game

import (
	"pubkey-quest/cmd/server/api/data"
	"pubkey-quest/cmd/server/game/npc"
)

// Sleeping on the ground (npc/ground_sleep.go): the Wait window's "Sleep on
// the ground" at bedtime in the wild with no bedding. A few hours, then you
// wake; lie down again if you like. It's a road wait as far as the road is
// concerned: something can find you, and a fight wakes you (roadwait.go).

// planGroundSleep fills in how long the sleep runs (the client sends none) and
// rolls the road's fight for it, like a wait. nil when there's no road fight to
// plan (the sleep itself says why it can't happen).
func planGroundSleep(sess *GameSession, params map[string]any) *roadWait {
	if !npc.CanSleepOnGround(&sess.SaveData) {
		return nil
	}
	params["minutes"] = float64(npc.GroundSleepFor(sess.SaveData.TimeOfDay))
	return planRoadWait(sess, params)
}

// handleGroundSleep sleeps on the ground for params["minutes"] (cut short when
// a road fight comes), or as long as it can.
func handleGroundSleep(sess *GameSession, params map[string]any) (*GameActionResponse, error) {
	minutes := 0
	if m, ok := params["minutes"].(float64); ok {
		minutes = int(m)
	}
	resp, err := npc.HandleGroundSleepAction(&sess.SaveData, minutes, partyFire(sess), sess, data.GetNPCIDsAtLocation)
	if err != nil || resp == nil {
		return nil, err
	}
	return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Delta: resp.Delta, Data: resp.Data}, nil
}
