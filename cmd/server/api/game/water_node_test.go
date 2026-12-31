package game

import (
	"testing"

	"pubkey-quest/cmd/server/game/poi"
	"pubkey-quest/types"
)

// A POI node with "water": true (an oasis, a well) lets you fill your
// waterskins while you stand at it, and only there.
func TestWaterNode(t *testing.T) {
	walk := &poi.Session{Nodes: map[string]types.POIStep{
		"oasis": {Type: types.POIStepNarrative, Water: true},
		"dunes": {Type: types.POIStepNarrative},
	}}
	for node, want := range map[string]bool{"oasis": true, "oasis#2": true, "dunes": false, "nowhere": false} {
		walk.CurrentNode = node
		if got := atWaterNode(walk); got != want {
			t.Errorf("at %q: water %v, want %v", node, got, want)
		}
	}
	if atWaterNode(nil) {
		t.Error("no POI walk, no water node")
	}
}
