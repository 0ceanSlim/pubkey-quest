package mining

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"pubkey-quest/cmd/server/game/gems"
	"pubkey-quest/types"
)

// What a mined gem is worth once cut, on average, at each seam with its own
// leaning (gems.json mining, the seams in the POI drafts). The deep faces were
// tuned down on 2026-12-29: a Flooded Mine deeps gem averaged about 636,000
// gold once cut, against mining-system.md §8's ~2,500 a face plus rare gems.

// gameData finds game-data/ from the test's folder.
func gameData(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for range 5 {
		if _, err := os.Stat(filepath.Join(dir, "game-data")); err == nil {
			return filepath.Join(dir, "game-data")
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("game-data not found")
	return ""
}

type seamFace struct {
	tier    int
	leaning map[string]int
}

// seams reads every mine node in the POI drafts: "<poi>/<node>" → its face.
func seams(t *testing.T, root string) map[string]seamFace {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(root, "locations", "poi-draft", "*.json"))
	out := map[string]seamFace{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var poi struct {
			ID    string `json:"id"`
			Nodes map[string]struct {
				Seam *types.Seam `json:"seam"`
			} `json:"nodes"`
		}
		if json.Unmarshal(raw, &poi) != nil {
			continue
		}
		for node, n := range poi.Nodes {
			if n.Seam == nil {
				continue
			}
			face := seamFace{tier: n.Seam.Tier}
			if n.Seam.Gems != nil {
				face.leaning = n.Seam.Gems.Types
			}
			out[poi.ID+"/"+node] = face
		}
	}
	return out
}

// average is a face gem's average value once cut, and its chance of being huge.
func average(c *types.GemsConfig, tier int, leaning map[string]int) (gold, huge float64) {
	tw := gems.TypeWeights(c, gems.At(c.Mining.TypeTilt, float64(tier)), leaning)
	sw := gems.SizeWeights(c, gems.At(c.Mining.SizeTilt, float64(tier)), -1)
	tTotal, sTotal, qTotal := 0.0, 0.0, 0.0
	for _, w := range tw {
		tTotal += w
	}
	for _, w := range sw {
		sTotal += w
	}
	for _, q := range c.Qualities {
		qTotal += q.DropRate
	}
	for typ, w := range tw {
		for i, s := range c.Sizes {
			for _, q := range c.Qualities {
				p := w / tTotal * sw[i] / sTotal * q.DropRate / qTotal
				gold += p * float64(gems.Value(c, gems.Gem{Type: typ, Size: s.ID, Quality: q.ID}))
			}
		}
	}
	return gold, sw[len(sw)-1] / sTotal
}

func TestDeepFaceGemValues(t *testing.T) {
	root := gameData(t)
	c, err := gems.LoadFile(filepath.Join(root, "systems", "gems.json"))
	if err != nil {
		t.Fatal(err)
	}
	all := seams(t, root)
	avg := map[string]float64{}
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		f := all[id]
		gold, huge := average(c, f.tier, f.leaning)
		avg[id] = gold
		t.Logf("tier %d %-32s %8.0f gold a gem cut, huge %.4f%%", f.tier, id, gold, huge*100)
		if f.tier >= 3 && huge > 0.0001 {
			t.Errorf("%s: %.4f%% of its gems are huge; deep faces should give one in ten thousand at most", id, huge*100)
		}
	}

	// The two the 2026-12-29 retune aimed at: ~13,500 and ~4,000.
	within := func(id string, lo, hi float64) {
		if g, ok := avg[id]; !ok {
			t.Errorf("no seam %s", id)
		} else if g < lo || g > hi {
			t.Errorf("%s: a gem averages %.0f gold cut, want %.0f–%.0f", id, g, lo, hi)
		}
	}
	within("flooded-mine/deeps-face", 11000, 16000)
	within("flooded-mine/galleries-face", 3500, 6000)

	// Deeper is richer, mine by mine.
	for _, chain := range [][]string{
		{"flooded-mine/adit-face", "flooded-mine/galleries-face", "flooded-mine/deeps-face"},
		{"glass-pits/face", "glass-pits/depths-face"},
		{"rimehollow-delve/face", "rimehollow-delve/depths-face"},
	} {
		for i := 1; i < len(chain); i++ {
			if avg[chain[i]] <= avg[chain[i-1]] {
				t.Errorf("%s (%.0f) should beat %s (%.0f)", chain[i], avg[chain[i]], chain[i-1], avg[chain[i-1]])
			}
		}
	}
	// And by tier: every tier 4 face beats every tier 3 face's average, and
	// tier 3's best beats tier 2's best.
	best := map[int]float64{}
	worst := map[int]float64{1: 1e18, 2: 1e18, 3: 1e18, 4: 1e18}
	for id, f := range all {
		best[f.tier] = max(best[f.tier], avg[id])
		worst[f.tier] = min(worst[f.tier], avg[id])
	}
	if worst[4] <= best[3] {
		t.Errorf("tier 4's poorest face (%.0f) should beat tier 3's best (%.0f)", worst[4], best[3])
	}
	if best[3] <= best[2] {
		t.Errorf("tier 3's best face (%.0f) should beat tier 2's best (%.0f)", best[3], best[2])
	}
}
