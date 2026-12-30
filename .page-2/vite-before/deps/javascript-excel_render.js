import { t as dateToSerial } from "./dates-CIL1z9EY-DL89Gle2.js";
import { i as decodeCell, n as MAX_COLS, o as decodeRange, r as MAX_ROWS, t as resolveColor } from "./colors-B8Nf_xTx-DHEn1kXs.js";
import { t as cellText } from "./cells-CrMF8h_t-BW7We3MH.js";
//#region node_modules/javascript-excel/dist/render.js
var states = /* @__PURE__ */ new WeakMap();
var BUCKET = 64;
var CELL_CACHE = 2e4;
var key = (r, c) => r * MAX_COLS + c;
function state(s) {
	const st = states.get(s);
	if (!st) throw new TypeError("Not a RenderSheet: create one with createRenderSheet().");
	return st;
}
var asCell = (c) => {
	if (c === void 0 || c === null) return void 0;
	if (typeof c !== "object" || c instanceof Date || "error" in c || "richText" in c) return { value: c };
	return c;
};
function charsToPx(chars, mdw) {
	if (!(chars > 0)) return 0;
	const fileWidth = Math.trunc((chars * mdw + 5) / mdw * 256) / 256;
	return Math.trunc((256 * fileWidth + Math.trunc(128 / mdw)) / 256 * mdw);
}
/** Creates the render model of one sheet. Reader output (`Workbook<Cell>`) and built workbooks with bare values both work. */
function createRenderSheet(workbook, sheet, options = {}) {
	const sh = workbook.sheets[sheet];
	if (!sh) throw new RangeError(`Sheet index ${sheet} does not exist.`);
	const mdw = options.maxDigitWidth ?? 7;
	let usedRows = 0;
	let usedCols = 0;
	let dim;
	try {
		dim = sh.dimension ? decodeRange(sh.dimension) : void 0;
	} catch {
		dim = void 0;
	}
	if (dim) {
		usedRows = dim.end.row + 1;
		usedCols = dim.end.col + 1;
	} else {
		usedRows = sh.rows.length;
		for (const row of sh.rows) if (row && row.length > usedCols) usedCols = row.length;
	}
	const merges = [];
	for (const ref of sh.merges ?? []) try {
		const m = decodeRange(ref);
		merges.push({
			r0: m.start.row,
			c0: m.start.col,
			r1: m.end.row,
			c1: m.end.col
		});
		usedRows = Math.max(usedRows, m.end.row + 1);
		usedCols = Math.max(usedCols, m.end.col + 1);
	} catch {}
	const freeze = sh.view?.freeze;
	const rows = Math.min(MAX_ROWS, Math.max(usedRows, freeze?.rows ?? 0) + Math.max(0, options.margin?.rows ?? 50));
	const cols = Math.min(MAX_COLS, Math.max(usedCols, freeze?.cols ?? 0) + Math.max(0, options.margin?.cols ?? 10));
	const defaultRowPx = (sh.defaultRowHeight ?? 15) * 96 / 72;
	const rowTops = new Float64Array(rows + 1);
	for (let r = 0; r < rows; r++) {
		const p = sh.rowProps?.[r];
		const h = p?.hidden ? 0 : p?.height !== void 0 ? p.height * 96 / 72 : defaultRowPx;
		rowTops[r + 1] = rowTops[r] + Math.max(0, h);
	}
	const defaultColPx = charsToPx(sh.defaultColWidth ?? 8.43, mdw);
	const colLefts = new Float64Array(cols + 1);
	for (let c = 0; c < cols; c++) {
		const p = sh.colProps?.[c];
		let w = defaultColPx;
		if (p?.hidden) w = 0;
		else if (typeof p?.width === "number") w = charsToPx(p.width, mdw);
		else if (p?.width && typeof p.width === "object") w = "wpx" in p.width ? Math.max(0, p.width.wpx) : charsToPx(p.width.wch, mdw);
		colLefts[c + 1] = colLefts[c] + w;
	}
	const buckets = /* @__PURE__ */ new Map();
	merges.forEach((m, i) => {
		for (let b = Math.floor(m.r0 / BUCKET); b <= Math.floor(m.r1 / BUCKET); b++) {
			const list = buckets.get(b);
			if (list) list.push(i);
			else buckets.set(b, [i]);
		}
	});
	const handle = Object.freeze({
		sheet,
		name: sh.name
	});
	const st = {
		wb: workbook,
		sh,
		rows,
		cols,
		usedRows,
		usedCols,
		rowTops,
		defaultRowPx,
		colLefts,
		merges,
		buckets,
		format: options.format,
		locale: options.locale ?? "en-US",
		schemes: new Set((options.hyperlinkSchemes ?? [
			"http",
			"https",
			"mailto"
		]).map((x) => x.toLowerCase())),
		defaultFont: workbook.defaultFont ?? {},
		styles: /* @__PURE__ */ new WeakMap(),
		plain: void 0,
		cells: /* @__PURE__ */ new Map()
	};
	st.plain = buildStyle(st, void 0);
	states.set(handle, st);
	return handle;
}
function sheetExtent(s) {
	const st = state(s);
	return {
		rows: st.rows,
		cols: st.cols
	};
}
function sheetSettings(s) {
	const st = state(s);
	const v = st.sh.view;
	const cell = (ref) => {
		try {
			return ref ? decodeCell(ref) : void 0;
		} catch {
			return;
		}
	};
	let selection = null;
	try {
		selection = v?.selection ? decodeRange(v.selection) : null;
	} catch {
		selection = null;
	}
	return {
		freeze: {
			rows: v?.freeze?.rows ?? 0,
			cols: v?.freeze?.cols ?? 0
		},
		rightToLeft: v?.rightToLeft === true,
		showGridLines: v?.showGridLines !== false,
		showHeaders: v?.showRowColHeaders !== false,
		zoom: v?.zoom ?? 100,
		activeCell: cell(v?.activeCell) ?? {
			row: 0,
			col: 0
		},
		selection,
		tabColor: st.sh.tabColor ? hex(st, st.sh.tabColor) : null
	};
}
var clampTo = (i, n) => Math.max(0, Math.min(n, Math.trunc(i)));
function rowTop(s, row) {
	const st = state(s);
	return st.rowTops[clampTo(row, st.rows)];
}
function rowHeight(s, row) {
	const st = state(s);
	const r = clampTo(row, st.rows - 1);
	return st.rowTops[r + 1] - st.rowTops[r];
}
function colLeft(s, col) {
	const st = state(s);
	return st.colLefts[clampTo(col, st.cols)];
}
function colWidth(s, col) {
	const st = state(s);
	const c = clampTo(col, st.cols - 1);
	return st.colLefts[c + 1] - st.colLefts[c];
}
function isRowHidden(s, row) {
	return rowHeight(s, row) === 0;
}
/** Excel's largest row height, 409 pt, in CSS px. */
var MAX_ROW_PX = 39264 / 72;
/** True when the row's height comes from the file (`rowProps[row].height`); only other rows may be auto-fitted (§5.8.1). */
function hasStoredRowHeight(s, row) {
	return state(s).sh.rowProps?.[row]?.height !== void 0;
}
/**
* Sets measured heights, in CSS px at zoom 100 %, for rows without a stored height: the viewer's
* auto-fit (§5.8.1). Rows with a stored height, hidden rows and rows outside the extent are ignored.
* Heights are clamped to [default row height, 409 pt], so auto-fit only grows rows. The offset table
* is rebuilt from the first changed row onwards. Returns true when anything changed.
* (An array, not an Iterable, so the declaration works with ES5 lib typings; see Consumer TS.)
*/
function setRowHeights(s, heights) {
	const st = state(s);
	const tops = st.rowTops;
	const updates = /* @__PURE__ */ new Map();
	let first = Number.POSITIVE_INFINITY;
	for (const [row, px] of heights) {
		if (!(Number.isInteger(row) && row >= 0 && row < st.rows) || !Number.isFinite(px)) continue;
		const props = st.sh.rowProps?.[row];
		if (props?.hidden || props?.height !== void 0) continue;
		const current = tops[row + 1] - tops[row];
		if (current === 0) continue;
		const next = Math.min(MAX_ROW_PX, Math.max(st.defaultRowPx, px));
		if (next !== current) {
			updates.set(row, next);
			if (row < first) first = row;
		}
	}
	if (updates.size === 0) return false;
	let oldTop = tops[first];
	for (let r = first; r < st.rows; r++) {
		const oldNext = tops[r + 1];
		tops[r + 1] = tops[r] + (updates.get(r) ?? oldNext - oldTop);
		oldTop = oldNext;
	}
	return true;
}
function isColHidden(s, col) {
	return colWidth(s, col) === 0;
}
/** The last index i with offsets[i] <= pos whose size is > 0; the first visible one when pos is before 0. */
function at(offsets, n, pos) {
	let lo = 0;
	let hi = n;
	while (lo < hi) {
		const mid = lo + hi + 1 >> 1;
		if (offsets[mid] <= pos) lo = mid;
		else hi = mid - 1;
	}
	let i = Math.min(lo, n - 1);
	while (i > 0 && offsets[i + 1] - offsets[i] === 0) i--;
	while (i < n - 1 && offsets[i + 1] - offsets[i] === 0) i++;
	return i;
}
function rowAt(s, y) {
	const st = state(s);
	return at(st.rowTops, st.rows, y);
}
function colAt(s, x) {
	const st = state(s);
	return at(st.colLefts, st.cols, x);
}
function mergeIndex(st, r, c) {
	const list = st.buckets.get(Math.floor(r / BUCKET));
	if (!list) return void 0;
	for (const i of list) {
		const m = st.merges[i];
		if (r >= m.r0 && r <= m.r1 && c >= m.c0 && c <= m.c1) return m;
	}
}
function mergeAt(s, row, col) {
	const m = mergeIndex(state(s), row, col);
	return m ? {
		anchor: {
			row: m.r0,
			col: m.c0
		},
		range: {
			start: {
				row: m.r0,
				col: m.c0
			},
			end: {
				row: m.r1,
				col: m.c1
			}
		}
	} : null;
}
var hex = (st, c) => `#${resolveColor(c, {
	theme: st.wb.theme,
	indexedColors: st.wb.indexedColors
}).slice(2)}`;
var isAuto = (c) => typeof c === "object" && c !== null && "auto" in c;
function buildFont(st, f) {
	const font = {
		...st.defaultFont,
		...f
	};
	const u = font.underline;
	return {
		family: font.name ?? "Calibri",
		sizePt: font.size ?? 11,
		color: font.color && !isAuto(font.color) ? hex(st, font.color) : "#000000",
		bold: font.bold === true,
		italic: font.italic === true,
		underline: u === true ? "single" : u === false || u === void 0 ? "none" : u,
		strike: font.strike === true,
		vertAlign: font.vertAlign ?? "baseline"
	};
}
function side(st, b) {
	if (!b || b.style === "none") return void 0;
	return {
		style: b.style,
		color: b.color && !isAuto(b.color) ? hex(st, b.color) : "#000000"
	};
}
function buildStyle(st, style) {
	let background = { kind: "none" };
	const fill = style?.fill;
	if (typeof fill === "string") background = {
		kind: "solid",
		color: hex(st, fill)
	};
	else if (fill && fill.type === "gradient") background = {
		kind: "gradient",
		gradient: fill.gradient,
		degree: fill.degree ?? 0,
		stops: fill.stops.map((x) => ({
			position: x.position,
			color: hex(st, x.color)
		}))
	};
	else if (fill && "pattern" in fill && fill.pattern !== "none") {
		const fg = fill.fgColor && !isAuto(fill.fgColor) ? hex(st, fill.fgColor) : "#000000";
		background = fill.pattern === "solid" ? {
			kind: "solid",
			color: fg
		} : {
			kind: "pattern",
			pattern: fill.pattern,
			fg,
			bg: fill.bgColor && !isAuto(fill.bgColor) ? hex(st, fill.bgColor) : "#FFFFFF"
		};
	}
	const b = style?.border;
	const diagonal = side(st, b?.diagonal);
	const a = style?.alignment;
	const out = {
		font: buildFont(st, style?.font),
		background,
		border: {
			top: side(st, b?.top),
			right: side(st, b?.right),
			bottom: side(st, b?.bottom),
			left: side(st, b?.left),
			diagonalUp: b?.diagonalUp ? diagonal : void 0,
			diagonalDown: b?.diagonalDown ? diagonal : void 0
		},
		align: {
			horizontal: a?.horizontal ?? "general",
			vertical: a?.vertical ?? "bottom",
			wrap: a?.wrapText === true,
			shrink: a?.shrinkToFit === true,
			indent: a?.indent ?? 0,
			rotation: a?.rotation ?? 0,
			direction: a?.readingOrder === "ltr" ? "ltr" : a?.readingOrder === "rtl" ? "rtl" : "auto"
		}
	};
	return Object.freeze(out);
}
function styleOf(st, style) {
	if (!style) return st.plain;
	let r = st.styles.get(style);
	if (!r) {
		r = buildStyle(st, style);
		st.styles.set(style, r);
	}
	return r;
}
/** The model style that applies at (r, c): the merge anchor's for covered cells, else the cell's, the row's or the column's. */
function modelStyle(st, r, c) {
	const m = mergeIndex(st, r, c);
	const [rr, cc] = m ? [m.r0, m.c0] : [r, c];
	return asCell(st.sh.rows[rr]?.[cc])?.style ?? st.sh.rowProps?.[rr]?.style ?? st.sh.colProps?.[cc]?.style;
}
var WEIGHT = {
	hair: 1,
	dotted: 2,
	dashDotDot: 3,
	dashDot: 4,
	dashed: 5,
	thin: 6,
	mediumDashDotDot: 7,
	slantDashDot: 8,
	mediumDashDot: 9,
	mediumDashed: 10,
	medium: 11,
	double: 12,
	thick: 13
};
/** The edge between `before` (upper/left cell) and `after` (lower/right cell); the later cell wins a tie. */
function winner(before, after) {
	if (!before) return after;
	if (!after) return before;
	return (WEIGHT[before.style] ?? 0) > (WEIGHT[after.style] ?? 0) ? before : after;
}
function prevVisible(offsets, i) {
	for (let j = i - 1; j >= 0; j--) if (offsets[j + 1] - offsets[j] > 0) return j;
	return -1;
}
function nextVisible(offsets, n, i) {
	for (let j = i + 1; j < n; j++) if (offsets[j + 1] - offsets[j] > 0) return j;
	return -1;
}
function edgesAt(st, r, c, own) {
	const edges = {};
	const up = prevVisible(st.rowTops, r);
	const left = prevVisible(st.colLefts, c);
	const top = up >= 0 ? winner(styleOf(st, modelStyle(st, up, c)).border.bottom, own.border.top) : own.border.top;
	const lft = left >= 0 ? winner(styleOf(st, modelStyle(st, r, left)).border.right, own.border.left) : own.border.left;
	if (top) edges.top = top;
	if (lft) edges.left = lft;
	if (nextVisible(st.colLefts, st.cols, c) < 0 && own.border.right) edges.right = own.border.right;
	if (nextVisible(st.rowTops, st.rows, r) < 0 && own.border.bottom) edges.bottom = own.border.bottom;
	return edges;
}
var PREFIXES = [
	"_xlfn._xlws.",
	"_xlfn.",
	"_xlpm.",
	"_xlws."
];
/** '=' + formula with Excel's storage prefixes removed outside string literals. */
function displayFormula(f) {
	let out = "=";
	let inString = false;
	for (let i = 0; i < f.length; i++) {
		const ch = f[i];
		if (ch === "\"") inString = !inString;
		if (!inString && ch === "_") {
			const p = PREFIXES.find((x) => f.slice(i, i + x.length).toLowerCase() === x);
			if (p) {
				i += p.length - 1;
				continue;
			}
		}
		out += ch;
	}
	return out;
}
function typeOf(cell) {
	if (cell.type) return cell.type;
	const v = cell.value;
	if (v === null || v === void 0) return "empty";
	if (typeof v === "number") return "number";
	if (typeof v === "string") return "string";
	if (typeof v === "boolean") return "boolean";
	if (v instanceof Date) return "date";
	return "error" in v ? "error" : "richText";
}
var alignFor = (t) => t === "number" || t === "date" ? "right" : t === "boolean" || t === "error" ? "center" : "left";
var argbToHex = (s) => s && /^[0-9a-f]{8}$/i.test(s) ? `#${s.slice(2).toUpperCase()}` : void 0;
function sheetRef(st, text) {
	const bang = text.lastIndexOf("!");
	const ref = (bang === -1 ? text : text.slice(bang + 1)).replace(/\$/g, "");
	if (bang === -1) return {
		sheet: st.wb.sheets.indexOf(st.sh),
		ref
	};
	let name = text.slice(0, bang);
	if (name.startsWith("'") && name.endsWith("'")) name = name.slice(1, -1).replace(/''/g, "'");
	const i = st.wb.sheets.findIndex((x) => x.name.toLowerCase() === name.toLowerCase());
	return {
		sheet: i === -1 ? null : i,
		ref
	};
}
function hyperlink(st, h) {
	if (h === void 0) return void 0;
	const tooltip = typeof h === "object" ? h.tooltip : void 0;
	const tip = tooltip === void 0 ? {} : { tooltip };
	if (typeof h === "object" && "location" in h) {
		const loc = h.location.replace(/^#/, "");
		const named = st.wb.definedNames?.find((d) => d.name.toLowerCase() === loc.toLowerCase());
		const { sheet, ref } = sheetRef(st, named ? named.ref : loc);
		let valid = true;
		try {
			decodeRange(ref);
		} catch {
			valid = false;
		}
		return {
			kind: "internal",
			sheet: valid ? sheet : null,
			ref,
			...tip
		};
	}
	const href = (typeof h === "string" ? h : h.target).trim();
	const scheme = /[\u0000-\u001f\u007f]/.test(href) ? void 0 : /^([a-z][a-z0-9+.-]*):/i.exec(href)?.[1];
	if (!scheme) return {
		kind: "external",
		href,
		allowed: false,
		reason: "malformed",
		...tip
	};
	if (!st.schemes.has(scheme.toLowerCase())) return {
		kind: "external",
		href,
		allowed: false,
		reason: "scheme",
		...tip
	};
	return {
		kind: "external",
		href,
		allowed: true,
		...tip
	};
}
function computeCell(st, r, c) {
	const m = mergeIndex(st, r, c);
	if (m && (m.r0 !== r || m.c0 !== c)) return null;
	const raw = st.sh.rows[r]?.[c];
	const cell = asCell(raw);
	const ownStyle = cell?.style ?? st.sh.rowProps?.[r]?.style ?? st.sh.colProps?.[c]?.style;
	const style = styleOf(st, ownStyle);
	const edges = edgesAt(st, r, c, style);
	const hasEdges = edges.top !== void 0 || edges.left !== void 0 || edges.right !== void 0 || edges.bottom !== void 0;
	if (!cell && !ownStyle && !m && !hasEdges) return null;
	const base = cell ?? {};
	const type = typeOf(base);
	const out = {
		text: "",
		value: base.value ?? null,
		type,
		style,
		edges,
		align: alignFor(type)
	};
	if (m) out.merge = {
		rows: m.r1 - m.r0 + 1,
		cols: m.c1 - m.c0 + 1
	};
	if (base.formula !== void 0) {
		out.formula = displayFormula(base.formula);
		if (base.arrayRef) out.arrayFormula = true;
	}
	const noValue = base.value === null || base.value === void 0;
	if (base.formula !== void 0 && noValue) out.noCachedValue = true;
	else if (!noValue) {
		if (st.format) {
			const f = st.format(base, {
				locale: st.locale,
				date1904: st.wb.date1904,
				indexedColors: st.wb.indexedColors
			});
			out.text = f.text;
			if (f.align) out.align = f.align;
			const color = argbToHex(f.color);
			if (color) out.color = color;
			if (f.fill) out.fill = f.fill;
		} else out.text = cellText(base);
		const v = base.value;
		if (v && typeof v === "object" && "richText" in v) out.runs = v.richText.map((run) => ({
			text: run.text,
			font: run.font ? buildFont(st, {
				...ownStyle?.font,
				...run.font
			}) : style.font
		}));
	}
	const link = hyperlink(st, base.hyperlink);
	if (link) out.hyperlink = link;
	return out;
}
/** What to draw at (row, col), or null when there is nothing (§5.8.2). Covered merge cells are null. */
function renderCell(s, row, col) {
	const st = state(s);
	if (!(row >= 0 && row < st.rows && col >= 0 && col < st.cols)) return null;
	const k = key(row, col);
	if (st.cells.has(k)) return st.cells.get(k);
	const out = computeCell(st, row, col);
	if (st.cells.size >= CELL_CACHE) st.cells.clear();
	st.cells.set(k, out);
	return out;
}
function anchorOf(st, r, c) {
	const m = mergeIndex(st, r, c);
	return m ? {
		row: m.r0,
		col: m.c0
	} : {
		row: r,
		col: c
	};
}
function isEmpty(st, r, c) {
	const m = mergeIndex(st, r, c);
	const cell = asCell(m ? st.sh.rows[m.r0]?.[m.c0] : st.sh.rows[r]?.[c]);
	return !cell || (cell.value === null || cell.value === void 0) && cell.formula === void 0;
}
/** The next visible index from `i` in the direction, skipping the merge `i` sits in; -1 at the edge. */
function nextIndex(st, from, dir) {
	const m = mergeIndex(st, from.row, from.col);
	const vertical = dir === "up" || dir === "down";
	const offsets = vertical ? st.rowTops : st.colLefts;
	const n = vertical ? st.rows : st.cols;
	if (dir === "down") return nextVisible(offsets, n, m ? m.r1 : from.row);
	if (dir === "up") return prevVisible(offsets, m ? m.r0 : from.row);
	if (dir === "right") return nextVisible(offsets, n, m ? m.c1 : from.col);
	return prevVisible(offsets, m ? m.c0 : from.col);
}
var moveTo = (from, dir, i) => dir === "up" || dir === "down" ? {
	row: i,
	col: from.col
} : {
	row: from.row,
	col: i
};
/** Arrow keys: the next visible cell, merge-aware; stays put at the edge. */
function step(s, from, dir) {
	const st = state(s);
	const start = {
		row: clampTo(from.row, st.rows - 1),
		col: clampTo(from.col, st.cols - 1)
	};
	const i = nextIndex(st, start, dir);
	if (i < 0) return anchorOf(st, start.row, start.col);
	const to = moveTo(start, dir, i);
	return anchorOf(st, to.row, to.col);
}
/** Ctrl+arrow: Excel's data-region edge (§5.8.3). */
function edge(s, from, dir) {
	const st = state(s);
	let cur = {
		row: clampTo(from.row, st.rows - 1),
		col: clampTo(from.col, st.cols - 1)
	};
	let i = nextIndex(st, cur, dir);
	if (i < 0) return anchorOf(st, cur.row, cur.col);
	let next = moveTo(cur, dir, i);
	if (!isEmpty(st, cur.row, cur.col) && !isEmpty(st, next.row, next.col)) {
		while (true) {
			cur = next;
			i = nextIndex(st, cur, dir);
			if (i < 0) break;
			next = moveTo(cur, dir, i);
			if (isEmpty(st, next.row, next.col)) break;
		}
		return anchorOf(st, cur.row, cur.col);
	}
	while (isEmpty(st, next.row, next.col)) {
		i = nextIndex(st, next, dir);
		if (i < 0) break;
		next = moveTo(next, dir, i);
	}
	return anchorOf(st, next.row, next.col);
}
/** Ctrl+End: the last row and column of the used range. */
function lastUsedCell(s) {
	const st = state(s);
	return {
		row: Math.max(0, st.usedRows - 1),
		col: Math.max(0, st.usedCols - 1)
	};
}
function clampRange(st, range) {
	const r0 = clampTo(Math.min(range.start.row, range.end.row), st.rows - 1);
	const r1 = clampTo(Math.max(range.start.row, range.end.row), st.rows - 1);
	const c0 = clampTo(Math.min(range.start.col, range.end.col), st.cols - 1);
	const c1 = clampTo(Math.max(range.start.col, range.end.col), st.cols - 1);
	return {
		start: {
			row: r0,
			col: c0
		},
		end: {
			row: r1,
			col: c1
		}
	};
}
var tsvField = (t) => /[\t\r\n"]/.test(t) ? `"${t.replace(/"/g, "\"\"")}"` : t;
/** text/plain for the clipboard: TAB between cells, CRLF between rows (§5.8.4). */
function rangeAsTsv(s, range, options) {
	const { start, end } = clampRange(state(s), range);
	const raw = options?.values === "raw";
	const lines = [];
	for (let r = start.row; r <= end.row; r++) {
		const fields = [];
		for (let c = start.col; c <= end.col; c++) {
			const cell = renderCell(s, r, c);
			const text = !cell ? "" : raw ? cell.value === null ? "" : cellText({ value: cell.value }) : cell.text;
			fields.push(tsvField(text));
		}
		lines.push(fields.join("	"));
	}
	return lines.join("\r\n");
}
var esc = (t) => t.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#39;");
var cssFamily = (f) => `"${f.replace(/["\\]/g, "")}"`;
var borderCss = (b) => `${b.style === "thick" ? 3 : b.style === "medium" || b.style.startsWith("medium") ? 2 : 1}px ${b.style === "double" ? "double" : b.style === "dotted" || b.style === "hair" ? "dotted" : /dash/i.test(b.style) ? "dashed" : "solid"} ${b.color}`;
/** text/html for the clipboard: an escaped <table> with inline styles (§5.8.4). */
function rangeAsHtml(s, range) {
	const st = state(s);
	const { start, end } = clampRange(st, range);
	let html = "<table>";
	for (let r = start.row; r <= end.row; r++) {
		html += "<tr>";
		for (let c = start.col; c <= end.col; c++) {
			const m = mergeIndex(st, r, c);
			const covered = m && (m.r0 !== r || m.c0 !== c);
			if (covered && m.r0 >= start.row && m.c0 >= start.col) continue;
			const cell = covered ? null : renderCell(s, r, c);
			if (!cell) {
				html += "<td></td>";
				continue;
			}
			const f = cell.style.font;
			const css = [
				`font-family:${cssFamily(f.family)}`,
				`font-size:${f.sizePt}pt`,
				`color:${cell.color ?? f.color}`
			];
			if (f.bold) css.push("font-weight:bold");
			if (f.italic) css.push("font-style:italic");
			if (f.underline !== "none" || f.strike) css.push(`text-decoration:${[f.underline !== "none" ? "underline" : "", f.strike ? "line-through" : ""].filter(Boolean).join(" ")}`);
			if (cell.style.background.kind === "solid") css.push(`background-color:${cell.style.background.color}`);
			const h = cell.style.align.horizontal;
			css.push(`text-align:${h === "general" ? cell.align : h === "centerContinuous" ? "center" : h === "distributed" ? "justify" : h === "fill" ? "left" : h}`);
			css.push(`white-space:${cell.style.align.wrap ? "pre-wrap" : "pre"}`);
			for (const [sideName, b] of Object.entries(cell.style.border)) if (b && !sideName.startsWith("diagonal")) css.push(`border-${sideName}:${borderCss(b)}`);
			let span = "";
			if (m) {
				const rows = Math.min(m.r1, end.row) - r + 1;
				const cols = Math.min(m.c1, end.col) - c + 1;
				if (rows > 1) span += ` rowspan="${rows}"`;
				if (cols > 1) span += ` colspan="${cols}"`;
			}
			html += `<td${span} style="${esc(css.join(";"))}">${esc(cell.text)}</td>`;
		}
		html += "</tr>";
	}
	return `${html}</table>`;
}
/** A status-bar summary of the cached values in a range (§5.8.4). */
function rangeStats(s, range, limit = 1e6) {
	const st = state(s);
	const { start, end } = clampRange(st, range);
	let count = 0;
	let numericCount = 0;
	let sum = 0;
	let scanned = 0;
	let truncated = false;
	outer: for (let r = start.row; r <= end.row; r++) {
		const row = st.sh.rows[r];
		for (let c = start.col; c <= end.col; c++) {
			if (++scanned > limit) {
				truncated = true;
				break outer;
			}
			const v = asCell(row?.[c])?.value;
			if (v === null || v === void 0) continue;
			const m = mergeIndex(st, r, c);
			if (m && (m.r0 !== r || m.c0 !== c)) continue;
			count++;
			let n;
			if (typeof v === "number") n = v;
			else if (v instanceof Date) try {
				n = dateToSerial(v, { date1904: st.wb.date1904 });
			} catch {
				n = void 0;
			}
			if (n !== void 0 && Number.isFinite(n)) {
				numericCount++;
				sum += n;
			}
		}
	}
	return {
		count,
		numericCount,
		sum,
		average: numericCount ? sum / numericCount : null,
		truncated
	};
}
//#endregion
export { colAt, colLeft, colWidth, createRenderSheet, edge, hasStoredRowHeight, isColHidden, isRowHidden, lastUsedCell, mergeAt, rangeAsHtml, rangeAsTsv, rangeStats, renderCell, rowAt, rowHeight, rowTop, setRowHeights, sheetExtent, sheetSettings, step };
