package combat_test

// Real heroes for the road-fight sim (PQ_ENC_HERO=real): the balance sim's
// heroes are new characters at every level (starting gear, weapon attacks
// only). A real hero of a level has bought the gear that level affords, carries
// potions, wears enchanted rings from level 11, uses its class abilities (rage,
// Second Wind) and, if it casts, knows, prepares and casts its spells with full
// mana and its components in the pouch.
//
// Gear by level (no magic items yet):
//
//	1–4   starting gear, re-equipped sensibly (greataxe, staff, short sword + dagger)
//	5–10  splint (fighter), half plate (cleric, ranger, barbarian), studded leather (rogue)
//	11+   plate (fighter), greatsword (barbarian), warhammer (cleric), and two
//	      enchanted large rings (ruby + obsidian; casters sapphire + ruby)
//
// Potions: 2 healing (1–4), 2 healing + 1 greater (5–10), 2 greater + 1
// superior (11+); casters a mana draught of the tier too. Drunk under a third
// of HP. Spells: the class's starting list, a wizard's picks spent on the
// strongest damage spells it can learn, every slot prepared (damage first,
// then healing), and the policy casts the best damage it can afford, heals
// itself under 45% HP (cleric), and spends a bonus action on a bonus spell.

import (
	"database/sql"
	"encoding/json"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	gamedata "pubkey-quest/cmd/server/api/data"
	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/combat"
	"pubkey-quest/cmd/server/game/effects"
	"pubkey-quest/cmd/server/game/spellbook"
	"pubkey-quest/types"
)

// heroGear is a real hero's gear by class and tier (0: 1–4, 1: 5–10, 2: 11+).
var heroGear = map[string][3]map[string]simItem{
	"Fighter": {
		{"chest": {"chainmail-hauberk", 1}, "legs": {"chainmail-chausses", 1}, "mainhand": {"longsword", 1}, "offhand": {"shield", 1}},
		{"chest": {"splint-cuirass", 1}, "legs": {"splint-greaves", 1}, "mainhand": {"longsword", 1}, "offhand": {"shield", 1}},
		{"chest": {"plate-cuirass", 1}, "legs": {"plate-greaves", 1}, "mainhand": {"longsword", 1}, "offhand": {"shield", 1}},
	},
	"Rogue": {
		{"chest": {"leather-vest", 1}, "legs": {"leather-leggings", 1}, "mainhand": {"shortsword", 1}, "offhand": {"dagger", 1}},
		{"chest": {"studded-leather-vest", 1}, "legs": {"studded-leather-leggings", 1}, "mainhand": {"shortsword", 1}, "offhand": {"dagger", 1}},
		{"chest": {"studded-leather-vest", 1}, "legs": {"studded-leather-leggings", 1}, "mainhand": {"shortsword", 1}, "offhand": {"dagger", 1}},
	},
	"Wizard": {
		{"mainhand": {"quarterstaff", 1}},
		{"mainhand": {"quarterstaff", 1}},
		{"mainhand": {"quarterstaff", 1}},
	},
	"Cleric": {
		{"chest": {"scalemail-cuirass", 1}, "legs": {"scalemail-greaves", 1}, "mainhand": {"mace", 1}, "offhand": {"shield", 1}},
		{"chest": {"halfplate-cuirass", 1}, "legs": {"halfplate-greaves", 1}, "mainhand": {"mace", 1}, "offhand": {"shield", 1}},
		{"chest": {"halfplate-cuirass", 1}, "legs": {"halfplate-greaves", 1}, "mainhand": {"warhammer", 1}, "offhand": {"shield", 1}},
	},
	"Ranger": {
		{"chest": {"scalemail-cuirass", 1}, "legs": {"scalemail-greaves", 1}, "mainhand": {"longbow", 1}, "ammo": {"arrows", 60}},
		{"chest": {"halfplate-cuirass", 1}, "legs": {"halfplate-greaves", 1}, "mainhand": {"longbow", 1}, "ammo": {"arrows", 60}},
		{"chest": {"halfplate-cuirass", 1}, "legs": {"halfplate-greaves", 1}, "mainhand": {"longbow", 1}, "ammo": {"arrows", 60}},
	},
	"Barbarian": {
		{"mainhand": {"greataxe", 1}},
		{"chest": {"halfplate-cuirass", 1}, "legs": {"halfplate-greaves", 1}, "mainhand": {"greataxe", 1}},
		{"chest": {"halfplate-cuirass", 1}, "legs": {"halfplate-greaves", 1}, "mainhand": {"greatsword", 1}},
	},
}

var heroPotions = [3][]simItem{
	{{"healing", 2}},
	{{"healing", 2}, {"greater-healing", 1}},
	{{"greater-healing", 2}, {"superior-healing", 1}},
}

