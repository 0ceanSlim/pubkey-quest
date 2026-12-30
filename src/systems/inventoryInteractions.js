/**
 * Inventory Interaction System Module
 *
 * Handles drag-and-drop, context menus, item tooltips, and all inventory interactions.
 * Includes equipment management, vault operations, and item actions.
 *
 * @module systems/inventoryInteractions
 */

import { logger } from '../lib/logger.js';
import { gameAPI } from '../lib/api.js';
import { getGameStateSync, refreshGameState, setGroundItems } from '../state/gameState.js';
import { getItemById } from '../state/staticData.js';
import { updateCharacterDisplay } from '../ui/characterDisplay.js';
import { showMessage } from '../ui/messaging.js';
import { showVaultUI } from '../ui/locationDisplay.js';
import { openContainer } from './containers.js';
import { isShopOpen, getCurrentTab, addItemToSell } from './shopSystem.js';
import { deltaApplier } from './deltaApplier.js';
import { wikiEnabled, openWiki, WIKI_LABEL } from '../lib/wiki.js';
// Imported normally, not on demand: an on-demand chunk imports the game entry
// as "../game.js", but the page loads it as game.js?v=…, so the browser ran the
// whole game a second time (two music players, an empty second game state).
import { readLetter } from '../ui/letterReader.js';
import { conditionLines } from '../ui/conditionBar.js';
import { itemField, toolLabel, carries, isLitInHand, isShutInHand, slotRef, useOn, openToolPicker, toggleShutter, simpleAction, carriesRawFood } from '../ui/toolUse.js';
import { groupDigits } from '../lib/gold.js';

// State for drag-and-drop
let draggedItem = null;
let draggedFromSlot = null;
let draggedFromType = null; // 'inventory', 'equipment', 'general'

// Expose drag state for container system (temporary compatibility)
export const inventoryDragState = {
    itemId: null,
    fromSlot: null,
    fromType: null,
};

// Context menu state
let activeContextMenu = null;

// Vault open state (set by external code)
export let vaultOpen = false;
export function setVaultOpen(isOpen) {
    vaultOpen = isOpen;
}

/**
 * Get default action for an item
 * @param {Object} itemData - Item data
 * @param {boolean} isEquipped - Whether item is equipped
 * @returns {string} Action name
 */
export function getDefaultAction(itemData, isEquipped) {
    if (isEquipped) {
        return 'unequip';
    }

    // A tool (tinderbox, oil): its "Use on…" picker. A light, when you carry a
    // tinderbox: light it (it goes into your off hand).
    if (itemField(itemData, 'use_on')) {
        return 'tool';
    }
    if (itemField(itemData, 'light') && carries('tinderbox')) {
        return 'light';
    }

    // Check if item is a container - containers should be opened by default
    if (itemData.tags && itemData.tags.includes('container')) {
        return 'open';
    }

    // Check if item has "equipment" tag - this is the primary indicator
    if (itemData.tags && itemData.tags.includes('equipment')) {
        return 'equip';
    }

    // Fallback: Check item type for backwards compatibility
    const itemType = itemData.type || itemData.item_type;
    const weaponTypes = ['Weapon', 'Melee Weapon', 'Ranged Weapon', 'Simple Weapon', 'Martial Weapon'];
    const armorTypes = ['Armor', 'Light Armor', 'Medium Armor', 'Heavy Armor', 'Shield'];
    const wearableTypes = ['Ring', 'Necklace', 'Amulet', 'Cloak', 'Boots', 'Gloves', 'Helmet', 'Hat'];
    const ammunitionTypes = ['Ammunition', 'Ammo'];
    const consumableTypes = ['Potion', 'Consumable', 'Food'];

    if (weaponTypes.includes(itemType) || armorTypes.includes(itemType) || wearableTypes.includes(itemType) || ammunitionTypes.includes(itemType)) {
        return 'equip';
    }

    if (consumableTypes.includes(itemType)) {
        return 'use';
    }

    return 'examine';
}

/**
 * Get available actions for an item
 * @param {Object} itemData - Item data
 * @param {boolean} isEquipped - Whether item is equipped
 * @returns {Array<Object>} Array of action objects {action, label}
 */
