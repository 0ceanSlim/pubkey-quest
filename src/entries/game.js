/**
 * Game Page Entry Point
 *
 * Main game page bundle - imports and initializes all game systems.
 * This replaces the individual script tags in game.html.
 */

// Core libraries
import { logger } from '../lib/logger.js';
import '../lib/session.js'; // Auto-initializes as window.sessionManager
import '../lib/api.js'; // Auto-initializes as window.gameAPI
import '../systems/auth.js'; // Auto-initializes authentication

// State management
import { getGameState, getGameStateSync, refreshGameState, initializeGame } from '../state/gameState.js';
import { getItemById, getSpellById, getLocationById, getNPCById, getAllMusicTracks, getAllStaticData } from '../state/staticData.js';

// Systems
import { saveGameToLocal } from '../systems/saveSystem.js';
import '../systems/saveRitual.js'; // Auto-initializes save modal (Ctrl+S) + last-saved indicator
import '../ui/settingsPanel.js'; // Settings tab: About section + where saves go
import '../ui/hoverTip.js'; // instant styled tips for [data-tip]
import '../lib/wiki.js'; // right-click "Wiki" on game data (window.openWiki)
import '../systems/dayCycle.js'; // town pace + nightfall/dawn splashes
import '../ui/restartNotice.js'; // "the server updates in 2:00 — save now" banner
import '../ui/whatsNew.js'; // once per update: what changed since you last played
import '../ui/uiTour.js'; // "Show me around": guided tour of the screen (once for new characters, and from Settings)
import * as inventoryInteractions from '../systems/inventoryInteractions.js';
import { initSlotInteractions } from '../systems/slotInteractions.js';
import { openContainer, closeContainer } from '../systems/containers.js';
import { initTimeClock, cleanupTimeClock } from '../systems/timeClock.js';
import { initMusicSystem, isPlaceMusicOn, isCombatMusicOn } from '../systems/musicSystem.js';
import { initSfx, getSfxVolume, isSfxMuted, setSfxVolume, setSfxMuted } from '../systems/sfxSystem.js';
import '../systems/shopSystem.js'; // Auto-initializes shop functions on window
import '../systems/waitModal.js'; // Auto-initializes wait modal functions on window
import '../systems/levelGuideModal.js'; // Auto-initializes level-guide modal functions on window
import '../systems/abilityAllocateModal.js'; // Auto-initializes ability-allocation modal functions on window
import '../ui/spellAbilityModal.js'; // Auto-initializes spell/ability modal functions on window
import '../ui/socialUI.js'; // Social: presence poll, players here, chat, parties
import '../ui/socialNostr.js'; // Social over Nostr: friends, follow, mute, whispers
import '../ui/portraitDialog.js'; // Character portrait dialog (window.openPortraitDialog)
import '../ui/spellPicker.js'; // Known-spells picker (window.openSpellPicker)
import '../ui/questTracker.js'; // Active-quest tracker chip — registers its own state listeners
import '../ui/questComplete.js'; // "Quest complete!" rewards screen (window.showQuestComplete)
import '../ui/badges.js'; // Badges + highscores tabs, "the Dungeon Master awards you" (window.showBadgesEarned)
import * as combatSystem from '../systems/combatSystem.js';

// UI modules
import { updateTimeDisplay } from '../ui/timeDisplay.js';
import { updateCharacterDisplay } from '../ui/characterDisplay.js';
import { displayCurrentLocation } from '../ui/locationDisplay.js';
import { setTextSpeed, getTextSpeed } from '../ui/sceneSpeech.js';
import { updateSpellsDisplay } from '../ui/spellsDisplay.js';
import { updateAllDisplays } from '../ui/displayCoordinator.js';
import { showMessage, showActionText, addGameLog } from '../ui/messaging.js';
import { openGroundModal } from '../ui/groundItems.js';
import { openTownFishing } from '../ui/fishing.js';
import { initMusicDisplay } from '../ui/musicDisplay.js';
import * as musicDisplay from '../ui/musicDisplay.js';
import * as questDisplay from '../ui/questDisplay.js';

// Page initialization
import { pubkeyQuestStartup } from '../pages/startup.js';

// Logic
import * as mechanics from '../logic/mechanics.js';
import { NostrCharacterGenerator } from '../logic/characterGenerator.js';

// TEST: This should appear first in console
console.log('🚀 BUNDLE LOADING - game.js entry point reached');
console.log('📋 Document ready state:', document.readyState);
console.log('📋 pubkeyQuestStartup exists:', typeof pubkeyQuestStartup);

