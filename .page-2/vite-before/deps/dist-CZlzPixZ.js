import { c as ValidationError, i as EnvironmentError, s as LimitError, t as dateToSerial } from "./dates-CIL1z9EY-DL89Gle2.js";
import { a as createYielder, d as throwIfAborted, f as toDosDateTime, i as crc32, l as nativeCodec, n as ByteWriter, r as concatBytes, s as encodeUtf8, u as throttleProgress } from "./warnings-BPz1Ia3s-3zdQuTMp.js";
import { a as decodeCol, c as encodeCol, i as decodeCell, l as encodeRange, n as MAX_COLS, o as decodeRange, r as MAX_ROWS, s as encodeCell } from "./colors-B8Nf_xTx-DHEn1kXs.js";
import { n as isoDate, r as parseIsoDate, t as cellText } from "./cells-CrMF8h_t-BW7We3MH.js";
//#region node_modules/javascript-excel/dist/sheet-names-RoFkpk_R.js
/**
* XML text helpers for the writer.
*
* Two escapings:
* - `xstring` for SpreadsheetML text that is an ST_Xstring (cell text, shared
*   strings, formulas): characters XML 1.0 cannot carry, and CR (which XML
*   parsers normalise to LF), are written as `_xHHHH_`. Text that already
*   contains a literal `_xHHHH_` is protected as `_x005F_xHHHH_`
*   (ECMA-376 Part 1, §22.9.2.19).
* - `xmlText` / `xmlAttr` for ordinary XML (document properties, sheet names):
*   only the markup characters are escaped, and characters XML 1.0 cannot
*   carry are dropped, because those parts have no escape convention.
*/
var INVALID_XML_CHAR = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\uFFFE\uFFFF]|[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/g;
var NEEDS_XSTRING = /[\u0000-\u0008\u000B-\u001F\uD800-\uDFFF\uFFFE\uFFFF]|_x[0-9A-Fa-f]{4}_/;
var MARKUP_TEXT = /[&<>]/g;
var MARKUP_ATTR = /[&<>"\t\n\r]/g;
var ENTITY = {
	"&": "&amp;",
	"<": "&lt;",
	">": "&gt;",
	"\"": "&quot;",
	"	": "&#9;",
	"\n": "&#10;",
	"\r": "&#13;"
};
var entity = (c) => ENTITY[c];
var hex4 = (code) => code.toString(16).toUpperCase().padStart(4, "0");
/** Applies the ST_Xstring encoding (no markup escaping). */
function encodeXstring(s) {
	if (!NEEDS_XSTRING.test(s)) return s;
	let out = s.replace(/_(?=x[0-9A-Fa-f]{4}_)/g, "_x005F_");
	out = out.replace(/\r/g, "_x000D_");
	out = out.replace(INVALID_XML_CHAR, (c) => `_x${hex4(c.charCodeAt(0))}_`);
	return out;
}
/** ST_Xstring text content: `_xHHHH_` encoding, then markup escaping. */
function xstring(s) {
	return encodeXstring(s).replace(MARKUP_TEXT, entity);
}
/** Plain XML text content. Characters XML 1.0 cannot carry are dropped. */
function xmlText(s) {
	return s.replace(INVALID_XML_CHAR, "").replace(MARKUP_TEXT, entity);
}
/** Plain XML attribute value. Characters XML 1.0 cannot carry are dropped. */
function xmlAttr(s) {
	return s.replace(INVALID_XML_CHAR, "").replace(MARKUP_ATTR, entity);
}
/** True when text needs `xml:space="preserve"` to keep its whitespace. */
var WS = /\s/;
function needsPreserve(s) {
	return s.length > 0 && (WS.test(s[0]) || WS.test(s[s.length - 1]) || s.includes("\n") || s.includes("	"));
}
var XML_DECL = "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n";
/**
* Formats a number for `<v>` and numeric attributes: shortest round-trip form,
* which is valid xsd:double lexical form. -0 is written as 0.
*/
function num(n) {
	return Object.is(n, -0) ? "0" : String(n);
}
/** Copies `b`'s defined fields over a copy of `a`. */
function mergeFields(a, b) {
	const out = { ...a };
	for (const key of Object.keys(b)) {
		const v = b[key];
		if (v !== void 0) out[key] = v;
	}
	return out;
}
var SIDES = [
	"left",
	"right",
	"top",
	"bottom",
	"diagonal"
];
function mergeBorder(a, b) {
	const out = { ...a };
	for (const side of SIDES) {
		const next = b[side];
		if (next) out[side] = mergeFields(a?.[side], next);
	}
	if (b.diagonalUp !== void 0) out.diagonalUp = b.diagonalUp;
	if (b.diagonalDown !== void 0) out.diagonalDown = b.diagonalDown;
	return out;
}
/**
* Deep-merges styles, later ones winning field by field. `font`, `alignment`,
* `protection` and each `border` side merge by field; `fill` and `numFmt`
* replace as a whole. `undefined` layers and `undefined` fields are skipped.
* The inputs are not modified.
*/
function mergeStyles(...styles) {
	const out = {};
	for (const s of styles) {
		if (!s) continue;
		if (s.font) out.font = mergeFields(out.font, s.font);
		if (s.alignment) out.alignment = mergeFields(out.alignment, s.alignment);
		if (s.protection) out.protection = mergeFields(out.protection, s.protection);
		if (s.border) out.border = mergeBorder(out.border, s.border);
		if (s.fill !== void 0) out.fill = s.fill;
		if (s.numFmt !== void 0) out.numFmt = s.numFmt;
	}
	return out;
}
/**
* The OPC package: which parts exist, their content types and the
* relationships between them.
*
* Parts register themselves here instead of being hard-coded into
* [Content_Types].xml and the .rels files, so later features (comments,
* drawings and images, tables, preserved unknown parts) can add parts and
* relationships without touching the existing ones.
*/
var NS_CONTENT_TYPES = "http://schemas.openxmlformats.org/package/2006/content-types";
var NS_PKG_REL = "http://schemas.openxmlformats.org/package/2006/relationships";
var REL = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
var CT = "application/vnd.openxmlformats-officedocument";
var REL_TYPE = {
	officeDocument: `${REL}/officeDocument`,
	coreProperties: "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties",
	extendedProperties: `${REL}/extended-properties`,
	customProperties: `${REL}/custom-properties`,
	worksheet: `${REL}/worksheet`,
	theme: `${REL}/theme`,
	styles: `${REL}/styles`,
	sharedStrings: `${REL}/sharedStrings`,
	hyperlink: `${REL}/hyperlink`
};
/** Content types used by the writer. */
var CONTENT_TYPE = {
	relationships: "application/vnd.openxmlformats-package.relationships+xml",
	xml: "application/xml",
	workbook: `${CT}.spreadsheetml.sheet.main+xml`,
	worksheet: `${CT}.spreadsheetml.worksheet+xml`,
	theme: `${CT}.theme+xml`,
	styles: `${CT}.spreadsheetml.styles+xml`,
	sharedStrings: `${CT}.spreadsheetml.sharedStrings+xml`,
	coreProperties: "application/vnd.openxmlformats-package.core-properties+xml",
	extendedProperties: `${CT}.extended-properties+xml`,
	customProperties: `${CT}.custom-properties+xml`
};
/** One .rels part. Ids are allocated in order (rId1, rId2, ...); an identical relationship is reused. */
var Rels = class {
	rels = [];
	add(type, target, external = false) {
		const found = this.rels.find((r) => r.type === type && r.target === target && r.external === external);
		if (found) return found.id;
		const id = `rId${this.rels.length + 1}`;
		this.rels.push({
			id,
			type,
			target,
			external
		});
		return id;
	}
	get size() {
		return this.rels.length;
	}
	/** The .rels XML, or undefined when there are no relationships. */
	xml() {
		if (this.rels.length === 0) return void 0;
		let x = `${XML_DECL}<Relationships xmlns="${NS_PKG_REL}">`;
		for (const r of this.rels) x += `<Relationship Id="${r.id}" Type="${r.type}" Target="${xmlAttr(r.target)}"${r.external ? " TargetMode=\"External\"" : ""}/>`;
		return `${x}</Relationships>`;
	}
};
/** Content types plus the package-level and workbook-level relationships. */
var PackageParts = class {
	defaults = /* @__PURE__ */ new Map([["rels", CONTENT_TYPE.relationships], ["xml", CONTENT_TYPE.xml]]);
	overrides = /* @__PURE__ */ new Map();
	/** _rels/.rels */
	root = new Rels();
	/** xl/_rels/workbook.xml.rels */
	workbook = new Rels();
	/** A content type for every part with this extension (e.g. 'png' for images). */
	addDefault(extension, contentType) {
		this.defaults.set(extension.toLowerCase(), contentType);
	}
	/** A content type for one part, by its package path without a leading '/' ('xl/styles.xml'). */
	addOverride(partName, contentType) {
		this.overrides.set(`/${partName}`, contentType);
	}
	contentTypesXml() {
		let x = `${XML_DECL}<Types xmlns="${NS_CONTENT_TYPES}">`;
		for (const [ext, ct] of this.defaults) x += `<Default Extension="${xmlAttr(ext)}" ContentType="${xmlAttr(ct)}"/>`;
		for (const [part, ct] of this.overrides) x += `<Override PartName="${xmlAttr(part)}" ContentType="${xmlAttr(ct)}"/>`;
		return `${x}</Types>`;
	}
};
/** Auto width bounds and padding, in characters. The 60 maximum is a readability choice, not a measurement. */
var AUTO_WIDTH = {
	min: 8.43,
	max: 60,
	padding: 2
};
/** Characters (as Excel's UI shows them) to the file's `width` (ECMA-376 §18.3.1.13). */
function charsToFileWidth(chars) {
	if (chars <= 0) return 0;
	return Math.trunc((chars * 7 + 5) / 7 * 256) / 256;
}
/** Pixels at 96 dpi to characters (ECMA-376 §18.3.1.13). */
function pixelsToChars(px) {
	return Math.max(0, Math.trunc((px - 5) / 7 * 100 + .5) / 100);
}
/** East Asian wide and fullwidth characters, and emoji, count as two. */
function isWide(cp) {
	return cp >= 4352 && cp <= 4447 || cp >= 11904 && cp <= 42191 || cp >= 44032 && cp <= 55203 || cp >= 63744 && cp <= 64255 || cp >= 65072 && cp <= 65103 || cp >= 65280 && cp <= 65376 || cp >= 65504 && cp <= 65510 || cp >= 127744 && cp <= 129791 || cp >= 131072 && cp <= 262141;
}
/** Estimated display width of text in characters: the widest line, wide characters counting two. */
function textWidth(s) {
	let max = 0;
	for (const line of s.split(/\r\n|\r|\n/)) {
		let w = 0;
		for (const ch of line) w += isWide(ch.codePointAt(0)) ? 2 : 1;
		if (w > max) max = w;
	}
	return max;
}
function sheetError(sheet, path, value, why, code = "INVALID_SHEET_PROPERTY") {
	return new ValidationError(code, `Sheet ${sheet}: ${path} ${why}.`, { details: {
		sheet,
		path,
		value
	} });
}
function checkNumber(sheet, path, v, min, max, integer = false) {
	if (v === void 0) return void 0;
	if (typeof v !== "number" || !Number.isFinite(v) || v < min || v > max || integer && !Number.isInteger(v)) throw sheetError(sheet, path, v, `must be ${integer ? "an integer" : "a number"} from ${min} to ${max}`);
	return v;
}
function checkBool(sheet, path, v) {
	if (v === void 0) return void 0;
	if (typeof v !== "boolean") throw sheetError(sheet, path, v, "must be a boolean");
	return v;
}
function checkRange(sheet, path, v) {
	try {
		return decodeRange(v);
	} catch {
		throw sheetError(sheet, path, v, "must be an A1 range such as 'A1:C3'", "INVALID_REF");
	}
}
function checkCellRef(sheet, path, v) {
	try {
		return encodeCell(decodeCell(v));
	} catch {
		throw sheetError(sheet, path, v, "must be an A1 cell reference", "INVALID_REF");
	}
}
var absRange = (r) => {
	const a = `$${encodeCol(r.start.col)}$${r.start.row + 1}`;
	const b = `$${encodeCol(r.end.col)}$${r.end.row + 1}`;
	return a === b ? a : `${a}:${b}`;
};
var plainRange = (r) => {
	const a = encodeCell(r.start);
	const b = encodeCell(r.end);
	return a === b ? a : `${a}:${b}`;
};
/** A sheet name as it appears in a formula reference: always quoted, quotes doubled. */
function quoteSheet(name) {
	return `'${name.replace(/'/g, "''")}'`;
}
/** Validated sheet features. Column widths marked 'auto' are measured during the cell scan. */
var SheetFeatures = class {
	name;
	autoCols = /* @__PURE__ */ new Map();
	cols = [];
	/** Row attributes (without r) for rows with properties. */
	rowAttrs = /* @__PURE__ */ new Map();
	maxPropRow = -1;
	defaultColStyle;
	defaultColFileWidth;
	maxOutlineCol = 0;
	maxOutlineRow = 0;
	defaultRowHeight;
	defaultColWidthChars;
	merges = [];
	autoFilter;
	sheetPr;
	views;
	print;
	builtinNames = [];
	constructor(sheet, index, tabSelected, styles) {
		const name = sheet.name;
		this.name = name;
		this.defaultColWidthChars = checkNumber(name, "defaultColWidth", sheet.defaultColWidth, 0, 255);
		this.defaultRowHeight = checkNumber(name, "defaultRowHeight", sheet.defaultRowHeight, 0, 409);
		this.defaultColFileWidth = charsToFileWidth(this.defaultColWidthChars ?? 8.43);
		this.defaultColStyle = sheet.defaultStyle ? styles.xfFor([sheet.defaultStyle], false, { sheet: name }) : 0;
		const colProps = sheet.colProps;
		if (colProps !== void 0) {
			if (!Array.isArray(colProps)) throw sheetError(name, "colProps", colProps, "must be an array");
			if (colProps.length > 16384) throw sheetError(name, "colProps", colProps.length, `has more than ${MAX_COLS} entries`, "OUT_OF_BOUNDS");
			for (let c = 0; c < colProps.length; c++) {
				const p = colProps[c];
				if (p === void 0 || p === null) continue;
				const path = `colProps[${c}]`;
				if (typeof p !== "object") throw sheetError(name, path, p, "must be an object");
				const width = p.width;
				if (width !== void 0) this.checkWidth(`${path}.width`, width);
				if (width === "auto") this.autoCols.set(c, 0);
				const outlineLevel = checkNumber(name, `${path}.outlineLevel`, p.outlineLevel, 0, 7, true) ?? 0;
				this.maxOutlineCol = Math.max(this.maxOutlineCol, outlineLevel);
				const style = p.style ? styles.xfFor([sheet.defaultStyle, p.style], false, {
					sheet: name,
					ref: `${encodeCol(c)}:${encodeCol(c)}`
				}) : this.defaultColStyle;
				this.cols.push({
					col: c,
					width,
					spec: {
						style,
						hidden: checkBool(name, `${path}.hidden`, p.hidden) === true,
						outlineLevel,
						collapsed: checkBool(name, `${path}.collapsed`, p.collapsed) === true
					}
				});
			}
		}
		const rowProps = sheet.rowProps;
		if (rowProps !== void 0) {
			if (!Array.isArray(rowProps)) throw sheetError(name, "rowProps", rowProps, "must be an array");
			for (let r = 0; r < rowProps.length; r++) {
				const p = rowProps[r];
				if (p === void 0 || p === null) continue;
				const path = `rowProps[${r}]`;
				if (r >= 1048576) throw sheetError(name, path, r, `is beyond row ${MAX_ROWS}`, "OUT_OF_BOUNDS");
				if (typeof p !== "object") throw sheetError(name, path, p, "must be an object");
				let attrs = "";
				if (p.style) attrs += ` s="${styles.xfFor([sheet.defaultStyle, p.style], false, {
					sheet: name,
					ref: `${r + 1}:${r + 1}`
				})}" customFormat="1"`;
				const height = checkNumber(name, `${path}.height`, p.height, 0, 409);
				if (height !== void 0) attrs += ` ht="${num(height)}" customHeight="1"`;
				if (checkBool(name, `${path}.hidden`, p.hidden) || height === 0) attrs += " hidden=\"1\"";
				const level = checkNumber(name, `${path}.outlineLevel`, p.outlineLevel, 0, 7, true);
				if (level) {
					attrs += ` outlineLevel="${level}"`;
					this.maxOutlineRow = Math.max(this.maxOutlineRow, level);
				}
				if (checkBool(name, `${path}.collapsed`, p.collapsed)) attrs += " collapsed=\"1\"";
				if (attrs) {
					this.rowAttrs.set(r, attrs);
					this.maxPropRow = r;
				}
			}
		}
		if (sheet.merges !== void 0) {
			if (!Array.isArray(sheet.merges)) throw sheetError(name, "merges", sheet.merges, "must be an array of A1 ranges");
			const ranges = sheet.merges.map((m, i) => ({
				r: checkRange(name, `merges[${i}]`, m),
				i
			}));
			const sorted = [...ranges].sort((a, b) => a.r.start.row - b.r.start.row);
			for (let i = 0; i < sorted.length; i++) {
				const a = sorted[i].r;
				for (let j = i + 1; j < sorted.length; j++) {
					const b = sorted[j].r;
					if (b.start.row > a.end.row) break;
					if (b.start.col <= a.end.col && b.end.col >= a.start.col) throw new ValidationError("OVERLAPPING_MERGE", `Sheet ${name}: merges ${plainRange(a)} and ${plainRange(b)} overlap.`, { details: {
						sheet: name,
						merges: [plainRange(a), plainRange(b)]
					} });
				}
			}
			for (const { r } of ranges) {
				if (r.start.row === r.end.row && r.start.col === r.end.col) continue;
				this.merges.push(plainRange(r));
			}
		}
		if (sheet.autoFilter !== void 0) {
			const r = checkRange(name, "autoFilter", sheet.autoFilter);
			this.autoFilter = plainRange(r);
			this.builtinNames.push({
				name: "_xlnm._FilterDatabase",
				ref: `${quoteSheet(name)}!${absRange(r)}`,
				sheet: index,
				hidden: true
			});
		}
		let sheetPr = "";
		if (sheet.tabColor !== void 0) sheetPr += `<tabColor${styles.colorAttrs("tabColor", sheet.tabColor, { sheet: name })}/>`;
		if (sheet.print?.fitTo !== void 0) sheetPr += "<pageSetUpPr fitToPage=\"1\"/>";
		this.sheetPr = sheetPr ? `<sheetPr>${sheetPr}</sheetPr>` : "";
		this.views = this.viewXml(sheet.view, tabSelected);
		this.print = this.printXml(sheet.print, index);
	}
	checkWidth(path, w) {
		if (w === "auto") return;
		if (typeof w === "number") {
			checkNumber(this.name, path, w, 0, 255);
			return;
		}
		if (typeof w === "object" && w !== null && "wch" in w) {
			checkNumber(this.name, `${path}.wch`, w.wch, 0, 255);
			return;
		}
		if (typeof w === "object" && w !== null && "wpx" in w) {
			checkNumber(this.name, `${path}.wpx`, w.wpx, 0, 1790);
			return;
		}
		throw sheetError(this.name, path, w, "must be a number of characters, { wch }, { wpx } or 'auto'");
	}
	/** Records a cell's text width for 'auto' columns. */
	measure(col, text) {
		const cur = this.autoCols.get(col);
		if (cur === void 0) return;
		const w = textWidth(text);
		if (w > cur) this.autoCols.set(col, w);
	}
	viewXml(view, tabSelected) {
		const name = this.name;
		let attrs = tabSelected ? " tabSelected=\"1\"" : "";
		let inner = "";
		if (view !== void 0) {
			if (typeof view !== "object" || view === null) throw sheetError(name, "view", view, "must be an object");
			if (checkBool(name, "view.showGridLines", view.showGridLines) === false) attrs += " showGridLines=\"0\"";
			if (checkBool(name, "view.showRowColHeaders", view.showRowColHeaders) === false) attrs += " showRowColHeaders=\"0\"";
			if (checkBool(name, "view.rightToLeft", view.rightToLeft)) attrs += " rightToLeft=\"1\"";
			const zoom = checkNumber(name, "view.zoom", view.zoom, 10, 400, true);
			if (zoom !== void 0 && zoom !== 100) attrs += ` zoomScale="${zoom}" zoomScaleNormal="${zoom}"`;
			const activeCell = view.activeCell === void 0 ? void 0 : checkCellRef(name, "view.activeCell", view.activeCell);
			const selection = view.selection === void 0 ? void 0 : plainRange(checkRange(name, "view.selection", view.selection));
			const rows = checkNumber(name, "view.freeze.rows", view.freeze?.rows, 0, 1048575, true) ?? 0;
			const cols = checkNumber(name, "view.freeze.cols", view.freeze?.cols, 0, 16383, true) ?? 0;
			if (view.freeze !== void 0 && (typeof view.freeze !== "object" || view.freeze === null)) throw sheetError(name, "view.freeze", view.freeze, "must be { rows?, cols? }");
			if (rows > 0 || cols > 0) {
				const topLeft = encodeCell({
					row: rows,
					col: cols
				});
				const pane = rows > 0 && cols > 0 ? "bottomRight" : rows > 0 ? "bottomLeft" : "topRight";
				inner += `<pane${cols > 0 ? ` xSplit="${cols}"` : ""}${rows > 0 ? ` ySplit="${rows}"` : ""} topLeftCell="${topLeft}" activePane="${pane}" state="frozen"/>`;
				const ac = activeCell ?? topLeft;
				inner += `<selection pane="${pane}" activeCell="${ac}" sqref="${selection ?? ac}"/>`;
			} else if (activeCell !== void 0 || selection !== void 0) {
				const ac = activeCell ?? selection.split(":")[0];
				inner += `<selection activeCell="${ac}" sqref="${selection ?? ac}"/>`;
			}
		}
		attrs += " workbookViewId=\"0\"";
		return `<sheetViews><sheetView${attrs}${inner ? `>${inner}</sheetView>` : "/>"}</sheetViews>`;
	}
	printXml(print, index) {
		const name = this.name;
		const out = {
			options: "",
			margins: "",
			setup: "",
			headerFooter: ""
		};
		const p = print ?? {};
		if (typeof p !== "object" || p === null) throw sheetError(name, "print", print, "must be an object");
		let options = "";
		if (checkBool(name, "print.center.horizontal", p.center?.horizontal)) options += " horizontalCentered=\"1\"";
		if (checkBool(name, "print.center.vertical", p.center?.vertical)) options += " verticalCentered=\"1\"";
		if (checkBool(name, "print.headings", p.headings)) options += " headings=\"1\"";
		if (checkBool(name, "print.gridLines", p.gridLines)) options += " gridLines=\"1\"";
		if (options) out.options = `<printOptions${options}/>`;
		const m = {
			left: .7,
			right: .7,
			top: .75,
			bottom: .75,
			header: .3,
			footer: .3
		};
		for (const k of Object.keys(m)) {
			const v = checkNumber(name, `print.margins.${k}`, p.margins?.[k], 0, 49);
			if (v !== void 0) m[k] = v;
		}
		out.margins = `<pageMargins left="${num(m.left)}" right="${num(m.right)}" top="${num(m.top)}" bottom="${num(m.bottom)}" header="${num(m.header)}" footer="${num(m.footer)}"/>`;
		let setup = "";
		const paper = checkNumber(name, "print.paperSize", p.paperSize, 1, 255, true);
		if (paper !== void 0) setup += ` paperSize="${paper}"`;
		const scale = checkNumber(name, "print.scale", p.scale, 10, 400, true);
		if (scale !== void 0) setup += ` scale="${scale}"`;
		if (p.fitTo !== void 0) {
			if (typeof p.fitTo !== "object" || p.fitTo === null) throw sheetError(name, "print.fitTo", p.fitTo, "must be { width?, height? }");
			const w = checkNumber(name, "print.fitTo.width", p.fitTo.width, 0, 32767, true) ?? 0;
			const h = checkNumber(name, "print.fitTo.height", p.fitTo.height, 0, 32767, true) ?? 0;
			setup += ` fitToWidth="${w}" fitToHeight="${h}"`;
		}
		if (p.orientation !== void 0) {
			if (p.orientation !== "portrait" && p.orientation !== "landscape") throw sheetError(name, "print.orientation", p.orientation, "must be 'portrait' or 'landscape'");
			setup += ` orientation="${p.orientation}"`;
		}
		if (setup) out.setup = `<pageSetup${setup}/>`;
		const hf = (key, part) => {
			const v = p[key]?.[part];
			if (v === void 0) return "";
			if (typeof v !== "string") throw sheetError(name, `print.${key}.${part}`, v, "must be a string");
			const tag = `${part}${key === "header" ? "Header" : "Footer"}`;
			return `<${tag}>${xstring(v)}</${tag}>`;
		};
		const parts = [
			hf("header", "odd"),
			hf("footer", "odd"),
			hf("header", "even"),
			hf("footer", "even"),
			hf("header", "first"),
			hf("footer", "first")
		];
		if (parts.some(Boolean)) out.headerFooter = `<headerFooter${parts[2] || parts[3] ? " differentOddEven=\"1\"" : ""}${parts[4] || parts[5] ? " differentFirst=\"1\"" : ""}>${parts.join("")}</headerFooter>`;
		if (p.printArea !== void 0) {
			const r = checkRange(name, "print.printArea", p.printArea);
			this.builtinNames.push({
				name: "_xlnm.Print_Area",
				ref: `${quoteSheet(name)}!${absRange(r)}`,
				sheet: index,
				hidden: false
			});
		}
		if (p.printTitles !== void 0) {
			const refs = [];
			const t = p.printTitles;
			if (typeof t !== "object" || t === null) throw sheetError(name, "print.printTitles", t, "must be { rows?, cols? }");
			if (t.cols !== void 0) {
				const m2 = typeof t.cols === "string" ? /^\$?([A-Za-z]{1,3}):\$?([A-Za-z]{1,3})$/.exec(t.cols) : null;
				if (!m2) throw sheetError(name, "print.printTitles.cols", t.cols, "must be a column range such as 'A:B'", "INVALID_REF");
				const [a, b] = [decodeCol(m2[1]), decodeCol(m2[2])].sort((x, y) => x - y);
				refs.push(`${quoteSheet(name)}!$${encodeCol(a)}:$${encodeCol(b)}`);
			}
			if (t.rows !== void 0) {
				const m2 = typeof t.rows === "string" ? /^\$?([1-9]\d{0,6}):\$?([1-9]\d{0,6})$/.exec(t.rows) : null;
				const [a, b] = m2 ? [Number(m2[1]), Number(m2[2])].sort((x, y) => x - y) : [0, 0];
				if (!m2 || b > 1048576) throw sheetError(name, "print.printTitles.rows", t.rows, "must be a row range such as '1:2'", "INVALID_REF");
				refs.push(`${quoteSheet(name)}!$${a}:$${b}`);
			}
			if (refs.length) this.builtinNames.push({
				name: "_xlnm.Print_Titles",
				ref: refs.join(","),
				sheet: index,
				hidden: false
			});
		}
		return out;
	}
	get sheetPrXml() {
		return this.sheetPr;
	}
	get sheetViewsXml() {
		return this.views;
	}
	get sheetFormatPrXml() {
		let x = "<sheetFormatPr";
		if (this.defaultColWidthChars !== void 0) x += ` defaultColWidth="${num(charsToFileWidth(this.defaultColWidthChars))}"`;
		x += ` defaultRowHeight="${num(this.defaultRowHeight ?? 15)}"`;
		if (this.defaultRowHeight !== void 0) x += " customHeight=\"1\"";
		if (this.maxOutlineRow) x += ` outlineLevelRow="${this.maxOutlineRow}"`;
		if (this.maxOutlineCol) x += ` outlineLevelCol="${this.maxOutlineCol}"`;
		return `${x}/>`;
	}
	/** <cols>, after the cell scan (auto widths are known then). Consecutive identical columns share one <col>. */
	colsXml() {
		const specs = [];
		const defaultSpec = () => ({
			width: this.defaultColFileWidth,
			custom: false,
			bestFit: false,
			style: this.defaultColStyle,
			hidden: false,
			outlineLevel: 0,
			collapsed: false
		});
		let next = 0;
		const fillDefault = (until) => {
			if (this.defaultColStyle !== 0 && until > next) specs.push({
				min: next,
				max: until - 1,
				spec: defaultSpec()
			});
		};
		for (const { col, width, spec } of this.cols) {
			fillDefault(col);
			let fileWidth = this.defaultColFileWidth;
			let custom = false;
			let bestFit = false;
			if (width === "auto") {
				fileWidth = charsToFileWidth(Math.min(AUTO_WIDTH.max, Math.max(AUTO_WIDTH.min, (this.autoCols.get(col) ?? 0) + AUTO_WIDTH.padding)));
				custom = true;
				bestFit = true;
			} else if (width !== void 0) {
				fileWidth = charsToFileWidth(typeof width === "number" ? width : "wch" in width ? width.wch : pixelsToChars(width.wpx));
				custom = true;
			}
			const hidden = spec.hidden || custom && fileWidth === 0;
			specs.push({
				min: col,
				max: col,
				spec: {
					...spec,
					hidden,
					width: fileWidth,
					custom,
					bestFit
				}
			});
			next = col + 1;
		}
		fillDefault(MAX_COLS);
		if (specs.length === 0) return "";
		const merged = [];
		for (const s of specs) {
			const last = merged[merged.length - 1];
			if (last && last.max + 1 === s.min && JSON.stringify(last.spec) === JSON.stringify(s.spec)) last.max = s.max;
			else merged.push({ ...s });
		}
		let x = "<cols>";
		for (const { min, max, spec } of merged) {
			x += `<col min="${min + 1}" max="${max + 1}" width="${num(spec.width)}"`;
			if (spec.style) x += ` style="${spec.style}"`;
			if (spec.hidden) x += " hidden=\"1\"";
			if (spec.bestFit) x += " bestFit=\"1\"";
			if (spec.custom) x += " customWidth=\"1\"";
			if (spec.outlineLevel) x += ` outlineLevel="${spec.outlineLevel}"`;
			if (spec.collapsed) x += " collapsed=\"1\"";
			x += "/>";
		}
		return `${x}</cols>`;
	}
	/** Everything after <sheetData>, in schema order. */
	afterDataXml(links) {
		let x = "";
		if (this.autoFilter) x += `<autoFilter ref="${this.autoFilter}"/>`;
		if (this.merges.length) x += `<mergeCells count="${this.merges.length}">${this.merges.map((m) => `<mergeCell ref="${m}"/>`).join("")}</mergeCells>`;
		x += links.xml();
		x += this.print.options + this.print.margins + this.print.setup + this.print.headerFooter;
		return x;
	}
};
/** Default hyperlink scheme allowlist (§8, §12 Q16). */
var DEFAULT_HYPERLINK_SCHEMES = [
	"http",
	"https",
	"mailto"
];
/** Normalises the `hyperlinkSchemes` option. */
function hyperlinkSchemes(option) {
	if (option === void 0) return new Set(DEFAULT_HYPERLINK_SCHEMES);
	if (!Array.isArray(option) || option.some((s) => typeof s !== "string" || !/^[A-Za-z][A-Za-z0-9+.-]*:?$/.test(s))) throw new ValidationError("INVALID_HYPERLINK", "hyperlinkSchemes must be an array of URL scheme names such as 'https'.", { details: { value: option } });
	return new Set(option.map((s) => s.toLowerCase().replace(/:$/, "")));
}
/**
* The hyperlinks of one sheet. External targets are added to the sheet's
* relationships (`rels`), which later sheet-level parts (comments, drawings)
* share.
*/
var SheetLinks = class {
	sheet;
	schemes;
	rels;
	items = [];
	constructor(sheet, schemes, rels) {
		this.sheet = sheet;
		this.schemes = schemes;
		this.rels = rels;
	}
	add(ref, link) {
		if (link === void 0) return;
		const fail = (why) => {
			throw new ValidationError("INVALID_HYPERLINK", `Hyperlink in ${this.sheet}!${ref}: ${why}.`, { details: {
				sheet: this.sheet,
				ref,
				hyperlink: link
			} });
		};
		const obj = typeof link === "string" ? { target: link } : link;
		if (typeof obj !== "object" || obj === null) return fail("expected a URL string, { target } or { location }");
		const tooltip = obj.tooltip;
		if (tooltip !== void 0 && typeof tooltip !== "string") fail("tooltip must be a string");
		const tip = tooltip ? ` tooltip="${xmlAttr(tooltip)}"` : "";
		if ("location" in obj && obj.location !== void 0) {
			if (typeof obj.location !== "string" || obj.location.length === 0) fail("location must be a non-empty string");
			this.items.push(`<hyperlink ref="${ref}" location="${xmlAttr(obj.location)}"${tip}/>`);
			return;
		}
		const target = obj.target;
		if (typeof target !== "string" || target.length === 0) return fail("target must be a non-empty URL");
		if (/[\u0000-\u001F\u007F]/.test(target)) fail("the URL contains control characters");
		const scheme = /^([A-Za-z][A-Za-z0-9+.-]*):/.exec(target)?.[1]?.toLowerCase();
		if (!scheme) fail(`the URL has no scheme; allowed schemes: ${[...this.schemes].join(", ")}`);
		if (!this.schemes.has(scheme)) fail(`scheme '${scheme}:' is not allowed (allowed: ${[...this.schemes].join(", ")}; see WriteOptions.hyperlinkSchemes)`);
		const id = this.rels.add(REL_TYPE.hyperlink, target, true);
		this.items.push(`<hyperlink ref="${ref}" r:id="${id}"${tip}/>`);
	}
	xml() {
		return this.items.length ? `<hyperlinks>${this.items.join("")}</hyperlinks>` : "";
	}
};
/** The hyperlink of a cell input, if any. */
function hyperlinkOf(input) {
	if (typeof input !== "object" || input === null || input instanceof Date) return void 0;
	return input.hyperlink;
}
var FORBIDDEN = /[\\/?*[\]:]/;
var FORBIDDEN_ALL = /[\\/?*[\]:]/g;
var MAX_LENGTH = 31;
/** Length in code points, as Excel counts sheet names (a surrogate pair is one). */
function codePoints(s) {
	let n = 0;
	for (const _ of s) n++;
	return n;
}
/** Returns null when `name` is a valid sheet name, or the reason it is not. */
function validateSheetName(name) {
	if (typeof name !== "string" || name.length === 0) return "empty";
	if (codePoints(name) > MAX_LENGTH) return "too-long";
	if (FORBIDDEN.test(name)) return "forbidden-char";
	if (name.startsWith("'") || name.endsWith("'")) return "apostrophe";
	if (name.toLowerCase() === "history") return "reserved";
	return null;
}
/**
* Makes any string a valid sheet name: forbidden characters become '_',
* leading and trailing apostrophes are removed, the result is cut to 31
* code points (never splitting a surrogate pair), and an empty or reserved
* result ('History' in any case) becomes 'Sheet'. Uniqueness is the caller's job.
*/
function sanitizeSheetName(name) {
	let s = String(name ?? "").replace(FORBIDDEN_ALL, "_").replace(/^'+|'+$/g, "");
	if (codePoints(s) > MAX_LENGTH) s = Array.from(s).slice(0, MAX_LENGTH).join("").replace(/'+$/, "");
	return s.length === 0 || s.toLowerCase() === "history" ? "Sheet" : s;
}
//#endregion
//#region node_modules/javascript-excel/dist/write-DFz-h8gz.js
var SIG_LOCAL = 67324752;
var SIG_CENTRAL = 33639248;
var SIG_EOCD = 101010256;
var FLAG_UTF8 = 2048;
var MAX_ENTRIES = 65534;
function zip64Required(what) {
	return new ValidationError("ZIP64_REQUIRED", `The archive needs zip64 (${what}), which the writer does not produce.`);
}
function isAscii(s) {
	for (let i = 0; i < s.length; i++) if (s.charCodeAt(i) > 127) return false;
	return true;
}
function toChunks(data) {
	if (typeof data === "string") return [encodeUtf8(data)];
	if (data instanceof Uint8Array) return [data];
	return data;
}
/** Writes the entries, in order, into one zip archive. */
async function writeZip(entries, options = {}) {
	const codec = options.codec ?? nativeCodec;
	const defaultModified = options.modified ?? /* @__PURE__ */ new Date();
	const seen = /* @__PURE__ */ new Set();
	const written = [];
	let offset = 0;
	for await (const entry of entries) {
		throwIfAborted(options.signal);
		const { name } = entry;
		if (name.length === 0 || name.startsWith("/") || name.includes("\0") || name.includes("\\")) throw new Error(`Invalid zip entry name: ${JSON.stringify(name)}`);
		if (seen.has(name)) throw new Error(`Duplicate zip entry name: ${name}`);
		seen.add(name);
		if (written.length >= MAX_ENTRIES) throw zip64Required("more than 65,534 entries");
		const nameBytes = encodeUtf8(name);
		if (nameBytes.length > 65535) throw new Error(`Zip entry name too long: ${name.slice(0, 40)}...`);
		let size = 0;
		let crc = 0;
		let kept = [];
		async function* tap(src) {
			for await (const chunk of src) {
				size += chunk.length;
				if (size > 4294967294) throw zip64Required(`entry ${name} over 4 GiB`);
				crc = crc32(chunk, crc);
				if (kept) {
					if (size <= 65536) kept.push(chunk);
					else kept = void 0;
				}
				yield chunk;
			}
		}
		const compression = entry.compression ?? options.compression ?? "deflate";
		let method;
		let data;
		if (compression === "store") {
			const parts = [];
			for await (const chunk of tap(toChunks(entry.data))) parts.push(chunk);
			method = 0;
			data = concatBytes(parts);
		} else {
			const deflated = await codec.deflateRaw(tap(toChunks(entry.data)), options.signal);
			if (kept && deflated.length >= size) {
				method = 0;
				data = concatBytes(kept);
			} else {
				method = 8;
				data = deflated;
			}
		}
		const { time, date } = toDosDateTime(entry.modified ?? defaultModified);
		const flags = isAscii(name) ? 0 : FLAG_UTF8;
		written.push({
			nameBytes,
			flags,
			method,
			crc,
			size,
			data,
			time,
			date,
			offset
		});
		offset += 30 + nameBytes.length + data.length;
		if (offset > 4294967294) throw zip64Required("archive over 4 GiB");
	}
	const parts = [];
	for (const w of written) {
		const h = new ByteWriter(30 + w.nameBytes.length);
		h.u32(SIG_LOCAL);
		h.u16(w.method === 8 ? 20 : 10);
		h.u16(w.flags);
		h.u16(w.method);
		h.u16(w.time);
		h.u16(w.date);
		h.u32(w.crc);
		h.u32(w.data.length);
		h.u32(w.size);
		h.u16(w.nameBytes.length);
		h.u16(0);
		h.raw(w.nameBytes);
		parts.push(h.bytes, w.data);
	}
	const cdOffset = offset;
	let cdSize = 0;
	for (const w of written) {
		const c = new ByteWriter(46 + w.nameBytes.length);
		c.u32(SIG_CENTRAL);
		c.u16(20);
		c.u16(w.method === 8 ? 20 : 10);
		c.u16(w.flags);
		c.u16(w.method);
		c.u16(w.time);
		c.u16(w.date);
		c.u32(w.crc);
		c.u32(w.data.length);
		c.u32(w.size);
		c.u16(w.nameBytes.length);
		c.u16(0);
		c.u16(0);
		c.u16(0);
		c.u16(0);
		c.u32(0);
		c.u32(w.offset);
		c.raw(w.nameBytes);
		parts.push(c.bytes);
		cdSize += c.bytes.length;
	}
	if (cdOffset + cdSize > 4294967294) throw zip64Required("archive over 4 GiB");
	const e = new ByteWriter(22);
	e.u32(SIG_EOCD);
	e.u16(0);
	e.u16(0);
	e.u16(written.length);
	e.u16(written.length);
	e.u32(cdSize);
	e.u32(cdOffset);
	e.u16(0);
	parts.push(e.bytes);
	return concatBytes(parts);
}
/**
* workbook.xml, defined names, document properties and the default theme
* (docs/api.md §5.1). Content types and relationships are in package.ts.
*/
var NS_MAIN$2 = "http://schemas.openxmlformats.org/spreadsheetml/2006/main";
var NS_REL$1 = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
function workbookXml(w) {
	let x = `${XML_DECL}<workbook xmlns="${NS_MAIN$2}" xmlns:r="${NS_REL$1}">` + (w.date1904 ? "<workbookPr date1904=\"1\"/>" : "<workbookPr/>") + `<bookViews><workbookView${w.activeSheet > 0 ? ` activeTab="${w.activeSheet}"` : ""}/></bookViews><sheets>`;
	w.sheets.forEach((s, i) => {
		const state = s.state === "visible" ? "" : ` state="${s.state}"`;
		x += `<sheet name="${xmlAttr(s.name)}" sheetId="${i + 1}"${state} r:id="${s.relId}"/>`;
	});
	x += "</sheets>";
	if (w.definedNames) x += w.definedNames;
	if (w.fullCalcOnLoad) x += "<calcPr fullCalcOnLoad=\"1\"/>";
	return `${x}</workbook>`;
}
function propertyError(message, details) {
	return new ValidationError("INVALID_PROPERTY", message, { details });
}
/** W3CDTF timestamp without milliseconds, as Excel writes. */
function w3cdtf(d, field) {
	if (!(d instanceof Date) || !Number.isFinite(d.getTime())) throw propertyError(`Document property ${field} must be a valid Date.`, { property: field });
	return d.toISOString().replace(/\.\d{3}Z$/, "Z");
}
function optString(props, key) {
	const v = props[key];
	if (v === void 0) return void 0;
	if (typeof v !== "string") throw propertyError(`Document property ${key} must be a string.`, { property: key });
	return v;
}
function coreXml(props, now) {
	const el = (tag, key) => {
		const v = optString(props, key);
		return v === void 0 ? "" : `<${tag}>${xmlText(v)}</${tag}>`;
	};
	return `${XML_DECL}<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:dcmitype="http://purl.org/dc/dcmitype/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` + el("dc:title", "title") + el("dc:subject", "subject") + el("dc:creator", "creator") + el("cp:keywords", "keywords") + el("dc:description", "description") + el("cp:lastModifiedBy", "lastModifiedBy") + el("cp:category", "category") + `<dcterms:created xsi:type="dcterms:W3CDTF">${w3cdtf(props.created ?? now, "created")}</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">${w3cdtf(props.modified ?? now, "modified")}</dcterms:modified></cp:coreProperties>`;
}
function appXml(props) {
	const el = (tag, key, fallback) => {
		const v = optString(props, key) ?? fallback;
		return v === void 0 ? "" : `<${tag}>${xmlText(v)}</${tag}>`;
	};
	return `${XML_DECL}<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes">` + el("Application", "application", "javascript-excel") + el("Manager", "manager") + el("Company", "company") + "</Properties>";
}
/** FMTID_UserDefinedProperties, required on every custom property. */
var FMTID_USER = "{D5CDD505-2E9C-101B-9397-08002B2CF9AE}";
function customXml(custom) {
	const seen = /* @__PURE__ */ new Set();
	let x = `${XML_DECL}<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes">`;
	custom.forEach((p, i) => {
		if (typeof p?.name !== "string" || p.name.length === 0 || p.name.length > 255) throw propertyError("Custom property names must be 1 to 255 characters.", { index: i });
		const key = p.name.toLowerCase();
		if (seen.has(key)) throw propertyError(`Duplicate custom property ${p.name}.`, { property: p.name });
		seen.add(key);
		const v = p.value;
		let typed;
		if (typeof v === "string") typed = `<vt:lpwstr>${xmlText(v)}</vt:lpwstr>`;
		else if (typeof v === "boolean") typed = `<vt:bool>${v ? "true" : "false"}</vt:bool>`;
		else if (typeof v === "number") {
			if (!Number.isFinite(v)) throw propertyError(`Custom property ${p.name} must be a finite number.`, { property: p.name });
			typed = Number.isInteger(v) && v >= -2147483648 && v <= 2147483647 ? `<vt:i4>${v}</vt:i4>` : `<vt:r8>${num(v)}</vt:r8>`;
		} else if (v instanceof Date) typed = `<vt:filetime>${w3cdtf(v, p.name)}</vt:filetime>`;
		else throw propertyError(`Custom property ${p.name} has an unsupported value.`, { property: p.name });
		x += `<property fmtid="${FMTID_USER}" pid="${i + 2}" name="${xmlAttr(p.name)}">${typed}</property>`;
	});
	return `${x}</Properties>`;
}
/**
* A minimal, schema-complete DrawingML theme with the Office 2013–2022 colour
* scheme and Calibri / Calibri Light fonts, so `{ theme: n }` colours resolve
* to the colours users expect. The format scheme is the simplest valid one.
*/
var THEME_XML = `${XML_DECL}<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="Office Theme"><a:themeElements><a:clrScheme name="Office"><a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1><a:lt1><a:sysClr val="window" lastClr="FFFFFF"/></a:lt1><a:dk2><a:srgbClr val="44546A"/></a:dk2><a:lt2><a:srgbClr val="E7E6E6"/></a:lt2><a:accent1><a:srgbClr val="4472C4"/></a:accent1><a:accent2><a:srgbClr val="ED7D31"/></a:accent2><a:accent3><a:srgbClr val="A5A5A5"/></a:accent3><a:accent4><a:srgbClr val="FFC000"/></a:accent4><a:accent5><a:srgbClr val="5B9BD5"/></a:accent5><a:accent6><a:srgbClr val="70AD47"/></a:accent6><a:hlink><a:srgbClr val="0563C1"/></a:hlink><a:folHlink><a:srgbClr val="954F72"/></a:folHlink></a:clrScheme><a:fontScheme name="Office"><a:majorFont><a:latin typeface="Calibri Light"/><a:ea typeface=""/><a:cs typeface=""/></a:majorFont><a:minorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:minorFont></a:fontScheme><a:fmtScheme name="Office"><a:fillStyleLst>` + "<a:solidFill><a:schemeClr val=\"phClr\"/></a:solidFill>".repeat(3) + "</a:fillStyleLst><a:lnStyleLst><a:ln w=\"6350\"><a:solidFill><a:schemeClr val=\"phClr\"/></a:solidFill></a:ln><a:ln w=\"12700\"><a:solidFill><a:schemeClr val=\"phClr\"/></a:solidFill></a:ln><a:ln w=\"19050\"><a:solidFill><a:schemeClr val=\"phClr\"/></a:solidFill></a:ln></a:lnStyleLst><a:effectStyleLst>" + "<a:effectStyle><a:effectLst/></a:effectStyle>".repeat(3) + "</a:effectStyleLst><a:bgFillStyleLst>" + "<a:solidFill><a:schemeClr val=\"phClr\"/></a:solidFill>".repeat(3) + "</a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>";
function nameError(message, details) {
	return new ValidationError("INVALID_DEFINED_NAME", message, { details });
}
var NAME_RE = /^[\p{L}_\\][\p{L}\p{N}_.\\?]*$/u;
var A1_LIKE = /^\$?([A-Za-z]{1,3})\$?([0-9]+)$/;
var R1C1_LIKE = /^[Rr]([0-9]*)([Cc]([0-9]*))?$|^[Cc][0-9]*$/;
function isCellLike(name) {
	const m = A1_LIKE.exec(name);
	if (!m) return false;
	const letters = m[1].toUpperCase();
	let col = 0;
	for (const ch of letters) col = col * 26 + (ch.charCodeAt(0) - 64);
	const row = Number(m[2]);
	return col <= 16384 && row >= 1 && row <= 1048576;
}
/**
* Validates user defined names and adds the built-in ones the sheets imply
* (autofilter database, print area, print titles). Names are unique per scope,
* case-insensitively. Returns the <definedNames> element, or ''.
*/
function definedNamesXml(user, builtins, sheetCount) {
	const seen = /* @__PURE__ */ new Set();
	const items = [];
	const scopeKey = (name, sheet) => `${sheet ?? "wb"}\u0000${name.toLowerCase()}`;
	if (user !== void 0 && !Array.isArray(user)) throw nameError("definedNames must be an array.", {});
	(user ?? []).forEach((d, i) => {
		if (typeof d !== "object" || d === null) throw nameError(`definedNames[${i}] must be an object.`, { index: i });
		const { name } = d;
		if (typeof name !== "string" || name.length === 0 || name.length > 255 || !NAME_RE.test(name) || isCellLike(name) || R1C1_LIKE.test(name)) throw nameError(`Defined name ${JSON.stringify(name)} is not a valid Excel name (start with a letter, '_' or '\\'; letters, digits, '.', '_'; no spaces; not a cell reference).`, {
			index: i,
			name
		});
		if (name.toLowerCase().startsWith("_xlnm.")) throw nameError(`Defined name ${name} is reserved; set print.printArea, print.printTitles or autoFilter instead.`, {
			index: i,
			name
		});
		if (d.sheet !== void 0 && (!Number.isInteger(d.sheet) || d.sheet < 0 || d.sheet >= sheetCount)) throw nameError(`Defined name ${name}: sheet ${String(d.sheet)} is not a sheet index.`, {
			index: i,
			name,
			sheet: d.sheet
		});
		if (typeof d.ref !== "string" || d.ref.replace(/^=/, "").length === 0) throw nameError(`Defined name ${name}: ref must be a non-empty formula such as "'Sheet 1'!$A$1".`, {
			index: i,
			name
		});
		if (d.hidden !== void 0 && typeof d.hidden !== "boolean") throw nameError(`Defined name ${name}: hidden must be a boolean.`, {
			index: i,
			name
		});
		if (d.comment !== void 0 && typeof d.comment !== "string") throw nameError(`Defined name ${name}: comment must be a string.`, {
			index: i,
			name
		});
		const key = scopeKey(name, d.sheet);
		if (seen.has(key)) throw nameError(`Defined name ${name} is defined twice in the same scope.`, {
			index: i,
			name
		});
		seen.add(key);
		let attrs = ` name="${xmlAttr(name)}"`;
		if (d.comment) attrs += ` comment="${xmlAttr(d.comment)}"`;
		if (d.sheet !== void 0) attrs += ` localSheetId="${d.sheet}"`;
		if (d.hidden) attrs += " hidden=\"1\"";
		items.push(`<definedName${attrs}>${xstring(d.ref.replace(/^=/, ""))}</definedName>`);
	});
	for (const b of builtins) items.push(`<definedName name="${b.name}" localSheetId="${b.sheet}"${b.hidden ? " hidden=\"1\"" : ""}>${xstring(b.ref)}</definedName>`);
	return items.length ? `<definedNames>${items.join("")}</definedNames>` : "";
}
/**
* Turns model styles into styles.xml (docs/api.md §3.5).
*
* Every distinct resolved style becomes one `xf` in cellXfs; fonts, fills,
* borders and custom number formats are deduplicated too. Index 0 of each
* list is the default, and fills 0/1 are the `none` and `gray125` fills
* Excel requires.
*/
var NS_MAIN$1 = "http://schemas.openxmlformats.org/spreadsheetml/2006/main";
/** Excel's limit on unique cell formats [to verify]. */
var MAX_CELL_XFS = 64e3;
var PATTERNS = /* @__PURE__ */ new Set([
	"none",
	"solid",
	"mediumGray",
	"darkGray",
	"lightGray",
	"darkHorizontal",
	"darkVertical",
	"darkDown",
	"darkUp",
	"darkGrid",
	"darkTrellis",
	"lightHorizontal",
	"lightVertical",
	"lightDown",
	"lightUp",
	"lightGrid",
	"lightTrellis",
	"gray125",
	"gray0625"
]);
var BORDER_STYLES = /* @__PURE__ */ new Set([
	"none",
	"thin",
	"medium",
	"thick",
	"double",
	"hair",
	"dotted",
	"dashed",
	"dashDot",
	"dashDotDot",
	"mediumDashed",
	"mediumDashDot",
	"mediumDashDotDot",
	"slantDashDot"
]);
var UNDERLINES = /* @__PURE__ */ new Set([
	"single",
	"double",
	"singleAccounting",
	"doubleAccounting"
]);
var VERT_ALIGNS = /* @__PURE__ */ new Set([
	"superscript",
	"subscript",
	"baseline"
]);
var SCHEMES = /* @__PURE__ */ new Set([
	"major",
	"minor",
	"none"
]);
var HORIZONTAL = /* @__PURE__ */ new Set([
	"general",
	"left",
	"center",
	"right",
	"fill",
	"justify",
	"centerContinuous",
	"distributed"
]);
var VERTICAL = /* @__PURE__ */ new Set([
	"top",
	"center",
	"bottom",
	"justify",
	"distributed"
]);
var READING_ORDER = {
	context: 0,
	ltr: 1,
	rtl: 2
};
var Checker = class {
	ctx;
	constructor(ctx) {
		this.ctx = ctx;
	}
	fail(path, value, why, code = "INVALID_STYLE") {
		const where = this.ctx.ref ? ` (${this.ctx.sheet ?? "?"}!${this.ctx.ref})` : this.ctx.sheet ? ` (${this.ctx.sheet})` : "";
		throw new ValidationError(code, `Invalid style ${path}: ${why}${where}.`, { details: {
			path,
			value,
			...this.ctx.sheet !== void 0 && { sheet: this.ctx.sheet },
			...this.ctx.ref !== void 0 && { ref: this.ctx.ref }
		} });
	}
	bool(path, v) {
		if (v === void 0) return void 0;
		if (typeof v !== "boolean") this.fail(path, v, "expected a boolean");
		return v;
	}
	number(path, v, min, max, integer = false) {
		if (v === void 0) return void 0;
		if (typeof v !== "number" || !Number.isFinite(v) || v < min || v > max || integer && !Number.isInteger(v)) this.fail(path, v, `expected ${integer ? "an integer" : "a number"} from ${min} to ${max}`);
		return v;
	}
	oneOf(path, v, allowed) {
		if (v === void 0) return void 0;
		if (typeof v !== "string" || !allowed.has(v)) this.fail(path, v, `expected one of ${[...allowed].join(", ")}`);
		return v;
	}
	color(path, c) {
		if (c === void 0) return void 0;
		if (typeof c === "string") return { rgb: this.argb(path, c) };
		if (typeof c !== "object" || c === null) this.fail(path, c, "expected a colour");
		if ("rgb" in c) return { rgb: this.argb(`${path}.rgb`, c.rgb) };
		if ("theme" in c) {
			const theme = this.number(`${path}.theme`, c.theme, 0, 11, true);
			const tint = this.number(`${path}.tint`, c.tint, -1, 1);
			return tint === void 0 || tint === 0 ? { theme } : {
				theme,
				tint
			};
		}
		if ("indexed" in c) return { indexed: this.number(`${path}.indexed`, c.indexed, 0, 65, true) };
		if ("auto" in c && c.auto === true) return { auto: true };
		return this.fail(path, c, "expected a string, { rgb }, { theme, tint }, { indexed } or { auto: true }");
	}
	argb(path, s) {
		if (typeof s !== "string") this.fail(path, s, "expected a hex colour string");
		const hex = s.startsWith("#") ? s.slice(1) : s;
		if (!/^(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/.test(hex)) this.fail(path, s, "expected RRGGBB or AARRGGBB hex");
		return (hex.length === 6 ? `FF${hex}` : hex).toUpperCase();
	}
};
function colorAttrs(c) {
	if ("rgb" in c) return ` rgb="${c.rgb}"`;
	if ("theme" in c) return ` theme="${c.theme}"${c.tint !== void 0 ? ` tint="${num(c.tint)}"` : ""}`;
	if ("indexed" in c) return ` indexed="${c.indexed}"`;
	return ` auto="1"`;
}
/** Font body, shared by <font> (nameTag 'name') and rich-text <rPr> (nameTag 'rFont'). */
function fontXml(f, nameTag) {
	let x = "";
	if (f.bold) x += "<b/>";
	if (f.italic) x += "<i/>";
	if (f.strike) x += "<strike/>";
	if (f.condense) x += "<condense/>";
	if (f.extend) x += "<extend/>";
	if (f.outline) x += "<outline/>";
	if (f.shadow) x += "<shadow/>";
	if (f.underline) x += f.underline === "single" ? "<u/>" : `<u val="${f.underline}"/>`;
	if (f.vertAlign) x += `<vertAlign val="${f.vertAlign}"/>`;
	x += `<sz val="${num(f.size)}"/>`;
	if (f.color) x += `<color${colorAttrs(f.color)}/>`;
	x += `<${nameTag} val="${xmlAttr(f.name)}"/>`;
	if (f.family !== void 0) x += `<family val="${f.family}"/>`;
	if (f.charset !== void 0) x += `<charset val="${f.charset}"/>`;
	if (f.scheme) x += `<scheme val="${f.scheme}"/>`;
	return x;
}
function fillXml(f) {
	if (f.kind === "pattern") {
		if (!f.fg && !f.bg) return `<fill><patternFill patternType="${f.pattern}"/></fill>`;
		let x = `<fill><patternFill patternType="${f.pattern}">`;
		if (f.fg) x += `<fgColor${colorAttrs(f.fg)}/>`;
		if (f.bg) x += `<bgColor${colorAttrs(f.bg)}/>`;
		return `${x}</patternFill></fill>`;
	}
	let attrs = f.gradient === "path" ? " type=\"path\"" : "";
	if (f.degree !== void 0) attrs += ` degree="${num(f.degree)}"`;
	for (const k of [
		"left",
		"right",
		"top",
		"bottom"
	]) if (f[k] !== void 0) attrs += ` ${k}="${num(f[k])}"`;
	const stops = f.stops.map((s) => `<stop position="${num(s.position)}"><color${colorAttrs(s.color)}/></stop>`).join("");
	return `<fill><gradientFill${attrs}>${stops}</gradientFill></fill>`;
}
function borderXml(b) {
	let attrs = "";
	if (b.diagonalUp) attrs += " diagonalUp=\"1\"";
	if (b.diagonalDown) attrs += " diagonalDown=\"1\"";
	let x = `<border${attrs}>`;
	for (const side of [
		"left",
		"right",
		"top",
		"bottom",
		"diagonal"
	]) {
		const s = b[side];
		if (!s) x += `<${side}/>`;
		else if (!s.color) x += `<${side} style="${s.style}"/>`;
		else x += `<${side} style="${s.style}"><color${colorAttrs(s.color)}/></${side}>`;
	}
	return `${x}</border>`;
}
/** Stable key for deduplication (normalised objects are built with a fixed field order). */
var keyOf = (v) => JSON.stringify(v);
/** Entries kept in the identity cache before it is cleared. */
var LAYER_CACHE_MAX = 1e4;
/**
* Style objects given an identity id. Past this, new objects are looked up by
* content only, so a fresh style object per cell does not fill a WeakMap with
* one entry per cell (JSE-8: that cost long GC pauses at 1M cells).
*/
var IDENTITY_MAX = 1e4;
/**
* Content key for the style cache, or undefined when the style cannot be keyed
* by content. JSON sees own enumerable properties (and applies toJSON), while
* resolve() reads fields by property access. They agree only for plain objects
* and arrays, so a class instance (getters on its prototype), an object with
* an inherited field, a toJSON object or a Map is not content-cached: it is
* resolved as it is. Non-finite numbers, functions, symbols and bigints are
* tagged, so an invalid style never shares a key with a valid one.
*/
function contentKey(style) {
	let plain = true;
	const key = JSON.stringify(style, function(k, v) {
		const raw = k === "" ? style : this[k];
		if (typeof raw === "object" && raw !== null && !Array.isArray(raw)) {
			const proto = Object.getPrototypeOf(raw);
			if (proto !== Object.prototype && proto !== null || typeof raw.toJSON === "function") plain = false;
		}
		if (typeof v === "number") return Number.isFinite(v) ? v : `\u0000num:${String(v)}`;
		if (typeof v === "function" || typeof v === "symbol" || typeof v === "bigint") return `\u0000${typeof v}:${String(v)}`;
		return v;
	});
	return plain ? key : void 0;
}
var DEFAULT_FONT = {
	name: "Calibri",
	size: 11,
	color: { theme: 1 },
	family: 2,
	scheme: "minor"
};
var StyleRegistry = class {
	defaultFont;
	fonts = [];
	fontIndex = /* @__PURE__ */ new Map();
	fills = [];
	fillIndex = /* @__PURE__ */ new Map();
	borders = [];
	borderIndex = /* @__PURE__ */ new Map();
	numFmts = /* @__PURE__ */ new Map();
	xfs = [];
	xfIndex = /* @__PURE__ */ new Map();
	/** Resolved-xf cache keyed by the identity of the style layers. */
	layerCache = /* @__PURE__ */ new Map();
	/**
	* Resolved-xf cache keyed by the content of the merged style, for apps that
	* build a fresh style object per cell (`{ value, style: { font: { bold: true } } }`).
	* JSE-8: 200k such cells spent about 1.1 s resolving the same style again.
	*/
	contentCache = /* @__PURE__ */ new Map();
	ids = /* @__PURE__ */ new WeakMap();
	nextId = 1;
	constructor(defaultFont) {
		const c = new Checker({});
		this.defaultFont = defaultFont ? this.normFont(c, "defaultFont", defaultFont, DEFAULT_FONT) : DEFAULT_FONT;
		this.addFont(this.defaultFont);
		this.addFill({
			kind: "pattern",
			pattern: "none"
		});
		this.addFill({
			kind: "pattern",
			pattern: "gray125"
		});
		this.addBorder({});
		this.addXf({
			numFmtId: 0,
			fontId: 0,
			fillId: 0,
			borderId: 0,
			alignment: "",
			protection: ""
		});
	}
	/** The workbook default font, normalised. */
	get baseFont() {
		return this.defaultFont;
	}
	/** Identity id of a style object, or -1 once IDENTITY_MAX objects have ids and `o` is not one of them. */
	id(o) {
		if (!o) return 0;
		let n = this.ids.get(o);
		if (n === void 0) {
			if (this.nextId > IDENTITY_MAX) return -1;
			n = this.nextId++;
			this.ids.set(o, n);
		}
		return n;
	}
	/**
	* The cellXfs index for a cell, given its style layers (§3.5.7):
	* sheet default → column → row → cell. `isDate` adds the default date format
	* when no layer sets a number format.
	*/
	xfFor(layers, isDate, ctx) {
		let key = isDate ? "d" : "";
		let any = isDate;
		let known = true;
		for (const l of layers) {
			const n = this.id(l);
			if (n < 0) known = false;
			key += `:${n}`;
			if (l) any = true;
		}
		if (!any) return 0;
		const cached = known ? this.layerCache.get(key) : void 0;
		if (cached !== void 0) return cached;
		const merged = layers.length === 1 && layers[0] ? layers[0] : mergeStyles(...layers);
		const key2 = contentKey(merged);
		const content = key2 === void 0 ? void 0 : (isDate ? "d" : "") + key2;
		let index = content === void 0 ? void 0 : this.contentCache.get(content);
		if (index === void 0) {
			index = this.resolve(merged, isDate, ctx);
			if (content !== void 0) this.contentCache.set(content, index);
		}
		if (known) {
			if (this.layerCache.size >= LAYER_CACHE_MAX) this.layerCache.clear();
			this.layerCache.set(key, index);
		}
		return index;
	}
	/** Normalises a run font for rich text (merged over `base`), or undefined. */
	runFont(font, base, ctx) {
		if (!font) return void 0;
		return this.normFont(new Checker(ctx), "richText.font", font, base);
	}
	/** The resolved font of a style (its font merged over the default font). */
	fontOf(style, ctx) {
		if (!style?.font) return this.defaultFont;
		return this.normFont(new Checker(ctx), "font", style.font, this.defaultFont);
	}
	/** Validates a colour and returns its CT_Color attributes (e.g. ` rgb="FFFF0000"`). */
	colorAttrs(path, color, ctx) {
		const n = new Checker(ctx).color(path, color);
		return n ? colorAttrs(n) : "";
	}
	get cellXfCount() {
		return this.xfs.length;
	}
	resolve(style, isDate, ctx) {
		const c = new Checker(ctx);
		if (typeof style !== "object" || style === null) c.fail("style", style, "expected an object");
		let numFmtId = this.numFmtId(c, style.numFmt);
		if (isDate && style.numFmt === void 0) numFmtId = 14;
		const fontId = style.font ? this.addFont(this.normFont(c, "font", style.font, this.defaultFont)) : 0;
		const fill = style.fill === void 0 ? void 0 : this.normFill(c, style.fill);
		const fillId = fill ? this.addFill(fill) : 0;
		const borderId = style.border ? this.addBorder(this.normBorder(c, style.border)) : 0;
		const alignment = style.alignment ? this.alignmentAttrs(c, style.alignment) : "";
		const protection = style.protection ? this.protectionAttrs(c, style.protection) : "";
		return this.addXf({
			numFmtId,
			fontId,
			fillId,
			borderId,
			alignment,
			protection
		});
	}
	normFont(c, path, f, base) {
		if (typeof f !== "object" || f === null) c.fail(path, f, "expected an object");
		const out = { ...base };
		if (f.name !== void 0) {
			if (typeof f.name !== "string" || f.name.length === 0 || f.name.length > 31) c.fail(`${path}.name`, f.name, "expected a font name of 1 to 31 characters");
			if (f.name !== base.name) {
				delete out.scheme;
				delete out.family;
			}
			out.name = f.name;
		}
		const size = c.number(`${path}.size`, f.size, 1, 409);
		if (size !== void 0) out.size = size;
		const color = c.color(`${path}.color`, f.color);
		if (color) out.color = color;
		for (const k of [
			"bold",
			"italic",
			"strike",
			"outline",
			"shadow",
			"condense",
			"extend"
		]) {
			const v = c.bool(`${path}.${k}`, f[k]);
			if (v === true) out[k] = true;
			else if (v === false) delete out[k];
		}
		if (f.underline !== void 0) {
			if (f.underline === true) out.underline = "single";
			else if (f.underline === false) delete out.underline;
			else out.underline = c.oneOf(`${path}.underline`, f.underline, UNDERLINES);
		}
		const va = c.oneOf(`${path}.vertAlign`, f.vertAlign, VERT_ALIGNS);
		if (va) out.vertAlign = va;
		const family = c.number(`${path}.family`, f.family, 0, 14, true);
		if (family !== void 0) out.family = family;
		const charset = c.number(`${path}.charset`, f.charset, 0, 255, true);
		if (charset !== void 0) out.charset = charset;
		const scheme = c.oneOf(`${path}.scheme`, f.scheme, SCHEMES);
		if (scheme) out.scheme = scheme;
		const ordered = {
			name: out.name,
			size: out.size
		};
		for (const k of [
			"color",
			"bold",
			"italic",
			"underline",
			"strike",
			"vertAlign",
			"family",
			"charset",
			"scheme",
			"outline",
			"shadow",
			"condense",
			"extend"
		]) if (out[k] !== void 0) ordered[k] = out[k];
		return ordered;
	}
	normFill(c, f) {
		if (typeof f === "string") return {
			kind: "pattern",
			pattern: "solid",
			fg: { rgb: c.argb("fill", f) },
			bg: { indexed: 64 }
		};
		if (typeof f !== "object" || f === null) return c.fail("fill", f, "expected a colour string or a fill object");
		if (f.type === "gradient") {
			const gradient = c.oneOf("fill.gradient", f.gradient, /* @__PURE__ */ new Set(["linear", "path"]));
			if (!gradient) c.fail("fill.gradient", f.gradient, "required for a gradient fill");
			if (!Array.isArray(f.stops) || f.stops.length < 2) c.fail("fill.stops", f.stops, "a gradient needs at least two stops");
			const out = {
				kind: "gradient",
				gradient,
				stops: f.stops.map((s, i) => ({
					position: c.number(`fill.stops[${i}].position`, s.position, 0, 1) ?? c.fail(`fill.stops[${i}].position`, s.position, "required"),
					color: c.color(`fill.stops[${i}].color`, s.color) ?? c.fail(`fill.stops[${i}].color`, s.color, "required")
				}))
			};
			const degree = c.number("fill.degree", f.degree, -360, 360);
			if (degree !== void 0) out.degree = degree;
			for (const k of [
				"left",
				"right",
				"top",
				"bottom"
			]) {
				const v = c.number(`fill.${k}`, f[k], 0, 1);
				if (v !== void 0) out[k] = v;
			}
			return out;
		}
		if (f.type !== void 0 && f.type !== "pattern") c.fail("fill.type", f.type, "expected 'pattern' or 'gradient'");
		const pattern = c.oneOf("fill.pattern", f.pattern, PATTERNS);
		if (!pattern) return c.fail("fill.pattern", f.pattern, "required for a pattern fill");
		if (pattern === "none") return void 0;
		const out = {
			kind: "pattern",
			pattern
		};
		const fg = c.color("fill.fgColor", f.fgColor);
		const bg = c.color("fill.bgColor", f.bgColor);
		if (fg) out.fg = fg;
		if (bg) out.bg = bg;
		else if (pattern === "solid") out.bg = { indexed: 64 };
		return out;
	}
	normSide(c, path, s) {
		if (s === void 0) return void 0;
		if (typeof s !== "object" || s === null) c.fail(path, s, "expected { style, color? }");
		const style = c.oneOf(`${path}.style`, s.style, BORDER_STYLES);
		if (!style) return c.fail(`${path}.style`, s.style, "required");
		if (style === "none") return void 0;
		const color = c.color(`${path}.color`, s.color);
		return color ? {
			style,
			color
		} : { style };
	}
	normBorder(c, b) {
		if (typeof b !== "object" || b === null) c.fail("border", b, "expected an object");
		const out = {};
		for (const side of [
			"left",
			"right",
			"top",
			"bottom",
			"diagonal"
		]) {
			const s = this.normSide(c, `border.${side}`, b[side]);
			if (s) out[side] = s;
		}
		if (c.bool("border.diagonalUp", b.diagonalUp)) out.diagonalUp = true;
		if (c.bool("border.diagonalDown", b.diagonalDown)) out.diagonalDown = true;
		return out;
	}
	alignmentAttrs(c, a) {
		if (typeof a !== "object" || a === null) c.fail("alignment", a, "expected an object");
		let x = "";
		const h = c.oneOf("alignment.horizontal", a.horizontal, HORIZONTAL);
		if (h) x += ` horizontal="${h}"`;
		const v = c.oneOf("alignment.vertical", a.vertical, VERTICAL);
		if (v) x += ` vertical="${v}"`;
		if (a.rotation !== void 0) {
			let r;
			if (a.rotation === "vertical") r = 255;
			else {
				const deg = c.number("alignment.rotation", a.rotation, -90, 90, true);
				r = deg >= 0 ? deg : 90 - deg;
			}
			if (r !== 0) x += ` textRotation="${r}"`;
		}
		if (c.bool("alignment.wrapText", a.wrapText)) x += " wrapText=\"1\"";
		const indent = c.number("alignment.indent", a.indent, 0, 250, true);
		if (indent) x += ` indent="${indent}"`;
		if (c.bool("alignment.justifyLastLine", a.justifyLastLine)) x += " justifyLastLine=\"1\"";
		if (c.bool("alignment.shrinkToFit", a.shrinkToFit)) x += " shrinkToFit=\"1\"";
		if (a.readingOrder !== void 0) {
			const ro = READING_ORDER[c.oneOf("alignment.readingOrder", a.readingOrder, new Set(Object.keys(READING_ORDER)))];
			if (ro !== 0) x += ` readingOrder="${ro}"`;
		}
		return x;
	}
	protectionAttrs(c, p) {
		if (typeof p !== "object" || p === null) c.fail("protection", p, "expected an object");
		let x = "";
		if (c.bool("protection.locked", p.locked) === false) x += " locked=\"0\"";
		if (c.bool("protection.hidden", p.hidden) === true) x += " hidden=\"1\"";
		return x;
	}
	numFmtId(c, f) {
		if (f === void 0) return 0;
		if (typeof f === "number") {
			if (!Number.isInteger(f) || f < 0 || f > 163) c.fail("numFmt", f, "a built-in format id is an integer from 0 to 163", "INVALID_NUMFMT");
			return f;
		}
		if (typeof f !== "string" || f.length === 0) return c.fail("numFmt", f, "expected a built-in id or a non-empty format code", "INVALID_NUMFMT");
		if (f.toLowerCase() === "general") return 0;
		let id = this.numFmts.get(f);
		if (id === void 0) {
			id = 164 + this.numFmts.size;
			this.numFmts.set(f, id);
		}
		return id;
	}
	addFont(f) {
		const k = keyOf(f);
		let i = this.fontIndex.get(k);
		if (i === void 0) {
			i = this.fonts.length;
			this.fonts.push(`<font>${fontXml(f, "name")}</font>`);
			this.fontIndex.set(k, i);
		}
		return i;
	}
	addFill(f) {
		const k = keyOf(f);
		let i = this.fillIndex.get(k);
		if (i === void 0) {
			i = this.fills.length;
			this.fills.push(fillXml(f));
			this.fillIndex.set(k, i);
		}
		return i;
	}
	addBorder(b) {
		const k = keyOf(b);
		let i = this.borderIndex.get(k);
		if (i === void 0) {
			i = this.borders.length;
			this.borders.push(borderXml(b));
			this.borderIndex.set(k, i);
		}
		return i;
	}
	addXf(xf) {
		const k = `${xf.numFmtId},${xf.fontId},${xf.fillId},${xf.borderId},${xf.alignment},${xf.protection}`;
		let i = this.xfIndex.get(k);
		if (i === void 0) {
			if (this.xfs.length >= 64e3) throw new ValidationError("TOO_MANY_STYLES", `More than ${MAX_CELL_XFS} distinct cell styles.`, { details: { max: MAX_CELL_XFS } });
			i = this.xfs.length;
			this.xfs.push(xf);
			this.xfIndex.set(k, i);
		}
		return i;
	}
	toXml() {
		const parts = [XML_DECL, `<styleSheet xmlns="${NS_MAIN$1}">`];
		if (this.numFmts.size > 0) {
			parts.push(`<numFmts count="${this.numFmts.size}">`);
			for (const [code, id] of this.numFmts) parts.push(`<numFmt numFmtId="${id}" formatCode="${xmlAttr(code)}"/>`);
			parts.push("</numFmts>");
		}
		parts.push(`<fonts count="${this.fonts.length}">`, ...this.fonts, "</fonts>");
		parts.push(`<fills count="${this.fills.length}">`, ...this.fills, "</fills>");
		parts.push(`<borders count="${this.borders.length}">`, ...this.borders, "</borders>");
		parts.push("<cellStyleXfs count=\"1\"><xf numFmtId=\"0\" fontId=\"0\" fillId=\"0\" borderId=\"0\"/></cellStyleXfs>");
		parts.push(`<cellXfs count="${this.xfs.length}">`);
		for (const xf of this.xfs) {
			let attrs = `numFmtId="${xf.numFmtId}" fontId="${xf.fontId}" fillId="${xf.fillId}" borderId="${xf.borderId}" xfId="0"`;
			if (xf.numFmtId !== 0) attrs += " applyNumberFormat=\"1\"";
			if (xf.fontId !== 0) attrs += " applyFont=\"1\"";
			if (xf.fillId !== 0) attrs += " applyFill=\"1\"";
			if (xf.borderId !== 0) attrs += " applyBorder=\"1\"";
			if (xf.alignment) attrs += " applyAlignment=\"1\"";
			if (xf.protection) attrs += " applyProtection=\"1\"";
			const children = (xf.alignment ? `<alignment${xf.alignment}/>` : "") + (xf.protection ? `<protection${xf.protection}/>` : "");
			parts.push(children ? `<xf ${attrs}>${children}</xf>` : `<xf ${attrs}/>`);
		}
		parts.push("</cellXfs>");
		parts.push("<cellStyles count=\"1\"><cellStyle name=\"Normal\" xfId=\"0\" builtinId=\"0\"/></cellStyles>");
		parts.push("<dxfs count=\"0\"/><tableStyles count=\"0\"/>");
		parts.push("</styleSheet>");
		return parts.join("");
	}
};
/**
* Worksheet XML and shared strings (docs/api.md §3.4).
*
* Sheet XML is produced as a stream of UTF-8 chunks, so a large sheet is never
* held as one string.
*/
var NS_MAIN = "http://schemas.openxmlformats.org/spreadsheetml/2006/main";
var NS_REL = "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
/** Excel's limit on characters in one cell. */
var MAX_CELL_CHARS = 32767;
var ERROR_CODES = /* @__PURE__ */ new Set([
	"#NULL!",
	"#DIV/0!",
	"#VALUE!",
	"#REF!",
	"#NAME?",
	"#NUM!",
	"#N/A"
]);
/** Target size of each sheet XML chunk, in UTF-16 code units. */
var CHUNK_CHARS = 65536;
/** The shared strings table: one <si> per distinct string or rich text. */
var SharedStrings = class {
	index = /* @__PURE__ */ new Map();
	items = [];
	/** Number of cells that reference the table. */
	count = 0;
	/** Index of a plain string. */
	plain(s) {
		this.count++;
		let i = this.index.get(s);
		if (i === void 0) {
			i = this.items.length;
			this.items.push(`<si>${textElement(s)}</si>`);
			this.index.set(s, i);
		}
		return i;
	}
	/** Index of rich text, given its serialised runs. */
	rich(runsXml) {
		this.count++;
		const key = `\u0000${runsXml}`;
		let i = this.index.get(key);
		if (i === void 0) {
			i = this.items.length;
			this.items.push(`<si>${runsXml}</si>`);
			this.index.set(key, i);
		}
		return i;
	}
	get uniqueCount() {
		return this.items.length;
	}
	toXml() {
		return `${XML_DECL}<sst xmlns="${NS_MAIN}" count="${this.count}" uniqueCount="${this.items.length}">${this.items.join("")}</sst>`;
	}
	/**
	* The table as UTF-8 chunks of about CHUNK_CHARS characters, so a large
	* table is never built as one string (JSE-8: a 1M-unique-string table was
	* a 160 ms synchronous join and its own copy in memory).
	*/
	*chunks() {
		let buf = `${XML_DECL}<sst xmlns="${NS_MAIN}" count="${this.count}" uniqueCount="${this.items.length}">`;
		for (const item of this.items) {
			buf += item;
			if (buf.length >= CHUNK_CHARS) {
				yield encodeUtf8(buf);
				buf = "";
			}
		}
		yield encodeUtf8(`${buf}</sst>`);
	}
};
function textElement(s) {
	return needsPreserve(s) ? `<t xml:space="preserve">${xstring(s)}</t>` : `<t>${xstring(s)}</t>`;
}
function cellError(code, message, sheet, ref, extra) {
	return new ValidationError(code, `${message} (${sheet}!${ref}).`, { details: {
		sheet,
		ref,
		...extra
	} });
}
/** A value object `{ error }` or `{ richText }`, as opposed to a Cell. */
function isValueObject(v) {
	return "error" in v || "richText" in v;
}
function typeOf(v) {
	if (v === null || v === void 0) return "empty";
	if (typeof v === "string") return "string";
	if (typeof v === "number") return "number";
	if (typeof v === "boolean") return "boolean";
	if (v instanceof Date) return "date";
	if (typeof v === "object" && "error" in v) return "error";
	return "richText";
}
/**
* Validates a sheet's features, scans its cells for the used range (checking
* the format's row and column limits) and measures 'auto' column widths.
*/
function planSheet(sheet, index, tabSelected, styles, schemes) {
	const features = new SheetFeatures(sheet, index, tabSelected, styles);
	const rels = new Rels();
	const plan = {
		sheet,
		features,
		rels,
		links: new SheetLinks(sheet.name, schemes, rels),
		minRow: Infinity,
		maxRow: -1,
		minCol: Infinity,
		maxCol: -1,
		tabSelected
	};
	const measuring = features.autoCols.size > 0;
	const rows = sheet.rows;
	if (!Array.isArray(rows)) throw new ValidationError("INVALID_CELL", `Sheet ${sheet.name}: rows must be an array of rows.`, { details: { sheet: sheet.name } });
	for (let r = 0; r < rows.length; r++) {
		const row = rows[r];
		if (row === void 0 || row === null) continue;
		if (!Array.isArray(row)) throw new ValidationError("INVALID_CELL", `Sheet ${sheet.name}: row ${r + 1} must be an array of cells.`, { details: {
			sheet: sheet.name,
			row: r
		} });
		let used = false;
		for (let c = 0; c < row.length; c++) {
			const cell = row[c];
			if (cell === void 0 || cell === null) continue;
			if (c >= 16384) throw new ValidationError("OUT_OF_BOUNDS", `Sheet ${sheet.name}: column ${c + 1} is beyond XFD.`, { details: {
				sheet: sheet.name,
				row: r,
				col: c
			} });
			used = true;
			if (measuring) features.measure(c, cellText(cell));
			if (c < plan.minCol) plan.minCol = c;
			if (c > plan.maxCol) plan.maxCol = c;
		}
		if (used) {
			if (r >= 1048576) throw new ValidationError("OUT_OF_BOUNDS", `Sheet ${sheet.name}: row ${r + 1} is beyond row ${MAX_ROWS}.`, { details: {
				sheet: sheet.name,
				row: r
			} });
			if (r < plan.minRow) plan.minRow = r;
			plan.maxRow = r;
		}
	}
	return plan;
}
function planRowCount(plan) {
	return plan.maxRow < 0 ? 0 : plan.maxRow - plan.minRow + 1;
}
/** First and last row to write: rows with cells and rows with properties. */
function rowSpan(plan) {
	let first = plan.maxRow < 0 ? Infinity : plan.minRow;
	for (const r of plan.features.rowAttrs.keys()) if (r < first) first = r;
	return [first, Math.max(plan.maxRow, plan.features.maxPropRow)];
}
/** Streams the worksheet XML as UTF-8 chunks. `onRow` is called after each row with data. */
async function* sheetXml(plan, ctx, onRow) {
	const { sheet, features, links } = plan;
	const name = sheet.name;
	const dimension = plan.maxRow < 0 ? "A1" : plan.minRow === plan.maxRow && plan.minCol === plan.maxCol ? `${encodeCol(plan.minCol)}${plan.minRow + 1}` : `${encodeCol(plan.minCol)}${plan.minRow + 1}:${encodeCol(plan.maxCol)}${plan.maxRow + 1}`;
	let buf = `${XML_DECL}<worksheet xmlns="${NS_MAIN}" xmlns:r="${NS_REL}">` + features.sheetPrXml + `<dimension ref="${dimension}"/>` + features.sheetViewsXml + features.sheetFormatPrXml + features.colsXml() + "<sheetData>";
	const colLetters = [];
	const letters = (c) => colLetters[c] ??= encodeCol(c);
	const rows = sheet.rows;
	const defaultStyle = sheet.defaultStyle;
	const colProps = sheet.colProps;
	const rowProps = sheet.rowProps;
	const rowAttrs = features.rowAttrs;
	const [firstRow, lastRow] = rowSpan(plan);
	for (let r = firstRow; r <= lastRow; r++) {
		const row = rows[r];
		const attrs = rowAttrs.get(r) ?? "";
		if (!row && !attrs) continue;
		const rowStyle = rowProps?.[r]?.style;
		const rowNum = r + 1;
		let rowXml = "";
		if (row) for (let c = 0; c < row.length; c++) {
			const input = row[c];
			if (input === void 0 || input === null) continue;
			const ref = `${letters(c)}${rowNum}`;
			rowXml += cellXml(input, ref, name, ctx, [
				defaultStyle,
				colProps?.[c]?.style,
				rowStyle
			]);
			links.add(ref, hyperlinkOf(input));
		}
		if (rowXml || attrs) {
			buf += rowXml ? `<row r="${rowNum}"${attrs}>${rowXml}</row>` : `<row r="${rowNum}"${attrs}/>`;
			if (rowXml) onRow();
			if (buf.length >= CHUNK_CHARS) {
				yield encodeUtf8(buf);
				buf = "";
			}
		}
	}
	buf += `</sheetData>${features.afterDataXml(links)}</worksheet>`;
	yield encodeUtf8(buf);
}
/** One <c> element. */
function cellXml(input, ref, sheet, ctx, layers) {
	let cell;
	if (typeof input !== "object" || input instanceof Date || isValueObject(input)) cell = { value: input };
	else cell = input;
	const value = cell.value;
	const vtype = typeOf(value);
	if (cell.type !== void 0 && cell.type !== vtype) throw cellError("INVALID_CELL", `Cell type '${cell.type}' does not match its value (${vtype})`, sheet, ref, { type: cell.type });
	let formula;
	if (cell.formula !== void 0) {
		if (typeof cell.formula !== "string") throw cellError("INVALID_CELL", "formula must be a string", sheet, ref);
		formula = cell.formula.startsWith("=") ? cell.formula.slice(1) : cell.formula;
		if (formula.length === 0) throw cellError("INVALID_CELL", "formula is empty", sheet, ref);
		if (vtype === "richText") throw cellError("INVALID_CELL", "A formula's cached value cannot be rich text", sheet, ref);
	}
	if (cell.arrayRef !== void 0 && formula === void 0) throw cellError("INVALID_CELL", "arrayRef needs a formula", sheet, ref);
	const s = ctx.styles.xfFor([...layers, cell.style], vtype === "date", {
		sheet,
		ref
	});
	const sAttr = s === 0 ? "" : ` s="${s}"`;
	if (formula !== void 0) {
		let f;
		if (cell.arrayRef !== void 0) {
			try {
				decodeRange(cell.arrayRef);
			} catch {
				throw cellError("INVALID_REF", `arrayRef ${JSON.stringify(cell.arrayRef)} is not an A1 range`, sheet, ref);
			}
			f = `<f t="array" ref="${cell.arrayRef}">${xstring(formula)}</f>`;
		} else f = `<f>${xstring(formula)}</f>`;
		if (vtype === "empty") {
			ctx.formulaWithoutValue = true;
			return `<c r="${ref}"${sAttr}>${f}</c>`;
		}
		const { t, v } = scalar(value, vtype, sheet, ref, ctx, true);
		return `<c r="${ref}"${sAttr}${t}>${f}<v>${v}</v></c>`;
	}
	if (vtype === "empty") return `<c r="${ref}"${sAttr}/>`;
	if (vtype === "string") {
		const str = value;
		if (str.length > 32767) throw cellError("STRING_TOO_LONG", `Text longer than ${MAX_CELL_CHARS} characters`, sheet, ref, { length: str.length });
		if (ctx.strings) return `<c r="${ref}"${sAttr} t="s"><v>${ctx.strings.plain(str)}</v></c>`;
		return `<c r="${ref}"${sAttr} t="inlineStr"><is>${textElement(str)}</is></c>`;
	}
	if (vtype === "richText") {
		const runs = richRunsXml(value, [...layers, cell.style], sheet, ref, ctx);
		if (ctx.strings) return `<c r="${ref}"${sAttr} t="s"><v>${ctx.strings.rich(runs)}</v></c>`;
		return `<c r="${ref}"${sAttr} t="inlineStr"><is>${runs}</is></c>`;
	}
	const { t, v } = scalar(value, vtype, sheet, ref, ctx, false);
	return `<c r="${ref}"${sAttr}${t}><v>${v}</v></c>`;
}
/** Number, boolean, date or error value (or a formula's string result). */
function scalar(value, vtype, sheet, ref, ctx, isFormula) {
	switch (vtype) {
		case "number": {
			const n = value;
			if (!Number.isFinite(n)) throw cellError("INVALID_NUMBER", `Number ${String(n)} cannot be stored`, sheet, ref);
			return {
				t: "",
				v: num(n)
			};
		}
		case "boolean": return {
			t: " t=\"b\"",
			v: value ? "1" : "0"
		};
		case "date": {
			let serial;
			try {
				serial = dateToSerial(value, {
					date1904: ctx.date1904,
					dateZone: ctx.dateZone
				});
			} catch {
				throw cellError("INVALID_DATE", "Date is invalid or outside 1900-01-01..9999-12-31 (1904 system: 1904-01-01..)", sheet, ref);
			}
			return {
				t: "",
				v: num(serial)
			};
		}
		case "error": {
			const code = value.error;
			if (typeof code !== "string" || !ERROR_CODES.has(code)) throw cellError("INVALID_CELL", `Unknown error value ${JSON.stringify(code)}`, sheet, ref);
			return {
				t: " t=\"e\"",
				v: code
			};
		}
		case "string": {
			const str = value;
			if (!isFormula) throw new Error("unreachable");
			if (str.length > 32767) throw cellError("STRING_TOO_LONG", `Text longer than ${MAX_CELL_CHARS} characters`, sheet, ref, { length: str.length });
			return {
				t: " t=\"str\"",
				v: xstring(str)
			};
		}
		default: throw cellError("INVALID_CELL", "Unsupported cell value", sheet, ref);
	}
}
function richRunsXml(value, layers, sheet, ref, ctx) {
	const runs = value.richText;
	if (!Array.isArray(runs) || runs.length === 0) throw cellError("INVALID_CELL", "richText needs at least one run", sheet, ref);
	let base;
	let length = 0;
	let x = "";
	for (const run of runs) {
		if (typeof run !== "object" || run === null || typeof run.text !== "string") throw cellError("INVALID_CELL", "Each rich-text run needs a text string", sheet, ref);
		length += run.text.length;
		if (run.font) {
			base ??= ctx.styles.fontOf(mergeStyles(...layers), {
				sheet,
				ref
			});
			const font = ctx.styles.runFont(run.font, base, {
				sheet,
				ref
			});
			x += `<r><rPr>${fontXml(font, "rFont")}</rPr>${textElement(run.text)}</r>`;
		} else x += `<r>${textElement(run.text)}</r>`;
	}
	if (length > 32767) throw cellError("STRING_TOO_LONG", `Text longer than ${MAX_CELL_CHARS} characters`, sheet, ref, { length });
	return x;
}
/** MIME type of an .xlsx file. */
var XLSX_MIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet";
/** Report progress at most once per this many rows. [placeholder, set in JSE-8] */
var PROGRESS_EVERY_ROWS = 1e3;
var SHEET_NAME_PROBLEMS = {
	empty: "must be a non-empty string",
	"too-long": "is longer than 31 characters",
	"forbidden-char": "contains one of \\ / ? * [ ] :",
	apostrophe: "starts or ends with an apostrophe",
	reserved: "'History' is reserved by Excel"
};
function checkSheetName(name, index) {
	const problem = typeof name === "string" ? validateSheetName(name) : "empty";
	if (problem) throw new ValidationError("INVALID_SHEET_NAME", `Sheet ${index + 1} name ${JSON.stringify(name)} ${SHEET_NAME_PROBLEMS[problem]}.`, { details: {
		sheet: name,
		index,
		problem
	} });
}
function planWorkbook(wb, styles, schemes) {
	if (typeof wb !== "object" || wb === null || !Array.isArray(wb.sheets) || wb.sheets.length === 0) throw new ValidationError("NO_SHEETS", "A workbook needs at least one sheet.");
	const seen = /* @__PURE__ */ new Map();
	wb.sheets.forEach((sheet, i) => {
		if (typeof sheet !== "object" || sheet === null) throw new ValidationError("INVALID_SHEET_NAME", `Sheet ${i + 1} is not an object.`, { details: { index: i } });
		checkSheetName(sheet.name, i);
		const key = sheet.name.toLowerCase();
		const prev = seen.get(key);
		if (prev !== void 0) throw new ValidationError("DUPLICATE_SHEET_NAME", `Sheets ${prev + 1} and ${i + 1} are both named ${JSON.stringify(sheet.name)} (names are case-insensitive).`, { details: {
			sheet: sheet.name,
			index: i
		} });
		seen.set(key, i);
		const state = sheet.state ?? "visible";
		if (state !== "visible" && state !== "hidden" && state !== "veryHidden") throw new ValidationError("INVALID_SHEET_PROPERTY", `Sheet ${sheet.name}: state must be 'visible', 'hidden' or 'veryHidden'.`, { details: {
			sheet: sheet.name,
			path: "state",
			value: state
		} });
	});
	const activeSheet = wb.activeSheet ?? 0;
	const active = wb.sheets[activeSheet];
	if (!Number.isInteger(activeSheet) || !active) throw new ValidationError("INVALID_ACTIVE_SHEET", `activeSheet ${String(activeSheet)} is not a sheet index.`, { details: { activeSheet } });
	if ((active.state ?? "visible") !== "visible") throw new ValidationError("INVALID_ACTIVE_SHEET", `The active sheet ${JSON.stringify(active.name)} must be visible.`, { details: { activeSheet } });
	const sheets = wb.sheets.map((s, i) => planSheet(s, i, i === activeSheet, styles, schemes));
	return {
		sheets,
		activeSheet,
		totalRows: sheets.reduce((n, p) => n + planRowCount(p), 0)
	};
}
/** Writes a workbook as .xlsx bytes. */
async function toUint8Array(wb, options = {}) {
	const { signal } = options;
	const onProgress = throttleProgress(options.onProgress);
	throwIfAborted(signal);
	onProgress?.({
		phase: "prepare",
		ratio: 0
	});
	const styles = new StyleRegistry(wb.defaultFont);
	const plan = planWorkbook(wb, styles, hyperlinkSchemes(options.hyperlinkSchemes));
	const definedNames = definedNamesXml(wb.definedNames, plan.sheets.flatMap((p) => p.features.builtinNames), plan.sheets.length);
	const props = wb.properties ?? {};
	const now = /* @__PURE__ */ new Date();
	const modified = props.modified ?? now;
	const custom = props.custom ?? [];
	const sharedStrings = options.sharedStrings !== false;
	const pkg = new PackageParts();
	pkg.addOverride("xl/workbook.xml", CONTENT_TYPE.workbook);
	const sheetRelIds = plan.sheets.map((_, i) => {
		pkg.addOverride(`xl/worksheets/sheet${i + 1}.xml`, CONTENT_TYPE.worksheet);
		return pkg.workbook.add(REL_TYPE.worksheet, `worksheets/sheet${i + 1}.xml`);
	});
	pkg.addOverride("xl/theme/theme1.xml", CONTENT_TYPE.theme);
	pkg.workbook.add(REL_TYPE.theme, "theme/theme1.xml");
	pkg.addOverride("xl/styles.xml", CONTENT_TYPE.styles);
	pkg.workbook.add(REL_TYPE.styles, "styles.xml");
	if (sharedStrings) {
		pkg.addOverride("xl/sharedStrings.xml", CONTENT_TYPE.sharedStrings);
		pkg.workbook.add(REL_TYPE.sharedStrings, "sharedStrings.xml");
	}
	pkg.addOverride("docProps/core.xml", CONTENT_TYPE.coreProperties);
	pkg.addOverride("docProps/app.xml", CONTENT_TYPE.extendedProperties);
	pkg.root.add(REL_TYPE.officeDocument, "xl/workbook.xml");
	pkg.root.add(REL_TYPE.coreProperties, "docProps/core.xml");
	pkg.root.add(REL_TYPE.extendedProperties, "docProps/app.xml");
	if (custom.length > 0) {
		pkg.addOverride("docProps/custom.xml", CONTENT_TYPE.customProperties);
		pkg.root.add(REL_TYPE.customProperties, "docProps/custom.xml");
	}
	const core = coreXml(props, now);
	const app = appXml(props);
	const customPart = custom.length > 0 ? customXml(custom) : void 0;
	const ctx = {
		styles,
		strings: sharedStrings ? new SharedStrings() : void 0,
		date1904: wb.date1904 === true,
		dateZone: options.dateZone ?? "local",
		formulaWithoutValue: false
	};
	const yieldNow = createYielder();
	let rowsDone = 0;
	let lastReported = 0;
	const ratioOf = () => plan.totalRows === 0 ? .9 : .9 * (rowsDone / plan.totalRows);
	const onRow = (sheet) => () => {
		rowsDone++;
		if (onProgress && rowsDone - lastReported >= PROGRESS_EVERY_ROWS) {
			lastReported = rowsDone;
			onProgress({
				phase: "sheets",
				sheet,
				ratio: ratioOf()
			});
		}
	};
	async function* entries() {
		yield {
			name: "[Content_Types].xml",
			data: pkg.contentTypesXml()
		};
		yield {
			name: "_rels/.rels",
			data: pkg.root.xml()
		};
		yield {
			name: "docProps/core.xml",
			data: core
		};
		yield {
			name: "docProps/app.xml",
			data: app
		};
		if (customPart) yield {
			name: "docProps/custom.xml",
			data: customPart
		};
		for (let i = 0; i < plan.sheets.length; i++) {
			const sp = plan.sheets[i];
			const name = sp.sheet.name;
			onProgress?.({
				phase: "sheets",
				sheet: name,
				ratio: ratioOf()
			});
			const chunks = sheetXml(sp, ctx, onRow(name));
			yield {
				name: `xl/worksheets/sheet${i + 1}.xml`,
				data: (async function* () {
					for await (const chunk of chunks) {
						throwIfAborted(signal);
						const pause = yieldNow();
						if (pause) {
							await pause;
							throwIfAborted(signal);
						}
						yield chunk;
					}
				})()
			};
			const rels = sp.rels.xml();
			if (rels) yield {
				name: `xl/worksheets/_rels/sheet${i + 1}.xml.rels`,
				data: rels
			};
		}
		onProgress?.({
			phase: "styles",
			ratio: .9
		});
		if (ctx.strings) {
			const strings = ctx.strings;
			yield {
				name: "xl/sharedStrings.xml",
				data: (async function* () {
					for (const chunk of strings.chunks()) {
						throwIfAborted(signal);
						const pause = yieldNow();
						if (pause) {
							await pause;
							throwIfAborted(signal);
						}
						yield chunk;
					}
				})()
			};
		}
		yield {
			name: "xl/styles.xml",
			data: ctx.styles.toXml()
		};
		yield {
			name: "xl/theme/theme1.xml",
			data: THEME_XML
		};
		const fullCalc = wb.calc?.fullCalcOnLoad;
		yield {
			name: "xl/workbook.xml",
			data: workbookXml({
				sheets: plan.sheets.map((p, i) => ({
					name: p.sheet.name,
					state: p.sheet.state ?? "visible",
					relId: sheetRelIds[i]
				})),
				activeSheet: plan.activeSheet,
				date1904: ctx.date1904,
				fullCalcOnLoad: fullCalc === true || (fullCalc === void 0 || fullCalc === "auto") && ctx.formulaWithoutValue,
				definedNames
			})
		};
		yield {
			name: "xl/_rels/workbook.xml.rels",
			data: pkg.workbook.xml()
		};
		onProgress?.({
			phase: "zip",
			ratio: .95
		});
	}
	const bytes = await writeZip(entries(), {
		compression: options.compression ?? "deflate",
		modified,
		...signal ? { signal } : {}
	});
	onProgress?.({
		phase: "zip",
		ratio: 1
	});
	return bytes;
}
/** Writes a workbook as an .xlsx Blob (type XLSX_MIME). */
async function toBlob(wb, options) {
	const BlobCtor = globalThis.Blob;
	if (typeof BlobCtor !== "function") throw new EnvironmentError("ENVIRONMENT_UNSUPPORTED", "Blob is not available in this runtime; use toUint8Array instead.", { details: { api: "Blob" } });
	return new BlobCtor([await toUint8Array(wb, options)], { type: XLSX_MIME });
}
//#endregion
//#region node_modules/javascript-excel/dist/dataset-Dh598YSG.js
/**
* Dataset builders (docs/api.md §4.3): `{ columns, data }` ↔ Sheet.
*
* `fromDataset` lays out header rows (with header groups as merged cells),
* data rows and an optional totals row; `fromDatasets` stacks several blocks
* on one sheet; `toDataset` goes the other way for import.
*/
function columnError(message, details = {}) {
	return new ValidationError("INVALID_COLUMN", message, { details });
}
var FORBIDDEN_SEGMENTS = /* @__PURE__ */ new Set([
	"__proto__",
	"prototype",
	"constructor"
]);
/** Parses 'a.b', 'items[0].name', "a['x.y']" and 'a["x"]' into segments. */
function parsePath(path) {
	const segs = [];
	let i = 0;
	const fail = () => {
		throw columnError(`Invalid path ${JSON.stringify(path)}.`, { path });
	};
	if (typeof path !== "string" || path.length === 0) fail();
	while (i < path.length) {
		if (path[i] === "[") {
			const q = path[i + 1];
			if (q === "'" || q === "\"") {
				const end = path.indexOf(`${q}]`, i + 2);
				if (end < 0) fail();
				segs.push(path.slice(i + 2, end));
				i = end + 2;
			} else {
				const end = path.indexOf("]", i);
				const n = path.slice(i + 1, end);
				if (end < 0 || !/^\d+$/.test(n)) fail();
				segs.push(n);
				i = end + 1;
			}
			if (path[i] === ".") i++;
			continue;
		}
		let j = i;
		while (j < path.length && path[j] !== "." && path[j] !== "[") j++;
		if (j === i) fail();
		segs.push(path.slice(i, j));
		i = path[j] === "." ? j + 1 : j;
		if (path[j] === "." && i >= path.length) fail();
	}
	for (const s of segs) if (FORBIDDEN_SEGMENTS.has(s)) throw columnError(`Path ${JSON.stringify(path)} uses the forbidden segment ${s}.`, {
		path,
		segment: s
	});
	return segs;
}
var own = (o, k) => o !== null && (typeof o === "object" || typeof o === "function") && Object.prototype.hasOwnProperty.call(o, k) ? o[k] : void 0;
function accessorOf(def, position) {
	if ([
		def.key !== void 0,
		def.path !== void 0,
		def.value !== void 0,
		def.index !== void 0
	].filter(Boolean).length > 1) throw columnError(`Column ${JSON.stringify(def.title ?? def.key ?? def.path)} has more than one accessor (key, path, value, index).`);
	if (def.key !== void 0) {
		if (typeof def.key !== "string") throw columnError("key must be a string.");
		const key = def.key;
		return (row) => own(row, key);
	}
	if (def.path !== void 0) {
		const segs = parsePath(def.path);
		return (row) => {
			let v = row;
			for (const s of segs) {
				v = own(v, s);
				if (v === void 0) return void 0;
			}
			return v;
		};
	}
	if (def.value !== void 0) {
		if (typeof def.value !== "function") throw columnError("value must be a function.");
		const fn = def.value;
		return (row, rowIndex) => fn(row, { rowIndex });
	}
	const index = def.index ?? position;
	if (!Number.isInteger(index) || index < 0) throw columnError(`index must be a non-negative integer, got ${String(def.index)}.`);
	const named = def.index !== void 0;
	return (row) => {
		if (Array.isArray(row)) return row[index];
		if (named || row === null || row === void 0) return void 0;
		throw columnError(`Column ${JSON.stringify(def.title ?? `#${position + 1}`)} has no accessor (key, path, value or index) and the data rows are objects.`);
	};
}
var PLAIN_NUMBER = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/;
function isCellObject(v) {
	return typeof v === "object" && v !== null && !(v instanceof Date) && !("error" in v) && !("richText" in v);
}
function coerce(v, type) {
	if (v === null || v === void 0 || type === void 0 || type === "auto") return {
		value: v,
		failed: false
	};
	switch (type) {
		case "string":
			if (v instanceof Date) return {
				value: Number.isFinite(v.getTime()) ? isoDate(v, "local") : "",
				failed: false
			};
			return {
				value: typeof v === "object" ? cellText(v) : String(v),
				failed: false
			};
		case "number":
			if (typeof v === "number") return {
				value: v,
				failed: false
			};
			if (typeof v === "string" && PLAIN_NUMBER.test(v.trim())) return {
				value: Number(v.trim()),
				failed: false
			};
			return {
				value: typeof v === "object" && !(v instanceof Date) ? cellText(v) : String(v instanceof Date ? isoDate(v, "local") : v),
				failed: true
			};
		case "boolean":
			if (typeof v === "boolean") return {
				value: v,
				failed: false
			};
			if (typeof v === "string" && /^(true|false)$/i.test(v.trim())) return {
				value: v.trim().toLowerCase() === "true",
				failed: false
			};
			return {
				value: typeof v === "object" ? cellText(v) : String(v),
				failed: true
			};
		case "date":
		case "datetime":
			if (v instanceof Date) return Number.isFinite(v.getTime()) ? {
				value: v,
				failed: false
			} : {
				value: "Invalid Date",
				failed: true
			};
			if (typeof v === "number" && Number.isFinite(v)) return {
				value: new Date(v),
				failed: false
			};
			if (typeof v === "string") {
				const d = parseIsoDate(v);
				if (d) return {
					value: d,
					failed: false
				};
			}
			return {
				value: typeof v === "object" ? cellText(v) : String(v),
				failed: true
			};
		default: throw columnError(`Unknown column type ${JSON.stringify(type)}.`, { type });
	}
}
var set = (g, r, c, v) => {
	if (r >= 1048576 || c >= 16384) throw new ValidationError("OUT_OF_BOUNDS", `Dataset does not fit the sheet: ${encodeCol(Math.min(c, MAX_COLS - 1))}${r + 1} is out of bounds.`);
	(g.rows[r] ??= [])[c] = v;
};
var range = (r1, c1, r2, c2) => {
	const a = encodeCell({
		row: r1,
		col: c1
	});
	const b = encodeCell({
		row: r2,
		col: c2
	});
	return a === b ? a : `${a}:${b}`;
};
function normalise(defs) {
	const out = [];
	for (const d of defs) {
		if (!d) continue;
		if (typeof d !== "object") throw columnError("A column definition must be an object.");
		if ("children" in d && d.children !== void 0) {
			if (!Array.isArray(d.children)) throw columnError("children must be an array.");
			const children = normalise(d.children);
			if (children.length) out.push({
				group: d,
				children
			});
		} else out.push({ leaf: d });
	}
	return out;
}
var depthOf = (n) => "group" in n ? 1 + Math.max(...n.children.map(depthOf)) : 1;
var leafCount = (n) => "group" in n ? n.children.reduce((s, c) => s + leafCount(c), 0) : 1;
function titleCell(title, style) {
	if (title === void 0) return style ? {
		value: "",
		style
	} : "";
	if (isCellObject(title)) return {
		...title,
		style: mergeStyles(style, title.style)
	};
	return style ? {
		value: title,
		style
	} : title;
}
function layoutBlock(g, dataset, options, top, left, sheet) {
	if (typeof dataset !== "object" || dataset === null || !Array.isArray(dataset.data)) throw columnError("A dataset needs a data array.");
	const data = dataset.data;
	let defs = dataset.columns;
	let inferredArrays = false;
	if (defs === void 0) {
		const first = data.find((r) => r !== null && r !== void 0);
		if (Array.isArray(first)) {
			inferredArrays = true;
			const width = data.reduce((m, r) => Array.isArray(r) ? Math.max(m, r.length) : m, 0);
			defs = Array.from({ length: width }, (_, i) => ({ index: i }));
		} else if (first !== void 0 && typeof first === "object") defs = Object.keys(first).map((key) => ({
			title: key,
			key
		}));
		else defs = [];
	}
	if (!Array.isArray(defs)) throw columnError("columns must be an array.");
	const nodes = normalise(defs);
	const leaves = [];
	const collect = (n) => {
		if ("group" in n) n.children.forEach(collect);
		else {
			const def = n.leaf;
			leaves.push({
				def,
				col: leaves.length,
				get: accessorOf(def, leaves.length)
			});
		}
	};
	nodes.forEach(collect);
	const headerOn = options.header !== false && !inferredArrays && leaves.length > 0;
	const headerRows = headerOn ? Math.max(...nodes.map(depthOf)) : 0;
	const baseHeader = options.headerStyle ?? { font: { bold: true } };
	for (const { def, col } of leaves) {
		const c = left + col;
		if (def.width === "auto" || def.width === void 0 && options.autoWidth) g.autoCols.add(c);
		else if (def.width !== void 0 && !g.widths.has(c)) g.widths.set(c, def.width);
		if (def.hidden) g.hidden.add(c);
	}
	if (headerOn) {
		let next = 0;
		const place = (n, level) => {
			if ("group" in n) {
				const span = leafCount(n);
				const c = left + next;
				set(g, top + level, c, titleCell(n.group.title, mergeStyles(baseHeader, n.group.headerStyle)));
				if (span > 1) g.merges.push(range(top + level, c, top + level, c + span - 1));
				n.children.forEach((child) => place(child, level + 1));
			} else {
				const def = n.leaf;
				const c = left + next++;
				const cell = titleCell(def.title ?? def.key ?? def.path ?? "", mergeStyles(baseHeader, def.headerStyle));
				set(g, top + level, c, cell);
				if (level < headerRows - 1) g.merges.push(range(top + level, c, top + headerRows - 1, c));
				if (g.autoCols.has(c)) g.measured.set(c, Math.max(g.measured.get(c) ?? 0, textWidth(cellText(cell))));
			}
		};
		nodes.forEach((n) => place(n, 0));
	}
	const warn = options.onWarning ?? (() => {});
	const dataTop = top + headerRows;
	const sampleRows = typeof options.autoWidth === "object" && options.autoWidth.sampleRows !== void 0 ? options.autoWidth.sampleRows : Infinity;
	const columnValues = leaves.map(() => []);
	const columnStyles = leaves.map(({ def }) => {
		const merged = mergeStyles(def.type === "date" ? { numFmt: 14 } : def.type === "datetime" ? { numFmt: 22 } : void 0, def.style, def.numFmt !== void 0 ? { numFmt: def.numFmt } : void 0);
		return Object.keys(merged).length ? merged : void 0;
	});
	const rowMerges = /* @__PURE__ */ new WeakMap();
	const styleFor = (col, rowStyle, cellStyle) => {
		if (cellStyle) return mergeStyles(columnStyles[col], rowStyle, cellStyle);
		if (!rowStyle) return columnStyles[col];
		let perColumn = rowMerges.get(rowStyle);
		if (!perColumn) rowMerges.set(rowStyle, perColumn = []);
		if (!(col in perColumn)) perColumn[col] = mergeStyles(columnStyles[col], rowStyle);
		return perColumn[col];
	};
	data.forEach((row, i) => {
		const r = dataTop + i;
		const rowStyle = options.rowStyle?.(row, i);
		for (const { def, col, get } of leaves) {
			const c = left + col;
			const refOf = () => encodeCell({
				row: r,
				col: c
			});
			const raw = get(row, i);
			let cell = isCellObject(raw) ? { ...raw } : { value: raw };
			if (!cell.formula) {
				const { value, failed } = coerce(cell.value, def.type);
				if (failed) {
					const ref = refOf();
					warn({
						code: "COERCION_FAILED",
						message: `${sheet}!${ref}: value does not fit type '${def.type}'; written as text.`,
						sheet,
						ref
					});
				}
				cell.value = value;
			}
			if (typeof cell.value === "number" && !Number.isFinite(cell.value)) {
				const ref = refOf();
				warn({
					code: "NON_FINITE_NUMBER",
					message: `${sheet}!${ref}: ${String(cell.value)} cannot be stored; the cell is left empty.`,
					sheet,
					ref
				});
				cell = {
					...cell,
					value: null
				};
			}
			const style = styleFor(col, rowStyle, isCellObject(raw) ? raw.style : void 0);
			const out = style !== void 0 && Object.keys(style).length > 0 ? {
				...cell,
				style
			} : Object.keys(cell).length === 1 && "value" in cell ? cell.value : cell;
			if (out !== void 0 && out !== null) set(g, r, c, out);
			const v = cell.value;
			if (v !== null && v !== void 0) columnValues[col].push(v);
			if (i < sampleRows && g.autoCols.has(c)) g.measured.set(c, Math.max(g.measured.get(c) ?? 0, textWidth(cellText(out))));
		}
	});
	const lastDataRow = dataTop + data.length - 1;
	const hasTotals = leaves.some(({ def }) => def.total !== void 0);
	let lastRow = Math.max(top + headerRows - 1, lastDataRow);
	if (hasTotals) {
		const r = lastDataRow + 1;
		const totalsStyle = options.totals?.style;
		leaves.forEach(({ def, col }, k) => {
			const c = left + col;
			const values = columnValues[col];
			const dataRange = data.length ? range(dataTop, c, lastDataRow, c) : "";
			let cell;
			if (def.total === void 0) {
				if (k !== 0 || options.totals?.label === void 0) return;
				cell = {
					value: options.totals.label,
					...totalsStyle ? { style: totalsStyle } : {}
				};
			} else {
				cell = totalCell(def.total, dataRange, values);
				const base = def.total === "count" ? {
					...columnStyles[col],
					numFmt: void 0
				} : columnStyles[col];
				const cellStyle = isCellObject(cell) ? cell.style : void 0;
				const style = mergeStyles(base, totalsStyle, cellStyle);
				if (Object.keys(style).length) cell = isCellObject(cell) ? {
					...cell,
					style
				} : {
					value: cell,
					style
				};
			}
			set(g, r, c, cell);
			if (g.autoCols.has(c)) g.measured.set(c, Math.max(g.measured.get(c) ?? 0, textWidth(cellText(cell))));
		});
		lastRow = r;
	}
	return {
		headerRows,
		firstRow: top,
		lastHeaderRow: top + headerRows - 1,
		lastDataRow: Math.max(lastDataRow, top + headerRows - 1),
		firstCol: left,
		lastCol: left + Math.max(leaves.length, 1) - 1,
		lastRow
	};
}
var SUBTOTAL = {
	sum: 109,
	average: 101,
	count: 103,
	min: 105,
	max: 104
};
function numeric(values) {
	const out = [];
	for (const v of values) if (typeof v === "number") out.push(v);
	else if (v instanceof Date) try {
		out.push(dateToSerial(v));
	} catch {}
	return out;
}
function totalCell(total, dataRange, values) {
	if (typeof total === "function") return total({
		range: dataRange,
		values
	});
	if (typeof total === "string" && total in SUBTOTAL) {
		const nums = numeric(values);
		let cached;
		switch (total) {
			case "sum":
				cached = nums.reduce((a, b) => a + b, 0);
				break;
			case "average":
				cached = nums.length ? nums.reduce((a, b) => a + b, 0) / nums.length : { error: "#DIV/0!" };
				break;
			case "count":
				cached = values.length;
				break;
			case "min":
				cached = nums.length ? Math.min(...nums) : 0;
				break;
			default: cached = nums.length ? Math.max(...nums) : 0;
		}
		return dataRange ? {
			formula: `SUBTOTAL(${SUBTOTAL[total]},${dataRange})`,
			value: cached
		} : { value: cached };
	}
	return total;
}
function finish(g, options, first, name) {
	const sheet = {
		name,
		rows: g.rows
	};
	if (g.merges.length) sheet.merges = g.merges;
	const auto = typeof options.autoWidth === "object" ? options.autoWidth : {};
	const min = auto.min ?? AUTO_WIDTH.min;
	const max = Math.min(255, auto.max ?? AUTO_WIDTH.max);
	const cols = /* @__PURE__ */ new Set([
		...g.widths.keys(),
		...g.autoCols,
		...g.hidden
	]);
	if (cols.size) {
		const colProps = [];
		for (const c of [...cols].sort((a, b) => a - b)) {
			const p = {};
			const w = g.autoCols.has(c) ? Math.min(max, Math.max(min, (g.measured.get(c) ?? 0) + AUTO_WIDTH.padding)) : g.widths.get(c);
			if (w !== void 0) p.width = w;
			if (g.hidden.has(c)) p.hidden = true;
			colProps[c] = p;
		}
		sheet.colProps = colProps;
	}
	const view = {};
	if (options.rightToLeft) view.rightToLeft = true;
	if (options.freezeHeader && first && first.headerRows > 0) view.freeze = { rows: first.lastHeaderRow + 1 };
	if (Object.keys(view).length) sheet.view = view;
	if (options.autoFilter && first && first.headerRows > 0) sheet.autoFilter = range(first.lastHeaderRow, first.firstCol, first.lastDataRow, first.lastCol);
	return sheet;
}
function sheetName(options) {
	const name = options.name ?? "Sheet1";
	const problem = validateSheetName(name);
	if (problem) throw new ValidationError("INVALID_SHEET_NAME", `Sheet name ${JSON.stringify(name)} is invalid (${problem}).`, { details: {
		sheet: name,
		problem
	} });
	return name;
}
function originOf(options) {
	if (options.origin === void 0) return {
		row: 0,
		col: 0
	};
	return decodeCell(options.origin);
}
var newGrid = () => ({
	rows: [],
	merges: [],
	widths: /* @__PURE__ */ new Map(),
	measured: /* @__PURE__ */ new Map(),
	autoCols: /* @__PURE__ */ new Set(),
	hidden: /* @__PURE__ */ new Set()
});
/** Builds a sheet from `{ columns, data }`. */
function fromDataset(dataset, options = {}) {
	const name = sheetName(options);
	const origin = originOf(options);
	const g = newGrid();
	return finish(g, options, layoutBlock(g, dataset, options, origin.row, origin.col, name), name);
}
/**
* Places several datasets on one sheet (replaces the old xSteps/ySteps).
* A block with placement 'below' (the default) starts `gap` empty rows
* (default 1) below the lowest row used by the previous row of blocks, or
* `offset.rows` rows when given, and `offset.cols` columns right of the
* origin. A block with placement 'right' starts on the previous block's top
* row (moved down by `offset.rows`), `gap` empty columns plus `offset.cols`
* after the previous block's last column. Freeze and filter apply to the
* first block with header rows.
*/
function fromDatasets(blocks, options = {}) {
	if (!Array.isArray(blocks)) throw columnError("fromDatasets needs an array of datasets.");
	const name = sheetName(options);
	const origin = originOf(options);
	const gap = options.gap ?? 1;
	if (!Number.isInteger(gap) || gap < 0) throw columnError(`gap must be a non-negative integer, got ${String(gap)}.`);
	const g = newGrid();
	let first;
	let prev;
	let bottom = origin.row - 1;
	blocks.forEach((block, i) => {
		const placement = block?.placement ?? "below";
		if (placement !== "below" && placement !== "right") throw columnError(`placement must be 'below' or 'right', got ${JSON.stringify(placement)}.`, {
			block: i,
			placement
		});
		const offRows = block.offset?.rows;
		const offCols = block.offset?.cols ?? 0;
		let top;
		let left;
		if (prev && placement === "right") {
			top = prev.top + (offRows ?? 0);
			left = prev.lastCol + 1 + gap + offCols;
		} else {
			top = i === 0 ? origin.row + (offRows ?? 0) : bottom + 1 + (offRows ?? gap);
			left = origin.col + offCols;
			bottom = top - 1;
		}
		const result = layoutBlock(g, block, options, top, left, name);
		if (!first && result.headerRows > 0) first = result;
		prev = {
			top,
			lastCol: result.lastCol
		};
		bottom = Math.max(bottom, result.lastRow);
	});
	return finish(g, options, first, name);
}
var SUBTOTAL_FORMULA = /^\s*=?\s*SUBTOTAL\s*\(/i;
/** A row with at least one formula, all of them SUBTOTAL(...): the totals row fromDataset writes. */
function isTotalsRow(row) {
	let formulas = 0;
	for (const c of row) {
		if (!isCellObject(c) || !c.formula) continue;
		if (!SUBTOTAL_FORMULA.test(c.formula)) return false;
		formulas++;
	}
	return formulas > 0;
}
function usedRange(sheet) {
	let minR = Infinity, maxR = -1, minC = Infinity, maxC = -1;
	sheet.rows.forEach((row, r) => row?.forEach((c, col) => {
		if (c === void 0 || c === null) return;
		minR = Math.min(minR, r);
		maxR = Math.max(maxR, r);
		minC = Math.min(minC, col);
		maxC = Math.max(maxC, col);
	}));
	return maxR < 0 ? void 0 : {
		start: {
			row: minR,
			col: minC
		},
		end: {
			row: maxR,
			col: maxC
		}
	};
}
/**
* Reads a sheet back into `{ columns, data }` (import direction). Keys come
* from the header text, deduplicated with _2, _3...; an empty header gives the
* column letter. Empty rows are skipped. Rows are null-prototype objects, so
* a header named __proto__ in an untrusted file is just a key.
*/
function toDataset(sheet, options = {}) {
	const { columns, data } = toDatasetDetailed(sheet, options);
	return {
		columns: columns.map(({ title, key }) => ({
			title,
			key
		})),
		data
	};
}
/**
* Every data row gets a key for every column, null where the row has no cell
* (the contract of toDataset). A wide header over short rows therefore costs
* rows × columns, far beyond the cells the sheet holds: 16,384 titles over
* 10,000 three-cell rows are 164 million fields. This counts those empty
* fields, row by row in the order they would be built, and refuses at the
* first row that passes `max`, before any row is built (JSE-68). A cell with
* neither value nor formula (only a hyperlink, which the reader charges to
* maxItems, or a style) is an empty field too. Work is
* bounded by the cells visited plus `max`: a row costs at most its stored
* cells plus its empty fields.
*/
function checkPadding(s, rng, firstData, max) {
	const width = rng.end.col - rng.start.col + 1;
	const height = rng.end.row - firstData + 1;
	if (height <= 0 || width * height <= max) return;
	let padding = 0;
	let rows = 0;
	for (let r = firstData; r <= rng.end.row; r++) {
		const row = s.rows[r];
		if (!row) continue;
		const end = Math.min(rng.end.col, row.length - 1);
		let any = false;
		let present = 0;
		for (let c = rng.start.col; c <= end; c++) {
			const v = row[c];
			if (v === void 0 || v === null) continue;
			if (isCellObject(v) && (v.value === void 0 || v.value === null) && !v.formula) continue;
			present++;
			any = true;
		}
		if (!any) continue;
		rows++;
		padding += width - present;
		if (padding > max) throw new LimitError("LIMIT_EXCEEDED", `The dataset needs more than maxCells (${max}) empty fields: ${rows} data rows × ${width} columns hold few cells. Read a narrower range or set maxColumns.`, { details: {
			limit: "maxCells",
			value: padding,
			max,
			rows,
			columns: width
		} });
	}
}
/** @internal */
function toDatasetDetailed(sheet, options = {}, budget) {
	const s = sheet;
	const rng = options.range ? decodeRange(options.range) : s.dimension ? decodeRange(s.dimension) : usedRange(s);
	if (!rng) return {
		columns: [],
		data: [],
		rowNumbers: [],
		totalsSkipped: false,
		range: void 0
	};
	const headerRow = options.headerRow ?? 0;
	if (headerRow !== false && (!Number.isInteger(headerRow) || headerRow < 0)) throw columnError(`headerRow must be a non-negative integer or false, got ${String(headerRow)}.`);
	const headerRows = options.headerRows ?? 1;
	if (!Number.isInteger(headerRows) || headerRows < 1) throw columnError(`headerRows must be a positive integer, got ${String(headerRows)}.`);
	const join = options.join ?? " / ";
	if (typeof join !== "string") throw new TypeError("join must be a string");
	const asCell = options.values === "cell";
	const titleOf = headerRow === false ? void 0 : headerRows === 1 ? (c) => cellText(s.rows[headerRow]?.[c]).trim() : multiRowTitles(s, headerRow, headerRows, join, rng.start.col);
	const columns = [];
	const used = /* @__PURE__ */ new Map();
	for (let c = rng.start.col; c <= rng.end.col; c++) {
		const letter = encodeCol(c);
		const title = titleOf ? titleOf(c) : letter;
		const base = title === "" ? letter : title;
		const n = (used.get(base) ?? 0) + 1;
		used.set(base, n);
		columns.push({
			title,
			key: n === 1 ? base : `${base}_${n}`,
			letter
		});
	}
	const data = [];
	const rowNumbers = [];
	let lastRaw;
	const firstData = headerRow === false ? rng.start.row : Math.max(rng.start.row, headerRow + headerRows);
	if (budget) checkPadding(s, rng, firstData, budget.maxCells);
	for (let r = firstData; r <= rng.end.row; r++) {
		const row = s.rows[r];
		if (!row) continue;
		let any = false;
		const obj = Object.create(null);
		columns.forEach(({ key }, k) => {
			const c = row[rng.start.col + k];
			if (!(c === void 0 || c === null || isCellObject(c) && (c.value === void 0 || c.value === null) && !c.formula)) any = true;
			obj[key] = asCell ? c === void 0 ? null : isCellObject(c) ? c : { value: c } : c === void 0 || c === null ? null : isCellObject(c) ? c.value ?? null : c;
		});
		if (any) {
			data.push(obj);
			rowNumbers.push(r + 1);
			lastRaw = row.slice(rng.start.col, rng.end.col + 1);
		}
	}
	const skipTotals = options.skipTotals ?? "auto";
	let totalsSkipped = false;
	if (data.length && (skipTotals === true || skipTotals === "auto" && lastRaw && isTotalsRow(lastRaw))) {
		data.pop();
		rowNumbers.pop();
		totalsSkipped = true;
	}
	return {
		columns,
		data,
		rowNumbers,
		totalsSkipped,
		range: encodeRange(rng)
	};
}
/**
* Titles of a header spanning several rows: the text of each row joined,
* with merged cells expanded (a group title merged across columns prefixes
* each of them) and a cell merged down through the rows counted once.
*
* Without merges (CSV), a group title is written once, over the first of its
* columns: "Q1," over "Jan,Feb". So an empty, unmerged cell in an upper header
* row takes the nearest non-empty cell to its left in that row, as long as
* the column has text in a lower header row (it is a sub-column). The fill
* stops at the table's first column and at a merged cell, whose extent the
* merge already gives.
*/
function multiRowTitles(s, top, count, join, firstCol) {
	const bottom = top + count - 1;
	const merges = (s.merges ?? []).map((m) => decodeRange(m)).filter((m) => m.start.row <= bottom && m.end.row >= top);
	const mergeAt = (r, c) => merges.find((x) => r >= x.start.row && r <= x.end.row && c >= x.start.col && c <= x.end.col);
	const textAt = (r, c) => cellText(s.rows[r]?.[c]).trim();
	const filledFromLeft = (r, c) => {
		for (let k = c - 1; k >= firstCol; k--) {
			if (mergeAt(r, k)) return "";
			const t = textAt(r, k);
			if (t !== "") return t;
		}
		return "";
	};
	return (c) => {
		const parts = [];
		let last;
		for (let r = top; r <= bottom; r++) {
			const m = mergeAt(r, c);
			const id = m ?? `${r}`;
			if (id === last) continue;
			last = id;
			let text = m ? cellText(s.rows[m.start.row]?.[m.start.col]).trim() : textAt(r, c);
			if (text === "" && !m && r < bottom) {
				let subColumn = false;
				for (let q = r + 1; q <= bottom && !subColumn; q++) subColumn = mergeAt(q, c) === void 0 && textAt(q, c) !== "";
				if (subColumn) text = filledFromLeft(r, c);
			}
			if (text !== "") parts.push(text);
		}
		return parts.join(join);
	};
}
//#endregion
//#region node_modules/javascript-excel/dist/index.js
/** Package version. Set from package.json by `npm run version-packages` (scripts/sync-version.mjs); a unit test checks it. */
var VERSION = "2.6.0";
//#endregion
export { XLSX_MIME as a, mergeStyles as c, toDataset as i, sanitizeSheetName as l, fromDataset as n, toBlob as o, fromDatasets as r, toUint8Array as s, VERSION as t, validateSheetName as u };
