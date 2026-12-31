/**
 * Unified slot interaction core (pointer events: mouse AND touch).
 *
 * One delegated set of listeners drives click-to-act, drag-to-move, and drop
 * across every inventory surface — replacing the old per-surface HTML5-drag
 * bindings (which never fired on touch) and the three separate drop handlers in
 * inventoryInteractions.js. Because drop targets are resolved with
 * `elementFromPoint`, any slot carrying the right data-* attributes
 * participates, so adding a surface is just markup + a routeDrop branch.
 *
 * Gesture model (shared by mouse + touch):
 *   - press + release without moving        → click  (routeClick)
 *   - press + move past threshold + release  → drag   (routeDrop)
 *   - right-click / touch long-press         → context menu
 *
 * Surfaces handled here: general grid, backpack, equipment, vault, plus
 * drop-onto-a-closed-container in a general slot. Containers/shop/ground keep
 * their own handlers until Phase 4 migrates them onto this core.
 *
 * @module systems/slotInteractions
 */

import { logger } from '../lib/logger.js';
import { gameAPI } from '../lib/api.js';
import { getGameStateSync, refreshGameState } from '../state/gameState.js';
import { getItemById } from '../state/staticData.js';
import { conditionText } from '../ui/conditionBar.js';
import { updateCharacterDisplay } from '../ui/characterDisplay.js';
import { showMessage, showActionText } from '../ui/messaging.js';
import { showVaultUI } from '../ui/locationDisplay.js';
import { openContainer, getOpenContainer, addToOpenContainer, removeFromContainer, moveInOpenContainer, closeContainer } from './containers.js';
import { isShopOpen, getCurrentTab, addItemToSell } from './shopSystem.js';
import { deltaApplier } from './deltaApplier.js';
import { leftClickAmount, showVaultMenu } from '../ui/vaultControls.js';
import {
    performAction,
    getDefaultAction,
    getItemActions,
    showContextMenu,
    closeContextMenu,
    storeInVault,
    withdrawFromVault,
    inventoryDragState,
    vaultOpen,
} from './inventoryInteractions.js';
import { groupDigits } from '../lib/gold.js';

const SLOT_SELECTOR = '[data-item-slot], [data-slot], [data-vault-entry], [data-container-slot]';
const DRAG_THRESHOLD = 6;   // px of movement before a press becomes a drag
const LONG_PRESS_MS = 500;  // touch long-press → context menu

let pointerState = null; // { pointerId, startX, startY, src, dragging, ghost, longPressTimer }
let ready = false;

/**
 * Initialize the delegated pointer listeners. Idempotent — safe to call from
 * every site that used to rebind slots after a render.
 */
export function initSlotInteractions() {
    if (ready) return;
    ready = true;

    // Slots own their touch gestures so a drag doesn't scroll/zoom the page.
    const style = document.createElement('style');
    style.textContent = `${SLOT_SELECTOR} { touch-action: none; }`;
    document.head.appendChild(style);

    // Kill native HTML5 drag on slots — pointer events own dragging now.
    document.addEventListener('dragstart', (e) => {
        if (e.target.closest(SLOT_SELECTOR)) e.preventDefault();
    });

    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('pointermove', onPointerMove, { passive: false });
    document.addEventListener('pointerup', onPointerUp);
    document.addEventListener('pointercancel', cancelPointer);

    // Right-click context menu (desktop). Touch uses long-press (see below).
    document.addEventListener('contextmenu', (e) => {
        const el = e.target.closest(SLOT_SELECTOR);
        if (!el) return;
        const d = readDescriptor(el);
        if (!d || !d.itemId) return;
        if (d.surface === 'container') return; // container modal owns its own menu
        openContextMenu(d, e.clientX, e.clientY, e);
    });

    // Clicking away closes an open context menu. This used to live in
    // inventoryInteractions' initializer, which nothing ever called — so the
    // menu lingered until you opened another one.
    document.addEventListener('click', (e) => {
        if (e.target.closest('#container-context-menu')) return; // container owns its own
        if (!e.target.closest('.context-menu')) closeContextMenu();
    });

    // Hover label that follows the cursor (mouse only — touch has no hover).
    document.addEventListener('mousemove', onHoverMove);
    document.addEventListener('mouseleave', hideTip);

    logger.debug('Slot interactions (pointer core) initialized');
}

