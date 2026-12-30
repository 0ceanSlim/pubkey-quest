/**
 * Location Display UI Module
 *
 * Handles location display, navigation, music, buildings, NPCs, and vault UI.
 * Provides the main location scene interface with district navigation.
 *
 * @module ui/locationDisplay
 */

import { logger } from '../lib/logger.js';
import { applyRarityIndicator } from './rarity.js';
import { gameAPI } from '../lib/api.js';
import { API_BASE_URL } from '../config/constants.js';
import { getGameStateSync, refreshGameState } from '../state/gameState.js';
import { getLocationById, getNPCById, getItemById } from '../state/staticData.js';
import { updateTimeDisplay, formatTime } from './timeDisplay.js';
import { showActionText, showMessage } from './messaging.js';
import { showSceneSpeech, hideSceneSpeech } from './sceneSpeech.js';
import { moveToLocation } from '../logic/mechanics.js';
import { updateAllDisplays } from './displayCoordinator.js';
import { eventBus } from '../lib/events.js';
import { loadEnvPOIs, getEnvPOIs, enterPOI, loadQuestSites, enterQuestSite } from './poiExplore.js';
import { getSocialState } from '../systems/socialPoll.js';
import { smoothClock } from '../systems/smoothClock.js';
import { createQuantityBar, formatCount } from './vaultControls.js';
import { setTownPace } from '../systems/dayCycle.js';
import { openScrollScribe } from './scrollScribe.js';
import { openWaystone } from './waystone.js';
// Imported normally, not on demand: an on-demand chunk imports the game entry
// as "../game.js", but the page loads it as game.js?v=…, so the browser ran the
// whole game a second time (two music players, an empty second game state).
import { openLockpicking } from './lockpicking.js';
import { openStartingGear } from './startingGear.js';
import { openSmithRepair } from './smithRepair.js';
import { openJeweller } from './jeweller.js';
import { openEnchanter } from './enchanter.js';
import { attachConditionBar, attachLightBar, attachWearBar, attachChargeBar } from './conditionBar.js';
import { play as playSfx } from '../systems/sfxSystem.js';
import { groupDigits, setStackCount } from '../lib/gold.js';

/** Deposit everything carried (imported lazily: inventoryInteractions imports this module). */
async function depositInventoryToVault() {
    const m = await import('../systems/inventoryInteractions.js');
    await m.depositInventory();
}

/** In a party but not leading it: the leader travels and leads the way in. */
function isPartyFollower() {
    const party = getSocialState()?.party;
    return Boolean(party && !party.you_lead);
}

// How close the player must be to a discovered POI's marker for its Enter
// button to appear. Expressed in in-game minutes of travel rather than a flat
// slice of the bar: a fixed fraction is both too generous on a long route (4%
// of a two-day crossing is hours of "arriving") and too mean on a short one,
// where a single tick can advance further than the window and skip the POI
// entirely. Clamped so it stays reachable on any route length.
const POI_ENTER_MINUTES = 12;
const POI_ENTER_WINDOW_MIN = 0.012;
const POI_ENTER_WINDOW_MAX = 0.04;

// poiEnterWindow converts POI_ENTER_MINUTES into a 0–1 progress window for the
// route being travelled. Falls back to the minimum when the route length is
// unknown.
function poiEnterWindow() {
    const travelTime = _travelViewMeta?.travelTime;
    if (!travelTime || travelTime <= 0) return POI_ENTER_WINDOW_MIN;
    const reach = POI_ENTER_MINUTES / travelTime;
    return Math.min(Math.max(reach, POI_ENTER_WINDOW_MIN), POI_ENTER_WINDOW_MAX);
}

// Module-level state
let lastDisplayedLocation = null;
let lastBuildingState = null;
let autoUpdateInitialized = false;
let isRendering = false; // Prevent duplicate renders
let renderTimeout = null; // For debouncing

/**
 * Fetch NPCs at current location from backend
 * @param {string} location - Location ID (e.g., "kingdom")
 * @param {string} district - District key (e.g., "center")
 * @param {string} building - Building ID (optional, empty string if not in building)
 * @returns {Promise<string[]>} Array of NPC IDs at this location
 */
async function fetchNPCsAtLocation(location, district, building = '', room = '') {
    try {
        const state = getGameStateSync();
        const timeOfDay = state.character?.time_of_day !== undefined ? state.character.time_of_day : 720;
        const districtId = `${location}-${district}`;

        const params = new URLSearchParams({
            location: location,
            district: districtId,
            time: timeOfDay.toString(),
            day: String(state.character?.current_day ?? 1)
        });

        if (building) {
            params.append('building', building);
        }
        if (room) {
            params.append('room', room); // room-scope NPC visibility inside a building (M2)
        }

        const response = await fetch(`/api/npcs/at-location?${params.toString()}`);
        if (!response.ok) {
            logger.error('Failed to fetch NPCs:', response.statusText);
            return [];
        }

        const data = await response.json();
        logger.debug('Fetched NPCs at location:', data);

        // Extract NPC IDs from response
        return data.map(npc => npc.npc_id);
    } catch (error) {
        logger.error('Error fetching NPCs at location:', error);
        return [];
    }
}

// ensureDpadStructure rebuilds the left column's 3×3 travel D-pad if it isn't
// currently there (e.g. it was replaced by "Exit Building" while inside a
// building). Idempotent when the D-pad is already present.
function ensureDpadStructure() {
    const nav = document.getElementById('navigation-buttons');
    if (!nav || document.getElementById('travel-center')) return;
    nav.innerHTML = `
        <h3 class="text-white text-[8px] font-bold uppercase mb-0.5 flex-shrink-0">Travel</h3>
        <div class="grid grid-cols-3 grid-rows-3 gap-0.5 flex-1 min-h-0">
            <div></div>
            <div id="travel-n" class="flex items-center justify-center min-w-0 min-h-0"></div>
            <div></div>
            <div id="travel-w" class="flex items-center justify-center min-w-0 min-h-0"></div>
            <div id="travel-center" class="flex items-center justify-center min-w-0 min-h-0"></div>
            <div id="travel-e" class="flex items-center justify-center min-w-0 min-h-0"></div>
            <div></div>
            <div id="travel-s" class="flex items-center justify-center min-w-0 min-h-0"></div>
            <div></div>
        </div>`;
}

// renderLeaveColumn turns the left column into the building "Leave" control —
// a single Exit Building button. The D-pad returns via ensureDpadStructure once
// you step back outside.
function renderLeaveColumn() {
    const nav = document.getElementById('navigation-buttons');
    if (!nav) return;
    nav.innerHTML = `<h3 class="text-white text-[8px] font-bold uppercase mb-0.5 flex-shrink-0">Leave</h3>`;
    const wrap = document.createElement('div');
    wrap.className = 'flex flex-col gap-0.5';
    const exitBtn = createLocationButton('Exit Building', () => exitBuilding(), 'building');
    exitBtn.style.fontSize = '9px';
    wrap.appendChild(exitBtn);
    nav.appendChild(wrap);
}

/**
 * Display current location with navigation, buildings, and NPCs
 * Main location rendering function
 */
