/**
 * Music System Module
 *
 * Handles music playback with auto/manual modes and loop controls.
 * Tracks unlocked music and provides UI integration.
 *
 * @module systems/musicSystem
 */

import { logger } from '../lib/logger.js';
import { getGameStateSync } from '../state/gameState.js';

// Music system state
let currentAudio = null;
let currentTrack = null;
let playbackMode = 'auto'; // 'auto' or 'manual'
let loopEnabled = true;
let allTracks = []; // Loaded from music.json
let manuallyPaused = localStorage.getItem('musicPaused') === 'true'; // the player's pause, kept in the browser
let currentVolume = 0.5; // Default volume
let duck = 1;            // a jingle dips the music to 30% while it plays
let duckTimer = null;
let fightMusic = false;  // a fight's track is playing over the place's
let placeTrack = null;   // what played before the fight
// Two separate switches, both kept in the browser: the place's music (the
// player's play/pause, Settings → Town and travel music) and the fight music
// (Settings → Fight music). With fight music off the place's track carries on
// through a fight; with the place's music off a fight still gets its track.
let combatMusic = localStorage.getItem('combatMusic') !== 'false';

/** The music's volume right now: the slider, dipped under a jingle. */
function musicLevel() {
    return currentVolume * duck;
}

// A jingle (level up, quest done) dips the music, then brings it back.
window.addEventListener('sfx:duck', (e) => {
    const ms = Math.max(300, e.detail?.ms ?? 1000);
    clearTimeout(duckTimer);
    duck = 0.3;
    if (currentAudio && !currentAudio.paused) currentAudio.volume = musicLevel();
    duckTimer = setTimeout(() => {
        const t0 = performance.now();
        const timer = setInterval(() => {
            const k = Math.min(1, (performance.now() - t0) / 600);
            duck = 0.3 + 0.7 * k;
            if (currentAudio && !currentAudio.paused) currentAudio.volume = musicLevel();
            if (k >= 1) clearInterval(timer);
        }, 50);
    }, ms);
});

/**
 * Initialize the music system
 * @param {Array} tracks - Music tracks from game data API
 */
export function initMusicSystem(tracks = []) {
    // Store tracks
    allTracks = tracks;

    // Load playback preferences from localStorage
    const savedMode = localStorage.getItem('musicMode');
    const savedLoop = localStorage.getItem('musicLoop');
    const savedVolume = localStorage.getItem('musicVolume');

    if (savedMode) playbackMode = savedMode;
    if (savedLoop !== null) loopEnabled = savedLoop === 'true';
    if (savedVolume !== null) currentVolume = parseFloat(savedVolume);
}

function savePaused() {
    localStorage.setItem('musicPaused', String(manuallyPaused));
}

/**
 * Get all music tracks with unlock status
 * @returns {Array} Array of tracks with unlocked status
 */
export function getAllTracks() {
    const state = getGameStateSync();
    const unlockedTracks = state.character?.music_tracks_unlocked || [];

    logger.debug('Getting all tracks:', {
        totalTracks: allTracks.length,
        unlockedTracks: unlockedTracks.length
    });

    return allTracks.map(track => ({
        ...track,
        unlocked: track.auto_unlock || unlockedTracks.includes(track.title)
    }));
}

/**
 * Get currently playing track info
 * @returns {Object|null} Current track info or null
 */
export function getCurrentTrack() {
    return currentTrack;
}

/**
 * Get playback mode
 * @returns {string} 'auto' or 'manual'
 */
export function getPlaybackMode() {
    return playbackMode;
}

/**
 * Get loop status
 * @returns {boolean} Whether loop is enabled
 */
export function isLoopEnabled() {
    return loopEnabled;
}

/**
 * Set playback mode
 * @param {string} mode - 'auto' or 'manual'
 */
export function setPlaybackMode(mode) {
    playbackMode = mode;
    localStorage.setItem('musicMode', mode);
    logger.debug('Playback mode set to:', mode);

    // Trigger mode change event
    document.dispatchEvent(new CustomEvent('musicModeChange', {
        detail: { mode, loop: loopEnabled }
    }));

    // If switching to auto, play location music
    if (mode === 'auto') {
        playLocationMusic();
    }
}

/**
 * Toggle loop on/off
 */
export function toggleLoop() {
    loopEnabled = !loopEnabled;
    localStorage.setItem('musicLoop', loopEnabled.toString());
    logger.debug('Loop toggled:', loopEnabled);

    // Update current audio if playing
    if (currentAudio) {
        currentAudio.loop = loopEnabled;
    }

    // Trigger loop change event
    document.dispatchEvent(new CustomEvent('musicLoopChange', {
        detail: { mode: playbackMode, loop: loopEnabled }
    }));
}

// Changing tracks cross-fades: about a second each way.
const FADE_MS = 1000;
const FADE_STEP_MS = 50;

