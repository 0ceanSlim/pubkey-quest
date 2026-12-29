package validation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestComponentNoteIssues(t *testing.T) {
	dir := t.TempDir()
	items, spells := filepath.Join(dir, "items"), filepath.Join(dir, "spells")
	os.MkdirAll(items, 0o755)
	os.MkdirAll(spells, 0o755)
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(spells, "bless.json"), `{"name": "Bless", "material_component": {"required": [{"component": "incense", "quantity": 1}]}}`)
	write(filepath.Join(spells, "bane.json"), `{"name": "Bane", "material_component": {"required": [{"component": "dust", "quantity": 1}]}}`)
	write(filepath.Join(items, "incense.json"), `{"id": "incense", "type": "Spell Component", "notes": ["Needed by: Bless."]}`)
	write(filepath.Join(items, "dust.json"), `{"id": "dust", "type": "Spell Component", "notes": ["No spell needs it yet."]}`)
	write(filepath.Join(items, "ash.json"), `{"id": "ash", "type": "Spell Component", "notes": ["Needed by: Bane."]}`)

	got := componentNoteIssues(items, spells)
	if len(got) != 2 {
		t.Fatalf("got %d issues, want 2 (dust is used, ash isn't): %v", len(got), got)
	}
}
