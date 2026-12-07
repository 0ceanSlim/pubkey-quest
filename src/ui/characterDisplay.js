/**
 * Character Display UI Module
 *
 * Handles all character display updates including stats, equipment, inventory,
 * HP/mana/XP bars, fatigue, hunger, and weight calculations.
 *
 * @module ui/characterDisplay
 */

import { logger } from '../lib/logger.js';
import { getGameStateSync } from '../state/gameState.js';
import { loadItemsFromDatabase } from '../data/items.js';
import { eventBus } from '../lib/events.js';
import { gameAPI } from '../lib/api.js';
import { renderPortraitThumb } from './portraitDialog.js';
import { attachConditionBar, attachLightBar, attachWearBar, attachChargeBar, itemSrc } from './conditionBar.js';
import {
    getClassResource,
    calculateMaxResource,
    getCurrentResource,
    getResourceGradient,
    loadClassResources
} from '../data/classResources.js';

// Advancement data cache
let advancementDataCache = null;

// ── Item rarity indicators ──────────────────────────────────────────────────
// Uncommon and up recolor the slot's border in the rarity color; legendary /
// mythic add a crisp inner ring. Hard edges only: a blurred box-shadow is a
// rectangle, so it pokes past the slot's clip-path corner cutouts and reads as a
// gradient smudge. Borders are clipped with the slot, so they follow the bevel.
// Common items keep the plain bevel. Colors per the palette.
const RARITY_COLORS = {
    common: '#c2bbb2',    // grey
    uncommon: '#336b3e',  // green
    rare: '#567e9d',      // blue
    legendary: '#4f3663', // purple
    mythic: '#cdad36',    // yellow
};
const RING_RARITIES = new Set(['legendary', 'mythic']);
const BEVEL_SIDES = ['borderTopColor', 'borderLeftColor', 'borderRightColor', 'borderBottomColor'];

// Cached {itemId → rarity} map, built once from the static #all-items blob so the
// inventory render doesn't re-parse the whole item list per slot.
let _rarityMap = null;
function getItemRarity(itemId) {
    // Build lazily, but only cache once #all-items is actually populated — otherwise
    // an early render would lock in an empty map and everything would read "common".
    if (!_rarityMap) {
        try {
            const all = JSON.parse(document.getElementById('all-items')?.textContent || '[]');
            if (all.length > 0) {
                _rarityMap = {};
                all.forEach((it) => { _rarityMap[it.id] = String(it.rarity || 'common').toLowerCase(); });
            }
        } catch (e) {
            logger.warn('rarity map build failed:', e);
        }
    }
    return (_rarityMap && _rarityMap[itemId]) || 'common';
}

// applyRarityIndicator marks a filled slot by rarity (see the block comment
// above). Equipment slots persist across renders, so the slot's own bevel is
// remembered on first use and restored for common items.
function applyRarityIndicator(slotDiv, itemId) {
    const rarity = getItemRarity(itemId);
    if (!slotDiv.dataset.bevel) {
        slotDiv.dataset.bevel = BEVEL_SIDES.map((side) => slotDiv.style[side]).join('|');
    }
    if (rarity === 'common' || !RARITY_COLORS[rarity]) {
        const bevel = slotDiv.dataset.bevel.split('|');
        BEVEL_SIDES.forEach((side, i) => { slotDiv.style[side] = bevel[i]; });
        slotDiv.style.boxShadow = '';
        return;
    }
    const color = RARITY_COLORS[rarity];
    slotDiv.style.borderColor = color;
    slotDiv.style.boxShadow = RING_RARITIES.has(rarity) ? `inset 0 0 0 1px ${color}` : '';
}

/**
 * Load advancement data from JSON
 * @returns {Promise<Array>} Advancement data array
 */
async function loadAdvancementData() {
    if (advancementDataCache) {
        return advancementDataCache;
    }

    try {
        const response = await fetch('/data/systems/advancement.json');
        if (!response.ok) {
            throw new Error('Failed to fetch advancement data');
        }
        advancementDataCache = await response.json();
        return advancementDataCache;
    } catch (error) {
        logger.error('Error loading advancement data:', error);
        return [];
    }
}

/**
 * Get item data from database cache by ID
 * @param {string} itemId - Item ID to look up
 * @returns {Promise<Object|null>} Item data or null
 */
async function getItemByIdAsync(itemId) {
    try {
        const items = await loadItemsFromDatabase();
        const item = items.find(i => i.id === itemId);
        return item || null;
    } catch (error) {
        logger.error(`Error getting item ${itemId}:`, error);
        return null;
    }
}

/**
 * Calculate max weight capacity based on strength and equipped items
 * @param {Object} character - Character data
 * @returns {Promise<number>} Max capacity in lbs
 */
export async function calculateMaxCapacity(character) {
    // Check if backend provided pre-calculated capacity
    if (character.weight_capacity !== undefined) {
        return character.weight_capacity;
    }

    // Fallback to basic calculation (for old saves or if backend didn't provide)
    const strength = character.stats?.strength || 10;
    return strength * 5;
}

