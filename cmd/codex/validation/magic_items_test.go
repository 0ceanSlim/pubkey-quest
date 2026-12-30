package validation

import (
	"strings"
	"testing"
)

// Every worn item says whether it counts as armor, and only armor slots may.
func TestCountsAsArmorMark(t *testing.T) {
	items := map[string]map[string]any{"shield": {"id": "shield"}}
	cases := []struct {
		item map[string]any
		want string // "" = fine
	}{
		{map[string]any{"gear_slot": "boots"}, "needs \"counts_as_armor\""},
		{map[string]any{"gear_slot": "boots", "counts_as_armor": false}, ""},
		{map[string]any{"gear_slot": "boots", "counts_as_armor": true}, "never counts as armor"},
		{map[string]any{"gear_slot": "head", "counts_as_armor": true}, ""},
		{map[string]any{"gear_slot": "offhand", "counts_as_armor": true}, "only a shield"},
		{map[string]any{"gear_slot": "offhand", "counts_as_armor": true, "tags": []any{"shield"}}, ""},
		{map[string]any{"gear_slot": "hands", "counts_as_armor": false}, "only for worn items"},
		{map[string]any{"gear_slot": "ring", "counts_as_armor": false, "tags": []any{"magic"}, "rarity": "uncommon", "value": float64(9000), "notes": []any{"x"}}, "low trader value"},
		{map[string]any{"gear_slot": "hands", "casts": "no-such-spell"}, "no such spell"},
		{map[string]any{"gear_slot": "offhand", "counts_as_armor": true, "tags": []any{"shield"}, "base": "nothing"}, "isn't an item"},
	}
	for i, c := range cases {
		got := strings.Join(MagicItemProblems(c.item, items), "; ")
		if (c.want == "") != (got == "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Errorf("case %d: problems %q, want %q", i, got, c.want)
		}
	}
}