/** Read a slot's descriptor from its data-* attributes. */
function readDescriptor(el) {
    if (!el) return null;
    const itemId = el.getAttribute('data-item-id') || '';
    if (el.hasAttribute('data-vault-entry')) {
        // The vault has no slots — an entry is addressed by item id. The index is
        // display order only, kept so drop targeting and no-op checks still work.
        return {
            surface: 'vault',
            index: parseInt(el.getAttribute('data-vault-entry'), 10),
            itemId, el,
        };
    }
    if (el.hasAttribute('data-container-slot')) {
        return { surface: 'container', index: parseInt(el.getAttribute('data-container-slot'), 10), itemId, el };
    }
    if (el.hasAttribute('data-slot')) {
        return { surface: 'equipment', slotName: el.getAttribute('data-slot'), itemId, el };
    }
    if (el.hasAttribute('data-item-slot')) {
        const surface = el.closest('#backpack-slots') ? 'inventory' : 'general';
        return { surface, index: parseInt(el.getAttribute('data-item-slot'), 10), itemId, el };
    }
    return null;
}

// --- pointer gesture handling -------------------------------------------

function onPointerDown(e) {
    if (e.button && e.button !== 0) return; // primary button only
    const el = e.target.closest(SLOT_SELECTOR);
    if (!el) return;
    const src = readDescriptor(el);
    if (!src) return;

    pointerState = {
        pointerId: e.pointerId,
        startX: e.clientX, startY: e.clientY,
        src, dragging: false, ghost: null, longPressTimer: null,
    };

    // Touch long-press opens the context menu (desktop has real right-click).
    if (e.pointerType === 'touch' && src.itemId) {
        const x = e.clientX, y = e.clientY;
        pointerState.longPressTimer = setTimeout(() => {
            if (pointerState && !pointerState.dragging) {
                openContextMenu(src, x, y, null);
                cancelPointer();
            }
        }, LONG_PRESS_MS);
    }
}

function onPointerMove(e) {
    if (!pointerState || e.pointerId !== pointerState.pointerId) return;
    const dx = e.clientX - pointerState.startX;
    const dy = e.clientY - pointerState.startY;

    if (!pointerState.dragging) {
        if (!pointerState.src.itemId) return;          // empty slot: nothing to drag
        if (Math.hypot(dx, dy) < DRAG_THRESHOLD) return;
        beginDrag(pointerState.src);
    }
    if (pointerState.dragging && pointerState.ghost) {
        moveGhost(pointerState.ghost, e.clientX, e.clientY);
        e.preventDefault(); // stop touch scroll while dragging
    }
}

async function onPointerUp(e) {
    if (!pointerState || e.pointerId !== pointerState.pointerId) return;
    clearTimeout(pointerState.longPressTimer);
    const st = pointerState;
    pointerState = null;

    if (st.dragging) {
        destroyGhost(st.ghost);
        clearLegacyDragState();
        const targetEl = document.elementFromPoint(e.clientX, e.clientY);
        const tgt = readDescriptor(targetEl?.closest(SLOT_SELECTOR));
        if (tgt) await routeDrop(st.src, tgt);
    } else {
        await routeClick(st.src);
    }
}

function cancelPointer() {
    if (!pointerState) return;
    clearTimeout(pointerState.longPressTimer);
    destroyGhost(pointerState.ghost);
    clearLegacyDragState();
    pointerState = null;
}

function beginDrag(src) {
    pointerState.dragging = true;
    clearTimeout(pointerState.longPressTimer);
    pointerState.ghost = makeGhost(src);
    // Legacy compat: containers.js still reads this until Phase 4.
    inventoryDragState.itemId = src.itemId;
    inventoryDragState.fromSlot = src.surface === 'equipment' ? src.slotName : src.index;
    inventoryDragState.fromType = src.surface;
}

function clearLegacyDragState() {
    inventoryDragState.itemId = null;
    inventoryDragState.fromSlot = null;
    inventoryDragState.fromType = null;
}

// --- drag ghost ----------------------------------------------------------