var heroMana = [3]string{"mana-draught", "mana-draught", "greater-mana-draught"}

func heroTier(level int) int {
	switch {
	case level >= 11:
		return 2
	case level >= 5:
		return 1
	}
	return 0
}

func isCaster(class string) bool { return class == "Wizard" || class == "Cleric" }

// realSimSave is newSimSave's hero, equipped and prepared for its level.
func realSimSave(rng *rand.Rand, b simBuild, level int, sc simScenario, opp simOpponent, adv []types.AdvancementEntry) *types.SaveFile {
	save := newSimSave(rng, b, level, sc, opp, adv)
	tier := heroTier(level)
	gear := save.Inventory["gear_slots"].(map[string]interface{})
	for slot := range gear {
		gear[slot] = map[string]interface{}{"item": nil, "quantity": 0}
	}
	for slot, it := range heroGear[b.Class][tier] {
		gear[slot] = map[string]interface{}{"item": it.ID, "quantity": it.Qty}
	}
	if tier == 2 {
		r1, r2 := "ring-ruby-large-fine-enchanted", "ring-obsidian-large-fine-enchanted"
		if isCaster(b.Class) {
			r1, r2 = "ring-sapphire-large-fine-enchanted", "ring-ruby-large-fine-enchanted"
		}
		gear["ring1"] = map[string]interface{}{"item": r1, "quantity": 1}
		gear["ring2"] = map[string]interface{}{"item": r2, "quantity": 1}
	}
	general := []interface{}{}
	for _, p := range heroPotions[tier] {
		general = append(general, map[string]interface{}{"item": p.ID, "quantity": p.Qty})
	}
	if isCaster(b.Class) {
		general = append(general, map[string]interface{}{"item": heroMana[tier], "quantity": 1})
		general = append(general, prepareSpells(save, level)...)
	}
	save.Inventory["general_slots"] = general
	save.MaxMana = character.DeriveMaxMana(save.Class, level, save.Stats)
	save.Mana = save.MaxMana
	effects.SyncWorn(save)
	return save
}

// heroSpell is what the policy needs to know about a spell.
type heroSpell struct {
	ID, Shape  string
	Level      int
	Mana       int
	Avg        float64 // average damage (or healing)
	Heal       bool
	Bonus      bool
	Area       bool
	Range      int
	Components map[string]int
}

var heroSpells sync.Map // id → *heroSpell (nil: no use in a fight)

func loadHeroSpell(database *sql.DB, id string) *heroSpell {
	if v, ok := heroSpells.Load(id); ok {
		return v.(*heroSpell)
	}
	sp, err := gamedata.LoadSpellByID(database, id)
	var hs *heroSpell
	if err == nil {
		s := func(k string) string { v, _ := sp[k].(string); return v }
		h := &heroSpell{ID: id, Level: intOf(sp["level"]), Mana: intOf(sp["mana_cost"]), Range: intOf(sp["range"]),
			Bonus: s("action_cost") == "bonus_action", Components: map[string]int{}}
		_, h.Area = sp["aoe"].(map[string]interface{})
		switch {
		case s("damage") != "" && s("action_cost") != "reaction":
			h.Avg = avgDice(s("damage"))
		case s("heal") != "":
			h.Avg, h.Heal = avgDice(s("heal")), true
		}
		if mc, ok := sp["material_component"].(map[string]interface{}); ok {
			req, _ := mc["required"].([]interface{})
			for _, r := range req {
				if rm, ok := r.(map[string]interface{}); ok {
					if c, _ := rm["component"].(string); c != "" {
						h.Components[c] += max(intOf(rm["quantity"]), 1)
					}
				}
			}
		}
		if h.Avg > 0 {
			hs = h
		}
	}
	heroSpells.Store(id, hs)
	return hs
}

// avgDice is the average of "NdS", "NdS+M", "NdS + M".
func avgDice(expr string) float64 {
	expr = strings.ReplaceAll(expr, " ", "")
	total := 0.0
	for _, term := range strings.FieldsFunc(strings.ReplaceAll(expr, "-", "+-"), func(r rune) bool { return r == '+' }) {
		if n, sides, ok := strings.Cut(term, "d"); ok {
			cnt, _ := strconv.Atoi(n)
			if n == "" {
				cnt = 1
			}
			sd, _ := strconv.Atoi(sides)
			total += float64(cnt) * float64(sd+1) / 2
		} else if v, err := strconv.Atoi(term); err == nil {
			total += float64(v)
		}
	}
	return total
}

