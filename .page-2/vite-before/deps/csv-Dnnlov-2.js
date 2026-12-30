import { i as EnvironmentError, o as FormatError, r as CsvError, s as LimitError } from "./dates-CIL1z9EY-DL89Gle2.js";
import "./warnings-BPz1Ia3s-3zdQuTMp.js";
import { a as inputTooLarge, i as inferValue, n as checkBlobSize, r as checkMaxWarnings, s as toBytes, t as WarningCap } from "./infer-DuSahY5i-BN37zK7L.js";
//#region node_modules/javascript-excel/dist/csv-5jVhfM5l.js
/**
* Bytes -> text for readCsv (docs/api.md §5.3): a UTF-8, UTF-16LE or UTF-16BE
* BOM wins; otherwise the `encoding` label applies (default utf-8). Invalid
* bytes become U+FFFD and the caller adds a CSV_INVALID_ENCODING warning.
*
* `encoding: 'auto'` (JSE-73): a BOM still wins; otherwise strict UTF-8, then
* strict Windows-1252 (the five bytes it leaves undefined are not text). Bytes
* that are neither throw FormatError CSV_INVALID_ENCODING.
*
* The binary check (`findBinary`) looks at the decoded text.
*/
function decoderCtor() {
	const Ctor = globalThis.TextDecoder;
	if (typeof Ctor !== "function") throw new EnvironmentError("ENVIRONMENT_UNSUPPORTED", "TextDecoder is not available in this runtime.", { details: { api: "TextDecoder" } });
	return Ctor;
}
function sniffBom(bytes) {
	if (bytes[0] === 239 && bytes[1] === 187 && bytes[2] === 191) return {
		encoding: "utf-8",
		length: 3
	};
	if (bytes[0] === 255 && bytes[1] === 254) return {
		encoding: "utf-16le",
		length: 2
	};
	if (bytes[0] === 254 && bytes[1] === 255) return {
		encoding: "utf-16be",
		length: 2
	};
}
function decodeBytes(bytes, label) {
	const Ctor = decoderCtor();
	const sniffed = sniffBom(bytes);
	const encoding = sniffed ? sniffed.encoding : label;
	const bomBytes = sniffed ? sniffed.length : 0;
	const body = sniffed ? bytes.subarray(bomBytes) : bytes;
	let strict;
	try {
		strict = new Ctor(encoding, {
			fatal: true,
			ignoreBOM: true
		});
	} catch {
		throw new TypeError(`encoding ${JSON.stringify(label)} is not supported by this runtime's TextDecoder`);
	}
	const canonical = strict.encoding;
	try {
		return {
			text: strict.decode(body),
			bom: sniffed !== void 0,
			encoding,
			canonical,
			invalid: false,
			bomBytes
		};
	} catch {
		return {
			text: new Ctor(encoding, {
				fatal: false,
				ignoreBOM: true
			}).decode(body),
			bom: sniffed !== void 0,
			encoding,
			canonical,
			invalid: true,
			bomBytes
		};
	}
}
/** The bytes Windows-1252 leaves undefined (WHATWG's decoder maps them to C1 controls). */
function isUndefined1252(b) {
	return b === 129 || b === 141 || b === 143 || b === 144 || b === 157;
}
/** `encoding: 'auto'`: BOM, else strict UTF-8, else strict Windows-1252, else CSV_INVALID_ENCODING. */
function decodeAuto(bytes) {
	const Ctor = decoderCtor();
	const sniffed = sniffBom(bytes);
	if (sniffed) try {
		return {
			text: new Ctor(sniffed.encoding, {
				fatal: true,
				ignoreBOM: true
			}).decode(bytes.subarray(sniffed.length)),
			bom: true,
			encoding: sniffed.encoding,
			canonical: sniffed.encoding,
			invalid: false,
			bomBytes: sniffed.length
		};
	} catch {
		throw new FormatError("CSV_INVALID_ENCODING", `The input starts with a ${sniffed.encoding} byte order mark but is not valid ${sniffed.encoding}.`, { details: { encodings: [sniffed.encoding] } });
	}
	try {
		return {
			text: new Ctor("utf-8", {
				fatal: true,
				ignoreBOM: true
			}).decode(bytes),
			bom: false,
			encoding: "utf-8",
			canonical: "utf-8",
			invalid: false,
			bomBytes: 0
		};
	} catch {}
	for (let i = 0; i < bytes.length; i++) if (isUndefined1252(bytes[i])) throw new FormatError("CSV_INVALID_ENCODING", `The input is neither valid UTF-8 nor valid Windows-1252 (byte ${i} is undefined in Windows-1252).`, { details: {
		encodings: ["utf-8", "windows-1252"],
		byteOffset: i
	} });
	return {
		text: new Ctor("windows-1252", { ignoreBOM: true }).decode(bytes),
		bom: false,
		encoding: "windows-1252",
		canonical: "windows-1252",
		invalid: false,
		bomBytes: 0
	};
}
/**
* True for a character rejectBinary refuses: C0 controls other than TAB, LF, VT, FF,
* CR and ESC, and DEL; with `c1`, also U+0080..U+009F (Windows-1252 text, where only
* the undefined bytes decode to them).
*/
function isBinaryChar(c, c1) {
	if (c < 32) return c < 9 || c > 13 && c !== 27;
	if (c === 127) return true;
	return c1 && c >= 128 && c <= 159;
}
/** Index of the first refused character in text[from, to), or -1. Linear; stops at the first hit. */
function findBinary(text, from, to, c1) {
	const end = Math.min(to, text.length);
	for (let i = from; i < end; i++) {
		const c = text.charCodeAt(i);
		if ((c < 32 || c >= 127) && isBinaryChar(c, c1)) return i;
	}
	return -1;
}
/**
* Byte offset in the input of character `index` of text decoded without
* replacements, for the encodings where that is exact; undefined otherwise.
*/
function byteOffsetOf(d, index) {
	if (d.invalid) return void 0;
	switch (d.canonical) {
		case "utf-8": {
			let n = d.bomBytes;
			for (let i = 0; i < index; i++) {
				const c = d.text.charCodeAt(i);
				if (c < 128) n += 1;
				else if (c < 2048) n += 2;
				else if (c >= 55296 && c <= 56319) {
					n += 4;
					i++;
				} else n += 3;
			}
			return n;
		}
		case "utf-16le":
		case "utf-16be": return d.bomBytes + 2 * index;
		case "windows-1252": return d.bomBytes + index;
		default: return;
	}
}
/** A1 reference for a zero-based row and column, e.g. (2, 1) -> 'B3'. */
function cellRef(row, col) {
	let name = "";
	let n = col + 1;
	while (n > 0) {
		const r = (n - 1) % 26;
		name = String.fromCharCode(65 + r) + name;
		n = Math.floor((n - 1) / 26);
	}
	return `${name}${row + 1}`;
}
/** Default `maxCellTextLength`: 1 Mi UTF-16 code units per field, as `DEFAULT_READ_LIMITS` for xlsx (JSE-58). */
var DEFAULT_MAX_CELL_TEXT_LENGTH = 1048576;
/**
* Default `maxColumns`: fields in one record (JSE-68). 1 Mi, 64 times Excel's 16,384 columns and
* beyond any spreadsheet's width, so it refuses no CSV file that 2.3 read; a record that wide is
* at least 1 MiB of text, so the rows parseCsv returns stay linear in the input.
*/
var DEFAULT_MAX_COLUMNS = 1048576;
/** Default `maxWarnings`: warnings kept per parse before the cap (internal/warning-cap.ts) applies. */
var MAX_WARNINGS = 1e3;
var CANDIDATES = [
	",",
	";",
	"	",
	"|"
];
var SNIFF_RECORDS = 20;
var SNIFF_CHARS = 65536;
var LF = 10;
var CR = 13;
/** The resumable state of one parse. */
var CsvParser = class {
	rows = [];
	/** Records read so far, kept or not. */
	rowCount = 0;
	warnings;
	delimiter;
	bom;
	newline;
	done = false;
	text;
	cfg;
	delimCode;
	quoteCode;
	pos;
	line = 1;
	expectedFields = -1;
	cap;
	constructor(text, cfg) {
		validateConfig(cfg);
		this.bom = text.charCodeAt(0) === 65279;
		this.text = text;
		this.pos = this.bom ? 1 : 0;
		this.cfg = cfg;
		this.cap = new WarningCap(cfg.maxWarnings);
		this.warnings = this.cap.warnings;
		this.delimiter = cfg.delimiter !== "auto" ? cfg.delimiter : cfg.delimiterCandidates === void 0 ? detectDelimiter(text, this.pos, cfg.quote) : detectFromCandidates(text, this.pos, cfg.quote, cfg.delimiterCandidates);
		this.delimCode = this.delimiter.charCodeAt(0);
		this.quoteCode = cfg.quote.charCodeAt(0);
	}
	/** Characters consumed so far (for chunking). */
	get position() {
		return this.pos;
	}
	/** Parses records until `pos` passes `untilPos` or the input ends. */
	run(untilPos = Number.POSITIVE_INFINITY) {
		const { text, cfg } = this;
		while (!this.done && this.pos < untilPos) {
			if (this.pos >= text.length) {
				this.finish();
				return;
			}
			const startLine = this.line;
			const fields = this.record();
			if (fields.length === 0 && cfg.skipEmptyLines) continue;
			if (this.rowCount >= cfg.maxRows) {
				this.warn("CSV_ROWS_TRUNCATED", `Stopped after maxRows (${cfg.maxRows}) rows; the rest of the input was not read.`, void 0, false);
				this.finish();
				return;
			}
			const rowIndex = this.rowCount++;
			if (fields.length > 0) {
				if (this.expectedFields === -1) this.expectedFields = fields.length;
				else if (fields.length !== this.expectedFields) this.warn("CSV_FIELD_COUNT", `Row ${rowIndex + 1} (line ${startLine}) has ${fields.length} fields; the first row has ${this.expectedFields}.`, cellRef(rowIndex, 0));
			}
			if (cfg.keepRows) this.rows.push(cfg.inferTypes ? fields.map((f) => f.quoted ? f.text : inferValue(f.text, cfg.dateZone)) : fields.map((f) => f.text));
		}
	}
	finish() {
		this.done = true;
		const dropped = this.cap.dropped;
		if (dropped) this.warnings.push({
			code: "WARNINGS_TRUNCATED",
			message: `${dropped.total} more warning(s) were not recorded (limit ${this.cfg.maxWarnings}).`,
			dropped
		});
	}
	/** Reads one record starting at `pos`. A blank line gives zero fields. */
	record() {
		const { text } = this;
		const len = text.length;
		const fields = [];
		const first = text.charCodeAt(this.pos);
		if (first === LF || first === CR) {
			this.newlineAt(this.pos);
			return fields;
		}
		for (;;) {
			const col = fields.length;
			const row = this.rowCount;
			let value;
			let quoted = false;
			if (text.charCodeAt(this.pos) === this.quoteCode) {
				quoted = true;
				value = this.quotedField(row, col);
			} else value = this.plainField(row, col);
			this.checkSize(value, row, col);
			this.checkWidth(col, row);
			fields.push({
				text: value,
				quoted
			});
			if (this.pos >= len) return fields;
			if (text.charCodeAt(this.pos) === this.delimCode) {
				this.pos++;
				if (this.pos >= len) {
					this.checkWidth(fields.length, row);
					fields.push({
						text: "",
						quoted: false
					});
					return fields;
				}
				continue;
			}
			this.newlineAt(this.pos);
			return fields;
		}
	}
	/** Consumes the newline at `i` and records the first style seen. */
	newlineAt(i) {
		const { text } = this;
		let nl;
		if (text.charCodeAt(i) === CR) {
			if (text.charCodeAt(i + 1) === LF) {
				nl = "\r\n";
				this.pos = i + 2;
			} else {
				nl = "\r";
				this.pos = i + 1;
			}
		} else {
			nl = "\n";
			this.pos = i + 1;
		}
		this.newline ??= nl;
		this.line++;
	}
	plainField(row, col) {
		const { text, delimCode, quoteCode } = this;
		const len = text.length;
		const start = this.pos;
		let i = start;
		let strayReported = false;
		for (; i < len; i++) {
			const c = text.charCodeAt(i);
			if (c === delimCode || c === LF || c === CR) break;
			if (c === quoteCode && !strayReported) {
				strayReported = true;
				this.warn("CSV_STRAY_QUOTE", `Quote character inside an unquoted field at row ${row + 1}, line ${this.line}; kept as text.`, cellRef(row, col));
			}
		}
		this.pos = i;
		return text.slice(start, i);
	}
	quotedField(row, col) {
		const { text, delimCode, quoteCode } = this;
		const len = text.length;
		const startLine = this.line;
		let i = this.pos + 1;
		let out = "";
		let chunk = i;
		for (;;) {
			if (i >= len) {
				out += text.slice(chunk, i);
				this.pos = i;
				this.warn("CSV_UNTERMINATED_QUOTE", `Quoted field at row ${row + 1}, line ${startLine} is not closed; it runs to the end of the input.`, cellRef(row, col));
				return out;
			}
			const c = text.charCodeAt(i);
			if (c === quoteCode) {
				if (text.charCodeAt(i + 1) === quoteCode) {
					out += text.slice(chunk, i + 1);
					i += 2;
					chunk = i;
					continue;
				}
				out += text.slice(chunk, i);
				i++;
				const next = i < len ? text.charCodeAt(i) : -1;
				if (next === -1 || next === delimCode || next === LF || next === CR) {
					this.pos = i;
					return out;
				}
				this.warn("CSV_STRAY_QUOTE", `Text after the closing quote at row ${row + 1}, line ${this.line}; kept as part of the field.`, cellRef(row, col));
				this.pos = i;
				return out + this.plainFieldNoWarn();
			}
			if (c === LF) this.line++;
			else if (c === CR && text.charCodeAt(i + 1) !== LF) this.line++;
			i++;
		}
	}
	plainFieldNoWarn() {
		const { text, delimCode } = this;
		const len = text.length;
		const start = this.pos;
		let i = start;
		for (; i < len; i++) {
			const c = text.charCodeAt(i);
			if (c === delimCode || c === LF || c === CR) break;
		}
		this.pos = i;
		return text.slice(start, i);
	}
	checkSize(value, row, col) {
		const max = this.cfg.maxFieldBytes;
		if (value.length * 3 > max) {
			const bytes = utf8Length(value);
			if (bytes > max) throw new LimitError("LIMIT_EXCEEDED", `Field at row ${row + 1} is ${bytes} bytes; maxFieldBytes is ${max}.`, { details: {
				limit: "maxFieldBytes",
				value: bytes,
				max,
				ref: cellRef(row, col)
			} });
		}
		const maxText = this.cfg.maxCellTextLength;
		if (value.length > maxText) throw new LimitError("LIMIT_EXCEEDED", `Field at row ${row + 1} is ${value.length} characters; maxCellTextLength is ${maxText}.`, { details: {
			limit: "maxCellTextLength",
			value: value.length,
			max: maxText,
			ref: cellRef(row, col)
		} });
	}
	/**
	* Field `col` (zero-based) of a record, before it is kept: refused past maxColumns (JSE-68). The
	* record read only to find that maxRows was reached is dropped, so it is not checked.
	*/
	checkWidth(col, row) {
		const max = this.cfg.maxColumns;
		if (col < max || row >= this.cfg.maxRows) return;
		throw new LimitError("LIMIT_EXCEEDED", `Row ${row + 1} has more than maxColumns (${max}) fields.`, { details: {
			limit: "maxColumns",
			value: col + 1,
			max,
			ref: cellRef(row, col)
		} });
	}
	warn(code, message, ref, malformed = true) {
		if (this.cfg.strict && malformed) throw new CsvError("CSV_MALFORMED", message, { details: {
			warning: code,
			...ref === void 0 ? {} : { ref },
			line: this.line
		} });
		this.cap.add(ref === void 0 ? {
			code,
			message
		} : {
			code,
			message,
			ref
		});
	}
};
/** UTF-8 length of a string without encoding it. */
function utf8Length(s) {
	let n = 0;
	for (let i = 0; i < s.length; i++) {
		const c = s.charCodeAt(i);
		if (c < 128) n += 1;
		else if (c < 2048) n += 2;
		else if (c >= 55296 && c <= 56319 && i + 1 < s.length && (s.charCodeAt(i + 1) & 64512) === 56320) {
			n += 4;
			i++;
		} else n += 3;
	}
	return n;
}
function validateConfig(cfg) {
	if (cfg.delimiter !== "auto") checkSeparator("delimiter", cfg.delimiter);
	checkSeparator("quote", cfg.quote);
	if (cfg.delimiter === cfg.quote) throw new TypeError("delimiter and quote must differ");
	if (cfg.delimiterCandidates !== void 0) checkCandidates(cfg.delimiterCandidates, cfg.quote);
	if (!(cfg.maxRows >= 0)) throw new TypeError("maxRows must be a non-negative number");
	if (!(cfg.maxFieldBytes > 0)) throw new TypeError("maxFieldBytes must be a positive number");
	if (!(cfg.maxCellTextLength > 0)) throw new TypeError("maxCellTextLength must be a positive number");
	if (!(cfg.maxColumns > 0)) throw new TypeError("maxColumns must be a positive number");
	checkMaxWarnings("maxWarnings", cfg.maxWarnings);
	if (typeof cfg.keepRows !== "boolean") throw new TypeError("keepRows must be a boolean");
}
/** A delimiter or quote: exactly one UTF-16 code unit, not CR or LF. */
function checkSeparator(name, value) {
	if (typeof value !== "string" || value.length !== 1 || value === "\r" || value === "\n") throw new TypeError(`${name} must be a single character other than CR or LF, got ${JSON.stringify(value)}`);
}
/**
* `delimiterCandidates`: a non-empty array of distinct single characters,
* none of them CR, LF or the quote.
*/
function checkCandidates(list, quote) {
	if (!Array.isArray(list) || list.length === 0) throw new TypeError(`delimiterCandidates must be a non-empty array of single characters, got ${JSON.stringify(list)}`);
	const seen = /* @__PURE__ */ new Set();
	for (let i = 0; i < list.length; i++) {
		const d = list[i];
		checkSeparator(`delimiterCandidates[${i}]`, d);
		const c = d;
		if (c === quote) throw new TypeError(`delimiterCandidates[${i}] must differ from the quote character`);
		if (seen.has(c)) throw new TypeError(`delimiterCandidates has a duplicate: ${JSON.stringify(c)}`);
		seen.add(c);
	}
}
/**
* Picks the delimiter from caller-given candidates. A candidate scores the
* number of sampled records that have as many fields as the first record,
* or 0 when it does not split the first record. The highest score wins;
* equal scores (including all 0, or no records) go to the earlier candidate.
*/
function detectFromCandidates(text, start, quote, candidates) {
	const sample = text.slice(start, start + SNIFF_CHARS);
	let best = candidates[0];
	let bestScore = 0;
	for (const d of candidates) {
		const counts = sniffCounts(sample, d, quote.charCodeAt(0));
		const width = counts[0] ?? 0;
		let score = 0;
		if (width > 1) {
			for (const n of counts) if (n === width) score++;
		}
		if (score > bestScore) {
			best = d;
			bestScore = score;
		}
	}
	return best;
}
/**
* Picks the delimiter from `, ; TAB |` by field-count consistency over the
* first records: the candidate whose most common field count (> 1) covers the
* most records wins; ties go to the earlier candidate. Falls back to ','.
*/
function detectDelimiter(text, start, quote) {
	const sample = text.slice(start, start + SNIFF_CHARS);
	let best = ",";
	let bestScore = 0;
	for (const d of CANDIDATES) {
		const counts = sniffCounts(sample, d, quote.charCodeAt(0));
		const freq = /* @__PURE__ */ new Map();
		for (const n of counts) if (n > 1) freq.set(n, (freq.get(n) ?? 0) + 1);
		let score = 0;
		for (const v of freq.values()) if (v > score) score = v;
		if (score > bestScore) {
			best = d;
			bestScore = score;
		}
	}
	return best;
}
/** Field counts of the first records, quote-aware. Blank lines are skipped. */
function sniffCounts(sample, delim, quoteCode) {
	const delimCode = delim.charCodeAt(0);
	const counts = [];
	let fields = 1;
	let inQuotes = false;
	let empty = true;
	for (let i = 0; i < sample.length && counts.length < SNIFF_RECORDS; i++) {
		const c = sample.charCodeAt(i);
		if (inQuotes) {
			if (c === quoteCode) {
				if (sample.charCodeAt(i + 1) === quoteCode) i++;
				else inQuotes = false;
			}
			continue;
		}
		if (c === quoteCode) {
			inQuotes = true;
			empty = false;
		} else if (c === delimCode) {
			fields++;
			empty = false;
		} else if (c === LF || c === CR) {
			if (!empty) counts.push(fields);
			if (c === CR && sample.charCodeAt(i + 1) === LF) i++;
			fields = 1;
			empty = true;
		} else empty = false;
	}
	if (!empty && counts.length < SNIFF_RECORDS) counts.push(fields);
	return counts;
}
/** Records between yields in `readCsv` are bounded by this many characters. */
var CHUNK_CHARS = 1048576;
function parseConfig(options) {
	const o = options ?? {};
	return {
		delimiter: o.delimiter ?? "auto",
		delimiterCandidates: o.delimiterCandidates,
		quote: o.quote ?? "\"",
		inferTypes: o.inferTypes ?? false,
		skipEmptyLines: o.skipEmptyLines ?? false,
		strict: (o.mode ?? "lenient") === "strict",
		maxRows: o.maxRows ?? Number.POSITIVE_INFINITY,
		maxFieldBytes: o.maxFieldBytes ?? 1048576,
		maxCellTextLength: o.maxCellTextLength === void 0 ? DEFAULT_MAX_CELL_TEXT_LENGTH : o.maxCellTextLength,
		maxColumns: o.maxColumns === void 0 ? DEFAULT_MAX_COLUMNS : o.maxColumns,
		dateZone: o.dateZone ?? "local",
		maxWarnings: o.maxWarnings === void 0 ? MAX_WARNINGS : o.maxWarnings,
		keepRows: o.keepRows ?? true
	};
}
function checkMode(options) {
	const mode = options?.mode;
	if (mode !== void 0 && mode !== "lenient" && mode !== "strict") throw new TypeError(`mode must be 'lenient' or 'strict'`);
	const zone = options?.dateZone;
	if (zone !== void 0 && zone !== "local" && zone !== "utc") throw new TypeError(`dateZone must be 'local' or 'utc'`);
}
function result(p, bom, extra, encoding) {
	return {
		rows: p.rows,
		delimiter: p.delimiter,
		newline: p.newline ?? "\r\n",
		bom: bom || p.bom,
		warnings: extra.length ? [...extra, ...p.warnings] : p.warnings,
		...encoding === void 0 ? {} : { encoding }
	};
}
/**
* Decodes (for bytes) and parses CSV without blocking: it yields to the event
* loop between chunks of records and honours `signal`.
*/
async function readCsv(input, options) {
	checkMode(options);
	const rejectBinary = options?.rejectBinary ?? false;
	if (typeof rejectBinary !== "boolean") throw new TypeError("rejectBinary must be a boolean");
	const maxInputBytes = options?.maxInputBytes === void 0 ? Number.POSITIVE_INFINITY : options.maxInputBytes;
	if (typeof maxInputBytes !== "number" || !(maxInputBytes > 0)) throw new TypeError("maxInputBytes must be a positive number");
	const config = parseConfig(options);
	const signal = options?.signal;
	throwIfAborted(signal);
	let text;
	let bom = false;
	let decoded;
	const extra = [];
	if (typeof input === "string") text = input;
	else {
		checkBlobSize(input, maxInputBytes);
		const bytes = await toBytes(input, "readCsv", "a string, ");
		if (bytes.length > maxInputBytes) throw inputTooLarge(bytes.length, maxInputBytes);
		throwIfAborted(signal);
		const label = options?.encoding ?? "utf-8";
		decoded = label === "auto" ? decodeAuto(bytes) : decodeBytes(bytes, label);
		text = decoded.text;
		bom = decoded.bom;
		if (decoded.invalid) {
			const message = `Input is not valid ${decoded.encoding}; invalid bytes were replaced with U+FFFD.`;
			if (options?.mode === "strict") throw new CsvError("CSV_MALFORMED", message, { details: {
				warning: "CSV_INVALID_ENCODING",
				encoding: decoded.encoding
			} });
			extra.push({
				code: "CSV_INVALID_ENCODING",
				message
			});
		}
	}
	if (rejectBinary) {
		const c1 = decoded?.canonical === "windows-1252";
		for (let from = 0; from < text.length; from += CHUNK_CHARS) {
			const at = findBinary(text, from, from + CHUNK_CHARS, c1);
			if (at >= 0) throw binaryInput(text, at, decoded);
			if (from + CHUNK_CHARS < text.length) {
				await yieldToEventLoop();
				throwIfAborted(signal);
			}
		}
	}
	const p = new CsvParser(text, config);
	while (!p.done) {
		p.run(p.position + CHUNK_CHARS);
		if (!p.done) {
			await yieldToEventLoop();
			throwIfAborted(signal);
		}
	}
	return result(p, bom, extra, decoded?.canonical);
}
function binaryInput(text, offset, decoded) {
	const codePoint = text.charCodeAt(offset);
	const byteOffset = decoded === void 0 ? void 0 : byteOffsetOf(decoded, offset);
	const hex = codePoint.toString(16).toUpperCase().padStart(4, "0");
	return new FormatError("CSV_BINARY_INPUT", `The input is not text: control character U+${hex} at character ${offset}${byteOffset === void 0 ? "" : ` (byte ${byteOffset})`}.`, { details: {
		offset,
		...byteOffset === void 0 ? {} : { byteOffset },
		codePoint,
		...decoded === void 0 ? {} : { encoding: decoded.canonical }
	} });
}
function throwIfAborted(signal) {
	if (signal?.aborted) throw signal.reason ?? abortError();
}
function abortError() {
	const err = /* @__PURE__ */ new Error("The operation was aborted.");
	err.name = "AbortError";
	return err;
}
function yieldToEventLoop() {
	const st = globalThis.setTimeout;
	return new Promise((resolve) => {
		if (typeof st === "function") st(resolve, 0);
		else Promise.resolve().then(resolve);
	});
}
//#endregion
export { readCsv };
