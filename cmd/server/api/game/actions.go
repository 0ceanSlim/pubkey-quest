package game

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"pubkey-quest/cmd/server/api/data"
	serverdb "pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/combat"
	"pubkey-quest/cmd/server/game/effects"
	"pubkey-quest/cmd/server/game/encounter"
	"pubkey-quest/cmd/server/game/events"
	"pubkey-quest/cmd/server/game/gametime"
	"pubkey-quest/cmd/server/game/gameutil"
	"pubkey-quest/cmd/server/game/inventory"
	"pubkey-quest/cmd/server/game/movement"
	"pubkey-quest/cmd/server/game/npc"
	"pubkey-quest/cmd/server/game/quest"
	"pubkey-quest/cmd/server/game/requirement"
	"pubkey-quest/cmd/server/game/skillcheck"
	"pubkey-quest/cmd/server/game/spellbook"
	"pubkey-quest/cmd/server/game/spells"
	"pubkey-quest/cmd/server/game/status"
	"pubkey-quest/cmd/server/game/travel"
	"pubkey-quest/cmd/server/game/vault"
	"pubkey-quest/cmd/server/presence"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/cmd/server/social"
	"pubkey-quest/cmd/server/utils"
	"pubkey-quest/cmd/server/world"
	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/types"
)

// Type aliases for backward compatibility
type GameAction = types.GameAction
type GameActionResponse = types.GameActionResponse
type EffectMessage = types.EffectMessage
type SaveFile = types.SaveFile
type GameSession = session.GameSession

// GameActionRequest represents a game action request
// swagger:model GameActionRequest
type GameActionRequest struct {
	Npub   string     `json:"npub" example:"npub1..."`
	SaveID string     `json:"save_id" example:"save_1234567890"`
	Action GameAction `json:"action"`
}