// prepareSpells gives a caster its known spells (the starting list, a wizard's
// picks on the strongest damage spells), fills every slot it has, and returns
// pouch slots with 40 of each component its prepared spells use.
func prepareSpells(save *types.SaveFile, level int) []interface{} {
	database := db.GetDB()
	var raw string
	if database.QueryRow("SELECT data FROM starting_spells WHERE id = 'starting-spells'").Scan(&raw) == nil {
		var all map[string]map[string][]string
		if json.Unmarshal([]byte(raw), &all) == nil {
			cs := all[strings.ToLower(save.Class)]
			save.KnownSpells = append([]string{}, cs["cantrips"]...)
			for l := 1; l <= 9; l++ {
				save.KnownSpells = append(save.KnownSpells, cs["level"+strconv.Itoa(l)]...)
			}
		}
	}
	for spellbook.Picks(save) > 0 {
		opts := spellbook.PickOptions(save)
		sort.SliceStable(opts, func(i, j int) bool { return heroScore(database, opts[i]) > heroScore(database, opts[j]) })
		if len(opts) == 0 || spellbook.Learn(save, opts[0]) != nil {
			break
		}
	}
	spellbook.SyncSlots(save)

	byLevel := map[int][]*heroSpell{}
	for _, id := range spellbook.Known(save) {
		if hs := loadHeroSpell(database, id); hs != nil {
			byLevel[hs.Level] = append(byLevel[hs.Level], hs)
		}
	}
	comps := map[string]int{}
	for slotType, v := range save.SpellSlots {
		list, _ := v.([]interface{})
		lvl := 0
		if slotType != "cantrips" {
			lvl, _ = strconv.Atoi(strings.TrimPrefix(slotType, "level_"))
		}
		cands := append([]*heroSpell{}, byLevel[lvl]...)
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].Heal != cands[j].Heal {
				return !cands[i].Heal // damage first
			}
			return cands[i].Avg > cands[j].Avg
		})
		for i := range list {
			if i >= len(cands) {
				break
			}
			list[i] = map[string]interface{}{"slot": float64(i), "spell": cands[i].ID, "quantity": float64(1)}
			for c, n := range cands[i].Components {
				comps[c] += n
			}
		}
	}
	var pouch []interface{}
	for c := range comps {
		pouch = append(pouch, map[string]interface{}{"item": c, "quantity": 40})
	}
	return pouch
}

func heroScore(database *sql.DB, id string) float64 {
	if hs := loadHeroSpell(database, id); hs != nil && !hs.Heal {
		return hs.Avg
	}
	return 0
}

// preparedSpells are the caster's prepared spells with a use in a fight.
func preparedSpells(save *types.SaveFile) []*heroSpell {
	database := db.GetDB()
	var out []*heroSpell
	for _, v := range save.SpellSlots {
		list, _ := v.([]interface{})
		for _, e := range list {
			m, _ := e.(map[string]interface{})
			if id, _ := m["spell"].(string); id != "" {
				if hs := loadHeroSpell(database, id); hs != nil {
					out = append(out, hs)
				}
			}
		}
	}
	return out
}

