# Sound effects (workshop)

Status: **planned** (2026-12-19), nothing built. The decisions are below, then the plan. Today the game has music only (`musicSystem.js`,
`www/res/aud`). There are no sound effects, and the combat log is plain text.

## The sound: Game Boy Color / Game Boy Advance era

The user's call (2026-12-07): retro, GBC/GBA-style effects, to match the pixel art.

- **The GBC sound:** two square-wave channels, one short wave channel, and one noise channel.
  Blips, chirps and noise bursts, a "Pokémon Red/Gold" feel. Hits are noise thumps and magic is a
  pitch sweep.
- **The GBA sound:** the same chip channels plus two channels of crunchy low-rate samples (8-bit,
  ~13 kHz). Real recordings, made gritty, like the Golden Sun and Minish Cap feel.
- **Proposed mix:** mostly GBC-style synthesized sounds, plus GBA-style crunched samples where a
  synth sounds thin, like monster cries, a roar or a crowd.

### Where the sounds come from

1. **Synthesize our own (recommended for most).** sfxr-style generation: each sound is a small
   set of numbers (wave, pitch, slide, envelope, noise).
   - We own every sound outright, so there are no licenses to track.
   - The numbers live in `game-data/systems/sfx.json`, the source of truth like everything else.
     `codex --migrate` renders them to small `.wav`/`.ogg` files in `www/res/sfx/` (generated, the
     same way fish and gems are). Tweaking a sound is editing a number.
   - Later, a **codex sound editor page** could let you audition and tune each one with sliders.
2. **CC0 retro packs** for the GBA-style samples. OpenGameArt and Kenney have CC0 retro and
   8-bit packs. Check each pack's license and get the user's OK before downloading anything.
   `sfx.json` records the source and license per file.
3. **Crunch real samples ourselves:** take a CC0 recording and downsample it to 8-bit, ~13 kHz.
   codex can do that at render time too.

## How it hooks in (one system for everything)

- **The server says what happened.** Every action response gets a short list of sound cues next to
  the log: `"sfx": ["swing", "hit-slash", "crit"]`. The server already knows the outcome, so the
  browser never guesses from log text, and party fights send everyone the same cues.
- **`src/systems/sfxSystem.js`** maps each cue to a sound and plays it through the Web Audio API:
  - sounds can overlap;
  - a little random pitch, so ten hits in a row don't sound identical;
  - files load lazily (combat sounds on the first fight);
  - phones need a first tap before audio can play.
- **Settings:** an SFX volume slider and a mute, separate from music, saved in the browser (not the
  save file). Later, per-group toggles (UI blips off, ambience off).
- **Validation:** every cue the server can send has a sound, and every sound has a source and license.

## The full possible scope

