package sfx_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/types"
)

func TestTagSplitRoundTrip(t *testing.T) {
	line := sfx.Tag("You hit the goblin for 5.", sfx.HitSlash, "", sfx.For(sfx.Hurt, "npub1"))
	text, cues := sfx.Split(line)
	if text != "You hit the goblin for 5." || !slices.Equal(cues, []string{"hit-slash", "hurt@npub1"}) {
		t.Fatalf("got %q %v", text, cues)
	}
	if sfx.Tag("plain") != "plain" || sfx.Clean("plain") != "plain" {
		t.Fatal("untagged lines must pass through")
	}
}

func TestStripFiltersMemberCues(t *testing.T) {
	lines := []string{"a", sfx.Tag("b", sfx.Miss, sfx.For(sfx.Hurt, "me"), sfx.For(sfx.Down, "you"))}
	out, cues := sfx.Strip(lines, "me")
	if strings.Contains(strings.Join(out, ""), "\x1e") {
		t.Fatal("a cue leaked into the text")
	}
	want := []sfx.LineCue{{Line: 1, ID: "miss"}, {Line: 1, ID: "hurt"}}
	if !slices.Equal(cues, want) {
		t.Fatalf("got %v, want %v", cues, want)
	}
	if lines[1] == out[1] {
		t.Fatal("Strip must not change its input")
	}
}

func TestCryFor(t *testing.T) {
	for _, c := range []struct {
		m    types.MonsterData
		want string
	}{
		{types.MonsterData{Type: "beast"}, "cry-beast"},
		{types.MonsterData{Type: "humanoid", Tags: []string{"Shapechanger"}}, "cry-beast"},
		{types.MonsterData{Type: "humanoid", Name: "Goblin", Size: "Small", Tags: []string{"Goblinoid"}}, "cry-humanoid.small"},
		{types.MonsterData{Type: "humanoid", Name: "Bugbear", Size: "Medium", Tags: []string{"Goblinoid"}}, "cry-humanoid.brute"},
		{types.MonsterData{Type: "humanoid", Name: "Drow Mage", Size: "Medium", Tags: []string{"Elf"}}, "cry-humanoid.caster"},
		{types.MonsterData{Type: "humanoid", Name: "Lizardfolk", Size: "Medium", Tags: []string{"Lizardfolk"}}, "cry-humanoid.beastfolk"},
		{types.MonsterData{Type: "humanoid", Name: "Bandit", Size: "Medium", Tags: []string{"Human"}}, "cry-humanoid.warrior"},
		{types.MonsterData{Type: "dragon"}, "cry-other.dragon"},
		{types.MonsterData{Type: "celestial"}, "cry-other"},
	} {
		if got := sfx.CryFor(&c.m); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.m.Type, c.m.Name, got, c.want)
		}
	}
}

// Every cue the server or client sends has a sound, and every take it names exists.
func TestCuesHaveSounds(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "www", "res", "sfx", "manifest.json"))
	if err != nil {
		t.Skip("no rendered sounds:", err)
	}
	var m struct {
		Sounds map[string]struct {
			Variants map[string]string `json:"variants"`
		} `json:"sounds"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, id := range append(slices.Clone(sfx.Server), sfx.Client...) {
		if _, ok := m.Sounds[id]; !ok {
			t.Errorf("cue %s has no sound", id)
		}
	}
	has := func(id, take string) bool {
		for v := range m.Sounds[id].Variants {
			if v == take || strings.HasPrefix(v, take+"-") {
				return true
			}
		}
		return false
	}
	for _, k := range sfx.OtherKinds {
		if !has(sfx.CryOther, k) {
			t.Errorf("cry-other has no %s take", k)
		}
	}
	for _, k := range sfx.HumanoidKinds {
		if !has(sfx.CryHumanoid, k) {
			t.Errorf("cry-humanoid has no %s takes", k)
		}
	}
	for _, k := range sfx.FightStartTakes {
		if !has(sfx.FightStart, k) {
			t.Errorf("fight-start has no %s take", k)
		}
	}
}
