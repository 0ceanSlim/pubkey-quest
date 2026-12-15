import { logger } from '../lib/logger.js';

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
export function getItemRarity(itemId) {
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
export function applyRarityIndicator(slotDiv, itemId) {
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

