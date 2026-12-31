package validation

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"pubkey-quest/types"
)

// Issue represents a validation issue found in game data
type Issue struct {
	Type     string `json:"type"`     // "error", "warning", "info"
	Category string `json:"category"` // "items", "spells", "monsters", etc.
	File     string `json:"file"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

// Result holds the validation results
type Result struct {
	Issues []Issue `json:"issues"`
	Stats  Stats   `json:"stats"`
}

// Stats holds statistics about validation
type Stats struct {
	TotalFiles   int `json:"total_files"`
	ErrorCount   int `json:"error_count"`
	WarningCount int `json:"warning_count"`
	InfoCount    int `json:"info_count"`
}

// ValidateAll runs all validation checks on game data
func ValidateAll() (*Result, error) {
	result := &Result{
		Issues: []Issue{},
	}

	// Validate items
	if itemIssues, err := ValidateItems(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, itemIssues...)
	}

	// Validate magic items: the counts-as-armor mark, their keys, magic-drops.json
	if magicIssues, err := ValidateMagicItems(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, magicIssues...)
	}

	// Validate monsters
	if monsterIssues, err := ValidateMonsters(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, monsterIssues...)
	}

	// Validate locations
	if locationIssues, err := ValidateLocations(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, locationIssues...)
	}

	// Validate NPCs
	if npcIssues, err := ValidateNPCs(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, npcIssues...)
	}

	// Validate town NPC schedules against their towns' buildings
	if scheduleIssues, err := ValidateSchedules(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, scheduleIssues...)
	}

	// Validate fishing.json
	if fishIssues, err := ValidateFishing(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, fishIssues...)
	}

	// Validate mining.json
	if mineIssues, err := ValidateMining(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, mineIssues...)
	}

	// Validate gems.json
	if gemIssues, err := ValidateGems(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, gemIssues...)
	}

	// Validate survival.json
	if survivalIssues, err := ValidateSurvival(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, survivalIssues...)
	}

	// Validate sfx.json, its cues and its renders
	if sfxIssues, err := ValidateSfx(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, sfxIssues...)
	}

	// Validate badges.json and its art
	if badgeIssues, err := ValidateBadges(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, badgeIssues...)
	}

	// Validate starting gear
	if gearIssues, err := ValidateStartingGear(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, gearIssues...)
	}

	// Validate effects
	if effectIssues, err := ValidateEffects(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, effectIssues...)
	}

	// Validate spells
	if spellIssues, err := ValidateSpells(); err != nil {
		return nil, err
	} else {
		result.Issues = append(result.Issues, spellIssues...)
	}

	// Calculate stats
	for _, issue := range result.Issues {
		result.Stats.TotalFiles++
		switch issue.Type {
		case "error":
			result.Stats.ErrorCount++
		case "warning":
			result.Stats.WarningCount++
		case "info":
			result.Stats.InfoCount++
		}
	}

	return result, nil
}

// ValidateItems validates all item files
func ValidateItems() ([]Issue, error) {
	issues := []Issue{}
	itemsPath := "game-data/items"

	// First, build a set of all valid item IDs for reference checking
	validItemIDs := make(map[string]bool)
	filepath.WalkDir(itemsPath, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".json") {
			filename := strings.TrimSuffix(filepath.Base(path), ".json")
			validItemIDs[filename] = true
		}
		return nil
	})

	// Now validate each item
	err := filepath.WalkDir(itemsPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			itemIssues := validateItemFile(path, validItemIDs)
			issues = append(issues, itemIssues...)
		}
		return nil
	})
	issues = append(issues, componentNoteIssues(itemsPath, "game-data/magic/spells")...)

	return issues, err
}

func validateItemFile(filePath string, validItemIDs map[string]bool) []Issue {
	issues := []Issue{}
	filename := filepath.Base(filePath)
	idFromFilename := strings.TrimSuffix(filename, ".json")

	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "items",
			File:     filename,
			Message:  fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues
	}

	var item map[string]interface{}
	if err := json.Unmarshal(data, &item); err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "items",
			File:     filename,
			Message:  fmt.Sprintf("Invalid JSON: %v", err),
		})
		return issues
	}

	// Check ALL required fields
	requiredFields := []string{"id", "name", "description", "rarity", "value", "weight", "stack", "type", "image", "tags", "notes"}
	for _, field := range requiredFields {
		if _, exists := item[field]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    field,
				Message:  fmt.Sprintf("Missing required field: %s", field),
			})
		} else {
			// Check for empty strings in string fields
			if field == "description" {
				if val, ok := item[field].(string); ok && val == "" {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "items",
						File:     filename,
						Field:    field,
						Message:  fmt.Sprintf("Required field '%s' cannot be empty", field),
					})
				}
			}
		}
	}

	// Check ID matches filename
	if id, ok := item["id"].(string); ok {
		if id != idFromFilename {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "id",
				Message:  fmt.Sprintf("ID '%s' doesn't match filename '%s'", id, idFromFilename),
			})
		}
	}

	// Check value is non-negative
	if value, ok := item["value"].(float64); ok {
		if value < 0 {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "value",
				Message:  "Value cannot be negative",
			})
		}
	}

	// Check weight is non-negative
	if weight, ok := item["weight"].(float64); ok {
		if weight < 0 {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "weight",
				Message:  "Weight cannot be negative",
			})
		}
	}

	// Check stack is positive
	if stack, ok := item["stack"].(float64); ok {
		if stack < 1 {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "stack",
				Message:  "Stack must be at least 1",
			})
		}
	}

	// Check rarity is valid
	validRarities := map[string]bool{
		"common": true, "uncommon": true, "rare": true,
		"legendary": true, "mythic": true,
	}
	if rarity, ok := item["rarity"].(string); ok {
		if !validRarities[strings.ToLower(rarity)] {
			issues = append(issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    "rarity",
				Message:  fmt.Sprintf("Non-standard rarity: %s", rarity),
			})
		}
	}

	// Get tags for conditional validation
	tags := []string{}
	if tagsArray, ok := item["tags"].([]interface{}); ok {
		for _, tag := range tagsArray {
			if tagStr, ok := tag.(string); ok {
				tags = append(tags, tagStr)
			}
		}
	}

	// TAG-BASED CONDITIONAL VALIDATION

	// Equipment tag requires gear_slot
	if contains(tags, "equipment") {
		if gearSlot, exists := item["gear_slot"]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "gear_slot",
				Message:  "Items with 'equipment' tag must have 'gear_slot' property",
			})
		} else if gearSlotStr, ok := gearSlot.(string); ok {
			validGearSlots := map[string]bool{
				"hands": true, "mainhand": true, "offhand": true,
				"chest": true, "head": true, "legs": true,
				"gloves": true, "boots": true,
				"neck": true, "ring": true,
				"ammo": true, "bag": true,
			}
			if !validGearSlots[gearSlotStr] {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "items",
					File:     filename,
					Field:    "gear_slot",
					Message:  fmt.Sprintf("Invalid gear_slot '%s'. Must be one of: hands, mainhand, offhand, chest, head, legs, gloves, boots, neck, ring, ammo, bag", gearSlotStr),
				})
			}
		}
	} else {
		// Items with gear_slot should have equipment tag
		if _, exists := item["gear_slot"]; exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "tags",
				Message:  "Item has 'gear_slot' but is missing 'equipment' tag - should add 'equipment' to tags",
			})
		}
	}

	// A consumable needs something the engine does with it: effects, a food
	// block (eating), or a use (thrown, scattered, a healer's kit, a scroll's
	// spell, a wand's charges, a "use_on").
	if contains(tags, "consumable") {
		used := false
		for _, k := range []string{"effects", "food", "throw", "scatter", "heal", "spell_id", "casts", "use_on"} {
			if _, ok := item[k]; ok {
				used = true
			}
		}
		if !used {
			issues = append(issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    "effects",
				Message:  "a consumable with nothing to use it: give it effects, food, throw, scatter, heal, spell_id, casts or use_on",
			})
		}
	}

	// Container tag requires container_slots and allowed_types
	if contains(tags, "container") {
		if _, exists := item["container_slots"]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "container_slots",
				Message:  "Items with 'container' tag must have 'container_slots' property",
			})
		} else {
			// Validate container_slots is a positive number
			if slots, ok := item["container_slots"].(float64); ok {
				if slots < 1 {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "items",
						File:     filename,
						Field:    "container_slots",
						Message:  "container_slots must be at least 1",
					})
				}
			}
		}

		if allowedTypes, exists := item["allowed_types"]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "allowed_types",
				Message:  "Items with 'container' tag must have 'allowed_types' property",
			})
		} else {
			// Validate allowed_types format
			switch v := allowedTypes.(type) {
			case string:
				// Can be "any" or a specific type/item ID
				if v != "any" && v == "" {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "items",
						File:     filename,
						Field:    "allowed_types",
						Message:  "allowed_types cannot be empty string",
					})
				}
			case []interface{}:
				// Array of types or IDs
				if len(v) == 0 {
					issues = append(issues, Issue{
						Type:     "warning",
						Category: "items",
						File:     filename,
						Field:    "allowed_types",
						Message:  "allowed_types array is empty",
					})
				}
			default:
				issues = append(issues, Issue{
					Type:     "error",
					Category: "items",
					File:     filename,
					Field:    "allowed_types",
					Message:  "allowed_types must be a string ('any', type, or item ID) or array of strings",
				})
			}
		}
	} else {
		// Non-container items should NOT have container properties
		if _, exists := item["container_slots"]; exists {
			issues = append(issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    "container_slots",
				Message:  "Item has 'container_slots' but is not tagged as 'container'",
			})
		}
		if _, exists := item["allowed_types"]; exists {
			issues = append(issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    "allowed_types",
				Message:  "Item has 'allowed_types' but is not tagged as 'container'",
			})
		}
	}

	// TYPE-BASED CONDITIONAL VALIDATION
	itemType := ""
	if t, ok := item["type"].(string); ok {
		itemType = t
	}

	// Armor must have AC (but armor sets are packs containing pieces, not equippable themselves)
	if strings.Contains(strings.ToLower(itemType), "armor") && !contains(tags, "pack") {
		if ac, exists := item["ac"]; !exists || ac == nil || ac == "" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "ac",
				Message:  "Armor items must have 'ac' property",
			})
		}
	} else if !strings.Contains(strings.ToLower(itemType), "armor") {
		// Non-armor should not have AC
		if ac, exists := item["ac"]; exists && ac != nil && ac != "" {
			issues = append(issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    "ac",
				Message:  "Non-armor item has 'ac' property (should be removed)",
			})
		}
	}

	// Melee weapons must have damage
	if strings.Contains(strings.ToLower(itemType), "melee") {
		if damage, exists := item["damage"]; !exists || damage == nil || damage == "" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "damage",
				Message:  "Melee weapons must have 'damage' property",
			})
		}
	}

	// Ranged weapons need ammunition (unless thrown - they are their own ammo), range, and range-long
	if strings.Contains(strings.ToLower(itemType), "ranged") {
		if !contains(tags, "thrown") {
			if ammunition, exists := item["ammunition"]; !exists || ammunition == nil || ammunition == "" {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "items",
					File:     filename,
					Field:    "ammunition",
					Message:  "Ranged weapons must have 'ammunition' property (unless thrown)",
				})
			}
		}
		if rng, exists := item["range"]; !exists || rng == nil || rng == "" || rng == "null" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "range",
				Message:  "Ranged weapons must have 'range' property",
			})
		}
		if rngLong, exists := item["range_long"]; !exists || rngLong == nil || rngLong == "" || rngLong == "null" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "range_long",
				Message:  "Ranged weapons must have 'range_long' property",
			})
		}
	} else {
		// Non-ranged weapons should not have these properties
		checkUnnecessaryField(item, "ammunition", filename, "Non-ranged item", &issues)
		checkUnnecessaryField(item, "range", filename, "Non-ranged item", &issues)
		checkUnnecessaryField(item, "range_long", filename, "Non-ranged item", &issues)
	}

	// Check for unnecessary null/empty fields
	unnecessaryIfNull := []string{"ac", "damage", "heal", "ammunition", "range", "range_long"}
	for _, field := range unnecessaryIfNull {
		checkUnnecessaryField(item, field, filename, "Item", &issues)
	}

	// PACK TAG VALIDATION
	if contains(tags, "pack") {
		if contents, exists := item["contents"]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "contents",
				Message:  "Items with 'pack' tag must have 'contents' property",
			})
		} else if contentsArray, ok := contents.([]interface{}); ok {
			// Validate contents array format and item IDs
			for i, entry := range contentsArray {
				if entryArray, ok := entry.([]interface{}); ok {
					if len(entryArray) != 2 {
						issues = append(issues, Issue{
							Type:     "error",
							Category: "items",
							File:     filename,
							Field:    "contents",
							Message:  fmt.Sprintf("Pack contents entry %d must be [item_id, quantity] format", i),
						})
						continue
					}

					// Validate item ID exists
					if itemID, ok := entryArray[0].(string); ok {
						if !validItemIDs[itemID] {
							issues = append(issues, Issue{
								Type:     "error",
								Category: "items",
								File:     filename,
								Field:    "contents",
								Message:  fmt.Sprintf("Pack contains invalid item ID '%s' at index %d", itemID, i),
							})
						}
					} else {
						issues = append(issues, Issue{
							Type:     "error",
							Category: "items",
							File:     filename,
							Field:    "contents",
							Message:  fmt.Sprintf("Pack contents entry %d: item ID must be a string", i),
						})
					}

					// Validate quantity is a number
					if quantity, ok := entryArray[1].(float64); ok {
						if quantity < 1 {
							issues = append(issues, Issue{
								Type:     "error",
								Category: "items",
								File:     filename,
								Field:    "contents",
								Message:  fmt.Sprintf("Pack contents entry %d: quantity must be at least 1", i),
							})
						}
					} else {
						issues = append(issues, Issue{
							Type:     "error",
							Category: "items",
							File:     filename,
							Field:    "contents",
							Message:  fmt.Sprintf("Pack contents entry %d: quantity must be a number", i),
						})
					}
				} else {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "items",
						File:     filename,
						Field:    "contents",
						Message:  fmt.Sprintf("Pack contents entry %d must be an array", i),
					})
				}
			}
		} else if contents != nil {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "contents",
				Message:  "Pack 'contents' property must be an array",
			})
		}
	}

	// FOCUS TAG VALIDATION
	if contains(tags, "focus") {
		// Must have equipment tag
		if !contains(tags, "equipment") {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "tags",
				Message:  "Items with 'focus' tag must also have 'equipment' tag",
			})
		}

		// Must have provides property
		if provides, exists := item["provides"]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "provides",
				Message:  "Items with 'focus' tag must have 'provides' property",
			})
		} else if providesStr, ok := provides.(string); ok {
			// Validate that the provided item ID exists
			if providesStr == "" {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "items",
					File:     filename,
					Field:    "provides",
					Message:  "Focus 'provides' property cannot be empty",
				})
			} else if !validItemIDs[providesStr] {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "items",
					File:     filename,
					Field:    "provides",
					Message:  fmt.Sprintf("Focus provides invalid item ID '%s'", providesStr),
				})
			}
		} else {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "items",
				File:     filename,
				Field:    "provides",
				Message:  "Focus 'provides' property must be a string (spell component item ID)",
			})
		}
	}

	// Check if image file exists (warning, not error)
	if image, ok := item["image"].(string); ok && image != "" {
		imagePath := filepath.Join("www/res/img/items", idFromFilename+".png")
		// A "sprite" stands in until the item's own art lands (routes/sprites.go
		// serves it for the item's id).
		spriteOK := false
		if sprite, _ := item["sprite"].(string); sprite != "" {
			if rel, ok := strings.CutPrefix(sprite, "/res/"); ok {
				_, err := os.Stat(filepath.Join("www/res", rel))
				spriteOK = err == nil
			}
		}
		if _, err := os.Stat(imagePath); os.IsNotExist(err) && !spriteOK {
			issues = append(issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    "image",
				Message:  "Image file not found",
			})
		}
	}

	return issues
}

// Helper function to check if a slice contains a string
func contains(slice []string, str string) bool {
	for _, item := range slice {
		if item == str {
			return true
		}
	}
	return false
}

// Helper to check for unnecessary null/empty fields
func checkUnnecessaryField(item map[string]interface{}, field, filename, context string, issues *[]Issue) {
	if val, exists := item[field]; exists {
		isEmpty := false
		switch v := val.(type) {
		case nil:
			isEmpty = true
		case string:
			isEmpty = v == "" || v == "null"
		}
		if isEmpty {
			*issues = append(*issues, Issue{
				Type:     "warning",
				Category: "items",
				File:     filename,
				Field:    field,
				Message:  fmt.Sprintf("%s has unnecessary null/empty '%s' property (should be removed)", context, field),
			})
		}
	}
}

// ValidateOneItem validates a single item by its ID (filename without .json)
func ValidateOneItem(itemID string) ([]Issue, error) {
	issues := []Issue{}
	itemsPath := "game-data/items"

	// Build valid item IDs set for reference checking
	validItemIDs := make(map[string]bool)
	filepath.WalkDir(itemsPath, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".json") {
			filename := strings.TrimSuffix(filepath.Base(path), ".json")
			validItemIDs[filename] = true
		}
		return nil
	})

	filePath := filepath.Join(itemsPath, itemID+".json")
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return nil, fmt.Errorf("item file not found: %s", itemID)
	}

	issues = validateItemFile(filePath, validItemIDs)
	return issues, nil
}

// ValidateMonsters validates all monster files (skips wip/ and draft/ subdirectories)
func ValidateMonsters() ([]Issue, error) {
	issues := []Issue{}
	monstersPath := "game-data/monsters"

	// Build valid item IDs for loot table reference checking
	validItemIDs := make(map[string]bool)
	filepath.WalkDir("game-data/items", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".json") {
			validItemIDs[strings.TrimSuffix(filepath.Base(path), ".json")] = true
		}
		return nil
	})
	withGeneratedGems(withGeneratedFish(withGeneratedScrolls(validItemIDs)))

	err := filepath.WalkDir(monstersPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Skip subdirectories like wip/ and draft/
		if d.IsDir() && path != monstersPath {
			return filepath.SkipDir
		}

		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			monsterIssues := validateMonsterFile(path, validItemIDs)
			issues = append(issues, monsterIssues...)
		}
		return nil
	})

	return issues, err
}

func validateMonsterFile(filePath string, validItemIDs map[string]bool) []Issue {
	issues := []Issue{}
	filename := filepath.Base(filePath)

	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "monsters",
			File:     filename,
			Message:  fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues
	}

	var monster map[string]interface{}
	if err := json.Unmarshal(data, &monster); err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "monsters",
			File:     filename,
			Message:  fmt.Sprintf("Invalid JSON: %v", err),
		})
		return issues
	}

	// --- Required top-level string fields ---
	requiredStrings := []string{"id", "name", "type", "size", "alignment", "hp_dice"}
	for _, field := range requiredStrings {
		v, exists := monster[field]
		if !exists || v == nil || v == "" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "monsters",
				File:     filename,
				Field:    field,
				Message:  fmt.Sprintf("Missing required field: %s", field),
			})
		}
	}

	// --- Required numeric fields ---
	if cr, exists := monster["challenge_rating"]; !exists || cr == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "challenge_rating", Message: "Missing required field: challenge_rating"})
	}
	if xp, exists := monster["xp"]; !exists || xp == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "xp", Message: "Missing required field: xp"})
	} else if xpNum, ok := xp.(float64); ok && xpNum < 0 {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "xp", Message: "xp must be >= 0"})
	}
	if ac, exists := monster["armor_class"]; !exists || ac == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "armor_class", Message: "Missing required field: armor_class"})
	} else if acNum, ok := ac.(float64); ok && (acNum < 1 || acNum > 30) {
		issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "armor_class", Message: fmt.Sprintf("armor_class %v is outside expected range 1-30", acNum)})
	}
	if hp, exists := monster["hit_points"]; !exists || hp == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "hit_points", Message: "Missing required field: hit_points"})
	} else if hpNum, ok := hp.(float64); ok && hpNum <= 0 {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "hit_points", Message: "hit_points must be > 0"})
	}

	// --- kill_bonus_xp: required for CR >= 3 ---
	if cr, ok := monster["challenge_rating"].(float64); ok && cr >= 3 {
		if _, exists := monster["kill_bonus_xp"]; !exists {
			issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "kill_bonus_xp", Message: fmt.Sprintf("CR %.4g monster should have kill_bonus_xp (~25%% of xp)", cr)})
		}
	}

	// --- environment: required array ---
	if env, exists := monster["environment"]; !exists || env == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "environment", Message: "Missing required field: environment (array)"})
	} else if envArr, ok := env.([]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "environment", Message: "environment must be an array"})
	} else if id, _ := monster["id"].(string); len(envArr) == 0 && !placedMonsters()[id] {
		// Quest and place monsters (a boss, a POI's guardian) leave it empty
		// on purpose: only one that nothing places is worth a warning.
		issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "environment", Message: "environment array is empty and no POI, encounter or quest names it — nothing ever fights it"})
	}

	// --- speed object ---
	if speedRaw, exists := monster["speed"]; !exists || speedRaw == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "speed", Message: "Missing required field: speed"})
	} else if speed, ok := speedRaw.(map[string]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "speed", Message: "speed must be an object"})
	} else {
		for _, key := range []string{"walk", "fly", "swim", "climb"} {
			if _, exists := speed[key]; !exists {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "speed." + key, Message: fmt.Sprintf("speed missing required key: %s", key)})
			}
		}
	}

	// --- stats object with all 6 ability scores ---
	if statsRaw, exists := monster["stats"]; !exists || statsRaw == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "stats", Message: "Missing required field: stats"})
	} else if stats, ok := statsRaw.(map[string]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "stats", Message: "stats must be an object"})
	} else {
		for _, ability := range []string{"strength", "dexterity", "constitution", "intelligence", "wisdom", "charisma"} {
			if v, exists := stats[ability]; !exists || v == nil {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "stats." + ability, Message: fmt.Sprintf("stats missing ability score: %s", ability)})
			} else if score, ok := v.(float64); ok && (score < 1 || score > 30) {
				issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "stats." + ability, Message: fmt.Sprintf("stats.%s value %v is outside expected range 1-30", ability, score)})
			}
		}
	}

	// --- Required empty arrays (errors if missing) ---
	for _, field := range []string{"damage_resistances", "damage_immunities", "damage_vulnerabilities", "condition_immunities", "special_abilities", "bonus_actions", "reactions", "legendary_actions"} {
		if v, exists := monster[field]; !exists || v == nil {
			issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: field, Message: fmt.Sprintf("Missing required field: %s (must be array, can be empty)", field)})
		} else if _, ok := v.([]interface{}); !ok {
			issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: field, Message: fmt.Sprintf("%s must be an array", field)})
		}
	}

	// --- senses object with passive_perception ---
	if sensesRaw, exists := monster["senses"]; !exists || sensesRaw == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "senses", Message: "Missing required field: senses"})
	} else if senses, ok := sensesRaw.(map[string]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "senses", Message: "senses must be an object"})
	} else if _, exists := senses["passive_perception"]; !exists {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "senses.passive_perception", Message: "senses missing required field: passive_perception"})
	}

	// --- preferred_range ---
	if _, exists := monster["preferred_range"]; !exists {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "preferred_range", Message: "Missing required field: preferred_range"})
	}

	// --- actions array ---
	if actionsRaw, exists := monster["actions"]; !exists || actionsRaw == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "actions", Message: "Missing required field: actions (must be array)"})
	} else if actions, ok := actionsRaw.([]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "actions", Message: "actions must be an array"})
	} else {
		if len(actions) == 0 {
			issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "actions", Message: "actions array is empty — monster cannot attack"})
		}
		// Validate each action
		for i, actionRaw := range actions {
			action, ok := actionRaw.(map[string]interface{})
			if !ok {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d]", i), Message: "action must be an object"})
				continue
			}
			if _, exists := action["name"]; !exists {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d].name", i), Message: "action missing required field: name"})
			}
			actionType, _ := action["type"].(string)
			if actionType == "" {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d].type", i), Message: "action missing required field: type"})
			}
			if actionType == "melee_attack" || actionType == "ranged_attack" {
				if _, exists := action["attack_bonus"]; !exists {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d].attack_bonus", i), Message: "attack action missing required field: attack_bonus"})
				}
				if hitRaw, exists := action["hit"]; !exists || hitRaw == nil {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d].hit", i), Message: "attack action missing required field: hit"})
				} else if hit, ok := hitRaw.(map[string]interface{}); ok {
					for _, hitField := range []string{"dice", "type"} {
						if v, exists := hit[hitField]; !exists || v == nil || v == "" {
							issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d].hit.%s", i, hitField), Message: fmt.Sprintf("hit missing required field: %s", hitField)})
						}
					}
				}
			}
			if actionType == "ranged_attack" {
				if _, exists := action["range"]; !exists {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("actions[%d].range", i), Message: "ranged_attack missing required field: range"})
				}
			}
		}
	}

	// --- behavior object ---
	if behaviorRaw, exists := monster["behavior"]; !exists || behaviorRaw == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "behavior", Message: "Missing required field: behavior"})
	} else if behavior, ok := behaviorRaw.(map[string]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "behavior", Message: "behavior must be an object"})
	} else {
		for _, key := range []string{"aggression", "flee_threshold", "preferred_range", "target_priority", "relentless"} {
			if _, exists := behavior[key]; !exists {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "behavior." + key, Message: fmt.Sprintf("behavior missing required key: %s", key)})
			}
		}
		// Warn if flee_threshold is 0 but relentless is false (undead/plants that never flee should be relentless)
		if ft, ok := behavior["flee_threshold"].(float64); ok && ft == 0.0 {
			if rel, ok := behavior["relentless"].(bool); ok && !rel {
				issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "behavior.relentless", Message: "flee_threshold is 0.0 but relentless is false — consider setting relentless: true for monsters that never flee"})
			}
		}
		// Warn if preferred_range in behavior doesn't match top-level preferred_range
		if topRange, exists := monster["preferred_range"]; exists {
			if behaviorRange, exists := behavior["preferred_range"]; exists {
				if topRange != behaviorRange {
					issues = append(issues, Issue{Type: "warning", Category: "monsters", File: filename, Field: "behavior.preferred_range", Message: fmt.Sprintf("behavior.preferred_range (%v) does not match top-level preferred_range (%v)", behaviorRange, topRange)})
				}
			}
		}
	}

	// --- loot_table ---
	if ltRaw, exists := monster["loot_table"]; !exists || ltRaw == nil {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "loot_table", Message: "Missing required field: loot_table"})
	} else if lt, ok := ltRaw.(map[string]interface{}); !ok {
		issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "loot_table", Message: "loot_table must be an object"})
	} else {
		if _, exists := lt["guaranteed"]; !exists {
			issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "loot_table.guaranteed", Message: "loot_table missing required field: guaranteed"})
		}
		rolls, rollsExists := lt["rolls"]
		if !rollsExists {
			issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "loot_table.rolls", Message: "loot_table missing required field: rolls"})
		}
		if tiersRaw, exists := lt["tiers"]; !exists {
			issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "loot_table.tiers", Message: "loot_table missing required field: tiers"})
		} else if tiers, ok := tiersRaw.([]interface{}); ok {
			// If rolls > 0, there must be tiers
			if rollsNum, ok := rolls.(float64); ok && rollsNum > 0 && len(tiers) == 0 {
				issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: "loot_table.tiers", Message: "loot_table.rolls > 0 but tiers array is empty"})
			}
			// Validate each tier
			for i, tierRaw := range tiers {
				tier, ok := tierRaw.(map[string]interface{})
				if !ok {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d]", i), Message: "tier must be an object"})
					continue
				}
				if _, exists := tier["name"]; !exists {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].name", i), Message: "tier missing required field: name"})
				}
				if _, exists := tier["weight"]; !exists {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].weight", i), Message: "tier missing required field: weight"})
				}
				if entriesRaw, exists := tier["entries"]; !exists {
					issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].entries", i), Message: "tier missing required field: entries"})
				} else if entries, ok := entriesRaw.([]interface{}); ok {
					for j, entryRaw := range entries {
						entry, ok := entryRaw.(map[string]interface{})
						if !ok {
							continue
						}
						itemID, _ := entry["item"].(string)
						if itemID == "" {
							issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].entries[%d].item", i, j), Message: "loot entry missing required field: item"})
						} else if itemID == "random-scroll" {
							if msg := scrollFilterProblem(entry["scroll"]); msg != "" {
								issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].entries[%d].scroll", i, j), Message: msg})
							}
						} else if itemID != "nothing" && len(validItemIDs) > 0 && !validItemIDs[itemID] {
							issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].entries[%d].item", i, j), Message: fmt.Sprintf("loot item '%s' not found in game-data/items/", itemID)})
						}
						if msg := lootQuantityProblem(entry["quantity"]); msg != "" {
							issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].entries[%d].quantity", i, j), Message: msg})
						}
						if _, exists := entry["weight"]; !exists {
							issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.tiers[%d].entries[%d].weight", i, j), Message: "loot entry missing required field: weight"})
						}
					}
				}
			}
		}
		// Validate guaranteed drops reference valid items
		if guaranteed, ok := lt["guaranteed"].([]interface{}); ok {
			for i, dropRaw := range guaranteed {
				if drop, ok := dropRaw.(map[string]interface{}); ok {
					itemID, _ := drop["item"].(string)
					if itemID != "" && itemID != "nothing" && len(validItemIDs) > 0 && !validItemIDs[itemID] {
						issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.guaranteed[%d].item", i), Message: fmt.Sprintf("guaranteed loot item '%s' not found in game-data/items/", itemID)})
					}
					if msg := lootQuantityProblem(drop["quantity"]); msg != "" {
						issues = append(issues, Issue{Type: "error", Category: "monsters", File: filename, Field: fmt.Sprintf("loot_table.guaranteed[%d].quantity", i), Message: msg})
					}
				}
			}
		}
	}

	issues = append(issues, validateMonsterMechanics(monster, filename)...)
	return issues
}

// lootQuantityProblem checks an optional loot quantity: a [min, max] pair of
// non-negative whole numbers with min <= max. Returns "" when it's fine.
func lootQuantityProblem(raw interface{}) string {
	if raw == nil {
		return ""
	}
	q, ok := raw.([]interface{})
	if !ok || len(q) != 2 {
		return "quantity must be a [min, max] pair"
	}
	lo, ok1 := q[0].(float64)
	hi, ok2 := q[1].(float64)
	if !ok1 || !ok2 || lo != float64(int(lo)) || hi != float64(int(hi)) {
		return "quantity must be whole numbers"
	}
	if lo < 0 || hi < lo {
		return fmt.Sprintf("quantity [%d, %d] needs 0 <= min <= max", int(lo), int(hi))
	}
	return ""
}

// ValidateLocations validates all location files
func ValidateLocations() ([]Issue, error) {
	issues := []Issue{}
	locationsPath := "game-data/locations"

	// Check cities and environments
	subDirs := []string{"cities", "environments"}
	for _, subDir := range subDirs {
		dirPath := filepath.Join(locationsPath, subDir)
		err := filepath.WalkDir(dirPath, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}

			if !d.IsDir() && strings.HasSuffix(path, ".json") {
				locationIssues := validateLocationFile(path)
				issues = append(issues, locationIssues...)
			}
			return nil
		})

		if err != nil {
			return issues, err
		}
	}

	return issues, nil
}

func validateLocationFile(filePath string) []Issue {
	issues := []Issue{}
	filename := filepath.Base(filePath)

	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "locations",
			File:     filename,
			Message:  fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues
	}

	var location map[string]interface{}
	if err := json.Unmarshal(data, &location); err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "locations",
			File:     filename,
			Message:  fmt.Sprintf("Invalid JSON: %v", err),
		})
		return issues
	}

	// Check required fields
	requiredFields := []string{"id", "name"}
	for _, field := range requiredFields {
		if _, exists := location[field]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "locations",
				File:     filename,
				Field:    field,
				Message:  fmt.Sprintf("Missing required field: %s", field),
			})
		}
	}

	return issues
}

// ValidateNPCs validates all NPC files
func ValidateNPCs() ([]Issue, error) {
	issues := []Issue{}
	npcsPath := "game-data/npcs"

	err := filepath.WalkDir(npcsPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			npcIssues := validateNPCFile(path)
			issues = append(issues, npcIssues...)
		}
		return nil
	})

	return issues, err
}

func validateNPCFile(filePath string) []Issue {
	issues := []Issue{}
	filename := filepath.Base(filePath)

	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "npcs",
			File:     filename,
			Message:  fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues
	}

	var npc map[string]interface{}
	if err := json.Unmarshal(data, &npc); err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "npcs",
			File:     filename,
			Message:  fmt.Sprintf("Invalid JSON: %v", err),
		})
		return issues
	}

	// Check required fields
	requiredFields := []string{"id", "name"}
	for _, field := range requiredFields {
		if _, exists := npc[field]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "npcs",
				File:     filename,
				Field:    field,
				Message:  fmt.Sprintf("Missing required field: %s", field),
			})
		}
	}

	// Every item the NPC sells, charges or takes must exist: a shop listing an
	// item that isn't in the catalog breaks buying it.
	// Pricing only knows two shop types; anything else silently prices as general.
	if shop, ok := npc["shop_config"].(map[string]interface{}); ok {
		if st, _ := shop["shop_type"].(string); st != "general" && st != "specialty" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "npcs",
				File:     filename,
				Field:    "shop_config.shop_type",
				Message:  fmt.Sprintf("shop_type %q must be \"general\" or \"specialty\"", st),
			})
		}
	}

	if dialogue, ok := npc["dialogue"].(map[string]interface{}); ok {
		for _, p := range DialogueOptionProblems(dialogue) {
			issues = append(issues, Issue{Type: "error", Category: "npcs", File: filename, Field: "dialogue", Message: p})
		}
	}
	for _, p := range givesProblems(npc) {
		issues = append(issues, Issue{Type: "error", Category: "npcs", File: filename, Field: "dialogue", Message: p})
	}
	for _, p := range showProblems(npc) {
		issues = append(issues, Issue{Type: "error", Category: "npcs", File: filename, Field: "show_config", Message: p})
	}
	var typed types.NPCData
	if json.Unmarshal(data, &typed) == nil {
		for _, p := range EnchanterProblems(&typed) {
			issues = append(issues, Issue{Type: "error", Category: "npcs", File: filename, Field: "enchant_config", Message: p})
		}
	}

	known := knownItemIDs()
	dropOnly := dropOnlyItemIDs()
	for _, ref := range npcItemRefs(npc) {
		if !known[ref.id] {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "npcs",
				File:     filename,
				Field:    ref.where,
				Message:  fmt.Sprintf("Unknown item %q in %s", ref.id, ref.where),
			})
		} else if dropOnly[ref.id] && ref.where == "shop_config.inventory" {
			// "drop-only" items are found, never bought.
			issues = append(issues, Issue{
				Type:     "error",
				Category: "npcs",
				File:     filename,
				Field:    ref.where,
				Message:  fmt.Sprintf("Shop sells %q, which is tagged drop-only", ref.id),
			})
		}
	}

	return issues
}

type npcItemRef struct{ id, where string }

// npcItemRefs lists the items an NPC file names: shop stock, vault fees, and
// items dialogue nodes require or consume.
func npcItemRefs(npc map[string]interface{}) []npcItemRef {
	var refs []npcItemRef
	listIDs := func(raw interface{}, where string, keys ...string) {
		list, _ := raw.([]interface{})
		for _, e := range list {
			m, _ := e.(map[string]interface{})
			for _, k := range keys {
				if id, _ := m[k].(string); id != "" {
					refs = append(refs, npcItemRef{id, where})
				}
			}
		}
	}
	if shop, ok := npc["shop_config"].(map[string]interface{}); ok {
		listIDs(shop["inventory"], "shop_config.inventory", "item_id", "id")
	}
	if storage, ok := npc["storage_config"].(map[string]interface{}); ok {
		listIDs(storage["registration_items"], "storage_config.registration_items", "id", "item_id")
	}
	if shows, ok := npc["show_config"].(map[string]interface{}); ok {
		byDay, _ := shows["shows_by_day"].(map[string]interface{})
		for day, raw := range byDay {
			list, _ := raw.([]interface{})
			for _, sh := range list {
				m, _ := sh.(map[string]interface{})
				instr, _ := m["required_instruments"].([]interface{})
				for _, i := range instr {
					if id, _ := i.(string); id != "" {
						refs = append(refs, npcItemRef{id, "show_config.shows_by_day." + day})
					}
				}
			}
		}
	}
	if dialogue, ok := npc["dialogue"].(map[string]interface{}); ok {
		for key, raw := range dialogue {
			node, _ := raw.(map[string]interface{})
			listIDs(node["consume_items"], "dialogue."+key+".consume_items", "id", "item_id")
			listIDs(node["gives"], "dialogue."+key+".gives", "id", "item_id")
			if req, ok := node["requirements"].(map[string]interface{}); ok {
				listIDs(req["items"], "dialogue."+key+".requirements.items", "id", "item_id")
			}
			opts, _ := node["options"].([]interface{})
			for i, o := range opts {
				m, _ := o.(map[string]interface{}) // plain keys are strings
				if cost, ok := m["cost"].(map[string]interface{}); ok {
					listIDs(cost["items"], fmt.Sprintf("dialogue.%s.options[%d].cost.items", key, i), "id", "item_id")
				}
			}
		}
	}
	return refs
}

// showProblems checks performances: an NPC that offers to book a show (a
// "book_show" action on its schedule or dialogue) needs a show_config, and
// every show needs an id, a name and an instrument to be played on.
func showProblems(npc map[string]interface{}) []string {
	offers := false
	sched, _ := npc["schedule"].([]interface{})
	for _, raw := range sched {
		e, _ := raw.(map[string]interface{})
		acts, _ := e["available_actions"].([]interface{})
		for _, a := range acts {
			offers = offers || a == "book_show"
		}
	}
	dialogue, _ := npc["dialogue"].(map[string]interface{})
	for _, raw := range dialogue {
		node, _ := raw.(map[string]interface{})
		offers = offers || node["action"] == "book_show"
	}
	cfg, ok := npc["show_config"].(map[string]interface{})
	if !ok {
		if offers {
			return []string{"offers to book shows (book_show) but has no show_config"}
		}
		return nil
	}
	var problems []string
	showTime, _ := cfg["show_time"].(float64)
	deadline, _ := cfg["booking_deadline"].(float64)
	if showTime <= 0 || deadline <= 0 || deadline > showTime {
		problems = append(problems, "show_time and booking_deadline must be set, with booking closing before the show")
	}
	byDay, _ := cfg["shows_by_day"].(map[string]interface{})
	if len(byDay) == 0 {
		problems = append(problems, "show_config has no shows_by_day")
	}
	for day, raw := range byDay {
		list, _ := raw.([]interface{})
		for i, sh := range list {
			m, _ := sh.(map[string]interface{})
			id, _ := m["id"].(string)
			name, _ := m["name"].(string)
			instr, _ := m["required_instruments"].([]interface{})
			if id == "" || name == "" || len(instr) == 0 {
				problems = append(problems, fmt.Sprintf("shows_by_day.%s[%d] needs an id, a name and at least one instrument", day, i))
			}
		}
	}
	return problems
}

// givesProblems checks commissions: a node that "gives" items is reached only
// through a labelled option with a cost (the server refuses it otherwise), so
// one that's a plain option, or that nothing pays for, is a mistake.
func givesProblems(npc map[string]interface{}) []string {
	dialogue, _ := npc["dialogue"].(map[string]interface{})
	paid := map[string]bool{}
	plain := map[string]bool{}
	for _, raw := range dialogue {
		node, _ := raw.(map[string]interface{})
		opts, _ := node["options"].([]interface{})
		for _, o := range opts {
			switch v := o.(type) {
			case string:
				plain[v] = true
			case map[string]interface{}:
				next, _ := v["next"].(string)
				if cost, ok := v["cost"].(map[string]interface{}); ok && (cost["gold"] != nil || cost["items"] != nil) {
					paid[next] = true
				}
			}
		}
	}
	var out []string
	for key, raw := range dialogue {
		node, _ := raw.(map[string]interface{})
		if node["gives"] == nil {
			continue
		}
		if !paid[key] {
			out = append(out, fmt.Sprintf("dialogue.%s gives items, but no labelled option with a cost leads to it", key))
		}
		if plain[key] {
			out = append(out, fmt.Sprintf("dialogue.%s gives items, so it can't be a plain option (it has to be paid for)", key))
		}
	}
	sort.Strings(out)
	return out
}

var (
	itemIDsOnce sync.Once
	itemIDs     map[string]bool
)

// knownItemIDs is the set of item ids in game-data/items (loaded once).
func knownItemIDs() map[string]bool {
	itemIDsOnce.Do(func() {
		itemIDs = map[string]bool{}
		entries, _ := os.ReadDir("game-data/items")
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				itemIDs[strings.TrimSuffix(e.Name(), ".json")] = true
			}
		}
		withGeneratedGems(withGeneratedFish(withGeneratedScrolls(itemIDs)))
	})
	return itemIDs
}

var (
	dropOnlyOnce sync.Once
	dropOnlyIDs  map[string]bool
)

// dropOnlyItemIDs is the set of items tagged "drop-only": rare finds that no
// shop may stock (loaded once).
func dropOnlyItemIDs() map[string]bool {
	dropOnlyOnce.Do(func() {
		dropOnlyIDs = map[string]bool{}
		entries, _ := os.ReadDir("game-data/items")
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join("game-data/items", e.Name()))
			if err != nil {
				continue
			}
			var item struct {
				Tags []string `json:"tags"`
			}
			if json.Unmarshal(raw, &item) != nil {
				continue
			}
			for _, t := range item.Tags {
				if t == "drop-only" {
					dropOnlyIDs[strings.TrimSuffix(e.Name(), ".json")] = true
				}
			}
		}
	})
	return dropOnlyIDs
}

// ValidateStartingGear validates the starting gear configuration file
// ValidateStartingGear validates the starting gear configuration file
func ValidateStartingGear() ([]Issue, error) {
	issues := []Issue{}
	filePath := "game-data/systems/new-character/starting-gear.json"

	// Build valid item IDs set for reference checking
	validItemIDs := make(map[string]bool)
	packItemIDs := make(map[string]bool)
	itemsPath := "game-data/items"

	// Walk through items to build both maps
	filepath.WalkDir(itemsPath, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".json") {
			filename := strings.TrimSuffix(filepath.Base(path), ".json")
			validItemIDs[filename] = true

			// Check if this item is a pack
			data, err := os.ReadFile(path)
			if err == nil {
				var item map[string]interface{}
				if json.Unmarshal(data, &item) == nil {
					if itemType, ok := item["type"].(string); ok {
						if itemType == "Pack" {
							packItemIDs[filename] = true
						}
					}
				}
			}
		}
		return nil
	})

	// Read starting gear file
	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Message:  fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues, err
	}

	var gearData []map[string]interface{}
	if err := json.Unmarshal(data, &gearData); err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Message:  fmt.Sprintf("Invalid JSON: %v", err),
		})
		return issues, err
	}

	// Validate each class entry
	for i, classEntry := range gearData {
		className := "unknown"
		if class, ok := classEntry["class"].(string); ok {
			className = class
		} else {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    fmt.Sprintf("entry[%d].class", i),
				Message:  "Missing or invalid 'class' field",
			})
			continue
		}

		// Check starting_gear exists
		startingGear, ok := classEntry["starting_gear"].(map[string]interface{})
		if !ok {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    className + ".starting_gear",
				Message:  "Missing 'starting_gear' object",
			})
			continue
		}

		// Check for pack in given_items
		hasPackInGivenItems := false
		if givenItems, ok := startingGear["given_items"].([]interface{}); ok {
			for _, item := range givenItems {
				if itemMap, ok := item.(map[string]interface{}); ok {
					if itemID, ok := itemMap["item"].(string); ok {
						if packItemIDs[itemID] {
							hasPackInGivenItems = true
							break
						}
					}
				}
			}
		}

		// Check for pack_choice
		hasPackChoice := false
		if _, ok := startingGear["pack_choice"]; ok {
			hasPackChoice = true
		}

		// Validate mutual exclusivity: either pack_choice OR pack in given_items, not both
		if hasPackChoice && hasPackInGivenItems {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    className + ".starting_gear",
				Message:  "Cannot have both 'pack_choice' and a pack in 'given_items'. Use one or the other.",
			})
		}

		// Validate equipment_choices
		if equipmentChoices, ok := startingGear["equipment_choices"].([]interface{}); ok {
			for choiceIdx, choice := range equipmentChoices {
				if choiceMap, ok := choice.(map[string]interface{}); ok {
					validateEquipmentChoice(choiceMap, className, choiceIdx, validItemIDs, &issues)
				} else {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.equipment_choices[%d]", className, choiceIdx),
						Message:  "Equipment choice must be an object",
					})
				}
			}
		} else {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    className + ".equipment_choices",
				Message:  "Missing or invalid 'equipment_choices' array",
			})
		}

		// Validate pack_choice (must reference actual pack items)
		if packChoice, ok := startingGear["pack_choice"].(map[string]interface{}); ok {
			if options, ok := packChoice["options"].([]interface{}); ok {
				for optIdx, opt := range options {
					if packID, ok := opt.(string); ok {
						if !validItemIDs[packID] {
							issues = append(issues, Issue{
								Type:     "error",
								Category: "starting-gear",
								File:     "starting-gear.json",
								Field:    fmt.Sprintf("%s.pack_choice.options[%d]", className, optIdx),
								Message:  fmt.Sprintf("Invalid pack ID '%s'", packID),
							})
						} else if !packItemIDs[packID] {
							issues = append(issues, Issue{
								Type:     "error",
								Category: "starting-gear",
								File:     "starting-gear.json",
								Field:    fmt.Sprintf("%s.pack_choice.options[%d]", className, optIdx),
								Message:  fmt.Sprintf("Item '%s' is not a pack (type must be 'Pack')", packID),
							})
						}
					} else {
						issues = append(issues, Issue{
							Type:     "error",
							Category: "starting-gear",
							File:     "starting-gear.json",
							Field:    fmt.Sprintf("%s.pack_choice.options[%d]", className, optIdx),
							Message:  "Pack option must be a string (pack ID)",
						})
					}
				}
			}
		}

		// Validate given_items
		if givenItems, ok := startingGear["given_items"].([]interface{}); ok {
			for itemIdx, item := range givenItems {
				if itemMap, ok := item.(map[string]interface{}); ok {
					if itemID, ok := itemMap["item"].(string); ok {
						if !validItemIDs[itemID] {
							issues = append(issues, Issue{
								Type:     "error",
								Category: "starting-gear",
								File:     "starting-gear.json",
								Field:    fmt.Sprintf("%s.given_items[%d].item", className, itemIdx),
								Message:  fmt.Sprintf("Invalid item ID '%s'", itemID),
							})
						}
					} else {
						issues = append(issues, Issue{
							Type:     "error",
							Category: "starting-gear",
							File:     "starting-gear.json",
							Field:    fmt.Sprintf("%s.given_items[%d].item", className, itemIdx),
							Message:  "Given item must have 'item' field with string value",
						})
					}

					if quantity, ok := itemMap["quantity"].(float64); ok {
						if quantity < 1 {
							issues = append(issues, Issue{
								Type:     "error",
								Category: "starting-gear",
								File:     "starting-gear.json",
								Field:    fmt.Sprintf("%s.given_items[%d].quantity", className, itemIdx),
								Message:  "Quantity must be at least 1",
							})
						}
					} else {
						issues = append(issues, Issue{
							Type:     "error",
							Category: "starting-gear",
							File:     "starting-gear.json",
							Field:    fmt.Sprintf("%s.given_items[%d].quantity", className, itemIdx),
							Message:  "Missing or invalid 'quantity' field",
						})
					}
				} else {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.given_items[%d]", className, itemIdx),
						Message:  "Given item must be an object with 'item' and 'quantity' fields",
					})
				}
			}
		}
	}

	return issues, nil
}

// Helper function to validate an equipment choice
func validateEquipmentChoice(choice map[string]interface{}, className string, choiceIdx int, validItemIDs map[string]bool, issues *[]Issue) {
	options, ok := choice["options"].([]interface{})
	if !ok {
		*issues = append(*issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Field:    fmt.Sprintf("%s.equipment_choices[%d].options", className, choiceIdx),
			Message:  "Missing or invalid 'options' array",
		})
		return
	}

	for optIdx, option := range options {
		if optMap, ok := option.(map[string]interface{}); ok {
			optType, _ := optMap["type"].(string)

			switch optType {
			case "single":
				validateSingleOption(optMap, className, choiceIdx, optIdx, validItemIDs, issues)
			case "bundle":
				validateBundleOption(optMap, className, choiceIdx, optIdx, validItemIDs, issues)
			case "multi_slot":
				validateMultiSlotOption(optMap, className, choiceIdx, optIdx, validItemIDs, issues)
			default:
				*issues = append(*issues, Issue{
					Type:     "error",
					Category: "starting-gear",
					File:     "starting-gear.json",
					Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].type", className, choiceIdx, optIdx),
					Message:  fmt.Sprintf("Invalid option type '%s'. Must be 'single', 'bundle', or 'multi_slot'", optType),
				})
			}
		} else {
			*issues = append(*issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d]", className, choiceIdx, optIdx),
				Message:  "Option must be an object",
			})
		}
	}
}

// Validate single option
func validateSingleOption(opt map[string]interface{}, className string, choiceIdx, optIdx int, validItemIDs map[string]bool, issues *[]Issue) {
	itemID, ok := opt["item"].(string)
	if !ok {
		*issues = append(*issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].item", className, choiceIdx, optIdx),
			Message:  "Single option must have 'item' field with string value",
		})
		return
	}

	if !validItemIDs[itemID] {
		*issues = append(*issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].item", className, choiceIdx, optIdx),
			Message:  fmt.Sprintf("Invalid item ID '%s'", itemID),
		})
	}

	if quantity, ok := opt["quantity"].(float64); ok {
		if quantity < 1 {
			*issues = append(*issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].quantity", className, choiceIdx, optIdx),
				Message:  "Quantity must be at least 1",
			})
		}
	} else {
		*issues = append(*issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].quantity", className, choiceIdx, optIdx),
			Message:  "Missing or invalid 'quantity' field",
		})
	}
}

// Validate bundle option
func validateBundleOption(opt map[string]interface{}, className string, choiceIdx, optIdx int, validItemIDs map[string]bool, issues *[]Issue) {
	items, ok := opt["items"].([]interface{})
	if !ok {
		*issues = append(*issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].items", className, choiceIdx, optIdx),
			Message:  "Bundle option must have 'items' array",
		})
		return
	}

	for itemIdx, item := range items {
		if itemMap, ok := item.(map[string]interface{}); ok {
			if itemID, ok := itemMap["item"].(string); ok {
				if !validItemIDs[itemID] {
					*issues = append(*issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].items[%d].item", className, choiceIdx, optIdx, itemIdx),
						Message:  fmt.Sprintf("Invalid item ID '%s'", itemID),
					})
				}
			} else {
				*issues = append(*issues, Issue{
					Type:     "error",
					Category: "starting-gear",
					File:     "starting-gear.json",
					Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].items[%d].item", className, choiceIdx, optIdx, itemIdx),
					Message:  "Bundle item must have 'item' field with string value",
				})
			}

			if quantity, ok := itemMap["quantity"].(float64); ok {
				if quantity < 1 {
					*issues = append(*issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].items[%d].quantity", className, choiceIdx, optIdx, itemIdx),
						Message:  "Quantity must be at least 1",
					})
				}
			} else {
				*issues = append(*issues, Issue{
					Type:     "error",
					Category: "starting-gear",
					File:     "starting-gear.json",
					Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].items[%d].quantity", className, choiceIdx, optIdx, itemIdx),
					Message:  "Missing or invalid 'quantity' field",
				})
			}
		} else {
			*issues = append(*issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].items[%d]", className, choiceIdx, optIdx, itemIdx),
				Message:  "Bundle item must be an object with 'item' and 'quantity' fields",
			})
		}
	}
}

// Validate multi_slot option
func validateMultiSlotOption(opt map[string]interface{}, className string, choiceIdx, optIdx int, validItemIDs map[string]bool, issues *[]Issue) {
	slots, ok := opt["slots"].([]interface{})
	if !ok {
		*issues = append(*issues, Issue{
			Type:     "error",
			Category: "starting-gear",
			File:     "starting-gear.json",
			Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots", className, choiceIdx, optIdx),
			Message:  "Multi-slot option must have 'slots' array",
		})
		return
	}

	for slotIdx, slot := range slots {
		if slotMap, ok := slot.(map[string]interface{}); ok {
			slotType, _ := slotMap["type"].(string)

			switch slotType {
			case "weapon_choice":
				if options, ok := slotMap["options"].([]interface{}); ok {
					for wepIdx, wep := range options {
						if wepID, ok := wep.(string); ok {
							if !validItemIDs[wepID] {
								*issues = append(*issues, Issue{
									Type:     "error",
									Category: "starting-gear",
									File:     "starting-gear.json",
									Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].options[%d]", className, choiceIdx, optIdx, slotIdx, wepIdx),
									Message:  fmt.Sprintf("Invalid weapon ID '%s'", wepID),
								})
							}
						} else {
							*issues = append(*issues, Issue{
								Type:     "error",
								Category: "starting-gear",
								File:     "starting-gear.json",
								Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].options[%d]", className, choiceIdx, optIdx, slotIdx, wepIdx),
								Message:  "Weapon choice option must be a string (item ID)",
							})
						}
					}
				} else {
					*issues = append(*issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].options", className, choiceIdx, optIdx, slotIdx),
						Message:  "Weapon choice must have 'options' array of item IDs",
					})
				}

			case "fixed":
				if itemID, ok := slotMap["item"].(string); ok {
					if !validItemIDs[itemID] {
						*issues = append(*issues, Issue{
							Type:     "error",
							Category: "starting-gear",
							File:     "starting-gear.json",
							Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].item", className, choiceIdx, optIdx, slotIdx),
							Message:  fmt.Sprintf("Invalid item ID '%s'", itemID),
						})
					}
				} else {
					*issues = append(*issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].item", className, choiceIdx, optIdx, slotIdx),
						Message:  "Fixed slot must have 'item' field with string value",
					})
				}

				if quantity, ok := slotMap["quantity"].(float64); ok {
					if quantity < 1 {
						*issues = append(*issues, Issue{
							Type:     "error",
							Category: "starting-gear",
							File:     "starting-gear.json",
							Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].quantity", className, choiceIdx, optIdx, slotIdx),
							Message:  "Quantity must be at least 1",
						})
					}
				} else {
					*issues = append(*issues, Issue{
						Type:     "error",
						Category: "starting-gear",
						File:     "starting-gear.json",
						Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].quantity", className, choiceIdx, optIdx, slotIdx),
						Message:  "Missing or invalid 'quantity' field",
					})
				}

			default:
				*issues = append(*issues, Issue{
					Type:     "error",
					Category: "starting-gear",
					File:     "starting-gear.json",
					Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d].type", className, choiceIdx, optIdx, slotIdx),
					Message:  fmt.Sprintf("Invalid slot type '%s'. Must be 'weapon_choice' or 'fixed'", slotType),
				})
			}
		} else {
			*issues = append(*issues, Issue{
				Type:     "error",
				Category: "starting-gear",
				File:     "starting-gear.json",
				Field:    fmt.Sprintf("%s.equipment_choices[%d].options[%d].slots[%d]", className, choiceIdx, optIdx, slotIdx),
				Message:  "Slot must be an object",
			})
		}
	}
}

// ValidateEffects validates all effect files against the new schema
func ValidateEffects() ([]Issue, error) {
	issues := []Issue{}
	effectsPath := "game-data/effects"

	// Load effect types for validation
	effectTypes, err := loadEffectTypes("game-data/systems/effects.json")
	if err != nil {
		return nil, fmt.Errorf("failed to load effect types: %w", err)
	}

	// Find all effect files
	err = filepath.WalkDir(effectsPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			effectIssues := validateEffectFile(path, effectTypes)
			issues = append(issues, effectIssues...)
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return issues, nil
}

func loadEffectTypes(path string) (map[string]effectTypeInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var wrapper struct {
		EffectTypes map[string]effectTypeInfo `json:"effect_types"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return nil, err
	}

	return wrapper.EffectTypes, nil
}

