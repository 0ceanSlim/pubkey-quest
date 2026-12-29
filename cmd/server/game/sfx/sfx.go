// Package sfx names the sound cues the server sends (docs/draft/sound-effects.md).
// The sounds themselves are game-data/systems/sfx.json, rendered by codex into
// www/res/sfx/; a cue id is a sound's key there, so there is no mapping layer.
//
// A cue is `id[.take][:amount][@member]`:
//   - `.take` names one of the sound's variants, or a kind: the client plays the
//     take of that name, else a random take whose name starts with "<take>-",
//     else any take;
//   - `:amount` scales a sound that repeats (heal: one chime per 5 HP);
//   - `@member` means only that party member hears it (their npub).
//
// Combat cues ride the log line they belong to (Tag), so they stay aligned
// through every helper that builds, prepends or appends log lines. The one
// place that hands a combat log to a client, buildStateResponse, strips them
// (Strip) and returns them beside the log.
package sfx

import (
	"slices"
	"strconv"
	"strings"

	"pubkey-quest/types"
)

// sep starts a cue inside a log line. A record separator never appears in text.
const sep = "\x1e"

// Cue ids (sfx.json keys).
const (
	Miss          = "miss"
	Shot          = "shot"
	HitSlash      = "hit-slash"
	HitPierce     = "hit-pierce"
	HitBludgeon   = "hit-bludgeon"
	Crit          = "crit"
	Resist        = "resist"
	Hurt          = "hurt"
	Down          = "down"
	SaveOK        = "save-ok"
	SaveFail      = "save-fail"
	Cast          = "cast"
	SpellFire     = "spell-fire"
	SpellCold     = "spell-cold"
	SpellLight    = "spell-lightning"
	SpellAcid     = "spell-acid"
	SpellNecrotic = "spell-necrotic"
	SpellRadiant  = "spell-radiant"
	SpellForce    = "spell-force"
	SpellFizzle   = "spell-fizzle"
	Heal          = "heal"
	Buff          = "buff"
	Condition     = "condition"
	Drink         = "drink"
	DrinkWater    = "drink-water"
	Rage          = "rage"
	Ki            = "ki"
	SneakAttack   = "sneak-attack"
	CryBeast      = "cry-beast"
	CryHumanoid   = "cry-humanoid"
	CryUndead     = "cry-undead"
	CryMonstrous  = "cry-monstrosity"
	CryOther      = "cry-other"
	FightStart    = "fight-start"
	Flee          = "flee"
	Victory       = "victory"
	Defeat        = "defeat"

	LevelUp       = "level-up"
	QuestAccepted = "quest-accepted"
	QuestStep     = "quest-step"
	QuestComplete = "quest-complete"
	Badge         = "badge"
	Discover      = "discover"
	SaveKept      = "save-kept"
	Coins         = "coins"
	Error         = "error"

	// Fishing (api/game/fishing_sfx.go): each rides the response that shows it.
	FishCast   = "fish-cast"
	FishPlop   = "fish-plop"
	FishBob    = "fish-bob"
	FishBite   = "fish-bite"
	FishReel   = "fish-reel"
	FishLand   = "fish-land"
	FishSnap   = "fish-snap"
	FishEscape = "fish-escape"
)

// Server lists every cue the server sends. The validator checks each has a sound.
var Server = []string{
	Miss, Shot, HitSlash, HitPierce, HitBludgeon, Crit, Resist, Hurt, Down, SaveOK, SaveFail,
	Cast, SpellFire, SpellCold, SpellLight, SpellAcid, SpellNecrotic, SpellRadiant, SpellForce, SpellFizzle,
	Heal, Buff, Condition, Drink, DrinkWater, Rage, Ki, SneakAttack,
	CryBeast, CryHumanoid, CryUndead, CryMonstrous, CryOther, FightStart, Flee, Victory, Defeat,
	LevelUp, QuestAccepted, QuestStep, QuestComplete, Badge, Discover, SaveKept, Coins, Error,
	FishCast, FishPlop, FishBob, FishBite, FishReel, FishLand, FishSnap, FishEscape,
}

// Client lists the sounds the client plays on its own: your-turn (party fights,
// on the your_turn edge), the fight music, picked by the state's difficulty,
// the footsteps on the fight grid (one per square, by the cell's terrain and the
// battlefield).
var Client = []string{"your-turn", "music-fight-easy", "music-fight-fair", "music-fight-tough", "music-fight-deadly",
	"step-grass", "step-dirt", "step-sand", "step-stone", "step-water", "step-deep", "step-wood"}

// Tag appends cues to a log line. No cues, no change.
func Tag(line string, cues ...string) string {
	for _, c := range cues {
		if c != "" {
			line += sep + c
		}
	}
	return line
}

// TagLast tags the last line of lines (when there is one).
func TagLast(lines []string, cues ...string) []string {
	if n := len(lines); n > 0 {
		lines[n-1] = Tag(lines[n-1], cues...)
	}
	return lines
}

// Split takes a line's cues off it.
func Split(line string) (string, []string) {
	i := strings.Index(line, sep)
	if i < 0 {
		return line, nil
	}
	return line[:i], strings.Split(line[i+len(sep):], sep)
}

