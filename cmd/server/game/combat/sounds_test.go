package combat

import (
	"slices"
	"testing"

	"pubkey-quest/cmd/server/game/sfx"
	"pubkey-quest/cmd/server/game/spells"
	"pubkey-quest/types"
)

func cuesOf(line string) []string { _, c := sfx.Split(line); return c }

func TestOutcomeLineSounds(t *testing.T) {
	if c := cuesOf(outcomeLine(AttackResult{})); !slices.Equal(c, []string{sfx.Miss}) {
		t.Errorf("miss: %v", c)
	}
	if c := cuesOf(outcomeLine(AttackResult{IsHit: true, IsCrit: true})); !slices.Equal(c, []string{sfx.Crit}) {
		t.Errorf("crit: %v", c)
	}
	if c := cuesOf(outcomeLine(AttackResult{IsHit: true})); c != nil {
		t.Errorf("a plain hit's sound rides its damage line, got %v", c)
	}
}

func TestDamageCueResists(t *testing.T) {
	m := &types.MonsterInstance{Data: types.MonsterData{DamageResistances: []string{"fire"}}}
	if got := damageCue("fire", m); got != sfx.Resist {
		t.Errorf("resisted fire: %s", got)
	}
	if got := damageCue("slashing", m); got != sfx.HitSlash {
		t.Errorf("slashing: %s", got)
	}
}

func TestCastCues(t *testing.T) {
	if c := CastCues(&spells.CastResult{Shape: "attack"}, nil); !slices.Equal(c, []string{sfx.SpellFizzle}) {
		t.Errorf("missed attack spell: %v", c)
	}
	if c := CastCues(&spells.CastResult{Shape: "save", Damage: 7, DamageType: "cold"}, nil); !slices.Equal(c, []string{sfx.SpellCold}) {
		t.Errorf("cold save spell: %v", c)
	}
	if c := CastCues(&spells.CastResult{Shape: "heal", Heal: 12}, nil); !slices.Equal(c, []string{"heal:12"}) {
		t.Errorf("heal: %v", c)
	}
	lines := tagCast([]string{"You cast Ray of Frost.", "It hits for 5 cold damage."}, &spells.CastResult{Shape: "attack", Hit: true, Damage: 5, DamageType: "cold"}, nil)
	if !slices.Equal(cuesOf(lines[0]), []string{sfx.Cast}) || !slices.Equal(cuesOf(lines[1]), []string{sfx.SpellCold}) {
		t.Errorf("cast lines: %q", lines)
	}
}