export function getItemActions(itemData, isEquipped) {
    const actions = [];

    // Quest items can only be examined or destroyed: no dropping, selling or
    // storing (the server refuses those too).
    if (itemData.tags && itemData.tags.includes('quest_item')) {
        const quest = [{ action: 'examine', label: 'Examine' }];
        if (itemData.tags.includes('readable')) quest.unshift({ action: 'read', label: 'Read' });
        if (wikiEnabled()) quest.push({ action: 'wiki', label: WIKI_LABEL });
        if (!itemData.tags.includes('keepsake')) quest.push({ action: 'destroy', label: 'Destroy' });
        return quest;
    }

    // Lights and tools (degradation §6): light or put out with a tinderbox,
    // refill a lamp with oil, or open a tool's "Use on…" picker.
    const light = itemField(itemData, 'light');
    if (light && carries('tinderbox')) {
        const lit = isEquipped && isLitInHand('offhand');
        actions.push({ action: 'light', label: lit ? 'Put out' : 'Light' });
    }
    if (light?.shutter && isEquipped && isLitInHand('offhand')) {
        actions.push({ action: 'shutter', label: isShutInHand('offhand') ? 'Open shutter' : 'Close shutter' });
    }
    if (light?.fuel && carries(light.fuel)) {
        actions.push({ action: 'refill', label: 'Refill' });
    }
    if (itemField(itemData, 'use_on')) {
        actions.push({ action: 'tool', label: toolLabel(itemData) });
    }
    // Cooking (food-system §5): a raw food cooks on its own, the tinderbox's
    // fire cooks every raw food you carry; salt preserves one (the server
    // checks the fire).
    if (itemField(itemData, 'cook') && carries('tinderbox')) {
        actions.push({ action: 'cook', label: 'Cook' });
    } else if (itemData.id === 'tinderbox' && carriesRawFood()) {
        actions.push({ action: 'cook_all', label: 'Cook all' });
    }
    if (itemField(itemData, 'salt') && carries('salt')) {
        actions.push({ action: 'salt', label: 'Salt' });
    }
    // A tiny or small fish can be cut into bait (fishing §4).
    if (['tiny', 'small'].includes(itemField(itemData, 'fish')?.size)) {
        actions.push({ action: 'cut_bait', label: 'Cut into bait' });
    }
    // A waterskin (degradation §7): drink from it, fill it where there's water.
    if (itemField(itemData, 'charges')?.refill === 'water') {
        actions.push({ action: 'drink', label: 'Drink' });
        actions.push({ action: 'fill', label: 'Fill' });
    }
    // A signal whistle calls a road encounter where you stand (survival §3).
    if (itemData.id === 'signal-whistle') {
        actions.push({ action: 'whistle', label: 'Blow' });
    }

    if (isEquipped) {
        actions.push({ action: 'unequip', label: 'Unequip' });
    } else {
        // Check for container tag first
        if (itemData.tags && itemData.tags.includes('container')) {
            actions.push({ action: 'open', label: 'Open' });
        }

        // Check for equipment tag
        if (itemData.tags && itemData.tags.includes('equipment')) {
            actions.push({ action: 'equip', label: 'Equip' });
        } else {
            // Fallback to type checking
            const itemType = itemData.type || itemData.item_type;
            const weaponTypes = ['Weapon', 'Melee Weapon', 'Ranged Weapon', 'Simple Weapon', 'Martial Weapon'];
            const armorTypes = ['Armor', 'Light Armor', 'Medium Armor', 'Heavy Armor', 'Shield'];
            const wearableTypes = ['Ring', 'Necklace', 'Amulet', 'Cloak', 'Boots', 'Gloves', 'Helmet', 'Hat'];
            const ammunitionTypes = ['Ammunition', 'Ammo'];

            if (weaponTypes.includes(itemType) || armorTypes.includes(itemType) || wearableTypes.includes(itemType) || ammunitionTypes.includes(itemType)) {
                actions.push({ action: 'equip', label: 'Equip' });
            }
        }

        // A Homeward Stone teleports (it isn't used up).
        if (itemData.teleport || itemData.properties?.teleport) {
            actions.push({ action: 'homeward', label: 'Use' });
        }

        // Consumables by type or tag (a healer's kit is Adventuring Gear tagged
        // consumable), and weapon coatings (poison, a whetstone).
        const consumableTypes = ['Potion', 'Consumable', 'Food'];
        const itemType = itemData.type || itemData.item_type;
        const tags = itemData.tags || [];
        if (consumableTypes.includes(itemType) || tags.includes('consumable') || tags.includes('coating')) {
            // The whetstone's Use is its pre-fight hone (its Sharpen… repairs).
            actions.push({ action: 'use', label: itemField(itemData, 'use_on') === 'sharpen' ? 'Hone' : 'Use' });
        }

        // Add split action for stackable items (quantity > 1)
        if (itemData.quantity && itemData.quantity > 1) {
            actions.push({ action: 'split', label: 'Split' });
        }
    }

    // Examine is always available
    actions.push({ action: 'examine', label: 'Examine' });
    if (wikiEnabled()) actions.push({ action: 'wiki', label: WIKI_LABEL });

    // Drop is always last
    actions.push({ action: 'drop', label: 'Drop' });

    return actions;
}

/**
 * Show context menu
 */
export function showContextMenu(x, y, itemId, slotIndex, slotType, actions) {
    // Close existing menu
    closeContextMenu();

    // Create context menu
    const menu = document.createElement('div');
    menu.className = 'context-menu fixed bg-gray-800 border-2 border-gray-600 shadow-lg z-50';
    menu.style.left = `${x}px`;
    menu.style.top = `${y}px`;
    menu.style.minWidth = '120px';

    // Add actions
    actions.forEach(({ action, label }) => {
        const item = document.createElement('div');
        item.className = 'context-menu-item px-3 py-2 hover:bg-gray-700 cursor-pointer text-sm text-white';
        item.textContent = label;
        item.addEventListener('click', async () => {
            // Pass parameters correctly: action, itemId, fromSlot, toSlotOrType, fromSlotType, toSlotType
            // For equip action, we need to pass the gear_slot from item data
            let toSlotOrType = undefined;
            if (action === 'equip') {
                const itemData = getItemById(itemId);
                toSlotOrType = itemData?.gear_slot || undefined;
            }

            await performAction(action, itemId, slotIndex, toSlotOrType, slotType, undefined);
            closeContextMenu();
        });
        menu.appendChild(item);
    });

    document.body.appendChild(menu);
    activeContextMenu = menu;

    // Adjust position if menu goes off screen
    const rect = menu.getBoundingClientRect();
    if (rect.right > window.innerWidth) {
        menu.style.left = `${window.innerWidth - rect.width - 5}px`;
    }
    if (rect.bottom > window.innerHeight) {
        menu.style.top = `${window.innerHeight - rect.height - 5}px`;
    }
}

/**
 * Close context menu
 */
export function closeContextMenu() {
    if (activeContextMenu) {
        activeContextMenu.remove();
        activeContextMenu = null;
    }
}

/**
 * Perform an item action
 * @param {string} action - Action to perform
 * @param {string} itemId - Item ID
 * @param {number} fromSlot - Source slot
 * @param {*} toSlotOrType - Destination slot or type
 * @param {string} fromSlotType - Source slot type
 * @param {string} toSlotType - Destination slot type (optional)
 * @param {Function} showMessage - UI message callback
 * @param {Function} showVaultUI - Vault UI callback
 * @param {Function} showActionText - Action text callback
 * @param {Function} addItemToGround - Ground items callback
 * @param {Function} refreshGroundModal - Ground modal callback
 */
