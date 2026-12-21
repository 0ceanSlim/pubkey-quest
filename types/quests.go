package types

// QuestObjectiveType is the kind of action a player must take to satisfy a stage objective.
type QuestObjectiveType string

const (
	ObjectiveTalk    QuestObjectiveType = "talk"    // Speak with a specific NPC
	ObjectiveFetch   QuestObjectiveType = "fetch"   // Acquire an item
	ObjectiveExplore QuestObjectiveType = "explore" // Reach a location, POI, or sub-area
	ObjectiveSlay    QuestObjectiveType = "slay"    // Defeat monsters of a given ID
	ObjectiveCheck   QuestObjectiveType = "check"   // Pass a skill check at a specific DC
	ObjectiveDo      QuestObjectiveType = "do"      // Do one of the game's own actions (DoActions)
	ObjectiveCatch   QuestObjectiveType = "catch"   // Land a fish (any, a species, or from a water)
)

// DoActions are the things a "do" objective can ask for, each recorded by the
// game where it happens (events.Did). They're how the tutorial teaches the
// game's systems by having the player use them.
var DoActions = map[string]string{
	"claim-starting-gear": "take the inheritance from your vault's keeper",
	"shop-buy":            "buy something from a shop",
	"prepare-spell":       "prepare a spell",
	"sleep-inn":           "sleep in a rented room at an inn",
	"save-game":           "save the game",
	"read-letter":         "read the caretaker's letter",
	"mine-face":           "work a rock face at a mining seam",
}

// QuestObjective is one task within a quest stage.
//
// Field usage by objective type:
//
//	talk     Target=npc-id
//	fetch    Target=item-id, Count (default 1); Consume hands the items over
//	         (they're taken from the pack when the stage completes)
//	explore  Target=location-id or poi-id
//	slay     Target=monster-id, Count (default 1)
//	check    Skill=skill-id, Value=DC
//	do       Target=one of DoActions ("save-game", "sleep-inn", …)
//	catch    Target="any", a fishing.json species, or "water-<water>"; MinSize
//	         a size id ("large": large or bigger); Count (default 1)
type QuestObjective struct {
	Type        QuestObjectiveType `json:"type"`
	Target      string             `json:"target,omitempty"`
	Skill       string             `json:"skill,omitempty"`
	Count       int                `json:"count,omitempty"`
	Value       int                `json:"value,omitempty"`
	Consume     bool               `json:"consume,omitempty"`
	MinSize     string             `json:"min_size,omitempty"`
	Description string             `json:"description"`
}

// QuestStage is one milestone in a quest line.
//
// WaitMinutes >0 means the stage doesn't become active until the in-game
// clock advances by that amount after the previous stage completes (used
// for "come back tomorrow" pacing).
type QuestStage struct {
	ID          string           `json:"id"`
	Description string           `json:"description"`
	WaitMinutes int              `json:"wait_minutes,omitempty"`
	Objectives  []QuestObjective `json:"objectives"`
	Rewards     *POIReward       `json:"rewards,omitempty"`
	UnlocksPOI  string           `json:"unlocks_poi,omitempty"`
	// Encounter puts this stage's monsters somewhere in the world: while the stage
	// is active and the player stands in that place, a fight starts (see
	// api/game/quest_encounters.go). Nil for stages that don't spawn anything.
	Encounter *QuestStageEncounter `json:"encounter,omitempty"`
	// Site opens one of the quest's places (QuestData.Sites) for this stage.
	// Consecutive stages naming the same site keep it open across them.
	Site string `json:"site,omitempty"`
	// Classes limits the stage to these classes; for anyone else it's skipped
	// (no objectives, no reward). The tutorial's spell stage is for casters.
	Classes []string `json:"classes,omitempty"`
	// Tip is a how-it-works note shown once when the stage begins: the
	// tutorial's explainers (shops, containers, spell preparation, saving).
	Tip string `json:"tip,omitempty"`
	// TipPush shows the tip by itself when the stage is reached (once nothing
	// else is on screen). Other tips wait behind the quest tracker's 💡.
	TipPush bool `json:"tip_push,omitempty"`
}

// QuestSite is a place that exists only for a quest — the sewers behind the
// tavern cellar. It isn't a POI: nothing about it is saved or discovered. Its
// entrance shows at its spot only while the player is on a stage that names it,
// and it plays as a node walk with the same nodes as a POI (types.POIStep), so
// waypoints, checks and fights inside it feed the stage's objectives.
type QuestSite struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Where the entrance is. Empty District/Building/Room match anywhere within.
	Location string `json:"location"`
	District string `json:"district,omitempty"`
	Building string `json:"building,omitempty"`
	Room     string `json:"room,omitempty"`
	// Label is the entrance button ("Climb through the breach"); defaults to Name.
	Label     string             `json:"label,omitempty"`
	StartNode string             `json:"start_node"`
	Nodes     map[string]POIStep `json:"nodes"`
	// Revisit, when set, reopens the site once its quest is complete (a boss
	// to fight again): the entrance shows with its own label and starts at its
	// own node, at most once per CooldownMinutes of game time.
	Revisit *QuestSiteRevisit `json:"revisit,omitempty"`
}

// QuestSiteRevisit is a finished quest's site opened again (QuestSite.Revisit).
type QuestSiteRevisit struct {
	Label           string `json:"label"`
	StartNode       string `json:"start_node"`
	CooldownMinutes int    `json:"cooldown_minutes"`
}

