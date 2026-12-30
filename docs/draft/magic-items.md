# Magic items: the approved list

Approved by the user 2026-12-29 (two review rounds). 39 entries; "+1 weapons" is four items.
"Data only" and "needs code" come from reading the engine, not from testing.

## Rules

1. **Rarity colors:** grey common, green uncommon, blue rare, purple legendary, yellow mythic. No "very rare".
2. **Drop chance, per kill of a listed monster:** uncommon 1 in 50, rare 1 in 200, legendary 1 in 1,000.
   Mythic never drops: only a hard quest around level 17 gives one. A legendary quest reward is level 14 or higher.
3. **Low trader value:** a magic item must not become a new way to get rich.
4. **Cloaks take the chest slot**, so a cloak means no body armor.
5. **Racial resistances:** Dragonborn and Tieflings take half fire damage, Dwarves half poison damage. That's why
   Dragon Scale Mail protects from cold, not fire.
6. **"Counts as armor":** every wearable item carries the mark and its info panel says yes or no. Body armor, leg
   armor and shields count. Headgear is marked item by item: a steel helm counts, goggles don't. Boots, gloves,
   cloaks, rings and neck pieces don't. Every "no armor" rule reads this one mark.

## Reusable code, not one-offs (the user's request)

- **Set a score to X** (Gauntlets of Ogre Power, Amulet of Health): never lowers a higher score.
- **A bonus limited to a kind of weapon** (Bracers of Archery): bows, axes, daggers, melee and so on.
- **Extra damage against a creature type** (Mace of Disruption, Holy Avenger, Dragon Slayer).
- **An effect on a critical hit** (Sword of Life Stealing), and **crits against you become hits** (Adamantine).
- **A chance on hit** (Dagger of Venom: 50%, damage each turn, a new hit restarts it and doesn't stack).
- **Spells cast from an item's charges**, no mana, any class (the wands, Staff of Fire).

## Items

| Item | Rarity | Slot | What it does | Where from | Work |
|---|---|---|---|---|---|
| Defender | mythic | Hand | +1 to hit and damage, and +2 armor class while you hold it. | Fighter quest around level 17, at the **Dusthaven** arena (waits for the arena) | data only |
| Bracers of Archery | uncommon | Gloves | +2 damage with bows. | Ranger: track the green dragon through Darkwood | needs code |
| Bracers of Defense | rare | Gloves | +2 armor class while nothing you wear counts as armor. | Monk: a night on Sentinel's Perch | needs code |
| Stone of Good Luck | uncommon | Neck | +1 to saving throws. No skill bonus. | Human: The Gatewarden's Line, level 6 | needs code |
| Flame Tongue | rare | Two hands | +2d6 fire damage on every hit. | Chain Devil (CR 8), Half-Red Dragon Veteran (CR 5) · 0.5% each | data only |
| Frost Brand | legendary | Hand | +1d6 cold damage on every hit, and fire resistance. | Frost Giant (CR 8) · 0.1% each | data only |
| Dagger of Venom | rare | Hand | +1 to hit and damage. Each hit has a 50% chance to poison: 1d6 poison damage a turn for 3 turns. | Drider (CR 6), Assassin (CR 8) · 0.5% each | needs code |
| Bag of Holding | uncommon | Bag | Same 20 slots as a backpack, but lets you carry 250 lb more. A backpack gives 25 lb. | Oni (CR 7), Chimera (CR 6) · 2% each | data only |
| Gloves of Thievery | uncommon | Gloves | +2 Thieving, which covers picking locks. | Doppelganger (CR 3), Lamia (CR 4) · 2% each | data only |
| Berserker Axe | rare | Two hands | +1 to hit and damage, +15 max HP. | Barbarian: The Northern Way, part 2, level 14 | data only |
| Mace of Disruption | rare | Hand | +2d6 radiant damage to undead and fiends, and it gives off light. | Cleric: consecrate the Mournful Catacombs | needs code |
| Staff of the Woodlands | rare | Hand | +1 to hit with weapons and spells, +1 armor class, free bark shavings for spells. | Druid: heal the Hollow Oak | data only |
| Doss Lute | uncommon | Hand | A fine lute for shows: +2 Influence, +4 max mana. | Bard: Melodia's lost song | data only |
| Staff of Fire | legendary | Hand | Fire resistance. Casts Fireball twice a day without mana. | Sorcerer: answer the red wyrmling, level 14 or higher | needs code |
| Rod of the Pact Keeper | uncommon | Hand | +1 to hit with weapons and spells, +6 max mana. | Warlock: a patron's errand in Shadow Alley | data only |
| Pearl of Power | uncommon | Neck | Regain 1 mana every 30 minutes. | Wizard: the drowned spellbook in the Sunken Temple | data only |
| Cloak of Elvenkind | uncommon | Chest | +4 Thieving, which covers sneaking. | Rogue: a second, later quest | data only |
| Holy Avenger | mythic | Hand | +2 to hit and damage, +2d10 radiant damage to undead and fiends. | Paladin: a second quest, around level 17 | needs code |
| Boots of Striding and Springing | uncommon | Boots | +1 square of movement in fights, +2 Athletics. | Halfling quest | data only |
| Ring of Mind Shielding | uncommon | Ring | +3 Resolve, and you can't be frightened. | Gnome quest | data only |
| Boots of Elvenkind | uncommon | Boots | +3 Thieving, which covers sneaking. | Half-Elf quest | data only |
| Gauntlets of Ogre Power | uncommon | Gloves | Your Strength becomes 19 while you wear them. | Half-Orc quest | needs code |
| Vicious Battleaxe | rare | Hand | +1d6 damage on every hit. | Orc quest | data only |
| Ring of Warmth | uncommon | Ring | Cold resistance, and the Frozen Wastes' cold can't tire you. | Tiefling quest | data only |
| Dragon Scale Mail | legendary | Chest | Scale mail with +1 armor class and cold resistance. | Dragonborn quest, level 14 or higher | data only |
| Dragon Slayer | rare | Hand | +1 to hit and damage, +3d6 damage to dragons. | Young Black Dragon (CR 7), Young Green Dragon (CR 8) · 0.5% each | needs code |
| Sword of Life Stealing | rare | Hand | A critical hit deals +3d6 necrotic damage and heals you by the same amount. | Vampire Spawn (CR 5), Wraith (CR 5) · 0.5% each | needs code |
| Boots of Speed | rare | Boots | +2 squares of movement in fights. | Vrock (CR 6), Assassin (CR 8) · 0.5% each | data only |
| Ring of Regeneration | legendary | Ring | Regain 1 HP every 5 minutes. | Hydra (CR 8) · 0.1% each | data only |
| Amulet of Health | rare | Neck | Your Constitution becomes 19 while you wear it. | Shambling Mound (CR 5), Stone Giant (CR 7) · 0.5% each | needs code |
| Boots of the Winterlands | uncommon | Boots | Cold resistance, and the Frozen Wastes' cold can't tire you. | Young Remorhaz (CR 5), Frost Giant (CR 8) · 2% each | data only |
| Wand of Fireballs | rare | Hand | Any class can use it. Casts Fireball three times a day without mana. | Mage (CR 6) · 0.5% each | needs code |
| Longsword, mace, greataxe and longbow +1 | uncommon | Hand | +1 to hit and damage. Four separate items. | Knight (CR 3), Wight (CR 3), Minotaur (CR 3) · 2% each | data only |
| Shield +1 | uncommon | Off hand | A shield that gives +3 armor class instead of +2. | Knight (CR 3), Ettin (CR 4) · 2% each | data only |
| Goggles of Night | uncommon | Head | See in the dark, in mines and at night. | Shadow Stalker (CR 2), Werewolf (CR 3) · 2% each | data only |
| Brooch of Shielding | uncommon | Neck | Halves force damage, such as Magic Missile. | Will-o'-Wisp (CR 2), Ghost (CR 4) · 2% each | data only |
| Wand of Magic Missiles | uncommon | Hand | Any class can use it. Casts Magic Missile three times a day without mana. | Cult Fanatic (CR 2), Green Hag (CR 3) · 2% each | needs code |
| Mithral Chain Shirt | rare | Chest | A chain shirt with +1 armor class at half the weight. | Brunhild in Ironpeak: 40 mithral ore and 50,000 gold | data only |
| Adamantine Breastplate | rare | Chest | Critical hits against you become normal hits. | Brunhild in Ironpeak: 40 adamantine ore and 100,000 gold | needs code |

Skipped by the user: Cloak of Displacement, Eyes of the Eagle.

## How it's built (the data keys)

All of it is data; `codex --validate` checks every key (`validation/magic_items.go`).

- **Item:** `counts_as_armor` on every wearable (chest/legs/head/offhand shields may be true). `base` names the
  mundane item it's made from (the trader-value cap is over the base's value: uncommon +3,000, rare +8,000,
  legendary 15,000, mythic 20,000). `casts` + `charges {max, refill: "dawn"}` on a held item: cast from the
  combat Use Item menu, no mana, any class (charges spent in the slot's `u`, the day in `d`). Tags `magic`,
  `drop-only`. `sprite` falls back to the base item's art until each gets its own.
- **Worn effect** (same id as the item), stats: `<ability>_set` (a floor), `armorless_ac` (only with nothing
  that counts as armor), `saving_throws`, `max_hp`/`max_mana` (raise the maximum, never heal), `light`,
  `darkvision`, `skill_*`, `combat_move`, `weight_capacity`, periodic `hp`/`mana`.
- **Its `combat_buff`:** `weapon_kinds` (item id, base id, a family such as bow/axe/sword, melee/ranged, or a
  tag) limits `attack_bonus`/`hit_bonus`/`hit_dice` to those weapons; `hit_vs` (monster types) limits only the
  dice; `crit_dice`/`crit_type`/`crit_heal`; `no_crits`; `hit_condition.chance` (percent); `resist`/`immune`.
- **Racial resistance** is engine (`effects.RaceResists`), in fights and the weather.
- **Drops:** `systems/magic-drops.json`, rolled on every kill apart from the loot table (`game/magic`).
- **Smith commissions:** Brunhild (`npcs/ironpeak/forgemistress.json`, "Mithral or adamantine?").

## The Dusthaven arena (idea, no plan yet)

The user wants it in the desert, not Goldenhaven, and as a player-against-player staking arena too, like
OSRS's Duel Arena. The Fighter quest and Defender wait for it. To solve first: a player can reload an old
save, so a loser could take a lost stake back.