function makeGhost(src) {
    const itemData = getItemById(src.itemId);
    const ghost = document.createElement('div');
    ghost.className = 'drag-ghost';
    ghost.style.cssText =
        'position:fixed;z-index:2000;pointer-events:none;width:40px;height:40px;' +
        'opacity:0.85;image-rendering:pixelated;transform:translate(-50%,-50%);';
    if (itemData?.image) {
        ghost.style.backgroundImage = `url(${itemData.image})`;
        ghost.style.backgroundSize = 'contain';
        ghost.style.backgroundRepeat = 'no-repeat';
        ghost.style.backgroundPosition = 'center';
    } else {
        ghost.style.background = '#4a4a4a';
        ghost.style.border = '2px solid #6a6a6a';
    }
    document.body.appendChild(ghost);
    return ghost;
}

function moveGhost(ghost, x, y) {
    ghost.style.left = `${x}px`;
    ghost.style.top = `${y}px`;
}

function destroyGhost(ghost) {
    if (ghost && ghost.parentNode) ghost.parentNode.removeChild(ghost);
}

// --- routing -------------------------------------------------------------

/** A pouch, quiver or other container (it opens; it can't go inside another). */
function isContainerItem(itemId) {
    return !!getItemById(itemId)?.tags?.includes('container');
}

/** The shop is open on its Sell tab: clicks put things on the counter. */
function selling() {
    return isShopOpen() && getCurrentTab() === 'sell';
}

/** A pack slot's container has something in it (it opens to sell from, rather
 *  than going on the counter: the shop won't take a full one). */
function holdsItems(desc) {
    const state = getGameStateSync();
    const slots = desc.surface === 'inventory'
        ? (state.equipment?.bag?.contents || [])
        : (Array.isArray(state.inventory) ? state.inventory : []);
    return (slots[desc.index]?.contents || []).some((c) => c && c.item);
}

/** Default action on a tap/click, honoring vault-open and shop-sell modes. */
async function routeClick(src) {
    if (!src.itemId) return;
    const ref = src.surface === 'equipment' ? src.slotName : src.index;

    // Clicking an item inside the open container modal removes it (or, on
    // the shop's Sell tab, puts it on the counter).
    if (src.surface === 'container') {
        if (selling()) {
            await addItemToSell(src.itemId, src.index, 'container');
            return;
        }
        await removeFromContainer(src.index);
        return;
    }

    // A container modal is open: clicking an inventory item adds it in. A
    // container can't go inside another, so clicking one switches to it (or
    // closes it, if it's the one already open).
    const open = getOpenContainer();
    if (open && (src.surface === 'general' || src.surface === 'inventory') && (!selling() || isContainerItem(src.itemId))) {
        if (isContainerItem(src.itemId)) {
            if (open.itemId === src.itemId && String(open.fromSlot) === String(src.index) && open.fromSlotType === src.surface) {
                await closeContainer();
            } else {
                await openContainer(src.itemId, src.index, src.surface);
            }
            return;
        }
        await addToOpenContainer(src.itemId, src.index, src.surface);
        return;
    }

    // Vault open: click moves between inventory and vault, as many as the
    // quantity bar says (1 / 5 / 10 / X / All).
    if (vaultOpen) {
        if (src.surface === 'equipment') {
            await storeInVault(src.slotName, 'equipment');
            return;
        }
        if (src.surface === 'vault') {
            await withdrawFromVault(src.itemId, leftClickAmount(vaultEntryQuantity(src)), src.index);
        } else if (src.surface === 'general' || src.surface === 'inventory') {
            const held = readSlotQuantity(src);
            const n = leftClickAmount(held);
            await storeInVault(src.index, src.surface, n >= held ? 0 : n);
        }
        return;
    }

    // Shop open: inventory clicks must never fall through to open/equip/use (which
    // would open a container behind the shop, or equip mid-trade). On the sell tab
    // a click stages the item for sale; on the buy tab (the default, and the state
    // after every buy/sell) it's a no-op.
    // A pouch with something in it opens instead, to sell from.
    if (isShopOpen()) {
        if (getCurrentTab() === 'sell' && (src.surface === 'general' || src.surface === 'inventory')) {
            if (isContainerItem(src.itemId) && holdsItems(src)) {
                await openContainer(src.itemId, src.index, src.surface);
            } else {
                addItemToSell(src.itemId, src.index, src.surface);
            }
        }
        return;
    }

    const itemData = getItemById(src.itemId);
    if (!itemData) {
        logger.warn(`Item ${src.itemId} not found`);
        return;
    }
    const action = getDefaultAction(itemData, src.surface === 'equipment');
    if (action === 'open') {
        await openContainer(src.itemId, ref, src.surface);
    } else if (action === 'equip' && itemData.gear_slot) {
        await performAction('equip', src.itemId, ref, itemData.gear_slot, src.surface, undefined, showMessage, showVaultUI, showActionText);
    } else {
        await performAction(action, src.itemId, ref, undefined, src.surface, undefined, showMessage, showVaultUI, showActionText);
    }
}

