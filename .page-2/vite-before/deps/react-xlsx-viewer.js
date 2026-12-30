"use client";
import { s as __toESM } from "./rolldown-runtime-DjZvzdoc.js";
import { t as require_react } from "./react-CiS6_YJy.js";
import { t as require_jsx_runtime } from "./jsx-runtime-BnkEdZxu.js";
import { a as ExcelError, c as ValidationError, i as EnvironmentError, l as isExcelError, o as FormatError, r as CsvError, s as LimitError } from "./dates-CIL1z9EY-DL89Gle2.js";
import { i as decodeCell, o as decodeRange } from "./colors-B8Nf_xTx-DHEn1kXs.js";
import { n as isDateFormat } from "./numfmt-Ci_oW11p-Cp7PJUH3.js";
import { formatCell, formatValue } from "./javascript-excel_format.js";
import { colAt, colLeft, colWidth, createRenderSheet, edge, hasStoredRowHeight, isColHidden, isRowHidden, lastUsedCell, mergeAt, rangeAsHtml, rangeAsTsv, rangeStats, renderCell, rowAt, rowHeight, rowTop, setRowHeights, sheetExtent, sheetSettings, step } from "./javascript-excel_render.js";
//#region node_modules/javascript-excel/dist/worker.js
var import_react = /* @__PURE__ */ __toESM(require_react(), 1);
var import_jsx_runtime = require_jsx_runtime();
/** Marks the library's messages, so an app can use the same worker for its own messages too. */
var TAG = "javascript-excel/worker@1";
function isTagged(v) {
	return typeof v === "object" && v !== null && v.tag === TAG && typeof v.id === "number";
}
function abortError(message) {
	const err = new Error(message);
	err.name = "AbortError";
	return err;
}
var EXCEL_CLASSES = {
	ValidationError,
	FormatError,
	LimitError,
	CsvError,
	EnvironmentError,
	ExcelError
};
function deserializeError(e) {
	if (e.excel) return new (Object.prototype.hasOwnProperty.call(EXCEL_CLASSES, e.name) ? EXCEL_CLASSES[e.name] : ExcelError)(e.code, e.message, e.details === void 0 ? void 0 : { details: e.details });
	const Std = {
		TypeError,
		RangeError,
		SyntaxError,
		ReferenceError
	};
	const err = new (Object.prototype.hasOwnProperty.call(Std, e.name) ? Std[e.name] : Error)(e.message);
	if (err.name !== e.name) err.name = e.name;
	return err;
}
/** Wraps a worker that runs `exposeWorker()`. */
function createWorkerClient(worker) {
	let nextId = 1;
	const pending = /* @__PURE__ */ new Map();
	worker.addEventListener("message", (event) => {
		const msg = event.data;
		if (!isTagged(msg)) return;
		const res = msg;
		const p = pending.get(res.id);
		if (!p) return;
		if (res.progress) p.onProgress?.(res.progress);
		if (res.warning) p.onWarning?.(res.warning);
		if (!res.done) return;
		pending.delete(res.id);
		p.cleanup();
		if (res.error) p.reject(deserializeError(res.error));
		else p.resolve(res.result);
	});
	worker.addEventListener("error", (event) => {
		const reason = new EnvironmentError("ENVIRONMENT_UNSUPPORTED", "The worker failed (see the worker's console for details).", { details: {
			api: "Worker",
			event: String(event.message ?? "")
		} });
		for (const [id, p] of pending) {
			pending.delete(id);
			p.cleanup();
			p.reject(reason);
		}
	});
	function call(op, input, options) {
		const o = { ...options ?? {} };
		const signal = o["signal"];
		const onProgress = o["onProgress"];
		const onWarning = o["onWarning"];
		const transfer = o["transfer"] === true;
		delete o["signal"];
		delete o["onProgress"];
		delete o["onWarning"];
		delete o["transfer"];
		for (const [k, v] of Object.entries(o)) if (typeof v === "function") return Promise.reject(/* @__PURE__ */ new TypeError(`options.${k} is a function, which cannot be sent to a worker`));
		if (signal?.aborted) return Promise.reject(signal.reason ?? abortError("The operation was aborted."));
		const id = nextId++;
		return new Promise((resolve, reject) => {
			const onAbort = () => {
				if (!pending.has(id)) return;
				pending.delete(id);
				worker.postMessage({
					tag: TAG,
					id,
					cancel: true
				});
				reject(signal?.reason ?? abortError("The operation was aborted."));
			};
			signal?.addEventListener?.("abort", onAbort, { once: true });
			pending.set(id, {
				resolve,
				reject,
				onProgress,
				onWarning,
				cleanup: () => signal?.removeEventListener?.("abort", onAbort)
			});
			const req = {
				tag: TAG,
				id,
				op,
				input,
				options: o,
				progress: onProgress !== void 0,
				warnings: onWarning !== void 0
			};
			const list = [];
			if (transfer) {
				if (input instanceof ArrayBuffer) list.push(input);
				else if (input instanceof Uint8Array) list.push(input.buffer);
			}
			try {
				worker.postMessage(req, list);
			} catch (err) {
				pending.delete(id);
				signal?.removeEventListener?.("abort", onAbort);
				reject(err);
			}
		});
	}
	return {
		write: (wb, options) => call("write", wb, options),
		read: (input, options) => call("read", input, options),
		toCsv: (source, options) => call("toCsv", source, options),
		parseCsv: (input, options) => call("parseCsv", input, options),
		importDataset: (input, options) => call("importDataset", input, options),
		terminate: () => {
			worker.terminate();
			for (const [id, p] of pending) {
				pending.delete(id);
				p.cleanup();
				p.reject(abortError("The worker was terminated."));
			}
		}
	};
}
//#endregion
//#region node_modules/react-xlsx-viewer/dist/index.js
var DEFAULT_FONT_MAP = Object.freeze({
	calibri: "Calibri, Carlito, \"Segoe UI\", system-ui, sans-serif",
	"calibri light": "\"Calibri Light\", Carlito, \"Segoe UI\", system-ui, sans-serif",
	cambria: "Cambria, Caladea, Georgia, serif",
	arial: "Arial, \"Liberation Sans\", Arimo, Helvetica, sans-serif",
	"times new roman": "\"Times New Roman\", \"Liberation Serif\", Tinos, Times, serif",
	"courier new": "\"Courier New\", \"Liberation Mono\", Cousine, monospace",
	aptos: "Aptos, system-ui, sans-serif"
});
/**
* Number metrics of common file fonts, regular and bold (italic matches regular), read from the
* fonts' hmtx tables: Calibri from Carlito (metric-compatible), Arial, Times New Roman and Courier
* New from the fonts themselves (Arimo, Tinos and Cousine have the same digit widths). They let the
* viewer decide `####` with the file font's metrics when a fallback font is drawn (issue #16).
*/
var NUMBER_METRICS = {
	calibri: {
		regular: {
			digit: 1038,
			",": 511,
			".": 517,
			"-": 627,
			" ": 463
		},
		bold: {
			digit: 1038,
			",": 528,
			".": 547,
			"-": 627,
			" ": 463
		}
	},
	arial: {
		regular: {
			digit: 1139,
			",": 569,
			".": 569,
			"-": 682,
			" ": 569
		},
		bold: {
			digit: 1139,
			",": 569,
			".": 569,
			"-": 682,
			" ": 569
		}
	},
	"times new roman": {
		regular: {
			digit: 1024,
			",": 512,
			".": 512,
			"-": 682,
			" ": 512
		},
		bold: {
			digit: 1024,
			",": 512,
			".": 512,
			"-": 682,
			" ": 512
		}
	},
	"courier new": {
		regular: {
			digit: 1229,
			",": 1229,
			".": 1229,
			"-": 1229,
			" ": 1229
		},
		bold: {
			digit: 1229,
			",": 1229,
			".": 1229,
			"-": 1229,
			" ": 1229
		}
	}
};
/** The number metrics of a file font, when they are known. */
function numberMetrics(family, bold) {
	const m = NUMBER_METRICS[family.toLowerCase()];
	return m && (bold ? m.bold : m.regular);
}
var quote = (name) => `"${name.replace(/["\\]/g, "")}"`;
/** The CSS font-family for a file font name, from `custom` first, then the default map, then the name itself. */
function fontStack(family, custom) {
	const key = family.toLowerCase();
	const fromCustom = custom && Object.keys(custom).find((k) => k.toLowerCase() === key);
	if (fromCustom) return custom[fromCustom];
	return DEFAULT_FONT_MAP[key] ?? `${quote(family)}, system-ui, sans-serif`;
}
var cache = /* @__PURE__ */ new Map();
var ctx;
function context() {
	if (ctx === void 0) ctx = typeof OffscreenCanvas === "undefined" ? null : new OffscreenCanvas(1, 1).getContext("2d");
	return ctx;
}
/** Width in CSS px of `text` in the CSS `font` shorthand, or null when it can't be measured. */
function textWidth(text, font) {
	const c = context();
	if (!c) return null;
	const key = `${font}\u0000${text}`;
	let w = cache.get(key);
	if (w === void 0) {
		c.font = font;
		w = c.measureText(text).width;
		if (cache.size > 5e3) cache.clear();
		cache.set(key, w);
	}
	return w;
}
/**
* The width `text` would have in the file's font (issue #16), from its number metrics, when the font
* actually drawn (`font`, a CSS shorthand at `sizePx`) differs from them, as when Calibri and Carlito
* aren't installed. Digits and separators take the file font's widths; other characters (letters of
* a date, currency signs) are measured in the drawn font and scaled by the digit-width ratio.
* Null when the metrics aren't known, nothing can be measured, or the drawn digits match the file
* font's within 1 % (the file font or a metric-compatible one is installed): then measure as drawn.
*/
function fileFontWidth(text, metrics, sizePx, font) {
	if (!metrics) return null;
	const drawn = textWidth("0", font);
	if (!drawn) return null;
	const em = sizePx / 2048;
	const ratio = metrics.digit * em / drawn;
	if (Math.abs(ratio - 1) <= .01) return null;
	let w = 0;
	for (const ch of text) {
		const units = ch >= "0" && ch <= "9" ? metrics.digit : ch === "," || ch === "." || ch === "-" || ch === " " ? metrics[ch] : void 0;
		w += units !== void 0 ? units * em : (textWidth(ch, font) ?? drawn) * ratio;
	}
	return w;
}
var rangeOf = (a, b) => ({
	start: {
		row: Math.min(a.row, b.row),
		col: Math.min(a.col, b.col)
	},
	end: {
		row: Math.max(a.row, b.row),
		col: Math.max(a.col, b.col)
	}
});
var single = (c) => ({
	ranges: [rangeOf(c, c)],
	active: c
});
var contains = (r, row, col) => row >= r.start.row && row <= r.end.row && col >= r.start.col && col <= r.end.col;
var cellCount = (r) => (r.end.row - r.start.row + 1) * (r.end.col - r.start.col + 1);
/** The last range, extended from the active cell to `to` (Shift + movement or Shift + click). */
function extendTo(s, to) {
	return {
		ranges: [...s.ranges.slice(0, -1), rangeOf(s.active, to)],
		active: s.active
	};
}
/** The far corner of the last range, the end a Shift + movement moves. */
function focusOf(s) {
	const r = s.ranges[s.ranges.length - 1];
	return {
		row: r.start.row === s.active.row ? r.end.row : r.start.row,
		col: r.start.col === s.active.col ? r.end.col : r.start.col
	};
}
function equalSelection(a, b) {
	if (a.active.row !== b.active.row || a.active.col !== b.active.col || a.ranges.length !== b.ranges.length) return false;
	return a.ranges.every((r, i) => {
		const o = b.ranges[i];
		return r.start.row === o.start.row && r.start.col === o.start.col && r.end.row === o.end.row && r.end.col === o.end.col;
	});
}
/** 'A', 'B', … 'AA' for a zero-based column. */
function colName(col) {
	let n = col + 1;
	let s = "";
	while (n > 0) {
		const m = (n - 1) % 26;
		s = String.fromCharCode(65 + m) + s;
		n = Math.floor((n - 1) / 26);
	}
	return s;
}
var address = (c) => `${colName(c.col)}${c.row + 1}`;
var useIsoLayoutEffect = typeof window === "undefined" ? import_react.useEffect : import_react.useLayoutEffect;
/** Rows and columns rendered beyond the viewport on each side. Set from the Performance harness (docs/api.md §9). */
var OVERSCAN = {
	rows: 6,
	cols: 3
};
var HEADER_H = 20;
var BORDER_CSS = {
	hair: "1px dotted",
	dotted: "1px dotted",
	dashDotDot: "1px dashed",
	dashDot: "1px dashed",
	dashed: "1px dashed",
	thin: "1px solid",
	mediumDashDotDot: "2px dashed",
	slantDashDot: "2px dashed",
	mediumDashDot: "2px dashed",
	mediumDashed: "2px dashed",
	medium: "2px solid",
	double: "3px double",
	thick: "3px solid"
};
var borderCss = (b) => b ? `${BORDER_CSS[b.style] ?? "1px solid"} ${b.color}` : void 0;
/** SVG stroke for a diagonal border: width and dash pattern from the border style. */
function strokeOf(b) {
	const css = BORDER_CSS[b.style] ?? "1px solid";
	const width = Number.parseInt(css, 10) || 1;
	const dash = css.includes("dotted") ? "1 2" : css.includes("dashed") ? "4 2" : void 0;
	return dash ? {
		stroke: b.color,
		strokeWidth: width,
		strokeDasharray: dash
	} : {
		stroke: b.color,
		strokeWidth: width
	};
}
function backgroundCss(cell) {
	const bg = cell.style.background;
	if (bg.kind === "solid") return { backgroundColor: bg.color };
	if (bg.kind === "pattern") return patternCss(bg.pattern, bg.fg, bg.bg);
	if (bg.kind === "gradient") {
		const stops = bg.stops.map((s) => `${s.color} ${Math.round(s.position * 100)}%`).join(", ");
		return { backgroundImage: bg.gradient === "path" ? `radial-gradient(${stops})` : `linear-gradient(${bg.degree + 90}deg, ${stops})` };
	}
	return {};
}
/**
* The 18 pattern fills as CSS gradients: stripes, grids, trellises and dot densities that look like
* Excel's patterns at 100 % (approximations; no url(), so no img-src is needed under a strict CSP).
*/
function patternCss(pattern, fg, bg) {
	const stripes = (deg, w) => {
		const diagonal = deg % 90 !== 0;
		const period = diagonal ? 2.83 : 4;
		const width = diagonal ? w * .71 : w;
		return `repeating-linear-gradient(${deg}deg, ${fg} 0 ${width}px, transparent ${width}px ${period}px)`;
	};
	const dots = (pct, size) => ({
		backgroundImage: `radial-gradient(${fg} ${pct}%, transparent ${pct + 1}%)`,
		backgroundSize: `${size}px ${size}px`
	});
	switch (pattern) {
		case "darkHorizontal": return {
			backgroundColor: bg,
			backgroundImage: stripes(0, 2)
		};
		case "lightHorizontal": return {
			backgroundColor: bg,
			backgroundImage: stripes(0, 1)
		};
		case "darkVertical": return {
			backgroundColor: bg,
			backgroundImage: stripes(90, 2)
		};
		case "lightVertical": return {
			backgroundColor: bg,
			backgroundImage: stripes(90, 1)
		};
		case "darkDown": return {
			backgroundColor: bg,
			backgroundImage: stripes(45, 2)
		};
		case "lightDown": return {
			backgroundColor: bg,
			backgroundImage: stripes(45, 1)
		};
		case "darkUp": return {
			backgroundColor: bg,
			backgroundImage: stripes(-45, 2)
		};
		case "lightUp": return {
			backgroundColor: bg,
			backgroundImage: stripes(-45, 1)
		};
		case "darkGrid": return {
			backgroundColor: bg,
			backgroundImage: `${stripes(0, 2)}, ${stripes(90, 2)}`
		};
		case "lightGrid": return {
			backgroundColor: bg,
			backgroundImage: `${stripes(0, 1)}, ${stripes(90, 1)}`
		};
		case "darkTrellis": return {
			backgroundColor: bg,
			backgroundImage: `${stripes(45, 2)}, ${stripes(-45, 2)}`
		};
		case "lightTrellis": return {
			backgroundColor: bg,
			backgroundImage: `${stripes(45, 1)}, ${stripes(-45, 1)}`
		};
		case "darkGray": return {
			backgroundColor: fg,
			...dots(30, 3),
			backgroundImage: `radial-gradient(${bg} 30%, transparent 31%)`
		};
		case "mediumGray": return {
			backgroundColor: bg,
			...dots(45, 3)
		};
		case "lightGray": return {
			backgroundColor: bg,
			...dots(30, 3)
		};
		case "gray125": return {
			backgroundColor: bg,
			...dots(25, 4)
		};
		case "gray0625": return {
			backgroundColor: bg,
			...dots(20, 6)
		};
		default: return { backgroundColor: bg };
	}
}
/** A link cell's hover text: the file's tooltip, else where it goes (Excel shows the address on hover). */
function linkTitle(cell) {
	const h = cell?.hyperlink;
	if (!h) return void 0;
	if (h.tooltip) return h.tooltip;
	return h.kind === "external" ? h.href : h.ref;
}
var H_ALIGN = {
	left: "flex-start",
	center: "center",
	right: "flex-end"
};
var V_ALIGN = {
	top: "flex-start",
	center: "center",
	bottom: "flex-end",
	justify: "stretch",
	distributed: "stretch"
};
var CellView = (0, import_react.memo)(function CellView(p) {
	const { cell, zoom: z } = p;
	const style = {
		width: p.width,
		minWidth: p.width,
		height: p.height
	};
	if (p.sticky !== null) Object.assign(style, {
		position: "sticky",
		insetInlineStart: p.sticky,
		zIndex: 2
	});
	const shadows = [];
	if (p.outline) {
		const w = 2;
		if (p.outline.includes("t")) shadows.push(`inset 0 ${w}px 0 var(--xv-selection-line)`);
		if (p.outline.includes("b")) shadows.push(`inset 0 -${w}px 0 var(--xv-selection-line)`);
		if (p.outline.includes("l")) shadows.push(`inset ${w}px 0 0 var(--xv-selection-line)`);
		if (p.outline.includes("r")) shadows.push(`inset -${w}px 0 0 var(--xv-selection-line)`);
	}
	let content = null;
	let textStyle;
	/** Font scale for shrink-to-fit, 1 when the text fits. */
	let shrink = 1;
	if (cell) {
		Object.assign(style, backgroundCss(cell));
		const f = cell.style.font;
		const a = cell.style.align;
		const general = cell.align === "left" && a.direction === "rtl" ? "right" : cell.align;
		const horizontal = a.horizontal === "general" ? general : a.horizontal === "centerContinuous" ? "center" : a.horizontal === "distributed" || a.horizontal === "justify" || a.horizontal === "fill" ? "left" : a.horizontal;
		style.justifyContent = H_ALIGN[horizontal] ?? "flex-start";
		style.alignItems = V_ALIGN[a.vertical] ?? "flex-end";
		const fontSizePx = f.sizePt * 96 / 72 * z;
		const family = fontStack(f.family, p.fonts);
		textStyle = {
			fontFamily: family,
			fontSize: fontSizePx,
			fontWeight: f.bold ? 700 : 400,
			fontStyle: f.italic ? "italic" : "normal",
			color: cell.color ?? f.color,
			textDecorationLine: [f.underline !== "none" ? "underline" : "", f.strike ? "line-through" : ""].filter(Boolean).join(" ") || "none",
			textDecorationStyle: f.underline === "double" || f.underline === "doubleAccounting" ? "double" : "solid",
			whiteSpace: a.wrap ? "pre-wrap" : "pre",
			paddingInlineStart: a.indent ? a.indent * 9 * z : void 0,
			textAlign: a.horizontal === "justify" || a.horizontal === "distributed" ? "justify" : a.horizontal === "general" && horizontal === "left" && p.rtl ? "right" : horizontal
		};
		if (f.vertAlign !== "baseline") Object.assign(textStyle, {
			fontSize: fontSizePx * .75,
			position: "relative",
			top: f.vertAlign === "superscript" ? "-0.35em" : "0.25em"
		});
		if (a.rotation === "vertical") Object.assign(textStyle, {
			writingMode: "vertical-rl",
			textOrientation: "upright"
		});
		else if (a.rotation) {
			textStyle.transform = `rotate(${-a.rotation}deg)`;
			if (!a.wrap) Object.assign(textStyle, {
				maxWidth: "none",
				flexShrink: 0
			});
			style.justifyContent = "center";
			style.alignItems = "center";
		}
		if (p.spill > 0) Object.assign(textStyle, {
			width: p.width + p.spill - 6 * z,
			flexShrink: 0,
			overflow: "hidden"
		});
		let text = cell.text;
		const font = `${f.italic ? "italic " : ""}${f.bold ? "700 " : ""}${fontSizePx}px ${family}`;
		if (a.shrink && !a.wrap && !a.rotation && text) {
			const avail = p.width - 6 * z - (a.indent ? a.indent * 9 * z : 0);
			const at = (k) => textWidth(text, `${f.italic ? "italic " : ""}${f.bold ? "700 " : ""}${fontSizePx * k}px ${family}`);
			let w = at(1);
			for (let i = 0; i < 4 && w !== null && w > avail && avail > 0; i++) {
				shrink = Math.floor(shrink * (avail / w) * 100) / 100;
				w = at(shrink);
			}
		}
		if (shrink < 1) textStyle.fontSize = textStyle.fontSize * shrink;
		if ((cell.type === "number" || cell.type === "date") && !a.wrap && !a.shrink && text) {
			const avail = p.width - 6 * z;
			const w = textWidth(text, font);
			if (w !== null) {
				if ((fileFontWidth(text, numberMetrics(f.family, f.bold), fontSizePx, font) ?? w) > avail) {
					const hash = textWidth("#", font) ?? 1;
					text = "#".repeat(Math.max(1, Math.floor(avail / hash)));
				} else if (w > avail && avail > 0) {
					const at = (k) => textWidth(text, `${f.italic ? "italic " : ""}${f.bold ? "700 " : ""}${fontSizePx * k}px ${family}`);
					let k = 1;
					let kw = w;
					for (let i = 0; i < 4 && kw !== null && kw > avail; i++) {
						k = Math.floor(k * (avail / kw) * 100) / 100;
						kw = at(k);
					}
					shrink = k;
					textStyle.fontSize = textStyle.fontSize * k;
				}
			}
		}
		if (a.horizontal === "fill" && !a.wrap && text && !cell.runs) {
			const one = textWidth(text, font);
			if (one) text = text.repeat(Math.max(1, Math.floor((p.width - 6 * z) / one)));
		}
		if (cell.fill && !a.wrap) {
			const free = p.width - 6 * z - (textWidth(text, font) ?? p.width);
			const one = textWidth(cell.fill.char, font);
			if (one && free > one) text = text.slice(0, cell.fill.at) + cell.fill.char.repeat(Math.floor(free / one)) + text.slice(cell.fill.at);
		}
		content = cell.runs ? cell.runs.map((run, i) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
			style: {
				fontWeight: run.font.bold ? 700 : 400,
				fontStyle: run.font.italic ? "italic" : "normal",
				color: run.font.color,
				fontSize: run.font.sizePt * 96 / 72 * z * shrink,
				fontFamily: fontStack(run.font.family, p.fonts),
				textDecorationLine: [run.font.underline !== "none" ? "underline" : "", run.font.strike ? "line-through" : ""].filter(Boolean).join(" ") || "none",
				...run.font.vertAlign !== "baseline" ? {
					verticalAlign: run.font.vertAlign === "superscript" ? "super" : "sub",
					fontSize: run.font.sizePt * 96 / 72 * z * .75 * shrink
				} : {}
			},
			children: run.text
		}, i)) : text;
		if (cell.merge || p.spill > 0) style.zIndex = Math.max(Number(style.zIndex ?? 0), 1);
	}
	const filled = cell !== null && cell.style.background.kind !== "none";
	if (p.gridLines && !filled) shadows.push("inset -1px -1px 0 var(--xv-gridline)");
	if (p.frozenEdge.includes("b")) shadows.push("inset 0 -2px 0 var(--xv-frozen-line)");
	if (p.frozenEdge.includes("r")) shadows.push(`inset ${p.rtl ? "" : "-"}2px 0 0 var(--xv-frozen-line)`);
	if (shadows.length) style.boxShadow = shadows.join(", ");
	const edges = cell?.edges;
	const hasEdges = edges && (edges.top || edges.left || edges.right || edges.bottom);
	const diagUp = cell?.style.border.diagonalUp;
	const diagDown = cell?.style.border.diagonalDown;
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
		role: "gridcell",
		id: p.id,
		"aria-colindex": p.col + 2,
		"aria-colspan": cell?.merge && cell.merge.cols > 1 ? cell.merge.cols : void 0,
		"aria-rowspan": cell?.merge && cell.merge.rows > 1 ? cell.merge.rows : void 0,
		"aria-selected": p.selected,
		"aria-readonly": "true",
		"aria-describedby": p.describedBy,
		tabIndex: p.active ? 0 : -1,
		"data-r": p.row,
		"data-c": p.col,
		className: `xv-cell${p.active ? " xv-active" : ""}${p.selected && !p.active ? " xv-selected" : ""}${p.spill > 0 ? " xv-spill" : ""}${cell?.noCachedValue ? " xv-nocache" : ""}${cell?.hyperlink ? " xv-link" : ""}`,
		title: linkTitle(cell),
		style,
		children: [
			hasEdges ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
				className: "xv-edges",
				"aria-hidden": "true",
				style: {
					borderTop: borderCss(edges.top),
					borderLeft: borderCss(edges.left),
					borderRight: borderCss(edges.right),
					borderBottom: borderCss(edges.bottom)
				}
			}) : null,
			diagUp || diagDown ? /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("svg", {
				className: "xv-diagonals",
				"aria-hidden": "true",
				focusable: "false",
				viewBox: "0 0 100 100",
				preserveAspectRatio: "none",
				children: [diagUp ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("line", {
					x1: "0",
					y1: "100",
					x2: "100",
					y2: "0",
					vectorEffect: "non-scaling-stroke",
					...strokeOf(diagUp)
				}) : null, diagDown ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("line", {
					x1: "0",
					y1: "0",
					x2: "100",
					y2: "100",
					vectorEffect: "non-scaling-stroke",
					...strokeOf(diagDown)
				}) : null]
			}) : null,
			content !== null ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
				className: "xv-text",
				dir: cell?.style.align.direction === "auto" ? "auto" : cell?.style.align.direction,
				style: textStyle,
				children: content
			}) : null,
			p.filters?.map((b, i) => {
				const size = Math.min(16 * z, b.y);
				return /* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
					type: "button",
					className: "xv-filter",
					disabled: true,
					tabIndex: -1,
					"aria-label": p.filterLabel,
					style: {
						insetInlineStart: b.x - size,
						top: b.y - size,
						width: size,
						height: size
					},
					children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("svg", {
						viewBox: "0 0 10 10",
						"aria-hidden": "true",
						focusable: "false",
						children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("path", {
							d: "M1.5 3h7L5 7.5z",
							fill: "currentColor"
						})
					})
				}, i);
			})
		]
	});
});
var RowView = (0, import_react.memo)(function RowView(p) {
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
		role: "row",
		"aria-rowindex": p.r + 2,
		className: "xv-row",
		style: {
			top: p.top,
			height: p.height,
			width: p.width
		},
		children: p.render(p.r)
	});
}, (a, b) => a.r === b.r && a.top === b.top && a.height === b.height && a.width === b.width && a.colsKey === b.colsKey && a.selKey === b.selKey && a.ctx === b.ctx);
function visibleRange(offsetsAt, from, to, frozen, count, overscan) {
	const a = Math.max(frozen, offsetsAt(from) - overscan);
	const b = Math.min(count - 1, offsetsAt(to) + overscan);
	return [a, Math.max(a, b)];
}
var Grid = (0, import_react.forwardRef)(function Grid(props, ref) {
	const { rs, settings, zoom, selection, onSelectionChange, labels, idBase } = props;
	const z = zoom / 100;
	const scroller = (0, import_react.useRef)(null);
	const gridEl = (0, import_react.useRef)(null);
	const [scroll, setScroll] = (0, import_react.useState)(props.initialScroll ?? {
		top: 0,
		left: 0
	});
	const [view, setView] = (0, import_react.useState)({
		width: 800,
		height: 400
	});
	const hadFocus = (0, import_react.useRef)(false);
	const dragging = (0, import_react.useRef)(false);
	const ext = sheetExtent(rs);
	const fr = Math.min(settings.freeze.rows, ext.rows);
	const fc = Math.min(settings.freeze.cols, ext.cols);
	const showHeaders = props.showHeaders;
	const headerW = showHeaders ? Math.max(32, String(ext.rows).length * 8 + 16) * z : 0;
	const headerH = showHeaders ? HEADER_H * z : 0;
	const totalW = headerW + colLeft(rs, ext.cols) * z;
	const totalH = headerH + rowTop(rs, ext.rows) * z;
	const frozenH = rowTop(rs, fr) * z;
	const frozenW = colLeft(rs, fc) * z;
	const rtl = settings.rightToLeft;
	useIsoLayoutEffect(() => {
		const el = scroller.current;
		if (!el) return void 0;
		const measure = () => setView((v) => v.width === el.clientWidth && v.height === el.clientHeight ? v : {
			width: el.clientWidth || v.width,
			height: el.clientHeight || v.height
		});
		measure();
		if (typeof ResizeObserver === "undefined") return void 0;
		const ro = new ResizeObserver(measure);
		ro.observe(el);
		return () => ro.disconnect();
	}, []);
	useIsoLayoutEffect(() => {
		const el = scroller.current;
		if (el && props.initialScroll) {
			el.scrollTop = props.initialScroll.top;
			el.scrollLeft = rtl ? -props.initialScroll.left : props.initialScroll.left;
		}
	}, [rs]);
	const onViewportChange = props.onViewportChange;
	(0, import_react.useEffect)(() => {
		onViewportChange?.(view);
	}, [view, onViewportChange]);
	const frame = (0, import_react.useRef)(0);
	const onScroll = (0, import_react.useCallback)(() => {
		if (frame.current) return;
		frame.current = requestAnimationFrame(() => {
			frame.current = 0;
			const el = scroller.current;
			if (!el) return;
			const pos = {
				top: el.scrollTop,
				left: Math.abs(el.scrollLeft)
			};
			setScroll((s) => s.top === pos.top && s.left === pos.left ? s : pos);
			props.onScrollChange?.(pos);
		});
	}, [props]);
	(0, import_react.useEffect)(() => () => cancelAnimationFrame(frame.current), []);
	const [geometry, setGeometry] = (0, import_react.useState)(0);
	const measured = (0, import_react.useMemo)(() => /* @__PURE__ */ new Set(), [rs]);
	const anchor = (0, import_react.useRef)(null);
	useIsoLayoutEffect(() => {
		const el = scroller.current;
		const grid = gridEl.current;
		if (!el || !grid) return;
		if (anchor.current) {
			const next = Math.round((rowTop(rs, anchor.current.row) + anchor.current.offset - rowTop(rs, fr)) * z);
			anchor.current = null;
			if (next !== el.scrollTop) {
				el.scrollTop = next;
				const pos = {
					top: el.scrollTop,
					left: Math.abs(el.scrollLeft)
				};
				setScroll((sc) => sc.top === pos.top && sc.left === pos.left ? sc : pos);
			}
		}
		const grow = /* @__PURE__ */ new Map();
		for (const cellEl of grid.querySelectorAll(".xv-cell")) {
			const key = `${cellEl.dataset["r"]}:${cellEl.dataset["c"]}`;
			if (measured.has(key)) continue;
			measured.add(key);
			const r = Number(cellEl.dataset["r"]);
			if (cellEl.hasAttribute("aria-rowspan") || cellEl.hasAttribute("aria-colspan") || hasStoredRowHeight(rs, r)) continue;
			const text = cellEl.querySelector(".xv-text");
			if (!text) continue;
			const h = Math.max(text.getBoundingClientRect().height, text.scrollHeight) / z;
			if (h > rowHeight(rs, r) + .5) grow.set(r, Math.max(grow.get(r) ?? 0, Math.ceil(h)));
		}
		if (grow.size === 0) return;
		const y = el.scrollTop / z + rowTop(rs, fr);
		const top = rowAt(rs, y);
		const offset = y - rowTop(rs, top);
		if (setRowHeights(rs, [...grow])) {
			if (el.scrollTop > 0) anchor.current = {
				row: top,
				offset
			};
			setGeometry((g) => g + 1);
		}
	});
	const win = (0, import_react.useMemo)(() => {
		const [r0, r1] = visibleRange((y) => rowAt(rs, y), (scroll.top + frozenH) / z, (scroll.top + view.height - headerH) / z, fr, ext.rows, OVERSCAN.rows);
		const [c0, c1] = visibleRange((x) => colAt(rs, x), (scroll.left + frozenW) / z, (scroll.left + view.width - headerW) / z, fc, ext.cols, OVERSCAN.cols);
		const rows = /* @__PURE__ */ new Set();
		for (let r = r0; r <= r1; r++) if (!isRowHidden(rs, r)) rows.add(r);
		const cols = /* @__PURE__ */ new Set();
		for (let c = c0; c <= c1; c++) if (!isColHidden(rs, c)) cols.add(c);
		if (selection.active.row >= fr) rows.add(selection.active.row);
		if (selection.active.col >= fc) cols.add(selection.active.col);
		for (const c of [...cols]) {
			const m = mergeAt(rs, r0, c);
			if (m && m.anchor.row < r0 && m.anchor.row >= fr) rows.add(m.anchor.row);
		}
		for (const r of [...rows]) {
			const m = mergeAt(rs, r, c0);
			if (m && m.anchor.col < c0 && m.anchor.col >= fc) cols.add(m.anchor.col);
		}
		return {
			rows: [...rows].sort((a, b) => a - b),
			cols: [...cols].sort((a, b) => a - b)
		};
	}, [
		rs,
		geometry,
		scroll,
		view,
		z,
		fr,
		fc,
		frozenH,
		frozenW,
		headerH,
		headerW,
		ext.rows,
		ext.cols,
		selection.active.row,
		selection.active.col
	]);
	const frozenCols = (0, import_react.useMemo)(() => Array.from({ length: fc }, (_, c) => c).filter((c) => !isColHidden(rs, c)), [rs, fc]);
	const frozenRows = (0, import_react.useMemo)(() => Array.from({ length: fr }, (_, r) => r).filter((r) => !isRowHidden(rs, r)), [rs, fr]);
	const outlineOf = (0, import_react.useCallback)((r, c, rows = 1, cols = 1) => {
		let s = "";
		for (const range of selection.ranges) {
			if (!(r <= range.end.row && r + rows - 1 >= range.start.row && c <= range.end.col && c + cols - 1 >= range.start.col)) continue;
			if (r <= range.start.row) s += "t";
			if (r + rows - 1 >= range.end.row) s += "b";
			if (c <= range.start.col) s += rtl ? "r" : "l";
			if (c + cols - 1 >= range.end.col) s += rtl ? "l" : "r";
		}
		return s;
	}, [selection.ranges, rtl]);
	const multi = selection.ranges.length > 1 || cellCount(selection.ranges[0]) > 1;
	const scrollToCell = (0, import_react.useCallback)((cell) => {
		const el = scroller.current;
		if (!el) return;
		const top = headerH + rowTop(rs, cell.row) * z;
		const bottom = top + rowHeight(rs, cell.row) * z;
		const left = headerW + colLeft(rs, cell.col) * z;
		const right = left + colWidth(rs, cell.col) * z;
		if (cell.row >= fr) {
			if (top - headerH - frozenH < el.scrollTop) el.scrollTop = top - headerH - frozenH;
			else if (bottom > el.scrollTop + el.clientHeight) el.scrollTop = bottom - el.clientHeight;
		}
		if (cell.col >= fc) {
			const sl = Math.abs(el.scrollLeft);
			let next = sl;
			if (left - headerW - frozenW < sl) next = left - headerW - frozenW;
			else if (right > sl + el.clientWidth) next = right - el.clientWidth;
			if (next !== sl) el.scrollLeft = rtl ? -next : next;
		}
	}, [
		rs,
		z,
		headerH,
		headerW,
		fr,
		fc,
		frozenH,
		frozenW,
		rtl
	]);
	const focusActive = (0, import_react.useCallback)(() => {
		document.getElementById(`${idBase}-${selection.active.row}-${selection.active.col}`)?.focus({ preventScroll: true });
	}, [
		idBase,
		selection.active.row,
		selection.active.col
	]);
	(0, import_react.useImperativeHandle)(ref, () => ({
		focusActive,
		scrollToCell,
		viewport: () => ({
			width: view.width - headerW,
			height: view.height - headerH
		})
	}), [
		focusActive,
		scrollToCell,
		view,
		headerW,
		headerH
	]);
	useIsoLayoutEffect(() => {
		if (hadFocus.current) focusActive();
	}, [
		selection.active.row,
		selection.active.col,
		focusActive
	]);
	const move = (0, import_react.useCallback)((to, extend) => {
		const next = extend ? extendTo(selection, to) : single(to);
		onSelectionChange(next);
		scrollToCell(extend ? to : next.active);
	}, [
		selection,
		onSelectionChange,
		scrollToCell
	]);
	const pageRows = (0, import_react.useCallback)((from, dir) => {
		const y = rowTop(rs, from) + dir * (view.height - headerH - frozenH) / z;
		return Math.max(fr, rowAt(rs, Math.max(0, y)));
	}, [
		rs,
		view.height,
		headerH,
		frozenH,
		z,
		fr
	]);
	const pageCols = (0, import_react.useCallback)((from, dir) => {
		const x = colLeft(rs, from) + dir * (view.width - headerW - frozenW) / z;
		return Math.max(fc, colAt(rs, Math.max(0, x)));
	}, [
		rs,
		view.width,
		headerW,
		frozenW,
		z,
		fc
	]);
	const onKeyDown = (0, import_react.useCallback)((e) => {
		const ctrl = e.ctrlKey || e.metaKey;
		const from = e.shiftKey ? focusOf(selection) : selection.active;
		const dir = (rtl ? {
			ArrowUp: "up",
			ArrowDown: "down",
			ArrowLeft: "right",
			ArrowRight: "left"
		} : {
			ArrowUp: "up",
			ArrowDown: "down",
			ArrowLeft: "left",
			ArrowRight: "right"
		})[e.key];
		let handled = true;
		if (dir) move(ctrl ? edge(rs, from, dir) : step(rs, from, dir), e.shiftKey);
		else if (e.key === "Home") move(ctrl ? {
			row: fr,
			col: fc
		} : {
			row: from.row,
			col: fc
		}, e.shiftKey);
		else if (e.key === "End" && ctrl) move(lastUsedCell(rs), e.shiftKey);
		else if (e.key === "PageDown" || e.key === "PageUp") {
			const d = e.key === "PageDown" ? 1 : -1;
			if (ctrl) props.onSheetStep(d);
			else if (e.altKey) move({
				row: from.row,
				col: pageCols(from.col, d)
			}, e.shiftKey);
			else move({
				row: pageRows(from.row, d),
				col: from.col
			}, e.shiftKey);
		} else if (ctrl && (e.key === "a" || e.key === "A")) {
			const used = rangeOf({
				row: 0,
				col: 0
			}, lastUsedCell(rs));
			const r = selection.ranges[0];
			const all = selection.ranges.length === 1 && r.start.row === 0 && r.start.col === 0 && r.end.row === used.end.row && r.end.col === used.end.col ? rangeOf({
				row: 0,
				col: 0
			}, {
				row: ext.rows - 1,
				col: ext.cols - 1
			}) : used;
			onSelectionChange({
				ranges: [all],
				active: selection.active
			});
		} else if (e.key === " " && (e.shiftKey || ctrl)) {
			const r = selection.ranges[selection.ranges.length - 1];
			const range = e.shiftKey && !ctrl ? {
				start: {
					row: r.start.row,
					col: 0
				},
				end: {
					row: r.end.row,
					col: ext.cols - 1
				}
			} : {
				start: {
					row: 0,
					col: r.start.col
				},
				end: {
					row: ext.rows - 1,
					col: r.end.col
				}
			};
			onSelectionChange({
				ranges: [range],
				active: selection.active
			});
		} else if (ctrl && (e.key === "c" || e.key === "C")) {
			props.onCopy(null);
			handled = false;
		} else if (ctrl && (e.key === "f" || e.key === "F")) {
			props.onFindKey();
			handled = false;
		} else if (e.key === "Enter" && e.altKey) props.onOpenLink();
		else if (e.key === "Escape") onSelectionChange(single(selection.active));
		else if (e.key === "?" || e.key === "/" && e.shiftKey) props.onShortcuts();
		else handled = false;
		if (handled) e.preventDefault();
	}, [
		selection,
		rs,
		rtl,
		fr,
		fc,
		ext.rows,
		ext.cols,
		move,
		pageRows,
		pageCols,
		onSelectionChange,
		props
	]);
	const cellFromEvent = (target) => {
		const el = target?.closest?.("[data-r]");
		if (!el) return null;
		return {
			row: Number(el.dataset["r"]),
			col: Number(el.dataset["c"])
		};
	};
	const onPointerDown = (0, import_react.useCallback)((e) => {
		if (e.button !== 0) return;
		const at = cellFromEvent(e.target);
		if (!at) return;
		const anchor = mergeAt(rs, at.row, at.col)?.anchor ?? at;
		if (e.shiftKey) onSelectionChange(extendTo(selection, anchor));
		else if (e.ctrlKey || e.metaKey) onSelectionChange({
			ranges: [...selection.ranges, rangeOf(anchor, anchor)],
			active: anchor
		});
		else onSelectionChange(single(anchor));
		hadFocus.current = true;
		dragging.current = true;
	}, [
		rs,
		selection,
		onSelectionChange
	]);
	const onPointerOver = (0, import_react.useCallback)((e) => {
		if (!dragging.current || e.buttons !== 1) return;
		const at = cellFromEvent(e.target);
		if (at) onSelectionChange(extendTo(selection, at));
	}, [selection, onSelectionChange]);
	(0, import_react.useEffect)(() => {
		const up = () => {
			dragging.current = false;
		};
		window.addEventListener("pointerup", up);
		return () => window.removeEventListener("pointerup", up);
	}, []);
	const selectHeader = (kind, index, extend) => {
		const range = kind === "all" ? rangeOf({
			row: 0,
			col: 0
		}, {
			row: ext.rows - 1,
			col: ext.cols - 1
		}) : kind === "row" ? rangeOf({
			row: extend ? selection.active.row : index,
			col: 0
		}, {
			row: index,
			col: ext.cols - 1
		}) : rangeOf({
			row: 0,
			col: extend ? selection.active.col : index
		}, {
			row: ext.rows - 1,
			col: index
		});
		const active = extend ? selection.active : kind === "col" ? {
			row: Math.max(fr, 0),
			col: index
		} : kind === "row" ? {
			row: index,
			col: Math.max(fc, 0)
		} : selection.active;
		onSelectionChange({
			ranges: [range],
			active
		});
		hadFocus.current = true;
	};
	const autoFilter = props.autoFilter;
	const filtersAt = (r, c, rows, cols) => {
		if (!autoFilter) return void 0;
		const hr = autoFilter.start.row;
		if (hr < r || hr >= r + rows || isRowHidden(rs, hr)) return void 0;
		const out = [];
		for (let cc = Math.max(c, autoFilter.start.col); cc <= Math.min(c + cols - 1, autoFilter.end.col); cc++) {
			if (isColHidden(rs, cc)) continue;
			out.push({
				x: (colLeft(rs, cc) + colWidth(rs, cc) - colLeft(rs, c)) * z,
				y: (rowTop(rs, hr) + rowHeight(rs, hr) - rowTop(rs, r)) * z
			});
		}
		return out.length ? out : void 0;
	};
	const renderRowCells = (r) => {
		const out = [];
		const h = rowHeight(rs, r) * z;
		const pushCells = (cols, sticky) => {
			let x = sticky ? 0 : colLeft(rs, fc);
			for (let i = 0; i < cols.length; i++) {
				const c = cols[i];
				const left = colLeft(rs, c);
				if (left > x) out.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
					className: "xv-spacer",
					"aria-hidden": "true",
					style: {
						width: (left - x) * z,
						minWidth: (left - x) * z
					}
				}, `s${c}`));
				const m = mergeAt(rs, r, c);
				if (m && (m.anchor.row !== r || m.anchor.col !== c)) {
					if (m.anchor.row !== r) out.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
						className: "xv-spacer",
						"aria-hidden": "true",
						style: {
							width: colWidth(rs, c) * z,
							minWidth: colWidth(rs, c) * z
						}
					}, `v${c}`));
					x = left + colWidth(rs, c);
					continue;
				}
				const cell = renderCell(rs, r, c);
				let w = colWidth(rs, c);
				let hh = h;
				if (cell?.merge) {
					w = colLeft(rs, c + cell.merge.cols) - left;
					hh = (rowTop(rs, r + cell.merge.rows) - rowTop(rs, r)) * z;
					while (i + 1 < cols.length && cols[i + 1] < c + cell.merge.cols) i++;
				}
				let spill = 0;
				if (cell && !cell.merge && !cell.style.align.wrap && !cell.style.align.shrink && (cell.type === "string" || cell.type === "richText") && cell.align === "left" && cell.style.align.direction !== "rtl" && (cell.style.align.horizontal === "general" || cell.style.align.horizontal === "left")) for (let j = i + 1; j < cols.length && cols[j] === cols[j - 1] + 1; j++) {
					const next = renderCell(rs, r, cols[j]);
					if (next && (next.text !== "" || next.merge)) break;
					if (mergeAt(rs, r, cols[j])) break;
					spill += colWidth(rs, cols[j]) * z;
				}
				const isActive = selection.active.row === r && selection.active.col === c;
				const span = cell?.merge;
				const filters = filtersAt(r, c, span?.rows ?? 1, span?.cols ?? 1);
				out.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)(CellView, {
					cell,
					row: r,
					col: c,
					width: w * z,
					height: hh,
					spill,
					zoom: z,
					active: isActive,
					selected: selection.ranges.some((rg) => contains(rg, r, c)),
					outline: multi || isActive ? outlineOf(r, c, span?.rows ?? 1, span?.cols ?? 1) : "",
					sticky: sticky ? headerW + left * z : null,
					gridLines: props.showGridLines,
					rtl,
					frozenEdge: `${r === fr - 1 ? "b" : ""}${c === fc - 1 ? "r" : ""}`,
					fonts: props.fonts,
					id: `${idBase}-${r}-${c}`,
					describedBy: isActive && props.activeDescription ? `${idBase}-desc` : void 0,
					filters,
					filterLabel: labels.filterButton
				}, c));
				x = left + w;
			}
		};
		if (showHeaders) {
			const hiddenBefore = r > 0 && isRowHidden(rs, r - 1);
			let from = r - 1;
			while (from > 0 && isRowHidden(rs, from - 1)) from--;
			out.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
				role: "rowheader",
				"aria-colindex": 1,
				className: `xv-rowheader${hiddenBefore ? " xv-hidden-before" : ""}${selection.ranges.some((rg) => r >= rg.start.row && r <= rg.end.row) ? " xv-header-selected" : ""}`,
				title: hiddenBefore ? labels.rowsHidden(from + 1, r) : void 0,
				style: {
					width: headerW,
					minWidth: headerW,
					height: h,
					insetInlineStart: 0
				},
				onPointerDown: (e) => {
					e.preventDefault();
					selectHeader("row", r, e.shiftKey);
				},
				children: r + 1
			}, "h"));
		}
		pushCells(frozenCols, true);
		pushCells(win.cols, false);
		return out;
	};
	const ctx = (0, import_react.useMemo)(() => ({}), [
		rs,
		geometry,
		z,
		fc,
		headerW,
		props.showGridLines,
		props.fonts,
		autoFilter,
		idBase,
		labels,
		props.activeDescription,
		multi,
		rtl,
		showHeaders
	]);
	const colsKey = win.cols.join(",");
	const selKey = (r) => {
		let k = "";
		for (const rg of selection.ranges) if (r >= rg.start.row - 1 && r <= rg.end.row + 1) k += `${rg.start.row},${rg.start.col},${rg.end.row},${rg.end.col};`;
		if (selection.active.row === r) k += `a${selection.active.col}`;
		return k;
	};
	const renderRow = (r, top) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)(RowView, {
		r,
		top,
		height: rowHeight(rs, r) * z,
		width: totalW,
		colsKey,
		selKey: selKey(r),
		ctx,
		render: renderRowCells
	}, r);
	const headerCells = [];
	if (showHeaders) {
		headerCells.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
			role: "columnheader",
			"aria-colindex": 1,
			className: "xv-corner",
			style: {
				width: headerW,
				minWidth: headerW,
				height: headerH,
				insetInlineStart: 0
			},
			onPointerDown: (e) => {
				e.preventDefault();
				selectHeader("all", 0, false);
			},
			children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
				className: "xv-visually-hidden",
				children: labels.selectAll
			})
		}, "corner"));
		const pushHeaders = (cols, sticky) => {
			let x = sticky ? 0 : colLeft(rs, fc);
			for (const c of cols) {
				const left = colLeft(rs, c);
				if (left > x) headerCells.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
					className: "xv-spacer",
					"aria-hidden": "true",
					style: {
						width: (left - x) * z,
						minWidth: (left - x) * z
					}
				}, `s${c}`));
				const w = colWidth(rs, c) * z;
				const hiddenBefore = c > 0 && isColHidden(rs, c - 1);
				let from = c - 1;
				while (from > 0 && isColHidden(rs, from - 1)) from--;
				headerCells.push(/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
					role: "columnheader",
					"aria-colindex": c + 2,
					className: `xv-colheader${hiddenBefore ? " xv-hidden-before" : ""}${selection.ranges.some((rg) => c >= rg.start.col && c <= rg.end.col) ? " xv-header-selected" : ""}`,
					title: hiddenBefore ? labels.colsHidden(colName(from), colName(c - 1)) : void 0,
					style: {
						width: w,
						minWidth: w,
						height: headerH,
						...sticky ? {
							position: "sticky",
							insetInlineStart: headerW + left * z,
							zIndex: 3
						} : {}
					},
					onPointerDown: (e) => {
						e.preventDefault();
						selectHeader("col", c, e.shiftKey);
					},
					children: colName(c)
				}, c));
				x = left + colWidth(rs, c);
			}
		};
		pushHeaders(frozenCols, true);
		pushHeaders(win.cols, false);
	}
	const active = selection.active;
	const activeGeometry = {
		x: headerW + colLeft(rs, active.col) * z,
		y: headerH + rowTop(rs, active.row) * z,
		width: colWidth(rs, active.col) * z,
		height: rowHeight(rs, active.row) * z
	};
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
		ref: scroller,
		className: "xv-scroll",
		dir: rtl ? "rtl" : "ltr",
		onScroll,
		tabIndex: -1,
		children: [/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
			className: "xv-canvas",
			style: {
				width: totalW,
				height: totalH
			},
			children: [/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
				ref: gridEl,
				role: "grid",
				"aria-label": labels.sheet(props.rs.name),
				"aria-readonly": "true",
				"aria-multiselectable": "true",
				"aria-rowcount": ext.rows + 1,
				"aria-colcount": ext.cols + 1,
				className: "xv-grid",
				style: {
					width: totalW,
					height: totalH
				},
				onKeyDown,
				onPointerDown,
				onPointerOver,
				onFocus: () => {
					hadFocus.current = true;
				},
				onBlur: (e) => {
					if (!e.currentTarget.contains(e.relatedTarget)) hadFocus.current = false;
				},
				onCopy: (e) => {
					props.onCopy(e.nativeEvent);
				},
				children: [/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
					role: "rowgroup",
					className: "xv-top",
					style: {
						height: headerH + frozenH,
						width: totalW
					},
					children: [showHeaders ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
						role: "row",
						"aria-rowindex": 1,
						className: "xv-row xv-header-row",
						style: {
							top: 0,
							height: headerH,
							width: totalW
						},
						children: headerCells
					}) : null, frozenRows.map((r) => renderRow(r, headerH + rowTop(rs, r) * z))]
				}), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
					role: "rowgroup",
					className: "xv-body",
					children: win.rows.map((r) => renderRow(r, headerH + rowTop(rs, r) * z))
				})]
			}), props.overlay?.(activeGeometry)]
		}), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
			id: `${idBase}-desc`,
			className: "xv-visually-hidden",
			children: props.activeDescription
		})]
	});
});
var DEFAULT_LABELS = Object.freeze({
	viewer: "Workbook viewer",
	sheet: (name) => `Sheet: ${name}`,
	cellAddress: "Cell address",
	formula: "Formula",
	value: "Value",
	result: (text) => `Result: ${text}`,
	notCalculated: "not calculated",
	notCalculatedLong: "Not calculated: this file has no stored result for this formula, and the viewer doesn't calculate formulas.",
	noWorkbook: "No workbook open.",
	loading: (fileName) => fileName ? `Opening ${fileName}…` : "Opening the workbook…",
	cancel: "Cancel",
	details: "Details",
	sheets: "Sheets",
	allSheets: "All sheets",
	selectAll: "Select all cells",
	hiddenSheet: "(hidden)",
	scrollTabsBack: "Previous sheets",
	scrollTabsForward: "Next sheets",
	cells: (n) => `${n.toLocaleString()} cells`,
	sum: (text) => `Sum ${text}`,
	average: (text) => `Average ${text}`,
	tooManyForSum: (n) => `≥ ${n.toLocaleString()} cells · sum not shown`,
	zoom: "Zoom",
	zoomIn: "Zoom in",
	zoomOut: "Zoom out",
	fitWidth: "Fit width",
	shortcuts: "Keyboard shortcuts",
	close: "Close",
	copied: (n) => `Copied ${n.toLocaleString()} ${n === 1 ? "cell" : "cells"}`,
	copyTooLarge: (n, limit) => `${n.toLocaleString()} cells is more than this viewer copies at once (${limit.toLocaleString()}). Select fewer cells.`,
	notShownTitle: "Some content isn't shown",
	notShownSummary: "This workbook has content this viewer doesn't show yet. Values and formatting are shown.",
	macrosNotRun: "Macros (not run)",
	dismiss: "Dismiss",
	linkOpen: "Open",
	linkGoTo: (target) => `Go to ${target}`,
	linkBlocked: "Link not opened: unsupported address",
	linkTo: (target) => `Link to ${target}`,
	rowsHidden: (from, to) => from === to ? `Row ${from} hidden` : `Rows ${from}–${to} hidden`,
	colsHidden: (from, to) => from === to ? `Column ${from} hidden` : `Columns ${from}–${to} hidden`,
	findHint: "Search in the sheet comes in a later version; the browser's find only sees the visible part.",
	filterButton: "Filter (not available in this viewer)",
	errors: {
		xls: "This file is an older binary workbook (.xls) or a password-protected file. These can't be opened yet.",
		xlsb: "Binary workbooks (.xlsb) can't be opened yet. Save it as .xlsx and try again.",
		ods: "OpenDocument spreadsheets (.ods) can't be opened yet. Save it as .xlsx and try again.",
		notWorkbook: "This doesn't look like a workbook or a CSV file.",
		damaged: "This file is damaged and can't be read.",
		tooLarge: (limit) => `This file is larger than this viewer is set to open (limit: ${limit}).`,
		generic: "The file couldn't be opened."
	},
	shortcutList: [
		["Arrow keys", "Move one cell"],
		["Ctrl + arrow", "Move to the edge of the data"],
		["Home / Ctrl + Home", "Start of the row / first cell"],
		["Ctrl + End", "Last used cell"],
		["Page Up / Page Down", "One screen up / down"],
		["Alt + Page Up / Page Down", "One screen left / right"],
		["Shift + any of the above", "Extend the selection"],
		["Ctrl + A", "Select the used range, then everything"],
		["Shift + Space / Ctrl + Space", "Select the row / column"],
		["Ctrl + Page Up / Page Down", "Previous / next sheet"],
		["Ctrl + C", "Copy the selection"],
		["Alt + Enter", "Open the hyperlink of the active cell"],
		["Escape", "Collapse the selection"],
		["Tab / Shift + Tab", "Leave the grid"],
		["Shift + ?", "Show these shortcuts"]
	]
});
/** The message for a load error (docs/ux.md §6.2) and its code, if any. */
function errorMessage(error, labels) {
	const e = typeof error === "object" && error !== null ? error : {};
	const code = typeof e.code === "string" ? e.code : null;
	const fmt = e.details?.format;
	if (code === "UNSUPPORTED_FORMAT") {
		if (fmt === "cfb") return {
			message: labels.errors.xls,
			code
		};
		if (fmt === "xlsb") return {
			message: labels.errors.xlsb,
			code
		};
		if (fmt === "ods") return {
			message: labels.errors.ods,
			code
		};
		return {
			message: labels.errors.notWorkbook,
			code
		};
	}
	if (code === "NOT_XLSX") return {
		message: labels.errors.notWorkbook,
		code
	};
	if (code === "ZIP_INVALID" || code !== null && (code.startsWith("XML_") || code.startsWith("ZIP_"))) return {
		message: labels.errors.damaged,
		code
	};
	if (code === "LIMIT_EXCEEDED" || e.name === "LimitError") return {
		message: labels.errors.tooLarge(typeof e.details?.limit === "string" ? e.details.limit : code ?? "size"),
		code
	};
	return {
		message: labels.errors.generic,
		code
	};
}
var isWorkbook = (s) => typeof s === "object" && s !== null && !(s instanceof ArrayBuffer) && !ArrayBuffer.isView(s) && Array.isArray(s.sheets);
var fileNameOf = (s) => typeof File !== "undefined" && s instanceof File ? s.name : null;
function textFormat(source, format) {
	if (format === "csv" || format === "tsv") return format;
	const name = fileNameOf(source)?.toLowerCase() ?? "";
	const type = typeof Blob !== "undefined" && source instanceof Blob ? source.type : "";
	if (name.endsWith(".tsv") || name.endsWith(".tab") || type === "text/tab-separated-values") return "tsv";
	if (name.endsWith(".csv") || name.endsWith(".txt") || type === "text/csv") return "csv";
	return null;
}
/** Reads a source into a workbook. Exported for tests; the hook wraps it. */
async function loadWorkbook(source, options, signal, onProgress) {
	if (isWorkbook(source)) return {
		workbook: source,
		warnings: []
	};
	const { detectFormat, read } = await import("./javascript-excel_read.js");
	const text = (options.format === "xlsx" ? "xlsx" : await detectFormat(source)) !== "unknown" ? null : textFormat(source, options.format);
	if (text) {
		const { readCsv } = await import("./csv-Dnnlov-2.js");
		const result = await readCsv(source, {
			delimiter: options.csvOptions?.delimiter ?? (text === "tsv" ? "	" : "auto"),
			inferTypes: true,
			signal,
			encoding: options.csvOptions?.encoding
		});
		const base = fileNameOf(source)?.replace(/\.[^.]*$/, "") || "Sheet1";
		const rows = result.rows.map((row) => row.map((value) => ({ value })));
		return {
			workbook: { sheets: [{
				name: base.slice(0, 31),
				rows
			}] },
			warnings: result.warnings
		};
	}
	const readOptions = {
		...options.readOptions,
		dates: "serial",
		styles: true,
		formulas: true,
		richText: "runs",
		signal,
		onProgress
	};
	const worker = options.worker;
	if (worker) {
		const client = createWorkerClient(typeof worker === "function" ? worker() : worker);
		try {
			return await client.read(source, readOptions);
		} finally {
			if (typeof worker === "function") client.terminate();
		}
	}
	return read(source, readOptions);
}
/** Loads a workbook from a source (docs/api.md §5.2). */
function useWorkbook(source, options = {}) {
	const [state, setState] = (0, import_react.useState)({
		status: "idle",
		workbook: null,
		warnings: [],
		error: null,
		progress: null,
		fileName: null
	});
	const controller = (0, import_react.useRef)(null);
	const opts = (0, import_react.useRef)(options);
	opts.current = options;
	const abort = (0, import_react.useCallback)(() => {
		const ac = controller.current;
		if (!ac || ac.signal.aborted) return;
		ac.abort();
		setState((s) => s.status === "loading" ? {
			status: "idle",
			workbook: null,
			warnings: [],
			error: null,
			progress: null,
			fileName: s.fileName
		} : s);
	}, []);
	(0, import_react.useEffect)(() => {
		controller.current?.abort();
		if (source === null || source === void 0) {
			setState({
				status: "idle",
				workbook: null,
				warnings: [],
				error: null,
				progress: null,
				fileName: null
			});
			return;
		}
		const ac = new AbortController();
		controller.current = ac;
		const fileName = fileNameOf(source);
		if (isWorkbook(source)) {
			setState({
				status: "ready",
				workbook: source,
				warnings: [],
				error: null,
				progress: null,
				fileName
			});
			return () => ac.abort();
		}
		setState({
			status: "loading",
			workbook: null,
			warnings: [],
			error: null,
			progress: null,
			fileName
		});
		let last = 0;
		loadWorkbook(source, opts.current, ac.signal, (p) => {
			if (p.ratio - last >= .02 || p.ratio === 1) {
				last = p.ratio;
				if (!ac.signal.aborted) setState((s) => ({
					...s,
					progress: p
				}));
			}
		}).then(({ workbook, warnings }) => {
			if (!ac.signal.aborted) setState({
				status: "ready",
				workbook,
				warnings,
				error: null,
				progress: null,
				fileName
			});
		}, (error) => {
			if (!ac.signal.aborted) setState({
				status: "error",
				workbook: null,
				warnings: [],
				error,
				progress: null,
				fileName
			});
		});
		return () => ac.abort();
	}, [source]);
	return {
		...state,
		abort
	};
}
/**
* Above this many cells, copy refuses with a message. Set from the Performance harness (docs/api.md §9.1):
* building TSV + HTML for 50,000 cells took 153 ms on a GitHub Actions runner (87 ms locally), under the
* 200 ms "good" INP threshold; 100,000 cells took 249–302 ms there.
*/
var COPY_LIMIT = 5e4;
/** The status-bar summary scans at most this many cells (docs/api.md §12 Q12); 1,000,000 cells took 19 ms in the harness. */
var STATS_LIMIT = 1e6;
var ZOOM_STEPS = [
	10,
	25,
	50,
	75,
	90,
	100,
	110,
	125,
	150,
	175,
	200,
	250,
	300,
	400
];
function useControllable(value, initial, onChange) {
	const [inner, setInner] = (0, import_react.useState)(initial);
	return [value === void 0 ? inner : value, (0, import_react.useCallback)((v) => {
		if (value === void 0) setInner(v);
		onChange?.(v);
	}, [value, onChange])];
}
var browserLocale = () => typeof navigator !== "undefined" && navigator.language || "en-US";
function visibleSheets(wb, showHidden) {
	if (!wb) return [];
	return wb.sheets.flatMap((s, i) => (s.state ?? "visible") === "visible" || showHidden && s.state === "hidden" ? [i] : []);
}
/** The value "as entered", for the formula bar (docs/ux.md §5.1). */
function enteredValue(model, locale) {
	if (model === null || model === void 0) return "";
	const cell = typeof model === "object" && !(model instanceof Date) && !("error" in model) && !("richText" in model) ? model : { value: model };
	const v = cell.value;
	if (v === null || v === void 0) return "";
	const fmt = cell.style?.numFmt;
	if (typeof v === "number" && fmt !== void 0 && isDateFormat(fmt)) {
		const hasDate = v >= 1;
		const hasTime = v % 1 !== 0;
		return formatValue(v, hasDate && hasTime ? 22 : hasDate ? 14 : "h:mm:ss", { locale }).text;
	}
	if (typeof v === "number") return String(v);
	if (typeof v === "boolean") return v ? "TRUE" : "FALSE";
	if (v instanceof Date) return formatValue(v, 22, { locale }).text;
	if (typeof v === "object" && "error" in v) return v.error;
	if (typeof v === "object" && "richText" in v) return v.richText.map((r) => r.text).join("");
	return String(v);
}
/** An internal link's target as people read it: "Second sheet, A1" (the sheet's name, then the cell or name). */
function internalTarget(link, wb) {
	if (link.kind !== "internal") return "";
	const name = link.sheet === null ? void 0 : wb?.sheets[link.sheet]?.name;
	return name ? `${name}, ${link.ref}` : link.ref;
}
function hostOf(href) {
	try {
		return new URL(href).host || href;
	} catch {
		return href;
	}
}
function parseTarget(target, wb, current) {
	const bang = target.lastIndexOf("!");
	let sheet = current;
	let ref = target;
	if (bang !== -1) {
		let name = target.slice(0, bang);
		if (name.startsWith("'") && name.endsWith("'")) name = name.slice(1, -1).replace(/''/g, "'");
		sheet = wb.sheets.findIndex((s) => s.name.toLowerCase() === name.toLowerCase());
		ref = target.slice(bang + 1);
		if (sheet < 0) return null;
	}
	try {
		return {
			sheet,
			cell: decodeCell(ref.replace(/\$/g, "").split(":")[0])
		};
	} catch {
		return null;
	}
}
var XlsxViewer = (0, import_react.forwardRef)(function XlsxViewer(props, ref) {
	const labels = (0, import_react.useMemo)(() => ({
		...DEFAULT_LABELS,
		...props.labels
	}), [props.labels]);
	const loaded = useWorkbook(props.source, {
		format: props.format,
		worker: props.worker,
		readOptions: props.readOptions,
		csvOptions: props.csvOptions
	});
	const wb = loaded.workbook;
	const idBase = `xv${(0, import_react.useId)().replace(/[^a-zA-Z0-9_-]/g, "")}`;
	const locale = props.locale ?? browserLocale();
	const sheets = (0, import_react.useMemo)(() => visibleSheets(wb, props.showHiddenSheets === true), [wb, props.showHiddenSheets]);
	const reported = (0, import_react.useRef)(null);
	(0, import_react.useEffect)(() => {
		if (loaded.status === "ready" && wb && reported.current !== wb) {
			reported.current = wb;
			props.onLoad?.({
				workbook: wb,
				warnings: loaded.warnings
			});
			for (const w of loaded.warnings) props.onWarning?.(w);
		}
		if (loaded.status === "error" && reported.current !== loaded.error) {
			reported.current = loaded.error;
			props.onError?.(loaded.error);
		}
	}, [
		loaded.status,
		wb,
		loaded.warnings,
		loaded.error,
		props
	]);
	const initialSheet = () => {
		const want = props.defaultSheet ?? wb?.activeSheet ?? 0;
		return sheets.includes(want) ? want : sheets[0] ?? 0;
	};
	const [sheet, setSheetRaw] = useControllable(props.sheet, initialSheet, props.onSheetChange);
	const lastWb = (0, import_react.useRef)(wb);
	(0, import_react.useEffect)(() => {
		if (lastWb.current !== wb) {
			lastWb.current = wb;
			memory.current.clear();
			if (props.sheet === void 0 && wb) setSheetRaw(initialSheet());
		}
	}, [wb]);
	const sheetIndex = wb && sheets.includes(sheet) ? sheet : sheets[0] ?? 0;
	const schemesKey = (props.hyperlinkSchemes ?? []).join(",");
	const [viewSize, setViewSize] = (0, import_react.useState)({
		width: 0,
		height: 0
	});
	const [margin, setMargin] = (0, import_react.useState)({
		rows: 50,
		cols: 30
	});
	const built = (0, import_react.useRef)(null);
	const rs = (0, import_react.useMemo)(() => {
		if (!wb || !wb.sheets[sheetIndex]) return null;
		const next = createRenderSheet(wb, sheetIndex, {
			format: formatCell,
			locale,
			hyperlinkSchemes: props.hyperlinkSchemes,
			margin
		});
		const prev = built.current;
		if (prev && prev.wb === wb && prev.rs.sheet === sheetIndex) {
			const rows = Math.min(sheetExtent(prev.rs).rows, sheetExtent(next).rows);
			const heights = [];
			for (let r = 0; r < rows; r++) {
				const h = rowHeight(prev.rs, r);
				if (h !== rowHeight(next, r)) heights.push([r, h]);
			}
			if (heights.length) setRowHeights(next, heights);
		}
		built.current = {
			rs: next,
			wb
		};
		return next;
	}, [
		wb,
		sheetIndex,
		locale,
		schemesKey,
		margin
	]);
	const settings = (0, import_react.useMemo)(() => rs ? sheetSettings(rs) : null, [rs]);
	const memory = (0, import_react.useRef)(/* @__PURE__ */ new Map());
	const initialSelection = () => {
		if (props.defaultSelection) return props.defaultSelection;
		if (!settings) return single({
			row: 0,
			col: 0
		});
		const a = settings.activeCell;
		return settings.selection ? {
			ranges: [settings.selection],
			active: a
		} : single(a);
	};
	const [selection, setSelectionRaw] = useControllable(props.selection, initialSelection, props.onSelectionChange);
	const [zoom, setZoomRaw] = useControllable(props.zoom, () => props.defaultZoom ?? settings?.zoom ?? 100, props.onZoomChange);
	const clampZoom = (n) => Math.min(400, Math.max(10, Math.round(n)));
	const setZoom = (0, import_react.useCallback)((n) => setZoomRaw(clampZoom(n)), [setZoomRaw]);
	(0, import_react.useEffect)(() => {
		if (!wb || !wb.sheets[sheetIndex] || viewSize.height === 0) return;
		const sh = wb.sheets[sheetIndex];
		const z = zoom / 100;
		const rowPx = (sh.defaultRowHeight ?? 15) * 96 / 72;
		const colPx = Math.max(8, (sh.defaultColWidth ?? 8.43) * 7 + 5);
		const step = (n) => Math.ceil(n / 10) * 10;
		const rows = step(viewSize.height / (rowPx * z) + 1);
		const cols = step(viewSize.width / (colPx * z) + 1);
		setMargin((m) => rows > m.rows || cols > m.cols ? {
			rows: Math.max(m.rows, rows),
			cols: Math.max(m.cols, cols)
		} : m);
	}, [
		wb,
		sheetIndex,
		viewSize,
		zoom
	]);
	const setSelection = (0, import_react.useCallback)((s) => equalSelection(s, selection) ? void 0 : setSelectionRaw(s), [selection, setSelectionRaw]);
	const scrollPos = (0, import_react.useRef)({
		top: 0,
		left: 0
	});
	const lastRs = (0, import_react.useRef)(null);
	const lastRsWb = (0, import_react.useRef)(null);
	(0, import_react.useEffect)(() => {
		if (!rs || lastRs.current === rs) return;
		const prev = lastRs.current;
		const sameSheet = prev !== null && prev.sheet === rs.sheet && lastRsWb.current === wb;
		lastRs.current = rs;
		lastRsWb.current = wb;
		if (sameSheet) return;
		if (prev && prev.name !== void 0) memory.current.set(prev.sheet, {
			selection,
			scroll: scrollPos.current,
			zoom
		});
		const saved = memory.current.get(rs.sheet);
		if (props.selection === void 0) setSelectionRaw(saved?.selection ?? initialSelection());
		if (props.zoom === void 0) setZoomRaw(saved?.zoom ?? props.defaultZoom ?? sheetSettings(rs).zoom);
		scrollPos.current = saved?.scroll ?? {
			top: 0,
			left: 0
		};
	}, [rs]);
	const grid = (0, import_react.useRef)(null);
	const [announce, setAnnounce] = (0, import_react.useState)("");
	const [hint, setHint] = (0, import_react.useState)(null);
	const [shortcutsOpen, setShortcutsOpen] = (0, import_react.useState)(false);
	const [noticeOpen, setNoticeOpen] = (0, import_react.useState)(true);
	const findHinted = (0, import_react.useRef)(false);
	const changeSheet = (0, import_react.useCallback)((index) => {
		if (!wb || index === sheetIndex) return;
		setSheetRaw(index);
		setAnnounce(labels.sheet(wb.sheets[index].name));
	}, [
		wb,
		sheetIndex,
		setSheetRaw,
		labels
	]);
	const sheetStep = (0, import_react.useCallback)((delta) => {
		const i = sheets.indexOf(sheetIndex);
		const next = sheets[i + delta];
		if (next !== void 0) {
			changeSheet(next);
			requestAnimationFrame(() => grid.current?.focusActive());
		}
	}, [
		sheets,
		sheetIndex,
		changeSheet
	]);
	const autoFilterRef = wb?.sheets[sheetIndex]?.autoFilter;
	const autoFilter = (0, import_react.useMemo)(() => {
		if (!autoFilterRef) return void 0;
		try {
			const ref = autoFilterRef.replace(/\$/g, "");
			return ref.includes(":") ? decodeRange(ref) : {
				start: decodeCell(ref),
				end: decodeCell(ref)
			};
		} catch {
			return;
		}
	}, [autoFilterRef]);
	const activeModel = wb && rs ? wb.sheets[sheetIndex]?.rows[selection.active.row]?.[selection.active.col] : void 0;
	const activeCell = rs ? renderCell(rs, selection.active.row, selection.active.col) : null;
	const link = activeCell?.hyperlink;
	const openLink = (0, import_react.useCallback)(() => {
		if (!link || !wb) return;
		if (link.kind === "external") {
			if (!link.allowed) return;
			if (props.onHyperlink?.({
				kind: "external",
				href: link.href
			}) === false) return;
			window.open(link.href, "_blank", "noopener,noreferrer");
		} else if (link.sheet !== null) {
			if (props.onHyperlink?.({
				kind: "internal",
				sheet: link.sheet,
				ref: link.ref
			}) === false) return;
			const target = parseTarget(link.ref, wb, link.sheet);
			if (!target) return;
			changeSheet(link.sheet);
			setSelectionRaw(single(target.cell));
			requestAnimationFrame(() => {
				grid.current?.scrollToCell(target.cell);
				grid.current?.focusActive();
			});
		}
	}, [
		link,
		wb,
		props,
		changeSheet,
		setSelectionRaw
	]);
	const lastCopy = (0, import_react.useRef)(0);
	const copy = (0, import_react.useCallback)(async (event) => {
		if (!rs) return;
		const range = selection.ranges[selection.ranges.length - 1];
		const n = cellCount(range);
		if (n > 5e4) {
			setHint(labels.copyTooLarge(n, COPY_LIMIT));
			return;
		}
		const text = rangeAsTsv(rs, range);
		const html = rangeAsHtml(rs, range);
		if (event?.clipboardData) {
			event.clipboardData.setData("text/plain", text);
			event.clipboardData.setData("text/html", html);
			event.preventDefault();
		} else if (Date.now() - lastCopy.current > 200 && typeof navigator !== "undefined" && navigator.clipboard) {
			lastCopy.current = Date.now();
			try {
				if (typeof ClipboardItem !== "undefined" && navigator.clipboard.write) await navigator.clipboard.write([new ClipboardItem({
					"text/plain": new Blob([text], { type: "text/plain" }),
					"text/html": new Blob([html], { type: "text/html" })
				})]);
				else await navigator.clipboard.writeText(text);
			} catch {
				return;
			}
		}
		setAnnounce(labels.copied(n));
		setHint(labels.copied(n));
	}, [
		rs,
		selection,
		labels
	]);
	(0, import_react.useImperativeHandle)(ref, () => ({
		scrollTo(target, options) {
			if (!wb) return;
			let at;
			if (typeof target === "string") at = parseTarget(target, wb, sheetIndex);
			else at = {
				sheet: sheetIndex,
				cell: target
			};
			if (!at) return;
			if (at.sheet !== sheetIndex) changeSheet(at.sheet);
			if (options?.select !== false) setSelectionRaw(single(at.cell));
			const cell = at.cell;
			requestAnimationFrame(() => grid.current?.scrollToCell(cell));
		},
		select: (s) => setSelectionRaw(s),
		copy: () => copy(null),
		focus: () => grid.current?.focusActive(),
		getWorkbook: () => wb
	}), [
		wb,
		sheetIndex,
		changeSheet,
		setSelectionRaw,
		copy
	]);
	const stats = (0, import_react.useMemo)(() => {
		if (!rs) return null;
		if (selection.ranges.length === 1 && cellCount(selection.ranges[0]) === 1) return null;
		let count = 0;
		let numeric = 0;
		let sum = 0;
		let truncated = false;
		let budget = STATS_LIMIT;
		for (const r of selection.ranges) {
			const s = rangeStats(rs, r, budget);
			count += s.count;
			numeric += s.numericCount;
			sum += s.sum;
			budget -= cellCount(r);
			if (s.truncated || budget <= 0) {
				truncated = true;
				break;
			}
		}
		return {
			count,
			numeric,
			sum,
			truncated,
			cells: selection.ranges.reduce((n, r) => n + cellCount(r), 0)
		};
	}, [rs, selection]);
	const numFmt = typeof activeModel === "object" && activeModel !== null && !(activeModel instanceof Date) && "style" in activeModel ? activeModel.style?.numFmt : void 0;
	const fmtNumber = (n) => formatValue(n, numFmt && !isDateFormat(numFmt) ? numFmt : void 0, { locale }).text;
	const summary = stats ? stats.truncated ? labels.tooManyForSum(STATS_LIMIT) : [labels.cells(stats.count), ...stats.numeric ? [labels.sum(fmtNumber(stats.sum)), labels.average(fmtNumber(stats.sum / stats.numeric))] : []].join(" · ") : "";
	(0, import_react.useEffect)(() => {
		if (!summary) return void 0;
		const t = setTimeout(() => setAnnounce(summary), 600);
		return () => clearTimeout(t);
	}, [summary]);
	(0, import_react.useEffect)(() => {
		if (!hint) return void 0;
		const t = setTimeout(() => setHint(null), 4e3);
		return () => clearTimeout(t);
	}, [hint]);
	const description = [
		activeCell?.formula ? `${labels.formula}: ${activeCell.formula}` : "",
		activeCell?.noCachedValue ? labels.notCalculated : "",
		link ? link.kind === "external" ? link.allowed ? labels.linkTo(hostOf(link.href)) : labels.linkBlocked : link.sheet === null ? labels.linkBlocked : labels.linkTo(internalTarget(link, wb)) : ""
	].filter(Boolean).join(". ");
	const notices = loaded.warnings.filter((w) => w.code === "UNSUPPORTED_PART");
	const rootStyle = { ...props.style };
	const showFormulaBar = props.showFormulaBar !== false;
	const showTabs = props.showSheetTabs !== false;
	const showStatus = props.showStatusBar !== false;
	let body;
	if (loaded.status === "loading") {
		const pct = Math.round((loaded.progress?.ratio ?? 0) * 100);
		body = /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
			className: "xv-state",
			"aria-busy": "true",
			children: [
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("p", { children: labels.loading(loaded.fileName) }),
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
					role: "progressbar",
					"aria-valuemin": 0,
					"aria-valuemax": 100,
					"aria-valuenow": pct,
					"aria-label": labels.loading(loaded.fileName),
					className: "xv-progress",
					children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
						className: "xv-progress-bar",
						style: { width: `${pct}%` }
					})
				}),
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
					type: "button",
					className: "xv-button",
					onClick: loaded.abort,
					children: labels.cancel
				})
			]
		});
	} else if (loaded.status === "error") {
		const { message, code } = errorMessage(loaded.error, labels);
		body = /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
			className: "xv-state",
			role: "alert",
			children: [
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("p", {
					className: "xv-error",
					children: message
				}),
				loaded.fileName ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("p", {
					className: "xv-muted",
					children: loaded.fileName
				}) : null,
				code ? /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("details", { children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)("summary", { children: labels.details }), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("code", { children: code })] }) : null
			]
		});
	} else if (!wb || !rs || !settings) body = /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
		className: "xv-state",
		children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("p", {
			className: "xv-muted",
			children: labels.noWorkbook
		})
	});
	else body = /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Grid, {
		ref: grid,
		rs,
		settings,
		zoom,
		selection,
		onSelectionChange: setSelection,
		showGridLines: props.showGridLines ?? settings.showGridLines,
		showHeaders: props.showHeaders ?? settings.showHeaders,
		labels,
		fonts: props.fonts,
		autoFilter,
		idBase: `${idBase}-${rs.sheet}`,
		activeDescription: description,
		onSheetStep: sheetStep,
		onCopy: (e) => void copy(e),
		onOpenLink: openLink,
		onShortcuts: () => setShortcutsOpen(true),
		onFindKey: () => {
			if (!findHinted.current) {
				findHinted.current = true;
				setHint(labels.findHint);
			}
		},
		initialScroll: lastRs.current && lastRs.current !== rs && lastRs.current.sheet === rs.sheet && lastRsWb.current === wb ? void 0 : memory.current.get(rs.sheet)?.scroll,
		onViewportChange: setViewSize,
		onScrollChange: (p) => {
			scrollPos.current = p;
		},
		overlay: (g) => link ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)(LinkChip, {
			link,
			target: link.kind === "internal" ? internalTarget(link, wb) : "",
			labels,
			geometry: g,
			onOpen: openLink,
			onClose: () => grid.current?.focusActive()
		}) : null
	}, rs.sheet);
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
		className: `xv-viewer${props.className ? ` ${props.className}` : ""}`,
		role: "region",
		"aria-label": props["aria-label"] ?? loaded.fileName ?? labels.viewer,
		style: rootStyle,
		children: [
			showFormulaBar && rs && wb ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)(FormulaBar, {
				labels,
				address: address(selection.active),
				formula: activeCell?.formula ? activeCell.arrayFormula ? `{${activeCell.formula}}` : activeCell.formula : null,
				value: activeCell?.formula ? null : enteredValue(activeModel, locale),
				result: activeCell?.formula ? activeCell.noCachedValue ? labels.result(labels.notCalculated) : labels.result(activeCell.text) : null
			}) : null,
			notices.length && noticeOpen ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Notices, {
				warnings: notices,
				labels,
				onDismiss: () => setNoticeOpen(false)
			}) : null,
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
				className: "xv-body-area",
				children: body
			}),
			showTabs && wb && sheets.length ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)(SheetTabs, {
				wb,
				sheets,
				current: sheetIndex,
				labels,
				onChange: changeSheet
			}) : null,
			showStatus && rs ? /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
				className: "xv-status",
				children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
					className: "xv-status-text",
					children: hint ?? summary
				}), /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("span", {
					className: "xv-status-tools",
					children: [
						/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
							type: "button",
							className: "xv-button xv-icon-button",
							"aria-label": labels.zoomOut,
							onClick: () => setZoom([...ZOOM_STEPS].reverse().find((s) => s < zoom) ?? 10),
							children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Icon, { kind: "minus" })
						}),
						/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("select", {
							className: "xv-zoom",
							name: "xv-zoom",
							"aria-label": labels.zoom,
							value: ZOOM_STEPS.includes(zoom) ? String(zoom) : "custom",
							onChange: (e) => {
								const v = e.target.value;
								if (v === "fit" && rs) {
									const width = grid.current?.viewport().width ?? 800;
									const used = colLeft(rs, lastUsedCell(rs).col + 1);
									setZoom(width / Math.max(1, used) * 100);
								} else if (v !== "custom") setZoom(Number(v));
							},
							children: [
								ZOOM_STEPS.includes(zoom) ? null : /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("option", {
									value: "custom",
									children: [zoom, " %"]
								}),
								ZOOM_STEPS.map((s) => /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("option", {
									value: s,
									children: [s, " %"]
								}, s)),
								/* @__PURE__ */ (0, import_jsx_runtime.jsx)("option", {
									value: "fit",
									children: labels.fitWidth
								})
							]
						}),
						/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
							type: "button",
							className: "xv-button xv-icon-button",
							"aria-label": labels.zoomIn,
							onClick: () => setZoom(ZOOM_STEPS.find((s) => s > zoom) ?? 400),
							children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Icon, { kind: "plus" })
						}),
						/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
							type: "button",
							className: "xv-button xv-icon-button",
							"aria-label": labels.shortcuts,
							onClick: () => setShortcutsOpen(true),
							children: "?"
						})
					]
				})]
			}) : null,
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
				className: "xv-visually-hidden",
				role: "status",
				"aria-live": "polite",
				children: announce
			}),
			shortcutsOpen ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Shortcuts, {
				labels,
				onClose: () => {
					setShortcutsOpen(false);
					grid.current?.focusActive();
				}
			}) : null
		]
	});
});
function Icon({ kind }) {
	const d = {
		minus: "M4 8h8",
		plus: "M4 8h8M8 4v8",
		left: "M10 3 5 8l5 5",
		right: "M6 3l5 5-5 5"
	}[kind];
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)("svg", {
		viewBox: "0 0 16 16",
		width: "16",
		height: "16",
		"aria-hidden": "true",
		focusable: "false",
		children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("path", {
			d,
			fill: "none",
			stroke: "currentColor",
			strokeWidth: "1.75",
			strokeLinecap: "round",
			strokeLinejoin: "round"
		})
	});
}
function FormulaBar(p) {
	const isFormula = p.formula !== null;
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
		className: "xv-formula-bar",
		children: [
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("input", {
				className: "xv-address",
				name: "xv-address",
				readOnly: true,
				value: p.address,
				"aria-label": p.labels.cellAddress
			}),
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
				className: "xv-equals",
				"aria-hidden": "true",
				children: "="
			}),
			/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
				className: "xv-formula-field",
				children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)("textarea", {
					name: "xv-formula",
					className: `xv-formula${isFormula ? " xv-mono" : ""}`,
					readOnly: true,
					rows: 1,
					value: isFormula ? p.formula : p.value ?? "",
					"aria-label": isFormula ? p.labels.formula : p.labels.value
				}), p.result !== null ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
					className: "xv-result",
					children: p.result
				}) : null]
			})
		]
	});
}
function Notices(p) {
	const lines = [...new Set(p.warnings.map((w) => /VBA|macro/i.test(w.message) ? p.labels.macrosNotRun : w.message))];
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
		className: "xv-notice",
		role: "region",
		"aria-label": p.labels.notShownTitle,
		children: [/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", { children: [
			/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("strong", { children: [p.labels.notShownTitle, "."] }),
			" ",
			p.labels.notShownSummary,
			/* @__PURE__ */ (0, import_jsx_runtime.jsxs)("details", { children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)("summary", { children: p.labels.details }), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("ul", { children: lines.map((l) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)("li", { children: l }, l)) })] })
		] }), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
			type: "button",
			className: "xv-button",
			onClick: p.onDismiss,
			children: p.labels.dismiss
		})]
	});
}
function LinkChip(p) {
	const style = {
		insetInlineStart: p.geometry.x,
		top: p.geometry.y + p.geometry.height + 2
	};
	const onKeyDown = (e) => {
		if (e.key === "Escape") {
			e.preventDefault();
			p.onClose();
		}
	};
	if (p.link.kind === "external" && !p.link.allowed) return /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
		className: "xv-link-chip xv-link-blocked",
		style,
		children: p.labels.linkBlocked
	});
	if (p.link.kind === "external") {
		const host = hostOf(p.link.href);
		const i = p.link.href.indexOf(host);
		return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
			className: "xv-link-chip",
			style,
			onKeyDown,
			children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
				className: "xv-link-url",
				children: i >= 0 ? /* @__PURE__ */ (0, import_jsx_runtime.jsxs)(import_jsx_runtime.Fragment, { children: [
					p.link.href.slice(0, i),
					/* @__PURE__ */ (0, import_jsx_runtime.jsx)("strong", { children: host }),
					p.link.href.slice(i + host.length)
				] }) : p.link.href
			}), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("a", {
				className: "xv-button",
				href: p.link.href,
				target: "_blank",
				rel: "noopener noreferrer",
				onClick: (e) => {
					e.preventDefault();
					p.onOpen();
				},
				children: p.labels.linkOpen
			})]
		});
	}
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
		className: "xv-link-chip",
		style,
		onKeyDown,
		children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
			type: "button",
			className: "xv-button",
			disabled: p.link.sheet === null,
			onClick: p.onOpen,
			children: p.link.sheet === null ? p.labels.linkBlocked : p.labels.linkGoTo(p.target)
		})
	});
}
function SheetTabs(p) {
	const [focused, setFocused] = (0, import_react.useState)(p.current);
	const strip = (0, import_react.useRef)(null);
	(0, import_react.useEffect)(() => setFocused(p.current), [p.current]);
	const onKeyDown = (e) => {
		const i = p.sheets.indexOf(focused);
		let next;
		if (e.key === "ArrowRight") next = p.sheets[Math.min(p.sheets.length - 1, i + 1)];
		else if (e.key === "ArrowLeft") next = p.sheets[Math.max(0, i - 1)];
		else if (e.key === "Home") next = p.sheets[0];
		else if (e.key === "End") next = p.sheets[p.sheets.length - 1];
		else if (e.key === "Enter" || e.key === " ") {
			e.preventDefault();
			p.onChange(focused);
			return;
		} else return;
		e.preventDefault();
		if (next !== void 0) {
			setFocused(next);
			strip.current?.querySelector(`[data-sheet="${next}"]`)?.focus();
		}
	};
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
		className: "xv-tabs",
		children: [
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
				type: "button",
				className: "xv-button xv-icon-button",
				"aria-label": p.labels.scrollTabsBack,
				onClick: () => strip.current?.scrollBy({ left: -200 }),
				children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Icon, { kind: "left" })
			}),
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
				type: "button",
				className: "xv-button xv-icon-button",
				"aria-label": p.labels.scrollTabsForward,
				onClick: () => strip.current?.scrollBy({ left: 200 }),
				children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Icon, { kind: "right" })
			}),
			/* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
				className: "xv-tablist",
				role: "tablist",
				"aria-label": p.labels.sheets,
				ref: strip,
				onKeyDown,
				children: p.sheets.map((i) => {
					const s = p.wb.sheets[i];
					const color = s.tabColor ? tabColor(s.tabColor) : null;
					return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("button", {
						type: "button",
						role: "tab",
						"data-sheet": i,
						"aria-selected": i === p.current,
						tabIndex: i === focused ? 0 : -1,
						className: "xv-tab",
						onClick: () => p.onChange(i),
						children: [
							color ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
								className: "xv-tab-color",
								style: { backgroundColor: color },
								"aria-hidden": "true"
							}) : null,
							s.name,
							s.state === "hidden" ? ` ${p.labels.hiddenSheet}` : ""
						]
					}, i);
				})
			}),
			p.sheets.length > 1 ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("select", {
				className: "xv-all-sheets",
				name: "xv-sheet",
				"aria-label": p.labels.allSheets,
				value: String(p.current),
				onChange: (e) => p.onChange(Number(e.target.value)),
				children: p.sheets.map((i) => /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("option", {
					value: i,
					children: [p.wb.sheets[i].name, p.wb.sheets[i].state === "hidden" ? ` ${p.labels.hiddenSheet}` : ""]
				}, i))
			}) : null
		]
	});
}
function tabColor(c) {
	const s = typeof c === "string" ? c : "rgb" in c ? c.rgb : null;
	if (!s) return null;
	const hex = s.replace(/^#/, "");
	return /^[0-9a-f]{6}$/i.test(hex) ? `#${hex}` : /^[0-9a-f]{8}$/i.test(hex) ? `#${hex.slice(2)}` : null;
}
function Shortcuts(p) {
	const close = (0, import_react.useRef)(null);
	const titleId = (0, import_react.useId)();
	(0, import_react.useEffect)(() => close.current?.focus(), []);
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
		className: "xv-dialog-backdrop",
		onKeyDown: (e) => {
			if (e.key === "Escape") {
				e.preventDefault();
				p.onClose();
			}
		},
		children: /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("div", {
			className: "xv-dialog",
			role: "dialog",
			"aria-modal": "true",
			"aria-labelledby": titleId,
			children: [
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("h2", {
					id: titleId,
					children: p.labels.shortcuts
				}),
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("table", { children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("tbody", { children: p.labels.shortcutList.map(([k, a]) => /* @__PURE__ */ (0, import_jsx_runtime.jsxs)("tr", { children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)("th", {
					scope: "row",
					children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)("kbd", { children: k })
				}), /* @__PURE__ */ (0, import_jsx_runtime.jsx)("td", { children: a })] }, k)) }) }),
				/* @__PURE__ */ (0, import_jsx_runtime.jsx)("button", {
					ref: close,
					type: "button",
					className: "xv-button",
					onClick: p.onClose,
					children: p.labels.close
				})
			]
		})
	});
}
/** The version of this package. Kept in step with package.json by `npm run version-packages`. */
var version = "1.0.0";
//#endregion
export { COPY_LIMIT, DEFAULT_FONT_MAP, DEFAULT_LABELS, STATS_LIMIT, XlsxViewer, isExcelError, useWorkbook, version };
