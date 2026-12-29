package validation

import (
	"encoding/json"
	"testing"
)

func TestDialogueOptionProblems(t *testing.T) {
	cases := []struct {
		name     string
		dialogue string
		want     int
	}{
		{"every option has a node", `{"main_menu": {"options": ["browse_shop", "goodbye"]}, "browse_shop": {"action": "open_shop"}, "goodbye": {}}`, 0},
		{"option with no node", `{"main_menu": {"options": ["sell_items", "goodbye"]}, "goodbye": {}}`, 1},
		{"server-handled choices", `{"main_menu": {"options": ["smith:repair", "gem:bench", "inn:meal:stew", "quest:x"]}}`, 0},
		{"labelled option to a node", `{"main_menu": {"options": [{"label": "Pick", "next": "make", "cost": {"gold": 5}}]}, "make": {}}`, 0},
		{"labelled option to nowhere", `{"main_menu": {"options": [{"label": "Pick", "next": "gone"}]}}`, 1},
		{"labelled option with no next", `{"main_menu": {"options": [{"label": "Pick"}]}}`, 1},
	}
	for _, c := range cases {
		var d map[string]interface{}
		if err := json.Unmarshal([]byte(c.dialogue), &d); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := DialogueOptionProblems(d); len(got) != c.want {
			t.Errorf("%s: got %v, want %d problem(s)", c.name, got, c.want)
		}
	}
}
