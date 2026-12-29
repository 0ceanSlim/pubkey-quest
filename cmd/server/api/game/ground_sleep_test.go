package game

import (
	"strings"
	"testing"

	"pubkey-quest/cmd/server/game/npc"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/types"
)

// groundSession is a player out on the Greywind road at night with nothing to
// sleep on, tired, and no fight due.
func groundSession(t *testing.T) *session.GameSession {
	t.Helper()
	sess := forgeSession(t)
	state := &sess.SaveData
	state.Location, state.District, state.Building, state.Room = "greywind-plains", "", "", ""
	state.TravelProgress, state.TravelStopped = 0.4, true
	state.CurrentDay, state.TimeOfDay = 5, 22*60
	state.Fatigue = 8
	state.Lim().LastEncounter = state.CurrentDay*1440 + state.TimeOfDay // the road's cooldown: no fight
	if npc.HasBedding(state) {
		t.Fatal("the forged session carries bedding")
	}
	return sess
}

// With no bedding there's no night's sleep in the wild; the ground gives three
// hours and a point of fatigue, and you can lie down again till 6 AM.
func TestSleepOnTheGround(t *testing.T) {
	sess := groundSession(t)
	state := &sess.SaveData

	if r := fishAction(t, sess, "sleep", nil); r.Success || state.TimeOfDay != 22*60 {
		t.Fatalf("slept the night with no bedding: %+v", r)
	}

	r := fishAction(t, sess, "sleep_ground", nil)
	if !r.Success {
		t.Fatalf("ground sleep refused: %+v", r)
	}
	if state.CurrentDay != 6 || state.TimeOfDay != 1*60 {
		t.Fatalf("after a ground sleep from 10 PM: day %d %02d:%02d, want day 6 01:00", state.CurrentDay, state.TimeOfDay/60, state.TimeOfDay%60)
	}
	if state.Fatigue != 7 {
		t.Errorf("fatigue %d after 3 hours on the ground, want 7", state.Fatigue)
	}
	if !strings.Contains(r.Message, "lie down again") {
		t.Errorf("the message doesn't offer another sleep: %q", r.Message)
	}

	// Again, and again: the last one stops at 6 AM.
	fishAction(t, sess, "sleep_ground", nil)
	state.Lim().LastEncounter = state.CurrentDay*1440 + state.TimeOfDay
	r = fishAction(t, sess, "sleep_ground", nil)
	if !r.Success || state.TimeOfDay != 6*60 {
		t.Fatalf("third ground sleep: %02d:%02d, %+v", state.TimeOfDay/60, state.TimeOfDay%60, r)
	}
	if strings.Contains(r.Message, "lie down again") {
		t.Errorf("offered another sleep at 6 AM: %q", r.Message)
	}
	// A whole night on the ground: 3 points back, a bedroll night gives 8.
	if state.Fatigue != 5 {
		t.Errorf("fatigue %d after a night of ground sleeps, want 5", state.Fatigue)
	}
	if r := fishAction(t, sess, "sleep_ground", nil); r.Success {
		t.Errorf("slept on the ground at 6 AM: %+v", r)
	}
}

// Bedding means camp, not the ground; a town isn't the wild.
func TestGroundSleepOnlyWithoutBedding(t *testing.T) {
	sess := groundSession(t)
	general := sess.SaveData.Inventory["general_slots"].([]interface{})
	general[0] = carrying("bedroll", 1)
	if r := fishAction(t, sess, "sleep_ground", nil); r.Success {
		t.Fatalf("slept on the ground with a bedroll: %+v", r)
	}
	if r := fishAction(t, sess, "sleep", nil); !r.Success || sess.SaveData.TimeOfDay != 6*60 {
		t.Fatalf("a bedroll camp didn't sleep to 6 AM: %+v", r)
	}

	town := forgeSession(t)
	town.SaveData.Building, town.SaveData.TimeOfDay = "", 22*60
	if r := fishAction(t, town, "sleep_ground", nil); r.Success {
		t.Fatalf("slept on the ground in town: %+v", r)
	}
}

