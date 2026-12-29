package validation

import (
	"fmt"
	"sort"
	"strings"
)

// Dialogue choices the server answers in code rather than with a node in the
// NPC's dialogue. They mirror the constants in cmd/server/api/game: a key here
// with no handler there is a dead button, so keep the two in step.
var (
	handledChoiceKeys = map[string]bool{
		"smith:repair": true, // repair.go repairChoice
		"gem:bench":    true, // jeweller.go jewellerChoice
		"gem:enchant":  true, // enchanter.go enchanterChoice
		"fish:mount":   true, // fishing.go mountChoice
		"inn:cook":     true, // inn_kitchen.go cookChoice
	}
	handledChoicePrefixes = []string{
		"quest:",    // quest_dialogue.go questKeyPrefix (the quest's own tree)
		"opt:",      // npc_options.go optKeyPrefix (labelled options)
		"inn:meal:", // inn_kitchen.go mealChoicePrefix
	}
)

func choiceHandled(key string) bool {
	if handledChoiceKeys[key] {
		return true
	}
	for _, p := range handledChoicePrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// DialogueOptionProblems lists options in an NPC's dialogue that lead nowhere:
// a plain option or a labelled option's "next" with no node of that name and
// no server handler. Choosing one fails with "invalid dialogue choice".
func DialogueOptionProblems(dialogue map[string]interface{}) []string {
	var out []string
	for key, raw := range dialogue {
		node, ok := raw.(map[string]interface{})
		if !ok {
			out = append(out, fmt.Sprintf("dialogue.%s is not a node", key))
			continue
		}
		opts, _ := node["options"].([]interface{})
		for i, o := range opts {
			var target string
			switch v := o.(type) {
			case string:
				target = v
			case map[string]interface{}:
				target, _ = v["next"].(string)
				if target == "" {
					out = append(out, fmt.Sprintf("dialogue.%s.options[%d] has no \"next\"", key, i))
					continue
				}
			default:
				out = append(out, fmt.Sprintf("dialogue.%s.options[%d] is neither a node name nor a labelled option", key, i))
				continue
			}
			if _, exists := dialogue[target]; exists || choiceHandled(target) {
				continue
			}
			out = append(out, fmt.Sprintf("dialogue.%s offers %q, but there is no node or handler for it", key, target))
		}
	}
	sort.Strings(out)
	return out
}