export async function displayCurrentLocation() {
    // Prevent duplicate renders - if already rendering, skip
    if (isRendering) {
        logger.debug('Location display already rendering, skipping duplicate call');
        return;
    }

    isRendering = true;

    try {
        // Initialize auto-update listeners on first call
        if (!autoUpdateInitialized) {
            initializeAutoUpdate();
            autoUpdateInitialized = true;
        }

        const state = getGameStateSync();
        const cityId = state.location?.current;
        const districtKey = state.location?.district || 'center';

        if (!cityId) return;

        // Check if player is in an environment (traveling)
        const currentLocData = getLocationById(cityId);
        if (currentLocData && currentLocData.location_type === 'environment') {
            setTownPace(false);
            displayTravelView(state, currentLocData);
            return;
        }
        setTownPace(true); // time runs slower in town

        // Restore normal grid layout if coming back from travel view
        restoreActionButtonsLayout();

        // Check if player is in a building that just closed and eject them
        await checkAndEjectFromClosedBuilding();

    // Construct full district ID from city + district (e.g., "village-west-east")
    const districtId = `${cityId}-${districtKey}`;
    const currentLocationId = districtId;  // For compatibility with rest of function

    logger.debug('Display location:', { cityId, districtKey, districtId });

    // Get the city data (for image, music)
    const cityData = getLocationById(cityId);
    if (!cityData) {
        logger.error('City not found:', cityId);
        return;
    }

    // Get the district data (for description, buildings, connections)
    const locationData = getLocationById(districtId);
    if (!locationData) {
        logger.error('District not found:', districtId);
        return;
    }

    logger.debug('City data:', cityData);
    logger.debug('District data:', locationData);

    // Update scene image (use city's image for all districts)
    const sceneImage = document.getElementById('scene-image');
    if (sceneImage && cityData.image) {
        sceneImage.src = cityData.image;
        sceneImage.alt = cityData.name;
    }

    // Update music (use city's music for all districts)
    if (cityData.music && window.musicSystem) {
        window.musicSystem.playLocationMusic();
    }

    // Update city name (top of scene)
    const cityName = document.getElementById('city-name');
    if (cityName) {
        cityName.textContent = cityData.name;
    }

    // Update district name (bottom of scene)
    const districtName = document.getElementById('district-name');
    if (districtName) {
        districtName.textContent = locationData.name;
    }

    // Update time of day display
    updateTimeDisplay();

    // Show location description in action text (white color) - only when:
    // 1. District changes (moving between districts)
    // 2. Exiting a building (going from building to outdoors)
    // NOT when entering a building
    const currentBuildingId = state.location?.building || '';
    const districtOnlyKey = `${cityId}-${districtKey}`;
    const wasInBuilding = lastBuildingState !== null && lastBuildingState !== '';
    const isInBuilding = currentBuildingId !== '';
    const exitedBuilding = wasInBuilding && !isInBuilding;
    const districtChanged = lastDisplayedLocation !== districtOnlyKey;

    if (locationData.description && (districtChanged || exitedBuilding)) {
        showActionText(locationData.description, 'white');
        lastDisplayedLocation = districtOnlyKey;
    }

    // Track building state for next time
    lastBuildingState = currentBuildingId;

    // Generate location actions based on city district structure
    const navContainer = document.getElementById('navigation-buttons');
    const buildingContainer = document.getElementById('building-buttons');
    const npcContainer = document.getElementById('npc-buttons');

    // NOTE: We no longer clear containers here - instead we build fragments and replace atomically below
    // This reduces flicker by minimizing the time containers are empty

    // Get district data from location
    let districtData = null;
    if (locationData.properties?.districts) {
        // Find the current district
        for (const district of Object.values(locationData.properties.districts)) {
            if (district.id === currentLocationId) {
                districtData = district;
                break;
            }
        }
    }

    // If we have district data, use it; otherwise fall back to location data
    const currentData = districtData || locationData;
    logger.debug('Current data for buttons:', currentData);

    // Get connections - check both direct and properties.connections
    const connections = currentData.connections || currentData.properties?.connections;
    let buildings = currentData.buildings || currentData.properties?.buildings;

    // Fetch NPCs from backend (room-scoped when inside a building)
    const currentRoomId = state.location?.room || '';
    let npcs = [];
    await fetchNPCsAtLocation(cityId, districtKey, currentBuildingId, currentRoomId).then(npcData => {
        npcs = npcData || [];
    });

    // Inside a building the bottom bar is re-tasked per context (rendered column by
    // column below): Left = Exit Building, Middle = Rooms (or Exit Room when you're
    // in one), Right = the people + actions for the room you're in. Outdoors none of
    // this applies and the bar stays travel / buildings / people.
    const inBuilding = !!currentBuildingId;
    let inSubRoom = false;        // standing in a sub-room, not the common/default room
    let defaultRoom = '';         // the common room — where Exit Room returns you
    let enterableRooms = [];      // sub-rooms you can move into from the common room
    let canSleepHere = false;     // standing in the room you've rented
    let keepRoomCost = 0;         // ...and tomorrow night is still to pay for
    if (inBuilding && buildings) {
        const currentBuilding = buildings.find(b => b.id === currentBuildingId);
        if (currentBuilding) {
            const roomData = await fetchRoomsInBuilding();
            defaultRoom = roomData.default_room || '';
            const currentRoom = roomData.current_room || '';
            inSubRoom = !!(defaultRoom && currentRoom && currentRoom !== defaultRoom);
            enterableRooms = (roomData.rooms || []).filter(rm => !rm.is_current);
            canSleepHere = !!(roomData.rooms || []).find(rm => rm.is_current && rm.sleepable);
            keepRoomCost = (roomData.rooms || []).find(rm => rm.is_current)?.keep_cost || 0;

            // Scene header: "Building — Room"
            const districtNameEl = document.getElementById('district-name');
            if (districtNameEl) {
                const here = (roomData.rooms || []).find(rm => rm.is_current);
                districtNameEl.textContent = here ? `${currentBuilding.name} — ${here.name}` : currentBuilding.name;
            }
        }
    }

    // 1. LEFT COLUMN — the travel D-pad outdoors; "Exit Building" once you're inside.
    if (inBuilding) {
        renderLeaveColumn();
    } else {
    ensureDpadStructure();
    logger.debug('Navigation connections:', connections);
    if (connections) {
        // Clear all D-pad slots first
        ['travel-n', 'travel-s', 'travel-e', 'travel-w', 'travel-center'].forEach(slotId => {
            const slot = document.getElementById(slotId);
            if (slot) slot.innerHTML = '';
        });

        Object.entries(connections).forEach(([direction, connectionId]) => {
            logger.debug(`Processing connection: ${direction} -> ${connectionId}`);
            const connectedLocation = getLocationById(connectionId);
            logger.debug(`Found location:`, connectedLocation);

            if (connectedLocation) {
                // Map direction to D-pad slot
                const slotMap = {
                    'north': 'travel-n',
                    'south': 'travel-s',
                    'east': 'travel-e',
                    'west': 'travel-w',
                    'center': 'travel-center'
                };

                const slotId = slotMap[direction.toLowerCase()];
                const slot = document.getElementById(slotId);

                if (slot) {
                    // Determine button type based on location_type
                    const buttonType = connectedLocation.location_type === 'environment' ? 'environment' : 'navigation';

                    const button = createLocationButton(
                        connectedLocation.name || direction.toUpperCase(),
                        () => moveToLocation(connectionId),
                        buttonType
                    );
                    button.className += ' w-full h-full';
                    slot.appendChild(button);
                } else {
                    logger.warn(`No slot found for ${direction} (${slotId})`);
                }
            } else {
                logger.warn(`No location found for ${direction} -> ${connectionId}`);
            }
        });
    } else {
        logger.debug('No connections found for this location');
    }
    }

    // 2. MIDDLE COLUMN — town buildings outdoors; the building's Rooms (or Exit Room) inside.
    if (buildingContainer) {
        const buildingHeader = buildingContainer.querySelector('h3');
        if (buildingHeader) buildingHeader.textContent = inBuilding ? 'Rooms' : 'Buildings';
        const buildingButtonContainer = buildingContainer.querySelector('div');
        const buildingFragment = document.createDocumentFragment();
        // Get current time of day from game state in minutes (0-1439)
        const timeInMinutes = state.character?.time_of_day !== undefined ? state.character.time_of_day : 720;

        if (inBuilding) {
            // In a sub-room → a single "Exit Room" back to the common room. In the
            // common room → the rooms you can enter (teal; locked rooms show 🔒).
            // A building with no sub-rooms leaves this column empty (collapses).
            if (inSubRoom) {
                const exitRoomBtn = createLocationButton('Exit Room', () => moveToRoom(defaultRoom, true, ''), 'building');
                exitRoomBtn.style.fontSize = '9px';
                buildingFragment.appendChild(exitRoomBtn);
            } else {
                enterableRooms.forEach(rm => {
                    const label = rm.accessible ? rm.name : `🔒 ${rm.name}`;
                    // A locked door you could pick (or one you jammed) gets the
                    // lock's choices instead of a flat refusal.
                    const onClick = !rm.accessible && (rm.pickable || rm.jammed)
                        ? () => approachLockedDoor(rm)
                        : () => moveToRoom(rm.id, rm.accessible, rm.locked_reason);
                    const roomBtn = createLocationButton(
                        label,
                        onClick,
                        rm.accessible ? 'room' : 'building-closed'
                    );
                    if (!rm.accessible) roomBtn.classList.add('opacity-60');
                    buildingFragment.appendChild(roomBtn);
                });
            }
        } else if (buildings && buildings.length > 0) {
            buildings.forEach(building => {
                // Check if building is currently open (pass time in minutes)
                const isOpen = isBuildingOpen(building, timeInMinutes);
                buildingFragment.appendChild(buildingButton(building, isOpen));
            });
        }

        // Hidden places found in this district (city POIs, e.g. a thieves' den).
        // A party follower goes in when the leader does.
        if (!inBuilding && !isPartyFollower()) {
            const hidden = await loadEnvPOIs();
            hidden.forEach((p) => {
                const b = createLocationButton(`🗺️ ${p.name}`, () => enterPOI(p.id), 'building');
                if (p.description) b.dataset.tip = p.description;
                b.dataset.wiki = `Locations/${p.id}`;
                b.dataset.wikiName = p.name;
                buildingFragment.appendChild(b);
            });
        }

        if (!inBuilding && !(buildings && buildings.length) && !buildingFragment.childNodes.length) {
            // No buildings in this district
            const emptyMessage = document.createElement('div');
            emptyMessage.className = 'text-gray-400 text-xs p-2 text-center italic';
            emptyMessage.textContent = 'No buildings here.';
            buildingFragment.appendChild(emptyMessage);
        }

        // Atomic replace - minimizes flicker
        buildingButtonContainer.replaceChildren(buildingFragment);
    }

    // 3. RIGHT COLUMN — the people in this room, plus the actions you can take here.
    // Outdoors it's just the people; inside a building the room's actions (Sleep in
    // your rented room, Play Show when one's booked) sit alongside them.
    if (npcContainer) {
        const npcHeader = npcContainer.querySelector('h3');
        if (npcHeader) npcHeader.textContent = inBuilding ? 'People & Actions' : 'People';
        const npcButtonContainer = npcContainer.querySelector('div');
        const npcFragment = document.createDocumentFragment();
        const timeInMinutes = state.character?.time_of_day !== undefined ? state.character.time_of_day : 720;

        // People present in this room (already room-scoped by the NPC fetch above).
        (npcs || []).forEach(npcId => {
            const npcData = getNPCById(npcId);
            const displayName = npcData ? npcData.name : npcId.replace(/_/g, ' ');
            const button = createLocationButton(displayName, () => talkToNPC(npcId), 'npc');
            button.dataset.npcId = npcId; // For delta applier
            button.dataset.wiki = `NPCs/${npcId}`;
            button.dataset.wikiName = displayName;
            npcFragment.appendChild(button);
        });

        // Room actions (in-building only): Sleep in your rented room, Play Show when ready.
        let actionCount = 0;

        // The waystone in a starting city's town square.
        if (!inBuilding && cityData?.waystone?.district === districtKey) {
            const wsBtn = createLocationButton('🌀 Waystone', () => openWaystone(), 'action');
            if (cityData.waystone.description) wsBtn.dataset.tip = cityData.waystone.description;
            npcFragment.appendChild(wsBtn);
            actionCount++;
        }

        // A way into a quest's own place (the breach in the cellar wall), while
        // the quest is on a stage that uses it.
        const sites = await loadQuestSites();
        sites.forEach(site => {
            const siteBtn = createLocationButton(`🕳️ ${site.label}`, () => enterQuestSite(site.quest_id, site.site_id), 'action');
            if (site.description) siteBtn.dataset.tip = site.description;
            npcFragment.appendChild(siteBtn);
            actionCount++;
        });
        if (inBuilding) {
            // Only in the rented room itself — not the galley or the cellar.
            if (canSleepHere) {
                const sleepButton = createLocationButton('Sleep', () => sleepInRoom(), 'action');
                npcFragment.appendChild(sleepButton);
                actionCount++;
            }
            // Pay for another night without walking down to the desk.
            if (keepRoomCost > 0) {
                const keepBtn = createLocationButton(`Keep Room (${groupDigits(keepRoomCost)}g)`, () => keepRoom(), 'action');
                keepBtn.dataset.tip = 'Pay the innkeeper for another night, with breakfast. Check-out is 10 AM the morning after.';
                npcFragment.appendChild(keepBtn);
                actionCount++;
            }
            // A scribing station (temple, herbary, mage tower), for anyone with spell slots.
            const here = (buildings || []).find(b => b.id === currentBuildingId);
            const isCaster = Object.keys(state.character?.spell_slots || {}).length > 0;
            if (here?.crafting_stations?.length && isCaster) {
                const scribeBtn = createLocationButton('📜 Scribe', () => openScrollScribe(), 'action');
                npcFragment.appendChild(scribeBtn);
                actionCount++;
            }
            if (checkIfShowReady(currentBuildingId, timeInMinutes)) {
                const showButton = createLocationButton('Play Show', () => performShow(), 'action');
                npcFragment.appendChild(showButton);
                actionCount++;
            }
        }

        // Empty-state message only when there's truly nothing here.
        if ((npcs || []).length === 0 && actionCount === 0) {
            const emptyMessage = document.createElement('div');
            emptyMessage.className = 'empty-message text-gray-400 text-xs p-2 text-center italic';
            emptyMessage.textContent = inBuilding ? 'Nothing to do here.' : 'No one here. Check buildings.';
            npcFragment.appendChild(emptyMessage);
        }

        // Atomic replace - minimizes flicker
        npcButtonContainer.replaceChildren(npcFragment);
        // Other players standing here join the NPCs (social UI).
        window.socialUI?.renderPlayersHere();
    }
    } finally {
        // Always reset rendering flag
        isRendering = false;
        // This render awaits the server (NPCs, rooms, POIs), so a fight can start
        // while it's in flight and the buttons above land on top of combat's.
        eventBus.emit('location:rendered');
    }
}

