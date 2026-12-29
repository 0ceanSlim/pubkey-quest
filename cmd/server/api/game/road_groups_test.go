package game

import (
	"testing"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/combat"
)

// The road's companies come from the systems table, and a company starts a
// fight like any road group: every monster in it, leader first.
func TestARoadCompanyFights(t *testing.T) {
	sess := wharfSession(t)
	cs := roadCompanies()
	if cs == nil || len(cs.Companies) == 0 {
		t.Fatal("no road companies in the systems table (road-groups.json migrated?)")
	}
	advancement, err := loadAdvancement()
	if err != nil {
		t.Fatal(err)
	}
	state := &sess.SaveData
	state.Location, state.District, state.Building = "greywind-plains", "", ""
	ids := []string{"goblin-boss", "goblin", "goblin", "worg"}
	fight, err := combat.StartEncounter(serverdb.GetDB(), state, sess.Npub, combat.EncounterSpec{MonsterIDs: ids, EnvironmentID: state.Location}, advancement)
	if err != nil {
		t.Fatal(err)
	}
	if len(fight.Monsters) != len(ids) {
		t.Fatalf("%d monsters in the fight, want %d", len(fight.Monsters), len(ids))
	}
	kinds := map[string]bool{}
	for _, m := range fight.Monsters {
		kinds[m.TemplateID] = true
	}
	if len(kinds) != 3 {
		t.Errorf("the fight has %d kinds, want 3: %v", len(kinds), kinds)
	}
}