/**
 * Calculate total weight of all items in inventory
 * @param {Object} character - Character data
 * @returns {Promise<number>} Total weight in lbs
 */
export async function calculateAndDisplayWeight(character) {
    // Check if backend provided pre-calculated weight
    if (character.total_weight !== undefined) {
        return character.total_weight;
    }

    // Fallback: No calculation needed - backend should always provide this
    // Return 0 if not available (shouldn't happen in normal operation)
    return 0;
}

/**
 * Update the resource bar (mana/stamina/rage/ki/cunning) based on character class
 * @param {Object} character - Character data
 */
async function updateResourceBar(character) {
    const resourceConfig = await getClassResource(character.class);

    const currentResourceEl = document.getElementById('current-mana');
    const maxResourceEl = document.getElementById('max-mana');
    const resourceBarEl = document.getElementById('mana-bar');
    const resourceLabelEl = document.getElementById('resource-label');

    // Calculate values. In a fight, a martial pool comes from the fight itself
    // (combat_resource, set by the combat UI): rage builds as you're hit.
    const pool = resourceConfig.type !== 'mana' ? character.combat_resource : null;
    const maxResource = pool ? pool.max : calculateMaxResource(resourceConfig, character);
    const currentResource = pool ? pool.current : getCurrentResource(resourceConfig, character);
    const percentage = maxResource > 0 ? (currentResource / maxResource * 100) : 0;

    // Update values
    if (currentResourceEl) currentResourceEl.textContent = currentResource;
    if (maxResourceEl) maxResourceEl.textContent = maxResource;

    // Update bar width and color
    if (resourceBarEl) {
        resourceBarEl.style.width = percentage + '%';
        resourceBarEl.style.background = getResourceGradient(resourceConfig);
    }

    // Update label (if element exists)
    if (resourceLabelEl) {
        resourceLabelEl.textContent = resourceConfig.short_label || 'MP';
    }

    logger.debug(`Resource bar updated for ${character.class}: ${currentResource}/${maxResource} (${resourceConfig.type})`);
}

// XP-gain scene flair — tracks total XP so a "+N XP" popup fires over the scene
// whenever the bar rises, from any source (combat, performance, quests, …).
let _lastXP;
let _lastXPCharKey;

/**
 * Spawn a small floating popup over the scene (mirrors the combat flairs).
 * @param {string} text
 * @param {string} color
 * @param {string} [size]
 */
function spawnSceneFlair(text, color, { size = '12px', glow = false } = {}) {
    const zone = document.getElementById('scene-flair-zone');
    if (!zone) return;
    const el = document.createElement('span');
    el.className = 'scene-flair';
    const xPct = 25 + Math.random() * 50;
    const yPct = 28 + Math.random() * 30;
    let css = `left:${xPct}%;top:${yPct}%;font-size:${size};color:${color};`;
    if (glow) css += `text-shadow:1px 1px 2px #000,0 0 8px ${color},0 0 14px ${color};`;
    el.style.cssText = css;
    el.textContent = text;
    zone.appendChild(el);
    setTimeout(() => el.remove(), 1700);
}

/**
 * Show the level-up modal from a LevelUpResult payload. Safe to call from any
 * XP source (combat-end response or a generic action response's data.level_up).
 * @param {object} lvl - { new_level, old_max_hp, new_max_hp, old_max_mana, new_max_mana }
 */
function showLevelUpModal(lvl) {
    if (!lvl) return;
    const modal = document.getElementById('level-up-modal');
    if (!modal) return;
    const set = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = v; };
    set('level-up-new-level', lvl.new_level ?? '');
    set('level-up-hp-gain', (lvl.new_max_hp ?? 0) - (lvl.old_max_hp ?? 0));
    const manaGain = (lvl.new_max_mana ?? 0) - (lvl.old_max_mana ?? 0);
    set('level-up-mana-gain', manaGain);
    const manaRow = document.getElementById('level-up-mana-row');
    if (manaRow) manaRow.style.display = manaGain > 0 ? '' : 'none'; // hide for non-casters
    modal.classList.remove('hidden');
    // Surface an "allocate ability points" prompt if any are now unspent.
    window.refreshLevelUpPointsPrompt?.();
}

function closeLevelUpModal() {
    document.getElementById('level-up-modal')?.classList.add('hidden');
}

if (typeof window !== 'undefined') {
    window.showLevelUpModal = showLevelUpModal;
    window.closeLevelUpModal = closeLevelUpModal;
}

/**
 * Update full character display from save data
 */