// ============================================================================
// TRAVEL VIEW
// ============================================================================

/**
 * Display travel view when player is in an environment
 * Shows full-width progress bar, environment info, and travel controls
 * @param {Object} state - Current game state
 * @param {Object} envData - Environment location data
 */
function displayTravelView(state, envData) {
    const envName = envData.name || state.location.current;
    const envDescription = envData.description || '';
    const travelProgress = state.location?.travel_progress || 0;
    const travelTime = envData.properties?.travel_time || 1440;
    const connects = envData.properties?.connects || envData.connections || [];

    // Parse origin/destination from connects and district
    const originDistrict = state.location?.raw_district || '';
    let originCity = '', destCity = '', originName = '', destName = '';

    for (const connectId of connects) {
        const lastHyphen = connectId.lastIndexOf('-');
        const city = lastHyphen > -1 ? connectId.substring(0, lastHyphen) : connectId;
        const cityData = getLocationById(city);
        const name = cityData ? cityData.name : city;

        if (connectId === originDistrict) {
            originCity = city;
            originName = name;
        } else {
            destCity = city;
            destName = name;
        }
    }

    // Store travel metadata for updateTravelProgress to use
    _travelViewMeta = { travelTime, originName, destName, envId: envData.id || state.location.current };

    const progressPct = Math.min(Math.floor(travelProgress * 100), 100);
    const timeRemainingStr = formatTravelTimeRemaining(travelTime, travelProgress);

    // Update scene image - try environment-specific image, fall back to merchants-highway
    const sceneImage = document.getElementById('scene-image');
    if (sceneImage) {
        const envId = envData.id || state.location.current;
        sceneImage.src = `/res/img/environments/${envId}.png`;
        sceneImage.alt = envName;
        sceneImage.onerror = function() {
            this.onerror = null;
            this.src = '/res/img/environments/merchants-highway.png';
        };
    }

    // Update city name to show environment
    const cityNameEl = document.getElementById('city-name');
    if (cityNameEl) {
        cityNameEl.textContent = envName;
    }

    // Update district name to show progress
    const districtNameEl = document.getElementById('district-name');
    if (districtNameEl) {
        districtNameEl.textContent = `${originName} → ${destName}`;
    }

    // Update time display
    updateTimeDisplay();

    // Show environment description and unlock/play music on first entry
    if (lastDisplayedLocation !== state.location.current) {
        if (envDescription) {
            showActionText(envDescription, 'white');
        }
        lastDisplayedLocation = state.location.current;

        // Play the environment's music track (unlocked by backend on start_travel)
        if (window.musicSystem) {
            window.musicSystem.playLocationMusic();
        }
    }

    const isStopped = state.location?.travel_stopped || false;

    // Replace the entire action-buttons grid with a travel-specific layout
    const actionButtons = document.getElementById('action-buttons');
    if (!actionButtons) return;

    // Switch from 3-column grid to single-column travel layout. A conversation
    // on the road (a merchant at a POI) keeps the buttons hidden until it ends.
    actionButtons.innerHTML = '';
    actionButtons.dataset.layout = 'travel';
    actionButtons.style.display = _dialogueOpen ? 'none' : 'flex';
    actionButtons.style.flexDirection = 'column';
    actionButtons.style.gap = '4px';
    actionButtons.style.padding = '4px';

    // -- Full-width progress bar section --
    const progressSection = document.createElement('div');
    progressSection.style.cssText = 'width: 100%; display: flex; flex-direction: column; gap: 2px;';

    // Origin → Destination labels
    const labels = document.createElement('div');
    labels.style.cssText = 'display: flex; justify-content: space-between; width: 100%; font-size: 7px; color: #9ca3af;';
    labels.innerHTML = `<span>${originName}</span><span>${destName}</span>`;
    progressSection.appendChild(labels);

    // Progress bar container (holds the fill plus the discovered-POI markers)
    const barContainer = document.createElement('div');
    barContainer.id = 'travel-bar-container';
    barContainer.style.cssText = 'width: 100%; height: 10px; background: #1a1a1a; border: 1px solid #4a4a4a; position: relative;';

    const barFill = document.createElement('div');
    barFill.id = 'travel-progress-bar';
    barFill.style.cssText = `width: ${progressPct}%; height: 100%; background: linear-gradient(90deg, #16a34a, #22c55e); transition: width 0.4s ease;`;
    barContainer.appendChild(barFill);
    progressSection.appendChild(barContainer);

    // Progress text (percentage and time remaining)
    const progressText = document.createElement('div');
    progressText.id = 'travel-progress-text';
    progressText.style.cssText = 'font-size: 8px; color: #fbbf24; text-align: center;';
    progressText.textContent = `${progressPct}% — ${timeRemainingStr} remaining`;
    progressSection.appendChild(progressText);

    actionButtons.appendChild(progressSection);

    // -- Enter buttons for discovered POIs the player has reached --
    // Populated by paintPOIEnterButtons; hidden until a POI is in range. Sits
    // above the travel controls so reaching a point of interest is the prominent
    // choice without crowding out Stop/Continue.
    const poiEnterRow = document.createElement('div');
    poiEnterRow.id = 'poi-enter-row';
    poiEnterRow.style.cssText = 'width: 100%; display: none; gap: 4px; flex-wrap: wrap;';
    actionButtons.appendChild(poiEnterRow);

    // -- Full-width travel control buttons --
    const controlsSection = document.createElement('div');
    controlsSection.style.cssText = 'width: 100%; display: flex; gap: 4px; flex: 1;';

    if (isPartyFollower()) {
        const follow = document.createElement('div');
        follow.style.cssText = 'flex: 1; text-align: center; color: #fbbf24; font-size: 8px; padding: 4px;';
        follow.textContent = '👑 Your party leader sets the pace.';
        controlsSection.appendChild(follow);
    } else if (isStopped) {
        const continueBtn = createLocationButton('Continue Journey', () => resumeTravel(), 'building');
        continueBtn.style.flex = '1';
        continueBtn.style.fontSize = '9px';
        controlsSection.appendChild(continueBtn);
        const turnBackBtn = createLocationButton('Turn Back', () => turnBack(), 'environment');
        turnBackBtn.style.flex = '1';
        turnBackBtn.style.fontSize = '9px';
        controlsSection.appendChild(turnBackBtn);
    } else {
        const stopBtn = createLocationButton('Stop & Rest', () => stopTravel(), 'environment');
        stopBtn.style.flex = '1';
        stopBtn.style.fontSize = '9px';
        controlsSection.appendChild(stopBtn);
    }

    actionButtons.appendChild(controlsSection);

    // -- Status message --
    const statusMsg = document.createElement('div');
    statusMsg.style.cssText = 'text-align: center; color: #9ca3af; font-size: 8px; font-style: italic;';
    statusMsg.textContent = isStopped ? 'Resting in the wilderness.' : 'Traveling...';
    actionButtons.appendChild(statusMsg);

    // Travellers near you on this road (social UI).
    window.socialUI?.renderPlayersHere();

    // Load this environment's discovered POIs, then paint markers + any in-range
    // Enter buttons. Fire-and-forget: the bar is already on screen.
    loadEnvPOIs().then(() => {
        paintPOIMarkers();
        paintPOIEnterButtons(travelProgress);
    });
}

// paintPOIMarkers draws a pin on the progress bar for each discovered POI in the
// current environment, at its position along the route.
function paintPOIMarkers() {
    const container = document.getElementById('travel-bar-container');
    if (!container) return;
    // Called on every tick: redraw only when the list changes, so a pin being
    // hovered isn't swapped out from under the mouse (and its tip with it).
    const pois = getEnvPOIs();
    const key = pois.map((p) => `${p.id}@${p.position}`).join('|');
    if (container.dataset.poiKey === key) return;
    container.dataset.poiKey = key;
    container.querySelectorAll('.poi-marker').forEach((m) => m.remove());
    pois.forEach((p) => {
        const pct = Math.min(Math.max(p.position * 100, 0), 100);
        const dot = document.createElement('div');
        dot.className = 'poi-marker';
        // Name the place on hover with the game's own tip (hoverTip.js): instant
        // and styled, unlike the browser's title tooltip.
        dot.dataset.tip = p.name;
        dot.dataset.wiki = `Locations/${p.id}`;
        dot.dataset.wikiName = p.name;
        dot.style.cssText =
            `position:absolute; top:-3px; left:${pct}%; transform:translateX(-50%); width:5px; height:16px; ` +
            'background:#fbbf24; border:1px solid #000; cursor:help; box-shadow:0 0 3px rgba(251,191,36,0.8);';
        container.appendChild(dot);
    });
}

