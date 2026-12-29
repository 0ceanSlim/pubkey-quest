/**
 * Container System Module
 *
 * Handles opening containers and managing their contents.
 * Containers are items like bags, pouches, etc. that can store other items.
 *
 * @module systems/containers
 */

import { logger } from '../lib/logger.js';
import { gameAPI } from '../lib/api.js';
import { getGameStateSync, refreshGameState } from '../state/gameState.js';
import { getItemById } from '../state/staticData.js';
import { showMessage, showActionText } from '../ui/messaging.js';
import { updateAllDisplays } from '../ui/displayCoordinator.js';
import { inventoryDragState } from './inventoryInteractions.js';
import { wikiEnabled, openWiki, WIKI_LABEL } from '../lib/wiki.js';
import { attachConditionBar, attachLightBar, attachWearBar, attachChargeBar } from '../ui/conditionBar.js';
import { setStackCount } from '../lib/gold.js';

let currentOpenContainer = null;

/**
 * Open a container and show its contents
 * @param {string} itemId - Container item ID
 * @param {number} fromSlot - Inventory slot containing the container
 * @param {string} fromSlotType - Type of slot ('general', 'inventory', 'equipment')
 */
export async function openContainer(itemId, fromSlot, fromSlotType = 'general') {
    logger.info(`🎒 OPENING CONTAINER: ${itemId} from ${fromSlotType}[${fromSlot}]`);

    // Fetch item data to get container properties
    const itemData = getItemById(itemId);
    if (!itemData) {
        showMessage('❌ Container not found', 'error');
        return;
    }

    // Check if item is a container
    if (!itemData.tags || !itemData.tags.includes('container')) {
        showMessage('❌ This item is not a container', 'error');
        return;
    }

    // Parse container_slots from properties object or root
    let containerSlots = 10; // default
    if (itemData.container_slots) {
        containerSlots = parseInt(itemData.container_slots);
    } else if (itemData.properties && itemData.properties.container_slots) {
        containerSlots = parseInt(itemData.properties.container_slots);
    }

    // Parse allowed_types from properties object or root
    let allowedTypes = 'any'; // default
    if (itemData.allowed_types) {
        allowedTypes = itemData.allowed_types;
    } else if (itemData.properties && itemData.properties.allowed_types) {
        allowedTypes = itemData.properties.allowed_types;
    }

    // Parse allowed_items (specific item IDs that can be stored)
    let allowedItems = [];
    if (itemData.allowed_items) {
        allowedItems = Array.isArray(itemData.allowed_items) ? itemData.allowed_items : [itemData.allowed_items];
    } else if (itemData.properties && itemData.properties.allowed_items) {
        allowedItems = Array.isArray(itemData.properties.allowed_items) ? itemData.properties.allowed_items : [itemData.properties.allowed_items];
    }

    logger.debug('Container properties:', { containerSlots, allowedTypes, allowedItems });

    // Store current container info
    currentOpenContainer = {
        itemId: itemId,
        fromSlot: fromSlot,
        fromSlotType: fromSlotType,
        slots: containerSlots,
        allowedTypes: allowedTypes,
        allowedItems: allowedItems,
        contents: [] // Will be populated from save data
    };

    // Load container contents from save data
    const gameState = getGameStateSync();
    const inventory = gameState.character.inventory;

    // Find the container in inventory and get its contents
    let containerData = null;
    if (inventory && inventory.general_slots) {
        let slot = inventory.general_slots[fromSlot]; // positional, like the server
        if (slot && slot.item !== itemId) slot = null;
        if (slot && slot.contents) {
            containerData = slot.contents;
        }
    }

    // Initialize empty contents if not found
    if (!containerData) {
        containerData = [];
    }

    currentOpenContainer.contents = containerData;

    // Update modal display
    const modal = document.getElementById('container-modal');
    const title = document.getElementById('container-title');
    const icon = document.getElementById('container-icon');
    const usedSlots = document.getElementById('container-used-slots');
    const totalSlots = document.getElementById('container-total-slots');
    const typeRestriction = document.getElementById('container-type-restriction');
    const slotsGrid = document.getElementById('container-slots-grid');

    if (!modal || !title || !icon || !usedSlots || !totalSlots || !typeRestriction || !slotsGrid) {
        logger.error('Container modal elements not found in DOM');
        showMessage('❌ Container UI not available', 'error');
        return;
    }

    // Set container info
    title.textContent = itemData.name;
    icon.textContent = itemData.name.toLowerCase().includes('pouch') ? '👝' : '🎒';

    // Count actual non-null items
    const actualUsedSlots = containerData.filter(item => item && item.item).length;
    usedSlots.textContent = actualUsedSlots;
    totalSlots.textContent = containerSlots;

    // Show type restriction if not 'any'
    if (allowedTypes !== 'any') {
        // Handle both array and string types
        const typesText = Array.isArray(allowedTypes)
            ? allowedTypes.join(', ')
            : allowedTypes.replace('-', ' ');
        typeRestriction.textContent = `Only: ${typesText}`;
    } else {
        typeRestriction.textContent = 'Any items allowed';
    }

    // Render container slots
    await renderContainerSlots(slotsGrid, containerSlots, containerData);

    // Show modal
    modal.classList.remove('hidden');
    markOpenPouch(fromSlotType === 'general' ? fromSlot : null);
}

