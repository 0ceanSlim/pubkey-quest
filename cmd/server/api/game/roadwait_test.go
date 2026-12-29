package game

import (
	"math/rand"
	"strings"
	"testing"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/poi"
	"pubkey-quest/cmd/server/session"
)

// waitSeed finds dice for which a road wait of these minutes, from this
// session's state, does (or doesn't) meet a fight, and when.
func waitSeed(t *testing.T, sess *session.GameSession, minutes int, fight bool, ok func(cut int) bool) int64 {
	t.Helper()
	for seed := int64(1); seed < 5000; seed++ {
		w := planRoadWaitWith(sess, map[string]any{"minutes": float64(minutes)}, rand.New(rand.NewSource(seed)))
		if w != nil && w.fight == fight && ok(w.cut) {
			return seed
		}
	}
	t.Fatalf("no dice give a road wait with fight=%v", fight)
	return 0
}

func seedRoadWait(t *testing.T, seed int64) {
	old := roadWaitDice
	roadWaitDice = func() *rand.Rand { return rand.New(rand.NewSource(seed)) }
	t.Cleanup(func() { roadWaitDice = old })
}

// Waiting six hours from 11:51 PM passes six hours: 5:51 AM the next day.
func TestWaitPastMidnight(t *testing.T) {
	sess := forgeSession(t)
	state := &sess.SaveData
	state.CurrentDay, state.TimeOfDay = 5, 23*60+51

	r := fishAction(t, sess, "wait", map[string]any{"minutes": float64(360)})
	if !r.Success {
		t.Fatalf("wait refused: %+v", r)
	}
	if state.CurrentDay != 6 || state.TimeOfDay != 5*60+51 {
		t.Fatalf("after 6 hours from day 5 11:51 PM: day %d, %02d:%02d", state.CurrentDay, state.TimeOfDay/60, state.TimeOfDay%60)
	}
}

// Out on the road at night, a fight that finds you stops the wait when it
// comes: the clock moves only as far as the fight, across midnight, and the
// fight moves it no further.
func TestARoadFightCutsTheWaitShort(t *testing.T) {
	sess := forgeSession(t)
	state := &sess.SaveData
	road := func() {
		state.Location, state.District, state.Building, state.Room = "greywind-plains", "", "", ""
		state.TravelProgress, state.TravelStopped = 0.4, true
		state.CurrentDay, state.TimeOfDay = 5, 23*60
		state.Lim().LastEncounter = 0
		sess.ActiveCombat, sess.PendingEncounter = nil, nil
	}
	road()
	start := state.CurrentDay*1440 + state.TimeOfDay

	// Found after midnight, before the six hours are up.
	seed := waitSeed(t, sess, 360, true, func(cut int) bool { return cut > 60 && cut < 360 })
	cut := planRoadWaitWith(sess, map[string]any{"minutes": float64(360)}, rand.New(rand.NewSource(seed))).cut
	seedRoadWait(t, seed)
	r := fishAction(t, sess, "wait", map[string]any{"minutes": float64(360)})
	if !r.Success {
		t.Fatalf("wait refused: %+v", r)
	}
	if r.Data["combat_started"] == nil && r.Data["encounter_unaware"] == nil {
		t.Fatalf("no fight came: %+v", r)
	}
	if !strings.Contains(r.Message, "before the wait is up") {
		t.Errorf("the message doesn't say the wait was cut short: %q", r.Message)
	}
	if now := state.CurrentDay*1440 + state.TimeOfDay; now != start+cut {
		t.Fatalf("waited %d minutes, want %d (the fight's minute)", now-start, cut)
	}
	if state.CurrentDay != 6 {
		t.Errorf("the wait didn't cross midnight: day %d", state.CurrentDay)
	}
	if state.Lim().LastEncounter != start+cut {
		t.Errorf("the road's cooldown starts at %d, want the fight's minute %d", state.Lim().LastEncounter, start+cut)
	}
	// The fight blocks another wait until it's over.
	if r := fishAction(t, sess, "wait", map[string]any{"minutes": float64(360)}); r.Success {
		t.Fatalf("waited again mid-fight: %+v", r)
	}
	if now := state.CurrentDay*1440 + state.TimeOfDay; now != start+cut {
		t.Errorf("the clock moved %d minutes during the fight", now-start-cut)
	}

	// Nothing finds you: the whole six hours pass and no fight comes.
	road()
	seedRoadWait(t, waitSeed(t, sess, 360, false, func(int) bool { return true }))
	r = fishAction(t, sess, "wait", map[string]any{"minutes": float64(360)})
	if !r.Success || r.Data["combat_started"] != nil || r.Data["encounter_unaware"] != nil {
		t.Fatalf("a quiet wait: %+v", r)
	}
	if now := state.CurrentDay*1440 + state.TimeOfDay; now != start+360 {
		t.Fatalf("a quiet wait passed %d minutes, want 360", now-start)
	}

	// An hour after a fight the road's cooldown keeps it quiet, however the
	// dice fall: the wait runs its length.
	road()
	state.Lim().LastEncounter = start - 60
	for seed := int64(1); seed < 200; seed++ {
		if w := planRoadWaitWith(sess, map[string]any{"minutes": float64(240)}, rand.New(rand.NewSource(seed))); w == nil || w.fight || w.cut != 240 {
			t.Fatalf("inside the cooldown, seed %d: %+v", seed, w)
		}
	}
	// ...and once it lifts mid-wait, a fight comes only after it has.
	for seed := int64(1); seed < 500; seed++ {
		if w := planRoadWaitWith(sess, map[string]any{"minutes": float64(360)}, rand.New(rand.NewSource(seed))); w != nil && w.fight && w.cut < 300 {
			t.Fatalf("seed %d: a fight %d minutes in, inside the cooldown (lifts at 300)", seed, w.cut)
		}
	}

	// In town there's no road to roll: the wait is the plain one.
	road()
	state.Location, state.District = "goldenhaven", "east"
	if w := planRoadWait(sess, map[string]any{"minutes": float64(360)}); w != nil {
		t.Errorf("a town wait was planned as a road wait: %+v", w)
	}
}

// Time spent inside a place on the road isn't walking: mining out the Flooded
// Mine while you were still on the move used to carry you on to Goldenhaven.
func TestTimeInsideAPlaceDoesntWalkYouOn(t *testing.T) {
	sess := wharfSession(t, "pick-miners")
	mine, err := serverdb.GetPOIByID("flooded-mine")
	if err != nil {
		t.Fatal(err)
	}
	state := &sess.SaveData
	state.Location, state.District, state.Building = mine.ParentEnvironment, "", ""
	state.TravelProgress, state.TravelStopped = mine.Position, false
	sess.ActivePOI = &poi.Session{POIID: mine.ID, Title: mine.Name, Nodes: mine.Nodes, CurrentNode: "mine-shaft-bottom"}

	for range 4 {
		if r := fishAction(t, sess, "wait", map[string]any{"minutes": float64(360)}); !r.Success || r.Data["arrived"] != nil {
			t.Fatalf("a wait inside: %+v", r)
		}
	}
	if state.Location != mine.ParentEnvironment || state.TravelProgress != mine.Position {
		t.Fatalf("a day inside the mine moved you to %s at %.2f, want %s at %.2f",
			state.Location, state.TravelProgress, mine.ParentEnvironment, mine.Position)
	}

	// Out again, the road walks on as before.
	sess.ActivePOI = nil
	fishAction(t, sess, "wait", map[string]any{"minutes": float64(15)})
	if state.TravelProgress == mine.Position && state.Location == mine.ParentEnvironment {
		t.Error("walking stopped for good after the mine")
	}
}
