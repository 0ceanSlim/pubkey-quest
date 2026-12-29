package validation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var neededByRe = regexp.MustCompile(`Needed by: ([^.]*)\.`)

// componentNoteIssues checks what each spell component's notes say about the
// spells that use it ("Needed by: Bless, Guiding Bolt." or "No spell needs it
// yet.") against the spells' material components, so Examine can't go stale
// when a spell's components change.
func componentNoteIssues(itemsPath, spellsPath string) []Issue {
	usedBy := map[string][]string{} // component id → spell names
	files, _ := filepath.Glob(filepath.Join(spellsPath, "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var spell struct {
			Name     string `json:"name"`
			Material struct {
				Required []struct {
					Component string `json:"component"`
				} `json:"required"`
			} `json:"material_component"`
		}
		if json.Unmarshal(data, &spell) != nil {
			continue
		}
		for _, r := range spell.Material.Required {
			usedBy[r.Component] = append(usedBy[r.Component], spell.Name)
		}
	}

	var issues []Issue
	items, _ := filepath.Glob(filepath.Join(itemsPath, "*.json"))
	for _, f := range items {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var item struct {
			ID    string   `json:"id"`
			Type  string   `json:"type"`
			Notes []string `json:"notes"`
		}
		if json.Unmarshal(data, &item) != nil || item.Type != "Spell Component" {
			continue
		}
		notes := strings.Join(item.Notes, " ")
		want := append([]string(nil), usedBy[item.ID]...)
		sort.Strings(want)
		var said []string
		if m := neededByRe.FindStringSubmatch(notes); m != nil {
			for _, s := range strings.Split(m[1], ",") {
				said = append(said, strings.TrimSpace(s))
			}
			sort.Strings(said)
		} else if !strings.Contains(notes, "No spell needs it yet") {
			continue // says it another way (holy water names its spell inline)
		}
		if strings.Join(said, ", ") != strings.Join(want, ", ") {
			msg := fmt.Sprintf("notes say it's needed by [%s], but the spells that need it are [%s]",
				strings.Join(said, ", "), strings.Join(want, ", "))
			issues = append(issues, Issue{Type: "error", Category: "items", File: filepath.Base(f), Field: "notes", Message: msg})
		}
	}
	return issues
}
