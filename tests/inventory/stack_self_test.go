package inventory_test

import (
	"testing"

	"pubkey-quest/cmd/server/game/inventory"
)

// Stacking a slot onto itself leaves it exactly as it was.
func TestStackOntoItselfChangesNothing(t *testing.T) {
	setup(t)
	s := newSave(4, 20)
	general(s)[0] = slot(0, "arrows", 20)
	backpack(s)[3] = slot(3, "arrows", 15)
	for _, c := range []struct {
		typ  string
		slot int
		want int
	}{{"general", 0, 20}, {"inventory", 3, 15}} {
		resp, err := inventory.HandleStackItemAction(s, p(map[string]interface{}{
			"item_id": "arrows", "from_slot": float64(c.slot), "to_slot": float64(c.slot),
			"from_slot_type": c.typ, "to_slot_type": c.typ,
		}))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Success {
			t.Errorf("%s: stacking a slot onto itself reported success", c.typ)
		}
	}
	if n := qtyAt(general(s), 0); n != 20 {
		t.Errorf("general stack is %d, want 20", n)
	}
	if n := qtyAt(backpack(s), 3); n != 15 {
		t.Errorf("pack stack is %d, want 15", n)
	}
}

func qtyAt(slots []interface{}, i int) int {
	m, _ := slots[i].(map[string]interface{})
	switch q := m["quantity"].(type) {
	case float64:
		return int(q)
	case int:
		return q
	}
	return 0
}