export async function updateCharacterDisplay() {
    logger.debug('📊 updateCharacterDisplay called');
    const state = getGameStateSync();
    const character = state.character;

    if (!character) {
        logger.error('❌ No character data found!');
        return;
    }

    logger.debug('✓ Character data:', {
        fatigue: character.fatigue,
        hunger: character.hunger,
        hp: character.hp
    });

    // Update character info
    if (document.getElementById('char-name')) {
        document.getElementById('char-name').textContent = character.name || '-';
        renderPortraitThumb();
    }
    if (document.getElementById('char-race')) {
        document.getElementById('char-race').textContent = character.race || '-';
    }
    if (document.getElementById('char-class')) {
        document.getElementById('char-class').textContent = character.class || '-';
    }
    if (document.getElementById('char-background')) {
        document.getElementById('char-background').textContent = character.background || '-';
    }
    if (document.getElementById('char-alignment')) {
        document.getElementById('char-alignment').textContent = character.alignment || '-';
    }
    if (document.getElementById('char-level')) {
        document.getElementById('char-level').textContent = character.level || 1;
    }
    if (document.getElementById('char-gold')) {
        document.getElementById('char-gold').textContent = character.gold || 0;
    }

    // Update XP bar
    const currentExpEl = document.getElementById('current-exp');
    const expToNextEl = document.getElementById('exp-to-next');
    const expBarEl = document.getElementById('exp-bar');

    const advancementData = await loadAdvancementData();
    const currentXP = character.experience || 0;

    // Derive level from XP — authoritative. The save never stores level (it's
    // derived from XP), so trusting a stale character.level froze the top-bar
    // number and the XP bar at level 1's interval after leveling up.
    let currentLevel = 1;
    for (const entry of advancementData) {
        if (currentXP >= entry.ExperiencePoints) {
            currentLevel = Math.max(currentLevel, entry.Level);
        }
    }
    const lvlEl = document.getElementById('char-level');
    if (lvlEl) lvlEl.textContent = currentLevel;

    // Find current and next level data
    const currentLevelData = advancementData.find(l => l.Level === currentLevel);
    const nextLevelData = advancementData.find(l => l.Level === currentLevel + 1);

    if (currentExpEl && expToNextEl && expBarEl && currentLevelData) {
        const currentLevelXP = currentLevelData.ExperiencePoints;
        const nextLevelXP = nextLevelData ? nextLevelData.ExperiencePoints : currentLevelXP;
        const xpIntoLevel = currentXP - currentLevelXP;
        const xpNeededForLevel = nextLevelXP - currentLevelXP;

        currentExpEl.textContent = xpIntoLevel.toLocaleString();
        expToNextEl.textContent = xpNeededForLevel.toLocaleString();

        const expPercentage = xpNeededForLevel > 0 ? (xpIntoLevel / xpNeededForLevel * 100) : 0;
        expBarEl.style.width = Math.min(100, Math.max(0, expPercentage)) + '%';
    }

    // The stats tab shows the running total (the header bar shows only this
    // level's share) and the total the next level needs.
    const totalEl = document.getElementById('stats-total-xp');
    if (totalEl) totalEl.textContent = currentXP.toLocaleString();
    const nextAtEl = document.getElementById('stats-next-level-xp');
    if (nextAtEl) {
        nextAtEl.textContent = nextLevelData
            ? `${nextLevelData.ExperiencePoints.toLocaleString()} (level ${nextLevelData.Level})`
            : 'max level';
    }

    // XP-gain flair: pop "+N XP" over the scene whenever total XP rises. Don't
    // flair when the character changes (load / save-swap) — just resync.
    const charKey = character.name ?? character.d ?? '';
    if (charKey !== _lastXPCharKey) {
        _lastXPCharKey = charKey;
    } else if (_lastXP !== undefined && currentXP > _lastXP) {
        spawnSceneFlair(`+${(currentXP - _lastXP).toLocaleString()} XP`, '#22d3ee', { glow: true });
    }
    _lastXP = currentXP;

    // Update HP display
    const currentHpEl = document.getElementById('current-hp');
    const maxHpEl = document.getElementById('max-hp');
    const hpBarEl = document.getElementById('hp-bar');
    if (currentHpEl) currentHpEl.textContent = character.hp || 0;
    if (maxHpEl) maxHpEl.textContent = character.max_hp || 0;
    if (hpBarEl) {
        const hpPercentage = (character.max_hp > 0) ? (character.hp / character.max_hp * 100) : 0;
        hpBarEl.style.width = hpPercentage + '%';
    }

    // Update resource display (mana for casters, stamina/rage/ki/cunning for martials)
    await updateResourceBar(character);

    // Update quick status (main bar - icons with radial progress)
    const fatigue = Math.min(character.fatigue || 0, 10);
    const hunger = Math.max(0, Math.min(character.hunger !== undefined ? character.hunger : 2, 3));

    // Fatigue number
    const fatigueLevelEl = document.getElementById('fatigue-level');
    if (fatigueLevelEl) fatigueLevelEl.textContent = fatigue;

    // Update fatigue icon via effectsDisplay
    try {
        const { effectsDisplay } = await import('./effectsDisplay.js');
        const accumulators = effectsDisplay.getAccumulatorValues(character.active_effects);
        effectsDisplay.updateFatigueIcon(fatigue, accumulators.fatigueAccumulator, accumulators.fatigueInterval);
        effectsDisplay.updateHungerIcon(hunger, accumulators.hungerAccumulator, accumulators.hungerInterval);

        // Render active effects in the effects display area
        effectsDisplay.renderEffects(character.active_effects);
    } catch (e) {
        logger.debug('EffectsDisplay not yet available:', e);
    }

    // Hunger number
    const hungerLevelEl = document.getElementById('hunger-level');
    if (hungerLevelEl) hungerLevelEl.textContent = hunger;

    // Weight numbers (integers only, no decimals)
    const weightEl = document.getElementById('char-weight');
    const maxWeightEl = document.getElementById('max-weight');

    if (weightEl || maxWeightEl) {
        Promise.all([
            calculateAndDisplayWeight(character),
            calculateMaxCapacity(character)
        ]).then(([weight, maxCapacity]) => {
            if (weightEl) weightEl.textContent = Math.round(weight);
            if (maxWeightEl) maxWeightEl.textContent = Math.round(maxCapacity);
        });
    }

    // Update detailed stats tab (if visible)
    updateStatsTab(character);

    // Update stats
    if (character.stats) {
        const statStrEl = document.getElementById('stat-str');
        const statDexEl = document.getElementById('stat-dex');
        const statConEl = document.getElementById('stat-con');
        const statIntEl = document.getElementById('stat-int');
        const statWisEl = document.getElementById('stat-wis');
        const statChaEl = document.getElementById('stat-cha');

        if (statStrEl) statStrEl.textContent = character.stats.strength || 10;
        if (statDexEl) statDexEl.textContent = character.stats.dexterity || 10;
        if (statConEl) statConEl.textContent = character.stats.constitution || 10;
        if (statIntEl) statIntEl.textContent = character.stats.intelligence || 10;
        if (statWisEl) statWisEl.textContent = character.stats.wisdom || 10;
        if (statChaEl) statChaEl.textContent = character.stats.charisma || 10;
    }

    // Update equipment slots
    if (character.inventory && character.inventory.gear_slots) {
        const gear = character.inventory.gear_slots;
        const slots = ['neck', 'head', 'ammo', 'mainhand', 'chest', 'offhand', 'ring1', 'legs', 'ring2', 'gloves', 'boots', 'bag'];

        // Use for...of instead of forEach to properly handle async
        for (const slotName of slots) {
            const slotEl = document.querySelector(`[data-slot="${slotName}"]`);
            if (slotEl) {
                const itemId = gear[slotName]?.item;
                const quantity = gear[slotName]?.quantity || 1;

                if (itemId) {
                    // Add data-item-id attribute to the slot for interaction system
                    slotEl.setAttribute('data-item-id', itemId);

                    // Rarity glow, same as the inventory slots
                    applyRarityIndicator(slotEl, itemId);
                    // A held light's burn time (or a lamp's oil); worn gear's condition
                    attachLightBar(slotEl, itemId, gear[slotName]);
                    attachWearBar(slotEl, itemId, gear[slotName]);
                    attachChargeBar(slotEl, itemId, gear[slotName]);

                    // Fetch item data
                    const itemData = await getItemByIdAsync(itemId);

                    if (itemData) {
                        // Replace placeholder with item image
                        const imageContainer = slotEl.querySelector('.equip-icon');
                        if (imageContainer) {
                            const img = document.createElement('img');
                            img.src = itemSrc(itemId, gear[slotName]); // a lit light shows its lit sprite
                            img.alt = itemData.name;
                            img.className = 'w-full h-full object-contain';
                            img.style.imageRendering = 'pixelated';
                            img.onerror = function() {
                                if (!this.dataset.fallbackAttempted) {
                                    this.dataset.fallbackAttempted = 'true';
                                    this.src = '/res/img/items/unknown.png';
                                }
                            };
                            // Keep the placeholder silhouette (hidden) for when the slot empties.
                            imageContainer.querySelectorAll('img').forEach(el => el.remove());
                            const placeholder = imageContainer.querySelector('.placeholder-icon');
                            if (placeholder) placeholder.style.display = 'none';
                            imageContainer.appendChild(img);
                        }

                        // Add quantity label if > 1 (for ammunition, potions, etc.)
                        // First remove any existing quantity label
                        const existingLabel = slotEl.querySelector('.equipment-quantity-label');
                        if (existingLabel) {
                            existingLabel.remove();
                        }

                        if (quantity > 1) {
                            const quantityLabel = document.createElement('div');
                            quantityLabel.className = 'equipment-quantity-label absolute bottom-0 right-0 text-white';
                            quantityLabel.style.fontSize = '10px';
                            quantityLabel.textContent = `${quantity}`;
                            slotEl.appendChild(quantityLabel);
                        }
                    }
                } else {
                    // Remove data-item-id attribute if slot is empty
                    slotEl.removeAttribute('data-item-id');
                    attachLightBar(slotEl, null, null);
                    attachWearBar(slotEl, null, null);
                    attachChargeBar(slotEl, null, null);

                    // Clear any rarity glow and restore the slot's bevel borders
                    // (equipment slots persist across renders, unlike inventory).
                    slotEl.style.boxShadow = '';
                    slotEl.style.borderTopColor = '#1a1a1a';
                    slotEl.style.borderLeftColor = '#1a1a1a';
                    slotEl.style.borderRightColor = '#4a4a4a';
                    slotEl.style.borderBottomColor = '#4a4a4a';

                    // Remove quantity label if present
                    const existingLabel = slotEl.querySelector('.equipment-quantity-label');
                    if (existingLabel) {
                        existingLabel.remove();
                    }

                    // Reset to placeholder if empty
                    const imageContainer = slotEl.querySelector('.equip-icon');
                    if (imageContainer) {
                        // Check if placeholder exists
                        let placeholderIcon = slotEl.querySelector('.placeholder-icon');
                        if (placeholderIcon) {
                            // Placeholder exists, make sure it's visible
                            placeholderIcon.style.display = 'block';
                            // Remove any item image
                            const itemImg = imageContainer.querySelector('img');
                            if (itemImg) {
                                itemImg.remove();
                            }
                        } else {
                            // No placeholder found, just clear the image
                            const itemImg = imageContainer.querySelector('img');
                            if (itemImg) {
                                itemImg.remove();
                            }
                        }
                    }
                }
            }
        }
    }

    // Equipment-derived combat stats (AC / attack / damage / ranged + ammo)
    renderEquipmentStats(character.equipped_stats);

    // Update general slots (4x1 grid) - ALWAYS create slots even if empty
    const generalSlotsDiv = document.getElementById('general-slots');
    if (generalSlotsDiv) {
        generalSlotsDiv.innerHTML = '';
        // Set grid styles directly
        generalSlotsDiv.style.cssText = 'display: grid; grid-template-columns: repeat(4, 28px); grid-template-rows: 28px; gap: 2px; justify-content: center;';

        // Ensure inventory structure exists
        if (!character.inventory) {
            character.inventory = {};
        }
        if (!character.inventory.general_slots) {
            character.inventory.general_slots = [];
        }

        // Map items to slots. The array index IS the slot (a slot's own "slot"
        // field can be missing, e.g. on combat loot, so it isn't trusted).
        const slotMap = {};
        character.inventory.general_slots.forEach((item, index) => {
            if (item && item.item) {
                const slotIndex = index; // the array index IS the slot (the server looks slots up by index)
                if (slotIndex >= 0 && slotIndex < 4) {
                    slotMap[slotIndex] = item;
                }
            }
        });

        // Create all 4 general slots
        for (let i = 0; i < 4; i++) {
            const slot = slotMap[i];
            const slotDiv = document.createElement('div');
            slotDiv.className = 'relative cursor-pointer hover:bg-gray-600 flex items-center justify-center';
            slotDiv.style.cssText = `width: 100%; height: 100%; box-sizing: border-box; overflow: hidden; background: #2a2a2a; border-top: 2px solid #1a1a1a; border-left: 2px solid #1a1a1a; border-right: 2px solid #4a4a4a; border-bottom: 2px solid #4a4a4a; clip-path: polygon(3px 0, calc(100% - 3px) 0, 100% 3px, 100% calc(100% - 3px), calc(100% - 3px) 100%, 3px 100%, 0 calc(100% - 3px), 0 3px);`;

            // Add data attributes for interaction system
            slotDiv.setAttribute('data-item-slot', i);

            if (slot && slot.item) {
                slotDiv.setAttribute('data-item-id', slot.item);

                // Create image container
                const imgDiv = document.createElement('div');
                imgDiv.className = 'item-image-container w-full h-full flex items-center justify-center p-1';
                const img = document.createElement('img');
                img.src = `/res/img/items/${slot.item}.png`;
                img.alt = slot.item;
                img.className = 'w-full h-full object-contain';
                img.style.imageRendering = 'pixelated';
                img.onerror = function() {
                    if (!this.dataset.fallbackAttempted) {
                        this.dataset.fallbackAttempted = 'true';
                        this.src = '/res/img/items/unknown.png';
                    }
                };
                imgDiv.appendChild(img);
                slotDiv.appendChild(imgDiv);

                // Add quantity label if > 1
                if (slot.quantity > 1) {
                    const quantityLabel = document.createElement('div');
                    quantityLabel.className = 'quantity-label absolute bottom-0 right-0 text-white';
                    quantityLabel.style.fontSize = '10px';
                    quantityLabel.textContent = `${slot.quantity}`;
                    slotDiv.appendChild(quantityLabel);
                }

                // Rarity indicator (dot for common/uncommon/rare, glow for legendary/mythic)
                applyRarityIndicator(slotDiv, slot.item);
                // Food's countdown to spoiling; a lamp's oil
                attachConditionBar(slotDiv, slot.item, slot.t);
                attachLightBar(slotDiv, slot.item, slot);
                attachWearBar(slotDiv, slot.item, slot);
                attachChargeBar(slotDiv, slot.item, slot);
            }

            generalSlotsDiv.appendChild(slotDiv);
        }
    }

    // Update backpack items (4x5 grid = 20 slots) - ONLY show if bag is equipped
    const backpackDiv = document.getElementById('backpack-slots');
    if (backpackDiv) {
        backpackDiv.innerHTML = '';
        // Set grid styles directly
        backpackDiv.style.cssText = 'display: grid; grid-template-columns: repeat(4, 28px); grid-template-rows: repeat(5, 28px); gap: 2px; justify-content: center;';

        // Check if a bag is actually equipped
        const bagEquipped = character.inventory?.gear_slots?.bag?.item;

        if (!bagEquipped) {
            // No bag equipped - hide the backpack div
            if (backpackDiv.parentElement) {
                backpackDiv.parentElement.style.display = 'none';
            }
        } else {
            // Bag is equipped - show the backpack div
            if (backpackDiv.parentElement) {
                backpackDiv.parentElement.style.display = 'grid';
            }

            // Get or initialize contents
            if (!character.inventory.gear_slots.bag.contents) {
                character.inventory.gear_slots.bag.contents = [];
            }

            const contents = character.inventory.gear_slots.bag.contents;

            // Same fallback as the general slots: array index is the slot, with an
            // explicit "slot" field winning when present, so server-placed items
            // (loot) without a slot field still render.
            const bagSlotMap = {};
            contents.forEach((item, index) => {
                if (item && item.item) {
                    const slotIndex = index; // the array index IS the slot (the server looks slots up by index)
                    if (slotIndex >= 0 && slotIndex < 20) {
                        bagSlotMap[slotIndex] = item;
                    }
                }
            });

            let itemCount = 0;

            // Create all 20 backpack slots
            for (let i = 0; i < 20; i++) {
                const slot = bagSlotMap[i];
                const slotDiv = document.createElement('div');
                slotDiv.className = 'relative cursor-pointer hover:bg-gray-800 flex items-center justify-center';
                slotDiv.style.cssText = `width: 100%; height: 100%; box-sizing: border-box; overflow: hidden; background: #1a1a1a; border-top: 2px solid #000000; border-left: 2px solid #000000; border-right: 2px solid #3a3a3a; border-bottom: 2px solid #3a3a3a; clip-path: polygon(3px 0, calc(100% - 3px) 0, 100% 3px, 100% calc(100% - 3px), calc(100% - 3px) 100%, 3px 100%, 0 calc(100% - 3px), 0 3px);`;

                // Add data attributes for interaction system
                slotDiv.setAttribute('data-item-slot', i);

                if (slot && slot.item) {
                    itemCount++;
                    slotDiv.setAttribute('data-item-id', slot.item);

                    // Create image container
                    const imgDiv = document.createElement('div');
                    imgDiv.className = 'item-image-container w-full h-full flex items-center justify-center p-1';
                    const img = document.createElement('img');
                    img.src = `/res/img/items/${slot.item}.png`;
                    img.alt = slot.item;
                    img.className = 'w-full h-full object-contain';
                    img.style.imageRendering = 'pixelated';
                    img.onerror = function() {
                        if (!this.dataset.fallbackAttempted) {
                            this.dataset.fallbackAttempted = 'true';
                            this.src = '/res/img/items/unknown.png';
                        }
                    };
                    imgDiv.appendChild(img);
                    slotDiv.appendChild(imgDiv);

                    // Add quantity label if > 1
                    if (slot.quantity > 1) {
                        const quantityLabel = document.createElement('div');
                        quantityLabel.className = 'quantity-label absolute bottom-0 right-0 text-white';
                        quantityLabel.style.fontSize = '10px';
                        quantityLabel.textContent = `${slot.quantity}`;
                        slotDiv.appendChild(quantityLabel);
                    }

                    // Rarity indicator (dot for common/uncommon/rare, glow for legendary/mythic)
                    applyRarityIndicator(slotDiv, slot.item);
                    // Food's countdown to spoiling; a lamp's oil
                    attachConditionBar(slotDiv, slot.item, slot.t);
                    attachLightBar(slotDiv, slot.item, slot);
                    attachWearBar(slotDiv, slot.item, slot);
                    attachChargeBar(slotDiv, slot.item, slot);
                }

                backpackDiv.appendChild(slotDiv);
            }

            const bagCountEl = document.getElementById('bag-count');
            if (bagCountEl) {
                bagCountEl.textContent = itemCount;
            }
        }
    }

    // Rebind inventory interactions after rendering slots
    // This ensures events are always attached, regardless of where updateCharacterDisplay() is called from

}