/** Fade a track that's being replaced down to silence, then stop it. */
function fadeOutAndStop(audio) {
    if (!audio) return;
    if (audio.paused || audio.volume === 0) {
        audio.pause();
        return;
    }
    const start = audio.volume;
    const t0 = performance.now();
    const timer = setInterval(() => {
        const k = Math.min(1, (performance.now() - t0) / FADE_MS);
        audio.volume = start * (1 - k);
        if (k >= 1) {
            clearInterval(timer);
            audio.pause();
            audio.currentTime = 0;
        }
    }, FADE_STEP_MS);
}

/** Bring a new track up from silence to the music volume. */
function fadeIn(audio) {
    const t0 = performance.now();
    const timer = setInterval(() => {
        // Replaced (or stopped) mid-fade: that track's own fade takes over.
        if (audio !== currentAudio) {
            clearInterval(timer);
            return;
        }
        const k = Math.min(1, (performance.now() - t0) / FADE_MS);
        audio.volume = musicLevel() * k; // follows the volume slider while fading
        if (k >= 1) clearInterval(timer);
    }, FADE_STEP_MS);
}

/**
 * Play a specific track
 * @param {Object} track - Track object from getAllTracks()
 * @param {boolean} forcePlay - Force play even if manually paused
 */
export function playTrack(track, forcePlay = false) {
    if (!track.unlocked) {
        logger.warn('Cannot play locked track:', track.title);
        return;
    }

    const isDifferentTrack = !currentTrack || currentTrack.title !== track.title;

    // Don't restart if same track is already playing and not paused
    if (currentTrack && currentTrack.title === track.title && currentAudio && !currentAudio.paused) {
        logger.debug('Track already playing:', track.title);
        return;
    }

    // If same track but paused, and not force playing, keep it paused
    if (currentTrack && currentTrack.title === track.title && currentAudio && currentAudio.paused && !forcePlay) {
        logger.debug('Track paused, not auto-resuming:', track.title);
        return;
    }

    // Paused by the player and not chosen by them: keep the same track paused.
    if (manuallyPaused && !forcePlay && !isDifferentTrack) {
        logger.debug('Manually paused, not auto-playing same track');
        return;
    }
    // A new place's track is cued but stays paused until they press play.
    const stayPaused = manuallyPaused && !forcePlay;

    // The old track fades out as the new one fades in (no hard cut).
    const previous = currentAudio;
    currentAudio = null;
    currentTrack = null;
    fadeOutAndStop(previous);

    // Create new audio
    currentAudio = new Audio(track.file);
    currentAudio.loop = loopEnabled;
    currentAudio.volume = 0;
    currentTrack = track;

    if (stayPaused) {
        logger.debug('Manually paused, cueing without playing:', track.title);
    } else {
        // Clear manual pause flag when starting a new track
        manuallyPaused = false;

        // Play
        currentAudio.play().catch(err => {
            logger.debug('Music autoplay prevented:', err);
        });
        fadeIn(currentAudio);
    }

    logger.debug('Playing track:', track.title);

    // Trigger track change event
    document.dispatchEvent(new CustomEvent('musicTrackChange', {
        detail: { track, mode: playbackMode, loop: loopEnabled }
    }));
}

/**
 * Play the current location's music (auto mode)
 */
export function playLocationMusic() {
    if (fightMusic) return; // the fight's track holds until the fight ends
    const state = getGameStateSync();
    const currentLocation = state.location?.current;

    if (!currentLocation) {
        return;
    }

    // Only play in auto mode
    if (playbackMode !== 'auto') {
        return;
    }

    // Find the track that unlocks at this location
    const locationTrack = allTracks.find(t =>
        t.unlocks_at === currentLocation &&
        (t.auto_unlock || state.character?.music_tracks_unlocked?.includes(t.title))
    );

    if (locationTrack) {
        // Add unlocked property since we already verified it should be unlocked
        const unlockedTrack = { ...locationTrack, unlocked: true };
        playTrack(unlockedTrack);
    } else {
        // Play a default track if no location-specific track
        const defaultTrack = allTracks.find(t => t.auto_unlock);
        if (defaultTrack) {
            // Add unlocked property for auto-unlock tracks
            const unlockedTrack = { ...defaultTrack, unlocked: true };
            playTrack(unlockedTrack);
        }
    }
}

/**
 * A fight opens: cross-fade from the place's track to a fight track (a WAV
 * from /res/sfx, picked by sfxSystem.fightMusicFile). Music the player paused
 * stays paused.
 * @param {string} file - the fight track's url
 */
export function startFightMusic(file) {
    if (!file || fightMusic || !combatMusic) return;
    placeTrack = currentTrack;
    fightMusic = true;
    const previous = currentAudio;
    currentAudio = null;
    fadeOutAndStop(previous);
    currentTrack = { title: 'Battle', file, unlocked: true, fight: true };
    currentAudio = new Audio(file);
    currentAudio.loop = true;
    currentAudio.volume = 0;
    currentAudio.play().catch(err => logger.debug('Fight music autoplay prevented:', err));
    fadeIn(currentAudio);
    document.dispatchEvent(new CustomEvent('musicTrackChange', { detail: { track: currentTrack, mode: playbackMode, loop: true } }));
}

