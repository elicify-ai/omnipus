import { i as EnvironmentError, o as FormatError, s as LimitError } from "./dates-CIL1z9EY-DL89Gle2.js";
//#region node_modules/javascript-excel/dist/dos-time-BEAyK3U8.js
/** Rejects with `signal.reason`, the same as fetch. */
function throwIfAborted(signal) {
	if (signal?.aborted) throw signal.reason ?? /* @__PURE__ */ new Error("The operation was aborted.");
}
function concatBytes(parts) {
	if (parts.length === 1) return parts[0];
	let total = 0;
	for (const p of parts) total += p.length;
	const out = new Uint8Array(total);
	let offset = 0;
	for (const p of parts) {
		out.set(p, offset);
		offset += p.length;
	}
	return out;
}
/** Little-endian writer into a fixed-size buffer. */
var ByteWriter = class {
	bytes;
	view;
	pos = 0;
	constructor(size) {
		this.bytes = new Uint8Array(size);
		this.view = new DataView(this.bytes.buffer);
	}
	u16(v) {
		this.view.setUint16(this.pos, v, true);
		this.pos += 2;
	}
	u32(v) {
		this.view.setUint32(this.pos, v >>> 0, true);
		this.pos += 4;
	}
	raw(b) {
		this.bytes.set(b, this.pos);
		this.pos += b.length;
	}
};
var clock = (() => {
	const perf = globalThis.performance;
	return perf && typeof perf.now === "function" ? () => perf.now() : () => Date.now();
})();
/** Wraps a progress callback: monotonic ratio, throttled. Returns undefined when there is no callback. */
function throttleProgress(cb, intervalMs = 50) {
	if (!cb) return void 0;
	let last = -Infinity;
	let lastPhase;
	let lastSheet;
	let ratio = 0;
	return (p) => {
		ratio = Math.min(1, Math.max(ratio, p.ratio));
		const now = clock();
		if (!(p.phase !== lastPhase || p.sheet !== lastSheet) && ratio < 1 && now - last < intervalMs) return;
		last = now;
		lastPhase = p.phase;
		lastSheet = p.sheet;
		const out = {
			phase: p.phase,
			ratio
		};
		if (p.sheet !== void 0) out.sheet = p.sheet;
		cb(out);
	};
}
function macrotask() {
	const g = globalThis;
	const si = g.setImmediate;
	if (typeof si === "function") return () => new Promise((r) => void si(r));
	const MC = g.MessageChannel;
	if (typeof MC === "function") return () => new Promise((r) => {
		const ch = new MC();
		ch.port1.onmessage = () => {
			ch.port1.close();
			r();
		};
		ch.port2.postMessage(null);
	});
	const st = g.setTimeout;
	if (typeof st === "function") return () => new Promise((r) => void st(r, 0));
	return () => Promise.resolve();
}
/** A check to await between chunks of work: yields a macrotask once `budgetMs` has passed. */
function createYielder(budgetMs = 16) {
	const perf = globalThis.performance;
	const now = perf && typeof perf.now === "function" ? () => perf.now() : () => Date.now();
	const wait = macrotask();
	let last = now();
	return () => {
		if (now() - last < budgetMs) return void 0;
		return wait().then(() => {
			last = now();
		});
	};
}
/**
* Minimal structural types for the web platform APIs the engine uses.
*
* The package compiles against `lib: ES2022` with no DOM or Node types, so the
* published declarations never depend on a consumer's `lib` setting. These
* interfaces describe only the members the engine calls. They are internal and
* never appear in a public signature.
*/
var g = globalThis;
function missing(api) {
	return new EnvironmentError("ENVIRONMENT_UNSUPPORTED", `${api} is not available in this runtime. javascript-excel needs Node.js 22 or later, or a browser with CompressionStream('deflate-raw') support.`, { details: { api } });
}
/** Creates a raw-DEFLATE compression or decompression stream, or throws ENVIRONMENT_UNSUPPORTED. */
function createStream(kind) {
	const name = kind === "compress" ? "CompressionStream" : "DecompressionStream";
	const Ctor = kind === "compress" ? g.CompressionStream : g.DecompressionStream;
	if (typeof Ctor !== "function") throw missing(name);
	try {
		return new Ctor("deflate-raw");
	} catch (cause) {
		const err = missing(`${name}('deflate-raw')`);
		err.cause = cause;
		throw err;
	}
}
var encoder;
var strictDecoder;
function encodeUtf8(text) {
	if (!encoder) {
		if (typeof g.TextEncoder !== "function") throw missing("TextEncoder");
		encoder = new g.TextEncoder();
	}
	return encoder.encode(text);
}
/** Decodes UTF-8 and throws a TypeError on invalid bytes. */
function decodeUtf8Strict(bytes) {
	if (!strictDecoder) {
		if (typeof g.TextDecoder !== "function") throw missing("TextDecoder");
		strictDecoder = new g.TextDecoder("utf-8", { fatal: true });
	}
	return strictDecoder.decode(bytes);
}
var ignore = () => {};
/** Compressed bytes written to the decompressor at a time. */
var INFLATE_SLICE = 262144;
async function deflateRaw(chunks, signal) {
	throwIfAborted(signal);
	const stream = createStream("compress");
	const writer = stream.writable.getWriter();
	const reader = stream.readable.getReader();
	const out = [];
	const reading = (async () => {
		for (;;) {
			const r = await reader.read();
			if (r.done) return;
			if (r.value) out.push(r.value);
		}
	})();
	try {
		for await (const chunk of chunks) {
			throwIfAborted(signal);
			if (chunk.length > 0) await writer.write(chunk);
		}
		throwIfAborted(signal);
		await writer.close();
		await reading;
	} catch (err) {
		writer.abort(err).catch(ignore);
		reader.cancel(err).catch(ignore);
		await reading.catch(ignore);
		throw err;
	}
	return concatBytes(out);
}
async function* inflateRaw(data, limits, signal) {
	throwIfAborted(signal);
	const stream = createStream("decompress");
	const writer = stream.writable.getWriter();
	const reader = stream.readable.getReader();
	const writing = (async () => {
		for (let at = 0; at < data.length; at += INFLATE_SLICE) await writer.write(data.subarray(at, at + INFLATE_SLICE));
		await writer.close();
	})();
	writing.catch(ignore);
	let produced = 0;
	let finished = false;
	try {
		for (;;) {
			throwIfAborted(signal);
			let r;
			try {
				r = await reader.read();
			} catch (cause) {
				throw new FormatError("ZIP_INVALID", "Invalid or truncated DEFLATE data.", { cause });
			}
			if (r.done) break;
			const chunk = r.value;
			if (!chunk || chunk.length === 0) continue;
			produced += chunk.length;
			if (produced > limits.maxOutputBytes) throw new LimitError("LIMIT_EXCEEDED", `Decompressed entry exceeds ${limits.maxOutputBytes} bytes.`, { details: {
				limit: "maxEntryBytes",
				value: produced,
				max: limits.maxOutputBytes
			} });
			if (produced > 1048576 && produced / Math.max(1, data.length) > limits.maxRatio) throw new LimitError("LIMIT_EXCEEDED", `Compression ratio exceeds ${limits.maxRatio}.`, { details: {
				limit: "maxRatio",
				value: produced / Math.max(1, data.length),
				max: limits.maxRatio
			} });
			yield chunk;
		}
		try {
			await writing;
		} catch (cause) {
			throw new FormatError("ZIP_INVALID", "Invalid or truncated DEFLATE data.", { cause });
		}
		finished = true;
	} finally {
		if (!finished) {
			reader.cancel().catch(ignore);
			writer.abort().catch(ignore);
		}
	}
}
/** The default codec: native CompressionStream / DecompressionStream('deflate-raw'). */
var nativeCodec = {
	deflateRaw,
	inflateRaw
};
/**
* CRC-32 as used by zip (ISO 3309 / ITU-T V.42): reflected polynomial
* 0xEDB88320, initial value and final XOR 0xFFFFFFFF.
*
* Slicing-by-8 tables: 8 KiB, built lazily on first use so importing the
* module costs nothing. Slicing-by-8 measured 1,150–1,270 MB/s against
* 850–940 MB/s for slicing-by-4 on Node 24 (JSE-8).
*/
var tables;
function buildTables() {
	const t = /* @__PURE__ */ new Uint32Array(2048);
	for (let n = 0; n < 256; n++) {
		let c = n;
		for (let k = 0; k < 8; k++) c = c & 1 ? 3988292384 ^ c >>> 1 : c >>> 1;
		t[n] = c >>> 0;
	}
	for (let n = 0; n < 256; n++) {
		let c = t[n];
		for (let k = 1; k < 8; k++) {
			c = t[c & 255] ^ c >>> 8;
			t[k * 256 + n] = c >>> 0;
		}
	}
	return t;
}
/**
* Returns the CRC-32 of `data`. Pass the previous result as `crc` to continue
* over several chunks: `crc32(b, crc32(a))` equals `crc32(a + b)`.
*/
function crc32(data, crc = 0) {
	const t = tables ??= buildTables();
	let c = ~crc >>> 0;
	const n = data.length;
	let i = 0;
	for (const end = n - n % 8; i < end; i += 8) {
		c ^= data[i] | data[i + 1] << 8 | data[i + 2] << 16 | data[i + 3] << 24;
		const hi = data[i + 4] | data[i + 5] << 8 | data[i + 6] << 16 | data[i + 7] << 24;
		c = t[1792 + (c & 255)] ^ t[1536 + (c >>> 8 & 255)] ^ t[1280 + (c >>> 16 & 255)] ^ t[1024 + (c >>> 24)] ^ t[768 + (hi & 255)] ^ t[512 + (hi >>> 8 & 255)] ^ t[256 + (hi >>> 16 & 255)] ^ t[hi >>> 24];
	}
	for (; i < n; i++) c = t[(c ^ data[i]) & 255] ^ c >>> 8;
	return ~c >>> 0;
}
var MIN_MS = Date.UTC(1980, 0, 1);
var MAX_MS = Date.UTC(2107, 11, 31, 23, 59, 58);
function toDosDateTime(d) {
	let ms = d.getTime();
	if (!Number.isFinite(ms) || ms < MIN_MS) ms = MIN_MS;
	else if (ms > MAX_MS) ms = MAX_MS;
	const u = new Date(ms);
	return {
		date: u.getUTCFullYear() - 1980 << 9 | u.getUTCMonth() + 1 << 5 | u.getUTCDate(),
		time: u.getUTCHours() << 11 | u.getUTCMinutes() << 5 | u.getUTCSeconds() >> 1
	};
}
function fromDosDateTime(date, time) {
	const year = 1980 + (date >>> 9);
	const month = Math.max(1, date >>> 5 & 15) - 1;
	const day = Math.max(1, date & 31);
	return new Date(Date.UTC(year, month, day, time >>> 11, time >>> 5 & 63, (time & 31) * 2));
}
//#endregion
//#region node_modules/javascript-excel/dist/warnings-BPz1Ia3s.js
/**
* Which codes mean that data was lost: a value was dropped, replaced, cut or
* decoded wrongly, or rows or parts are missing (docs/api.md §7.3). The others
* are informational: the data is all there, perhaps in another form.
* Typed as a full record, so a new code cannot be added without classifying it.
*/
var WARNING_DATA_LOSS = Object.freeze({
	UNSUPPORTED_PART: true,
	INVALID_STYLE_INDEX: false,
	INVALID_SHARED_STRING: true,
	CELL_OUT_OF_BOUNDS: true,
	INVALID_CELL_REF: true,
	DUPLICATE_CELL: true,
	INVALID_DATE_SERIAL: false,
	SHARED_FORMULA_UNRESOLVED: true,
	MISSING_PART: true,
	BROKEN_OPTIONAL_PART: true,
	HYPERLINK_RANGE_REDUCED: true,
	SPLIT_PANE_IGNORED: false,
	ROWS_TRUNCATED: true,
	COERCION_FAILED: false,
	NON_FINITE_NUMBER: true,
	HYPERLINK_DROPPED: true,
	CSV_UNTERMINATED_QUOTE: true,
	CSV_STRAY_QUOTE: false,
	CSV_FIELD_COUNT: false,
	CSV_INVALID_ENCODING: true,
	CSV_ROWS_TRUNCATED: true,
	WARNINGS_TRUNCATED: false
});
/**
* True when the warning (or code) means data was lost: a value was dropped,
* replaced, cut or decoded wrongly, or rows or parts are missing. The warning
* cap never hides a kind of data loss, so checking every returned warning is
* enough to refuse a damaged file. Unknown codes give false.
*/
function isDataLossWarning(warning) {
	const code = typeof warning === "string" ? warning : warning.code;
	return Object.prototype.hasOwnProperty.call(WARNING_DATA_LOSS, code) && WARNING_DATA_LOSS[code];
}
//#endregion
export { createYielder as a, fromDosDateTime as c, throwIfAborted as d, toDosDateTime as f, crc32 as i, nativeCodec as l, ByteWriter as n, decodeUtf8Strict as o, concatBytes as r, encodeUtf8 as s, isDataLossWarning as t, throttleProgress as u };
