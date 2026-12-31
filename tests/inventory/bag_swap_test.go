package inventory_test

import (
	"testing"

	"pubkey-quest/cmd/server/game/inventory"
)

// Putting on a bag over the one you wear: the old bag comes off with what's
// in it; from inside the worn bag the swap is refused, and nothing moves.
func TestBagSwapKeepsTheOldBagsContents(t *testing.T) {
	setup(t)
	s := newSave(4, 20)
	backpack(s)[0] = slot(0, "dagger", 1)
	backpack(s)[1] = slot(1, "rope", 1)
	general(s)[0] = slot(0, "bag-of-holding", 1)

	equip(t, s, "bag-of-holding", 0, "general")

	if got := gearItem(s, "bag"); got != "bag-of-holding" {
		t.Fatalf("bag = %q", got)
	}
	old, _ := general(s)[0].(map[string]interface{})
	if old["item"] != "backpack" {
		t.Fatalf("general[0] = %v, want the old backpack", old["item"])
	}
	contents, _ := old["contents"].([]interface{})
	held := map[string]bool{}
	for _, c := range contents {
		if m, ok := c.(map[string]interface{}); ok {
			if id, _ := m["item"].(string); id != "" {
				held[id] = true
			}
		}
	}
	if !held["dagger"] || !held["rope"] {
		t.Fatalf("the old backpack came off holding %v", held)
	}
}

func TestBagSwapFromInsideTheWornBagIsRefused(t *testing.T) {
	setup(t)
	s := newSave(4, 20)
	backpack(s)[0] = slot(0, "bag-of-holding", 1)
	backpack(s)[1] = slot(1, "rope", 1)

	resp, err := inventory.HandleEquipItemAction(s, p(map[string]interface{}{
		"item_id": "bag-of-holding", "from_slot": float64(0), "from_slot_type": "inventory",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if resp == nil || resp.Success {
		t.Fatalf("swap from inside the worn bag went through: %+v", resp)
	}
	if gearItem(s, "bag") != "backpack" || slotItem(backpack(s), 0) != "bag-of-holding" || slotItem(backpack(s), 1) != "rope" {
		t.Fatalf("a refused swap changed things: bag=%q pack=%q,%q", gearItem(s, "bag"), slotItem(backpack(s), 0), slotItem(backpack(s), 1))
	}
}