type effectTypeInfo struct {
	ID             string `json:"id"`
	Property       string `json:"property"`
	Description    string `json:"description"`
	Category       string `json:"category"`
	AllowsPeriodic bool   `json:"allows_periodic"`
}

func validateEffectFile(filePath string, effectTypes map[string]effectTypeInfo) []Issue {
	issues := []Issue{}
	filename := filepath.Base(filePath)

	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Message:  fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues
	}

	var effect map[string]interface{}
	if err := json.Unmarshal(data, &effect); err != nil {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Message:  fmt.Sprintf("Failed to parse JSON: %v", err),
		})
		return issues
	}

	// Rule 1: Required fields
	requiredFields := []string{"id", "name", "description"}
	for _, field := range requiredFields {
		if _, exists := effect[field]; !exists {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "effects",
				File:     filename,
				Field:    field,
				Message:  fmt.Sprintf("Required field '%s' is missing", field),
			})
		}
	}

	// Check for new structure vs old structure
	hasModifiers := false
	if modifiers, ok := effect["modifiers"].([]interface{}); ok && len(modifiers) > 0 {
		hasModifiers = true
	}
	// A weapon coating does its work through combat_buff instead.
	if raw, ok := effect["combat_buff"].(map[string]interface{}); ok {
		hasModifiers = true
		for _, p := range EffectBuffProblems(raw) {
			issues = append(issues, Issue{Type: "error", Category: "effects", File: filename, Field: "combat_buff", Message: p})
		}
	}

	hasOldStructure := false
	if effects, ok := effect["effects"].([]interface{}); ok && len(effects) > 0 {
		hasOldStructure = true
	}

	// Check for new required fields
	if !hasModifiers {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Field:    "modifiers",
			Message:  "Required field 'modifiers' is missing or empty (use 'modifiers' instead of 'effects')",
		})
	}

	if _, exists := effect["source_type"]; !exists {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Field:    "source_type",
			Message:  "Required field 'source_type' is missing (must be 'system_ticker', 'system_status', or 'applied')",
		})
	}

	if _, exists := effect["category"]; !exists {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Field:    "category",
			Message:  "Required field 'category' is missing (must be 'buff', 'debuff', or 'status')",
		})
	}

	if _, exists := effect["removal"]; !exists {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Field:    "removal",
			Message:  "Required field 'removal' is missing",
		})
	}

	if _, exists := effect["visible"]; !exists {
		issues = append(issues, Issue{
			Type:     "error",
			Category: "effects",
			File:     filename,
			Field:    "visible",
			Message:  "Required field 'visible' is missing",
		})
	}

	// Rule 2: source_type validation
	if sourceType, ok := effect["source_type"].(string); ok {
		validSourceTypes := map[string]bool{
			"system_ticker": true,
			"system_status": true,
			"applied":       true,
		}
		if !validSourceTypes[sourceType] {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "effects",
				File:     filename,
				Field:    "source_type",
				Message:  fmt.Sprintf("Invalid source_type '%s' (must be 'system_ticker', 'system_status', or 'applied')", sourceType),
			})
		}

		// NEW RULE: system_status effects must have system_check
		if sourceType == "system_status" {
			if systemCheck, ok := effect["system_check"].(map[string]interface{}); !ok {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    "system_check",
					Message:  "system_status effects must have 'system_check' defined",
				})
			} else {
				// Validate system_check fields
				validStats := map[string]bool{"hunger": true, "fatigue": true, "weight_percent": true, "hp_percent": true, "mana_percent": true}
				validOperators := map[string]bool{"==": true, "!=": true, "<": true, "<=": true, ">": true, ">=": true}

				if stat, ok := systemCheck["stat"].(string); !ok || stat == "" {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    "system_check.stat",
						Message:  "system_check must have 'stat' field",
					})
				} else if !validStats[stat] {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    "system_check.stat",
						Message:  fmt.Sprintf("Invalid stat '%s' (must be: hunger, fatigue, weight_percent, hp_percent, mana_percent)", stat),
					})
				} else {
					// Validate value range based on stat
					if value, ok := systemCheck["value"].(float64); ok {
						intValue := int(value)
						switch stat {
						case "hunger":
							if intValue < 0 || intValue > 3 {
								issues = append(issues, Issue{
									Type:     "error",
									Category: "effects",
									File:     filename,
									Field:    "system_check.value",
									Message:  "hunger value must be 0-3",
								})
							}
						case "fatigue":
							if intValue < 0 || intValue > 10 {
								issues = append(issues, Issue{
									Type:     "error",
									Category: "effects",
									File:     filename,
									Field:    "system_check.value",
									Message:  "fatigue value must be 0-10",
								})
							}
						case "weight_percent":
							if intValue < 0 || intValue > 300 {
								issues = append(issues, Issue{
									Type:     "error",
									Category: "effects",
									File:     filename,
									Field:    "system_check.value",
									Message:  "weight_percent value must be 0-300",
								})
							}
						case "hp_percent", "mana_percent":
							if intValue < 0 || intValue > 100 {
								issues = append(issues, Issue{
									Type:     "error",
									Category: "effects",
									File:     filename,
									Field:    "system_check.value",
									Message:  fmt.Sprintf("%s value must be 0-100", stat),
								})
							}
						}
					}
				}

				if operator, ok := systemCheck["operator"].(string); !ok || operator == "" {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    "system_check.operator",
						Message:  "system_check must have 'operator' field",
					})
				} else if !validOperators[operator] {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    "system_check.operator",
						Message:  fmt.Sprintf("Invalid operator '%s' (must be: ==, !=, <, <=, >, >=)", operator),
					})
				}

				if _, ok := systemCheck["value"]; !ok {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    "system_check.value",
						Message:  "system_check must have 'value' field",
					})
				}
			}
		}

		// Rule 4 & 5: visible field validation
		if visible, ok := effect["visible"].(bool); ok {
			// system_ticker must always be hidden (they fire silently in the background)
			if sourceType == "system_ticker" && visible {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    "visible",
					Message:  "system_ticker effects must have visible=false",
				})
			}
			// system_status must always be visible (players need to see encumbrance/hunger state)
			if sourceType == "system_status" && !visible {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    "visible",
					Message:  "system_status effects must have visible=true",
				})
			}
			// applied effects: value can be true or false, no constraint
		} else if _, exists := effect["visible"]; !exists {
			// visible field is missing entirely — require it to be explicitly set
			issues = append(issues, Issue{
				Type:     "error",
				Category: "effects",
				File:     filename,
				Field:    "visible",
				Message:  "Required field 'visible' is missing (must be true or false)",
			})
		}

		// Rule 10: Applied effects should have message
		if sourceType == "applied" {
			if message, ok := effect["message"].(string); !ok || strings.TrimSpace(message) == "" {
				issues = append(issues, Issue{
					Type:     "warning",
					Category: "effects",
					File:     filename,
					Field:    "message",
					Message:  "Applied effects should have a message field",
				})
			}
		}
	}

	// Rule 3: category validation
	if category, ok := effect["category"].(string); ok {
		validCategories := map[string]bool{
			"buff":   true,
			"debuff": true,
			"status": true,
		}
		if !validCategories[category] {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "effects",
				File:     filename,
				Field:    "category",
				Message:  fmt.Sprintf("Invalid category '%s' (must be 'buff', 'debuff', or 'status')", category),
			})
		}
	}

	// Rule 6-9: Modifier validation
	if modifiers, ok := effect["modifiers"].([]interface{}); ok {
		periodicCount := make(map[string]int) // Track periodic modifiers per stat

		for i, mod := range modifiers {
			modMap, ok := mod.(map[string]interface{})
			if !ok {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    fmt.Sprintf("modifiers[%d]", i),
					Message:  "Modifier must be an object",
				})
				continue
			}

			// Validate stat type exists
			stat, ok := modMap["stat"].(string)
			if !ok {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    fmt.Sprintf("modifiers[%d].stat", i),
					Message:  "Modifier must have 'stat' field",
				})
				continue
			}

			effectType, exists := effectTypes[stat]
			if !exists {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    fmt.Sprintf("modifiers[%d].stat", i),
					Message:  fmt.Sprintf("Unknown stat type '%s'", stat),
				})
				continue
			}

			// Validate modifier type
			modType, ok := modMap["type"].(string)
			if !ok {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    fmt.Sprintf("modifiers[%d].type", i),
					Message:  "Modifier must have 'type' field",
				})
				continue
			}

			validModTypes := map[string]bool{
				"instant":  true,
				"constant": true,
				"periodic": true,
			}
			if !validModTypes[modType] {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    fmt.Sprintf("modifiers[%d].type", i),
					Message:  fmt.Sprintf("Invalid modifier type '%s' (must be 'instant', 'constant', or 'periodic')", modType),
				})
			}

			// Rule 7: Validate modifier type based on category
			switch effectType.Category {
			case "stat", "capacity":
				// Stats and capacities should ONLY use constant type
				if modType != "constant" {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    fmt.Sprintf("modifiers[%d].type", i),
						Message:  fmt.Sprintf("Stat/capacity '%s' should use type 'constant' (not '%s')", stat, modType),
					})
				}
			case "resource":
				// Resources can use instant, constant, or periodic
				// (already validated above that it's one of these three)

				// Resources should NOT use constant for direct modifications
				// (instant for one-time, periodic for repeating)
				if modType == "constant" {
					issues = append(issues, Issue{
						Type:     "warning",
						Category: "effects",
						File:     filename,
						Field:    fmt.Sprintf("modifiers[%d].type", i),
						Message:  fmt.Sprintf("Resource '%s' using type 'constant' - are you sure? Usually resources use 'instant' or 'periodic'", stat),
					})
				}
			}

			// Rule 8: Periodic modifiers need tick_interval
			if modType == "periodic" {
				if tickInterval, ok := modMap["tick_interval"].(float64); !ok || tickInterval <= 0 {
					issues = append(issues, Issue{
						Type:     "error",
						Category: "effects",
						File:     filename,
						Field:    fmt.Sprintf("modifiers[%d].tick_interval", i),
						Message:  "Periodic modifiers must have tick_interval > 0",
					})
				}
			}

			// Rule 9: Non-periodic modifiers should NOT have tick_interval
			if modType != "periodic" {
				if _, hasTick := modMap["tick_interval"]; hasTick {
					issues = append(issues, Issue{
						Type:     "warning",
						Category: "effects",
						File:     filename,
						Field:    fmt.Sprintf("modifiers[%d].tick_interval", i),
						Message:  fmt.Sprintf("Modifier type '%s' should not have tick_interval (only periodic modifiers need this)", modType),
					})
				}
			}

			// Count periodic modifiers per stat
			if modType == "periodic" {
				periodicCount[stat]++
			}

			// Rule 13: Delay only makes sense for applied effects
			if delay, ok := modMap["delay"].(float64); ok && delay > 0 {
				if sourceType, ok := effect["source_type"].(string); ok && sourceType != "applied" {
					issues = append(issues, Issue{
						Type:     "warning",
						Category: "effects",
						File:     filename,
						Field:    fmt.Sprintf("modifiers[%d].delay", i),
						Message:  fmt.Sprintf("Delay field is unusual for %s effects (typically only used for applied effects)", sourceType),
					})
				}
			}
		}

		// Rule 6: Only one periodic modifier per stat per effect
		for stat, count := range periodicCount {
			if count > 1 {
				issues = append(issues, Issue{
					Type:     "error",
					Category: "effects",
					File:     filename,
					Field:    "modifiers",
					Message:  fmt.Sprintf("Multiple periodic modifiers for stat '%s' (max: 1 per stat)", stat),
				})
			}
		}
	}

	// Rule 11-14: Deprecated fields
	// "icon" names a shared picture (types.EffectData.Icon): it must exist.
	if icon, exists := effect["icon"]; exists {
		name, _ := icon.(string)
		if name == "" {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "effects",
				File:     filename,
				Field:    "icon",
				Message:  "'icon' must be a non-empty string naming /res/img/systems/effects/<icon>.png",
			})
		} else if _, err := os.Stat(filepath.Join("www", "res", "img", "systems", "effects", name+".png")); err != nil {
			issues = append(issues, Issue{
				Type:     "error",
				Category: "effects",
				File:     filename,
				Field:    "icon",
				Message:  fmt.Sprintf("icon %q has no image at www/res/img/systems/effects/%s.png", name, name),
			})
		}
	}

	if _, exists := effect["color"]; exists {
		issues = append(issues, Issue{
			Type:     "warning",
			Category: "effects",
			File:     filename,
			Field:    "color",
			Message:  "Deprecated field 'color' found (frontend uses hardcoded colors)",
		})
	}

	if _, exists := effect["silent"]; exists {
		issues = append(issues, Issue{
			Type:     "warning",
			Category: "effects",
			File:     filename,
			Field:    "silent",
			Message:  "Deprecated field 'silent' found (use 'visible' instead)",
		})
	}

	if hasOldStructure {
		issues = append(issues, Issue{
			Type:     "warning",
			Category: "effects",
			File:     filename,
			Field:    "effects",
			Message:  "Deprecated field 'effects' found (use 'modifiers' instead)",
		})
	}

	return issues
}

