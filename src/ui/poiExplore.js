/**
 * POI Exploration UI
 *
 * Drives a discovered point-of-interest as a node walk over the scene. The
 * server holds the walk (cmd/server/api/game/poi.go); this module renders each
 * node into the shared on-scene speech box (ui/sceneSpeech) and posts the
 * player's choices back.
 *
 * The overlay pauses the world clock the same way combat does, so travel
 * progress holds while you explore and you return to the same spot on exit. A
 * monster node hands off to the combat UI (combat:started); on victory the
 * combat system calls resumeFromCombat() to reopen the walk where it left off.
 *
 * @module ui/poiExplore
 */

import { logger } from '../lib/logger.js';
import { gameAPI, announceQuestNews } from '../lib/api.js';
import { API_BASE_URL } from '../config/constants.js';
import { eventBus } from '../lib/events.js';
import { smoothClock } from '../systems/smoothClock.js';
import { refreshGameState } from '../state/gameState.js';
import { showMessage } from './messaging.js';
import { showSceneSpeech, hideSceneSpeech } from './sceneSpeech.js';
import { getNPCById } from '../state/staticData.js';
// Imported normally, not on demand: an on-demand chunk imports the game entry
// as "../game.js", but the page loads it as game.js?v=…, so the browser ran the
// whole game a second time (two music players, an empty second game state).
import { openLockpicking } from './lockpicking.js';
import { openFishing } from './fishing.js';
import { openMining } from './mining.js';

// refreshStats pulls fresh state and redraws the side panel. A refresh fills the
// cache first, so a later XP delta looks like "no change" and skips the redraw:
// the Moment of Silence's XP only showed after the next fight. Redraw here.
async function refreshStats() {
    await refreshGameState(true);
    window.updateCharacterDisplay?.();
}

// Discovered POIs in the current environment (id, name, position, …), cached for
// the travel-screen markers. Refreshed on entering a travel view and after a new
// discovery.
let _envPOIs = [];

/** Fetch the discovered POIs in the player's current environment. */
export async function loadEnvPOIs() {
    const { npub, saveID } = gameAPI;
    if (!npub || !saveID) {
        _envPOIs = [];
        return _envPOIs;
    }
    try {
        const resp = await fetch(`${API_BASE_URL}/poi/list?npub=${npub}&save_id=${saveID}`);
        const json = await resp.json();
        _envPOIs = resp.ok && json.success && Array.isArray(json.data) ? json.data : [];
    } catch (err) {
        logger.error('loadEnvPOIs error:', err);
        _envPOIs = [];
    }
    return _envPOIs;
}

/** The cached environment POI list (for the travel markers/buttons). */
export function getEnvPOIs() {
    return _envPOIs;
}

