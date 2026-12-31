package poi_test

import (
	"testing"

	"pubkey-quest/cmd/server/game/poi"
	"pubkey-quest/types"
)

// An offering that pays experience is had once until the place is fresh
// again, like a reward: a spent one takes no gold and gives no XP. One that
// couldn't be paid for isn't spent. A purchase that pays no XP stays
// repeatable.
func TestAnOfferingPaysOnceUntilFresh(t *testing.T) {
	offering := types.POIStep{Type: types.POIStepTransaction, Cost: &types.POICost{Gold: 5}, Reward: &types.POIReward{XP: 50}, Next: "out", FailureNext: "out"}
	spent := map[string]bool{}
	charged, paid, afford := 0, 0, false
	deps := poi.Deps{Ctx: fakeCtx{}, Rng: rng(),
		PayCost: func(_ *types.SaveFile, c *types.POICost) bool {
			if !afford {
				return false
			}
			charged += c.Gold
			return true
		},
		GrantReward: func(*types.SaveFile, *types.POIReward) { paid++ },
		Spent:       func(n string) bool { return spent[n] },
		Spend:       func(n string) { spent[n] = true },
	}
	poi.Resolve(offering, "altar", &types.SaveFile{}, deps)
	if spent["altar"] || paid != 0 {
		t.Fatalf("an offering that couldn't be paid: spent=%v paid=%d", spent["altar"], paid)
	}
	afford = true
	for range 3 {
		if res := poi.Resolve(offering, "altar", &types.SaveFile{}, deps); res.Next != "out" {
			t.Fatalf("the walk stopped at a spent offering: %+v", res)
		}
	}
	if paid != 1 || charged != 5 {
		t.Fatalf("three walks paid %d times and charged %d gold", paid, charged)
	}

	// A purchase (no XP) can be made every walk.
	buy := types.POIStep{Type: types.POIStepTransaction, Cost: &types.POICost{Gold: 2}, Reward: &types.POIReward{Items: []types.POIRewardItem{{ID: "torch", Quantity: 1}}}, Next: "out"}
	paid, charged = 0, 0
	for range 3 {
		poi.Resolve(buy, "stall", &types.SaveFile{}, deps)
	}
	if paid != 3 || charged != 6 || spent["stall"] {
		t.Fatalf("a purchase: paid %d, charged %d, spent %v", paid, charged, spent["stall"])
	}
}
