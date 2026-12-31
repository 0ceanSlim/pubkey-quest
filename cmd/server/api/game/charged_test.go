package game

import (
	"testing"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/condition"
	"pubkey-quest/tests/helpers"
	"pubkey-quest/types"
)

// The combat Use Item menu shows a held wand's charges left today, not its
// charges per day: spent ones count until dawn.
func TestChargedInHand(t *testing.T) {
	helpers.SetupTestEnvironment(t)
	if err := serverdb.InitDatabase(); err != nil {
		t.Fatal(err)
	}
	condition.ResetCache()
	wand := map[string]interface{}{"item": "wand-of-fireballs", "quantity": 1}
	save := &types.SaveFile{CurrentDay: 4, Inventory: map[string]interface{}{"gear_slots": map[string]interface{}{
		"mainhand": wand,
		"offhand":  map[string]interface{}{"item": "torch", "quantity": 1},
	}}}
	got := chargedInHand(save)
	if len(got) != 1 || got[0].ItemID != "wand-of-fireballs" || got[0].Left != 3 || got[0].Max != 3 {
		t.Fatalf("a fresh wand: %+v", got)
	}
	condition.UseChargeOn(wand, 4)
	if got := chargedInHand(save); got[0].Left != 2 {
		t.Errorf("one spent today: %d left, want 2", got[0].Left)
	}
	save.CurrentDay = 5
	if got := chargedInHand(save); got[0].Left != 3 {
		t.Errorf("the next day: %d left, want 3", got[0].Left)
	}
}