| # | Area | Sounds (examples) | Count | Notes |
|---|---|---|---|---|
| A | **Combat** | swing/miss, hit by damage type (slash, pierce, bludgeon), bow/crossbow shot, crit, blocked, spell cast + impact by element (fire, cold, lightning, necrotic, radiant, acid/poison, force), heal, buff, debuff/condition, potion gulp, rage roar, ki strike, sneak attack, creature hurt/death by kind (beast, undead, humanoid, other), your-turn chime, flee, victory jingle, defeat jingle, ally down | ~30 | The heart of it. Needs server cues on combat steps. |
| B | **Progress jingles** | level up, quest accepted, quest step done, quest complete, badge earned, place discovered, save kept | ~7 | Short GBC jingles. The biggest "feel" win per sound. |
| C | **Items + money** | coins (buy/sell), item pickup, drop, equip, unequip, eat, drink, error buzz (can't do that), item breaks | ~9 | Every inventory action. |
| D | **Minigames** | fishing (cast, bite, reel tick, line snap, catch), mining (pick swing, crack, gem ping, rockfall), lock-picking (pick click, pin set, pick breaks), jeweller's wheel, enchant shimmer, cooking sizzle, campfire | ~17 | Each minigame already has distinct moments. |
| E | **World + travel** | door/enter building, travel start, arrive, inn bed (sleep), waystone and Homeward Stone teleport, night bell, show applause | ~8 | |
| F | **UI** | menu open/close, tab switch, button blip, hover tick, notification, chat message, whisper | ~7 | Must stay quiet; easy to overdo. |
| G | **Survival** | stomach growl, shiver (cold), heat, fatigue sigh, overloaded | ~5 | Mostly warnings. |
| H | **Ambience loops** | wind, rain, town crowd, tavern, cave drip, forest, marsh, night insects | ~8 loops | Biggest files, and the hardest to make sound right in chip style. |

About **90 sounds** for everything, plus the engine, settings and server cues.

## Proposed first pass

**The engine + A (combat) + B (progress jingles) + the error buzz and coins from C.** About 40 sounds.

- Combat is what was asked for, and it's where sound adds the most: hits, crits and spells read faster by ear.
- The jingles are cheap and make every level-up and quest feel bigger.
- The engine, settings, server cues and validator get built once and carry every later pass.
- **Later passes:** C and D (items + minigames), then E–G, with H (ambience) last, if ever.

## Decided (2026-12-07)

- **Synthesize** the sounds (sfxr-style numbers in `sfx.json`, rendered by codex). No packs for now.
- **First pass: combat + progress jingles**, after a planning pass.
- **Creature cries: one per kind** (beast, undead, humanoid, other, ...), not per monster.
- **SFX on by default** at a medium volume.

## Built (2026-12-20, unplaytested, uncommitted)

All 51 sounds approved over 8 listening rounds (artifact "Pubkey Quest: sound effects, final set") and wired in.
Where the build differs from the plan below:

- **Sounds:** 51, not 46. Added `drink-water` (waterskin), and four fight-music tiers `music-fight-easy|fair|tough|deadly`
  (takes a/b; easy = trivial or easy, by `cs.Difficulty`). Sound kinds beyond synth/tune/layers: `noise`, `voice`
  (formant), `ring` (struck metal), `sample` (a CC0 recording in `game-data/sfx-samples/`, with its source page),
  `variants` (takes, files `<id>.<take>.wav`), `repeat` (heal: one chime per 5 HP), per-sound `bits: 16`.
- **Recordings (all CC0, OpenGameArt):** hurt-sound-effects, male-gruntyelling-sounds, rpg-sound-pack, orc voice
  (node/153625), Steampunk Fantasy Voices, Tiny creatures sounds (node/172354). Hurt, coins, drink, drink-water and
  cry-humanoid use them.
- **Cue grammar:** `id[.take][:amount][@member]`. `.take` is a take or a kind (the client plays a random take whose
  name starts with `<kind>-`): `fight-start.<environment type|underground|urban>`, `cry-other.<creature type>`,
  `cry-humanoid.<warrior|caster|brute|small|beastfolk>` (`sfx.CryFor`; shapechangers use cry-beast).
- **Progress jingles are read off response fields by the client** (`sfxSystem.cuesFromResponse`: level_up,
  quests_completed/advanced, quest_accepted, poi_discovered, newly_discovered, badges_earned), not sent as cues, so the
  quest/save/POI handlers didn't change. `save-kept`, `coins` and `quest-accepted` are played by the client at the
  spot that already reports them; `error` plays on any refused action or combat error.
- **Server cues out of a fight:** `GameActionResponse.SFX` (an out-of-combat cast, a potion, the waterskin).
- **Combat:** `buildStateResponse` returns `sfx` (indexes `new_log`) and, in party fights, `log_sfx` (indexes `log`,
  since party clients slice the shared log themselves).
- **Music:** `musicSystem.startFightMusic`/`endFightMusic` cross-fade to the tier's track when a fight opens and back
  once the last log line has played; a jingle ducks the music (`sfx:duck`).
- **Not built:** the debug console's "Sounds" list.

## Built: footsteps and fishing (2026-12-29, unplaytested, uncommitted)

15 more sounds, approved over 2 rounds (artifact "Pubkey Quest: fishing and footstep sounds"), all synth.

- **Footsteps** (client, `combatSystem.js` → Footsteps): `step-grass|dirt|sand|stone|water|deep|wood`, one per
  square a token moves. The cell's terrain picks first (water, deep water; rough ground sounds like grass), else the
  battlefield's floor: forest/grassland grass; default/mountain/hill/swamp dirt; desert/coast/arctic sand;
  street/urban/cellar stone; interior wood. Caltrops, cover and the rest sound like their floor. Monster steps ride
  the grid animation (`_ms` cadence, so they follow the fight speed); your steps play from `doMoveToCell` at
  `_ms(300)`; party members' when a poll shows them moved. Others play at gain 0.6, and only one footfall plays per
  90 ms however many tokens move. `play(cue, { gain })` takes the gain.
- **Fishing** (server, `api/game/fishing_sfx.go`): each cue rides the `fish_*` response that shows it (`SFX`), so a
  bite or an escape is never early: cast + plop (rod casts and recasts), bob (float twitches), bite (float dives),
  reel (hooked, Reel, Give line), land (a catch or a find; Quick fish and the net too), snap + escape (the line
  parts), escape (any other getaway). The client plays a response's fishing cues one after another
  (`sfxSystem.playInTurn`) and loads the `fishing` group when the window opens.

## Plan (2026-12-19, approved)

### 1. First-pass cues (46)

A cue id is what the server sends and also the sound's key in `sfx.json`, so there is no mapping layer.
"Line" means the cue rides a combat log line and plays when that line appears in the staggered log.

**Weapons (7)**

| Cue | Trigger (server) |
|---|---|
| `miss` | any attack roll that misses (player, monster, opportunity, readied) |
| `shot` | a ranged or thrown attack is loosed, before its hit or miss |
| `hit-slash` / `hit-pierce` / `hit-bludgeon` | an attack hits; picked by `combat.WeaponDamageType` or the monster action's damage type |
| `crit` | a natural 20, layered on the hit |
| `resist` | resistance or immunity cuts the damage ("the blow glances off") |

**You (4)**: a cue marked `@id` is heard only by that party member (see §3).

| Cue | Trigger |
|---|---|
| `hurt@id` | you take damage (`applyDamageToPlayer`) |
| `down@id` | you drop to 0 HP |
| `save-ok` / `save-fail` | any saving throw *you* roll: death saves, conditions, spell saves against you |

**Spells and effects (12)**

| Cue | Trigger |
|---|---|
| `cast` | every spell or scroll cast (a rising sweep) |
| `spell-fire`, `spell-cold`, `spell-lightning`, `spell-acid`, `spell-necrotic`, `spell-radiant`, `spell-force` | a spell's damage lands. acid+poison → `spell-acid`; force+thunder+psychic → `spell-force`; a physical-type spell → `hit-*` (`sfx.ForDamage`) |
| `spell-fizzle` | a spell misses, or the target resists it entirely |
| `heal` | HP restored: spell, potion, `HealMember`, getting up from death saves |
| `buff` | a buff, temp HP or cure lands on you or an ally |
| `condition` | a condition lands on anyone (poisoned, frightened, prone, …) |

**Items and abilities (4)**: `drink` (potion or drink in a fight); `rage` (Rage starts); `ki` (any ki
ability, e.g. Flurry of Blows); `sneak-attack` (the Sneak Attack rider in `applyPlayerDamageRiders`).

**Creatures (5)**: `cry-beast`, `cry-humanoid`, `cry-undead`, `cry-monstrosity`, `cry-other` (plant, elemental,
giant, fey, ooze, dragon, construct, aberration: 13 monsters today). The cry plays when the fight opens (the
first foe's kind) and when a monster dies. `sfx.CryFor(creatureType)` maps the type. A sixth kind can be split
out of `other` later without touching the server.

**Fight flow (5)**

| Cue | Trigger |
|---|---|
| `fight-start` | the opening line (`encounterOpeningLine`) |
| `flee` | an escape succeeds (`escapeFight`) |
| `victory` | the line that sets `Phase = "loot"` with every foe down (`checkVictory`) |
| `defeat` | the line that sets `Phase = "defeat"` |
| `your-turn` | party fights only: the client plays it when `your_turn` flips to true (a server field). Solo fights skip it, because it is always your turn once the log finishes |

**Progress jingles (7)**: these are response-level, not tied to a line.

| Cue | Trigger |
|---|---|
| `level-up` | your level from XP went up during the request (any XP source) |
| `quest-accepted` | `quest_dialogue.go`, where it sets `quest_accepted` |
| `quest-step` | `questNews` → `quests_advanced` |
| `quest-complete` | `questNews` → `quests_completed` |
| `badge` | a kept save earned badges (`badges_earned` in `session.go` and `api/relay_saves.go`) |
| `discover` | `poi_discovered` (`maybeDiscoverPOIs`, `maybeNoticeCityPOI`) or a travel arrival's `newly_discovered` |
| `save-kept` | a deliberate save succeeds |

**From pass C (2)**: `coins` (a successful buy or sell, `handleBuyFromShop` / `handleSellToShop`); `error` (a
player action refused: `Success: false` from the action runner, or a combat 400).

The total is 46. It could shrink to about 40 by merging `ki` into `buff` and `shot` into `miss`, but I'd keep
them, because each is cheap.

### 2. `sfx.json` and the codex renderer

**Schema** (`game-data/systems/sfx.json`, types in `types/sfx.go`):

```json
{
  "version": 1,
  "format":   { "rate": 22050, "bits": 8 },
  "defaults": { "volume": 0.6, "jitter": 0.05 },
  "sounds": {
    "hit-slash": {
      "group": "combat", "volume": 0.7, "jitter": 0.06, "seed": 11,
      "synth": { "wave_type": 3, "p_base_freq": 0.42, "p_freq_ramp": -0.3,
                 "p_env_attack": 0, "p_env_sustain": 0.05, "p_env_punch": 0.5, "p_env_decay": 0.2,
                 "p_lpf_freq": 0.8, "p_hpf_freq": 0.1 }
    },
    "crit": {
      "group": "combat",
      "layers": [ { "sound": "hit-slash" },
                  { "delay": 0.03, "synth": { "wave_type": 0, "p_base_freq": 0.6, "p_arp_mod": 0.4, "…": 0 } } ]
    },
    "level-up": {
      "group": "jingle", "priority": 100, "duck": true,
      "tune": { "bpm": 200, "voices": [
        { "wave": "square", "duty": 0.5,  "notes": "C5/8 E5/8 G5/8 C6/4." },
        { "wave": "square", "duty": 0.25, "notes": "G4/8 C5/8 E5/8 G5/4." } ] }
    }
  }
}
```

- Each sound is exactly one of three shapes:
  - `synth`: sfxr parameters, using **jsfxr's own names and 0–1 ranges**. A sound can be roughed out in a
    jsfxr page and its numbers pasted in, until codex has its own audition page.
  - `tune`: GBC-style notes on up to two pulse voices plus an optional noise voice, for jingles.
  - `layers`: other sounds or inline synths, offset by `delay` seconds.
- `seed` fixes the noise, so a render is byte-for-byte repeatable.
- `group` drives lazy loading (`combat`, `jingle`, `ui`). `priority` and `duck` are for jingles: a jingle
  dips the music while it plays.
- `source` defaults to `"synth"` and `license` to `"own"`. Both are recorded so a later CC0 pack can sit beside the
  synths.

**Renderer**: a new package `cmd/codex/sfx/`:

- `synth.go`: our own Go implementation of the sfxr synthesis loop (square, saw, sine, noise; envelope, slide,
  vibrato, arpeggio, duty sweep, phaser, low-pass and high-pass filters, repeat), sampled at `format.rate`.
- `tune.go`: a note parser and sequencer: pulse waves with duty, a short attack and release on each note, and
  a noise voice for drums.
- `wav.go`: a mono PCM WAV writer, 8-bit unsigned at 22.05 kHz, using stdlib `encoding/binary` only. **No OGG**:
  there is no solid pure-Go Vorbis encoder. At 8-bit a 0.3 s sound is about 7 KB, so all 46 come to under
  0.5 MB, and every browser's `decodeAudioData` reads WAV. The 8-bit render is also the crunch we want.
- `render.go`: `Render(cfg) → map[id][]byte`, then writes `www/res/sfx/<id>.wav` and
  `www/res/sfx/manifest.json` (id → file, volume, jitter, group, priority, duck, and a content hash for
  cache-busting). It removes any `.wav` that no longer has a sound.
- **Hooks:**
  - `--migrate` calls it next to `generateFishItems` in `migrateSystemData`.
  - A new `--render-sfx` flag renders only the sounds, for fast tuning: edit a number, re-render, play the
    `.wav`.
- **The rendered files are committed** (`www/res/` is in git, and the deploy jobs copy only `www/dist` and
  `game.db`). This avoids any workflow change for Tech & Ops.

**Validation** (`cmd/codex/validation/sfx.go`, run by `--validate`):

1. Every cue id in `cmd/server/game/sfx/cues.go` (the server's full list, plus client-only `your-turn`) has a
   sound, and every sound is either a cue or used by a `layers` entry.
2. Every `ForDamage` and `CryFor` result is a known cue.
3. Every sound is exactly one shape; `synth` parameters are in range; notes parse; `layers` refer to existing
   sounds without cycles.
4. Every sound has a `source` and a `license`.
5. **Stale check:** it renders in memory and compares with `www/res/sfx/`. If they differ: "sfx out of date:
   run `codex --render-sfx`". This catches a `sfx.json` edit committed without its renders.

### 3. Server cues

**The new package `cmd/server/game/sfx/`** (server side, no rendering):

- `cues.go`: the cue id constants and the list the validator reads.
- `ForDamage(dtype)` and `CryFor(creatureType)`.
- `Tag(line, cues...) string`: appends each cue to the log line behind an ASCII record separator (`\x1e`).
- `For(cue, memberID) string`: makes a cue only that member hears (`hurt@<id>`).
- `Split(line) (text, cues)`.

**Why tag the line itself:** the engine builds `[]string` logs through dozens of helpers, and handlers append,
prepend and auto-end turns in about 20 places. A cue that travels inside its own line stays aligned through
all of that with no plumbing changes. The client also staggers the log, so line alignment is what makes a hit
sound land on the hit. `ActiveCombat` is memory-only (`json:"-"`), and **every combat log reaches a client
through one function, `buildStateResponse`** (combat.go), which strips the tags from `Log` and `NewLog` and
returns:

```json
"sfx": [ { "line": 2, "id": "hit-slash" }, { "line": 2, "id": "crit" }, { "line": 5, "id": "hurt" } ]
```

`line` indexes `new_log`. An `@id` cue is kept for that viewer only (`combat.Actor(cs).ID`) and dropped for
everyone else. Party members pick up others' cues through the `?since=` catch-up already in
`GetCombatStateHandler`, with no extra work.

**Where the tags go** (all in `cmd/server/game/combat/` unless noted):

| Function | Cues |
|---|---|
| `playerAttack` (combat.go): `outcomeLine` / `formatDamage` lines | `shot`, `miss`, `hit-*`, `crit`, `resist` |
| `executePlayerOA`, `executeReadiedAttack`, `throw.go` | same as above |
| `ApplyMonsterAction` (ai.go) | `miss` / `hit-*` / `crit` on a monster's attack line |
| `applyDamageToPlayer` | `hurt@id`; `down@id` on dropping to 0; `defeat` where it sets `Phase = "defeat"` |
| `resolveDeathSaveRoll` / `reviveFromDeathSave` | `save-ok` / `save-fail`; `heal` on getting up |
| `TickCreatureConditions`, `applySpellCondition` | `save-ok` / `save-fail` on your saves; `condition` when one lands |
| `ProcessPlayerCast` / `castConsequences` (cast.go) | `cast`, then `spell-*` / `hit-*` / `spell-fizzle` / `heal` / `buff` |
| `ProcessPlayerUseItem` / `processScrollUse` | `drink`; scrolls as `cast` |
| `useAbility` (abilities.go) | `rage`, `ki`; other self-buff abilities `buff` |
| `applyPlayerDamageRiders` | `sneak-attack` |
| `HealMember` (party_actions.go) | `heal` |
| `handleMonsterKill` / `killRewards` | `cry-<kind>` |
| `checkVictory`; `escapeFight`; `ProcessPartyRetreat` | `victory`; `flee`; `flee` |
| `StartPartyEncounter` (combat.go, opening line) | `fight-start`, `cry-<kind>` of the first foe |

- **`game/spells/cast.go` never tags text**, because it also runs outside fights. It adds `Cues []string` to
  `CastResult`, and `game/combat` tags the line.
- An out-of-combat cast returns the same cues in the action response, so healing outside a fight gets its
  sound for free.

**Progress and other responses**

- `types.GameActionResponse` gains `SFX []string \`json:"sfx,omitempty"\``. The other handlers (shop, save,
  spells, POI, combat end) add an `"sfx"` key to their own maps through one helper, `addCues`.
- **`questNews` (`api/game/quest_news.go`) is the funnel** that all 9 progress paths already call with a
  before-snapshot:
  - `session.QuestMarks` gains `Level`, set in `markQuests` from XP;
  - `questNews` adds `level-up` when the level rose, `quest-complete` for `done`, and `quest-step` for
    `advanced`;
  - `questNewsFields` carries the cues through.
- `quest-accepted`: `quest_dialogue.go` where it sets `quest_accepted`.
- `discover`: next to `response.Data["poi_discovered"]` in `actions.go` (both sites) and the travel arrival's
  `newly_discovered`.
- `badge` and `save-kept`: the save handler in `session.go` and `api/relay_saves.go`.
- `coins`: `handleBuyFromShop` / `handleSellToShop` on success.
- `error`:
  - in `GameActionHandler`, when a response is `Success: false` and carries no other cue;
  - `writeCombatError` adds `"sfx": ["error"]`.
- `CombatEndResponse` gains `SFX`. The victory and defeat jingles have already played on their log lines, so
  this carries only `level-up` and quest cues.

**Tests** (`tests/` and alongside the existing combat tests):

- `Split`/`Tag` round-trip.
- A tagged line never reaches a client: scan `buildStateResponse` output and an action-runner response for
  `\x1e`.
- An `@id` cue is filtered per viewer.
- A hit produces `hit-*` at the right `line`.
- `questNews` emits `level-up` across a level boundary.

### 4. Client: `src/systems/sfxSystem.js` and settings

**Engine**

- **Unlock:** one `AudioContext`, created on the first `pointerdown`/`keydown` (phones require a gesture), and
  `resume()`d if the browser suspended it. Before that, cues are dropped, not queued: a late burst of sounds is
  worse than none.
- **Lazy load:** `/res/sfx/manifest.json` is fetched on the first play. The `jingle` group loads on unlock
  (small); the `combat` group loads when a fight opens or resumes (`combatSystem`'s start/state paths). A cue
  whose buffer isn't ready is skipped, and loading starts.
- **`play(id)`:**
  - a `BufferSourceNode` → per-sound gain → master gain;
  - `playbackRate = 1 ± jitter` (random each time);
  - at most 8 voices;
  - the same id re-fired within 40 ms is dropped (area spells hitting five goblins).
- **`playCues(list)`** for responses outside combat: of several jingles only the highest `priority` plays (two
  jingles on top of each other sound broken); other cues play normally. A `duck` jingle asks `musicSystem` for
  a new `duckMusic(ms)`, which dips the music to about 30% and fades it back.
- **`playLineCues(cues)`**: `combatSystem`'s `_appendLogEntriesStaggered` calls it when line *n* emits. On a
  resume (the instant log dump) nothing plays.
- **Wiring:**
  - `announceQuestNews` in `src/lib/api.js` is already the spot that game actions, the shop, spells and saves
    all pass through, so `playCues(data.sfx)` goes next to it;
  - `combatPost` error responses play their `sfx`;
  - party fights play `your-turn` on the `your_turn` false→true edge.

**Settings** (`www/views/game/tabs/settings.html`, a new "Sound" box after "Combat")

- An **SFX volume** slider, 0–100, default **50** ("medium"), and a **Mute sound effects** checkbox.
  `window.setSfxVolume` and `window.setSfxMuted` are wired in `src/entries/game.js` like `setCombatSpeed`.
- Stored in `localStorage` as `sfxVolume` and `sfxMuted`, next to `musicVolume` (`musicSystem.js`), and never in
  the save.
- Changing the slider plays a short blip at the new level.
- In debug mode the 🐛 console gets a "Sounds" list that plays any cue, for tuning in the game.

### 5. Slice order

1. **Renderer + data:**
   - `types/sfx.go`, `cmd/codex/sfx/` (synth, tune, wav, render);
   - `--render-sfx` and the `--migrate` hook;
   - first-draft numbers for all 46 sounds in `sfx.json`, with the rendered `www/res/sfx/`;
   - tests: deterministic bytes, WAV header.
   - *The user can listen to the `.wav` files here and steer the sound before anything is wired.*
2. **Cue list + validator:** `cmd/server/game/sfx/` (constants, `ForDamage`, `CryFor`, `Tag`/`Split`/`For`),
   and `validation/sfx.go` with the stale check.
3. **Client engine + settings:** `sfxSystem.js`, the Sound box, `duckMusic`, the debug "Sounds" list. Sounds
   are playable by hand, and nothing is triggered yet.
4. **Combat cues:** the `buildStateResponse` strip and the `sfx` field, the tags in the engine functions above,
   `CastResult.Cues`, the stager hook, and the leak and position tests. *This is the big one; playtest a few
   fights.*
5. **Progress, coins and error:** `GameActionResponse.SFX`, the `questNews` level and quest cues, accept,
   discover, badge, save, shop, error, and `playCues` in `api.js`.
6. **Tuning + ship:**
   - a listening pass with the user (numbers only);
   - a `www/res/updates.json` entry;
   - the roadmap line;
   - a CLAUDE.md gotcha: cues ride log lines and only `buildStateResponse` strips them.

Each slice is its own commit, on the user's go.

**Later:** a codex audition page (sliders and play, writing `sfx.json`), then passes C/D, E–G, and H, each one
adding cue constants, their sounds and their triggers, with the validator keeping them in step.
