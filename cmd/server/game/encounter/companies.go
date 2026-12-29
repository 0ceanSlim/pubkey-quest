package encounter

import (
	"encoding/json"
	"math/rand"
)

// Mixed road fights (game-data/systems/road-groups.json): some fights are a
// company, a leader with weaker kinds that follow it (a goblin boss and his
// goblins and worgs, a wight and its zombies), instead of one kind. A company
// comes only from the road's own pool at that hour, priced the 5e way like any
// road fight (the whole group's XP times the multiplier for its size), inside
// the band BuildRoad rolled.

// Company is a leader and the kinds that follow it.
type Company struct {
	Leader    string   `json:"leader"`
	Followers []string `json:"followers"`
}

// Companies is road-groups.json: the companies, and how often a road fight a
// company fits comes mixed.
type Companies struct {
	Chance    float64   `json:"chance"`
	Companies []Company `json:"companies"`
}

// ParseCompanies reads road-groups.json.
func ParseCompanies(data []byte) (*Companies, error) {
	var c Companies
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// CompanySource gives the road's companies; nil (or a nil answer) means none,
// and every road fight is one kind. The server points it at the systems table.
var CompanySource func() *Companies

const (
	// maxFollowerKinds is how many kinds follow one leader in a fight.
	maxFollowerKinds = 2
)

// GroupCost is what a mixed group takes from the budget: its monsters' XP
// summed, times the multiplier for how many there are.
func GroupCost(group []Candidate, partySize int) float64 {
	xp := 0.0
	for _, c := range group {
		xp += XPForCR(c.CR)
	}
	return xp * Multiplier(len(group), partySize)
}

// roadCompany is BuildRoad's mixed fight: a company that fits the band, at the
// companies' chance. False when there are no companies, none fits, or the
// chance says one kind this time.
func roadCompany(candidates []Candidate, budget float64, partySize int, band Band, rng *rand.Rand, recent []string) ([]Candidate, bool) {
	if CompanySource == nil {
		return nil, false
	}
	cs := CompanySource()
	if cs == nil || len(cs.Companies) == 0 {
		return nil, false
	}
	g, ok := BuildCompany(candidates, cs.Companies, budget, partySize, band.Lo, band.Hi, rng, recent...)
	if !ok || rng.Float64() >= cs.Chance {
		return nil, false
	}
	return g, true
}

// BuildCompany builds a mixed fight costing between lo and hi times the budget:
// one leader, then followers of one or two kinds, up to maxPack in all, every
// monster from candidates (the road's pool at this hour) and every follower
// weaker than its leader. It skips leaders met recently when another company
// fits. The leader comes first.
func BuildCompany(candidates []Candidate, companies []Company, budget float64, partySize int, lo, hi float64, rng *rand.Rand, recent ...string) ([]Candidate, bool) {
	if partySize < 1 {
		partySize = 1
	}
	pool := make(map[string]Candidate, len(candidates))
	for _, c := range candidates {
		pool[c.ID] = c
	}
	type fit struct {
		leader Candidate
		groups [][]Candidate
	}
	var fits []fit
	for _, co := range companies {
		leader, ok := pool[co.Leader]
		if !ok {
			continue
		}
		var kinds []Candidate
		for _, id := range co.Followers {
			if f, ok := pool[id]; ok && f.CR < leader.CR {
				kinds = append(kinds, f)
			}
		}
		var groups [][]Candidate
		try := func(g []Candidate) {
			if cost := GroupCost(g, partySize); cost >= lo*budget && cost <= hi*budget {
				groups = append(groups, g)
			}
		}
		for i, a := range kinds {
			for n := 1; n < maxPack; n++ {
				try(company(leader, a, n, Candidate{}, 0))
			}
			if maxFollowerKinds < 2 {
				continue
			}
			for _, b := range kinds[i+1:] {
				for n := 1; n < maxPack; n++ {
					for m := 1; n+m < maxPack; m++ {
						try(company(leader, a, n, b, m))
					}
				}
			}
		}
		if len(groups) > 0 {
			fits = append(fits, fit{leader, groups})
		}
	}
	if len(fits) == 0 {
		return nil, false
	}
	if len(recent) > 0 && len(fits) > 1 {
		seen := map[string]bool{}
		for _, id := range recent {
			seen[id] = true
		}
		fresh := fits[:0:0]
		for _, f := range fits {
			if !seen[f.leader.ID] {
				fresh = append(fresh, f)
			}
		}
		if len(fresh) > 0 {
			fits = fresh
		}
	}
	f := fits[rng.Intn(len(fits))]
	return f.groups[rng.Intn(len(f.groups))], true
}

// company is a leader, n of a and m of b.
func company(leader, a Candidate, n int, b Candidate, m int) []Candidate {
	g := make([]Candidate, 0, 1+n+m)
	g = append(g, leader)
	for range n {
		g = append(g, a)
	}
	for range m {
		g = append(g, b)
	}
	return g
}