/** The fight is over: cross-fade back to the place's track. */
export function endFightMusic() {
    if (!fightMusic) return;
    fightMusic = false;
    const fightAudio = currentAudio;
    const back = placeTrack;
    placeTrack = null;
    if (playbackMode === 'auto') {
        currentTrack = null; // let the place's track start fresh
        playLocationMusic();
    } else if (back) {
        currentTrack = null;
        playTrack(back, !manuallyPaused); // place music off: cue it, paused
    }
    // Nothing to go back to: just fade the fight out.
    if (currentAudio === fightAudio) {
        fadeOutAndStop(fightAudio);
        currentAudio = null;
        currentTrack = null;
    }
}

/**
 * Stop current music
 */
export function stopMusic() {
    if (currentAudio) {
        currentAudio.pause();
        currentAudio.currentTime = 0;
        currentAudio = null;
    }
    currentTrack = null;
}

/**
 * Pause current music
 */
export function pauseMusic() {
    if (currentAudio) {
        currentAudio.pause();
        // Pausing the fight's track only quiets this fight; the place's music keeps its setting.
        if (fightMusic) return;
        manuallyPaused = true; // Mark as manually paused
        savePaused();
    }
}

/**
 * Resume current music
 */
export function resumeMusic() {
    if (currentAudio) {
        currentAudio.play().catch(err => {
            logger.debug('Music play prevented:', err);
        });
        // A track cued while paused starts silent: bring it up.
        if (currentAudio.volume === 0) fadeIn(currentAudio);
        if (fightMusic) return;
        manuallyPaused = false; // Clear manual pause flag
        savePaused();
    }
}

/** Is the place's music (town and travel) switched on? */
export function isPlaceMusicOn() { return !manuallyPaused; }

/** Is the fight music switched on? */
export function isCombatMusicOn() { return combatMusic; }

/** Settings → Town and travel music: the same switch as the player's play/pause. */
export function setPlaceMusic(on) {
    on = !!on;
    if (fightMusic) {
        // The fight's track plays on; the place's music takes the setting when the fight ends.
        manuallyPaused = !on;
        savePaused();
        return;
    }
    if (on) {
        if (currentAudio) resumeMusic();
        else { manuallyPaused = false; savePaused(); playLocationMusic(); }
    } else if (currentAudio) {
        pauseMusic();
    } else {
        manuallyPaused = true;
        savePaused();
    }
    document.dispatchEvent(new CustomEvent('musicPlayPauseToggle', { detail: { paused: !currentAudio || currentAudio.paused } }));
}

/** Settings → Fight music. Off mid-fight: back to the place's music now. On: from the next fight. */
export function setCombatMusic(on) {
    combatMusic = !!on;
    localStorage.setItem('combatMusic', String(combatMusic));
    if (!combatMusic && fightMusic) endFightMusic();
}

/**
 * Toggle play/pause
 */
export function togglePlayPause() {
    if (!currentAudio) {
        return;
    }

    if (currentAudio.paused) {
        resumeMusic();
    } else {
        pauseMusic();
    }

    // Trigger event to update UI
    document.dispatchEvent(new CustomEvent('musicPlayPauseToggle', {
        detail: { paused: currentAudio.paused }
    }));
}

/**
 * Set volume
 * @param {number} volume - Volume level (0.0 to 1.0)
 */
export function setVolume(volume) {
    currentVolume = Math.max(0, Math.min(1, volume));
    localStorage.setItem('musicVolume', currentVolume.toString());

    if (currentAudio) {
        currentAudio.volume = musicLevel();
    }

    // Trigger event to update UI
    document.dispatchEvent(new CustomEvent('musicVolumeChange', {
        detail: { volume: currentVolume }
    }));
}

/**
 * Get current volume
 * @returns {number} Current volume (0.0 to 1.0)
 */
export function getVolume() {
    return currentVolume;
}

/**
 * Check if a track should be unlocked at current location
 * and unlock it if needed
 */
export function checkAndUnlockLocationMusic() {
    const state = getGameStateSync();
    const currentLocation = state.location?.current;
    const unlockedTracks = state.character?.music_tracks_unlocked || [];

    if (!currentLocation) return;

    // Find track for this location
    const locationTrack = allTracks.find(t => t.unlocks_at === currentLocation);

    if (locationTrack && !locationTrack.auto_unlock && !unlockedTracks.includes(locationTrack.title)) {
        // Unlock the track
        state.character.music_tracks_unlocked = [...unlockedTracks, locationTrack.title];
        logger.info('Unlocked music track:', locationTrack.title);

        // Trigger unlock event
        document.dispatchEvent(new CustomEvent('musicUnlocked', {
            detail: { track: locationTrack }
        }));
    }
}

// Export for global access
window.musicSystem = {
    playTrack,
    playLocationMusic,
    checkAndUnlockLocationMusic,
    stopMusic,
    pauseMusic,
    resumeMusic,
    togglePlayPause,
    setPlaybackMode,
    toggleLoop,
    setVolume,
    getVolume,
    getPlaybackMode,
    isLoopEnabled,
    getCurrentTrack,
    getAllTracks,
    isPlaceMusicOn,
    isCombatMusicOn,
    setPlaceMusic,
    setCombatMusic
};

logger.debug('Music system module loaded');