/**
 * Outline the pouch that's open, so with several you can see which one it is.
 * A style rule rather than a class on the slot, so it survives the inventory
 * redrawing its slots.
 */
function markOpenPouch(slot) {
    let style = document.getElementById('open-pouch-style');
    if (slot === null || slot === undefined) {
        style?.remove();
        return;
    }
    if (!style) {
        style = document.createElement('style');
        style.id = 'open-pouch-style';
        document.head.appendChild(style);
    }
    style.textContent = `#general-slots [data-item-slot="${Number(slot)}"] {
        box-shadow: inset 0 0 0 2px #ffffff !important;
        background-color: #3a3a3a !important;
    }`;
}

/**
 * Render container slots grid
 */
async function renderContainerSlots(grid, totalSlots, contents) {
    grid.innerHTML = '';

    // Fixed-size square cells (like the vault) — up to 5 across, then wrap.
    const cols = Math.min(totalSlots, 5);
    grid.style.gridTemplateColumns = `repeat(${cols}, 52px)`;
    grid.style.gridAutoRows = '52px';

    for (let i = 0; i < totalSlots; i++) {
        const slot = document.createElement('div');
        // Match inventory slot styling
        slot.className = 'relative cursor-pointer hover:bg-gray-800 flex items-center justify-center';
        slot.style.cssText = `aspect-ratio: 1; background: #1a1a1a; border-top: 2px solid #000000; border-left: 2px solid #000000; border-right: 2px solid #3a3a3a; border-bottom: 2px solid #3a3a3a; clip-path: polygon(3px 0, calc(100% - 3px) 0, 100% 3px, 100% calc(100% - 3px), calc(100% - 3px) 100%, 3px 100%, 0 calc(100% - 3px), 0 3px);`;
        slot.dataset.containerSlot = i;

        // Check if slot has an item
        const slotItem = contents[i];
        if (slotItem && slotItem.item) {
            // Get item data
            const itemData = getItemById(slotItem.item);
            if (itemData) {
                slot.setAttribute('data-item-id', slotItem.item);

                // Create image container (matching inventory structure)
                const imgDiv = document.createElement('div');
                imgDiv.className = 'w-full h-full flex items-center justify-center p-1';
                const img = document.createElement('img');
                img.src = `/res/img/items/${slotItem.item}.png`;
                img.alt = itemData.name;
                img.className = 'w-full h-full object-contain';
                img.style.imageRendering = 'pixelated';
                img.onerror = function() {
                    if (!this.dataset.fallbackAttempted) {
                        this.dataset.fallbackAttempted = 'true';
                        this.src = '/res/img/items/unknown.png';
                    }
                };
                imgDiv.appendChild(img);
                slot.appendChild(imgDiv);

                // Add quantity if > 1
                if (slotItem.quantity && slotItem.quantity > 1) {
                    const qty = document.createElement('div');
                    qty.className = 'absolute bottom-0 right-0 text-white font-bold';
                    qty.style.fontSize = '9px';
                    qty.style.textShadow = '1px 1px 2px #000';
                    setStackCount(qty, slotItem.item, slotItem.quantity);
                    slot.appendChild(qty);
                }

                // Freshness / burn time / wear / charges, as on the belt and in the pack.
                attachConditionBar(slot, slotItem.item, slotItem.t);
                attachLightBar(slot, slotItem.item, slotItem);
                attachWearBar(slot, slotItem.item, slotItem);
                attachChargeBar(slot, slotItem.item, slotItem);

                // Click (remove) and drag in/out are handled by the unified
                // pointer core (slotInteractions.js) via the data-container-slot
                // marker — see routeClick/routeDrop's 'container' surface.

                // Bind right-click for context menu (desktop)
                slot.addEventListener('contextmenu', (e) => {
                    logger.info(`⚡ Container contextmenu event fired for slot ${i}, item: ${slotItem.item}`);
                    e.preventDefault();
                    e.stopPropagation();
                    showContainerContextMenu(e, slotItem.item, i);
                });


                logger.debug(`✅ Bound events to container slot ${i} (${slotItem.item})`);
            }
        }
        // Empty slots stay empty beveled squares, like the vault.

        grid.appendChild(slot);
    }

    logger.info(`✅ Rendered ${totalSlots} container slots (${contents.filter(c => c && c.item).length} with items)`);
}

