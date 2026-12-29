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
 * up to 9,999 in full, then 12.3k / 123k / 1.2m. The full amount goes on the
 * slot's hover tip and the examine window.
 */
export function shortGold(n) {
    const v = Math.trunc(Number(n) || 0);
    if (v < 10000) return groupDigits(v);
    const short = (x, unit) => `${x < 100 ? Math.floor(x * 10) / 10 : Math.floor(x)}${unit}`;
    if (v < 1e6) return short(v / 1e3, 'k');
    return short(v / 1e6, 'm');
}

/**
 * Write a slot's stack count into its label. Gold gets the short form (and a
 * smaller font once it runs past four characters); every label keeps the full
 * count in data-qty for the hover tip and the examine window.
 */
export function setStackCount(label, itemId, qty) {
    const text = itemId === 'gold-piece' ? shortGold(qty) : String(qty);
    label.textContent = text;
    label.dataset.qty = String(qty);
    if (label.dataset.baseFont === undefined) label.dataset.baseFont = label.style.fontSize;
    label.style.fontSize = text.length > 4 ? '8px' : label.dataset.baseFont;
}