/**
 * Update detailed stats tab
 * @param {Object} character - Character data
 */
async function updateStatsTab(character) {
    // Character info
    const raceEl = document.getElementById('stats-char-race');
    const classEl = document.getElementById('stats-char-class');
    const backgroundEl = document.getElementById('stats-char-background');
    const alignmentEl = document.getElementById('stats-char-alignment');

    if (raceEl) raceEl.textContent = character.race || '-';
    if (classEl) classEl.textContent = character.class || '-';
    if (backgroundEl) backgroundEl.textContent = character.background || '-';
    if (alignmentEl) alignmentEl.textContent = character.alignment || '-';

    // Ability scores with modifiers
    if (character.stats) {
        const stats = ['str', 'dex', 'con', 'int', 'wis', 'cha'];
        const statNames = ['strength', 'dexterity', 'constitution', 'intelligence', 'wisdom', 'charisma'];

        stats.forEach((stat, index) => {
            const valueEl = document.getElementById(`stats-${stat}`);
            const modEl = document.getElementById(`stats-${stat}-mod`);

            const value = character.stats[statNames[index]] || 10;
            const modifier = Math.floor((value - 10) / 2);

            if (valueEl) valueEl.textContent = value;
            if (modEl) modEl.textContent = modifier >= 0 ? `(+${modifier})` : `(${modifier})`;
        });
    }

    // Fetch and display skills
    fetchAndDisplaySkills();
    fetchAndDisplayFeats();

    // Render detailed effects list
    renderStatsEffectsList(character.active_effects || []);
}