// Make critical functions globally available for templates and inline scripts
window.getGameState = getGameState;
window.getGameStateSync = getGameStateSync;
window.refreshGameState = refreshGameState;
window.initializeGame = initializeGame;
window.getItemById = getItemById;
window.getSpellById = getSpellById;
window.getLocationById = getLocationById;
window.getNPCById = getNPCById;
window.staticData = getAllStaticData();
window.saveGameToLocal = saveGameToLocal;
window.saveGame = saveGameToLocal; // Alias for template compatibility
window.inventoryInteractions = inventoryInteractions;
window.updateTimeDisplay = updateTimeDisplay;
window.updateCharacterDisplay = updateCharacterDisplay;
window.displayCurrentLocation = displayCurrentLocation;
window.updateSpellsDisplay = updateSpellsDisplay;
window.updateAllDisplays = updateAllDisplays;
window.showMessage = showMessage;
window.showActionText = showActionText;
window.addGameLog = addGameLog;
window.openGroundModal = openGroundModal;
window.openTownFishing = openTownFishing;
window.moveToLocation = mechanics.moveToLocation;
window.characterGenerator = new NostrCharacterGenerator();
window.openContainer = openContainer;
window.closeContainer = closeContainer;

// Combat system
window.debugStartCombat = combatSystem.debugStartCombat;
window.doAttack         = combatSystem.doAttack;
window.doMoveToCell     = combatSystem.doMoveToCell;
window.doStep           = combatSystem.doStep;
window.doHoldPosition   = combatSystem.doHoldPosition;
window.doDisengage      = combatSystem.doDisengage;
window.doStubAction     = combatSystem.doStubAction;
window.doCastSpell        = combatSystem.doCastSpell;
window.doUseCombatItem    = combatSystem.doUseCombatItem;
window.openCombatSpellMenu = combatSystem.openCombatSpellMenu;
window.openCombatItemMenu  = combatSystem.openCombatItemMenu;
window.doUseAbility        = combatSystem.doUseAbility;
window.openCombatAbilityMenu = combatSystem.openCombatAbilityMenu;
window.doFlee           = combatSystem.doFlee;
window.doEndTurn        = combatSystem.doEndTurn;
window.rollDeathSave    = combatSystem.rollDeathSave;
window.endCombat        = combatSystem.endCombat;
window.reloadLastSave   = combatSystem.reloadLastSave;
window.doHelpAlly        = combatSystem.doHelpAlly;
window.doRetreat         = combatSystem.doRetreat;

// Initialize inventory interactions on DOM ready. Slot interaction is a single
// delegated pointer-event layer (slotInteractions.js) — delegation handles
// re-rendered DOM, so there is no per-render rebinding.
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', () => {
        initSlotInteractions();
        initTimeClock();
        initTextSpeedSelect();
        // Music system will be initialized after game data loads
    });
} else {
    initSlotInteractions();
    initTimeClock();
    initTextSpeedSelect();
    // Music system will be initialized after game data loads
}

// Text-speed preference (Settings → Text): expose the setter for the tab's
// onchange, and reflect the saved value in the dropdown on load.
window.setTextSpeed = setTextSpeed;
function initTextSpeedSelect() {
    const sel = document.getElementById('text-speed-select');
    if (sel) sel.value = getTextSpeed();
    const fight = document.getElementById('combat-speed-select');
    if (fight) fight.value = combatSystem.getCombatSpeed();
    const vol = document.getElementById('sfx-volume');
    if (vol) vol.value = String(Math.round(getSfxVolume() * 100));
    const mute = document.getElementById('sfx-muted');
    if (mute) mute.checked = isSfxMuted();
    const place = document.getElementById('music-place-on');
    if (place) place.checked = isPlaceMusicOn();
    const fightMusic = document.getElementById('music-combat-on');
    if (fightMusic) fightMusic.checked = isCombatMusicOn();
}
// The player's play/pause is the same switch as Settings → Town and travel music.
document.addEventListener('musicPlayPauseToggle', () => {
    const place = document.getElementById('music-place-on');
    if (place) place.checked = isPlaceMusicOn();
});
// Sound effects (Settings → Sound): wait for the first click to unlock audio.
initSfx();
window.setSfxVolume = setSfxVolume;
window.setSfxMuted = setSfxMuted;
// Combat speed (Settings → Combat), the same way.
window.setCombatSpeed = combatSystem.setCombatSpeed;

// Initialize music system after game data is loaded
document.addEventListener('gameDataLoaded', () => {
    const musicTracks = getAllMusicTracks();
    initMusicSystem(musicTracks);
    initMusicDisplay();
    // Note: Auto-play happens after game state is loaded in gameState.js
});

// Export music display for global access
window.musicDisplay = musicDisplay;

// Export quest display so the questlog tab can load on open (see switchTab)
window.questDisplay = questDisplay;

// Cleanup time clock on page unload
window.addEventListener('beforeunload', () => {
    cleanupTimeClock();
});

logger.info('🎮 Game page bundle loaded');