// QuestStageEncounter places a quest stage's fight. Location is required; empty
// District/Building/Room match anywhere within it (an empty Room means the
// building's default room is NOT required — any room matches).
//
// The fight holds as many of MonsterID as the stage's slay objective for it still
// needs, capped at Count per fight (0 = all remaining at once). A stage needing
// more kills than one fight allows comes in waves.
type QuestStageEncounter struct {
	Location  string `json:"location"`
	District  string `json:"district,omitempty"`
	Building  string `json:"building,omitempty"`
	Room      string `json:"room,omitempty"`
	MonsterID string `json:"monster_id"`
	Count     int    `json:"count,omitempty"`
	Surprise  bool   `json:"surprise,omitempty"`
	Text      string `json:"text,omitempty"` // opening line in the combat log
	// Arena is an authored battlefield: rows of combat-terrain arena_key
	// characters ('.' open, ',' rough, '~' water, 'W' deep water, '=' low cover,
	// '#' high cover, '^' high ground, '!' hazard), centred on the grid.
	Arena []string `json:"arena,omitempty"`
}

// QuestStartCondition tells the player how to begin the quest.
type QuestStartCondition struct {
	Type      string `json:"type"` // "talk", "explore", "item", "bulletin_board", "creation" (started for a new character, never offered)
	Target    string `json:"target"`
	Location  string `json:"location,omitempty"`
	StartHint string `json:"start_hint"`
}

// QuestRecommendation is informational guidance shown in the quest log.
type QuestRecommendation struct {
	RecommendedStats []string `json:"recommended_stats,omitempty"`
	CombatDanger     string   `json:"combat_danger,omitempty"`
}

// QuestCategory groups quests in the log and on disk.
type QuestCategory string

const (
	QuestMain   QuestCategory = "main"
	QuestSide   QuestCategory = "side"
	QuestClass  QuestCategory = "class"
	QuestRace   QuestCategory = "race"
	QuestDaily  QuestCategory = "daily"
	QuestWeekly QuestCategory = "weekly"
)

// QuestData is the full configuration for a hand-authored quest.
//
// Prerequisites is a list of quest IDs that must be completed before this
// quest becomes available; gating beyond that (level, class, items, etc.)
// goes through Requirements using the shared POIRequirement schema.
//
// IsRandomized=true marks dailies/weeklies whose stages may be re-rolled.
type QuestData struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	Category       QuestCategory        `json:"category"`
	Difficulty     string               `json:"difficulty"`
	StepCount      int                  `json:"step_count"`
	TotalQP        int                  `json:"total_qp"`
	IsRandomized   bool                 `json:"is_randomized,omitempty"`
	Description    string               `json:"description"`
	StartCondition QuestStartCondition  `json:"start_condition"`
	Requirements   []POIRequirement     `json:"requirements,omitempty"`
	Prerequisites  []string             `json:"prerequisites,omitempty"`
	Recommended    *QuestRecommendation `json:"recommended,omitempty"`
	Dialogue       *QuestDialogue       `json:"dialogue,omitempty"`
	Sites          map[string]QuestSite `json:"sites,omitempty"`
	Stages         []QuestStage         `json:"stages"`
}

// PlayerQuestProgress tracks a single player's state in one quest.
//
// Clock semantics: ReadyAtDay/ReadyAtMinute (wait stages) use the in-game
// clock. LastRolledDay/LastRolledWeek (daily/weekly resets) are real-world
// day/week indices — dailies and weeklies reset on real time, not game time.
type PlayerQuestProgress struct {
	QuestID          string         `json:"quest_id"`
	CurrentStage     int            `json:"current_stage"`
	Completed        bool           `json:"completed"`
	ReadyAtMinute    int            `json:"ready_at_minute,omitempty"`
	ReadyAtDay       int            `json:"ready_at_day,omitempty"`
	LastRolledDay    int            `json:"last_rolled_day,omitempty"`
	LastRolledWeek   int            `json:"last_rolled_week,omitempty"`
	ObjectiveTracker map[string]int `json:"objective_tracker,omitempty"`
}

// QuestDialogue is what the quest's giver says about it, by quest state. The
// game adds the matching tree to the giver's menu as one option: Offer while the
// player can start the quest, Active while it's in progress, Completed after.
// A quest with no Offer tree gets a short generated one from its description.
type QuestDialogue struct {
	// Giver is the NPC whose menu carries these trees. Defaults to the
	// start_condition target for "talk" quests; repeatable (vault_keeper) quests
	// are offered by every vault keeper.
	Giver     string             `json:"giver,omitempty"`
	Offer     *QuestDialogueTree `json:"offer,omitempty"`
	Active    *QuestDialogueTree `json:"active,omitempty"`
	Completed *QuestDialogueTree `json:"completed,omitempty"`
	// With holds what other NPCs say about the quest while it's in progress
	// (npc id → conversation): the merchant the oracle sends you to. Gate nodes
	// on quest_stage to make a line belong to one stage.
	With map[string]*QuestDialogueTree `json:"with,omitempty"`
}

// QuestDialogueTree is one conversation: the menu option that opens it, its
// first node, and the nodes. Node options name other nodes in the same tree.
type QuestDialogueTree struct {
	Option string                       `json:"option"` // the button in the NPC's menu
	Start  string                       `json:"start"`
	Nodes  map[string]QuestDialogueNode `json:"nodes"`
}

// QuestDialogueNode is one exchange: what the player says to get here (Label),
// the NPC's reply (Text) and where it can go next. A node with no options ends
// the thread — the player can ask about something else or say goodbye.
type QuestDialogueNode struct {
	Label        string           `json:"label,omitempty"`
	Text         string           `json:"text"`
	Options      []string         `json:"options,omitempty"`
	Action       string           `json:"action,omitempty"` // "accept" (offer trees) | "close" | "open_vault" | "open_starting_gear" | "open_starting_gear_skip" (the tutorial's inheritance)
	Requirements []POIRequirement `json:"requirements,omitempty"`
}