export async function performAction(action, itemId, fromSlot, toSlotOrType, fromSlotType, toSlotType, showMessage, showVaultUI, showActionText, addItemToGround, refreshGroundModal) {
    // Special case: examine (no backend call needed)
    if (action === 'examine') {
        showItemDetails(itemId, null, slotElement(fromSlotType, fromSlot, itemId));
        return;
    }
    if (action === 'wiki') {
        openWiki('Items', itemId);
        return;
    }
    // A letter: read it (ui/letterReader.js).
    if (action === 'read') {
        await readLetter(itemId);
        return;
    }
    // Tools and lights (ui/toolUse.js).
    if (action === 'tool') {
        await openToolPicker(itemId);
        return;
    }
    if (action === 'light') {
        await useOn('tinderbox', slotRef(fromSlot, fromSlotType));
        return;
    }
    if (action === 'shutter') {
        await toggleShutter();
        return;
    }
    if (action === 'cook') {
        await simpleAction('cook', slotRef(fromSlot, fromSlotType));
        return;
    }
    if (action === 'cook_all') {
        await simpleAction('cook', {});
        return;
    }
    if (action === 'salt') {
        await useOn('salt', slotRef(fromSlot, fromSlotType));
        return;
    }
    if (action === 'cut_bait') {
        await simpleAction('cut_bait', { item_id: itemId });
        return;
    }
    if (action === 'drink' || action === 'fill') {
        await simpleAction(action === 'drink' ? 'drink' : 'fill_water', action === 'drink' ? slotRef(fromSlot, fromSlotType) : {});
        return;
    }
    if (action === 'whistle') {
        await simpleAction('blow_whistle', {});
        return;
    }
    if (action === 'refill') {
        await useOn(itemField(getItemById(itemId), 'light')?.fuel || 'oil', slotRef(fromSlot, fromSlotType));
        return;
    }
    // A Homeward Stone: teleport (ui/waystone.js redraws the scene after).
    if (action === 'homeward') {
        await window.useHomewardStone?.(itemId);
        return;
    }

    // Special case: open container (no backend call needed - just show UI)
    if (action === 'open') {
        logger.error('openContainer callback not implemented yet');
        if (showMessage) showMessage('Cannot open container', 'error');
        return;
    }

    // Special case: split stack (handle client-side for now)
    if (action === 'split') {
        await handleSplitStack(itemId, fromSlot, fromSlotType, showMessage, showActionText);
        return;
    }

    // Check if Game API is initialized
    if (!gameAPI.initialized) {
        logger.error('Game API not initialized');
        if (showMessage) showMessage('Game not initialized', 'error');
        return;
    }

    // Prepare parameters for the new Game API
    const params = {
        item_id: itemId,
        from_slot: fromSlotType === 'equipment' ? -1 : (typeof fromSlot === 'number' ? fromSlot : -1),
        to_slot: typeof toSlotOrType === 'number' ? toSlotOrType : -1,
        from_slot_type: fromSlotType || '',
        to_slot_type: toSlotType || '',
        from_equip: fromSlotType === 'equipment' ? fromSlot : '',
        to_equip: typeof toSlotOrType === 'string' ? toSlotOrType : '',
        equipment_slot: typeof toSlotOrType === 'string' ? toSlotOrType : '',
        quantity: 1
    };

    // Destroy: gone for good, so ask first (the whole stack goes).
    if (action === 'destroy') {
        const qty = slotQuantity(fromSlot, fromSlotType);
        const name = getItemById(itemId)?.name || itemId;
        if (!(await confirmDestroy(name, qty))) return;
        params.quantity = qty;
    }

    // Special case: drop - prompt for quantity, but only add to ground after API success
    let dropInfo = null;  // Store drop details for later
    if (action === 'drop') {
        // Get item data from inventory to check current quantity
        const state = getGameStateSync();
        let inventoryItem = null;

        // Get the item at the specific slot using CORRECT state structure
        if (fromSlotType === 'general') {
            const generalSlots = Array.isArray(state.inventory) ? state.inventory : [];
            inventoryItem = generalSlots[fromSlot];
        } else if (fromSlotType === 'inventory') {
            const backpack = state.equipment?.bag?.contents || [];
            inventoryItem = backpack[fromSlot];
        }

        const currentQuantity = inventoryItem?.quantity || 1;
        const itemData = getItemById(itemId);

        // If quantity > 1, show prompt for how many to drop
        if (currentQuantity > 1) {
            const dropQuantity = await promptDropQuantity(itemData?.name || itemId, currentQuantity);

            if (dropQuantity === null || dropQuantity <= 0) {
                // User cancelled or entered invalid amount
                return;
            }

            // Set the drop quantity in the params
            params.quantity = dropQuantity;

            // Store drop info for after successful API call
            dropInfo = {
                itemId: itemId,
                quantity: dropQuantity,
                itemName: itemData?.name || itemId
            };
        } else {
            // Single item
            params.quantity = 1;

            // Store drop info for after successful API call
            dropInfo = {
                itemId: itemId,
                quantity: 1,
                itemName: itemData?.name || itemId
            };
        }
    }

    try {
        // Map old action names to new game action types
        const actionMap = {
            'equip': 'equip_item',
            'unequip': 'unequip_item',
            'use': 'use_item',
            'drop': 'drop_item',
            'move': 'move_item',
            'stack': 'stack_item',
            'add': 'add_item'
        };

        const gameAction = actionMap[action] || action;

        logger.debug(`Sending action: ${gameAction}`, params);

        // Extra logging for stack action
        if (action === 'stack') {
            console.log('🎯 STACK ACTION - Params being sent:', params);
        }

        // Send action to Go backend
        const result = await gameAPI.sendAction(gameAction, params);

        console.log('🎯 Backend response:', result);

        if (result.success) {
            logger.info('Action successful:', result.message);

            // Show message with color from API response (or default to green for success)
            if (showActionText && result.message) {
                showActionText(result.message, result.color || 'green', 4000);
            }

            // Silent refresh FIRST to update cached state
            await refreshGameState(true);

            // Update character display to sync all inventory/equipment visuals
            // This handles all DOM updates correctly (no need for delta in this case)
            await updateCharacterDisplay();

            // Update calculated values from response.data (weight/capacity)
            // Do this AFTER updateCharacterDisplay so backend values take precedence
            if (result.data) {
                if (result.data.total_weight !== undefined) {
                    const state = getGameStateSync();
                    state.character.total_weight = result.data.total_weight;
                    // Update weight display
                    const weightEl = document.getElementById('char-weight');
                    if (weightEl) weightEl.textContent = Math.round(result.data.total_weight);
                }
                if (result.data.weight_capacity !== undefined) {
                    const state = getGameStateSync();
                    state.character.weight_capacity = result.data.weight_capacity;
                    // Update capacity display
                    const maxWeightEl = document.getElementById('max-weight');
                    if (maxWeightEl) maxWeightEl.textContent = Math.round(result.data.weight_capacity);
                }
            }

            // Ground is server-authoritative now: mirror the server's list from the
            // response (drop moved the item onto the ground server-side).
            if (result.data && result.data.ground !== undefined) {
                setGroundItems(result.data.ground);
            }
            if (action === 'drop' && refreshGroundModal) {
                refreshGroundModal(); // refresh the modal if it's open
            }
        } else {
            logger.error('Action failed:', result.error);

            // Show error message with color from API response (or default to red for errors)
            if (showActionText && result.error) {
                showActionText(result.error, result.color || 'red', 4000);
            }
        }
    } catch (error) {
        logger.error('Error performing action:', error);
        if (showActionText) {
            showActionText(`Failed to perform action: ${error.message}`, 'red', 4000);
        }
    }
}