/** Resolve a drop of `src` onto `tgt`. */
async function routeDrop(src, tgt) {
    if (!src.itemId) return;
    // No-op drop on the same slot.
    if (src.surface === tgt.surface && src.index === tgt.index && src.slotName === tgt.slotName) return;

    // Into the open container modal: add an inventory item.
    if (tgt.surface === 'container') {
        if (src.surface === 'general' || src.surface === 'inventory') {
            await addToOpenContainer(src.itemId, src.index, src.surface, tgt.index);
        } else if (src.surface === 'container') {
            await moveInOpenContainer(src.index, tgt.index); // rearrange, as in the pack
        }
        return;
    }
    // Out of the open container modal: remove to inventory.
    if (src.surface === 'container') {
        await removeFromContainer(src.index);
        return;
    }

    // Equip by dropping on an equipment slot (only from inventory/general).
    if (tgt.surface === 'equipment') {
        if (src.surface === 'general' || src.surface === 'inventory') {
            await performAction('equip', src.itemId, src.index, tgt.slotName, src.surface, undefined, showMessage, showVaultUI, showActionText);
        }
        return;
    }

    // Vault deposit / withdraw. Where you drop inside the vault doesn't matter —
    // it's one unordered pool — and a withdrawal lands wherever it fits.
    if (tgt.surface === 'vault') {
        if (src.surface === 'general' || src.surface === 'inventory') await storeInVault(src.index, src.surface);
        return;
    }
    if (src.surface === 'vault') { await withdrawFromVault(src.itemId, 1, src.index); return; }

    // Unequip by dropping equipment onto an inventory slot.
    if (src.surface === 'equipment') {
        await performAction('unequip', src.itemId, src.slotName, undefined, 'equipment', undefined, showMessage, showVaultUI, showActionText);
        return;
    }

    // Drop onto a CLOSED container sitting in a general slot → add into it.
    if ((tgt.surface === 'general' || tgt.surface === 'inventory') && tgt.itemId && tgt.itemId !== src.itemId) {
        const tgtData = getItemById(tgt.itemId);
        if (tgtData?.tags?.includes('container')) {
            await addToClosedContainer(src, tgt);
            return;
        }
    }

    // Same item → stack; otherwise move/swap within general/backpack.
    if (tgt.itemId && tgt.itemId === src.itemId) {
        await performAction('stack', src.itemId, src.index, tgt.index, src.surface, tgt.surface, showMessage, showVaultUI, showActionText);
    } else {
        await performAction('move', src.itemId, src.index, tgt.index, src.surface, tgt.surface, showMessage, showVaultUI, showActionText);
    }
}

/** Add a dragged item into a container that's sitting (closed) in a general slot. */
async function addToClosedContainer(src, tgt) {
    try {
        const result = await gameAPI.sendAction('add_to_container', {
            item_id: src.itemId,
            from_slot: src.index,
            from_slot_type: src.surface,
            container_slot: tgt.index,
            container_slot_type: tgt.surface,
        });
        if (result.success) {
            await refreshGameState(true);
            await updateCharacterDisplay();
            if (result.message) showActionText(result.message, result.color || 'green', 3000);
        } else {
            showMessage(result.error || result.message || 'Cannot add to container', 'error');
        }
    } catch (err) {
        logger.error('addToClosedContainer failed:', err);
        showMessage(err?.message || 'Cannot add to container', 'error');
    }
}

// --- context menu --------------------------------------------------------