// paintPOIEnterButtons shows an Enter button for each discovered POI within
// reach of the current progress, and hides the row when none are near.
function paintPOIEnterButtons(progress) {
    const row = document.getElementById('poi-enter-row');
    if (!row) return;
    const reach = poiEnterWindow();
    const near = getEnvPOIs().filter((p) => Math.abs(progress - p.position) <= reach);
    // Called on every tick. Rebuilding the buttons each time swapped the one
    // under the mouse between press and release, so the click never landed
    // (it took several tries to get in): leave them alone unless the set changes.
    const follower = isPartyFollower();
    const key = follower ? 'follower' : near.map((p) => p.id).join('|');
    if (row.dataset.poiKey === key) return;
    row.dataset.poiKey = key;
    row.innerHTML = '';
    // Followers go in when the leader does.
    if (!near.length || follower) {
        row.style.display = 'none';
        return;
    }
    row.style.display = 'flex';
    near.forEach((p) => {
        const btn = createLocationButton(`🗺️ Enter: ${p.name}`, () => enterPOI(p.id), 'building');
        btn.style.flex = '1';
        btn.style.fontSize = '9px';
        row.appendChild(btn);
    });
}

/**
 * Format travel time remaining as a human-readable string
 * @param {number} travelTime - Total travel time in minutes
 * @param {number} progress - Current progress 0.0-1.0
 * @returns {string} Formatted time string
 */
function formatTravelTimeRemaining(travelTime, progress) {
    const minutesRemaining = Math.ceil(travelTime * (1.0 - progress));
    const daysLeft = Math.floor(minutesRemaining / 1440);
    const hoursLeft = Math.floor((minutesRemaining % 1440) / 60);
    const minsLeft = minutesRemaining % 60;
    let timeRemaining = '';
    if (daysLeft > 0) timeRemaining += `${daysLeft}d `;
    if (hoursLeft > 0 || daysLeft > 0) timeRemaining += `${hoursLeft}h `;
    timeRemaining += `${minsLeft}m`;
    return timeRemaining;
}

// Module-level metadata for travel view updates (set by displayTravelView, read by updateTravelProgress)
let _travelViewMeta = null;

/**
 * Restore action-buttons to normal 3-column grid layout after leaving travel view.
 * Travel view replaces the innerHTML and changes display to flex, so we need to
 * rebuild the original structure when returning to a city.
 */
export function restoreActionButtonsLayout() {
    const actionButtons = document.getElementById('action-buttons');
    if (!actionButtons) return;

    // Check if we need to restore (the travel view marks its layout)
    if (actionButtons.dataset.layout === 'travel') {
        // Reset to original grid layout
        delete actionButtons.dataset.layout;
        actionButtons.style.display = _dialogueOpen ? 'none' : '';
        actionButtons.style.flexDirection = '';
        actionButtons.style.gap = '';
        actionButtons.style.padding = '';
        actionButtons.className = 'grid grid-cols-3 gap-1 h-full';

        // Rebuild the original column structure
        actionButtons.innerHTML = `
            <div id="navigation-buttons" class="flex flex-col gap-0.5 min-w-0 overflow-hidden">
                <h3 class="text-white text-[8px] font-bold uppercase mb-0.5 flex-shrink-0">Travel</h3>
                <div class="grid grid-cols-3 grid-rows-3 gap-0.5 flex-1 min-h-0">
                    <div></div>
                    <div id="travel-n" class="flex items-center justify-center min-w-0 min-h-0"></div>
                    <div></div>
                    <div id="travel-w" class="flex items-center justify-center min-w-0 min-h-0"></div>
                    <div id="travel-center" class="flex items-center justify-center min-w-0 min-h-0"></div>
                    <div id="travel-e" class="flex items-center justify-center min-w-0 min-h-0"></div>
                    <div></div>
                    <div id="travel-s" class="flex items-center justify-center min-w-0 min-h-0"></div>
                    <div></div>
                </div>
            </div>
            <div id="building-buttons" class="flex flex-col gap-0.5">
                <h3 class="text-white text-[8px] font-bold uppercase mb-0.5">Buildings</h3>
                <div class="flex flex-col gap-0.5 overflow-y-auto"></div>
            </div>
            <div id="npc-buttons" class="flex flex-col gap-0.5">
                <h3 class="text-white text-[8px] font-bold uppercase mb-0.5">People</h3>
                <div class="flex flex-col gap-0.5 overflow-y-auto"></div>
            </div>
        `;

        // Clear travel metadata
        _travelViewMeta = null;
        logger.debug('Restored action-buttons to normal grid layout');
    }
}

/**
 * Update travel progress bar and text (called from tick manager on each tick)
 * @param {number} progress - 0.0 to 1.0
 */
export function updateTravelProgress(progress) {
    const bar = document.getElementById('travel-progress-bar');
    if (bar) {
        const pct = Math.min(Math.floor(progress * 100), 100);
        bar.style.width = `${pct}%`;
    }

    // Also update the progress text (percentage and time remaining)
    const textEl = document.getElementById('travel-progress-text');
    if (textEl && _travelViewMeta) {
        const pct = Math.min(Math.floor(progress * 100), 100);
        const timeStr = formatTravelTimeRemaining(_travelViewMeta.travelTime, progress);
        textEl.textContent = `${pct}% — ${timeStr} remaining`;
    }

    // Surface/hide Enter buttons as the player passes discovered POIs (markers are
    // static; this uses the already-cached env POI list, so it's cheap per tick).
    paintPOIMarkers();
    paintPOIEnterButtons(progress);
}

/**
 * Stop travel (player stops moving, time keeps flowing)
 */
async function stopTravel() {
    logger.info('Stopping travel');

    try {
        const result = await gameAPI.sendAction('stop_travel', {});
        if (result.success) {
            showMessage(result.message, 'info');
            await refreshGameState();
            await displayCurrentLocation();
        } else {
            showMessage(result.message || 'Failed to stop', 'error');
        }
    } catch (error) {
        logger.error('Failed to stop travel:', error);
    }
}

/**
 * Resume travel (player starts moving again)
 */
async function resumeTravel() {
    logger.info('Resuming travel');

    try {
        const result = await gameAPI.sendAction('resume_travel', {});
        if (result.success) {
            showMessage(result.message, 'info');
            await refreshGameState();
            await displayCurrentLocation();
        } else {
            showMessage(result.message || 'Failed to resume travel', 'error');
        }
    } catch (error) {
        logger.error('Failed to resume travel:', error);
    }
}

/**
 * Turn back during travel (reverse direction)
 */
async function turnBack() {
    logger.info('Turning back during travel');

    try {
        const result = await gameAPI.sendAction('turn_back', {});
        if (result.success) {
            showMessage(result.message, 'info');
            await refreshGameState();
            await displayCurrentLocation();
        } else {
            showMessage(result.message || 'Failed to turn back', 'error');
        }
    } catch (error) {
        logger.error('Failed to turn back:', error);
    }
}

/**
 * Create a location button with consistent styling
 * @param {string} text - Button text
 * @param {Function} onClick - Click handler
 * @param {string} type - Button type: 'navigation', 'environment', 'building', 'building-closed', 'npc'
 * @returns {HTMLButtonElement} Styled button element
 */
export function createLocationButton(text, onClick, type = 'navigation') {
    const button = document.createElement('button');

    // Different muted colors for different types (Win95-style)
    const typeStyles = {
        navigation: '#6b7a9e',      // City districts - muted blue
        environment: '#9e6b6b',     // Outside city - muted red
        building: '#6b8e6b',        // Open buildings / exits - muted green
        'building-closed': '#808080', // Closed buildings - grey
        npc: '#8b6b9e',             // NPCs - muted purple
        action: '#9e8b6b',          // Special actions (sleep, play show) - muted gold
        room: '#4a9e8b'             // Rooms inside a building - muted teal
    };

    const bgColor = typeStyles[type] || typeStyles.navigation;
    const textColor = type === 'building-closed' ? '#000000' : '#ffffff';

    button.className = 'text-white transition-all leading-tight text-center overflow-hidden';
    button.style.fontSize = '7px';
    button.style.background = bgColor;
    button.style.color = textColor;
    button.style.cursor = 'pointer';
    button.style.padding = '2px 4px';
    button.style.borderTop = '1px solid #ffffff';
    button.style.borderLeft = '1px solid #ffffff';
    button.style.borderRight = '1px solid #000000';
    button.style.borderBottom = '1px solid #000000';
    button.style.boxShadow = 'inset -1px -1px 0 #404040, inset 1px 1px 0 rgba(255, 255, 255, 0.3)';
    button.style.overflowWrap = 'break-word';
    button.style.hyphens = 'none';
    button.style.display = 'flex';
    button.style.alignItems = 'center';
    button.style.justifyContent = 'center';
    button.textContent = text;
    button.addEventListener('click', () => {
        // Auto-play time when taking any action
        if (window.timeClock && window.timeClock.play) {
            window.timeClock.play();
        }
        onClick();
    });
    return button;
}

/**
 * A district's building button, open or closed. The delta applier swaps in a
 * fresh one when a building opens or closes (the building rides on the
 * button), so a button only ever has its own label and its one click handler.
 * @param {Object} building - Building data
 * @param {boolean} isOpen
 * @returns {HTMLButtonElement}
 */
export function buildingButton(building, isOpen) {
    let button;
    if (isOpen) {
        button = createLocationButton(building.name, () => enterBuilding(building.id), 'building');
    } else {
        // Closed building — show it locked, and (when it opens on a schedule,
        // not a private -1) note the opening time in the nav.
        const openMin = typeof building.open === 'number' ? building.open : -1;
        const opensNote = openMin >= 0
            ? `\nopens ${formatTime(Math.floor(openMin / 60), openMin % 60)}`
            : '';
        button = createLocationButton(
            `🔒 ${building.name}${opensNote}`,
            () => showBuildingClosedMessage(building),
            'building-closed'
        );
        button.style.whiteSpace = 'pre-line';
        button.disabled = true;
        button.classList.add('opacity-50', 'cursor-not-allowed');
    }
    button.dataset.buildingId = building.id; // For delta applier
    button._building = building;
    return button;
}

/**
 * Check if a building is currently open based on time of day
 * @param {Object} building - Building data
 * @param {number} currentTimeInMinutes - Current time in minutes (0-1439)
 * @returns {boolean} True if building is open
 */