/**
 * Drag and drop handlers for containers
 */
let containerDraggedItem = null;
let containerDraggedFromSlot = null;

function handleContainerDragStart(e, itemId, slotIndex) {
    containerDraggedItem = itemId;
    containerDraggedFromSlot = slotIndex;
    e.target.style.opacity = '0.5';
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', itemId);
    logger.debug(`Drag start from container slot ${slotIndex}: ${itemId}`);
}

function handleContainerDragEnd(e) {
    e.target.style.opacity = '1';
    containerDraggedItem = null;
    containerDraggedFromSlot = null;
}

function handleContainerDragOver(e) {
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
}

async function handleContainerDrop(e, toSlotIndex) {
    e.preventDefault();

    // Check if dragging from container to container (reorder)
    if (containerDraggedItem !== null && containerDraggedFromSlot !== null) {
        if (containerDraggedFromSlot === toSlotIndex) {
            logger.debug('Cannot drop item on itself');
            return;
        }

        // Move item within container (not implemented in backend yet)
        logger.warn('Moving items within containers not yet implemented');
        return;
    }

    // Check if dragging from inventory to container
    if (inventoryDragState && inventoryDragState.itemId) {
        const itemId = inventoryDragState.itemId;
        const fromSlot = inventoryDragState.fromSlot;
        const fromType = inventoryDragState.fromType;

        logger.debug(`Adding to container: ${itemId} from ${fromType}[${fromSlot}]`);

        // Call backend API to add item to container
        try {
            const result = await gameAPI.sendAction('add_to_container', {
                item_id: itemId,
                from_slot: fromSlot,
                from_slot_type: fromType,
                container_slot: currentOpenContainer.fromSlot,
                container_slot_type: currentOpenContainer.fromSlotType,
                to_container_slot: toSlotIndex
            });

            if (result.success) {
                showActionText(result.message, result.color || 'green');

                // Refresh game state from backend
                await refreshGameState();
                await updateAllDisplays();

                // Refresh container display
                await openContainer(currentOpenContainer.itemId, currentOpenContainer.fromSlot, currentOpenContainer.fromSlotType);
            } else {
                showActionText(result.error, result.color || 'red');
            }
        } catch (error) {
            logger.error('Failed to add item to container:', error);
            showActionText('Failed to add item to container', 'red');
        }
    }
}

/** The currently open container (or null), for the pointer core. */
export function getOpenContainer() {
    return currentOpenContainer;
}

/**
 * Add an item from inventory into the currently open container. Used by the
 * pointer core for both click-to-add (when a container is open) and drag-into
 * the open-container modal.
 */
export async function addToOpenContainer(itemId, fromSlot, fromSlotType, toContainerSlot = -1) {
    if (!currentOpenContainer) return;
    try {
        const result = await gameAPI.sendAction('add_to_container', {
            item_id: itemId,
            from_slot: fromSlot,
            from_slot_type: fromSlotType,
            container_slot: currentOpenContainer.fromSlot,
            container_slot_type: currentOpenContainer.fromSlotType,
            to_container_slot: toContainerSlot,
        });
        if (result.success) {
            showActionText(result.message, result.color || 'green');
            await refreshGameState();
            await updateAllDisplays();
            await openContainer(currentOpenContainer.itemId, currentOpenContainer.fromSlot, currentOpenContainer.fromSlotType);
        } else {
            showActionText(result.error || result.message, result.color || 'red');
        }
    } catch (error) {
        logger.error('Failed to add item to container:', error);
        showActionText(error?.message || 'Failed to add item to container', 'red');
    }
}