function openContextMenu(desc, x, y, ev) {
    if (ev) { ev.preventDefault(); ev.stopPropagation(); }
    const itemData = getItemById(desc.itemId);
    if (!itemData) return;

    // At the vault, right-click offers every amount (OSRS bank style).
    if (vaultOpen && desc.surface === 'vault') {
        showVaultMenu(x, y, 'Withdraw', desc.itemId, vaultEntryQuantity(desc),
            (n) => withdrawFromVault(desc.itemId, n, desc.index));
        return;
    }
    if (vaultOpen && (desc.surface === 'general' || desc.surface === 'inventory')) {
        const held = readSlotQuantity(desc);
        // The item's own actions (Equip, Use, …) stay available under the amounts.
        const extras = getItemActions({ ...itemData, quantity: held }, false)
            .filter(({ action }) => action !== 'examine' && action !== 'wiki' && action !== 'drop')
            .map(({ action, label }) => ({
                label,
                onClick: () => performAction(action, desc.itemId, desc.index,
                    action === 'equip' ? itemData.gear_slot : undefined,
                    desc.surface, undefined, showMessage, showVaultUI, showActionText),
            }));
        showVaultMenu(x, y, 'Deposit', desc.itemId, held,
            (n) => storeInVault(desc.index, desc.surface, n >= held ? 0 : n), extras);
        return;
    }
    const quantity = readSlotQuantity(desc);
    const actions = getItemActions({ ...itemData, quantity }, desc.surface === 'equipment');
    const ref = desc.surface === 'equipment' ? desc.slotName : desc.index;
    showContextMenu(x, y, desc.itemId, ref, desc.surface, actions);
}

/** How many of a vault entry are stored (from the cell the player clicked). */
function vaultEntryQuantity(desc) {
    // The cell itself (two entries of one item can hold different amounts).
    const cell = desc.el || document.querySelector(`#vault-entries-grid [data-item-id="${CSS.escape(desc.itemId)}"]`);
    return parseInt(cell?.getAttribute('data-quantity'), 10) || 1;
}

/** The full stack count a slot shows: its label's data-qty, or a vault cell's. */
function stackCountAt(desc) {
    if (desc.surface === 'vault') return vaultEntryQuantity(desc);
    return Number(desc.el?.querySelector?.('[data-qty]')?.dataset.qty) || 0;
}

/** Read the live stack quantity at a slot (for the Split action gate). */
function readSlotQuantity(desc) {
    const s = getGameStateSync();
    if (desc.surface === 'general') {
        const arr = Array.isArray(s.inventory) ? s.inventory : [];
        return arr[desc.index]?.quantity || 1;
    }
    if (desc.surface === 'inventory') {
        const bp = s.equipment?.bag?.contents || [];
        return bp[desc.index]?.quantity || 1;
    }
    return 1;
}

// --- hover label (cursor-following, mouse only) --------------------------

let tipEl = null;

function ensureTip() {
    if (tipEl) return tipEl;
    tipEl = document.createElement('div');
    tipEl.className = 'slot-hover-tip';
    tipEl.style.cssText =
        'position:fixed;z-index:2100;pointer-events:none;display:none;' +
        'background:#1a1a1a;color:#fff;border:1px solid #6a6a6a;' +
        'padding:2px 6px;font-size:10px;white-space:nowrap;' +
        'box-shadow:1px 1px 0 #000;';
    document.body.appendChild(tipEl);
    return tipEl;
}

// Default left-click/tap action shown before the item name, matching the old
// bottom-corner action hint: label + color per action.
const ACTION_LABELS = {
    equip: 'Equip', unequip: 'Unequip', use: 'Use', open: 'Open',
    examine: 'Info', drop: 'Drop', remove: 'Remove',
    tool: 'Use on', light: 'Light', refill: 'Refill',
};
const ACTION_COLORS = {
    equip: '#4a9eff',   // blue
    unequip: '#ff8c00', // orange
    use: '#00ff00',     // green
    tool: '#fbbf24',    // amber
    light: '#fbbf24',   // amber
    refill: '#fbbf24',  // amber
    open: '#00ff00',    // green
    examine: '#ff8c00', // orange
    drop: '#ff0000',    // red
    remove: '#ff8c00',  // orange
};