// GameActionHandler godoc
// @Summary      Execute game action
// @Description  Process a game action (move, use_item, equip, cast_spell, rest, etc.)
// @Tags         Game
// @Accept       json
// @Produce      json
// @Param        request  body      GameActionRequest  true  "Action request"
// @Success      200      {object}  types.GameActionResponse
// @Failure      400      {string}  string  "Invalid request"
// @Failure      404      {string}  string  "Session not found"
// @Failure      405      {string}  string  "Method not allowed"
// @Router       /game/action [post]
func GameActionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var request struct {
		Npub   string     `json:"npub"`
		SaveID string     `json:"save_id"`
		Action GameAction `json:"action"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		log.Printf("❌ Failed to decode action request: %v", err)
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if request.Npub == "" || request.SaveID == "" {
		http.Error(w, "Missing npub or save_id", http.StatusBadRequest)
		return
	}

	sessionMgr := session.GetSessionManager()

	// Get session from memory
	session, err := sessionMgr.GetSession(request.Npub, request.SaveID)
	if err != nil {
		// Try to load it if not in memory
		session, err = sessionMgr.LoadSession(request.Npub, request.SaveID)
		if err != nil {
			log.Printf("❌ Session not found: %v", err)
			http.Error(w, "Session not found", http.StatusNotFound)
			return
		}
	}

	// One request at a time per session (session.SerializeRequests); a party
	// leader's moves reach this session as queued syncs, applied first.
	partySynced := applyPartySyncs(session)

	// Followers go where the leader goes, on the leader's clock.
	isFollower := social.IsFollower(session.Npub)
	if isFollower && followerBlockedActions[request.Action.Type] {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(GameActionResponse{Success: false, Message: "Your party leader is leading the way."})
		return
	}
	if isFollower && request.Action.Type == "update_time" {
		if request.Action.Params == nil {
			request.Action.Params = map[string]any{}
		}
		followerClock(session, request.Action.Params)
	}

	// A leader can only bed the party down if everyone has a bed.
	isLeader := social.IsLeader(session.Npub)
	sleepKind := ""
	if isLeader && request.Action.Type == "sleep" {
		kind, bedErr := partyBedCheck(session)
		if bedErr != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(GameActionResponse{Success: false, Message: bedErr.Error(), Color: "yellow"})
			return
		}
		sleepKind = kind
	}
	before := placeOf(session)
	discoveredBefore := len(session.SaveData.LocationsDiscovered)
	questsBefore := markQuests(&session.SaveData)

	// Track last action time for player actions (not tick-type actions)
	if request.Action.Type != "update_time" {
		session.LastActionTime = time.Now().Unix()
		session.LastActionGameTime = session.SaveData.CurrentDay*1440 + session.SaveData.TimeOfDay
	}

	// Process the action based on type
	response, err := processGameAction(session, request.Action)
	if err != nil {
		log.Printf("❌ Action failed: %v", err)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(GameActionResponse{
			Success: false,
			Error:   err.Error(),
			Message: fmt.Sprintf("Failed to process action: %v", err),
		})
		return
	}

	// Update encumbrance effects if this action modified inventory
	updateEncumbranceIfNeeded(&session.SaveData, request.Action.Type, response)

	// A leader's move carries the party; everyone's presence follows.
	if isLeader && response.Success {
		switch request.Action.Type {
		case "sleep":
		case "sleep_ground":
			// The party lies down beside the leader, as long as they slept.
			sleepKind = "ground"
		default:
			sleepKind = ""
		}
		queuePartyMoves(session, before, request.Action.Type, sleepKind, leaderNews(session, discoveredBefore, response))
	}
	publishPresence(session)
	if partySynced {
		if response.Data == nil {
			response.Data = make(map[string]interface{})
		}
		response.Data["party_sync"] = true
	}

	// Non-combat death: an action that advances time (the world tick, waiting,
	// travel) can drop HP to 0 via starvation or an environment hazard. Death is
	// otherwise a combat-only check — combat runs on a separate PlayerCombatState,
	// so save.HP only reaches 0 out of combat — so catch a lethal HP here and run
	// the shared death flow. Skipped while a fight is active.
	if session.ActiveCombat == nil && session.SaveData.HP <= 0 {
		kept := ApplyDeath(session)
		if response.Data == nil {
			response.Data = make(map[string]interface{})
		}
		response.Data["death"] = map[string]any{"outcome": "defeat", "location": session.SaveData.Location, "loot_kept": kept}
		response.Message = fmt.Sprintf("You have fallen. You wake in %s, stripped of your belongings — but your experience endures.", session.SaveData.Location)
	}

	// Quests this action finished or moved on (a bounty claimed from a vault
	// keeper, a stage's last kill): the client announces them and refreshes.
	if response != nil {
		questNews(questsBefore, &session.SaveData, response)
	}

	// Update session in memory
	if err := sessionMgr.UpdateSession(request.Npub, request.SaveID, session.SaveData); err != nil {
		log.Printf("❌ Failed to update session: %v", err)
		http.Error(w, "Failed to update session", http.StatusInternalServerError)
		return
	}

	// Calculate delta from previous snapshot
	delta := session.UpdateSnapshotAndCalculateDelta()
	if delta != nil && !delta.IsEmpty() {
		calculatedDelta := delta.ToMap()

		// Merge calculated delta with any handler-specific delta (like vault_data)
		// This preserves special data added by handlers while also including state changes
		if response.Delta != nil {
			// Handler already set some delta data - merge with calculated
			for key, value := range calculatedDelta {
				response.Delta[key] = value
			}
		} else {
			response.Delta = calculatedDelta
		}
	}

	// Return updated state (and delta if available)
	response.State = &session.SaveData

	// Always include enriched effects and calculated values in Data for frontend display
	if response.Data == nil {
		response.Data = make(map[string]interface{})
	}
	response.Data["enriched_effects"] = effects.EnrichActiveEffects(session.SaveData.ActiveEffects, &session.SaveData)
	response.Data["total_weight"] = status.CalculateTotalWeight(&session.SaveData)
	response.Data["weight_capacity"] = status.CalculateWeightCapacity(&session.SaveData)
	// What's on the ground where the player stands: their own unsaved drops and
	// everyone's (drives the GROUND modal and its button).
	response.Data["ground"] = groundHere(session)
	// A town pier or wharf where you stand (drives the Fish button).
	response.Data["fishing_spot"] = townFishingSpot(&session.SaveData)
	// The play/pause button's source of truth (a follower sees the leader's).
	response.Data["clock_running"] = clockRunningFor(session)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// maxActionQuantity bounds a quantity in an action's params.
const maxActionQuantity = 1_000_000

// combatAllowedActions are the only game actions that run during a fight or
// while an encounter waits on your choice: the clock, read-only lookups and
// debug add_item. Combat has its own /api/combat/{cast,use-item,action,
// end-turn}. An allowlist, so a new action is blocked mid-fight until it's
// shown to be safe (a denylist once missed the sell counter, which kept your
// valuables out of reach of the death penalty).
var combatAllowedActions = map[string]bool{
	"update_time": true, "set_clock": true, "reset_idle_timer": true,
	"use_targets": true, "add_item": true,
}

// processGameAction runs a game action: a dialogue choice only if it's one
// the conversation on screen offers, and the choices a reply offers are
// remembered for the next one.
func processGameAction(session *GameSession, action GameAction) (*GameActionResponse, error) {
	switch action.Type {
	case "npc_dialogue_choice":
		npcID, _ := action.Params["npc_id"].(string)
		choice, _ := action.Params["choice"].(string)
		if npcID == "" || npcID != session.DialogueNPC || !session.DialogueOffered[choice] {
			return &GameActionResponse{Success: false, Message: "That isn't something you can say now.", Color: "yellow"}, nil
		}
	case "talk_to_npc":
	default:
		if !combatAllowedActions[action.Type] {
			// Doing something else ends the conversation.
			session.DialogueNPC, session.DialogueOffered = "", nil
		}
	}
	resp, err := runGameAction(session, action)
	if action.Type == "talk_to_npc" || action.Type == "npc_dialogue_choice" {
		rememberDialogue(session, action, resp)
	}
	return resp, err
}

// rememberDialogue keeps the choices a reply offers. A reply with none (or a
// refusal) leaves the conversation as it was, or ends it after a goodbye.
func rememberDialogue(session *GameSession, action GameAction, resp *GameActionResponse) {
	if resp == nil || resp.Delta == nil {
		if action.Type == "talk_to_npc" {
			session.DialogueNPC, session.DialogueOffered = "", nil
		}
		return
	}
	dlg, ok := resp.Delta["npc_dialogue"].(map[string]interface{})
	if !ok {
		return
	}
	var opts []string
	switch o := dlg["options"].(type) {
	case []string:
		opts = o
	case []interface{}:
		for _, v := range o {
			if k, ok := v.(string); ok {
				opts = append(opts, k)
			}
		}
	}
	npcID, _ := dlg["npc_id"].(string)
	if npcID == "" {
		npcID, _ = action.Params["npc_id"].(string)
	}
	session.DialogueNPC, session.DialogueOffered = npcID, map[string]bool{}
	for _, o := range opts {
		session.DialogueOffered[o] = true
	}
}

// runGameAction routes to specific action handlers
func runGameAction(session *GameSession, action GameAction) (*GameActionResponse, error) {
	state := &session.SaveData

	// Can't do out-of-combat things mid-fight (interaction matrix).
	if session.ActiveCombat != nil && !combatAllowedActions[action.Type] {
		return &GameActionResponse{
			Success: false,
			Message: "You can't do that during combat.",
		}, nil
	}
	// Nor while something that hasn't seen you yet is waiting on your choice.
	if session.PendingEncounter != nil && !combatAllowedActions[action.Type] {
		return &GameActionResponse{
			Success: false,
			Message: "Something up ahead hasn't noticed you — decide what to do first.",
		}, nil
	}

	// A quantity is a whole number of items (0 means "all" where an action
	// allows it). Negative and fractional ones once made items from nothing.
	if raw, ok := action.Params["quantity"]; ok {
		if q, ok := raw.(float64); !ok || q < 0 || q > maxActionQuantity || q != math.Trunc(q) {
			return &GameActionResponse{Success: false, Message: "That isn't a quantity."}, nil
		}
	}

	// Doing anything else walks away from a lock you were picking (the clock
	// ticking on isn't doing something).
	clockOnly := action.Type == "update_time" || action.Type == "set_clock" || action.Type == "reset_idle_timer"
	if session.LockSession != nil && !clockOnly && action.Type != "lock_act" && action.Type != "lock_begin" {
		session.LockSession = nil
	}
	// ...and from a rock face.
	if session.MineSession != nil && !clockOnly && action.Type != "mine_act" && action.Type != "mine_begin" {
		session.MineSession = nil
	}
	// ...and from the water.
	if session.FishSession != nil && !clockOnly && !fishActions[action.Type] {
		session.FishSession = nil
	}

	// Snapshot time before action (for travel progress calculation), and the
	// effects on the player (a tick that starts a penalty pauses the clock)
	oldTimeOfDay := state.TimeOfDay
	oldCurrentDay := state.CurrentDay
	effectsBefore := activeEffectIDs(state)
	gearBefore := gearSignature(state)

	// A wait out on the road rolls its fight first, so the wait stops when
	// something finds you (roadwait.go).
	var wait *roadWait
	switch action.Type {
	case "wait":
		wait = planRoadWait(session, action.Params)
	case "sleep_ground":
		if action.Params == nil {
			action.Params = map[string]any{}
		}
		wait = planGroundSleep(session, action.Params) // a road wait asleep (ground_sleep.go)
	}

	response, err := processActionSwitch(session, state, action)

	// Whatever took a piece off or put one on (a swap, a drag, a sale), its
	// worn effects follow it.
	if gearSignature(state) != gearBefore {
		effects.SyncWorn(state)
	}

	// After any action, advance travel progress if time changed and player is in environment
	if err == nil && response != nil && response.Success {
		var minutesElapsed int
		if state.CurrentDay == oldCurrentDay {
			minutesElapsed = state.TimeOfDay - oldTimeOfDay
		} else if state.CurrentDay > oldCurrentDay {
			minutesElapsed = (1440 - oldTimeOfDay) + state.TimeOfDay + ((state.CurrentDay - oldCurrentDay - 1) * 1440)
		}

		// A follower's road progress is the leader's, copied in by party syncs.
		// Time spent inside a place on the road (mining a seam, fishing a pool,
		// a lock) isn't walking: you come out where you went in.
		if minutesElapsed > 0 && !social.IsFollower(session.Npub) && session.ActivePOI == nil {
			oldProgress := state.TravelProgress
			travelUpdate := travel.MaybeAdvanceTravelProgress(state, minutesElapsed)
			if travelUpdate != nil {
				if response.Data == nil {
					response.Data = make(map[string]interface{})
				}
				response.Data["travel_progress"] = travelUpdate.TravelProgress
				if travelUpdate.Arrived {
					response.Data["arrived"] = true
					response.Data["dest_city"] = travelUpdate.DestCity
					response.Data["dest_city_name"] = travelUpdate.DestCityName
					response.Data["dest_district"] = travelUpdate.DestDistrict
					response.Data["newly_discovered"] = travelUpdate.NewlyDiscovered
					response.Data["music_unlocked"] = travelUpdate.MusicUnlocked
				} else {
					// Still out in the wild — roll for a biome monster encounter,
					// for an authored travel encounter, and for discovering any POI
					// we just travelled past.
					// A quest's road fight comes first: it's what you're out here for.
					maybeStartRoadQuestEncounter(session, minutesElapsed, response)
					switch {
					case wait == nil:
						maybeRollTravelEncounter(session, state, minutesElapsed, response)
					case wait.fight:
						// Rolled before the wait; it came when the wait stopped.
						if rollTravelEncounter(session, state, minutesElapsed, true, response) && wait.interrupted() {
							if action.Type == "sleep_ground" {
								response.Message += "\n\n⚔️ Something wakes you."
							} else {
								response.Message += "\n\n⚔️ Something finds you before the wait is up."
							}
						}
					}
					maybeFireEncounter(session, "travel", []string{state.Location}, minutesElapsed, response)
					maybeDiscoverPOIs(session, oldProgress, response)
				}
			}
		}

		// The clock stops itself when something needs the player: a place just
		// found, or a hunger/fatigue penalty just starting.
		if action.Type == "update_time" && !social.IsFollower(session.Npub) {
			pauseOnEvent(session, effectsBefore, response)
		}

		// Keep the dwell timer honest: any action can have moved the player, and
		// event-driven encounters roll once per arrival after a short stay.
		noteLocation(session)

		// A quest stage's monsters waiting where you now stand (the rats in the
		// tavern cellar) take priority over the random encounters below.
		maybeStartQuestEncounter(session, response)

		// Being in a city district can trigger a location-scoped encounter (e.g.
		// a pickpocket). District ids are "{location}-{district}". The roll is
		// gated on having been here a while, so it fires as you go about your
		// business rather than the instant you arrive.
		if state.Building == "" && state.District != "" && session.PlaceInCity {
			maybeFireEncounter(session, "location", []string{state.Location + "-" + state.District}, 0, response)
			maybeNoticeCityPOI(session, response)
		}

		// Likewise inside a building: a tavern brawler starts a brawl while
		// you're drinking, not as you push the door open.
		if session.PlaceBuildingType != "" {
			maybeFireEncounter(session, "building_type", []string{session.PlaceBuildingType}, 0, response)
		}
	}

	return response, err
}

// leaderNews collects what a party leader's action found for the party: the
// places it added to their discoveries, and a log line for each named find.
func leaderNews(leader *GameSession, discoveredBefore int, response *GameActionResponse) partyNews {
	var news partyNews
	if found := leader.SaveData.LocationsDiscovered; len(found) > discoveredBefore {
		news.Discovered = append([]string(nil), found[discoveredBefore:]...)
	}
	if d, ok := response.Data["poi_discovered"].(map[string]interface{}); ok {
		if name, _ := d["name"].(string); name != "" {
			news.Notes = append(news.Notes, "🗺️ Your party discovers "+name+".")
		}
	}
	return news
}

// maybeRollTravelEncounter rolls a biome monster encounter on a travel tick.
// On a hit it starts combat server-side, stores it on the session, and flags
// the result on the response so the client drops into the combat UI. The biome
// and the CR band come from the player's current environment and level — this
// is the generic, scheduled travel-combat source (see the encounter package),
// separate from the hand-authored encounter vignettes.
func maybeRollTravelEncounter(sess *GameSession, state *SaveFile, minutesElapsed int, response *GameActionResponse) {
	rollTravelEncounter(sess, state, minutesElapsed, false, response)
}

// recentEncounterMemory is how many past road monsters the road avoids
// repeating (when it has other kinds that fit).
const recentEncounterMemory = 3

// rollTravelEncounter is the road encounter: rolled on a travel tick, or
// called by a signal whistle (force), which skips the chance roll but not the
// cooldown. Reports whether a monster came.
func rollTravelEncounter(sess *GameSession, state *SaveFile, minutesElapsed int, force bool, response *GameActionResponse) bool {
	if sess.ActiveCombat != nil || sess.PendingEncounter != nil || sess.ActivePOI != nil {
		return false
	}
	// A party's road fights are the leader's to roll; everyone with them fights.
	inParty := social.PartyOf(sess.Npub) != nil
	if social.IsFollower(sess.Npub) {
		return false
	}
	// Cooldown: don't fire another biome encounter within CooldownMinutes of the
	// last, so fights can't bunch up back-to-back right after one ends.
	nowAbs := state.CurrentDay*1440 + state.TimeOfDay
	if sess.SaveData.Lim().LastEncounter > 0 && nowAbs-sess.SaveData.Lim().LastEncounter < encounter.CooldownMinutes {
		return false
	}
	biome, err := serverdb.GetEnvironmentType(state.Location)
	if err != nil || biome == "" {
		return false
	}
	refs, err := serverdb.GetMonstersByBiome(biome)
	if err != nil || len(refs) == 0 {
		return false
	}
	advancement, err := loadAdvancement()
	if err != nil {
		return false
	}

	// Night monsters roam after dark, day monsters by day (time-config's
	// windows overlap at dusk and dawn); the rest any time.
	candidates := make([]encounter.Candidate, 0, len(refs))
	for _, r := range refs {
		if !gametime.MonsterActiveAt(r.Active, state.TimeOfDay) {
			continue
		}
		candidates = append(candidates, encounter.Candidate{ID: r.ID, Name: r.Name, CR: r.CR})
	}
	// The fight is built for everyone in it: each member's level adds to the
	// budget (encounter.Build), so a party isn't scaled up again afterwards.
	level := character.GetLevelFromXP(state.Experience, advancement)
	levels := []int{level}
	if inParty {
		levels = levels[:0]
		for _, m := range fightMembers(sess) {
			levels = append(levels, character.GetLevelFromXP(m.SaveData.Experience, advancement))
		}
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	rate := 1.0
	if types.IsNight(state.TimeOfDay) {
		rate = gametime.Config().NightEncounterMultiplier
	}
	// Each fight rolls a band (most fair, some tough, a few deadly) and skips
	// the kinds met in the last few road fights when the road has others.
	recent := sess.RecentEncounterMonsters
	pick := func() ([]encounter.Candidate, bool) {
		if force {
			g, _, ok := encounter.BuildRoad(candidates, levels, rng, recent)
			return g, ok
		}
		return encounter.RollGroup(candidates, levels, minutesElapsed, rate, rng, recent...)
	}
	group, ok := pick()
	if !ok || len(group) == 0 {
		return false
	}
	monster := group[0]
	sess.SaveData.Lim().LastEncounter = nowAbs
	sess.RecentEncounterMonsters = append(recent, monster.ID)
	if n := len(sess.RecentEncounterMonsters); n > recentEncounterMemory {
		sess.RecentEncounterMonsters = sess.RecentEncounterMonsters[n-recentEncounterMemory:]
	}

	if response.Data == nil {
		response.Data = make(map[string]interface{})
	}

	// Who noticed whom (party-combat-plan §7): unseen → the player chooses;
	// spotted first → an ambush; otherwise a normal fight.
	ids := make([]string, len(group))
	for i, c := range group {
		ids[i] = c.ID
	}
	spec := combat.EncounterSpec{MonsterIDs: ids, EnvironmentID: state.Location}
	if aw, err := rollOpening(state, ids); err == nil {
		switch aw.Opening {
		case combat.OpeningUnaware:
			// The sneak-away / sneak-attack choice is one player's; a party
			// that spots them first simply meets them.
			if !inParty {
				response.Data["encounter_unaware"] = holdUnawareEncounter(sess, ids, state.Location, aw.Log)
				log.Printf("👁 Travel encounter (unaware): %d× %s in biome %q", len(group), monster.ID, biome)
				return true
			}
		case combat.OpeningAmbush:
			spec.Surprise = true
		}
	}

	var cs *types.CombatSession
	if inParty {
		cs, err = startFight(sess, spec, advancement, false)
	} else {
		cs, err = combat.StartEncounter(serverdb.GetDB(), state, sess.Npub, spec, advancement)
	}
	if err != nil {
		log.Printf("⚠️ travel encounter: StartEncounter failed: %v", err)
		return false
	}
	sess.ActiveCombat = cs
	// Build the combat payload, then clear the spawn position so later state
	// queries don't replay the opening animation (mirrors StartCombatHandler).
	combatPayload := buildStateResponse(cs, state, cs.Log)
	combat.ClearSpawnPositions(cs)
	response.Data["combat_started"] = true
	response.Data["combat"] = combatPayload
	log.Printf("⚔️  Travel encounter: %d× %s (CR %.2f) in biome %q at levels %v", len(group), monster.ID, monster.CR, biome, levels)
	return true
}

// activeEffectIDs is the set of effects on the player right now.
func activeEffectIDs(state *SaveFile) map[string]bool {
	out := make(map[string]bool, len(state.ActiveEffects))
	for _, e := range state.ActiveEffects {
		out[e.EffectID] = true
	}
	return out
}

// pauseOnEvent stops the clock when a tick brought something the player should
// see before time runs on: a newly discovered place, or one of the
// time-config's pause_on_effects (hungry, tired, …) starting. The reason goes
// to the client as pause_reason.
func pauseOnEvent(sess *GameSession, effectsBefore map[string]bool, response *GameActionResponse) {
	if response.Data == nil {
		response.Data = make(map[string]interface{})
	}
	reason := ""
	if found, ok := response.Data["poi_discovered"].(map[string]interface{}); ok {
		reason = fmt.Sprintf("You found %v.", found["name"])
	} else {
		now := activeEffectIDs(&sess.SaveData)
		for _, id := range gametime.Config().PauseOnEffects {
			if now[id] && !effectsBefore[id] {
				_, _, _, name, err := effects.GetEffectTemplate(id, 0)
				if err != nil || name == "" {
					name = id
				}
				reason = fmt.Sprintf("You're %s.", strings.ToLower(name))
				break
			}
		}
	}
	if reason == "" || !sess.ClockRunning {
		return
	}
	sess.ClockRunning = false
	response.Data["pause_reason"] = reason
	log.Printf("⏸️ Clock paused on event: %s", reason)
}

// maybeDiscoverPOIs rolls discovery for any POI the player just travelled past
// this tick (its position fell between the old and new travel progress). On a
// discovery the POI joins locations_discovered as a revisitable feature and
// fires the discovery event (XP + "explore" quest objectives). A POI with a
// discovery skill+DC is found automatically on a passing passive check,
// otherwise on the flat discovery chance (see discoveryRoll).
func maybeDiscoverPOIs(sess *GameSession, oldProgress float64, response *GameActionResponse) {
	state := &sess.SaveData
	pois, err := serverdb.GetPOIsByEnvironment(state.Location)
	if err != nil || len(pois) == 0 {
		return
	}
	// Compare on the route as authored: progress counts from where the player
	// set out, POI positions from the route's first end.
	env := travel.GetEnvironmentData(state.Location)
	from := travel.RouteFraction(env, state.District, oldProgress)
	to := travel.RouteFraction(env, state.District, state.TravelProgress)
	lo, hi := min(from, to), max(from, to)
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	for _, poi := range pois {
		if poi.Position <= lo || poi.Position > hi {
			continue // not crossed this tick
		}
		if alreadyDiscovered(state, poi.ID) {
			continue
		}
		if !partyDiscoveryRoll(sess, poi, rng) {
			continue // missed the discovery roll
		}
		state.LocationsDiscovered = append(state.LocationsDiscovered, poi.ID)
		events.Record(state, events.LocationDiscovered, poi.ID, 1)
		msg := poi.Discovery.Message
		if msg == "" {
			msg = "You discover " + poi.Name + "."
		}
		if response.Data == nil {
			response.Data = make(map[string]interface{})
		}
		response.Data["poi_discovered"] = map[string]interface{}{
			"id": poi.ID, "name": poi.Name, "message": msg,
		}
		// Stop on the road beside it (the clock pauses too, in pauseOnEvent):
		// the player can go in, carry on or turn back, and doesn't walk past
		// it while they read.
		state.TravelStopped = true
		response.Data["travel_stopped"] = true
		return // one discovery per tick
	}
}

// alreadyDiscovered reports whether the player knows a place: found on the road,
// or revealed by a quest stage they've finished (unlocks_poi, derived).
// maybeNoticeCityPOI gives a player who's spent a while in a city district one
// chance per visit to notice a hidden place there — a POI whose
// parent_environment is the district ("goldenhaven-east"), like the Shadow
// Alley Den. Found, it's discovered for good and shows up in the district.
func maybeNoticeCityPOI(sess *GameSession, response *GameActionResponse) {
	state := &sess.SaveData
	// A party's leader looks for the party (finds are shared on the sync).
	if sess.PlaceSearched || sess.ActivePOI != nil || sess.ActiveCombat != nil || social.IsFollower(sess.Npub) {
		return
	}
	if state.CurrentDay*1440+state.TimeOfDay-sess.PlaceSince < encounter.PlaceDwellMinutes {
		return
	}
	sess.PlaceSearched = true
	pois, err := serverdb.GetPOIsByEnvironment(state.Location + "-" + state.District)
	if err != nil || len(pois) == 0 {
		return
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	for _, p := range pois {
		if alreadyDiscovered(state, p.ID) || !partyDiscoveryRoll(sess, p, rng) {
			continue
		}
		state.LocationsDiscovered = append(state.LocationsDiscovered, p.ID)
		events.Record(state, events.LocationDiscovered, p.ID, 1)
		msg := p.Discovery.Message
		if msg == "" {
			msg = "You discover " + p.Name + "."
		}
		if response.Data == nil {
			response.Data = make(map[string]interface{})
		}
		response.Data["poi_discovered"] = map[string]interface{}{"id": p.ID, "name": p.Name, "message": msg}
		return // one discovery per visit
	}
}

// poiHere reports whether the player is where a POI is entered from: on its
// road (a travel POI), or standing outdoors in its district (a city POI).
func poiHere(state *SaveFile, p *types.POIData) bool {
	if p.ParentEnvironment == state.Location {
		return true
	}
	return state.Building == "" && state.District != "" && p.ParentEnvironment == state.Location+"-"+state.District
}

func alreadyDiscovered(state *SaveFile, id string) bool {
	for _, d := range state.LocationsDiscovered {
		if d == id {
			return true
		}
	}
	return quest.UnlocksPOI(state, id, serverdb.GetQuestByID)
}

// isQuestItem reports whether an item is tagged quest_item: it can be examined
// and destroyed, but never dropped, sold or stored, so a quest can't be broken
// (or its items traded around) by accident.
func isQuestItem(itemID string) bool {
	if itemID == "" {
		return false
	}
	item, err := serverdb.GetItemByID(itemID)
	return err == nil && item != nil && strings.Contains(item.Tags, `"quest_item"`)
}

func questItemRefusal(verb string) *GameActionResponse {
	return &GameActionResponse{Success: false, Message: fmt.Sprintf("You can't %s a quest item. You can destroy it if you're sure.", verb), Color: "yellow"}
}

// slotItemID is the item in a general ("general") or backpack ("inventory") slot.
func slotItemID(state *SaveFile, slotType string, index int) string {
	var slots []interface{}
	switch slotType {
	case "general":
		slots, _ = state.Inventory["general_slots"].([]interface{})
	case "inventory":
		gear, _ := state.Inventory["gear_slots"].(map[string]interface{})
		bag, _ := gear["bag"].(map[string]interface{})
		slots, _ = bag["contents"].([]interface{})
	}
	if index < 0 || index >= len(slots) {
		return ""
	}
	slot, _ := slots[index].(map[string]interface{})
	id, _ := slot["item"].(string)
	return id
}

// noteAcquired tells the event recorder an item came into the player's hands,
// so quest fetch objectives re-count what they carry. Called where items arrive
// (buying, pickup, vault, loot) — not inside AddItemToInventory, which quest
// rewards also use from within the quest consumer.
func noteAcquired(state *SaveFile, itemID string) {
	events.Record(state, events.ItemAcquired, itemID, 1)
}

// discoveryRoll decides whether a POI is discovered as the player passes it: a
// passing passive skill check (when the POI defines discovery.skill + dc)
// guarantees it; otherwise it falls back to the flat discovery chance. The skill
// value is the player's effective skill (base + active effects) via the context.
func discoveryRoll(poi types.POIData, state *SaveFile, rng *rand.Rand) bool {
	if poi.Discovery.Skill != "" && poi.Discovery.DC > 0 {
		ctx := buildQuestContext(state)
		if skillcheck.Passive(ctx.SkillValue(poi.Discovery.Skill), poi.Discovery.DC) {
			return true
		}
	}
	// The crossing fires exactly once per traversal, so a single coin-flip at the
	// flat chance whiffs ~(1-chance) of the time — brutal when a biome has one POI.
	// Treat the passing-by as a few effective attempts: eff = 1-(1-chance)^N. A
	// decent chance (0.6) then reliably lands (~0.94), while a genuinely rare POI
	// (0.05) stays rare (~0.14).
	return rng.Float64() < effectiveDiscoveryChance(poi.Discovery.Chance)
}

// effectiveDiscoveryChance treats passing a POI as a few attempts at its flat
// chance (see discoveryRoll).
func effectiveDiscoveryChance(chance float64) float64 {
	const discoveryAttempts = 3
	eff := 0.0
	for i := 0; i < discoveryAttempts; i++ {
		eff += (1 - eff) * chance
	}
	return eff
}

// discoveryRollOnce is one look: the passive skill check, else a single roll at
// the chance as given (already the effective, per-member chance).
func discoveryRollOnce(poi types.POIData, state *SaveFile, rng *rand.Rand) bool {
	if poi.Discovery.Skill != "" && poi.Discovery.DC > 0 {
		// On the road: travel tools and your light count (a bullseye's beam).
		if skillcheck.Passive(buildTravelContext(state).SkillValue(poi.Discovery.Skill), poi.Discovery.DC) {
			return true
		}
	}
	return rng.Float64() < poi.Discovery.Chance
}

// partyDiscoveryRoll is discoveryRoll for whoever is travelling together. Each
// party member gets a look, but at a chance lowered so the party as a whole is
// about as likely to find a place as one traveller: per member
// 1 - (1 - chance)^(1/n). A passing passive skill check still finds it outright
// (someone in the party has the sharp eyes). Solo it is discoveryRoll.
func partyDiscoveryRoll(sess *GameSession, poi types.POIData, rng *rand.Rand) bool {
	members := []*SaveFile{&sess.SaveData}
	if p := social.PartyOf(sess.Npub); p != nil && p.Leader().Npub == sess.Npub {
		for _, m := range p.Members[1:] {
			if s, err := session.GetSessionManager().GetSession(m.Npub, m.SaveID); err == nil {
				members = append(members, &s.SaveData)
			}
		}
	}
	if len(members) == 1 {
		return discoveryRoll(poi, &sess.SaveData, rng)
	}
	shared := poi
	shared.Discovery.Chance = 1 - math.Pow(1-effectiveDiscoveryChance(poi.Discovery.Chance), 1/float64(len(members)))
	for _, s := range members {
		if discoveryRollOnce(shared, s, rng) {
			return true
		}
	}
	return false
}

// processActionSwitch dispatches to specific action handlers
func processActionSwitch(session *GameSession, state *SaveFile, action GameAction) (*GameActionResponse, error) {
	if resp, ok, err := routeFishing(session, action); ok {
		return resp, err
	}
	switch action.Type {
	case "move":
		return handleMoveAction(state, action.Params)
	case "use_item":
		return handleUseItemAction(state, action.Params)
	case "equip_item":
		return inventory.HandleEquipItemAction(state, action.Params)
	case "unequip_item":
		return inventory.HandleUnequipItemAction(state, action.Params)
	case "drop_item":
		if id, _ := action.Params["item_id"].(string); isQuestItem(id) {
			return questItemRefusal("drop"), nil
		}
		return handleDropItemAction(session, state, action.Params)
	case "destroy_item":
		// Gone for good — the one way to be rid of a quest item. A keepsake
		// (the caretaker's letter) can't be destroyed.
		if id, _ := action.Params["item_id"].(string); id != "" {
			if item, err := serverdb.GetItemByID(id); err == nil && item != nil && strings.Contains(item.Tags, `"keepsake"`) {
				return &GameActionResponse{Success: false, Message: "You couldn't bring yourself to.", Color: "yellow"}, nil
			}
		}
		return handleRemoveFromInventoryAction(state, action.Params)
	case "lock_begin", "lock_act":
		var resp *types.GameActionResponse
		var err error
		if action.Type == "lock_begin" {
			resp, err = handleLockBegin(session, action.Params)
		} else {
			resp, err = handleLockAct(session, action.Params)
		}
		if resp == nil {
			return nil, err
		}
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	case "mine_begin", "mine_act":
		handle := handleMineAct
		if action.Type == "mine_begin" {
			handle = handleMineBegin
		}
		resp, err := handle(session, action.Params)
		if resp == nil {
			return nil, err
		}
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	case "pick_lock":
		resp, err := handlePickLockAction(session, action.Params)
		if resp == nil {
			return nil, err
		}
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	case "stage_sell":
		if id, _ := action.Params["item_id"].(string); isQuestItem(id) {
			return questItemRefusal("sell"), nil
		}
		return handleStageSell(session, action.Params)
	case "unstage_sell":
		return handleUnstageSell(session, action.Params)
	case "pickup_item":
		return handlePickupItemAction(session, state, action.Params)
	case "cast_spell":
		return handleCastSpellAction(state, action.Params)
	case "update_time":
		return handleUpdateTimeAction(state, action.Params)
	case "vault_deposit":
		return handleVaultDepositAction(state, action.Params)
	case "vault_withdraw":
		return handleVaultWithdrawAction(state, action.Params)
	case "move_item":
		return handleMoveItemAction(state, action.Params)
	case "stack_item":
		return handleStackItemAction(state, action.Params)
	case "split_item":
		return handleSplitItemAction(state, action.Params)
	case "add_item":
		// Free items are the debug console's spawn tool, nothing else.
		if !utils.AppConfig.Server.DebugMode {
			return &GameActionResponse{Success: false, Message: "That's a debug tool."}, nil
		}
		return handleAddItemAction(state, action.Params)
	case "add_to_container":
		return handleAddToContainerAction(state, action.Params)
	case "remove_from_container":
		return handleRemoveFromContainerAction(state, action.Params)
	case "move_in_container":
		return handleMoveInContainerAction(state, action.Params)
	case "enter_building":
		return handleEnterBuildingAction(state, action.Params)
	case "exit_building":
		return handleExitBuildingAction(state, action.Params)
	case "move_to_room":
		return handleMoveToRoomAction(session, action.Params)
	case "talk_to_npc":
		return handleTalkToNPCAction(session, action.Params)
	case "claim_starting_gear":
		return handleClaimStartingGear(session, action.Params)
	case "read_letter":
		return handleReadLetter(session)
	case "npc_dialogue_choice":
		return handleNPCDialogueChoiceAction(session, action.Params)
	case "open_vault":
		return handleOpenVaultAction(state, action.Params)
	case "sleep":
		return handleSleepAction(session, action.Params)
	case "sleep_ground":
		return handleGroundSleep(session, action.Params)
	case "keep_room":
		return handleKeepRoom(state)
	case "wait":
		return handleWaitAction(session, action.Params)
	case "use_targets":
		// A tool's "Use on…" picker: what it works on that you carry.
		toolID, _ := action.Params["item_id"].(string)
		return &GameActionResponse{Success: true, Data: map[string]interface{}{"targets": inventory.UseTargets(state, toolID)}}, nil
	case "shutter":
		return inventory.ToggleShutter(state), nil
	case "smith_repair":
		return handleSmithRepair(session, action.Params)
	case "enchant":
		return handleEnchant(session, action.Params)
	case "jeweller":
		return handleJeweller(session, action.Params)
	case "use_on":
		toolID, _ := action.Params["item_id"].(string)
		return inventory.UseOn(state, toolID, slotRefFrom(action.Params))
	case "cook":
		// On a raw food, that one; on the tinderbox (no slot), all of them.
		if _, one := action.Params["slot_type"]; one {
			ref := slotRefFrom(action.Params)
			return inventory.CookAll(state, &ref), nil
		}
		return inventory.CookAll(state, nil), nil
	case "blow_whistle":
		return handleBlowWhistle(session)
	case "drink":
		return handleDrink(state, action.Params)
	case "fill_water":
		return handleFillWater(state)
	case "use_homeward_stone":
		return handleUseHomewardStone(session, action.Params)
	case "waystone_hop":
		return handleWaystoneHop(session, action.Params)
	case "book_show":
		return handleBookShowAction(session, action.Params)
	case "play_show":
		return handlePlayShowAction(session, action.Params)
	case "start_travel":
		return handleStartTravelAction(state, action.Params)
	case "stop_travel":
		return handleStopTravelAction(state, action.Params)
	case "resume_travel":
		return handleResumeTravelAction(state, action.Params)
	case "turn_back":
		return handleTurnBackAction(state, action.Params)
	case "set_clock":
		running, _ := action.Params["running"].(bool)
		return handleSetClockAction(session, running)
	case "reset_idle_timer": // older clients: the play button
		return handleSetClockAction(session, true)
	default:
		return nil, fmt.Errorf("unknown action type: %s", action.Type)
	}
}

// updateEncumbranceIfNeeded re-judges the load after every successful action,
// the clock tick included. Items also arrive outside the action runner (fight
// loot, fishing, mining, quest rewards, the jeweller...), so checking only
// "inventory" actions left a player over capacity with no Overweight; the
// next tick now catches those too. It's idempotent and only speaks on a change.
func updateEncumbranceIfNeeded(state *SaveFile, _ string, response *GameActionResponse) {
	if response == nil || !response.Success {
		return
	}
	encMsg, err := status.UpdateEncumbrancePenaltyEffects(state)
	if err != nil {
		log.Printf("⚠️ Failed to update encumbrance effects: %v", err)
		return
	}
	if encMsg != nil && !encMsg.Silent {
		// Append encumbrance message to response if there was a change
		if response.Message != "" {
			response.Message += " " + encMsg.Message
		} else {
			response.Message = encMsg.Message
		}
	}
}

// ============================================================================
// ACTION HANDLERS
// ============================================================================

// pluralize is a helper - uses gameutil.Pluralize
func pluralize(count int) string {
	return gameutil.Pluralize(count)
}

// handleMoveAction moves the player to a new location
func handleMoveAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := movement.HandleMoveAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message}, err
	}
	return nil, err
}

// handleUseItemAction uses a consumable item
func handleUseItemAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	// A spell scroll casts its spell (out of combat: heal/buff/utility only —
	// attack/save spells error out via the resolver's no-target check). Cast first;
	// only consume the scroll if the cast succeeds.
	scrollMsg := ""
	if itemID, _ := params["item_id"].(string); itemID != "" {
		if item, err := data.LoadItemByID(serverdb.GetDB(), itemID); err == nil {
			if spellID, _ := item["spell_id"].(string); spellID != "" {
				// Only a scroll you carry (the cast once ran before anything
				// checked you had one).
				if !gameutil.PlayerHasItem(state, itemID) {
					return &GameActionResponse{Success: false, Message: "You don't have that scroll."}, nil
				}
				msg, cerr := castFromScrollOutOfCombat(state, spellID)
				if cerr != nil {
					return &GameActionResponse{Success: false, Message: cerr.Error()}, nil
				}
				scrollMsg = msg
			}
		}
	}

	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleUseItemAction(state, paramsIface)
	if resp != nil {
		msg := resp.Message
		var cues []string
		// A potion or a tea is a drink: it keeps the desert's heat off a while.
		if itemID, _ := params["item_id"].(string); resp.Success && itemID != "" {
			if item, err := data.LoadItemByID(serverdb.GetDB(), itemID); err == nil && combat.IsPotion(item) {
				effects.Drink(state, 0)
				cues = append(cues, sfx.Drink)
			}
		}
		if scrollMsg != "" {
			msg = scrollMsg // the scroll's cast line reads better than "you used a scroll"
			cues = append(cues, sfx.Cast)
		}
		return &GameActionResponse{Success: resp.Success, Message: msg, SFX: cues}, err
	}
	return nil, err
}

// castFromScrollOutOfCombat casts a scroll's spell with no target (heal/buff/
// utility). Attack/save spells return an error so the scroll isn't consumed.
func castFromScrollOutOfCombat(state *SaveFile, spellID string) (string, error) {
	advancement, err := loadAdvancement()
	if err != nil {
		return "", fmt.Errorf("failed to load advancement data: %w", err)
	}
	level := character.GetLevelFromXP(state.Experience, advancement)
	deps := spells.Deps{
		RollD20:              combat.RollD20,
		RollDice:             combat.RollDice,
		ResolveMonsterDamage: combat.ResolveDamageToMonster,
	}
	res, err := spells.CastFromScroll(serverdb.GetDB(), deps, state, spellID, level, nil)
	if err != nil {
		return "", err
	}
	if res.Heal > 0 {
		state.HP += res.Heal
		if state.HP > state.MaxHP {
			state.HP = state.MaxHP
		}
	}
	msg := strings.TrimSpace(strings.Join(res.Log, " "))
	if msg == "" {
		msg = fmt.Sprintf("You read the scroll and cast %s.", res.SpellName)
	}
	return msg, nil
}

// Equipment handlers are now in equipment.go

// handleDropItemAction drops an item from inventory onto the ground where you
// stand. It's yours alone until you save, then anyone's there (ground.go).
func handleDropItemAction(session *GameSession, state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, dropped, dropState, err := inventory.HandleDropItemAction(state, paramsIface)
	if err != nil {
		return nil, err
	}
	if resp != nil && resp.Success && dropped > 0 {
		itemID, _ := params["item_id"].(string)
		session.Ground.AddWithState(groundSpot(session), itemID, dropped, dropState)
	}
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message}, nil
	}
	return nil, nil
}

// handleRemoveFromInventoryAction removes an item from inventory (for sell staging)
func handleRemoveFromInventoryAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleRemoveFromInventoryAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message}, err
	}
	return nil, err
}

// handlePickupItemAction picks a pile up off the ground (server-authoritative):
// it must really lie where you stand, yours or anyone's (pile, else the first of
// item_id). Anything that won't fit stays on the ground, so nothing is lost.
func handlePickupItemAction(session *GameSession, state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	pileID, _ := params["pile"].(string)
	itemID, _ := params["item_id"].(string)
	if pileID == "" && itemID == "" {
		return nil, fmt.Errorf("missing or invalid item_id parameter")
	}

	// How much to pick up: an explicit quantity, else the whole pile.
	want := -1
	if q, ok := params["quantity"].(float64); ok && q > 0 {
		want = int(q)
	}

	// The pack as it was, to put back if the shared ground can't be kept.
	packBefore, err := copyPack(state.Inventory)
	if err != nil {
		return nil, err
	}
	pile, taken, from := takeFromGround(session, pileID, itemID, want)
	if taken <= 0 {
		return &GameActionResponse{Success: false, Color: "yellow", Message: "That's not on the ground here any more."}, nil
	}
	itemID = pile.Item

	// It comes back as it was left: a dropped fish keeps aging.
	added, err := inventory.AddItemWithState(state, itemID, taken, pile.State)
	if err != nil {
		from.Return(pile, taken) // roll back — never lose it
		return nil, err
	}
	if added < taken {
		from.Return(pile, taken-added) // inventory full — leave the rest
	}
	// Off the shared ground: on disk as gone before this returns.
	if from == world.World && added > 0 {
		if err := keepGroundTaken(session, packBefore, pile, added); err != nil {
			return &GameActionResponse{Success: false, Color: "yellow", Message: "Something went wrong picking that up. Try again in a moment."}, nil
		}
	}
	if added > 0 {
		noteAcquired(state, itemID)
	}

	msg := fmt.Sprintf("Picked up %s", itemDisplayName(itemID))
	if taken > 1 {
		msg = fmt.Sprintf("Picked up %d× %s", taken, itemDisplayName(itemID))
	}
	if added < taken {
		msg = fmt.Sprintf("Picked up %d× %s (your pack is full: %d left on the ground)", added, itemDisplayName(itemID), taken-added)
	}
	return &GameActionResponse{Success: true, Message: msg}, nil
}

// handleCastSpellAction casts a spell outside of combat (M4 Phase D).
//
// Out of combat only utility / heal / buff spells make sense — attack and save
// shapes need an enemy, so the engine rejects them with a clear message. The
// shared casting engine (spells.Cast) validates known + prepared + mana +
// components and applies mana/component/effect costs; here we apply any healing
// to the resting save HP. A failed cast returns Success=false with the reason
// rather than a hard error so the UI can surface it inline.
func handleCastSpellAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	spellID, ok := params["spell_id"].(string)
	if !ok || spellID == "" {
		return nil, fmt.Errorf("missing or invalid spell_id parameter")
	}

	advancement, err := loadAdvancement()
	if err != nil {
		return nil, fmt.Errorf("failed to load advancement data: %w", err)
	}
	level := character.GetLevelFromXP(state.Experience, advancement)

	deps := spells.Deps{
		RollD20:              combat.RollD20,
		RollDice:             combat.RollDice,
		ResolveMonsterDamage: combat.ResolveDamageToMonster,
	}

	res, err := spells.Cast(serverdb.GetDB(), deps, state, spellID, level, nil)
	if err != nil {
		return &GameActionResponse{Success: false, Message: err.Error()}, nil
	}

	// Out-of-combat healing lands on the resting save HP (combat has its own pool).
	if res.Heal > 0 {
		state.HP += res.Heal
		if state.HP > state.MaxHP {
			state.HP = state.MaxHP
		}
	}

	msg := strings.TrimSpace(strings.Join(res.Log, " "))
	if msg == "" {
		msg = fmt.Sprintf("You cast %s.", res.SpellName)
	}

	return &GameActionResponse{Success: true, Message: msg, SFX: append([]string{sfx.Cast}, combat.CastCues(res, nil)...)}, nil
}

// handleUpdateTimeAction syncs time from frontend clock to backend state
// This is the main tick handler that updates buildings, NPCs, and effects
func handleUpdateTimeAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}

	// Get session for delta tracking
	npub := state.InternalNpub
	saveID := state.InternalID
	session, err := session.GetSessionManager().GetSession(npub, saveID)
	if err != nil {
		log.Printf("⚠️ Session not found for delta: %s:%s", npub, saveID)
	}

	// Combat freezes the world clock, so a tick should never arrive mid-fight —
	// unless the combat:started handoff was missed and the client's clock never
	// paused (the "I'm in combat but it never showed" bug). Reconcile: don't
	// advance time, and hand the live combat state back so the client drops into
	// the fight on the very next tick, whatever caused the original miss.
	if session != nil && session.ActiveCombat != nil {
		return &GameActionResponse{
			Success: true,
			Data: map[string]interface{}{
				"combat_started": true,
				"combat":         buildStateResponse(session.ActiveCombat, state, session.ActiveCombat.Log),
			},
		}, nil
	}

	// A paused clock doesn't move, whatever the client sends. (A follower's
	// tick was already pinned to the leader's clock.)
	if session != nil && !social.IsFollower(session.Npub) && !session.ClockRunning {
		return &GameActionResponse{Success: true, Data: map[string]interface{}{"clock_running": false}}, nil
	}

	// However fast a client says its clock ran, a tick moves the world only
	// as far as real time allows (clock_budget.go).
	if session != nil && !social.IsFollower(session.Npub) {
		clampTick(session, state, paramsIface, time.Now())
	}

	resp, err := gametime.HandleUpdateTimeAction(state, paramsIface, session, data.GetNPCIDsAtLocation)
	if resp != nil && session != nil && resp.Data["auto_pause"] == true {
		session.ClockRunning = false
	}

	// Resolve any spell prep tasks that finished during this time tick
	if session != nil {
		spells.ResolvePrepTimers(session)
	}

	if resp != nil {
		return &GameActionResponse{
			Success: resp.Success,
			Message: resp.Message,
			Delta:   resp.Delta,
			Data:    resp.Data,
		}, err
	}
	return nil, err
}

// handleVaultDepositAction moves a stack out of an inventory slot and into the
// shared vault. The vault ignores stack limits, so the whole slot always fits —
// the one thing it refuses is a container with anything still inside it, since
// vault containers are stored flat.
func handleVaultDepositAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	if !vault.IsVaultRegistered(state, state.Building) {
		return nil, fmt.Errorf("no vault keeper here will open the vault for you")
	}
	slotType, _ := params["from_slot_type"].(string)
	if slotType == "equipment" {
		return depositEquipped(state, params)
	}
	slotIndex, ok := paramInt(params["from_slot"])
	if !ok {
		return nil, fmt.Errorf("missing from_slot")
	}
	if isQuestItem(slotItemID(state, slotType, slotIndex)) {
		return questItemRefusal("store"), nil
	}

	resp, err := inventory.HandleVaultDeposit(state, slotType, slotIndex, paramIntOr(params["quantity"], 0))
	if err != nil {
		return nil, err
	}
	return &GameActionResponse{
		Success: resp.Success,
		Message: resp.Message,
		Error:   resp.Error,
		Color:   resp.Color,
		Delta:   resp.Delta,
	}, nil
}

// depositEquipped banks something you're wearing (OSRS: click a worn item at the
// bank). It's taken off the normal way — two-handers, worn effects and all —
// and whatever that put in your pack goes straight into the vault.
func depositEquipped(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	slotName, _ := params["from_slot"].(string)
	if slotName == "" {
		return nil, fmt.Errorf("missing from_slot")
	}
	held := func() map[string]int {
		out := map[string]int{}
		for _, t := range []string{"general", "inventory"} {
			for i := range packSlots(state, t) {
				if q := slotQty(state, t, i); q > 0 {
					out[fmt.Sprintf("%s:%d", t, i)] = q
				}
			}
		}
		return out
	}
	before := held()
	off, err := inventory.HandleUnequipItemAction(state, map[string]interface{}{"equipment_slot": slotName})
	if err != nil {
		return nil, err
	}
	if !off.Success {
		return &GameActionResponse{Success: false, Message: off.Message, Error: off.Error, Color: off.Color}, nil
	}
	for key, qty := range held() {
		if added := qty - before[key]; added > 0 {
			var t string
			var i int
			fmt.Sscanf(strings.Replace(key, ":", " ", 1), "%s %d", &t, &i)
			resp, err := inventory.HandleVaultDeposit(state, t, i, added)
			if err != nil {
				return nil, err
			}
			return &GameActionResponse{Success: resp.Success, Message: resp.Message, Error: resp.Error, Color: resp.Color, Delta: resp.Delta}, nil
		}
	}
	return &GameActionResponse{Success: true, Message: "Taken off, but it didn't land in your pack to bank."}, nil
}

// packSlots are the general ("general") or backpack ("inventory") slots.
func packSlots(state *SaveFile, slotType string) []interface{} {
	switch slotType {
	case "general":
		slots, _ := state.Inventory["general_slots"].([]interface{})
		return slots
	case "inventory":
		gear, _ := state.Inventory["gear_slots"].(map[string]interface{})
		bag, _ := gear["bag"].(map[string]interface{})
		slots, _ := bag["contents"].([]interface{})
		return slots
	}
	return nil
}

// slotQty is the stack size in a general/backpack slot (0 when empty).
func slotQty(state *SaveFile, slotType string, index int) int {
	slots := packSlots(state, slotType)
	if index < 0 || index >= len(slots) {
		return 0
	}
	slot, _ := slots[index].(map[string]interface{})
	if id, _ := slot["item"].(string); id == "" {
		return 0
	}
	return inventory.GetSlotQuantity(slot)
}

// handleVaultWithdrawAction takes a quantity of one item back out of the shared
// vault and into the player's inventory. Carrying capacity still applies, so a
// withdrawal can come back partial — or be refused outright when there is no
// room at all.
func handleVaultWithdrawAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	if !vault.IsVaultRegistered(state, state.Building) {
		return nil, fmt.Errorf("no vault keeper here will open the vault for you")
	}
	itemID, _ := params["item_id"].(string)
	if itemID == "" {
		return nil, fmt.Errorf("missing item_id")
	}

	resp, err := inventory.HandleVaultWithdrawAt(state, itemID, paramIntOr(params["quantity"], 1), paramIntOr(params["entry"], -1))
	if err != nil {
		return nil, err
	}
	if resp.Success {
		noteAcquired(state, itemID)
	}
	return &GameActionResponse{
		Success: resp.Success,
		Message: resp.Message,
		Error:   resp.Error,
		Color:   resp.Color,
		Delta:   resp.Delta,
	}, nil
}

// paramInt reads a JSON-decoded number that may arrive as float64 or int.
func paramInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	}
	return 0, false
}

// paramIntOr is paramInt with a fallback for an absent or unreadable value.
func paramIntOr(raw any, fallback int) int {
	if n, ok := paramInt(raw); ok {
		return n
	}
	return fallback
}

// handleMoveItemAction moves/swaps items between inventory slots
func handleMoveItemAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleMoveItemAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Error: resp.Error, Color: resp.Color, Delta: resp.Delta}, err
	}
	return nil, err
}

// handleStackItemAction stacks items together
func handleStackItemAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleStackItemAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message}, err
	}
	return nil, err
}

// handleSplitItemAction splits a stack into two stacks
func handleSplitItemAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleSplitItemAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message}, err
	}
	return nil, err
}

// handleAddItemAction adds an item to inventory
func handleAddItemAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleAddItemAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message}, err
	}
	return nil, err
}

// GetGameStateHandler godoc
// @Summary      Get game state
// @Description  Returns current game state for a session including character data, inventory, and session-specific data
// @Tags         Game
// @Produce      json
// @Param        npub     query     string  true  "Nostr public key"
// @Param        save_id  query     string  true  "Save file ID"
// @Success      200      {object}  map[string]interface{}
// @Failure      400      {string}  string  "Missing npub or save_id"
// @Failure      404      {string}  string  "Session not found"
// @Failure      405      {string}  string  "Method not allowed"
// @Router       /game/state [get]
func GetGameStateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	npub := r.URL.Query().Get("npub")
	saveID := r.URL.Query().Get("save_id")

	if npub == "" || saveID == "" {
		http.Error(w, "Missing npub or save_id", http.StatusBadRequest)
		return
	}

	sessionMgr := session.GetSessionManager()

	// Get session from memory
	session, err := sessionMgr.GetSession(npub, saveID)
	if err != nil {
		// Try to load it if not in memory
		session, err = sessionMgr.LoadSession(npub, saveID)
		if err != nil {
			log.Printf("❌ Failed to get session: %v", err)
			http.Error(w, "Session not found", http.StatusNotFound)
			return
		}
	}

	// Calculate weight and capacity (NOT stored in save file - calculated on-the-fly)
	totalWeight := status.CalculateTotalWeight(&session.SaveData)
	weightCapacity := status.CalculateWeightCapacity(&session.SaveData)

	// Level is derived from XP (never stored — hydration rule). Send it so the UI's
	// level number and XP bar track the right interval instead of defaulting to 1.
	level := 1
	if adv, err := loadAdvancement(); err == nil {
		level = character.GetLevelFromXP(session.SaveData.Experience, adv)
	}

	// Equipment-derived combat stats (AC / attack / damage / ranged + ammo) for
	// the Equipment tab — computed at runtime, never stored (hydration rule).
	equippedStats := combat.BuildEquippedStats(serverdb.GetDB(), &session.SaveData, level)

	// Include session-specific data in the response
	stateWithSession := map[string]any{
		"success": true,
		"state": map[string]any{
			// Include all SaveData fields
			"d":                     session.SaveData.D,
			"created_at":            session.SaveData.CreatedAt,
			"race":                  session.SaveData.Race,
			"class":                 session.SaveData.Class,
			"background":            session.SaveData.Background,
			"alignment":             session.SaveData.Alignment,
			"level":                 level,
			"experience":            session.SaveData.Experience,
			"hp":                    session.SaveData.HP,
			"max_hp":                session.SaveData.MaxHP,
			"mana":                  session.SaveData.Mana,
			"max_mana":              session.SaveData.MaxMana,
			"fatigue":               session.SaveData.Fatigue,
			"hunger":                session.SaveData.Hunger,
			"stats":                 session.SaveData.Stats,
			"location":              session.SaveData.Location,
			"district":              session.SaveData.District,
			"building":              session.SaveData.Building,
			"room":                  session.SaveData.Room,
			"travel_progress":       session.SaveData.TravelProgress,
			"travel_stopped":        session.SaveData.TravelStopped,
			"current_day":           session.SaveData.CurrentDay,
			"time_of_day":           session.SaveData.TimeOfDay,
			"inventory":             session.SaveData.Inventory,
			"vault":                 vault.Response(&session.SaveData),
			"known_spells":          spellbook.Known(&session.SaveData),
			"spell_slots":           session.SaveData.SpellSlots,
			"locations_discovered":  session.SaveData.LocationsDiscovered,
			"music_tracks_unlocked": session.SaveData.MusicTracksUnlocked,
			"active_effects":        effects.EnrichActiveEffects(session.SaveData.ActiveEffects, &session.SaveData),

			// Add calculated values (NOT persisted - calculated at runtime)
			"total_weight":    totalWeight,
			"weight_capacity": weightCapacity,
			"equipped_stats":  equippedStats,

			// Rentals live on the save now (survive reload); shows are session-only.
			// "rented_rooms" kept as a compat alias until the P4 room UI rework.
			"rentals":         session.SaveData.Rentals,
			"rented_rooms":    session.SaveData.Rentals,
			"booked_shows":    session.BookedShows,
			"performed_shows": session.PerformedShows,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stateWithSession)
}

// handleEnterBuildingAction enters a building
func handleEnterBuildingAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := movement.HandleEnterBuildingAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color}, err
	}
	return nil, err
}

// handleMoveToRoomAction moves between rooms inside the current building
func handleMoveToRoomAction(session *GameSession, params map[string]any) (*GameActionResponse, error) {
	state := &session.SaveData
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	roomID, _ := params["room_id"].(string)
	resp, err := movement.HandleMoveToRoomAction(state, paramsIface, roomPickedOpen(session, roomID))
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color}, err
	}
	return nil, err
}

// handleExitBuildingAction exits a building
func handleExitBuildingAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := movement.HandleExitBuildingAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color}, err
	}
	return nil, err
}

// handleTalkToNPCAction initiates dialogue with an NPC
func handleTalkToNPCAction(session *GameSession, params map[string]any) (*GameActionResponse, error) {
	state := &session.SaveData
	// Convert params to map[string]interface{} for package compatibility
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	npcID, _ := params["npc_id"].(string)
	// Someone met by the road stays where you met them: walking on leaves them
	// behind until you stop (or turn back).
	if session.POINPCs[npcID] && !metInPOI(session, npcID) && !state.TravelStopped {
		return &GameActionResponse{Success: false, Message: "Stop walking first to talk to them.", Color: "yellow"}, nil
	}
	resp, err := npc.HandleTalkToNPC(state, paramsIface, metInPOI(session, npcID))
	if resp != nil && resp.Success {
		if npcID, ok := params["npc_id"].(string); ok && npcID != "" {
			// Feed the conversation to the event recorder so "talk" quest
			// objectives advance, then add the quests this NPC talks about
			// to their menu (see quest_dialogue.go).
			events.Record(state, events.NPCTalked, npcID, 1)
			// Bounties are posted and claimed with any town's vault keeper: a
			// talk objective naming "vault-keeper" is met by whichever one.
			if n, err := serverdb.GetNPCByID(npcID); err == nil && n != nil && len(n.StorageConfig) > 0 {
				events.Record(state, events.NPCTalked, quest.AnyVaultKeeper, 1)
			}
			addLabelledOptions(resp, npcID, state)
			injectQuestOptions(resp, npcID, state)
			injectRepairOption(resp, npcID, state)
			injectInnOptions(resp, npcID, state)
			injectMountOption(resp, npcID, state)
			injectJewellerOption(resp, npcID, state)
			injectEnchanterOption(resp, npcID, state)
		}
	}
	if resp != nil {
		return &GameActionResponse{
			Success: resp.Success,
			Message: resp.Message,
			Color:   resp.Color,
			Delta:   resp.Delta,
		}, err
	}
	return nil, err
}

// handleNPCDialogueChoiceAction processes player's dialogue choice
func handleNPCDialogueChoiceAction(session *GameSession, params map[string]any) (*GameActionResponse, error) {
	// Convert params to map[string]interface{} for package compatibility
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	// Quest conversations live in the quests' own JSON, not the NPC's.
	if choice, _ := params["choice"].(string); strings.HasPrefix(choice, questKeyPrefix) {
		npcID, _ := params["npc_id"].(string)
		resp, err := handleQuestDialogueChoice(session, npcID, choice)
		if resp == nil {
			return nil, err
		}
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Delta: resp.Delta, Data: resp.Data}, err
	}
	npcID, _ := params["npc_id"].(string)
	choice, _ := params["choice"].(string)
	if choice == repairChoice {
		return openRepair(session, npcID), nil
	}
	if choice == jewellerChoice {
		return openJeweller(session, npcID), nil
	}
	if choice == enchanterChoice {
		return openEnchanter(session, npcID), nil
	}
	if resp := handleInnChoice(session, npcID, choice); resp != nil {
		return resp, nil
	}
	if resp := handleMountChoice(session, npcID, choice); resp != nil {
		return resp, nil
	}
	// A labelled option (opt:<node>:<i>): check its requirements, take its
	// cost, then carry on to the node it leads to.
	npcData, _ := serverdb.GetNPCByID(npcID)
	var gives []npc.ItemRequirement
	if strings.HasPrefix(choice, optKeyPrefix) {
		if npcData == nil {
			return nil, fmt.Errorf("NPC not found: %s", npcID)
		}
		opt, ok := labelledOption(npcData, choice)
		if !ok {
			return nil, fmt.Errorf("invalid dialogue choice: %s", choice)
		}
		if !requirement.Evaluate(opt.Requirements, buildQuestContext(&session.SaveData)).OK {
			return &GameActionResponse{Success: false, Message: "That isn't open to you.", Color: "red"}, nil
		}
		// A commission: paid for here, made by someone at work.
		if gives = dialogueGives(npcData, opt.Next); len(gives) > 0 {
			if !paidFor(opt.Cost) || !npc.OnDuty(&session.SaveData, npcID, "open_shop") {
				return &GameActionResponse{Success: false, Message: "They can't do that for you now.", Color: "yellow"}, nil
			}
		}
		if missing := payOptionCost(&session.SaveData, opt.Cost); missing != "" {
			return &GameActionResponse{Success: false, Message: missing, Color: "yellow"}, nil
		}
		choice = opt.Next
		paramsIface["choice"] = choice
	} else if len(dialogueGives(npcData, choice)) > 0 {
		// Only reached by paying for it.
		return &GameActionResponse{Success: false, Message: "That has to be paid for first.", Color: "yellow"}, nil
	}
	// Paid for: hand it over before anything else can go wrong.
	var given []string
	if len(gives) > 0 {
		given = giveItems(session, gives)
	}
	resp, err := npc.HandleNPCDialogueChoiceActionWithSession(&session.SaveData, paramsIface, session)
	if resp != nil && len(given) > 0 {
		resp.Message = strings.TrimSpace(resp.Message + "\n\n🔨 You receive " + strings.Join(given, ", ") + ".")
	}
	if resp != nil && resp.Success {
		// A node's one-time gift (Thok's battleaxe), then its labelled options.
		if got := grantDialogueGift(&session.SaveData, npcID, choice); len(got) > 0 {
			resp.Message = strings.TrimSpace(resp.Message + "\n\n🎁 You receive " + strings.Join(got, ", ") + ".")
		}
		addLabelledOptions(resp, npcID, &session.SaveData)
	}
	if resp != nil {
		return &GameActionResponse{
			Success: resp.Success,
			Message: resp.Message,
			Color:   resp.Color,
			Delta:   resp.Delta,
			Data:    resp.Data,
		}, err
	}
	return nil, err
}

// handleOpenVaultAction returns vault data for UI
func handleOpenVaultAction(state *SaveFile, _ map[string]any) (*GameActionResponse, error) {
	buildingID := state.Building
	if buildingID == "" {
		return nil, fmt.Errorf("not in a building")
	}

	if !vault.IsVaultRegistered(state, buildingID) {
		return nil, fmt.Errorf("no vault registered at this location")
	}

	return &GameActionResponse{
		Success: true,
		Message: "Vault opened",
		Delta: map[string]any{
			"vault": vault.Response(state),
		},
	}, nil
}

// handleAddToContainerAction adds an item to a container
func handleAddToContainerAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleAddToContainerAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color}, err
	}
	return nil, err
}

// handleRemoveFromContainerAction removes an item from a container
func handleRemoveFromContainerAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := inventory.HandleRemoveFromContainerAction(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color}, err
	}
	return nil, err
}

// ============================================================================
// TAVERN ACTIONS
// ============================================================================

// handleSleepAction sleeps for the night — in a rented inn room when indoors, or
// out in the wild (bedroll or rough) when outside a town.
func handleSleepAction(session *GameSession, _ map[string]any) (*GameActionResponse, error) {
	var resp *GameActionResponse
	var err error
	if session.SaveData.Building != "" {
		resp, err = npc.HandleSleepAction(&session.SaveData, session, data.GetNPCIDsAtLocation)
		if err == nil && resp != nil && resp.Success {
			events.Record(&session.SaveData, events.Did, "sleep-inn", 1)
		}
	} else {
		resp, err = npc.HandleWildernessSleepAction(&session.SaveData, partyFire(session), session, data.GetNPCIDsAtLocation)
	}
	if resp != nil {
		msg := resp.Message
		// Sleeping is a rest, so it clears both "sleep"- and "rest"-removal effects.
		cleared := append(effects.RemoveEffectsByAction(&session.SaveData, "sleep"),
			effects.RemoveEffectsByAction(&session.SaveData, "rest")...)
		if len(cleared) > 0 {
			msg += fmt.Sprintf("\nYou wake refreshed — cleared: %s.", strings.Join(cleared, ", "))
		}
		return &GameActionResponse{
			Success: resp.Success,
			Message: msg,
			Color:   resp.Color,
			Delta:   resp.Delta,
			Data:    resp.Data,
		}, err
	}
	return nil, err
}

// handleWaitAction waits for a specified amount of time
// Accepts either "minutes" (15-360) or "hours" (1-6) for backwards compatibility
func handleWaitAction(session *GameSession, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := gametime.HandleWaitAction(&session.SaveData, paramsIface, session, data.GetNPCIDsAtLocation)

	// Resolve any spell prep tasks that finished during the wait
	prepMsgs := spells.ResolvePrepTimers(session)

	if resp != nil {
		msg := resp.Message
		for _, pm := range prepMsgs {
			msg += "\n\n🔮 " + pm
		}
		return &GameActionResponse{
			Success: resp.Success,
			Message: msg,
			Color:   resp.Color,
			Delta:   resp.Delta,
			Data:    resp.Data,
		}, err
	}
	return nil, err
}

// ============================================================================
// TRAVEL ACTIONS
// ============================================================================

// handleStartTravelAction begins travel through an environment
func handleStartTravelAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := travel.HandleStartTravel(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	}
	return nil, err
}

// handleStopTravelAction stops movement in environment (time keeps flowing)
func handleStopTravelAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := travel.HandleStopTravel(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	}
	return nil, err
}

// handleResumeTravelAction resumes movement in environment
func handleResumeTravelAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := travel.HandleResumeTravel(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	}
	return nil, err
}

// handleTurnBackAction reverses travel direction
func handleTurnBackAction(state *SaveFile, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := travel.HandleTurnBack(state, paramsIface)
	if resp != nil {
		return &GameActionResponse{Success: resp.Success, Message: resp.Message, Color: resp.Color, Data: resp.Data}, err
	}
	return nil, err
}

// handleSetClockAction is the play/pause button: it records the player's choice
// (GameSession.ClockRunning). Pressing play also restarts the idle auto-pause
// count, so it can't fire again straight away.
func handleSetClockAction(session *GameSession, running bool) (*GameActionResponse, error) {
	session.ClockRunning = running
	if running {
		gametime.HandleResetIdleTimerAction(session, time.Now().Unix())
	}
	return &GameActionResponse{Success: true, Data: map[string]interface{}{"clock_running": running}}, nil
}

// clockRunningFor is whether a player's clock is running: their own choice, or
// for a party follower, the leader's.
func clockRunningFor(sess *GameSession) bool {
	if p := social.PartyOf(sess.Npub); p != nil && p.Leader().Npub != sess.Npub {
		e, ok := presence.Get(p.Leader().Npub)
		return ok && e.ClockRunning && !e.ClockHeld && !e.InCombat
	}
	return sess.ClockRunning
}

// handleBookShowAction books a performance at a tavern
func handleBookShowAction(session *GameSession, params map[string]any) (*GameActionResponse, error) {
	paramsIface := make(map[string]interface{}, len(params))
	for k, v := range params {
		paramsIface[k] = v
	}
	resp, err := npc.HandleBookShowAction(&session.SaveData, session, paramsIface)
	if resp != nil {
		return &GameActionResponse{
			Success: resp.Success,
			Message: resp.Message,
			Color:   resp.Color,
			Data:    resp.Data,
		}, err
	}
	return nil, err
}

// handlePlayShowAction performs a booked show
func handlePlayShowAction(session *GameSession, _ map[string]any) (*GameActionResponse, error) {
	resp, err := npc.HandlePlayShowAction(&session.SaveData, session, gametime.AdvanceTime)
	if resp != nil {
		return &GameActionResponse{
			Success: resp.Success,
			Message: resp.Message,
			Color:   resp.Color,
		}, err
	}
	return nil, err
}