/**
 * Remove item from container
 */
export async function removeFromContainer(slotIndex) {
    logger.info(`🔍 removeFromContainer called - slotIndex: ${slotIndex}`);

    if (!currentOpenContainer) {
        logger.warn('No open container');
        return;
    }

    const item = currentOpenContainer.contents[slotIndex];
    if (!item || !item.item) {
        logger.warn(`No item at slot ${slotIndex}`);
        return;
    }

    logger.info(`📤 Removing ${item.item} from container at slot ${slotIndex}`);

    try {
        // Call backend API to remove item from container
        const result = await gameAPI.sendAction('remove_from_container', {
            item_id: item.item,
            container_slot: currentOpenContainer.fromSlot,
            container_slot_type: currentOpenContainer.fromSlotType,
            from_container_slot: slotIndex
        });

        logger.info('Backend response:', result);

        if (result.success) {
            showActionText(result.message, result.color || 'green');

            // Refresh game state from backend
            await refreshGameState();
            await updateAllDisplays();

            // Refresh container display
            await openContainer(currentOpenContainer.itemId, currentOpenContainer.fromSlot, currentOpenContainer.fromSlotType);
        } else {
            showActionText(result.error, result.color || 'red');
        }
    } catch (error) {
        logger.error('Failed to remove item from container:', error);
        showActionText('Failed to remove item from container', 'red');
    }
}

/**
 * Move an item to another slot of the open pouch: onto an empty slot it moves,
 * onto another item it swaps, onto the same item it stacks (the server decides).
 */
export async function moveInOpenContainer(fromIndex, toIndex) {
    if (!currentOpenContainer || fromIndex === toIndex) return;
    if (currentOpenContainer.fromSlotType !== 'general') return; // pouches open from general slots
    try {
        const result = await gameAPI.sendAction('move_in_container', {
            container_slot: currentOpenContainer.fromSlot,
            from_container_slot: fromIndex,
            to_container_slot: toIndex,
        });
        if (!result.success) {
            showActionText(result.error || result.message || 'Cannot move that', result.color || 'red');
            return;
        }
        await refreshGameState();
        await updateAllDisplays();
        await openContainer(currentOpenContainer.itemId, currentOpenContainer.fromSlot, currentOpenContainer.fromSlotType);
    } catch (error) {
        logger.error('Failed to move item in container:', error);
        showActionText(error?.message || 'Cannot move that', 'red');
    }
}

/**
 * Show context menu for container items
 */