/**
 * Prompt user for quantity to drop
 */
async function promptDropQuantity(itemName, maxQuantity) {
    return new Promise((resolve) => {
        // Create modal backdrop
        const modal = document.createElement('div');
        modal.style.position = 'fixed';
        modal.style.top = '0';
        modal.style.left = '0';
        modal.style.width = '100%';
        modal.style.height = '100%';
        modal.style.background = 'rgba(0, 0, 0, 0.8)';
        modal.style.zIndex = '100';
        modal.style.display = 'flex';
        modal.style.alignItems = 'center';
        modal.style.justifyContent = 'center';

        // Create dialog box
        const dialog = document.createElement('div');
        dialog.style.background = '#2a2a2a';
        dialog.style.border = '2px solid #4a4a4a';
        dialog.style.padding = '20px';
        dialog.style.minWidth = '300px';
        dialog.style.boxShadow = 'inset 1px 1px 0 #3a3a3a, inset -1px -1px 0 #000000';

        dialog.innerHTML = `
            <div style="color: white; font-size: 12px;">
                <h3 style="margin: 0 0 15px 0; font-weight: bold;">Drop ${itemName}</h3>
                <p style="margin: 0 0 10px 0; color: #ccc;">How many do you want to drop? (Max: ${maxQuantity})</p>
                <input type="number" id="drop-quantity-input" min="1" max="${maxQuantity}" value="${maxQuantity}"
                    style="width: 100%; padding: 5px; background: #1a1a1a; color: white; border: 2px solid #4a4a4a; font-size: 12px;" />
                <div style="margin-top: 15px; display: flex; gap: 10px; justify-content: flex-end;">
                    <button id="drop-cancel-btn" style="padding: 5px 15px; background: #3a3a3a; color: white; border: 2px solid #4a4a4a; cursor: pointer; font-size: 11px;">Cancel</button>
                    <button id="drop-confirm-btn" style="padding: 5px 15px; background: #4a4a4a; color: white; border: 2px solid #6a6a6a; cursor: pointer; font-size: 11px;">Drop</button>
                </div>
            </div>
        `;

        modal.appendChild(dialog);
        document.body.appendChild(modal);

        const input = document.getElementById('drop-quantity-input');
        const cancelBtn = document.getElementById('drop-cancel-btn');
        const confirmBtn = document.getElementById('drop-confirm-btn');

        // Focus and select input
        input.focus();
        input.select();

        // Event handlers
        const cleanup = () => {
            modal.remove();
        };

        cancelBtn.onclick = () => {
            cleanup();
            resolve(null);
        };

        confirmBtn.onclick = () => {
            const quantity = parseInt(input.value);
            if (quantity > 0 && quantity <= maxQuantity) {
                cleanup();
                resolve(quantity);
            } else {
                input.style.borderColor = '#ff0000';
            }
        };

        input.onkeydown = (e) => {
            if (e.key === 'Enter') {
                confirmBtn.click();
            } else if (e.key === 'Escape') {
                cancelBtn.click();
            }
        };

        // Click outside to cancel
        modal.onclick = (e) => {
            if (e.target === modal) {
                cancelBtn.click();
            }
        };
    });
}

/**
 * Handle splitting a stack into two stacks
 */
async function handleSplitStack(itemId, fromSlot, fromSlotType, showMessage, showActionText) {
    // Get item data from inventory to check current quantity
    const state = getGameStateSync();
    let inventoryItem = null;

    // Find the item in inventory to get actual quantity
    if (fromSlotType === 'general' && state.character.inventory?.general_slots) {
        inventoryItem = state.character.inventory.general_slots[fromSlot];
    } else if (fromSlotType === 'inventory' && state.character.inventory?.gear_slots?.bag?.contents) {
        inventoryItem = state.character.inventory.gear_slots.bag.contents[fromSlot];
    }

    if (!inventoryItem || inventoryItem.quantity <= 1) {
        if (showActionText) {
            showActionText('Cannot split a stack of 1 item.', 'yellow');
        }
        return;
    }

    const currentQuantity = inventoryItem.quantity;
    const itemData = getItemById(itemId);

    // Show prompt for how many to split
    const splitQuantity = await promptSplitQuantity(itemData?.name || itemId, currentQuantity);

    if (splitQuantity === null || splitQuantity <= 0 || splitQuantity >= currentQuantity) {
        // User cancelled or entered invalid amount
        return;
    }

    // Find an empty slot in inventory
    let emptySlotIndex = -1;
    let emptySlotType = '';

    // Find an empty slot by position (the array index IS the slot; a slot's own
    // "slot" field can be missing): backpack first (more space), then the belt.
    const isEmpty = (sl) => !sl || !sl.item;
    const backpackSlots = state.character.inventory?.gear_slots?.bag?.contents;
    if (Array.isArray(backpackSlots)) {
        emptySlotIndex = backpackSlots.findIndex(isEmpty);
        if (emptySlotIndex !== -1) emptySlotType = 'inventory';
    }
    const beltSlots = state.character.inventory?.general_slots;
    if (emptySlotIndex === -1 && Array.isArray(beltSlots)) {
        emptySlotIndex = beltSlots.findIndex(isEmpty);
        if (emptySlotIndex !== -1) emptySlotType = 'general';
    }

    // If no empty slot, show error
    if (emptySlotIndex === -1) {
        if (showActionText) {
            showActionText('Inventory full - cannot split stack', 'red');
        }
        return;
    }

    // Call new in-memory game action system
    if (!gameAPI.initialized) {
        logger.error('Game API not initialized');
        if (showMessage) showMessage('Game not initialized', 'error');
        return;
    }

    try {
        // Send split action to Go backend (in-memory)
        const result = await gameAPI.sendAction('split_item', {
            item_id: itemId,
            from_slot: fromSlot,
            to_slot: emptySlotIndex,
            from_slot_type: fromSlotType,
            to_slot_type: emptySlotType,
            quantity: splitQuantity
        });

        // Silent refresh FIRST to update cached state
        await refreshGameState(true);

        // Update character display to sync all inventory/equipment visuals
        await updateCharacterDisplay();

        // Update calculated values from response.data (weight/capacity)
        if (result.data) {
            if (result.data.total_weight !== undefined) {
                const state = getGameStateSync();
                state.character.total_weight = result.data.total_weight;
                const weightEl = document.getElementById('char-weight');
                if (weightEl) weightEl.textContent = Math.round(result.data.total_weight);
            }
            if (result.data.weight_capacity !== undefined) {
                const state = getGameStateSync();
                state.character.weight_capacity = result.data.weight_capacity;
                const maxWeightEl = document.getElementById('max-weight');
                if (maxWeightEl) maxWeightEl.textContent = Math.round(result.data.weight_capacity);
            }
        }

        if (showActionText) {
            showActionText(`Split ${splitQuantity} from stack of ${itemData?.name || itemId}`, 'green');
        }

    } catch (error) {
        logger.error('Failed to split stack:', error);
        if (showMessage) showMessage('Error splitting stack: ' + error.message, 'error');
    }
}

