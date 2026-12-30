import { c as ValidationError } from "./dates-CIL1z9EY-DL89Gle2.js";
//#region node_modules/javascript-excel/dist/address-BGH42dEg.js
/**
* A1 address helpers (docs/api.md §4.1). Indices are zero-based.
*/
/** Rows per sheet in the xlsx format. */
var MAX_ROWS = 1048576;
/** Columns per sheet in the xlsx format (A..XFD). */
var MAX_COLS = 16384;
function invalidRef(ref, why) {
	return new ValidationError("INVALID_REF", `Invalid reference ${JSON.stringify(ref)}: ${why}.`, { details: { ref } });
}
function checkIndex(n, max, what) {
	if (!Number.isInteger(n) || n < 0 || n >= max) throw new ValidationError("OUT_OF_BOUNDS", `${what} index ${n} is outside 0..${max - 1}.`, { details: {
		index: n,
		max: max - 1
	} });
}
/** Column index to letters: 0 → 'A', 16383 → 'XFD'. */
function encodeCol(col) {
	checkIndex(col, MAX_COLS, "Column");
	let s = "";
	for (let n = col + 1; n > 0; n = Math.floor((n - 1) / 26)) s = String.fromCharCode(65 + (n - 1) % 26) + s;
	return s;
}
/** Column letters to index: 'A' → 0, 'XFD' → 16383. Case-insensitive. */
function decodeCol(letters) {
	if (typeof letters !== "string" || !/^[A-Za-z]{1,3}$/.test(letters)) throw invalidRef(letters, "expected column letters");
	let n = 0;
	for (const ch of letters.toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64);
	if (n > 16384) throw invalidRef(letters, "beyond column XFD");
	return n - 1;
}
/** { row: 0, col: 1 } → 'B1'. */
function encodeCell(a) {
	checkIndex(a.row, MAX_ROWS, "Row");
	return encodeCol(a.col) + String(a.row + 1);
}
var CELL_RE = /^\$?([A-Za-z]{1,3})\$?([1-9][0-9]{0,6})$/;
/** 'B1' or '$B$1' → { row: 0, col: 1 }. */
function decodeCell(ref) {
	const m = typeof ref === "string" ? CELL_RE.exec(ref) : null;
	if (!m) throw invalidRef(ref, "expected an A1 cell reference");
	const row = Number(m[2]) - 1;
	if (row >= 1048576) throw invalidRef(ref, "beyond row 1048576");
	return {
		row,
		col: decodeCol(m[1])
	};
}
/** Range to 'A1:C3' (a single cell gives 'A1'). */
function encodeRange(r) {
	const a = encodeCell(r.start);
	const b = encodeCell(r.end);
	return a === b ? a : `${a}:${b}`;
}
/** 'A1:C3' or 'A1' → range, normalised so start is top-left. */
function decodeRange(ref) {
	if (typeof ref !== "string") throw invalidRef(ref, "expected an A1 range");
	const parts = ref.split(":");
	if (parts.length > 2) throw invalidRef(ref, "expected an A1 range");
	const a = decodeCell(parts[0]);
	const b = parts.length === 2 ? decodeCell(parts[1]) : a;
	return {
		start: {
			row: Math.min(a.row, b.row),
			col: Math.min(a.col, b.col)
		},
		end: {
			row: Math.max(a.row, b.row),
			col: Math.max(a.col, b.col)
		}
	};
}
//#endregion
//#region node_modules/javascript-excel/dist/colors-B8Nf_xTx.js
/** The Office theme's colours in clrScheme order (dk1, lt1, dk2, lt2, accent1..6, hlink, folHlink), as the writer embeds it. */
var DEFAULT_THEME = [
	"000000",
	"FFFFFF",
	"44546A",
	"E7E6E6",
	"4472C4",
	"ED7D31",
	"A5A5A5",
	"FFC000",
	"5B9BD5",
	"70AD47",
	"0563C1",
	"954F72"
];
/** The default indexed palette, entries 0–63 (ECMA-376 §18.8.27); 64 is the system foreground, 65 the system background. */
var PALETTE = "000000 FFFFFF FF0000 00FF00 0000FF FFFF00 FF00FF 00FFFF 000000 FFFFFF FF0000 00FF00 0000FF FFFF00 FF00FF 00FFFF 800000 008000 000080 808000 800080 008080 C0C0C0 808080 9999FF 993366 FFFFCC CCFFFF 660066 FF8080 0066CC CCCCFF 000080 FF00FF FFFF00 00FFFF 800080 800000 008080 0000FF 00CCFF CCFFFF CCFFCC FFFF99 99CCFF FF99CC CC99FF FFCC99 3366FF 33CCCC 99CC00 FFCC00 FF9900 FF6600 666699 969696 003366 339966 003300 333300 993300 993366 333399 333333".split(" ");
/** Theme colour index (as cells use it) to clrScheme position: the first two pairs are swapped (§3.5.6). */
var THEME_ORDER = [
	1,
	0,
	3,
	2,
	4,
	5,
	6,
	7,
	8,
	9,
	10,
	11
];
function argb(s) {
	if (typeof s !== "string") return void 0;
	const hex = s.startsWith("#") ? s.slice(1) : s;
	if (/^[0-9a-f]{6}$/i.test(hex)) return `FF${hex.toUpperCase()}`;
	if (/^[0-9a-f]{8}$/i.test(hex)) return hex.toUpperCase();
}
/**
* Resolves any `Color` to ARGB ('FFRRGGBB'). Theme colours use the file's
* theme and apply the tint (ECMA-376 §18.8.19, on HSL luminance); indexed
* colours use the file's palette. Without them, the defaults are used.
* Automatic colour and anything unreadable give black.
*/
function resolveColor(color, ctx) {
	if (typeof color === "string") return argb(color) ?? "FF000000";
	if ("rgb" in color) return argb(color.rgb) ?? "FF000000";
	if ("indexed" in color) {
		const i = color.indexed;
		if (i === 64) return "FF000000";
		if (i === 65) return "FFFFFFFF";
		return argb(ctx?.indexedColors?.[i]) ?? (PALETTE[i] ? `FF${PALETTE[i]}` : "FF000000");
	}
	if ("theme" in color) {
		const pos = THEME_ORDER[color.theme];
		if (pos === void 0) return "FF000000";
		const base = argb(ctx?.theme?.colors[pos]) ?? `FF${DEFAULT_THEME[pos]}`;
		return color.tint ? tinted(base, color.tint) : base;
	}
	return "FF000000";
}
/** Applies a tint to the HSL luminance: darker for negative tints, lighter for positive ones. */
function tinted(base, tint) {
	const [h, l, s] = rgbToHls(Number.parseInt(base.slice(2, 4), 16) / 255, Number.parseInt(base.slice(4, 6), 16) / 255, Number.parseInt(base.slice(6, 8), 16) / 255);
	const t = Math.max(-1, Math.min(1, tint));
	const [r2, g2, b2] = hlsToRgb(h, t < 0 ? l * (1 + t) : l * (1 - t) + t, s);
	const hex = (x) => Math.round(Math.max(0, Math.min(1, x)) * 255).toString(16).padStart(2, "0").toUpperCase();
	return `${base.slice(0, 2)}${hex(r2)}${hex(g2)}${hex(b2)}`;
}
function rgbToHls(r, g, b) {
	const max = Math.max(r, g, b);
	const min = Math.min(r, g, b);
	const l = (max + min) / 2;
	if (max === min) return [
		0,
		l,
		0
	];
	const d = max - min;
	const s = l <= .5 ? d / (max + min) : d / (2 - max - min);
	let h;
	if (max === r) h = (g - b) / d;
	else if (max === g) h = 2 + (b - r) / d;
	else h = 4 + (r - g) / d;
	h = (h / 6 % 1 + 1) % 1;
	return [
		h,
		l,
		s
	];
}
function hlsToRgb(h, l, s) {
	if (s === 0) return [
		l,
		l,
		l
	];
	const m2 = l <= .5 ? l * (1 + s) : l + s - l * s;
	const m1 = 2 * l - m2;
	const v = (hue) => {
		const x = (hue % 1 + 1) % 1;
		if (x < 1 / 6) return m1 + (m2 - m1) * x * 6;
		if (x < .5) return m2;
		if (x < 2 / 3) return m1 + (m2 - m1) * (2 / 3 - x) * 6;
		return m1;
	};
	return [
		v(h + 1 / 3),
		v(h),
		v(h - 1 / 3)
	];
}
//#endregion
export { decodeCol as a, encodeCol as c, decodeCell as i, encodeRange as l, MAX_COLS as n, decodeRange as o, MAX_ROWS as r, encodeCell as s, resolveColor as t };