function showContainerContextMenu(e, itemId, slotIndex) {
    logger.info(`🖱️ showContainerContextMenu called - itemId: ${itemId}, slot: ${slotIndex}`);

    // Close any existing menu
    const existingMenu = document.getElementById('container-context-menu');
    if (existingMenu) {
        existingMenu.remove();
    }

    // Create context menu
    const menu = document.createElement('div');
    menu.id = 'container-context-menu';
    menu.className = 'absolute bg-gray-800 border-2 border-gray-600 text-white z-50';
    menu.style.left = `${e.pageX}px`;
    menu.style.top = `${e.pageY}px`;
    menu.style.minWidth = '120px';

    // Remove option
    const removeBtn = document.createElement('button');
    removeBtn.className = 'w-full px-3 py-1 text-left hover:bg-gray-700 text-xs';
    removeBtn.textContent = 'Remove';
    removeBtn.style.fontSize = '9px';
    removeBtn.onclick = (clickEvent) => {
        clickEvent.preventDefault();
        clickEvent.stopPropagation();
        logger.info(`🔘 Remove button clicked for slot ${slotIndex}`);
        removeFromContainer(slotIndex);
        menu.remove();
    };
    menu.appendChild(removeBtn);

    // A wizard's spellbook: commit a scroll to memory (learn the spell for good).
    const itemData = getItemById(itemId);
    const isWizard = (getGameStateSync()?.character?.class || '').toLowerCase() === 'wizard';
    if (isWizard && currentOpenContainer?.itemId === 'spellbook' && (itemData?.spell_id || itemData?.properties?.spell_id)) {
        const memBtn = document.createElement('button');
        memBtn.className = 'w-full px-3 py-1 text-left hover:bg-gray-700 text-xs border-t border-gray-700';
        memBtn.textContent = 'Commit to memory';
        memBtn.style.fontSize = '9px';
        memBtn.onclick = (clickEvent) => {
            clickEvent.preventDefault();
            clickEvent.stopPropagation();
            confirmMemorize(menu, slotIndex);
        };
        menu.appendChild(memBtn);
    }

    // Examine option
    const examineBtn = document.createElement('button');
    examineBtn.className = 'w-full px-3 py-1 text-left hover:bg-gray-700 text-xs border-t border-gray-700';
    examineBtn.textContent = 'Examine';
    examineBtn.style.fontSize = '9px';
    examineBtn.onclick = () => {
        window.showItemDetails?.(itemId);
        menu.remove();
    };
    menu.appendChild(examineBtn);

    if (wikiEnabled()) {
        const wikiBtn = document.createElement('button');
        wikiBtn.className = 'w-full px-3 py-1 text-left hover:bg-gray-700 text-xs border-t border-gray-700';
        wikiBtn.textContent = WIKI_LABEL;
        wikiBtn.style.fontSize = '9px';
        wikiBtn.onclick = () => {
            openWiki('Items', itemId);
            menu.remove();
        };
        menu.appendChild(wikiBtn);
    }

    document.body.appendChild(menu);

    // Close menu when clicking outside
    setTimeout(() => {
        document.addEventListener('click', function closeMenu(e) {
            if (!menu.contains(e.target)) {
                menu.remove();
                document.removeEventListener('click', closeMenu);
            }
        });
    }, 10);
}

/**
 * Ask the server what committing the scroll costs, then confirm in the menu.
 */
async function confirmMemorize(menu, slotIndex) {
    const c = currentOpenContainer;
    if (!c) return;
    try {
        const preview = await gameAPI.memorizeScroll(c.fromSlot, c.fromSlotType, slotIndex, true);
        if (!preview.success) {
            showActionText(preview.error || "You can't commit that to memory.", 'red', 3500);
            menu.remove();
            return;
        }
        menu.innerHTML = '';
        const msg = document.createElement('div');
        msg.className = 'px-3 py-1 text-xs';
        msg.style.cssText = 'font-size:8px; max-width:180px; line-height:1.4;';
        msg.textContent = preview.message;
        menu.appendChild(msg);
        const yes = document.createElement('button');
        yes.className = 'w-full px-3 py-1 text-left hover:bg-gray-700 text-xs border-t border-gray-700';
        yes.style.fontSize = '9px';
        yes.textContent = 'Commit to memory';
        yes.onclick = async (ev) => {
            ev.stopPropagation();
            menu.remove();
            const res = await gameAPI.memorizeScroll(c.fromSlot, c.fromSlotType, slotIndex, false);
            showActionText(res.success ? res.message : (res.error || 'Failed.'), res.success ? 'green' : 'red', 4000);
            if (res.success) {
                await refreshGameState();
                await updateAllDisplays();
                await openContainer(c.itemId, c.fromSlot, c.fromSlotType);
            }
        };
        const no = document.createElement('button');
        no.className = 'w-full px-3 py-1 text-left hover:bg-gray-700 text-xs border-t border-gray-700';
        no.style.fontSize = '9px';
        no.textContent = 'Cancel';
        no.onclick = (ev) => { ev.stopPropagation(); menu.remove(); };
        menu.appendChild(yes);
        menu.appendChild(no);
    } catch (error) {
        logger.error('Memorize preview failed:', error);
        menu.remove();
    }
}

/**
 * Close container modal
 */
export async function closeContainer() {
    const modal = document.getElementById('container-modal');
    if (modal) {
        modal.classList.add('hidden');
    }
    currentOpenContainer = null;
    markOpenPouch(null);

    // Remove any open container context menu
    const existingMenu = document.getElementById('container-context-menu');
    if (existingMenu) {
        existingMenu.remove();
    }

    // Refresh inventory display to show updated container
    await updateAllDisplays();
}

logger.debug('Container system module loaded');