export function isBuildingOpen(building, currentTimeInMinutes) {
    // Always open buildings
    if (building.open === 'always') {
        return true;
    }

    // Private buildings (never accessible)
    if (building.open === -1 || building.open < 0) {
        return false;
    }

    const openTime = building.open;
    const closeTime = building.close;

    // No time specified - assume always open
    if (openTime === undefined) {
        return true;
    }

    // Open rest of day (close is null)
    if (closeTime === null) {
        return currentTimeInMinutes >= openTime;
    }

    // Check if open hours wrap around midnight (overnight businesses like inns/taverns)
    if (openTime < closeTime) {
        // Normal hours (e.g., 480-1020: 8 AM to 5 PM)
        return currentTimeInMinutes >= openTime && currentTimeInMinutes < closeTime;
    } else {
        // Overnight hours (e.g., 1020-480: 5 PM through night to 8 AM)
        return currentTimeInMinutes >= openTime || currentTimeInMinutes < closeTime;
    }
}

/**
 * Show message when clicking a closed building
 * @param {Object} building - Building data
 */
export function showBuildingClosedMessage(building) {
    let openTimeName;
    if (building.open === 'always') {
        openTimeName = 'always';
    } else {
        // Convert minutes (0-1439) to hours and minutes
        const openHour = Math.floor(building.open / 60);
        const openMin = building.open % 60;
        openTimeName = formatTime(openHour, openMin);
    }

    showMessage(`🔒 ${building.name} is closed. Opens at ${openTimeName}.`, 'error');
}

/**
 * Enter a building
 * @param {string} buildingId - Building ID to enter
 */
export async function enterBuilding(buildingId) {
    logger.debug('Entering building:', buildingId);

    try {
        const result = await gameAPI.sendAction('enter_building', { building_id: buildingId });
        // Something met you on the way in: the encounter overlay is already up
        // (it lives in the scene speech box), so don't rebuild the scene over it.
        if (result?.handledWorldHandoff) return;
        await refreshGameState();
        await updateAllDisplays();
    } catch (error) {
        logger.error('Failed to enter building:', error);
        showMessage('❌ Failed to enter building', 'error');
    }
}

/**
 * Exit the current building
 */
export async function exitBuilding() {
    logger.debug('Exiting building');
    // The vault is the keeper's, inside: it doesn't come out with you. Nor do
    // the shop counter or a craftsman's bench.
    if (window.vaultOpen) closeVaultUI();
    try {
        const shop = await import('../systems/shopSystem.js');
        if (shop.isShopOpen()) await shop.closeShop(); // puts staged sales back
    } catch (e) { logger.warn('closing the shop on exit:', e); }
    for (const id of BENCH_IDS) {
        document.getElementById(id)?.remove();
    }

    try {
        const result = await gameAPI.sendAction('exit_building', {});
        if (result?.handledWorldHandoff) return;
        await refreshGameState();
        await updateAllDisplays();
    } catch (error) {
        logger.error('Failed to exit building:', error);
        showMessage('❌ Failed to exit building', 'error');
    }
}

// The craft benches: each closes by being removed (none holds the clock or
// stages items), the same way Exit Building takes them away.
const BENCH_IDS = ['jeweller-bench', 'enchanter-table', 'smith-repair', 'scroll-scribe-overlay'];

/**
 * Esc steps away from a counter: a craft bench, the shop (staged sales go back
 * to the pack, as with Exit Building) or the vault, topmost first, one per press.
 * A prompt or menu open over it gets the key instead: typing in a field, or a
 * context menu showing, leaves the window alone.
 */
async function closeCounterOnEscape(e) {
    if (e.key !== 'Escape' || e.defaultPrevented || e.repeat) return;
    if (e.target?.closest?.('input, textarea, select, [contenteditable="true"]')) return;
    if (document.querySelector('.context-menu, #shop-context-menu, #vault-context-menu')) return;

    const bench = BENCH_IDS.map((id) => document.getElementById(id)).find(Boolean);
    if (bench) {
        e.preventDefault();
        bench.remove();
        return;
    }
    const shop = await import('../systems/shopSystem.js');
    if (shop.isShopOpen()) {
        e.preventDefault();
        await shop.closeShop();
        return;
    }
    if (window.vaultOpen) {
        e.preventDefault();
        closeVaultUI();
    }
}
document.addEventListener('keydown', closeCounterOnEscape);

/**
 * Fetch the current building's rooms with per-room accessibility (M2).
 * @returns {Promise<{building:string,current_room:string,rooms:Array}>}
 */
async function fetchRoomsInBuilding() {
    try {
        const response = await fetch(`/api/rooms?npub=${gameAPI.npub}&save_id=${gameAPI.saveID}`);
        if (!response.ok) return { rooms: [] };
        return await response.json();
    } catch (error) {
        logger.error('Failed to fetch rooms:', error);
        return { rooms: [] };
    }
}

/**
 * Move to another room within the current building. Locked rooms are pre-flagged
 * by the server, so a locked click just explains why; accessible moves are
 * validated again server-side.
 * @param {string} roomId
 * @param {boolean} accessible
 * @param {string} lockedReason
 */
export async function moveToRoom(roomId, accessible, lockedReason) {
    if (accessible === false) {
        showActionText(lockedReason || 'That room is locked.', 'red');
        return;
    }
    try {
        const result = await gameAPI.sendAction('move_to_room', { room_id: roomId });
        if (result?.handledWorldHandoff) return;
        await refreshGameState();
        await updateAllDisplays();
    } catch (error) {
        logger.error('Failed to move to room:', error);
        showActionText("You can't enter that room right now.", 'red');
    }
}

/**
 * A locked door: pick it (the minigame), make a quick attempt, or leave it.
 * Shown in the scene speech box. The server decides everything; a door that
 * opens is walked through.
 * @param {{id:string,name:string,pickable:boolean,jammed:boolean,locked_reason:string}} rm
 */
function approachLockedDoor(rm) {
    const buttons = [];
    if (rm.pickable) {
        buttons.push({ label: 'Pick the lock', onClick: () => pickDoor(rm, false) });
        buttons.push({ label: 'Quick attempt', onClick: () => pickDoor(rm, true) });
    }
    buttons.push({ label: 'Leave it', onClick: () => hideSceneSpeech() });
    showSceneSpeech({
        speaker: rm.name,
        icon: '🔒',
        text: rm.jammed
            ? 'A broken pick is stuck fast in the lock. Only the key will open it today.'
            : `${rm.locked_reason || 'It is locked.'} You could try to pick it.`,
        buttons,
    });
}

async function pickDoor(rm, quick) {
    hideSceneSpeech();
    let opened = false;
    if (quick) {
        try {
            const result = await gameAPI.sendAction('pick_lock', { room_id: rm.id });
            opened = !!result.data?.opened;
            showActionText(result.message, opened ? 'green' : 'yellow');
        } catch (err) {
            showActionText(err.message || "You can't pick that.", 'red');
        }
    } else {
        const r = await openLockpicking({ kind: 'room', roomId: rm.id });
        if (r.status === 'refused') showActionText(r.message || "You can't pick that.", 'red');
        opened = r.opened;
    }
    await refreshGameState(true);
    if (opened) {
        await moveToRoom(rm.id, true, '');
    } else {
        await displayCurrentLocation();
    }
}

/**
 * Initiate dialogue with an NPC
 * @param {string} npcId - NPC ID to talk to
 */
// True while an NPC conversation holds the bottom strip; layout redraws (the
// travel view, the city grid) keep the action buttons hidden until it closes.
let _dialogueOpen = false;

export async function talkToNPC(npcId) {
    logger.debug('Initiating dialogue with NPC:', npcId);

    try {
        const result = await gameAPI.sendAction('talk_to_npc', { npc_id: npcId });

        if (result.success && result.delta?.npc_dialogue) {
            showNPCDialogue(result.delta.npc_dialogue, result.message);
        } else {
            showMessage('❌ Failed to talk to NPC', 'error');
        }
    } catch (error) {
        // A refusal ("Stop walking first…", "…is busy right now.") carries why.
        logger.error('Error talking to NPC:', error);
        showMessage(error?.message || '❌ Failed to talk to NPC', 'warning');
    }
}

/**
 * Show NPC dialogue UI - replaces bottom UI with dialogue options
 * @param {Object} dialogueData - Dialogue data with options
 * @param {string} npcMessage - NPC message to display
 */
export function showNPCDialogue(dialogueData, npcMessage) {
    logger.debug('Showing NPC dialogue:', dialogueData);
    _dialogueOpen = true;
    smoothClock.hold('dialogue'); // talking takes no time: no road fight mid-sentence

    // The People list stays clickable under the vault overlay — starting a
    // conversation closes the vault rather than typing the NPC's line behind it.
    if (window.vaultOpen) closeVaultUI();

    // NPC speech goes into the on-scene speech box (M6), not the side log. It types
    // out and the option strip is withheld until it finishes — see the end of this
    // function, after the strip is built.

    // Get the action-buttons container (parent of all three columns)
    const actionButtonsArea = document.getElementById('action-buttons');
    if (!actionButtonsArea) {
        logger.error('action-buttons container not found!');
        return;
    }

    // Hide the normal action buttons
    actionButtonsArea.style.display = 'none';

    // Create or get dialogue overlay container
    let dialogueOverlay = document.getElementById('npc-dialogue-overlay');
    if (!dialogueOverlay) {
        dialogueOverlay = document.createElement('div');
        dialogueOverlay.id = 'npc-dialogue-overlay';
        dialogueOverlay.className = 'p-4 bg-gray-800 border-t-4 border-yellow-500';
        dialogueOverlay.style.height = '125px'; // Match action-buttons height

        // Insert right after action-buttons
        actionButtonsArea.parentNode.insertBefore(dialogueOverlay, actionButtonsArea.nextSibling);
    }

    // Clear previous content
    dialogueOverlay.innerHTML = '';

    // Create dialogue options grid
    const optionsGrid = document.createElement('div');
    optionsGrid.className = 'grid grid-cols-3 gap-1';

    // Add dialogue option buttons
    if (dialogueData.options && dialogueData.options.length > 0) {
        dialogueData.options.forEach(optionKey => {
            const button = document.createElement('button');
            button.className = 'text-white transition-all';
            button.style.fontSize = '7px';
            button.style.background = '#9e8b6b'; // Muted yellow/tan
            button.style.color = '#ffffff';
            button.style.cursor = 'pointer';
            button.style.padding = '2px 4px';
            button.style.borderTop = '1px solid #ffffff';
            button.style.borderLeft = '1px solid #ffffff';
            button.style.borderRight = '1px solid #000000';
            button.style.borderBottom = '1px solid #000000';
            button.style.boxShadow = 'inset -1px -1px 0 #404040, inset 1px 1px 0 rgba(255, 255, 255, 0.3)';

            // Quest threads (and anything else the server labels) carry their own
            // text; plain NPC options fall back to the formatted key.
            const optionText = dialogueData.option_labels?.[optionKey] || formatDialogueOption(optionKey);
            button.textContent = optionText;

            button.addEventListener('click', () => selectDialogueOption(dialogueData.npc_id, optionKey));
            optionsGrid.appendChild(button);
        });
    } else {
        // Never strand the player in a conversation with nothing to click (an
        // NPC whose options the engine can't read): always leave a way out.
        logger.warn('No dialogue options provided!');
        const leave = document.createElement('button');
        leave.className = 'text-white transition-all';
        leave.style.cssText = 'font-size: 7px; background: #9e8b6b; color: #fff; cursor: pointer; padding: 2px 4px; ' +
            'border-top: 1px solid #fff; border-left: 1px solid #fff; border-right: 1px solid #000; border-bottom: 1px solid #000;';
        leave.textContent = 'Goodbye';
        leave.addEventListener('click', () => closeNPCDialogue());
        optionsGrid.appendChild(leave);
    }

    dialogueOverlay.appendChild(optionsGrid);

    // Type the NPC's line first; hold the option strip back until the text lands
    // (or the player clicks the box to skip it). No line → options appear at once.
    if (npcMessage) {
        dialogueOverlay.style.display = 'none';
        const speaker = getNPCById(dialogueData.npc_id)?.name
            || String(dialogueData.npc_id || 'NPC').replace(/_/g, ' ');
        showSceneSpeech({
            speaker,
            text: npcMessage,
            portrait: true,
            onReady: () => { dialogueOverlay.style.display = 'block'; },
        });
    } else {
        dialogueOverlay.style.display = 'block';
    }

    logger.debug('Dialogue overlay created with', dialogueData.options?.length || 0, 'options');
}