// HasCue reports whether any of lines carries a cue.
func HasCue(lines []string) bool {
	for _, l := range lines {
		if strings.Contains(l, sep) {
			return true
		}
	}
	return false
}

// Clean is a line without its cues.
func Clean(line string) string {
	s, _ := Split(line)
	return s
}

// LineCue is a cue and the line (an index into the lines given) it rides.
type LineCue struct {
	Line int    `json:"line"`
	ID   string `json:"id"`
}

// Strip cleans lines and returns the cues the viewer hears: a cue for one
// member (`@npub`) only reaches that member, without its address.
func Strip(lines []string, viewer string) ([]string, []LineCue) {
	if len(lines) == 0 {
		return lines, nil
	}
	out := make([]string, len(lines))
	var cues []LineCue
	for i, l := range lines {
		text, cs := Split(l)
		out[i] = text
		for _, c := range cs {
			if id, who, ok := strings.Cut(c, "@"); ok {
				if who != viewer {
					continue
				}
				c = id
			}
			cues = append(cues, LineCue{Line: i, ID: c})
		}
	}
	return out, cues
}

// CleanAll strips cues from lines without collecting them.
func CleanAll(lines []string) []string {
	out, _ := Strip(lines, "")
	return out
}

// For makes a cue only one member hears.
func For(cue, member string) string {
	if member == "" {
		return cue
	}
	return cue + "@" + member
}

// Take names a variant (or a kind of variant) of a cue.
func Take(cue, take string) string {
	if take == "" {
		return cue
	}
	return cue + "." + take
}

// Amount scales a repeating cue (heal by HP restored).
func Amount(cue string, n int) string {
	if n <= 0 {
		return cue
	}
	return cue + ":" + strconv.Itoa(n)
}

// ForDamage is the cue for damage of a type landing: weapons' physical types
// are hits, the rest a spell element.
func ForDamage(dtype string) string {
	switch strings.ToLower(strings.TrimSpace(dtype)) {
	case "slashing":
		return HitSlash
	case "piercing":
		return HitPierce
	case "bludgeoning", "":
		return HitBludgeon
	case "fire":
		return SpellFire
	case "cold":
		return SpellCold
	case "lightning":
		return SpellLight
	case "acid", "poison":
		return SpellAcid
	case "necrotic":
		return SpellNecrotic
	case "radiant":
		return SpellRadiant
	default: // force, thunder, psychic
		return SpellForce
	}
}

// OtherKinds are the creature types with their own cry-other take.
var OtherKinds = []string{"plant", "elemental", "giant", "fey", "ooze", "dragon", "construct", "aberration"}

// HumanoidKinds are the cry-humanoid kinds (take prefixes).
var HumanoidKinds = []string{"warrior", "caster", "brute", "small", "beastfolk"}

// FightStartTakes are fight-start's takes, one per environment type.
var FightStartTakes = []string{"arctic", "coast", "desert", "forest", "grassland", "hill", "mountain", "swamp", "urban", "underground"}

// CryFor is a creature's cry: its type's sound, with a take for the kinds
// that have them (humanoids by kind, the "other" types by type).
func CryFor(m *types.MonsterData) string {
	if m == nil {
		return ""
	}
	t := strings.ToLower(strings.TrimSpace(m.Type))
	tags := map[string]bool{}
	for _, tg := range m.Tags {
		tags[strings.ToLower(tg)] = true
	}
	switch t {
	case "beast":
		return CryBeast
	case "undead":
		return CryUndead
	case "monstrosity":
		return CryMonstrous
	case "humanoid":
		if tags["shapechanger"] {
			return CryBeast
		}
		return Take(CryHumanoid, humanoidKind(m, tags))
	}
	if slices.Contains(OtherKinds, t) {
		return Take(CryOther, t)
	}
	return CryOther
}

func humanoidKind(m *types.MonsterData, tags map[string]bool) string {
	name := strings.ToLower(m.Name)
	if tags["caster"] {
		return "caster"
	}
	for _, w := range []string{"mage", "priest", "shaman", "wizard", "sorcer", "warlock", "acolyte", "cultist", "druid"} {
		if strings.Contains(name, w) {
			return "caster"
		}
	}
	for _, t := range []string{"lizardfolk", "kuo-toa", "sahuagin", "bullywug", "troglodyte", "yuan-ti", "thri-kreen", "grimlock", "kenku", "aarakocra", "merfolk"} {
		if tags[t] || strings.Contains(name, t) {
			return "beastfolk"
		}
	}
	if s := strings.ToLower(m.Size); s == "small" || s == "tiny" {
		return "small"
	}
	for _, t := range []string{"orc", "goblinoid", "gnoll", "quaggoth"} {
		if tags[t] {
			return "brute"
		}
	}
	return "warrior"
}

// FightStartFor is the fight-start cue for a battlefield (combat.BattlefieldFor):
// an environment type's take, underground for cellars, urban for towns.
func FightStartFor(battlefield string) string {
	switch battlefield {
	case "cellar", "cave", "mine", "underground":
		return Take(FightStart, "underground")
	case "interior", "street":
		return Take(FightStart, "urban")
	}
	if slices.Contains(FightStartTakes, battlefield) {
		return Take(FightStart, battlefield)
	}
	return FightStart
}