/**
 * Prompt user for quantity to split from stack
 */
async function promptSplitQuantity(itemName, maxQuantity) {
    const maxSplit = maxQuantity - 1; // Can't split all items
    const defaultSplit = Math.floor(maxQuantity / 2);

    return new Promise((resolve) => {
        // Create modal backdrop
        const modal = document.createElement('div');
        modal.style.position = 'fixed';
        modal.style.top = '0';
        modal.style.left = '0';
        modal.style.width = '100%';
        modal.style.height = '100%';
        modal.style.background = 'rgba(0, 0, 0, 0.8)';
        modal.style.zIndex = '100';
        modal.style.display = 'flex';
        modal.style.alignItems = 'center';
        modal.style.justifyContent = 'center';

        // Create dialog box
        const dialog = document.createElement('div');
        dialog.style.background = '#2a2a2a';
        dialog.style.border = '2px solid #4a4a4a';
        dialog.style.padding = '20px';
        dialog.style.minWidth = '300px';
        dialog.style.boxShadow = 'inset 1px 1px 0 #3a3a3a, inset -1px -1px 0 #000000';

        dialog.innerHTML = `
            <div style="color: white; font-size: 12px;">
                <h3 style="margin: 0 0 15px 0; font-weight: bold;">Split ${itemName}</h3>
                <p style="margin: 0 0 10px 0; color: #ccc;">How many to split into new stack? (Max: ${maxSplit})</p>
                <input type="number" id="split-quantity-input" min="1" max="${maxSplit}" value="${defaultSplit}"
                    style="width: 100%; padding: 5px; background: #1a1a1a; color: white; border: 2px solid #4a4a4a; font-size: 12px;" />
                <div style="margin-top: 15px; display: flex; gap: 10px; justify-content: flex-end;">
                    <button id="split-cancel-btn" style="padding: 5px 15px; background: #3a3a3a; color: white; border: 2px solid #4a4a4a; cursor: pointer; font-size: 11px;">Cancel</button>
                    <button id="split-confirm-btn" style="padding: 5px 15px; background: #4a4a4a; color: white; border: 2px solid #6a6a6a; cursor: pointer; font-size: 11px;">Split</button>
                </div>
            </div>
        `;

        modal.appendChild(dialog);
        document.body.appendChild(modal);

        const input = document.getElementById('split-quantity-input');
        const cancelBtn = document.getElementById('split-cancel-btn');
        const confirmBtn = document.getElementById('split-confirm-btn');

        // Focus and select input
        input.focus();
        input.select();

        // Event handlers
        const cleanup = () => {
            modal.remove();
        };

        cancelBtn.onclick = () => {
            cleanup();
            resolve(null);
        };

        confirmBtn.onclick = () => {
            const quantity = parseInt(input.value);
            if (quantity > 0 && quantity <= maxSplit) {
                cleanup();
                resolve(quantity);
            } else {
                input.style.borderColor = '#ff0000';
            }
        };

        input.onkeydown = (e) => {
            if (e.key === 'Enter') {
                confirmBtn.click();
            } else if (e.key === 'Escape') {
                cancelBtn.click();
            }
        };

        // Click outside to cancel
        modal.onclick = (e) => {
            if (e.target === modal) {
                cancelBtn.click();
            }
        };
    });
}

// ── Item-info panel presentation ────────────────────────────────────────────
const ITEM_RARITY_COLORS = {
    common: '#c2bbb2', uncommon: '#336b3e', rare: '#567e9d',
    legendary: '#4f3663', mythic: '#cdad36',
};
const ITEM_RARITY_GLOW = new Set(['legendary', 'mythic']);

// What each item tag actually does — surfaced on hover (title) and on click
// (inline, so it doesn't open a second stacked modal). Unknown tags show as a
// plain chip with no description.
const TAG_DESCRIPTIONS = {
    light: 'Small and easy to wield — usable in your off-hand for two-weapon fighting.',
    heavy: 'Large and unwieldy — small creatures attack with it at disadvantage.',
    'two-handed': 'Requires two hands to wield.',
    versatile: 'Can be used one- or two-handed, dealing more damage with two.',
    finesse: 'Use Strength or Dexterity for attack and damage rolls.',
    reach: 'Adds 5 ft to your reach when you attack.',
    thrown: 'Can be thrown to make a ranged attack.',
    ammunition: 'Fires ammunition; you draw a piece as part of the attack.',
    loading: 'Fires only once per action, however many attacks you have.',
    topple: 'On a hit, can knock the target prone (a save resists).',
    'improvised-weapon': 'Not a true weapon — improvised, with a flat damage die.',
    'light-source': 'Sheds light, illuminating the area around you.',
    'oil-burning': 'Burns as fuel or a fire source.',
    restraint: 'Can bind or restrain a creature.',
    poison: 'Coated with or delivers poison.',
    focus: 'Can serve as a spellcasting focus.',
    focus_provided: 'Provides a spellcasting focus.',
    spell_component: 'A material component for casting spells.',
    container: 'Holds other items.',
    pack: 'A bundle of adventuring gear.',
    'armor-set': 'Part of a matching armor set.',
    set: 'Part of a matching set.',
    consumable: 'Used up when activated.',
    healing: 'Restores hit points when consumed.',
    medium: 'Medium armor — adds up to +2 Dexterity to AC.',
    directional: 'Has a directional effect.',
};
const HIDDEN_ITEM_TAGS = new Set(['equipment']);

