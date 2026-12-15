package gameutil

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/condition"
	"pubkey-quest/types"
)

// GetGoldQuantity returns the total gold quantity from inventory
func GetGoldQuantity(state *types.SaveFile) int {
	totalGold := 0

	// Check general slots
	if generalSlots, ok := state.Inventory["general_slots"].([]interface{}); ok {
		for _, slotData := range generalSlots {
			if slotMap, ok := slotData.(map[string]interface{}); ok {
				if itemID, ok := slotMap["item"].(string); ok && itemID == "gold-piece" {
					// Handle both int and float64 types
					switch v := slotMap["quantity"].(type) {
					case float64:
						totalGold += int(v)
					case int:
						totalGold += v
					}
				}
			}
		}
	}

	// Check backpack
	if gearSlots, ok := state.Inventory["gear_slots"].(map[string]interface{}); ok {
		if bag, ok := gearSlots["bag"].(map[string]interface{}); ok {
			if contents, ok := bag["contents"].([]interface{}); ok {
				for _, slotData := range contents {
					if slotMap, ok := slotData.(map[string]interface{}); ok {
						if itemID, ok := slotMap["item"].(string); ok && itemID == "gold-piece" {
							// Handle both int and float64 types
							switch v := slotMap["quantity"].(type) {
							case float64:
								totalGold += int(v)
							case int:
								totalGold += v
							}
						}
					}
				}
			}
		}
	}

	return totalGold
}

// DeductGold deducts gold from inventory (returns true if successful)
func DeductGold(state *types.SaveFile, amount int) bool {
	if amount <= 0 {
		return true
	}

	remaining := amount

	// First, deduct from general slots
	if generalSlots, ok := state.Inventory["general_slots"].([]interface{}); ok {
		for _, slotData := range generalSlots {
			if remaining <= 0 {
				break
			}
			if slotMap, ok := slotData.(map[string]interface{}); ok {
				if itemID, ok := slotMap["item"].(string); ok && itemID == "gold-piece" {
					// Handle both int and float64 types
					var currentQty int
					switch v := slotMap["quantity"].(type) {
					case float64:
						currentQty = int(v)
					case int:
						currentQty = v
					default:
						continue
					}

					if currentQty >= remaining {
						// This slot has enough gold (store as int)
						slotMap["quantity"] = currentQty - remaining
						if currentQty == remaining {
							// Clear slot if depleted
							slotMap["item"] = nil
							slotMap["quantity"] = 0
						}
						remaining = 0
					} else {
						// Take all gold from this slot
						remaining -= currentQty
						slotMap["item"] = nil
						slotMap["quantity"] = 0
					}
				}
			}
		}
	}

	// Then, deduct from backpack if needed
	if remaining > 0 {
		if gearSlots, ok := state.Inventory["gear_slots"].(map[string]interface{}); ok {
			if bag, ok := gearSlots["bag"].(map[string]interface{}); ok {
				if contents, ok := bag["contents"].([]interface{}); ok {
					for _, slotData := range contents {
						if remaining <= 0 {
							break
						}
						if slotMap, ok := slotData.(map[string]interface{}); ok {
							if itemID, ok := slotMap["item"].(string); ok && itemID == "gold-piece" {
								// Handle both int and float64 types
								var currentQty int
								switch v := slotMap["quantity"].(type) {
								case float64:
									currentQty = int(v)
								case int:
									currentQty = v
								default:
									continue
								}

								if currentQty >= remaining {
									// This slot has enough gold (store as int)
									slotMap["quantity"] = currentQty - remaining
									if currentQty == remaining {
										slotMap["item"] = nil
										slotMap["quantity"] = 0
									}
									remaining = 0
								} else {
									remaining -= currentQty
									slotMap["item"] = nil
									slotMap["quantity"] = 0
								}
							}
						}
					}
				}
			}
		}
	}

	return remaining == 0
}

// PlayerHasItem checks if player has an item in inventory, or carries
// something that counts as it (a climber's kit has its own rope).
func PlayerHasItem(state *types.SaveFile, itemID string) bool {
	for _, slots := range CarriedSlotArrays(state) {
		for _, raw := range slots {
			if slot, ok := raw.(map[string]interface{}); ok {
				if item, _ := slot["item"].(string); item == itemID {
					return true
				}
			}
		}
	}
	return carriedCountsAs(state, itemID)
}

