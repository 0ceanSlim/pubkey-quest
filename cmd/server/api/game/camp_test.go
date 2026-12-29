package game

import "testing"

// Making camp on the road stops the trip: you wake where you lay down, not
// further along (or arrived) for the hours you slept.
func TestCampingStopsTheTrip(t *testing.T) {
	sess := bobSession(t)
	sess.SaveData.Location, sess.SaveData.District, sess.SaveData.Building = "merchants-highway", "kingdom-east", ""
	sess.SaveData.TimeOfDay, sess.SaveData.TravelProgress, sess.SaveData.TravelStopped = 1300, 0.4, false
	sess.PlaceKey = "road"
	sess.SaveData.Inventory["general_slots"] = []interface{}{carrying("bedroll", 1)} // camp takes bedding

	r := lockAction(t, sess, "sleep", nil)
	if !r.Success {
		t.Fatalf("can't camp on the road: %s", r.Message)
	}
	if s := sess.SaveData; s.Location != "merchants-highway" || s.TravelProgress != 0.4 || !s.TravelStopped {
		t.Errorf("woke at %s, %.0f%% along, stopped=%v; want where you lay down, stopped",
			s.Location, s.TravelProgress*100, s.TravelStopped)
	}
}

// So does lying down on the bare ground.
func TestGroundSleepStopsTheTrip(t *testing.T) {
	sess := groundSession(t)
	sess.SaveData.TravelStopped = false
	if r := fishAction(t, sess, "sleep_ground", nil); !r.Success {
		t.Fatalf("can't sleep on the ground on the road: %s", r.Message)
	}
	if s := sess.SaveData; s.TravelProgress != 0.4 || !s.TravelStopped {
		t.Errorf("woke %.0f%% along, stopped=%v; want where you lay down, stopped", s.TravelProgress*100, s.TravelStopped)
	}
}
