package condition

// Charges that come back at dawn (a Wand of Fireballs' "refill": "dawn"):
// the slot's "d" is the day its charges were last spent. On a later day the
// spent count no longer counts. Read and spend them through the *On helpers,
// which know the day.

// KeyDay is the day a dawn-refilled item's charges were last spent.
const KeyDay = "d"

// RefillDawn is the refill kind of charges that come back each dawn.
const RefillDawn = "dawn"

func init() { StateKeys = append(StateKeys, KeyDay) }

// ChargesLeftOn is ChargesLeft on a given day: a dawn item last spent on an
// earlier day is full again.
func ChargesLeftOn(slot map[string]interface{}, day int) int {
	id, _ := slot["item"].(string)
	c := ChargesOf(id)
	if c == nil {
		return 0
	}
	if c.Refill == RefillDawn {
		if d, _ := intField(slot, KeyDay); d != day {
			return c.Max
		}
	}
	return ChargesLeft(slot)
}

// UseChargeOn spends one charge on a given day (refilling a dawn item first
// if it was last spent before today). Returns the charges left, or -1 when
// there were none to spend.
func UseChargeOn(slot map[string]interface{}, day int) int {
	if ChargesLeftOn(slot, day) <= 0 {
		return -1
	}
	id, _ := slot["item"].(string)
	if c := ChargesOf(id); c != nil && c.Refill == RefillDawn {
		if d, _ := intField(slot, KeyDay); d != day {
			RefillCharges(slot)
		}
		slot[KeyDay] = day
	}
	left, _ := UseCharge(slot)
	return left
}
