package mining

import (
	"testing"

	"pubkey-quest/cmd/server/game/rolls"
	"pubkey-quest/types"
)

func draws(r interface{ Float64() float64 }) [4]float64 {
	return [4]float64{r.Float64(), r.Float64(), r.Float64(), r.Float64()}
}

// A seeded roll is the same for the same character and roll, and differs for
// another character, another roll or another server secret.
func TestSeededRolls(t *testing.T) {
	a := draws(rolls.For("npub_a", "face", "poi:x/face", 5, 0))
	if draws(rolls.For("npub_a", "face", "poi:x/face", 5, 0)) != a {
		t.Fatal("the same roll came out different")
	}
	for name, other := range map[string][4]float64{
		"another character": draws(rolls.For("npub_b", "face", "poi:x/face", 5, 0)),
		"another day":       draws(rolls.For("npub_a", "face", "poi:x/face", 6, 0)),
		"the next face":     draws(rolls.For("npub_a", "face", "poi:x/face", 5, 1)),
	} {
		if other == a {
			t.Errorf("%s rolled the same", name)
		}
	}
	rolls.SetSecret([]byte("another server's secret"))
	other := draws(rolls.For("npub_a", "face", "poi:x/face", 5, 0))
	rolls.SetSecret(nil) // back to the test key
	if other == a {
		t.Error("another secret rolled the same")
	}
	if draws(rolls.For("npub_a", "face", "poi:x/face", 5, 0)) != a {
		t.Error("the test key didn't come back")
	}
}

// Next doesn't count a roll; Used does, and the count picks the next roll.
// Face counts the faces worked at the seam today.
func TestRollCounts(t *testing.T) {
	s := &types.SaveFile{InternalNpub: "npub_a", CurrentDay: 5}
	first := draws(rolls.Next(s, "geode"))
	if draws(rolls.Next(s, "geode")) != first {
		t.Fatal("Next counted a roll")
	}
	rolls.Used(s, "geode")
	if s.Lim().Rolled["geode"] != 1 || draws(rolls.Next(s, "geode")) == first {
		t.Fatalf("Used didn't move on: %v", s.Lim().Rolled)
	}

	face := draws(rolls.Face(s, "poi:x/face", "veins"))
	s.Lim().Seams = map[string]types.SeamDay{"poi:x/face": {Day: 4, Worked: 2}} // yesterday's
	if draws(rolls.Face(s, "poi:x/face", "veins")) != face {
		t.Error("yesterday's faces changed today's first")
	}
	s.Lim().Seams["poi:x/face"] = types.SeamDay{Day: 5, Worked: 1}
	if draws(rolls.Face(s, "poi:x/face", "veins")) == face {
		t.Error("the second face of the day was the first")
	}
}