// carriedCountsAs reports whether a carried item lists itemID in its
// "counts_as": the kit's rope counts wherever a rope is asked for (and isn't
// used up, since nothing consumes an item requirement). Not "provides": that
// is a spellcasting focus's unlimited component, and a focus doesn't count as
// holy water for a quest.
func carriedCountsAs(state *types.SaveFile, itemID string) bool {
	for _, id := range CarriedItemIDs(state) {
		item, err := db.GetItemByID(id)
		if err != nil || item == nil || !strings.Contains(item.Properties, "counts_as") {
			continue
		}
		var props struct {
			CountsAs []string `json:"counts_as"`
		}
		if json.Unmarshal([]byte(item.Properties), &props) != nil {
			continue
		}
		for _, p := range props.CountsAs {
			if p == itemID {
				return true
			}
		}
	}
	return false
}

// AddGoldToInventory adds gold to the player's inventory
func AddGoldToInventory(inventory map[string]interface{}, goldAmount int) error {
	log.Printf("💰 Adding %dg to inventory", goldAmount)

	// Try general_slots first (type is []interface{})
	generalSlotsRaw, ok := inventory["general_slots"].([]interface{})
	if !ok {
		log.Printf("❌ general_slots type assertion failed, got type: %T", inventory["general_slots"])
		return fmt.Errorf("invalid general_slots format")
	}

	// Try to find existing gold stack or empty slot in general slots
	for i, slotData := range generalSlotsRaw {
		slot, ok := slotData.(map[string]interface{})
		if !ok {
			continue
		}

		// Check if slot has gold already - add to it
		if slot["item"] == "gold-piece" {
			currentQty := 0
			if qty, ok := slot["quantity"].(float64); ok {
				currentQty = int(qty)
			} else if qty, ok := slot["quantity"].(int); ok {
				currentQty = qty
			}
			slot["quantity"] = currentQty + goldAmount
			log.Printf("✅ Added %dg to existing gold stack in general_slots[%d] (new total: %d)", goldAmount, i, currentQty+goldAmount)
			return nil
		}

		// Found empty slot - add gold here
		if slot["item"] == nil || slot["item"] == "" {
			slot["item"] = "gold-piece"
			condition.ClearState(slot) // a reused slot keeps nothing of its last item
			slot["quantity"] = goldAmount
			log.Printf("✅ Added %dg to general_slots[%d]", goldAmount, i)
			return nil
		}
	}

	// If general slots are full, try backpack
	gearSlots, ok := inventory["gear_slots"].(map[string]interface{})
	if ok {
		bag, ok := gearSlots["bag"].(map[string]interface{})
		if ok {
			contents, ok := bag["contents"].([]interface{})
			if ok {
				for i, slotData := range contents {
					slot, ok := slotData.(map[string]interface{})
					if !ok {
						continue
					}

					// Check if slot has gold already - add to it
					if slot["item"] == "gold-piece" {
						currentQty := 0
						if qty, ok := slot["quantity"].(float64); ok {
							currentQty = int(qty)
						} else if qty, ok := slot["quantity"].(int); ok {
							currentQty = qty
						}
						slot["quantity"] = currentQty + goldAmount
						log.Printf("✅ Added %dg to existing gold stack in backpack[%d] (new total: %d)", goldAmount, i, currentQty+goldAmount)
						return nil
					}

					// Found empty slot
					if slot["item"] == nil || slot["item"] == "" {
						slot["item"] = "gold-piece"
						condition.ClearState(slot) // a reused slot keeps nothing of its last item
						slot["quantity"] = goldAmount
						log.Printf("✅ Added %dg to backpack[%d]", goldAmount, i)
						return nil
					}
				}
			}
		}
	}

	log.Printf("❌ No empty slots available for gold")
	return fmt.Errorf("no empty slots available for gold")
}

// CountItem returns how many of itemID the player is carrying, across general
// slots and the backpack. Unlike PlayerHasItem it reads quantities, so it can
// answer "do you have five of these?" — what an item turn-in needs.
func CountItem(state *types.SaveFile, itemID string) int {
	total := 0
	for _, slots := range CarriedSlotArrays(state) {
		for _, raw := range slots {
			slot, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if id, _ := slot["item"].(string); id != itemID {
				continue
			}
			switch v := slot["quantity"].(type) {
			case float64:
				total += int(v)
			case int:
				total += v
			}
		}
	}
	return total
}

// ConsumeItem removes quantity of itemID from the player's inventory, spending
// whole or partial stacks as needed. It takes nothing unless the full amount is
// available, so a failed turn-in never half-eats the player's goods.
func ConsumeItem(state *types.SaveFile, itemID string, quantity int) bool {
	if quantity <= 0 {
		return true
	}
	if CountItem(state, itemID) < quantity {
		return false
	}

	remaining := quantity
	for _, slots := range CarriedSlotArrays(state) {
		for _, raw := range slots {
			if remaining <= 0 {
				return true
			}
			slot, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if id, _ := slot["item"].(string); id != itemID {
				continue
			}
			var held int
			switch v := slot["quantity"].(type) {
			case float64:
				held = int(v)
			case int:
				held = v
			default:
				continue
			}
			if held <= 0 {
				continue
			}
			if held > remaining {
				slot["quantity"] = held - remaining
				remaining = 0
			} else {
				remaining -= held
				slot["item"] = nil
				slot["quantity"] = 0
				condition.ClearState(slot)
			}
		}
	}
	return remaining == 0
}

