import { s as LimitError } from "./dates-CIL1z9EY-DL89Gle2.js";
import { t as isDataLossWarning } from "./warnings-BPz1Ia3s-3zdQuTMp.js";
//#region node_modules/javascript-excel/dist/infer-DuSahY5i.js
/** The maxInputBytes error, as the zip reader words it (JSE-73). */
function inputTooLarge(value, max) {
	return new LimitError("LIMIT_EXCEEDED", `Input size exceeds the maxInputBytes limit (${max}).`, { details: {
		limit: "maxInputBytes",
		value,
		max
	} });
}
/** A Blob (anything with a numeric `size` that is not a buffer) larger than `max` is refused before it is read. */
function checkBlobSize(input, max) {
	if (input instanceof ArrayBuffer || ArrayBuffer.isView(input) || typeof input !== "object" || input === null) return;
	const size = input.size;
	if (typeof size === "number" && size > max) throw inputTooLarge(size, max);
}
/** Uint8Array (Node Buffer included), ArrayBuffer, any ArrayBufferView, or a Blob -> Uint8Array. */
async function toBytes(input, fn, also = "") {
	if (input instanceof Uint8Array) return input;
	if (input instanceof ArrayBuffer) return new Uint8Array(input);
	if (typeof input === "object" && input !== null && typeof input.arrayBuffer === "function") return new Uint8Array(await input.arrayBuffer());
	if (ArrayBuffer.isView(input)) {
		const v = input;
		return new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
	}
	throw new TypeError(`${fn}: input must be ${also}a Uint8Array, ArrayBuffer or Blob`);
}
/**
* The warning cap shared by the xlsx reader and the CSV parser (docs/api.md
* §7.3). Internal.
*
* Until `max` warnings are kept, every warning is kept, as in 2.0.0. After
* that, informational warnings are dropped, and a data-loss warning is still
* kept while fewer than DATA_LOSS_PER_CODE of its code have been kept since
* the start. So the list stays bounded (at most `max`, plus one
* WARNINGS_TRUNCATED, plus DATA_LOSS_PER_CODE per data-loss code), and every
* kind of data loss that occurred is in it.
*/
var WarningCap = class {
	max;
	warnings = [];
	/** Null until the first drop. */
	dropped = null;
	full = false;
	kept = /* @__PURE__ */ new Map();
	constructor(max) {
		this.max = max;
	}
	/**
	* Keeps or counts `w`. Returns true when it was kept; `firstDrop` is called
	* once, at the first warning that is not.
	*/
	add(w, firstDrop) {
		const loss = isDataLossWarning(w.code);
		if (!this.full && this.warnings.length >= this.max) this.full = true;
		const n = loss ? this.kept.get(w.code) ?? 0 : 0;
		if (this.full && (!loss || n >= 100)) {
			const first = this.dropped === null;
			const d = this.dropped ??= {
				total: 0,
				dataLoss: 0,
				byCode: {}
			};
			d.total++;
			if (loss) d.dataLoss++;
			d.byCode[w.code] = (d.byCode[w.code] ?? 0) + 1;
			if (first) firstDrop?.(d);
			return false;
		}
		if (loss) this.kept.set(w.code, n + 1);
		this.warnings.push(w);
		return true;
	}
};
/** Validates a `maxWarnings` value as `read` does for `limits.maxWarnings`. */
function checkMaxWarnings(name, v) {
	if (typeof v !== "number" || !(v > 0)) throw new TypeError(`${name} must be a positive number`);
}
var NUMBER = /^[+-]?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/;
var FRACTION = /^[+-]?\.\d+(?:[eE][+-]?\d+)?$/;
var ISO = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?(Z|[+-]\d{2}:?\d{2})?)?$/;
function inferValue(text, zone) {
	const len = text.length;
	if (len === 0 || len > 64) return text;
	const c = text.charCodeAt(0);
	if (c === 84 || c === 116 || c === 70 || c === 102) {
		if (text === "TRUE" || text === "true") return true;
		if (text === "FALSE" || text === "false") return false;
		return text;
	}
	if (!(c >= 48 && c <= 57 || c === 43 || c === 45 || c === 46)) return text;
	if (NUMBER.test(text) || FRACTION.test(text)) {
		const n = Number(text);
		if (!Number.isFinite(n)) return text;
		if (!/[.eE]/.test(text) && !Number.isSafeInteger(n)) return text;
		return n;
	}
	if (len >= 10 && text.charCodeAt(4) === 45) {
		const d = parseIsoDate(text, zone);
		if (d) return d;
	}
	return text;
}
/** Parses an ISO 8601 date or date-time; without an offset, `zone` applies. */
function parseIsoDate(text, zone) {
	const m = ISO.exec(text);
	if (!m) return void 0;
	const y = +m[1];
	const mo = +m[2];
	const d = +m[3];
	const h = m[4] === void 0 ? 0 : +m[4];
	const mi = m[5] === void 0 ? 0 : +m[5];
	const s = m[6] === void 0 ? 0 : +m[6];
	const ms = m[7] === void 0 ? 0 : +m[7].padEnd(3, "0");
	if (mo < 1 || mo > 12 || d < 1 || d > daysInMonth(y, mo) || h > 23 || mi > 59 || s > 59) return void 0;
	const offset = m[8];
	let t;
	if (offset === void 0) {
		if (zone === "utc") t = Date.UTC(y, mo - 1, d, h, mi, s, ms);
		else {
			const local = new Date(y, mo - 1, d, h, mi, s, ms);
			if (y < 100) local.setFullYear(y);
			t = local.getTime();
		}
		if (zone === "utc" && y < 100) {
			const u = new Date(t);
			u.setUTCFullYear(y);
			t = u.getTime();
		}
	} else {
		t = Date.UTC(y, mo - 1, d, h, mi, s, ms);
		if (y < 100) {
			const u = new Date(t);
			u.setUTCFullYear(y);
			t = u.getTime();
		}
		if (offset !== "Z") {
			const sign = offset[0] === "-" ? -1 : 1;
			const digits = offset.slice(1).replace(":", "");
			const oh = +digits.slice(0, 2);
			const om = +digits.slice(2, 4);
			if (oh > 23 || om > 59) return void 0;
			t -= sign * (oh * 60 + om) * 6e4;
		}
	}
	const date = new Date(t);
	return Number.isNaN(date.getTime()) ? void 0 : date;
}
function daysInMonth(y, m) {
	if (m === 2) return y % 4 === 0 && y % 100 !== 0 || y % 400 === 0 ? 29 : 28;
	return m === 4 || m === 6 || m === 9 || m === 11 ? 30 : 31;
}
//#endregion
export { inputTooLarge as a, inferValue as i, checkBlobSize as n, parseIsoDate as o, checkMaxWarnings as r, toBytes as s, WarningCap as t };
