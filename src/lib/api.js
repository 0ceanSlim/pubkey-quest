/**
 * Game API Client - Go-First Architecture
 *
 * All game state lives in Go memory.
 * JavaScript only sends actions and renders responses.
 *
 * @module lib/api
 */

import { logger } from './logger.js';
import { requireSigner } from '../systems/millLogin.js';
import { eventBus } from './events.js';
import { API_BASE_URL } from '../config/constants.js';
import { handleWorldHandoff } from '../systems/worldHandoff.js';
import { play as playSfx, playCues, cuesFromResponse } from '../systems/sfxSystem.js';

/**
 * A quest finished or moved on (quests_completed / quests_advanced on a
 * response): say so (a finished quest gets its rewards screen), and refresh the
 * tracker and the journal now rather than on the next full reload. Game actions, the shop, preparing a spell and
 * saving all carry it.
 * @param {object} data - the response (or its data) carrying the quest news
 */
export function announceQuestNews(data, extraCues = []) {
    playCues([...extraCues, ...cuesFromResponse(data)]);
    const done = data?.quests_completed ?? [];
    const moved = data?.quests_advanced ?? [];
    const turnedIn = data?.turned_in; // a turn-in: the giver's closing line
    for (const q of done) {
        window.showMessage?.(`📜 Quest complete: ${q.name}`, 'success');
        const entry = turnedIn?.id === q.id ? { ...q, closing: turnedIn.closing, speaker: turnedIn.speaker } : q;
        window.showQuestComplete?.(entry); // the rewards screen (ui/questComplete.js)
    }
    if (done.length || moved.length) {
        window.updateQuestTracker?.();
        window.questDisplay?.loadQuestLog?.();
    }
}

class GameAPI {
    constructor() {
        this.npub = null;
        this.saveID = null;
        this.initialized = false;
    }

    /**
     * Initialize the API with user session
     * @param {string} npub - User's Nostr public key
     * @param {string} saveID - Save file ID
     */
    init(npub, saveID) {
        this.npub = npub;
        this.saveID = saveID;
        this.initialized = true;
        logger.info('Game API initialized:', { npub, saveID });
    }

    /**
     * Check if initialized
     * @throws {Error} If API not initialized
     */
    ensureInitialized() {
        if (!this.initialized) {
            throw new Error('Game API not initialized. Call init() first.');
        }
    }

    /**
     * Send a game action to the backend
     * @param {string} actionType - Type of action
     * @param {Object} params - Action parameters
     * @returns {Promise<Object>} Action result with updated state
     */
    async sendAction(actionType, params = {}) {
        this.ensureInitialized();

        logger.debug(`Sending action: ${actionType}`, params);

        try {
            const response = await fetch(`${API_BASE_URL}/game/action`, {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify({
                    npub: this.npub,
                    save_id: this.saveID,
                    action: {
                        type: actionType,
                        params: params
                    }
                })
            });

            if (!response.ok) {
                throw new Error(`Action failed: ${response.status}`);
            }

            const result = await response.json();

            if (!result.success) {
                // Surface the server's human-readable reason. Handlers put the
                // explanation in `message` (e.g. "Head to your rented room to
                // sleep."); fall back to `error`, then a generic string.
                playSfx('error');
                throw new Error(result.error || result.message || 'Action failed');
            }

            logger.info(`Action completed: ${actionType}`, result.message);

            // Every action response carries the server's play/pause state.
            if (typeof result.data?.clock_running === 'boolean') {
                eventBus.emit('clock:running', result.data.clock_running);
            }
            // A town pier where you stand (the Fish button).
            if (result.data && 'fishing_spot' in result.data) {
                eventBus.emit('fishing:spot', result.data.fishing_spot);
            }
            announceQuestNews(result.data, result.sfx ?? []);
            // Death outside a fight (starving, a hazard on the road): the server
            // already woke the player in town; offer the last save instead.
            if (result.data?.death) {
                eventBus.emit('player:died', { ...result.data.death, message: result.message });
            }

            // Any action can award XP; surface a level-up moment generically so
            // every XP source (shows, quests, …) shows it without bespoke wiring.
            if (result.data?.level_up?.leveled && typeof window !== 'undefined') {
                window.showLevelUpModal?.(result.data.level_up);
            }

            // Same reasoning for the world interrupting you: the server can start
            // a fight or an encounter on the back of ANY action (walking into a
            // district, entering a tavern, a world tick), and it has already
            // committed that state server-side. Handing off here means every
            // trigger path shows up, instead of only the ones a given caller
            // remembered to check — a district pickpocket and a tavern brawler
            // used to fire invisibly and strand the session mid-encounter.
            result.handledWorldHandoff = handleWorldHandoff(result.data);

            // Return the updated state
            return result;

        } catch (error) {
            logger.error(`Action failed: ${actionType}`, error);
            throw error;
        }
    }