/**
 * Format dialogue option key to readable text
 * @param {string} optionKey - Option key (snake_case)
 * @returns {string} Readable option text
 */
export function formatDialogueOption(optionKey) {
    const optionNames = {
        'ask_about_fee': 'Ask about fee',
        'ask_about_tribute': 'Ask about tribute',
        'pay_fee': 'Pay the fee',
        'pay_tribute': 'Pay tribute',
        'use_storage': 'Use storage',
        'maybe_later': 'Maybe later',
        'goodbye': 'Goodbye'
    };

    return optionNames[optionKey] || optionKey.replace(/_/g, ' ');
}

/**
 * Handle dialogue option selection
 * @param {string} npcId - NPC ID
 * @param {string} choice - Selected dialogue option
 */
export async function selectDialogueOption(npcId, choice) {
    logger.debug('Selected dialogue option:', choice);

    try {
        const result = await gameAPI.sendAction('npc_dialogue_choice', {
            npc_id: npcId,
            choice: choice
        });

        if (result.success) {
            // Refresh game state after successful dialogue action
            await refreshGameState();
            await updateAllDisplays();

            // Taking up a quest in conversation: announce it and let the tracker
            // and journal pick it up. The conversation carries on with the
            // giver's reply below.
            if (result.data?.quest_accepted) {
                showMessage(`📜 Quest started: ${result.data.quest_name || result.data.quest_accepted}`, 'success');
                playSfx('quest-accepted');
                window.updateQuestTracker?.();
            }

            // The vault keeper brings out your inheritance (the tutorial quest):
            // their line goes to the story, and the gear selection opens.
            if (result.data?.open_starting_gear) {
                closeNPCDialogue();
                if (result.message) showMessage(result.message, 'info');
                openStartingGear(result.data.open_starting_gear);
                return;
            }
            // A smith's "Repair my gear": the repair window.
            if (result.data?.open_repair) {
                closeNPCDialogue();
                openSmithRepair(result.data.open_repair);
                return;
            }
            // The jeweller's "Cut or set gems": the bench window.
            if (result.data?.open_jeweller) {
                closeNPCDialogue();
                openJeweller(result.data.open_jeweller);
                return;
            }
            // An enchanter's "Enchant jewelry": the enchanting table.
            if (result.data?.open_enchanter) {
                closeNPCDialogue();
                openEnchanter(result.data.open_enchanter);
                return;
            }

            // Check if vault should open (check this first before close action)
            if (result.delta?.open_vault) {
                logger.debug('Opening vault with data:', result.delta.open_vault);
                closeNPCDialogue();
                // Show message before opening vault
                if (result.message) {
                    showMessage(result.message, 'warning');
                }
                showVaultUI(result.delta.open_vault);
            }
            // Check if shop should open
            else if (result.delta?.open_shop) {
                logger.debug('Opening shop for merchant:', result.delta.open_shop);
                closeNPCDialogue();
                // Show message before opening shop
                if (result.message) {
                    showMessage(result.message, 'warning');
                }
                // Open shop with optional tab selection
                const shopTab = result.delta.shop_tab || 'buy';
                window.openShop(result.delta.open_shop);
                if (shopTab === 'sell') {
                    window.switchShopTab('sell');
                }
            }
            // Check if show booking UI should open
            else if (result.delta?.show_booking) {
                logger.debug('Opening show booking UI:', result.delta.show_booking);
                closeNPCDialogue();
                showShowBookingUI(result.delta.show_booking);
            }
            // Check if dialogue should close
            else if (result.delta?.npc_dialogue?.action === 'close') {
                closeNPCDialogue();
                // Show message when closing dialogue
                if (result.message) {
                    showMessage(result.message, 'warning');
                }
            }
            // Continue dialogue with new options
            else if (result.delta?.npc_dialogue) {
                // When continuing dialogue, only show the message once
                // The message will be shown by showNPCDialogue, so pass it there
                showNPCDialogue(result.delta.npc_dialogue, result.message);
            }
            // No delta but has message - just show the message
            else if (result.message) {
                showMessage(result.message, 'warning');
            }
        } else {
            logger.error('Dialogue option failed:', result.error);
            showMessage(result.error || 'Dialogue option failed', 'error');
        }
    } catch (error) {
        // A refusal ("Too late to book…") throws with the server's reason. The
        // conversation is over either way (one the server already ended, say by
        // going fishing, answers every choice with a refusal): close it, so
        // there's never a Goodbye that can't be said.
        logger.error('Error selecting dialogue option:', error);
        closeNPCDialogue();
        showMessage(error?.message || '❌ Failed to process dialogue', 'warning');
    }
}

/**
 * Close NPC dialogue and restore normal UI
 */
export function closeNPCDialogue() {
    logger.debug('Closing NPC dialogue');
    _dialogueOpen = false;
    smoothClock.release('dialogue');

    // Clear the on-scene speech box (M6).
    hideSceneSpeech();

    // Hide dialogue overlay
    const dialogueOverlay = document.getElementById('npc-dialogue-overlay');
    if (dialogueOverlay) {
        dialogueOverlay.style.display = 'none';
    }

    // Restore action buttons
    const actionButtonsArea = document.getElementById('action-buttons');
    if (actionButtonsArea) {
        // Back to whichever layout is underneath: the travel column or the city grid.
        actionButtonsArea.style.display = actionButtonsArea.dataset.layout === 'travel' ? 'flex' : '';
    }

    logger.debug('Dialogue closed, action buttons restored');
}

/**
 * Show booking UI overlay for selecting a show to perform
 * @param {Object} bookingData - Show booking data with available shows
 */