// The road doesn't sleep: a fight that finds you on the ground wakes you when
// it comes.
func TestAFightWakesYouOnTheGround(t *testing.T) {
	sess := groundSession(t)
	state := &sess.SaveData
	state.Lim().LastEncounter = 0
	start := state.CurrentDay*1440 + state.TimeOfDay
	seed := waitSeed(t, sess, 180, true, func(cut int) bool { return cut < 180 })
	seedRoadWait(t, seed)
	r := fishAction(t, sess, "sleep_ground", nil)
	if !r.Success {
		t.Fatalf("ground sleep refused: %+v", r)
	}
	if r.Data["combat_started"] == nil && r.Data["encounter_unaware"] == nil {
		t.Fatalf("no fight came: %+v", r)
	}
	if !strings.Contains(r.Message, "Something wakes you") {
		t.Errorf("the message doesn't say a fight woke you: %q", r.Message)
	}
	if slept := state.CurrentDay*1440 + state.TimeOfDay - start; slept >= 180 {
		t.Errorf("slept %d minutes through the fight", slept)
	}
}

// A camp set alone beds you down for the night at a bedroll's comfort, as it
// does a party (it's bedding, so the ground isn't offered).
func TestACampSetCampsOnePlayer(t *testing.T) {
	sess := groundSession(t)
	sess.SaveData.Inventory["general_slots"] = []interface{}{carrying("camp-set", 1)}
	if r := fishAction(t, sess, "sleep_ground", nil); r.Success {
		t.Fatalf("slept on the ground with a camp set: %+v", r)
	}
	r := fishAction(t, sess, "sleep", nil)
	if !r.Success || sess.SaveData.TimeOfDay != 6*60 {
		t.Fatalf("a camp set didn't camp to 6 AM: %+v", r)
	}
	if sess.SaveData.Fatigue != 0 { // 8 hours at bedroll comfort: 8 back
		t.Errorf("fatigue %d after a night under a camp set, want 0", sess.SaveData.Fatigue)
	}
}

// A party beds down in the wild when everyone has a bedroll or a blanket (or
// anyone has a camp set); anyone with neither keeps it up, and is named.
func TestPartyBedsWithBlankets(t *testing.T) {
	with := func(name string, items ...string) *types.SaveFile {
		s := &types.SaveFile{D: name, Inventory: map[string]interface{}{}}
		var slots []interface{}
		for _, id := range items {
			slots = append(slots, carrying(id, 1))
		}
		s.Inventory["general_slots"] = slots
		return s
	}
	if kind, err := partyBedKind("", []*types.SaveFile{with("Ada", "bedroll"), with("Bo", "blanket")}); err != nil || kind != "wild" {
		t.Errorf("bedroll + blanket: %q, %v; want wild", kind, err)
	}
	if kind, err := partyBedKind("", []*types.SaveFile{with("Ada", "bedroll"), with("Bo"), with("Cy", "camp-set")}); err != nil || kind != "camp" {
		t.Errorf("a camp set: %q, %v; want camp", kind, err)
	}
	_, err := partyBedKind("", []*types.SaveFile{with("Ada", "blanket"), with("Bo")})
	if err == nil || !strings.Contains(err.Error(), "Bo needs a bedroll or a blanket") || strings.Contains(err.Error(), "Ada") {
		t.Errorf("no bedding for Bo: %v", err)
	}
}

// A blanket camps the night at a blanket's comfort, 6 back for 8 hours against
// a bedroll's 8 (a follower's "wild" night runs the same camp).
func TestABlanketSleepsAtBlanketComfort(t *testing.T) {
	sess := groundSession(t)
	sess.SaveData.Inventory["general_slots"] = []interface{}{carrying("blanket", 1)}
	if r := fishAction(t, sess, "sleep", nil); !r.Success || sess.SaveData.Fatigue != 2 {
		t.Fatalf("blanket night: fatigue %d (want 2), %+v", sess.SaveData.Fatigue, r)
	}
}