function onHoverMove(e) {
    // Don't fight a drag, and don't show on touch-driven synthetic mouse moves.
    if (pointerState && pointerState.dragging) { hideTip(); return; }
    const desc = readDescriptor(e.target.closest && e.target.closest(SLOT_SELECTOR));
    if (!desc || !desc.itemId) { hideTip(); return; }
    const itemData = getItemById(desc.itemId);
    if (!itemData) { hideTip(); return; }

    // What a tap will do: container slot → remove; at the vault, withdraw or
    // deposit the quantity-bar amount; otherwise the item's default.
    const action = desc.surface === 'container'
        ? 'remove'
        : getDefaultAction(itemData, desc.surface === 'equipment');
    let label = ACTION_LABELS[action] || 'Info';
    let color = ACTION_COLORS[action] || '#ff8c00';
    // The same precedence a click follows (routeClick): an open pouch, the vault,
    // the shop.
    const packSlot = desc.surface === 'general' || desc.surface === 'inventory';
    if (selling() && desc.surface === 'container') {
        label = 'Sell';
        color = '#facc15';
    } else if (getOpenContainer() && packSlot && isContainerItem(desc.itemId)) {
        label = 'Open';
    } else if (getOpenContainer() && packSlot && !selling()) {
        label = 'Store';
        color = '#facc15';
    } else if (vaultOpen && desc.surface === 'equipment') {
        label = 'Deposit';
        color = '#facc15';
    } else if (vaultOpen && (desc.surface === 'vault' || desc.surface === 'general' || desc.surface === 'inventory')) {
        const available = desc.surface === 'vault' ? vaultEntryQuantity(desc) : readSlotQuantity(desc);
        const n = leftClickAmount(available);
        label = `${desc.surface === 'vault' ? 'Withdraw' : 'Deposit'}-${n >= available ? 'All' : n}`;
        color = '#facc15';
    } else if (isShopOpen() && desc.surface !== 'container') {
        // Selling: a pack item goes on the counter; anything else does nothing.
        if (getCurrentTab() !== 'sell' || !packSlot) { hideTip(); return; }
        label = isContainerItem(desc.itemId) && holdsItems(desc) ? 'Open' : 'Sell';
        color = label === 'Sell' ? '#facc15' : ACTION_COLORS.open;
    }

    const tip = ensureTip();
    tip.textContent = '';
    const verb = document.createElement('span');
    verb.textContent = label;
    verb.style.color = color;
    verb.style.fontWeight = 'bold';
    tip.appendChild(verb);
    tip.appendChild(document.createTextNode(' ' + (itemData.name || desc.itemId)));
    // The whole stack, which the slot's own badge may shorten (a gold stack
    // shows 12.3k): "Gold Piece ×12,345".
    const held = stackCountAt(desc);
    if (held > 1) tip.appendChild(document.createTextNode(` ×${groupDigits(held)}`));
    // Food: how fresh it is ("Fresh · 2 days left"); a light: its burn or oil.
    let cond = conditionText(desc.itemId, desc.el?.dataset?.made);
    for (const key of ['lightTip', 'wearTip', 'chargeTip']) {
        if (!cond && desc.el?.dataset?.[key]) {
            try { cond = JSON.parse(desc.el.dataset[key]); } catch (_) { cond = null; }
        }
    }
    if (cond) {
        const c = document.createElement('span');
        c.textContent = ` · ${cond.text}`;
        c.style.color = cond.color;
        tip.appendChild(c);
    }

    tip.style.display = 'block';
    // The inventory hugs the right edge, so flip to the cursor's other side
    // whenever the label would run off-screen.
    const w = tip.offsetWidth, h = tip.offsetHeight;
    let x = e.clientX + 14, y = e.clientY + 14;
    if (x + w > window.innerWidth - 4) x = Math.max(4, e.clientX - 14 - w);
    if (y + h > window.innerHeight - 4) y = Math.max(4, e.clientY - 14 - h);
    tip.style.left = `${x}px`;
    tip.style.top = `${y}px`;
}

function hideTip() {
    if (tipEl) tipEl.style.display = 'none';
}

// Initialize as soon as the module loads (DOM-ready aware).
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initSlotInteractions);
} else {
    initSlotInteractions();
}
