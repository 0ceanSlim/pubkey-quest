/**
 * Sound effects (docs/draft/sound-effects.md).
 *
 * The server names cues; the sounds are WAVs rendered by codex into
 * /res/sfx/ with a manifest. A cue is `id[.take][:amount][@member]`
 * (cmd/server/game/sfx): `.take` is a variant, or a kind of variant (a take
 * whose name starts with "<take>-"), else any take; `:amount` scales a sound
 * that repeats (heal by HP); `@member` cues are filtered by the server.
 *
 * Nothing plays before the first click or key press (browsers need a
 * gesture); cues before that are dropped, not queued. Groups load lazily:
 * jingles on unlock, combat when a fight opens (the footsteps with it), fishing
 * when the Cast & Reel window opens, music when its track is asked for.
 *
 * @module systems/sfxSystem
 */

import { logger } from '../lib/logger.js';

const MAX_VOICES = 8;
const SAME_CUE_MS = 40;      // the same sound re-fired this soon is one sound
const JINGLE_GAP_MS = 120;

let ctx = null;
let master = null;
let manifest = null;
let manifestPromise = null;
const buffers = new Map();   // file url → AudioBuffer
const loading = new Map();   // file url → Promise
const lastPlayed = new Map();
let voices = 0;

let volume = readVolume();
let muted = localStorage.getItem('sfxMuted') === 'true';

function readVolume() {
    const v = parseFloat(localStorage.getItem('sfxVolume'));
    return Number.isFinite(v) ? Math.max(0, Math.min(1, v)) : 0.5;
}

/** Wire the unlock gesture. Called once at start. */
export function initSfx() {
    const unlock = () => {
        if (!ctx) {
            const AC = window.AudioContext || window.webkitAudioContext;
            if (!AC) return;
            ctx = new AC();
            master = ctx.createGain();
            master.gain.value = muted ? 0 : volume;
            master.connect(ctx.destination);
            loadGroup('jingle');
        }
        if (ctx.state === 'suspended') ctx.resume().catch(() => {});
    };
    window.addEventListener('pointerdown', unlock, { capture: true });
    window.addEventListener('keydown', unlock, { capture: true });
}

function getManifest() {
    if (manifest) return Promise.resolve(manifest);
    if (!manifestPromise) {
        manifestPromise = fetch('/res/sfx/manifest.json')
            .then(r => (r.ok ? r.json() : Promise.reject(new Error(`manifest ${r.status}`))))
            .then(m => (manifest = m))
            .catch(err => { logger.warn('Sound manifest failed to load:', err); manifestPromise = null; return null; });
    }
    return manifestPromise;
}

function filesOf(entry) {
    return entry.variants ? Object.values(entry.variants) : (entry.file ? [entry.file] : []);
}

function loadFile(url) {
    if (!ctx || buffers.has(url)) return Promise.resolve(buffers.get(url));
    if (!loading.has(url)) {
        loading.set(url, fetch(url)
            .then(r => r.arrayBuffer())
            .then(b => ctx.decodeAudioData(b))
            .then(buf => { buffers.set(url, buf); return buf; })
            .catch(err => { logger.warn('Sound failed to load:', url, err); })
            .finally(() => loading.delete(url)));
    }
    return loading.get(url);
}

/** Start loading every sound of a group (combat, jingle). Music loads on demand. */
export async function loadGroup(group) {
    const m = await getManifest();
    if (!m || !ctx) return;
    for (const entry of Object.values(m.sounds)) {
        if (entry.group === group) filesOf(entry).forEach(loadFile);
    }
}

/** Parse `id[.take][:amount][@member]`. */
function parseCue(cue) {
    let s = String(cue || '');
    const at = s.indexOf('@');
    if (at >= 0) s = s.slice(0, at);
    let amount = 0;
    const colon = s.indexOf(':');
    if (colon >= 0) { amount = parseInt(s.slice(colon + 1), 10) || 0; s = s.slice(0, colon); }
    const dot = s.indexOf('.');
    return dot >= 0 ? { id: s.slice(0, dot), take: s.slice(dot + 1), amount } : { id: s, take: '', amount };
}

/** The file a take resolves to: the named one, else a random one of its kind, else any. */
function pickFile(entry, take) {
    if (!entry.variants) return entry.file;
    const names = Object.keys(entry.variants);
    let pool = take && entry.variants[take] ? [take] : [];
    if (!pool.length && take) pool = names.filter(n => n.startsWith(take + '-'));
    if (!pool.length) pool = names;
    return entry.variants[pool[Math.floor(Math.random() * pool.length)]];
}

/**
 * Play one cue now. Returns its length in seconds (0 if nothing played).
 * `opts.gain` scales it (0–1) under its own volume: others' footsteps are
 * quieter than yours.
 */