async function poiPost(path, body) {
    const resp = await fetch(`${API_BASE_URL}${path}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ npub: gameAPI.npub, save_id: gameAPI.saveID, ...body }),
    });
    return resp.json();
}

/** Enter a discovered POI and render its start node. */
export async function enterPOI(poiId) {
    const json = await poiPost('/poi/enter', { poi_id: poiId });
    if (!json.success) {
        showMessage(json.error ?? 'You cannot enter there.', 'error');
        return;
    }
    openOverlay();
    handleStepData(json.data);
}

/**
 * Quest-site entrances where the player stands (places that exist only for a
 * quest stage, like the sewers behind the tavern cellar). Not cached: they come
 * and go with quest progress.
 * @returns {Promise<Array<{quest_id,site_id,name,label,description}>>}
 */
export async function loadQuestSites() {
    const { npub, saveID } = gameAPI;
    if (!npub || !saveID) return [];
    try {
        const resp = await fetch(`${API_BASE_URL}/quest/sites?npub=${npub}&save_id=${saveID}`);
        const json = await resp.json();
        return resp.ok && json.success && Array.isArray(json.data) ? json.data : [];
    } catch (err) {
        logger.error('loadQuestSites error:', err);
        return [];
    }
}

/** Enter a quest site and render its start node. */
export async function enterQuestSite(questId, siteId) {
    const json = await poiPost('/quest/site/enter', { quest_id: questId, site_id: siteId });
    if (!json.success) {
        showMessage(json.error ?? 'There is no way in here.', 'error');
        return;
    }
    openOverlay();
    handleStepData(json.data);
}

/**
 * Open the overlay on a step the server already produced — used when an authored
 * encounter fires on the world tick (the walk is already active server-side, so
 * advances flow through /poi/advance exactly like a POI).
 * @param {Object} step - the encounter's start StepResult
 */
export function openFromStep(step) {
    if (!step) return;
    openOverlay();
    renderStep(step);
}

/** Advance the active walk to a node the player chose. */
async function advancePOI(next) {
    const json = await poiPost('/poi/advance', { next });
    if (!json.success) {
        showMessage(json.error ?? 'You cannot go that way.', 'error');
        return;
    }
    // A node may have changed HP / effects / inventory — pull fresh state so the
    // stats bar reflects it while the overlay stays open.
    await refreshStats();
    handleStepData(json.data);
}

// handleStepData processes a {step, combat_started?, combat?} payload: a monster
// node hands off to combat (overlay hides, clock stays paused), everything else
// renders the step.
function handleStepData(data) {
    // A step that finished a quest: its rewards screen waits for the walk to end.
    announceQuestNews(data);
    if (!data) {
        closeOverlay();
        return;
    }
    if (data.combat_started && data.combat) {
        hideOverlay();
        eventBus.emit('combat:started', data.combat);
        return;
    }
    if (data.death) {
        // The walk killed you: the walk is over server-side.
        hideOverlay();
        smoothClock.release('poi');
        const last = (data.step?.outcome ?? []).slice(-1)[0];
        eventBus.emit('player:died', { ...data.death, message: last });
        return;
    }
    renderStep(data.step);
}

function renderStep(step) {
    if (!step) {
        closeOverlay();
        return;
    }

    // Build the node's choices as in-box buttons (POI has no bottom strip to use).
    const buttons = [];
    if (Array.isArray(step.npcs) && step.npcs.length) {
        // Handed to someone who lives here (a merchant at her wagon): the walk
        // ends and the conversation opens where you stand.
        step.npcs.forEach((id) => {
            const name = getNPCById(id)?.name ?? id.replace(/-/g, ' ');
            buttons.push({ label: `Talk to ${name}`, onClick: () => talkTo(id) });
        });
    }
    if (Array.isArray(step.choices) && step.choices.length) {
        step.choices.forEach((ch) => {
            // A lock's "Pick the lock" plays the minigame instead of advancing,
            // a fishing spot's "Fish" opens the fishing window, and a seam's
            // "Work the face" opens the mining window.
            const onClick = ch.next.endsWith('#pick')
                ? () => pickInWalk(ch.next.slice(0, -'#pick'.length))
                : ch.next.endsWith('#fish')
                    ? () => fishInWalk(ch.next.slice(0, -'#fish'.length))
                    : ch.next.endsWith('#mine')
                        ? () => mineInWalk(ch.next.slice(0, -'#mine'.length))
                        : () => advancePOI(ch.next);
            buttons.push({ label: ch.label, onClick });
        });
    } else if (step.next) {
        buttons.push({ label: 'Continue', onClick: () => advancePOI(step.next) });
    } else {
        // Terminal (or a dead-end) — the walk is over server-side; just leave.
        buttons.push({ label: 'Leave', onClick: () => closeOverlay() });
    }

    async function talkTo(npcId) {
        await closeOverlay();
        const m = await import('./locationDisplay.js');
        m.talkToNPC(npcId);
    }

    showSceneSpeech({
        speaker: step.title || 'Exploring',
        icon: '🗺️',
        text: step.text || '',
        outcomes: step.outcome || [],
        buttons,
    });
}

// pickInWalk plays the lockpicking minigame on a lock node of the walk. The
// server moves the walk on when it ends (through the door, or back to the
// lock's choices) and sends that step back.
async function pickInWalk(node) {
    const r = await openLockpicking({ kind: 'poi', node });
    if (r.status === 'refused') {
        showMessage(r.message || "You can't pick that.", 'error');
        return;
    }
    await refreshStats();
    if (r.data?.step) renderStep(r.data.step);
}

// fishInWalk opens the fishing window at a fishing node of the walk. When the
// player stops, the server re-presents the node; something nasty on the line
// hands off to combat (the walk resumes at the water after the fight).
async function fishInWalk(node) {
    const r = await openFishing({ kind: 'poi', node });
    if (r.status === 'refused') {
        showMessage(r.message || "You can't fish here.", 'error');
        return;
    }
    if (r.data?.combat_started) {
        hideOverlay();
        return;
    }
    await refreshStats();
    if (r.data?.step) renderStep(r.data.step);
    else advancePOI(node + '#fish'); // left without casting: show the node again
}

// mineInWalk works a rock face at a mine node of the walk. When the face ends
// the server re-presents the node (faces left today) and sends that step back.
async function mineInWalk(node) {
    const r = await openMining({ node });
    if (r.status === 'refused') {
        showMessage(r.message || "You can't work that rock.", 'error');
        return;
    }
    await refreshStats();
    if (r.data?.death) {
        // A cave-in killed you: the walk is over server-side.
        hideOverlay();
        smoothClock.release('poi');
        eventBus.emit('player:died', { ...r.data.death, message: (r.data.lines ?? []).slice(-1)[0] });
        return;
    }
    if (r.data?.step) renderStep(r.data.step);
    else advancePOI(node + '#mine'); // stepped back before a move: show the face again
}

// ─── overlay open/close (clock pause mirrors combat) ────────────────────────────

function openOverlay() {
    smoothClock.hold('poi'); // freeze the world while exploring → travel progress holds
}

// hideOverlay tucks the speech box away WITHOUT resuming the clock — used when
// handing off to combat (the fight keeps the world frozen).
function hideOverlay() {
    hideSceneSpeech();
}

/** A fight ended the walk (you ran, or it got away): close it if it was open. */
export async function walkEndedByCombat() {
    if (smoothClock.holds?.has('poi')) await closeOverlay();
}

async function closeOverlay() {
    hideSceneSpeech();
    smoothClock.release('poi'); // back to the player's play/pause choice
    await refreshStats();
    // Re-render the scene we returned to so the travel markers/progress refresh.
    try {
        const m = await import('./locationDisplay.js');
        await m.displayCurrentLocation?.();
    } catch (err) {
        logger.error('post-POI location refresh failed:', err);
    }
}

/**
 * Reopen the walk after a POI fight ends in victory. Called by the combat system
 * with the resumed step. A chained monster node (step.combat set) re-enters
 * combat by fetching the live combat state.
 * @param {Object} step - the resumed POI StepResult
 */
export async function resumeFromCombat(step) {
    if (!step) return;
    if (step.combat) {
        // The resume node started another fight server-side; pull its state and
        // drop back into combat rather than the overlay.
        try {
            const resp = await fetch(
                `${API_BASE_URL}/combat/state?npub=${encodeURIComponent(gameAPI.npub)}&save_id=${encodeURIComponent(gameAPI.saveID)}`
            );
            const cs = await resp.json();
            if (resp.ok && cs.phase) {
                eventBus.emit('combat:started', cs);
                return;
            }
        } catch (err) {
            logger.error('resumeFromCombat: combat re-entry failed:', err);
        }
    }
    openOverlay();
    renderStep(step);
}
