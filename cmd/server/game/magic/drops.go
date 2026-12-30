// Package magic is the magic items' own rules (docs/draft/magic-items.md):
// which monsters drop them, and how often (game-data/systems/magic-drops.json).
package magic

import (
	"encoding/json"
	"log"
	"math/rand"
	"slices"
	"sync"

	serverdb "pubkey-quest/cmd/server/db"
)

// Drops is magic-drops.json.
type Drops struct {
	// OneIn is the chance per kill by rarity: 1 in N.
	OneIn   map[string]int `json:"one_in"`
	Entries []DropEntry    `json:"drops"`
}

// DropEntry is a set of items some monsters drop: one roll per kill, a hit
// gives one of the items at random. Its items share a rarity.
type DropEntry struct {
	Items    []string `json:"items"`
	Monsters []string `json:"monsters"`
}

// Parse reads magic-drops.json.
func Parse(data []byte) (*Drops, error) {
	var d Drops
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// Rng is what a roll needs (*math/rand.Rand has it; tests pass their own).
type Rng interface {
	Intn(n int) int
}

// Global is the shared random source (kill drops are rolled like the loot
// table, not seeded: game/rolls is for what a reload must not change).
var Global Rng = globalRng{}

type globalRng struct{}

func (globalRng) Intn(n int) int { return rand.Intn(n) }

// Roll is what one kill of monsterID drops: each entry that lists it rolls
// its own 1-in-N (rarityOf says an item's rarity), apart from the monster's
// loot table. Returns the item ids that dropped.
func (d *Drops) Roll(monsterID string, rarityOf func(itemID string) string, rng Rng) []string {
	if d == nil {
		return nil
	}
	var out []string
	for _, e := range d.Entries {
		if len(e.Items) == 0 || !slices.Contains(e.Monsters, monsterID) {
			continue
		}
		n := d.OneIn[rarityOf(e.Items[0])]
		if n <= 0 || rng.Intn(n) != 0 {
			continue
		}
		out = append(out, e.Items[rng.Intn(len(e.Items))])
	}
	return out
}

// Chance is the share of kills of monsterID that drop itemID (for tests and
// the wiki): its entries' 1-in-N, split among their items.
func (d *Drops) Chance(monsterID, itemID string, rarityOf func(string) string) float64 {
	if d == nil {
		return 0
	}
	miss := 1.0
	for _, e := range d.Entries {
		if !slices.Contains(e.Monsters, monsterID) || !slices.Contains(e.Items, itemID) {
			continue
		}
		if n := d.OneIn[rarityOf(e.Items[0])]; n > 0 {
			miss *= 1 - 1/float64(n)/float64(len(e.Items))
		}
	}
	return 1 - miss
}

var (
	loadOnce sync.Once
	loaded   *Drops
	// Source overrides the systems table (tests).
	Source func() *Drops
)

// Config is magic-drops.json from the systems table, read once (nil before
// there's a database or when it's missing).
func Config() *Drops {
	if Source != nil {
		return Source()
	}
	loadOnce.Do(func() {
		database := serverdb.GetDB()
		if database == nil {
			return
		}
		var props string
		if database.QueryRow("SELECT properties FROM systems WHERE id = 'magic-drops'").Scan(&props) != nil {
			return
		}
		d, err := Parse([]byte(props))
		if err != nil {
			log.Printf("⚠️ magic-drops.json: %v", err)
			return
		}
		loaded = d
	})
	return loaded
}

// Rarity is an item's rarity from the items table ("" when unknown).
func Rarity(itemID string) string {
	it, err := serverdb.GetItemByID(itemID)
	if err != nil || it == nil {
		return ""
	}
	return it.Rarity
}
