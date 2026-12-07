package housing_test

import (
	"testing"

	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/npc"
	"pubkey-quest/types"
)

func TestRentals(t *testing.T) {
	state := &types.SaveFile{CurrentDay: 5, TimeOfDay: 1300}

	if gameutil.HasActiveRental(state, "sailors_tavern") {
		t.Error("no rental yet")
	}

	gameutil.AddRental(state, "sailors_tavern", 6, 1439) // through day 6
	if !gameutil.HasActiveRental(state, "sailors_tavern") {
		t.Error("rental should be active")
	}
	if gameutil.HasActiveRental(state, "miners_inn") {
		t.Error("rental is building-specific")
	}

	// Renting again at the same building replaces, not duplicates.
	gameutil.AddRental(state, "sailors_tavern", 7, 1439)
	if len(state.Rentals) != 1 {
		t.Errorf("expected 1 rental after re-rent, got %d", len(state.Rentals))
	}

	// Expiry: a rental from a past day is inactive.
	past := &types.SaveFile{CurrentDay: 10, TimeOfDay: 600, Rentals: []types.Rental{{Building: "sailors_tavern", ExpiresDay: 6, ExpiresMin: 1439}}}
	if gameutil.HasActiveRental(past, "sailors_tavern") {
		t.Error("expired rental should be inactive")
	}
}

func TestCanSleepNow(t *testing.T) {
	cases := []struct {
		time int
		want bool
	}{
		{1260, true},  // 9:00 PM — earliest
		{1380, true},  // 11:00 PM
		{60, true},    // 1:00 AM
		{359, true},   // 5:59 AM — last minute before wake
		{360, false},  // 6:00 AM — wake time, too late to start
		{720, false},  // noon
		{1259, false}, // 8:59 PM — one minute too early
	}
	for _, c := range cases {
		if got := npc.CanSleepNow(c.time); got != c.want {
			t.Errorf("CanSleepNow(%d) = %v, want %v", c.time, got, c.want)
		}
	}
}

// A night's sleep uses the rental up: it ends at the morning check-out, and
// never later than it would have anyway.
func TestEndRentalBy(t *testing.T) {
	state := &types.SaveFile{CurrentDay: 6, TimeOfDay: 360}
	gameutil.AddRental(state, "sailors_tavern", 6, 1439)
	gameutil.AddRental(state, "miners_inn", 6, 300)

	gameutil.EndRentalBy(state, "sailors_tavern", 6, npc.CheckoutTime)
	gameutil.EndRentalBy(state, "miners_inn", 6, npc.CheckoutTime)

	if !gameutil.HasActiveRental(state, "sailors_tavern") {
		t.Error("the room is still yours until check-out")
	}
	state.TimeOfDay = npc.CheckoutTime
	if gameutil.HasActiveRental(state, "sailors_tavern") {
		t.Error("the rental should end at check-out")
	}
	for _, r := range state.Rentals {
		if r.Building == "miners_inn" && r.ExpiresMin != 300 {
			t.Errorf("an earlier end was pushed back to %d", r.ExpiresMin)
		}
	}
}

// A rent pays for the coming night: from 6 AM on that's tonight (check-out
// tomorrow 10 AM); before 6 AM it's the night in progress. A room kept after a
// night's sleep (rental ending 10 AM today) still needs tonight paid.
func TestNextCheckoutAndCover(t *testing.T) {
	morning := &types.SaveFile{CurrentDay: 6, TimeOfDay: 360}
	if d, m := npc.NextCheckout(morning); d != 7 || m != npc.CheckoutTime {
		t.Errorf("6 AM rent runs to day %d %d, want day 7 10 AM", d, m)
	}
	late := &types.SaveFile{CurrentDay: 6, TimeOfDay: 120}
	if d, _ := npc.NextCheckout(late); d != 6 {
		t.Errorf("2 AM rent runs to day %d, want this morning (6)", d)
	}

	gameutil.AddRental(morning, "inn", 6, npc.CheckoutTime) // slept last night
	d, m := npc.NextCheckout(morning)
	if npc.RentalCovers(morning, "inn", d, m) {
		t.Error("this morning's check-out doesn't cover tonight")
	}
	gameutil.AddRental(morning, "inn", d, m)
	if !npc.RentalCovers(morning, "inn", d, m) || !gameutil.HasActiveRental(morning, "inn") {
		t.Error("tonight should now be paid for")
	}
}