export function showShowBookingUI(bookingData) {
    logger.debug('Showing show booking UI with data:', bookingData);

    const sceneContainer = document.getElementById('scene-container');
    if (!sceneContainer) return;

    // Create or get show booking overlay
    let bookingOverlay = document.getElementById('show-booking-overlay');
    if (!bookingOverlay) {
        bookingOverlay = document.createElement('div');
        bookingOverlay.id = 'show-booking-overlay';
        bookingOverlay.className = 'absolute inset-0 flex items-center justify-center';
        bookingOverlay.style.cssText = 'background: rgba(0, 0, 0, 0.85); z-index: 100;';
        sceneContainer.appendChild(bookingOverlay);
    }

    // Clear previous content
    bookingOverlay.innerHTML = '';

    // Create booking container with retro window style
    const bookingContainer = document.createElement('div');
    bookingContainer.style.cssText = `
        background: #2a2a2a;
        border-top: 2px solid #4a4a4a;
        border-left: 2px solid #4a4a4a;
        border-right: 2px solid #0a0a0a;
        border-bottom: 2px solid #0a0a0a;
        clip-path: polygon(
            4px 0, calc(100% - 4px) 0,
            100% 4px, 100% calc(100% - 4px),
            calc(100% - 4px) 100%, 4px 100%,
            0 calc(100% - 4px), 0 4px
        );
        max-width: 480px;
        width: 90%;
        max-height: 85%;
        display: flex;
        flex-direction: column;
    `;

    // Title bar
    const titleBar = document.createElement('div');
    titleBar.style.cssText = `
        background: #9e8b6b;
        border-bottom: 2px solid #0a0a0a;
        padding: 4px 6px;
        display: flex;
        justify-content: space-between;
        align-items: center;
    `;

    const title = document.createElement('div');
    title.style.cssText = 'color: #ffffff; font-size: 10px; font-weight: bold;';
    title.textContent = '♫ Performance Booking';

    const closeButton = document.createElement('button');
    closeButton.style.cssText = `
        background: #dc2626;
        color: white;
        border-top: 1px solid #ef4444;
        border-left: 1px solid #ef4444;
        border-right: 1px solid #991b1b;
        border-bottom: 1px solid #991b1b;
        padding: 2px 6px;
        font-size: 8px;
        font-weight: bold;
        cursor: pointer;
    `;
    closeButton.textContent = 'X';
    closeButton.onclick = () => {
        bookingOverlay.remove();
    };

    titleBar.appendChild(title);
    titleBar.appendChild(closeButton);
    bookingContainer.appendChild(titleBar);

    // Content area
    const contentArea = document.createElement('div');
    contentArea.style.cssText = 'padding: 6px; overflow-y: auto; flex: 1;';

    // Show time info banner
    const showTimeHour = Math.floor(bookingData.show_time / 60);
    const showTimeMin = bookingData.show_time % 60;
    const infoBanner = document.createElement('div');
    infoBanner.style.cssText = `
        background: #1a1a1a;
        border-top: 1px solid #000;
        border-left: 1px solid #000;
        border-right: 1px solid #3a3a3a;
        border-bottom: 1px solid #3a3a3a;
        padding: 4px 6px;
        margin-bottom: 6px;
        font-size: 8px;
        color: #cccccc;
    `;
    infoBanner.innerHTML = `<span style="color: #fbbf24;">Show Time:</span> ${showTimeHour}:${showTimeMin.toString().padStart(2, '0')} • Select a performance:`
        + `<div style="margin-top: 3px; line-height: 1.4; color: #fca5a5;">Bring the instruments by show time (✗ = not carrying it). `
        + `Book and don't play, and word gets around: -2 Charisma for a day.</div>`;
    contentArea.appendChild(infoBanner);

    // Shows list
    bookingData.available_shows.forEach((show, index) => {
        const showCard = document.createElement('div');
        showCard.style.cssText = `
            background: #1f1f1f;
            border-top: 1px solid #3a3a3a;
            border-left: 1px solid #3a3a3a;
            border-right: 1px solid #0a0a0a;
            border-bottom: 1px solid #0a0a0a;
            margin-bottom: 4px;
            padding: 5px;
            cursor: pointer;
        `;

        // Each instrument, marked with whether you're carrying it: booking
        // doesn't need it, playing does.
        const missing = new Set(show.missing_instruments || []);
        const instruments = show.required_instruments.map(inst => {
            const name = inst.charAt(0).toUpperCase() + inst.slice(1).replace(/-/g, ' ');
            return missing.has(inst)
                ? `<span style="color: #f87171;">${name} ✗</span>`
                : `<span style="color: #86efac;">${name} ✓</span>`;
        }).join(', ');

        // Calculate charisma bonus display
        const charBonus = show.charisma_gold_bonus || 0;

        showCard.innerHTML = `
            <div style="display: flex; justify-content: space-between; align-items: flex-start; gap: 6px;">
                <div style="flex: 1; min-width: 0;">
                    <div style="color: #fbbf24; font-size: 9px; font-weight: bold; margin-bottom: 2px;">${show.name}</div>
                    <div style="color: #9ca3af; font-size: 7px; margin-bottom: 3px; line-height: 1.3;">${show.description}</div>
                    <div style="font-size: 7px; color: #6b7280; line-height: 1.4;">
                        <div>Needs: ${instruments}</div>
                        <div style="color: #10b981;">Pay: ${groupDigits(show.base_gold)}g + ${show.base_xp}xp${charBonus > 0 ? ` (+${charBonus}g/CHA)` : ''}</div>
                    </div>
                </div>
                <button class="book-show-btn" data-show-index="${index}" style="
                    background: #16a34a;
                    color: white;
                    border-top: 1px solid #22c55e;
                    border-left: 1px solid #22c55e;
                    border-right: 1px solid #15803d;
                    border-bottom: 1px solid #15803d;
                    padding: 4px 8px;
                    font-size: 7px;
                    font-weight: bold;
                    cursor: pointer;
                    white-space: nowrap;
                    flex-shrink: 0;
                ">BOOK</button>
            </div>
        `;

        // Hover effect
        showCard.addEventListener('mouseenter', () => {
            showCard.style.background = '#2a2a2a';
        });
        showCard.addEventListener('mouseleave', () => {
            showCard.style.background = '#1f1f1f';
        });

        // Handle booking
        const bookButton = showCard.querySelector('.book-show-btn');
        bookButton.addEventListener('mouseenter', () => {
            bookButton.style.background = '#15803d';
        });
        bookButton.addEventListener('mouseleave', () => {
            bookButton.style.background = '#16a34a';
        });
        bookButton.onclick = async (e) => {
            e.stopPropagation();
            await bookShow(show.id, bookingData.npc_id);
            bookingOverlay.remove();
        };

        contentArea.appendChild(showCard);
    });

    bookingContainer.appendChild(contentArea);
    bookingOverlay.appendChild(bookingContainer);
    bookingOverlay.style.display = 'flex';
}

/**
 * Book a show performance
 * @param {string} showId - The ID of the show to book
 * @param {string} npcId - The ID of the NPC booking the show
 */
async function bookShow(showId, npcId) {
    logger.debug('Booking show:', showId, 'with NPC:', npcId);

    try {
        const result = await gameAPI.sendAction('book_show', {
            show_id: showId,
            npc_id: npcId
        });

        if (result.success) {
            showMessage(result.message, 'success');

            // Update cached state with booked_shows from response if available
            if (result.data?.booked_shows) {
                const state = getGameStateSync();
                state.booked_shows = result.data.booked_shows;
                state.character.booked_shows = result.data.booked_shows;
                logger.debug('Updated booked_shows in state:', result.data.booked_shows);
            }

            // Refresh state to get updated game time, gold, etc.
            await refreshGameState();
            updateAllDisplays();
        } else {
            showMessage(result.message || result.error || 'Failed to book show', 'error');
        }
    } catch (error) {
        logger.error('Error booking show:', error);
        showMessage(error?.message || '❌ Failed to book show', 'warning');
    }
}

/**
 * Show the vault overlay.
 *
 * The vault is one shared store reached from any keeper's door, and it has no
 * slots: contents are a flat list of {item_id, quantity} entries with no stack
 * ceiling and no capacity limit. So the grid is drawn from the entries the
 * server sent and grows as they do — it scrolls rather than running out of room.
 *
 * @param {Object} vaultData - { entries: [{item_id, quantity}], keepers: [] }
 */
export function showVaultUI(vaultData) {
    // Get scene container to overlay on top of it
    const sceneContainer = document.getElementById('scene-container');
    if (!sceneContainer) return;

    // Create or get vault overlay
    let vaultOverlay = document.getElementById('vault-overlay');
    if (!vaultOverlay) {
        vaultOverlay = document.createElement('div');
        vaultOverlay.id = 'vault-overlay';
        vaultOverlay.className = 'absolute inset-0 bg-black bg-opacity-90 flex items-center justify-center';
        vaultOverlay.style.zIndex = '100';
        sceneContainer.appendChild(vaultOverlay);
    }

    // Clear previous content, keeping where the player had scrolled to: a
    // withdraw redraws the vault, and it shouldn't jump back to the top.
    const keptScroll = document.getElementById('vault-entries-grid')?.scrollTop || 0;
    vaultOverlay.innerHTML = '';

    // Create vault container
    const vaultContainer = document.createElement('div');
    vaultContainer.className = 'p-2 w-full h-full flex flex-col';

    // Header
    const header = document.createElement('div');
    header.className = 'flex justify-between items-center mb-2';

    const title = document.createElement('h2');
    title.className = 'text-yellow-400 font-bold';
    title.style.fontSize = '12px';
    title.textContent = '🏦 Vault';

    const closeButton = document.createElement('button');
    closeButton.className = 'text-white px-2 py-1 font-bold';
    closeButton.style.cssText = 'background: #dc2626; border-top: 2px solid #ef4444; border-left: 2px solid #ef4444; border-right: 2px solid #991b1b; border-bottom: 2px solid #991b1b; font-size: 10px;';
    closeButton.textContent = 'Close';
    closeButton.addEventListener('click', closeVaultUI);

    const entries = vaultData?.entries || [];
    const count = document.createElement('span');
    count.className = 'text-gray-400';
    count.style.cssText = 'font-size: 8px; flex: 1; margin-left: 8px;';
    count.textContent = `${entries.length} item${entries.length === 1 ? '' : 's'}`;

    header.appendChild(title);
    header.appendChild(count);
    header.appendChild(closeButton);
    vaultContainer.appendChild(header);

    // Entry grid. Fixed-size cells in a scrolling area, so an ever-growing vault
    // never squeezes the cells down to nothing.
    const entriesGrid = document.createElement('div');
    entriesGrid.className = 'grid grid-cols-8 gap-1 flex-1 overflow-y-auto content-start';
    entriesGrid.id = 'vault-entries-grid';
    entriesGrid.style.gridAutoRows = 'min-content';

    entries.forEach((entry, i) => {
        entriesGrid.appendChild(createVaultEntry(entry, i));
    });
    // Empty squares after the items: always at least five rows, and the last
    // row filled out, so the vault reads as a place to put things.
    const cols = 8;
    const shown = Math.max(40, Math.ceil((entries.length + 1) / cols) * cols);
    for (let i = entries.length; i < shown; i++) {
        entriesGrid.appendChild(createEmptyVaultCell(i));
    }

    vaultContainer.appendChild(entriesGrid);
    if (keptScroll) requestAnimationFrame(() => { entriesGrid.scrollTop = keptScroll; });

    // Quantity bar (what a left-click moves) + deposit inventory, OSRS-style.
    vaultContainer.appendChild(createQuantityBar(() => depositInventoryToVault()));

    vaultOverlay.appendChild(vaultContainer);
    vaultOverlay.style.display = 'flex';
    // Banking takes no time: the clock holds while the vault is open.
    smoothClock.hold('vault');

    // Mark vault as open - sync both window and module state
    window.vaultOpen = true;

    // Also set the module-level vault state in inventoryInteractions
    // This ensures the left-click handler knows the vault is open
    import('../systems/inventoryInteractions.js').then(module => {
        if (module.setVaultOpen) {
            module.setVaultOpen(true);
        }
    });

    logger.debug('showVaultUI: refreshed with', entries.length, 'entries');
}

/**
 * Create one vault entry cell (styled like backpack slots).
 *
 * Entries are addressed by item ID, not position — the index is display order
 * only. Quantities are unbounded, so the count is always shown, even at 1.
 *
 * @param {Object} entry - { item_id, quantity }
 * @param {number} index - Display position
 * @returns {HTMLElement}
 */
const VAULT_CELL_STYLE = `aspect-ratio: 1; min-height: 24px; background: #1a1a1a; border-top: 2px solid #000000; border-left: 2px solid #000000; border-right: 2px solid #3a3a3a; border-bottom: 2px solid #3a3a3a; clip-path: polygon(3px 0, calc(100% - 3px) 0, 100% 3px, 100% calc(100% - 3px), calc(100% - 3px) 100%, 3px 100%, 0 calc(100% - 3px), 0 3px);`;