// SpendCharge spends one charge of a carried item with charges (degradation
// §7), from the one with the fewest left so a part-used one is finished
// first. An item that can't be refilled is used up on its last charge. found
// is false when nothing carried has a charge left.
func SpendCharge(state *types.SaveFile, itemID string) (left int, usedUp, found bool) {
	var pick map[string]interface{}
	for _, slots := range CarriedSlotArrays(state) {
		for _, raw := range slots {
			slot, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if id, _ := slot["item"].(string); id != itemID {
				continue
			}
			if n := condition.ChargesLeft(slot); n > 0 && (pick == nil || n < condition.ChargesLeft(pick)) {
				pick = slot
			}
		}
	}
	if pick == nil {
		return 0, false, false
	}
	left, usedUp = condition.UseCharge(pick)
	if usedUp {
		// One is used up; any others stacked with it (older saves) are new.
		qty := 0
		switch v := pick["quantity"].(type) {
		case float64:
			qty = int(v)
		case int:
			qty = v
		}
		if qty > 1 {
			pick["quantity"] = qty - 1
		} else {
			pick["item"], pick["quantity"] = nil, 0
		}
		condition.ClearState(pick)
	}
	return left, usedUp, true
}

// HasCharge reports whether a carried item has a charge left.
func HasCharge(state *types.SaveFile, itemID string) bool {
	for _, slots := range CarriedSlotArrays(state) {
		for _, raw := range slots {
			if slot, ok := raw.(map[string]interface{}); ok {
				if id, _ := slot["item"].(string); id == itemID && condition.ChargesLeft(slot) > 0 {
					return true
				}
			}
		}
	}
	return false
}

// CarriedSlotArrays returns the slot arrays the player carries items in: the
// general slots, the equipped backpack's contents, and the contents of any
// container sitting in those (a keyring, a pouch of lockpicks).
func CarriedSlotArrays(state *types.SaveFile) [][]interface{} {
	var out [][]interface{}
	if generalSlots, ok := state.Inventory["general_slots"].([]interface{}); ok {
		out = append(out, generalSlots)
	}
	if gearSlots, ok := state.Inventory["gear_slots"].(map[string]interface{}); ok {
		if bag, ok := gearSlots["bag"].(map[string]interface{}); ok {
			if contents, ok := bag["contents"].([]interface{}); ok {
				out = append(out, contents)
			}
		}
	}
	// Containers never nest, so one level down is everything.
	for _, slots := range out {
		for _, raw := range slots {
			if slot, ok := raw.(map[string]interface{}); ok {
				if contents, ok := slot["contents"].([]interface{}); ok && len(contents) > 0 {
					out = append(out, contents)
				}
			}
		}
	}
	return out
}

// CarriedSkillBonus is what carried tools add to each skill (an item's
// "skill_bonus", e.g. a Thieves' Kit's {"thieving": 2}). Tools don't stack:
// for each skill only the best carried bonus counts. An item marked
// "skill_bonus_when": "travel" (a spyglass) only helps while travelling.
func CarriedSkillBonus(state *types.SaveFile, travelling bool) map[string]int {
	out := map[string]int{}
	for _, id := range CarriedItemIDs(state) {
		item, err := db.GetItemByID(id)
		if err != nil || item == nil || !strings.Contains(item.Properties, "skill_bonus") {
			continue
		}
		var props struct {
			SkillBonus map[string]int `json:"skill_bonus"`
			When       string         `json:"skill_bonus_when"`
		}
		if json.Unmarshal([]byte(item.Properties), &props) != nil {
			continue
		}
		if props.When == "travel" && !travelling {
			continue
		}
		for skill, n := range props.SkillBonus {
			out[skill] = max(out[skill], n)
		}
	}
	return out
}

// CarriedItemIDs lists the distinct items the player carries (see
// CarriedSlotArrays) — for "while carried" bonuses like a kit's skill bonus.
func CarriedItemIDs(state *types.SaveFile) []string {
	seen := map[string]bool{}
	var ids []string
	for _, slots := range CarriedSlotArrays(state) {
		for _, raw := range slots {
			if slot, ok := raw.(map[string]interface{}); ok {
				if id, _ := slot["item"].(string); id != "" && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
	}
	return ids
}