/** The slot element an action came from, for what its bars know (condition). */
function slotElement(slotType, slot, itemId) {
    let sel;
    if (slotType === 'equipment') sel = `[data-slot="${CSS.escape(String(slot))}"]`;
    else if (slotType === 'general') sel = `#general-slots [data-item-slot="${slot}"]`;
    else if (slotType === 'inventory') sel = `#backpack-slots [data-item-slot="${slot}"]`;
    else if (slotType === 'container') sel = `[data-container-slot="${slot}"]`;
    else return null;
    return [...document.querySelectorAll(sel)].find((el) => el.getAttribute('data-item-id') === itemId) || null;
}

/**
 * Show item details modal — a sectioned, rarity-aware panel sized to the scene.
 * Given the slot it was opened from, it also shows that item's condition.
 */
export function showItemDetails(itemId, host = null, slotEl = null, count = 0) {
    const itemData = getItemById(itemId);
    if (!itemData) {
        logger.warn(`Item ${itemId} not found`);
        return;
    }

    // Find the scene container (or the given host: the inheritance overlay,
    // which covers the scene).
    const sceneImage = document.getElementById('scene-image');
    const sceneContainer = host || (sceneImage ? sceneImage.parentElement : null);

    if (!sceneContainer) {
        logger.warn('Scene container not found');
        return;
    }

    // Single-modal: don't let item-info panels stack on themselves.
    sceneContainer.querySelectorAll('.item-detail-modal').forEach((m) => m.remove());

    const props = itemData.properties || {};
    const getProp = (name) => itemData[name] ?? props[name];
    const esc = (s) => String(s ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
    const has = (v) => v !== undefined && v !== null && v !== '' && v !== 'null';

    const rarity = String(itemData.rarity || 'common').toLowerCase();
    const rColor = ITEM_RARITY_COLORS[rarity] || ITEM_RARITY_COLORS.common;
    const glow = ITEM_RARITY_GLOW.has(rarity);

    // Modal overlay within the scene — sized to the scene, scrolls only if needed.
    const modal = document.createElement('div');
    modal.className = 'item-detail-modal absolute inset-0 flex items-center justify-center';
    modal.style.zIndex = '150'; // above the shop (50) and the vault (100)
    modal.style.background = 'rgba(0,0,0,0.8)';
    modal.addEventListener('click', (e) => { if (e.target === modal) modal.remove(); });

    const content = document.createElement('div');
    content.style.cssText = [
        'background:#23252b', 'width:92%', 'max-width:280px', 'max-height:88%',
        'overflow-y:auto', 'font-size:10px', 'color:#dddddd',
        `border:2px solid ${glow ? rColor : '#4b5563'}`,
        glow ? `box-shadow:0 0 8px 1px ${rColor}` : '',
    ].filter(Boolean).join(';');

    const row = (label, value, labelColor) =>
        `<div style="display:flex; justify-content:space-between; gap:8px; padding:1px 0;"><span style="color:${labelColor || '#9ca3af'};">${label}</span><span style="color:#eee; text-align:right;">${value}</span></div>`;
    const section = (title, rows) => rows.length
        ? `<div style="padding:0 8px 6px;"><div style="font-size:8px; color:#9ca3af; text-transform:uppercase; letter-spacing:0.5px; border-bottom:1px solid #3a3a3a; padding-bottom:2px; margin-bottom:4px;">${title}</div>${rows.join('')}</div>`
        : '';

    // Header: image + rarity-colored name, rarity badge, type · equip slot.
    const typeBits = [esc(itemData.type || 'Item')];
    const gearSlot = getProp('gear_slot');
    if (gearSlot) typeBits.push(esc(String(gearSlot).replace(/_/g, ' ')));
    const header = `
        <div style="display:flex; gap:8px; padding:8px; background:#1a1a1a; border-bottom:1px solid ${glow ? rColor : '#3a3a3a'};">
            ${itemData.image ? `<img src="${esc(itemData.image)}" alt="" style="width:40px; height:40px; flex-shrink:0; image-rendering:pixelated; background:#111; border:1px solid #333; object-fit:contain;">` : ''}
            <div style="min-width:0;">
                <div style="color:${rColor}; font-weight:bold; font-size:13px; line-height:1.1;">${esc(itemData.name)}</div>
                <div style="font-size:9px; margin-top:2px;"><span style="color:${rColor}; text-transform:capitalize;">◆ ${esc(rarity)}</span> <span style="color:#777;">·</span> <span style="color:#9ca3af; text-transform:capitalize;">${typeBits.join(' · ')}</span></div>
            </div>
        </div>`;

    // Description + lore (notes).
    let lore = `<div style="padding:8px; line-height:1.4;"><div style="color:#d1d5db;">${esc(itemData.description || itemData.ai_description || 'No description available.')}</div>`;
    // Notes say what the item does in play — one line each.
    const notes = Array.isArray(itemData.notes) ? itemData.notes : (itemData.notes ? [itemData.notes] : []);
    if (notes.length) {
        lore += `<ul style="color:#a8b0bd; margin:4px 0 0; padding-left:12px; list-style:disc;">${notes.map((n) => `<li>${esc(n)}</li>`).join('')}</ul>`;
    }
    lore += `</div>`;

    // Combat.
    const combatRows = [];
    if (has(getProp('damage'))) {
        let dmg = esc(getProp('damage'));
        const dtype = getProp('damage_type') || getProp('damage-type');
        if (has(dtype)) dmg += ` ${esc(dtype)}`;
        combatRows.push(row('Damage', dmg, '#f87171'));
    }
    if (has(getProp('range'))) {
        const long = getProp('range_long') || getProp('range-long');
        // Ranges are in combat-grid squares (a longbow is 3/6), not feet.
        combatRows.push(row('Range', has(long) ? `${esc(getProp('range'))}/${esc(long)} squares` : `${esc(getProp('range'))} squares`, '#93c5fd'));
    }
    if (has(getProp('ac'))) combatRows.push(row('Armor Class', esc(getProp('ac')), '#93c5fd'));
    // Every worn piece is marked: "no armor" rules (unarmored defense, mage
    // armor, Bracers of Defense) read this one mark.
    const WORN_SLOTS = ['chest', 'legs', 'head', 'boots', 'gloves', 'neck', 'ring', 'bag', 'offhand'];
    if (WORN_SLOTS.includes(String(gearSlot || '').toLowerCase())) {
        const armor = getProp('counts_as_armor') === true;
        combatRows.push(row('Counts as armor', armor ? 'Yes' : 'No', '#93c5fd'));
    }

    // Consumable.
    const consumeRows = [];
    if (has(getProp('heal'))) consumeRows.push(row('Healing', esc(getProp('heal')), '#86efac'));
    const effects = props.effects || itemData.effects;
    if (Array.isArray(effects) && effects.length) {
        const label = (e) => {
            if (e.apply_effect) {
                const name = String(e.apply_effect).replace(/-/g, ' ');
                return e.chance && e.chance < 100 ? `${esc(name)} (${esc(e.chance)}%)` : esc(name);
            }
            return `${esc(e.type)} ${e.value > 0 ? '+' : ''}${esc(e.value)}`;
        };
        consumeRows.push(row('Effects', effects.map(label).join(', '), '#86efac'));
    }
    const cures = getProp('cures');
    if (Array.isArray(cures) && cures.length) consumeRows.push(row('Cures', cures.map(esc).join(', '), '#86efac'));
    if (getProp('escape')) consumeRows.push(row('Escape', 'Ends a fight, no roll', '#86efac'));
    if (has(getProp('restrain'))) consumeRows.push(row('Restrains', esc(getProp('restrain')), '#86efac'));
    const bonus = getProp('skill_bonus');
    if (bonus && typeof bonus === 'object') {
        const when = getProp('skill_bonus_when') === 'travel' ? ' while travelling' : ' while carried';
        for (const [skill, n] of Object.entries(bonus)) {
            consumeRows.push(row('Skill bonus', `+${esc(n)} ${esc(skill.charAt(0).toUpperCase() + skill.slice(1))}${when}`, '#fde68a'));
        }
    }

    // Container.
    const containRows = [];
    if (has(getProp('container_slots'))) containRows.push(row('Capacity', `${esc(getProp('container_slots'))} slots`, '#c4b5fd'));
    const allowed = getProp('allowed_types');
    if (Array.isArray(allowed) && allowed.length) containRows.push(row('Holds', allowed.map(esc).join(', '), '#c4b5fd'));

    // Condition: this one item's freshness, light, wear and charges.
    const conditionRows = conditionLines(itemId, slotEl)
        .map((c) => row(c.label, `<span style="color:${c.color};">${esc(c.text)}</span>`));

    // Details.
    const detailRows = [];
    // How many are in this stack (the slot's badge may shorten a gold stack).
    const held = count || Number(slotEl?.querySelector?.('[data-qty]')?.dataset.qty) || 0;
    if (held > 1) detailRows.push(row('In this stack', groupDigits(held), '#eee'));
    const value = getProp('value') ?? getProp('price');
    if (value && value > 0) detailRows.push(row('💰 Value', `${groupDigits(value)} gold`, '#fbbf24'));
    if (getProp('weight') > 0) detailRows.push(row('⚖️ Weight', `${esc(getProp('weight'))} lb`, '#9ca3af'));
    if (getProp('stack') > 1) detailRows.push(row('Stack', `up to ${esc(getProp('stack'))}`, '#9ca3af'));

    // Focus — the spell component this focus provides an unlimited amount of while
    // equipped (elemental-staff style). `provides` is the component's item id.
    const focusRows = [];
    const provides = getProp('provides');
    if (has(provides)) {
        const compName = getItemById(provides)?.name || String(provides).replace(/[-_]/g, ' ');
        focusRows.push(row('Provides', `∞ ${esc(compName)} (unlimited when equipped)`, '#c4b5fd'));
    }

    // Tags as describable chips.
    const tags = (itemData.tags || props.tags || []).filter((t) => typeof t === 'string' && !HIDDEN_ITEM_TAGS.has(t));
    let tagsHtml = '';
    if (tags.length) {
        const chips = tags.map((t) => {
            const desc = TAG_DESCRIPTIONS[t] || '';
            return `<span class="item-tag-chip" data-tag="${esc(t)}" title="${esc(desc)}" style="font-size:8px; background:#3a3a3a; color:#cbd5e1; padding:1px 6px; border-radius:6px; text-transform:capitalize; cursor:${desc ? 'help' : 'default'};">${esc(t.replace(/[-_]/g, ' '))}</span>`;
        }).join(' ');
        tagsHtml = `<div style="padding:0 8px 4px; display:flex; gap:3px; flex-wrap:wrap;">${chips}</div>
            <div id="item-tag-desc" style="padding:0 8px 6px; font-size:9px; color:#9ca3af;"></div>`;
    }

    content.innerHTML = header + lore
        + section('Condition', conditionRows)
        + section('Combat', combatRows)
        + section('In play', consumeRows)
        + section('Container', containRows)
        + section('Focus', focusRows)
        + section('Details', detailRows)
        + tagsHtml
        + `<button class="item-detail-close" style="width:100%; padding:5px; background:#0e7490; color:#fff; font-size:10px; border:none; border-top:1px solid #155e75; cursor:pointer;">Close</button>`;

    content.querySelector('.item-detail-close').addEventListener('click', () => modal.remove());

    // Tag click → show its description inline (no second modal).
    const descEl = content.querySelector('#item-tag-desc');
    content.querySelectorAll('.item-tag-chip').forEach((chip) => {
        chip.addEventListener('click', () => {
            const d = TAG_DESCRIPTIONS[chip.dataset.tag];
            if (descEl) descEl.innerHTML = d
                ? `<strong style="color:#cbd5e1; text-transform:capitalize;">${esc(chip.dataset.tag.replace(/[-_]/g, ' '))}:</strong> ${esc(d)}`
                : '';
        });
    });

    modal.appendChild(content);
    sceneContainer.appendChild(modal);
}

/**
 * Store a stack from inventory into the shared vault.
 *
 * The vault is one slot-less pool that ignores stack limits, so there is no free
 * slot to find and no building to name — the server resolves the keeper from
 * where the player is standing. It refuses only a container that still has
 * something inside it.
 */
export async function storeInVault(fromSlot, fromSlotType, quantity = 0) {
    await vaultTransfer('vault_deposit', {
        from_slot: fromSlot,
        from_slot_type: fromSlotType,
        quantity, // 0 = the whole stack
    }, 'Failed to store item');
}

/**
 * Deposit everything carried (general slots and backpack) into the vault, like
 * the OSRS bank's "deposit inventory". What you wear stays on; a container with
 * something inside, or a quest item, is refused and left where it is.
 */
export async function depositInventory() {
    const state = getGameStateSync();
    const general = Array.isArray(state.inventory) ? state.inventory : [];
    const backpack = state.equipment?.bag?.contents || [];
    const slots = [
        ...general.map((s, i) => ({ s, i, type: 'general' })),
        ...backpack.map((s, i) => ({ s, i, type: 'inventory' })),
    ].filter(({ s }) => s && s.item);
    if (!slots.length) {
        showMessage('You have nothing to deposit.', 'info');
        return;
    }
    let lastDelta = null, stored = 0, kept = 0;
    for (const { i, type } of slots) {
        try {
            const result = await gameAPI.sendAction('vault_deposit', { from_slot: i, from_slot_type: type, quantity: 0 });
            if (result.success) {
                stored++;
                if (result.delta) { deltaApplier.applyDelta(result.delta); lastDelta = result.delta; }
            } else {
                kept++;
            }
        } catch (_) {
            kept++;
        }
    }
    await refreshGameState(true);
    await updateCharacterDisplay();
    showMessage(kept ? `Deposited ${stored} stack(s); ${kept} couldn't go in.` : `Deposited ${stored} stack(s).`, kept ? 'yellow' : 'success');
    if (lastDelta?.vault) showVaultUI(lastDelta.vault);
}

/**
 * Withdraw a stack of one item from the shared vault.
 *
 * Carrying room still applies, so the server may hand back only part of it and
 * say so; the rest stays banked.
 */
export async function withdrawFromVault(itemId, quantity = 1, entry = -1) {
    // entry: the cell clicked, so two fish banked apart come out as clicked.
    await vaultTransfer('vault_withdraw', {
        item_id: itemId,
        quantity,
        entry: Number.isInteger(entry) ? entry : -1,
    }, 'Failed to withdraw item');
}

/**
 * Shared deposit/withdraw plumbing: run the action, apply the delta surgically
 * (a full refresh would rebuild the scene and tear down the vault overlay), then
 * re-render the vault from the authoritative state the server returned.
 */
async function vaultTransfer(action, params, failureText) {
    try {
        const result = await gameAPI.sendAction(action, params);
        if (!result.success) {
            showMessage(result.error || result.message || failureText, 'error');
            return;
        }

        if (result.delta) deltaApplier.applyDelta(result.delta);
        await refreshGameState(true);
        await updateCharacterDisplay();

        if (result.message) showMessage(result.message, result.color || 'yellow');

        const vaultData = result.delta?.vault;
        if (vaultData) {
            showVaultUI(vaultData);
        } else {
            logger.warn(`No vault data in ${action} delta - vault UI will not update`);
        }
    } catch (error) {
        logger.error(`${action} failed:`, error);
        showMessage(error?.message || failureText, 'error');
    }
}

/**
 * Page-wide listeners the context menu relies on. Live code — not part of the
 * old drag layer: it closes an open item menu on any click elsewhere, and stops
 * the browser's own right-click menu over item slots (slotInteractions.js opens
 * ours there instead).
 */
function initializeInventoryInteractions() {
    logger.info('Initializing inventory interactions');

    document.addEventListener('click', (e) => {
        // The container modal manages its own menu.
        if (e.target.closest('#container-context-menu')) return;
        if (activeContextMenu && !e.target.closest('.context-menu')) {
            closeContextMenu();
        }
    });

    document.addEventListener('contextmenu', (e) => {
        if (e.target.closest('#container-modal')) return; // container handles its own
        if (e.target.closest('[data-item-slot]') || e.target.closest('[data-slot]')) {
            e.preventDefault();
        }
    });
}

// Initialize when DOM is ready
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initializeInventoryInteractions);
} else {
    initializeInventoryInteractions();
}

