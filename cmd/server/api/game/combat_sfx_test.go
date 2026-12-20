package game

import (
	"encoding/json"
	"strings"
	"testing"

	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/types"
)

// No sound tag ever reaches a client: buildStateResponse strips them and
// hands the viewer their cues beside the log.
func TestCombatStateStripsSoundTags(t *testing.T) {
	cs := &types.CombatSession{
		Phase:      "loot",
		GridWidth:  5,
		GridHeight: 5,
		Party:      []types.PartyCombatant{{ID: "me", Name: "Me"}},
		Log: []string{
			"⚔️  Combat begins!",
			sfx.Tag("  You deal 5 slashing damage (1d8).", sfx.HitSlash),
			sfx.Tag("  Goblin deals 3 piercing damage (1d6).", sfx.HitPierce, sfx.For(sfx.Hurt, "me"), sfx.For(sfx.Hurt, "someone-else")),
		},
	}
	resp := buildStateResponse(cs, nil, cs.Log[1:])
	b, _ := json.Marshal(resp)
	if strings.Contains(string(b), `\u001e`) || strings.Contains(string(b), "\x1e") {
		t.Fatal("a sound tag leaked into the combat state")
	}
	want := []sfx.LineCue{{Line: 0, ID: "hit-slash"}, {Line: 1, ID: "hit-pierce"}, {Line: 1, ID: "hurt"}}
	if len(resp.SFX) != len(want) {
		t.Fatalf("cues %v, want %v", resp.SFX, want)
	}
	for i := range want {
		if resp.SFX[i] != want[i] {
			t.Fatalf("cues %v, want %v", resp.SFX, want)
		}
	}
	if resp.LogSFX != nil {
		t.Error("log_sfx is for party fights only")
	}
}