// realTurn plays a real hero's turn: abilities, a potion or a heal when low,
// the best spell it can afford, else playerTurn's weapon attack.
func realTurn(cs *types.CombatSession, save *types.SaveFile, w simWeapon, adv []types.AdvancementEntry) []string {
	database := db.GetDB()
	var log []string
	add := func(l []string, err error) bool {
		if err == nil {
			log = append(log, l...)
		}
		return err == nil
	}
	me := combat.CurrentMember(cs)
	if me == nil {
		return playerTurn(cs, save, w, adv)
	}
	hp := func() float64 { return float64(me.CombatState.CurrentHP) / float64(max(me.CombatState.MaxHP, 1)) }

	switch save.Class {
	case "Barbarian":
		add(combat.ProcessPlayerAbility(database, cs, save, "enter-rage", "", adv))
	case "Fighter":
		if hp() < 0.5 {
			add(combat.ProcessPlayerAbility(database, cs, save, "second-wind", "", adv))
		}
	}
	if hp() < 0.34 {
		for _, p := range []string{"superior-healing", "greater-healing", "healing"} {
			if add(combat.ProcessPlayerUseItem(database, cs, save, p, "")) {
				break
			}
		}
	}
	if cs.Phase != "active" || !isCaster(save.Class) {
		return append(log, playerTurn(cs, save, w, adv)...)
	}

	spells := preparedSpells(save)
	if save.Mana < save.MaxMana/4 && !me.CombatState.BonusActionUsed {
		for _, p := range []string{"greater-mana-draught", "mana-draught"} {
			if add(combat.ProcessPlayerUseItem(database, cs, save, p, "")) {
				break
			}
		}
	}
	// Heal yourself when low (an action spell, or a bonus one).
	if hp() < 0.45 {
		heals := []*heroSpell{}
		for _, s := range spells {
			if s.Heal && s.Mana <= save.Mana {
				heals = append(heals, s)
			}
		}
		sort.Slice(heals, func(i, j int) bool { return heals[i].Avg > heals[j].Avg })
		for _, s := range heals {
			if add(combat.ProcessPlayerCast(database, cs, save, s.ID, me.ID, adv)) {
				break
			}
		}
	}
	// A bonus-action damage spell (Spiritual Weapon).
	for _, s := range spells {
		if s.Bonus && !s.Heal && s.Mana <= save.Mana && !me.CombatState.BonusActionUsed && cs.Phase == "active" {
			if t := nearestActive(cs); t != nil {
				add(combat.ProcessPlayerCast(database, cs, save, s.ID, t.InstanceID, adv))
			}
		}
	}
	// The best damage spell it can afford; closer if it's out of reach.
	if !me.CombatState.ActionUsed && cs.Phase == "active" {
		foes := 0
		for i := range cs.Monsters {
			if cs.Monsters[i].Active() {
				foes++
			}
		}
		atk := []*heroSpell{}
		for _, s := range spells {
			if !s.Heal && !s.Bonus && s.Mana <= save.Mana {
				atk = append(atk, s)
			}
		}
		val := func(s *heroSpell) float64 {
			if s.Area && foes > 1 {
				return s.Avg * (1 + float64(foes-1)/2)
			}
			return s.Avg
		}
		sort.Slice(atk, func(i, j int) bool { return val(atk[i]) > val(atk[j]) })
		for _, s := range atk {
			t := nearestActive(cs)
			if t == nil {
				break
			}
			if add(combat.ProcessPlayerCast(database, cs, save, s.ID, t.InstanceID, adv)) {
				break
			}
			if s.Range > 0 && cheb(combat.PlayerPos(cs), t.Pos) > s.Range && me.CombatState.MovementSpent < me.CombatState.MovementBudget {
				moveToward(cs, save, t, simWeapon{ranged: true, normalRange: s.Range, longRange: s.Range}, &log)
				if add(combat.ProcessPlayerCast(database, cs, save, s.ID, t.InstanceID, adv)) {
					break
				}
			}
		}
	}
	if me.CombatState.ActionUsed {
		if cs.Phase == "active" {
			add(combat.ProcessEndTurn(database, cs, save))
		}
		return log
	}
	return append(log, playerTurn(cs, save, w, adv)...)
}

// The sims make their heroes and play their turns through these: the balance
// sim's new characters by default, real heroes with PQ_ENC_HERO=real.
var (
	simSave = newSimSave
	simTurn = playerTurn
)

// TestRealHeroesAreReady checks the sim's real heroes: casters have damage
// spells prepared, mana and their components; level 11+ heroes wear their
// rings' effects; and a level-16 wizard casts in a fight.
func TestRealHeroesAreReady(t *testing.T) {
	combatSetup(t)
	adv, err := character.LoadAdvancement(db.GetDB())
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1))
	for _, b := range simBuilds {
		for _, lvl := range []int{3, 8, 16} {
			s := realSimSave(rng, b, lvl, simScenarios[2], simOpponent{Location: "greywind-plains"}, adv)
			if isCaster(b.Class) {
				dmg := 0
				for _, sp := range preparedSpells(s) {
					if !sp.Heal {
						dmg++
					}
				}
				if lvl == 16 && testing.Verbose() {
					var ids []string
					for _, sp := range preparedSpells(s) {
						ids = append(ids, sp.ID)
					}
					sort.Strings(ids)
					t.Logf("%s L16: AC gear %v, mana %d, prepared %v", b.Label, heroGear[b.Class][2], s.MaxMana, ids)
				}
				if dmg == 0 || s.Mana <= 0 {
					t.Errorf("%s L%d: %d damage spells prepared, %d mana", b.Label, lvl, dmg, s.Mana)
				}
			}
			if lvl >= 11 && len(s.ActiveEffects) < 2 {
				t.Errorf("%s L%d: rings give %d worn effects", b.Label, lvl, len(s.ActiveEffects))
			}
		}
	}

	wiz := simBuilds[2]
	save := realSimSave(rng, wiz, 16, simScenarios[2], simOpponent{Location: "greywind-plains"}, adv)
	cs, err := combat.StartEncounter(db.GetDB(), save, "npub_hero_sim", combat.EncounterSpec{MonsterIDs: []string{"ogre", "ogre"}, EnvironmentID: "greywind-plains"}, adv)
	if err != nil {
		t.Fatal(err)
	}
	defer combat.ForgetFight(cs)
	manaBefore, cast := save.Mana, false
	for steps := 0; steps < 40 && cs.Phase == "active"; steps++ {
		if combat.CurrentMember(cs) == nil {
			break
		}
		realTurn(cs, save, loadSimWeapon(t, save), adv)
		if save.Mana < manaBefore {
			cast = true
			break
		}
	}
	if !cast {
		t.Errorf("a level-16 wizard never cast (mana %d of %d)", save.Mana, save.MaxMana)
	}
}
