/**
 * Gold as players read it: digits grouped the way XP is (12,345).
 * Display only; amounts themselves come from the server.
 */

/** 12345 → "12,345" */
export function groupDigits(n) {
    return Math.trunc(Number(n) || 0).toLocaleString('en-US');
}

/**
 * A gold stack's count for its slot badge, which fits about four characters:
 * up to 9,999 in full, then 10k-999k in green, 1m-999m in blue and 1b up in
 * purple, always rounded down. The full amount goes on the slot's hover tip and
 * the examine window. color is '' for the label's own.
 */
export function goldBadge(n) {
    const v = Math.trunc(Number(n) || 0);
    if (v < 1e4) return { text: groupDigits(v), color: '' };
    if (v < 1e6) return { text: `${Math.floor(v / 1e3)}k`, color: '#4ade80' };
    if (v < 1e9) return { text: `${Math.floor(v / 1e6)}m`, color: '#60a5fa' };
    return { text: `${groupDigits(v / 1e9)}b`, color: '#c084fc' };
}

/**
 * Write a slot's stack count into its label. Gold gets the short, coloured form
 * (and a smaller font past four characters); every label keeps the full count
 * in data-qty for the hover tip and the examine window.
 */
export function setStackCount(label, itemId, qty) {
    const { text, color } = itemId === 'gold-piece' ? goldBadge(qty) : { text: String(qty), color: '' };
    label.textContent = text;
    label.dataset.qty = String(qty);
    if (label.dataset.baseFont === undefined) label.dataset.baseFont = label.style.fontSize;
    if (label.dataset.baseColor === undefined) label.dataset.baseColor = label.style.color;
    label.style.fontSize = text.length > 4 ? '8px' : label.dataset.baseFont;
    label.style.color = color || label.dataset.baseColor;
}