// ============================================================================
// Spell Validation
// ============================================================================

// ValidateSpells validates all spell JSON files
func ValidateSpells() ([]Issue, error) {
	issues := []Issue{}
	spellsPath := "game-data/magic/spells"

	err := filepath.WalkDir(spellsPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			issues = append(issues, validateSpellFile(path)...)
		}
		return nil
	})

	return issues, err
}

func validateSpellFile(filePath string) []Issue {
	issues := []Issue{}
	filename := filepath.Base(filePath)
	idFromFilename := strings.TrimSuffix(filename, ".json")

	data, err := os.ReadFile(filePath)
	if err != nil {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename,
			Message: fmt.Sprintf("Failed to read file: %v", err),
		})
		return issues
	}

	var spell map[string]interface{}
	if err := json.Unmarshal(data, &spell); err != nil {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename,
			Message: fmt.Sprintf("Invalid JSON: %v", err),
		})
		return issues
	}

	// --- Required string fields ---
	for _, field := range []string{"name", "description", "school", "duration", "casting_time", "action_cost"} {
		val, exists := spell[field]
		if !exists {
			issues = append(issues, Issue{
				Type: "error", Category: "spells", File: filename, Field: field,
				Message: fmt.Sprintf("Missing required field: %s", field),
			})
		} else if s, ok := val.(string); !ok || s == "" {
			issues = append(issues, Issue{
				Type: "error", Category: "spells", File: filename, Field: field,
				Message: fmt.Sprintf("Required field '%s' must be a non-empty string", field),
			})
		}
	}

	// --- level: required, integer 0–9 ---
	if rawLevel, exists := spell["level"]; !exists {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "level",
			Message: "Missing required field: level",
		})
	} else if lvl, ok := rawLevel.(float64); !ok {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "level",
			Message: "Field 'level' must be an integer",
		})
	} else if lvl != float64(int(lvl)) || lvl < 0 || lvl > 9 {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "level",
			Message: fmt.Sprintf("Field 'level' must be an integer 0–9 (got %v)", lvl),
		})
	}

	// --- mana_cost: required, non-negative integer ---
	if rawMana, exists := spell["mana_cost"]; !exists {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "mana_cost",
			Message: "Missing required field: mana_cost",
		})
	} else if mc, ok := rawMana.(float64); !ok {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "mana_cost",
			Message: "Field 'mana_cost' must be a number",
		})
	} else if mc < 0 {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "mana_cost",
			Message: "Field 'mana_cost' cannot be negative",
		})
	}

	// --- concentration: required bool ---
	if rawConc, exists := spell["concentration"]; !exists {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "concentration",
			Message: "Missing required field: concentration",
		})
	} else if _, ok := rawConc.(bool); !ok {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "concentration",
			Message: "Field 'concentration' must be a boolean (true/false)",
		})
	}

	// --- classes: required non-empty array ---
	if rawClasses, exists := spell["classes"]; !exists {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "classes",
			Message: "Missing required field: classes",
		})
	} else if arr, ok := rawClasses.([]interface{}); !ok {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "classes",
			Message: "Field 'classes' must be an array",
		})
	} else if len(arr) == 0 {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "classes",
			Message: "Field 'classes' must not be empty",
		})
	}

	// --- tags: required non-empty array ---
	var tags []string
	if rawTags, exists := spell["tags"]; !exists {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "tags",
			Message: "Missing required field: tags",
		})
	} else if arr, ok := rawTags.([]interface{}); !ok {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "tags",
			Message: "Field 'tags' must be an array",
		})
	} else if len(arr) == 0 {
		issues = append(issues, Issue{
			Type: "warning", Category: "spells", File: filename, Field: "tags",
			Message: "Field 'tags' is empty (add relevant tags like 'combat', 'utility', 'cantrip')",
		})
	} else {
		for _, t := range arr {
			if s, ok := t.(string); ok {
				tags = append(tags, s)
			}
		}
	}

	// --- school: must be a recognised D&D school ---
	validSchools := map[string]bool{
		"abjuration": true, "conjuration": true, "divination": true,
		"enchantment": true, "evocation": true, "illusion": true,
		"necromancy": true, "transmutation": true,
	}
	if school, ok := spell["school"].(string); ok && school != "" {
		if !validSchools[strings.ToLower(school)] {
			issues = append(issues, Issue{
				Type: "warning", Category: "spells", File: filename, Field: "school",
				Message: fmt.Sprintf("Non-standard school '%s' (expected one of: abjuration, conjuration, divination, enchantment, evocation, illusion, necromancy, transmutation)", school),
			})
		}
	}

	// --- duration: no underscores ---
	if dur, ok := spell["duration"].(string); ok && strings.Contains(dur, "_") {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "duration",
			Message: fmt.Sprintf("Duration '%s' contains underscores — use spaces (e.g. '1 minute' not '1_minute')", dur),
		})
	}

	// --- level-based tag checks ---
	level := 0
	if lvl, ok := spell["level"].(float64); ok {
		level = int(lvl)
	}

	if level == 0 && !contains(tags, "cantrip") {
		issues = append(issues, Issue{
			Type: "warning", Category: "spells", File: filename, Field: "tags",
			Message: "Level-0 spell is missing the 'cantrip' tag",
		})
	}
	if level > 0 && contains(tags, "cantrip") {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "tags",
			Message: fmt.Sprintf("Spell has 'cantrip' tag but level is %d (cantrips are level 0 only)", level),
		})
	}

	// --- concentration + instantaneous = warning ---
	if conc, ok := spell["concentration"].(bool); ok && conc {
		if dur, ok := spell["duration"].(string); ok && dur == "instantaneous" {
			issues = append(issues, Issue{
				Type: "warning", Category: "spells", File: filename, Field: "concentration",
				Message: "Spell is marked concentration but duration is 'instantaneous' — concentration spells need a duration",
			})
		}
	}

	// --- spell_attack: if present must be "ranged", "melee", or null ---
	if rawSA, exists := spell["spell_attack"]; exists && rawSA != nil {
		if sa, ok := rawSA.(string); ok {
			validSA := map[string]bool{"ranged": true, "melee": true, "automatic": true} // automatic: magic missile, never misses (spells/cast.go)
			if !validSA[strings.ToLower(sa)] {
				issues = append(issues, Issue{
					Type: "warning", Category: "spells", File: filename, Field: "spell_attack",
					Message: fmt.Sprintf("Non-standard spell_attack value '%s' (expected 'ranged', 'melee', 'automatic' or null)", sa),
				})
			}
		}
	}

	// --- save_type: if present must be a valid ability score or null ---
	if rawSave, exists := spell["save_type"]; exists && rawSave != nil {
		if st, ok := rawSave.(string); ok {
			validStats := map[string]bool{
				"strength": true, "dexterity": true, "constitution": true,
				"intelligence": true, "wisdom": true, "charisma": true,
			}
			if !validStats[strings.ToLower(st)] {
				issues = append(issues, Issue{
					Type: "warning", Category: "spells", File: filename, Field: "save_type",
					Message: fmt.Sprintf("Non-standard save_type '%s' (expected a D&D ability score or null)", st),
				})
			}
		}
	}

	// --- material_component: validate structure if present ---
	if rawMC, exists := spell["material_component"]; exists && rawMC != nil {
		mc, ok := rawMC.(map[string]interface{})
		if !ok {
			issues = append(issues, Issue{
				Type: "error", Category: "spells", File: filename, Field: "material_component",
				Message: "Field 'material_component' must be an object",
			})
		} else {
			// required[] must be an array
			if rawReq, exists := mc["required"]; !exists {
				issues = append(issues, Issue{
					Type: "error", Category: "spells", File: filename, Field: "material_component.required",
					Message: "material_component must have a 'required' array",
				})
			} else if reqArr, ok := rawReq.([]interface{}); ok {
				for i, entry := range reqArr {
					entryMap, ok := entry.(map[string]interface{})
					if !ok {
						issues = append(issues, Issue{
							Type: "error", Category: "spells", File: filename, Field: fmt.Sprintf("material_component.required[%d]", i),
							Message: "Each required entry must be an object",
						})
						continue
					}
					if comp, ok := entryMap["component"].(string); !ok || comp == "" {
						issues = append(issues, Issue{
							Type: "error", Category: "spells", File: filename, Field: fmt.Sprintf("material_component.required[%d].component", i),
							Message: "Required component entry must have a non-empty 'component' string",
						})
					}
					if qty, ok := entryMap["quantity"].(float64); !ok || qty < 1 {
						issues = append(issues, Issue{
							Type: "error", Category: "spells", File: filename, Field: fmt.Sprintf("material_component.required[%d].quantity", i),
							Message: "Required component entry must have 'quantity' >= 1",
						})
					}
				}
			}
			// focus_provided should be a string
			if fp, exists := mc["focus_provided"]; exists {
				if _, ok := fp.(string); !ok {
					issues = append(issues, Issue{
						Type: "error", Category: "spells", File: filename, Field: "material_component.focus_provided",
						Message: "Field 'focus_provided' must be a string",
					})
				}
			}
		}
	}

	// --- ID must match filename ---
	if id, ok := spell["id"].(string); ok && id != idFromFilename {
		issues = append(issues, Issue{
			Type: "error", Category: "spells", File: filename, Field: "id",
			Message: fmt.Sprintf("Spell 'id' field '%s' doesn't match filename '%s'", id, idFromFilename),
		})
	}

	// --- data-driven mechanics (combat_buff, applies_condition, …) ---
	issues = append(issues, validateSpellMechanics(spell, filename)...)

	return issues
}