/** An empty vault square (a drop target, nothing to click). */
function createEmptyVaultCell(index) {
    const cell = document.createElement('div');
    cell.className = 'vault-slot relative';
    cell.style.cssText = VAULT_CELL_STYLE + ' opacity: 0.6;';
    cell.setAttribute('data-vault-entry', index);
    cell.setAttribute('data-slot-type', 'vault');
    return cell;
}

export function createVaultEntry(entry, index) {
    const cell = document.createElement('div');
    cell.className = 'vault-slot relative cursor-pointer hover:bg-gray-800 flex items-center justify-center';
    // Match backpack slot styling exactly
    cell.style.cssText = VAULT_CELL_STYLE;

    // Data attributes for the pointer-interaction core (slotInteractions.js)
    cell.setAttribute('data-vault-entry', index);
    cell.setAttribute('data-slot-type', 'vault');
    cell.setAttribute('data-item-id', entry.item_id);
    cell.setAttribute('data-quantity', entry.quantity);

    const imgDiv = document.createElement('div');
    imgDiv.className = 'w-full h-full flex items-center justify-center p-1';
    const img = document.createElement('img');
    img.src = `/res/img/items/${entry.item_id}.png`;
    img.alt = entry.item_id;
    img.className = 'w-full h-full object-contain';
    img.style.imageRendering = 'pixelated';
    img.onerror = function() {
        if (!this.dataset.fallbackAttempted) {
            this.dataset.fallbackAttempted = 'true';
            this.src = '/res/img/items/unknown.png';
        }
    };
    imgDiv.appendChild(img);
    cell.appendChild(imgDiv);

    // OSRS-style stack count, top-left: yellow, then 100K white, 10M green.
    const fmt = formatCount(entry.quantity);
    const quantityLabel = document.createElement('div');
    quantityLabel.className = 'absolute top-0 left-0';
    quantityLabel.style.cssText = `font-size: 8px; padding: 1px 2px; color: ${fmt.color}; text-shadow: 1px 1px 0 #000;`;
    quantityLabel.textContent = fmt.text;
    // Gold reads as it does everywhere else (lib/gold.js).
    if (entry.item_id === 'gold-piece') setStackCount(quantityLabel, entry.item_id, entry.quantity);
    cell.appendChild(quantityLabel);

    // Its condition (degradation): food's freshness, a lamp's oil, wear, charges.
    const st = entry.state || {};
    attachConditionBar(cell, entry.item_id, st.t);
    attachLightBar(cell, entry.item_id, st);
    attachWearBar(cell, entry.item_id, st);
    attachChargeBar(cell, entry.item_id, st);
    applyRarityIndicator(cell, entry.item_id); // same rarity border as the pack

    return cell;
}

/**
 * Close vault UI
 */
export function closeVaultUI() {
    const vaultOverlay = document.getElementById('vault-overlay');
    if (vaultOverlay) {
        vaultOverlay.style.display = 'none';
    }

    smoothClock.release('vault');

    // Mark vault as closed - sync both window and module state
    window.vaultOpen = false;

    // Also set the module-level vault state in inventoryInteractions
    import('../systems/inventoryInteractions.js').then(module => {
        if (module.setVaultOpen) {
            module.setVaultOpen(false);
        }
    });

    // Refresh inventory display
    // Import updateCharacterDisplay dynamically to avoid circular dependency
    import('./characterDisplay.js').then(module => {
        module.updateCharacterDisplay();
    });
}

/**
 * Check if player has a show ready to perform at the current building
 * @param {string} buildingId - Building ID to check
 * @param {number} timeInMinutes - Current time in minutes
 * @returns {boolean} True if show is ready to perform
 */
export function checkIfShowReady(buildingId, timeInMinutes) {
    const state = getGameStateSync();

    // Try multiple possible paths for booked_shows
    const bookedShows = state.booked_shows || state.character?.booked_shows || [];
    const currentDay = state.current_day || state.character?.current_day || 0;

    logger.debug('Checking booked show:', { buildingId, bookedShows, currentDay, timeInMinutes });

    // Check if there's an unperformed show at this venue
    for (const show of bookedShows) {
        if (show.venue_id === buildingId && show.day === currentDay && !show.performed) {
            const showTime = show.show_time || 1260; // Default 9 PM
            const timeDiff = timeInMinutes - showTime;

            logger.debug('Found booked show:', { show, showTime, timeDiff });

            // Show is ready if it's between show time and 60 minutes after (9-10pm window)
            if (timeDiff >= 0 && timeDiff <= 60) {
                logger.debug('Show is ready to perform!');
                return true;
            }
        }
    }

    logger.debug('No show ready');
    return false;
}

/**
 * Pay for another night in the rented room, from the room itself.
 */
async function keepRoom() {
    try {
        const result = await gameAPI.sendAction('keep_room', {});
        if (result.delta) {
            const { deltaApplier } = await import('../systems/deltaApplier.js');
            deltaApplier.applyDelta(result.delta);
        }
        showMessage(result.message || 'The room is yours another night.', 'success');
        await refreshGameState(true);
        await updateAllDisplays();
    } catch (error) {
        showMessage(error?.message || 'Could not keep the room.', 'error');
    }
}

/**
 * Sleep in rented room
 */
export async function sleepInRoom() {
    logger.debug('Sleeping in rented room');

    try {
        const result = await gameAPI.sendAction('sleep', {});

        if (result.success) {
            // Apply delta for surgical updates (HP, mana, fatigue, hunger)
            if (result.delta) {
                const { deltaApplier } = await import('../systems/deltaApplier.js');
                deltaApplier.applyDelta(result.delta);
            }

            // Force sync clock to new time (sleep is a major time jump)
            if (result.data) {
                const { smoothClock } = await import('../systems/smoothClock.js');
                const timeOfDay = result.data.time_of_day;
                const currentDay = result.data.current_day || 1;
                if (timeOfDay !== undefined) {
                    smoothClock.syncFromBackend(timeOfDay, currentDay, true); // Force sync
                    logger.debug(`Clock synced after sleep: Day ${currentDay}, time ${timeOfDay}`);
                }

                // Update local state cache with rented_rooms so sleep button is removed
                if (result.data.rented_rooms !== undefined) {
                    const state = getGameStateSync();
                    if (state) {
                        state.rented_rooms = result.data.rented_rooms;
                        if (state.character) {
                            state.character.rented_rooms = result.data.rented_rooms;
                        }
                    }
                    logger.debug('Updated rented_rooms after sleep:', result.data.rented_rooms);
                }
            }

            showMessage(result.message || 'You wake up refreshed!', 'success');

            // Refresh game state and all displays after sleep
            await refreshGameState();
            const { updateAllDisplays } = await import('./displayCoordinator.js');
            await updateAllDisplays();

            // Refresh location display to update buildings/NPCs after time change
            await displayCurrentLocation();
        } else {
            showMessage(result.error || 'Failed to sleep', 'error');
        }
    } catch (error) {
        // sendAction throws on a rejected sleep (success:false); the thrown
        // message is the server's reason ("Head to your rented room to sleep.",
        // "It's too early to sleep…", etc.) — show it so the player knows why.
        logger.error('Error sleeping:', error);
        showMessage(error?.message || 'Failed to sleep', 'error');
    }
}

/**
 * Perform booked show
 */
export async function performShow() {
    logger.debug('Performing booked show');

    try {
        const result = await gameAPI.sendAction('play_show', {});

        if (result.success) {
            showMessage(result.message || 'Excellent performance!', 'success');
            await refreshGameState();
            await updateAllDisplays();
        } else {
            showMessage(result.error || 'Failed to perform show', 'error');
        }
    } catch (error) {
        logger.error('Error performing show:', error);
        showMessage('❌ Failed to perform show', 'error');
    }
}

/**
 * Initialize auto-update listeners for time-based UI changes
 * Sets up event listeners that update building/NPC UI when time changes
 * Uses debouncing to prevent excessive re-renders
 */
function initializeAutoUpdate() {
    logger.info('Initializing location auto-update listeners');

    // Debounced update function - waits 100ms after last event before updating
    const debouncedUpdate = () => {
        // Clear any pending update
        if (renderTimeout) {
            clearTimeout(renderTimeout);
        }

        // Schedule new update after short delay
        renderTimeout = setTimeout(async () => {
            logger.debug('⏰ Time-based location update triggered');
            await displayCurrentLocation();
        }, 100);
    };

    // Listen for time changes from the time clock (fires every 5 seconds)
    eventBus.on('gameStateChange', debouncedUpdate);

    logger.debug('Location auto-update listeners initialized (debounced 100ms)');
}

/**
 * Check if player is in a building that just closed and eject them
 * Called on every location display update to ensure player isn't in closed building
 */
async function checkAndEjectFromClosedBuilding() {
    const state = getGameStateSync();
    const currentBuildingId = state.location?.building;

    // Skip if not in a building
    if (!currentBuildingId) {
        return;
    }

    // Get current time in minutes
    const timeInMinutes = state.character?.time_of_day !== undefined ? state.character.time_of_day : 720;

    // Get current location data to find the building
    const cityId = state.location?.current;
    const districtKey = state.location?.district || 'center';
    const districtId = `${cityId}-${districtKey}`;
    const locationData = getLocationById(districtId);

    if (!locationData) {
        return;
    }

    // Get district data
    let districtData = null;
    if (locationData.properties?.districts) {
        for (const district of Object.values(locationData.properties.districts)) {
            if (district.id === districtId) {
                districtData = district;
                break;
            }
        }
    }

    const currentData = districtData || locationData;
    const buildings = currentData.buildings || currentData.properties?.buildings;

    if (!buildings) {
        return;
    }

    // Find the current building
    const currentBuilding = buildings.find(b => b.id === currentBuildingId);
    if (!currentBuilding) {
        return;
    }

    // Check if building is closed
    const isOpen = isBuildingOpen(currentBuilding, timeInMinutes);

    if (!isOpen) {
        // Building is closed! Eject player
        logger.info(`Building ${currentBuildingId} is now closed. Ejecting player...`);

        // Exit the building
        await exitBuilding();

        // Show message to player
        showMessage(`The ${currentBuilding.name} has closed for the day. You've been escorted out.`, 'warning');
    }
}

// Export functions to window for delta applier
window.enterBuilding = enterBuilding;
window.showBuildingClosedMessage = showBuildingClosedMessage;
window.talkToNPC = talkToNPC;

logger.debug('Location display module loaded');