/**
 * Fetch skill values from backend and update DOM
 */
async function fetchAndDisplaySkills() {
    if (!gameAPI.initialized) return;

    try {
        const response = await fetch(
            `/api/skills?npub=${encodeURIComponent(gameAPI.npub)}&save_id=${encodeURIComponent(gameAPI.saveID)}`
        );
        if (!response.ok) return;

        const data = await response.json();
        const skills = data.skills || {};

        const skillIds = ['athletics', 'thieving', 'survival', 'crafting', 'medicine', 'perception', 'influence', 'resolve'];
        for (const id of skillIds) {
            const el = document.getElementById(`skill-${id}`);
            if (el && skills[id]) {
                el.textContent = skills[id].value;
            }
        }
    } catch (error) {
        logger.debug('Failed to fetch skills:', error);
    }
}

/**
 * List the feats this character has taken (with a half-feat's chosen stat or
 * Elemental Adept's damage type) and what each does.
 */
async function fetchAndDisplayFeats() {
    const list = document.getElementById('stats-feats-list');
    if (!list || !gameAPI.initialized) return;
    try {
        const data = await gameAPI.getFeats();
        const taken = (data.feats || []).filter((f) => f.taken);
        if (!taken.length) {
            list.innerHTML = '<div class="text-gray-500 italic">No feats yet</div>';
            return;
        }
        const cap = (s) => s.charAt(0).toUpperCase() + s.slice(1);
        const esc = (s) => String(s).replace(/[&<>"]/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[ch]));
        list.innerHTML = taken.map((f) =>
            '<div style="padding:2px 0; border-bottom:1px solid #262626;">' +
            `<div style="color:#c4b5fd; font-weight:bold;">${esc(f.name)}${f.choice ? ` <span style="color:#9ca3af;">(${esc(cap(f.choice))})</span>` : ''}</div>` +
            `<div style="color:#9ca3af; font-size:6px; line-height:1.3;">${esc((f.effects || []).join(' · '))}</div>` +
            '</div>').join('');
    } catch (error) {
        logger.debug('Failed to fetch feats:', error);
    }
}

/**
 * Render detailed effects list in stats tab
 * @param {Array} activeEffects - Array of active effect objects
 */
function renderStatsEffectsList(activeEffects) {
    const container = document.getElementById('stats-effects-list');
    const noEffectsMsg = document.getElementById('stats-no-effects');

    if (!container) return;

    // Hidden system effects that shouldn't be displayed
    const HIDDEN_EFFECTS = [
        'fatigue-accumulation',
        'hunger-accumulation-stuffed',
        'hunger-accumulation-wellfed',
        'hunger-accumulation-hungry'
    ];

    // In a fight: the buffs that last only the fight (Rage, Bless, a readied
    // Sneak Attack, …) come first. They live in the combat state, not the save.
    const fightBuffs = (window.getGameStateSync?.()?.character?.combat_buffs || []).map(b => ({
        effect_id: `combat-${b.name}`,
        name: b.name,
        category: 'buff',
        description: b.summary,
        rounds_label: b.rounds > 0 ? `${b.rounds} round${b.rounds === 1 ? '' : 's'} left` : 'Rest of the fight',
    }));

    // Filter and deduplicate effects
    const visibleEffects = [...fightBuffs, ...(activeEffects || [])].filter(e => !HIDDEN_EFFECTS.includes(e.effect_id));
    const uniqueEffects = [];
    const seenIds = new Set();
    for (const effect of visibleEffects) {
        if (!seenIds.has(effect.effect_id)) {
            seenIds.add(effect.effect_id);
            uniqueEffects.push(effect);
        }
    }

    // Clear container (keep noEffectsMsg element)
    container.innerHTML = '';

    if (uniqueEffects.length === 0) {
        const noEffects = document.createElement('div');
        noEffects.className = 'text-gray-500 italic';
        noEffects.id = 'stats-no-effects';
        noEffects.textContent = 'No active effects';
        container.appendChild(noEffects);
        return;
    }

    // Render each effect with details
    uniqueEffects.forEach(effect => {
        const effectEl = document.createElement('div');
        effectEl.className = 'mb-2 pb-1';
        effectEl.style.borderBottom = '1px solid #2a2a2a';

        // Effect name and category color
        const categoryColors = {
            buff: '#4ade80',     // green
            debuff: '#f87171',  // red
            modifier: '#60a5fa', // blue
            system: '#a78bfa'   // purple
        };
        const color = categoryColors[effect.category] || '#888';
        const effectName = effect.name || effect.effect_id.replace(/-/g, ' ').replace(/\b\w/g, c => c.toUpperCase());

        let html = `<div style="color: ${color}; font-weight: bold; font-size: 8px;">${effectName}</div>`;

        // Stat modifiers
        if (effect.stat_modifiers && Object.keys(effect.stat_modifiers).length > 0) {
            const mods = [];
            for (const [stat, value] of Object.entries(effect.stat_modifiers)) {
                const statAbbr = stat.substring(0, 3).toUpperCase();
                const sign = value >= 0 ? '+' : '';
                const modColor = value >= 0 ? '#4ade80' : '#f87171';
                mods.push(`<span style="color: ${modColor}">${sign}${value} ${statAbbr}</span>`);
            }
            html += `<div style="font-size: 7px; margin-top: 1px;">${mods.join(' ')}</div>`;
        }

        // Show description from effect data
        if (effect.description) {
            html += `<div style="color: #888; font-size: 6px; margin-top: 1px;">${effect.description}</div>`;
        }

        // Duration info if applicable
        if (effect.rounds_label) {
            html += `<div style="color: #f59e0b; font-size: 6px;">${effect.rounds_label}</div>`;
        } else if (effect.duration_remaining > 0) {
            const hours = Math.floor(effect.duration_remaining / 60);
            const mins = Math.round(effect.duration_remaining % 60);
            let timeStr = hours > 0 ? `${hours}h ${mins}m` : `${mins}m`;
            html += `<div style="color: #f59e0b; font-size: 6px;">${timeStr} remaining</div>`;
        } else if (effect.delay_remaining > 0) {
            const hours = Math.floor(effect.delay_remaining / 60);
            const mins = Math.round(effect.delay_remaining % 60);
            let timeStr = hours > 0 ? `${hours}h ${mins}m` : `${mins}m`;
            html += `<div style="color: #f59e0b; font-size: 6px;">Starts in ${timeStr}</div>`;
        }

        effectEl.innerHTML = html;
        container.appendChild(effectEl);
    });
}

// Listen for game state changes and auto-update display
eventBus.on('gameStateChange', (data) => {
    logger.info('🔔 gameStateChange event received!', data);
    logger.info('🎨 Updating character display from event...');
    updateCharacterDisplay();
});

// Listen for character stats updates (from tick responses) to update stats tab
// This provides enriched effect data (name, description, stat_modifiers) from the backend
eventBus.on('character:statsUpdated', (data) => {
    logger.debug('📊 character:statsUpdated received for stats tab');
    if (data.active_effects) {
        // Update stats tab with enriched effects data
        renderStatsEffectsList(data.active_effects);
    }
});

/**
 * Render the equipment-derived combat stats block on the Equipment tab from the
 * backend's `equipped_stats` (AC, main/off-hand attack+damage, ranged + ammo,
 * or unarmed when no weapon is held). All values are computed server-side.
 */
function renderEquipmentStats(stats) {
    const el = document.getElementById('equipment-stats');
    if (!el) return;
    if (!stats) { el.innerHTML = ''; return; }

    const row = (label, value, valueColor) =>
        `<div class="flex justify-between" style="gap:8px;">
            <span class="text-gray-500">${label}</span>
            <span style="color:${valueColor || '#e5e5e5'}; white-space:nowrap;">${value}</span>
        </div>`;

    const weapon = (w) => {
        const atk = `${w.attack_bonus >= 0 ? '+' : ''}${w.attack_bonus}`;
        return w.damage ? `${atk} / ${w.damage}` : atk;
    };

    const rows = [row('AC', stats.armor_class ?? '—', '#ffd479')];
    if (stats.main_hand) rows.push(row('Main', weapon(stats.main_hand), '#4a9eff'));
    if (stats.off_hand) rows.push(row('Off', weapon(stats.off_hand), '#4a9eff'));
    if (stats.ranged) rows.push(row('Ranged', `${weapon(stats.ranged)} (${stats.ammo || 0})`, '#4a9eff'));
    if (stats.unarmed && !stats.main_hand) rows.push(row('Fists', weapon(stats.unarmed), '#4a9eff'));

    el.innerHTML = rows.join('');
}

logger.debug('Character display module loaded');