    /**
     * Fetch current game state from backend
     * @returns {Promise<Object>} Current game state
     */
    async getState() {
        this.ensureInitialized();

        try {
            const response = await fetch(
                `${API_BASE_URL}/game/state?npub=${this.npub}&save_id=${this.saveID}`
            );

            if (!response.ok) {
                throw new Error(`Failed to fetch state: ${response.status}`);
            }

            const result = await response.json();

            if (!result.success) {
                throw new Error('Failed to fetch state');
            }

            return result.state;

        } catch (error) {
            logger.error('Failed to fetch game state:', error);
            throw error;
        }
    }

    /**
     * Save game to disk (manual save)
     * @returns {Promise<boolean>} Success status
     */
    async saveGame() {
        this.ensureInitialized();

        logger.info('Saving game to disk...');

        try {
            const response = await fetch(`${API_BASE_URL}/session/save`, {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify({
                    npub: this.npub,
                    save_id: this.saveID
                })
            });

            if (!response.ok) {
                throw new Error(`Save failed: ${response.status}`);
            }

            const result = await response.json();

            if (!result.success) {
                throw new Error(result.message || 'Save failed');
            }

            // Relay saves: the server handed back the save event to sign. A
            // save only counts once it's signed and a relay has stored it.
            if (result.sign) {
                const signer = await requireSigner('to save');
                let signed;
                try {
                    signed = await signer.signEvent(result.sign);
                } catch (err) {
                    throw new Error(`Save not signed: ${err?.message || 'cancelled'}`);
                }
                const pub = await fetch(`${API_BASE_URL}/saves/publish`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ npub: this.npub, save_id: this.saveID, event: signed }),
                });
                const out = await pub.json().catch(() => ({}));
                if (!pub.ok || !out.success) {
                    throw new Error(out.error || `Save not stored (${pub.status})`);
                }
                logger.info(`Signed save stored on ${out.relays?.length ?? 0} relay(s)`);
                announceQuestNews({ ...result, badges_earned: out.badges_earned }, ['save-kept']);
                window.showBadgesEarned?.(out.badges_earned);
                return true;
            }

            announceQuestNews(result, ['save-kept']);
            window.showBadgesEarned?.(result.badges_earned);
            logger.info('Game saved to disk');
            return true;

        } catch (error) {
            logger.error('Save failed:', error);
            throw error;
        }
    }

    /**
     * Fetch the level-up progression guide (1→20) for the current character.
     * @returns {Promise<Object>} { class, current_level, xp_current, xp_to_next, levels[] }
     */
    async getLevelGuide() {
        this.ensureInitialized();

        const response = await fetch(
            `${API_BASE_URL}/progression/guide?npub=${this.npub}&save_id=${this.saveID}`
        );
        if (!response.ok) {
            throw new Error(`Failed to fetch level guide: ${response.status}`);
        }
        const result = await response.json();
        if (!result.success) {
            throw new Error('Failed to fetch level guide');
        }
        return result;
    }

    /**
     * Fetch the character's ability-point allocation state.
     * @returns {Promise<Object>} { unspent, cap, scores }
     */
    async getAbilityPoints() {
        this.ensureInitialized();

        const response = await fetch(
            `${API_BASE_URL}/progression/ability-points?npub=${this.npub}&save_id=${this.saveID}`
        );
        if (!response.ok) {
            throw new Error(`Failed to fetch ability points: ${response.status}`);
        }
        const result = await response.json();
        if (!result.success) {
            throw new Error('Failed to fetch ability points');
        }
        return result;
    }

    /**
     * Spend one banked ability point into an ability.
     * @param {string} ability - Ability name or 3-letter abbrev (e.g. "Strength" / "str")
     * @returns {Promise<Object>} { ability, unspent, cap, scores, max_hp, max_mana }
     */
    async spendAbilityPoint(ability) {
        this.ensureInitialized();

        const response = await fetch(`${API_BASE_URL}/progression/spend-point`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ npub: this.npub, save_id: this.saveID, ability })
        });
        if (!response.ok) {
            // The endpoint returns a plain-text reason (e.g. "no unspent ability points").
            let reason = `spend failed: ${response.status}`;
            try { reason = (await response.text()).trim() || reason; } catch { /* ignore */ }
            throw new Error(reason);
        }
        return await response.json();
    }

    /**
     * List feats + this character's feat slots.
     * @returns {Promise<Object>} { slots_available, eligible_levels, feats: [{id,name,description,stat_grant,hp_per_level,effects,taken,choice}] }
     */
    async getFeats() {
        this.ensureInitialized();
        const response = await fetch(
            `${API_BASE_URL}/progression/feats?npub=${this.npub}&save_id=${this.saveID}`
        );
        if (!response.ok) throw new Error(`Failed to fetch feats: ${response.status}`);
        const result = await response.json();
        if (!result.success) throw new Error('Failed to fetch feats');
        return result;
    }

    /**
     * Take a feat (spends a feat slot instead of an ability point).
     * @param {string} featId
     * @param {string} [choice] - stat for half-feats (e.g. "constitution")
     * @returns {Promise<Object>} { feat, chosen, slots_available, unspent, scores, max_hp }
     */
    /** Spells this character can learn now ({picks, options}). */
    async getSpellPicks() {
        this.ensureInitialized();
        const response = await fetch(
            `${API_BASE_URL}/progression/spell-picks?npub=${this.npub}&save_id=${this.saveID}`
        );
        if (!response.ok) throw new Error(`Failed to fetch spell picks: ${response.status}`);
        const result = await response.json();
        if (!result.success) throw new Error('Failed to fetch spell picks');
        return result;
    }

    /**
     * Learn a spell (spends a spell pick).
     * @param {string} spellId
     */
    async learnSpell(spellId) {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/progression/learn-spell`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ npub: this.npub, save_id: this.saveID, spell_id: spellId })
        });
        if (!response.ok) {
            let reason = `learn-spell failed: ${response.status}`;
            try { reason = (await response.text()).trim() || reason; } catch { /* ignore */ }
            throw new Error(reason);
        }
        return await response.json();
    }

    async chooseFeat(featId, choice = '') {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/progression/choose-feat`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ npub: this.npub, save_id: this.saveID, feat_id: featId, choice })
        });
        if (!response.ok) {
            let reason = `choose-feat failed: ${response.status}`;
            try { reason = (await response.text()).trim() || reason; } catch { /* ignore */ }
            throw new Error(reason);
        }
        return await response.json();
    }

    // ========================================================================
    // SPELL PREPARATION
    // ========================================================================

    /**
     * Prepare a spell into a slot. Cantrips are instant; leveled spells queue a
     * prep task (level×60 in-game minutes).
     */
    async prepareSpell(spellId, slotLevel, slotIndex) {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/spells/prepare`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ npub: this.npub, save_id: this.saveID, spell_id: spellId, slot_level: slotLevel, slot_index: slotIndex })
        });
        if (!response.ok) {
            let reason = `prepare failed: ${response.status}`;
            try { reason = (await response.text()).trim() || reason; } catch { /* ignore */ }
            throw new Error(reason);
        }
        const result = await response.json();
        announceQuestNews(result);
        return result;
    }

    /**
     * Commit a scroll inside a spellbook container to memory (wizards).
     * dryRun returns the cost without spending anything.
     */
    async memorizeScroll(containerSlot, containerSlotType, fromContainerSlot, dryRun = false) {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/progression/memorize-scroll`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                npub: this.npub, save_id: this.saveID,
                container_slot: containerSlot, container_slot_type: containerSlotType,
                from_container_slot: fromContainerSlot, dry_run: dryRun,
            })
        });
        if (!response.ok) throw new Error(`memorize failed: ${response.status}`);
        return await response.json();
    }

    /** Spells this caster can scribe here ({success, data: {here, tradition, where, ability, options}}). */
    async getScribable() {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/scrolls/scribable?npub=${this.npub}&save_id=${this.saveID}`);
        if (!response.ok) throw new Error(`scribable failed: ${response.status}`);
        return await response.json();
    }

    /** Scribe a scroll of a known spell at this station. */
    async scribeScroll(spellId) {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/scrolls/scribe`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ npub: this.npub, save_id: this.saveID, spell_id: spellId })
        });
        if (!response.ok) throw new Error(`scribe failed: ${response.status}`);
        return await response.json();
    }

    /** What waiting 15 minutes … 6 hours would do ({success, data: {hp, …, steps[]}}). */
    async getWaitPreview() {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/game/wait-preview?npub=${this.npub}&save_id=${this.saveID}`);
        if (!response.ok) throw new Error(`wait-preview failed: ${response.status}`);
        return await response.json();
    }

    /** Fetch the in-progress spell prep queue (also lazily completes finished preps). */
    async getPrepQueue() {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/spells/prep-queue?npub=${this.npub}&save_id=${this.saveID}`);
        if (!response.ok) throw new Error(`prep-queue failed: ${response.status}`);
        return await response.json();
    }

    /** Clear a slot (and cancel any in-progress prep for it). */
    async unslotSpell(slotLevel, slotIndex) {
        this.ensureInitialized();
        const response = await fetch(`${API_BASE_URL}/spells/unslot`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ npub: this.npub, save_id: this.saveID, slot_level: slotLevel, slot_index: slotIndex })
        });
        if (!response.ok) {
            let reason = `unslot failed: ${response.status}`;
            try { reason = (await response.text()).trim() || reason; } catch { /* ignore */ }
            throw new Error(reason);
        }
        return await response.json();
    }

    // ========================================================================
    // CONVENIENCE METHODS FOR COMMON ACTIONS
    // ========================================================================

    /**
     * Move to a new location
     * @param {string} location - Location ID
     * @param {string} district - District name (optional)
     * @param {string} building - Building name (optional)
     */
    async move(location, district = '', building = '') {
        return await this.sendAction('move', {
            location,
            district,
            building
        });
    }

}

// Export singleton instance
export const gameAPI = new GameAPI();

logger.debug('Game API client loaded');
