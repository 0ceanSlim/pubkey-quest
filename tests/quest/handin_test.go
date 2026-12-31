package quest_test

import (
	"testing"

	"pubkey-quest/cmd/server/game/events"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/quest"
	"pubkey-quest/types"
)

// A stage that hands items in finishes only when they're really carried:
// a count left over from earlier isn't enough, and nothing is paid for it.
func TestAHandInNeedsTheItemsCarried(t *testing.T) {
	qs := map[string]*types.QuestData{
		"supply-run": {
			ID: "supply-run", Name: "Supply Run", Category: types.QuestSide,
			Stages: []types.QuestStage{{
				ID: "s1",
				Objectives: []types.QuestObjective{
					{Type: types.ObjectiveFetch, Target: "item-x", Count: 2, Consume: true, Description: "Bring 2"},
					{Type: types.ObjectiveSlay, Target: "wolf", Count: 1, Description: "Slay a wolf"},
				},
				Rewards: &types.POIReward{XP: 40},
			}},
		},
	}
	save := newSave()
	carry(save, "item-x", 2)
	var r events.Recorder
	r.Subscribe(quest.Consumer(lookupFrom(qs), nil))
	if err := quest.Accept(*qs["supply-run"], save, fakeCtx{}); err != nil {
		t.Fatal(err)
	}
	r.Record(save, events.ItemAcquired, "item-x", 2) // counted: 2 of 2
	// One goes some way that doesn't touch the count.
	gameutil.ConsumeItem(save, "item-x", 1)

	r.Record(save, events.MonsterKilled, "wolf", 1)
	if quest.IsCompleted(save, "supply-run") || save.Experience != 0 {
		t.Fatalf("finished with 1 of 2 carried (XP %d)", save.Experience)
	}
	if n := gameutil.CountItem(save, "item-x"); n != 1 {
		t.Fatalf("an unfinished hand-in took items: %d left", n)
	}

	carry(save, "item-x", 1)
	r.Record(save, events.ItemAcquired, "item-x", 1)
	if !quest.IsCompleted(save, "supply-run") || save.Experience != 40 {
		t.Fatalf("with both carried: completed=%v XP=%d", quest.IsCompleted(save, "supply-run"), save.Experience)
	}
	if n := gameutil.CountItem(save, "item-x"); n != 0 {
		t.Fatalf("the hand-in left %d behind", n)
	}
}
