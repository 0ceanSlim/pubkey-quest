package game

import (
	"testing"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/tests/helpers"
	"pubkey-quest/types"
)

// The Rat King is quest-only, but once The Rats of Goldenhaven is done the
// breach in the Salty Anchor's cellar opens again: a rematch at most every
// three days.
func TestTheRatKingRematchAfterTheQuest(t *testing.T) {
	helpers.SetupTestEnvironment(t)
	if err := serverdb.InitDatabase(); err != nil {
		t.Fatal(err)
	}
	cellar := func() *types.SaveFile {
		return &types.SaveFile{Location: "goldenhaven", District: "east", Building: "sailors_tavern", Room: "cellar",
			CurrentDay: 10, TimeOfDay: 600}
	}
	rematch := func(s *types.SaveFile) *openSite {
		for _, o := range sitesHere(s) {
			if o.questID == "rats-of-goldenhaven" && o.revisit {
				return &o
			}
		}
		return nil
	}

	if rematch(cellar()) != nil {
		t.Fatal("the rematch is open before the quest is done")
	}
	done := cellar()
	done.QuestsCompleted = []string{"rats-of-goldenhaven"}
	o := rematch(done)
	if o == nil {
		t.Fatal("no rematch in the cellar after the quest")
	}
	if fight := o.site.Nodes[o.site.Nodes[o.site.Revisit.StartNode].Next]; fight.MonsterID != "rat-king-boss" {
		t.Errorf("the rematch leads to %q, want the Rat King", fight.MonsterID)
	}
	elsewhere := *done
	elsewhere.Room = "common_room"
	if rematch(&elsewhere) != nil {
		t.Error("the rematch shows outside the cellar")
	}

	// Going in starts the cooldown: closed for three days, open after.
	done.Lim().Encounters = map[string]int{revisitKey("rats-of-goldenhaven", "goldenhaven-sewers"): done.CurrentDay*1440 + done.TimeOfDay}
	done.CurrentDay += 2
	if rematch(done) != nil {
		t.Error("the rematch reopened after two days")
	}
	done.CurrentDay++
	if rematch(done) == nil {
		t.Error("the rematch is still closed after three days")
	}

	// And he never comes on a road.
	for _, biome := range []string{"urban", "dungeon"} {
		refs, err := serverdb.GetMonstersByBiome(biome)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range refs {
			if r.ID == "rat-king-boss" {
				t.Errorf("the Rat King is in the %s road pool", biome)
			}
		}
	}
}