// The item card, for menus outside the inventory (shop Info, vault Examine).
window.showItemDetails = showItemDetails;

logger.debug('Inventory interactions module loaded');

// slotQuantity reads how many items sit in a general/backpack slot (1 if unknown).
function slotQuantity(slot, slotType) {
    const state = getGameStateSync();
    const slots = slotType === 'general'
        ? (Array.isArray(state.inventory) ? state.inventory : [])
        : (state.equipment?.bag?.contents || []);
    return slots[slot]?.quantity || 1;
}

/**
 * Ask before destroying an item, in the game's own dialog style.
 * @returns {Promise<boolean>}
 */
function confirmDestroy(itemName, quantity) {
    return new Promise((resolve) => {
        const modal = document.createElement('div');
        modal.style.cssText = 'position:fixed;inset:0;background:rgba(0,0,0,0.7);z-index:100;display:flex;align-items:center;justify-content:center;padding:16px;';
        const what = quantity > 1 ? `${quantity}× ${itemName}` : itemName;
        modal.innerHTML = `
            <div style="background:#2a2a2a;border:2px solid #4a4a4a;padding:16px;max-width:320px;box-shadow:inset 1px 1px 0 #3a3a3a, inset -1px -1px 0 #000;color:#fff;font-size:12px;">
                <h3 style="margin:0 0 10px 0;font-weight:bold;">Destroy ${what}?</h3>
                <p style="margin:0 0 14px 0;color:#ccc;line-height:1.5;">It will be gone for good. If a quest needs it, you'll have to find another way.</p>
                <div style="display:flex;gap:10px;justify-content:flex-end;">
                    <button data-k="no" style="min-height:36px;padding:5px 15px;background:#3a3a3a;color:#fff;border:2px solid #4a4a4a;cursor:pointer;font-size:11px;">Keep it</button>
                    <button data-k="yes" style="min-height:36px;padding:5px 15px;background:#7a2a1a;color:#fff;border:2px solid #a04a3a;cursor:pointer;font-size:11px;">Destroy</button>
                </div>
            </div>`;
        const done = (ok) => { modal.remove(); resolve(ok); };
        modal.querySelector('[data-k="no"]').onclick = () => done(false);
        modal.querySelector('[data-k="yes"]').onclick = () => done(true);
        modal.addEventListener('click', (e) => { if (e.target === modal) done(false); });
        document.body.appendChild(modal);
        modal.querySelector('[data-k="no"]').focus();
    });
}
