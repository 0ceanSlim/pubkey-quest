package game

import (
	"log"
	"sync"

	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/encounter"
)

// Road fights can be companies, a leader and its followers
// (game-data/systems/road-groups.json, encounter/companies.go): the encounter
// package asks for them here.
func init() { encounter.CompanySource = roadCompanies }

var (
	roadGroupsOnce sync.Once
	roadGroups     *encounter.Companies
)

// roadCompanies is road-groups.json, read once from the systems table (nil
// before there's a database, or when it's missing).
func roadCompanies() *encounter.Companies {
	roadGroupsOnce.Do(func() {
		database := serverdb.GetDB()
		if database == nil {
			return
		}
		var props string
		if database.QueryRow("SELECT properties FROM systems WHERE id = 'road-groups'").Scan(&props) != nil {
			return
		}
		c, err := encounter.ParseCompanies([]byte(props))
		if err != nil {
			log.Printf("⚠️ road-groups.json: %v", err)
			return
		}
		roadGroups = c
	})
	return roadGroups
}