export function play(cue, opts = {}) {
    if (!ctx || muted || volume <= 0 || !manifest) {
        if (ctx && !manifest) getManifest();
        return 0;
    }
    const { id, take, amount } = parseCue(cue);
    const entry = manifest.sounds[id];
    if (!entry) return 0;
    const now = performance.now();
    if (now - (lastPlayed.get(id) ?? -1e9) < SAME_CUE_MS) return 0;
    lastPlayed.set(id, now);

    const times = entry.repeat && amount > 0
        ? Math.max(1, Math.min(entry.repeat.max || 1, Math.ceil(amount / (entry.repeat.per || 1))))
        : 1;
    const gap = entry.repeat?.gap ?? 0;
    let length = 0;
    for (let i = 0; i < times; i++) {
        const url = pickFile(entry, take);
        const buf = buffers.get(url);
        if (!buf) {
            // Not loaded yet: play it if it arrives at once, else let it go.
            const asked = performance.now();
            loadFile(url).then(b => { if (b && performance.now() - asked < 400) startBuffer(entry, b, i * gap, opts.gain); });
            continue;
        }
        if (voices >= MAX_VOICES) break;
        startBuffer(entry, buf, i * gap, opts.gain);
        length = Math.max(length, i * gap + buf.duration);
    }
    if (length && entry.duck) window.dispatchEvent(new CustomEvent('sfx:duck', { detail: { ms: length * 1000 } }));
    return length;
}

function startBuffer(entry, buf, after, gain = 1) {
    if (voices >= MAX_VOICES) return;
    {
        const src = ctx.createBufferSource();
        src.buffer = buf;
        const jitter = entry.jitter ?? 0;
        src.playbackRate.value = 1 + (Math.random() * 2 - 1) * jitter;
        const g = ctx.createGain();
        g.gain.value = (entry.volume ?? 0.6) * Math.max(0, Math.min(1, gain ?? 1));
        src.connect(g).connect(master);
        voices++;
        src.onended = () => { voices--; };
        src.start(ctx.currentTime + after);
    }
}

/**
 * Cues from a response outside the combat log: of several jingles only the
 * most important plays (two at once sound broken); fishing sounds play one
 * after another (the plop as the cast ends, the escape after the snap); the
 * rest play as they are.
 */
export function playCues(list) {
    if (!Array.isArray(list) || !list.length) return;
    const fishing = list.filter(cue => manifest?.sounds[parseCue(cue).id]?.group === 'fishing');
    if (fishing.length) {
        playInTurn(fishing);
        list = list.filter(cue => !fishing.includes(cue));
        if (!list.length) return;
    }
    let best = null;
    for (const cue of list) {
        const entry = manifest?.sounds[parseCue(cue).id];
        if (entry?.group === 'jingle' && entry.priority) {
            if (!best || entry.priority > best.priority) best = { cue, priority: entry.priority };
        }
    }
    let delay = 0;
    for (const cue of list) {
        const entry = manifest?.sounds[parseCue(cue).id];
        if (entry?.group === 'jingle' && entry.priority && cue !== best?.cue) continue;
        setTimeout(() => play(cue), delay);
        delay += JINGLE_GAP_MS;
    }
}

/** Each cue as the one before it ends (a sound not loaded yet waits the jingle gap). */
function playInTurn(cues, i = 0) {
    if (i >= cues.length) return;
    const length = play(cues[i]);
    setTimeout(() => playInTurn(cues, i + 1), Math.max(JINGLE_GAP_MS, length * 1000 - 40));
}

/**
 * The progress jingles a response earns, read from the fields every handler
 * already sends (level_up, quests_*, quest_accepted, poi_discovered,
 * newly_discovered, badges_earned), plus any cues it names in `sfx`.
 */
export function cuesFromResponse(data) {
    if (!data || typeof data !== 'object') return [];
    const out = [];
    if (data.level_up?.leveled) out.push('level-up');
    if (data.quests_completed?.length) out.push('quest-complete');
    else if (data.quests_advanced?.length) out.push('quest-step');
    if (data.quest_accepted) out.push('quest-accepted');
    if (data.poi_discovered || data.newly_discovered === true) out.push('discover');
    if (data.badges_earned?.length) out.push('badge');
    if (Array.isArray(data.sfx)) out.push(...data.sfx);
    return out;
}

/** The cues riding one combat log line, played as it appears. */
export function playLineCues(cues) {
    for (const cue of cues || []) play(cue);
}

/** A random take of the fight music for a difficulty band (trivial plays easy). */
export async function fightMusicFile(difficulty) {
    const m = await getManifest();
    const band = { trivial: 'easy', easy: 'easy', fair: 'fair', tough: 'tough', deadly: 'deadly' }[String(difficulty || '').toLowerCase()] || 'fair';
    const entry = m?.sounds[`music-fight-${band}`];
    return entry ? pickFile(entry, '') : null;
}

export function getSfxVolume() { return volume; }
export function isSfxMuted() { return muted; }

/** Settings → Sound. 0–1; plays a blip at the new level. */
export function setSfxVolume(v) {
    volume = Math.max(0, Math.min(1, Number(v)));
    localStorage.setItem('sfxVolume', String(volume));
    if (master) master.gain.value = muted ? 0 : volume;
    play('your-turn');
}

export function setSfxMuted(on) {
    muted = !!on;
    localStorage.setItem('sfxMuted', String(muted));
    if (master) master.gain.value = muted ? 0 : volume;
}

/** Every sound id with its takes, for the debug console's list. */
export async function listSounds() {
    const m = await getManifest();
    return m ? Object.entries(m.sounds).filter(([, e]) => e.group !== 'music').map(([id, e]) => ({ id, takes: e.variants ? Object.keys(e.variants) : [] })) : [];
}
