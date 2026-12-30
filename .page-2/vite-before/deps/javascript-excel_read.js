import { n as serialToDate, o as FormatError, s as LimitError } from "./dates-CIL1z9EY-DL89Gle2.js";
import { a as createYielder, c as fromDosDateTime, d as throwIfAborted$1, i as crc32, l as nativeCodec, o as decodeUtf8Strict, r as concatBytes, t as isDataLossWarning, u as throttleProgress } from "./warnings-BPz1Ia3s-3zdQuTMp.js";
import { n as isDateFormat } from "./numfmt-Ci_oW11p-Cp7PJUH3.js";
import { o as parseIsoDate, s as toBytes, t as WarningCap } from "./infer-DuSahY5i-BN37zK7L.js";
//#region node_modules/javascript-excel/dist/read-CrI550TK.js
/** Default limits (docs/api.md §5.2; the measurements behind each value are listed there). */
var DEFAULT_LIMITS = Object.freeze({
	maxInputBytes: 268435456,
	maxEntries: 1e4,
	maxEntryBytes: 536870912,
	maxTotalBytes: 1073741824,
	maxRatio: 1e3,
	maxXmlDepth: 64,
	maxXmlTokenLength: 16777216,
	maxSheets: 1e4,
	maxCells: 1e7,
	maxItems: 1e7,
	maxSharedStrings: 5e6,
	maxCellTextLength: 1048576,
	maxColumns: 16384,
	maxWarnings: 1e3
});
function head(s) {
	let end = 64;
	const c = s.charCodeAt(end - 1);
	if (c >= 55296 && c <= 56319) end--;
	return s.slice(0, end);
}
/** `s` itself when short; else its start, `…` and its length: `abc… (16000000 characters)`. */
function excerpt(s) {
	return s.length <= 128 ? s : `${head(s)}… (${s.length} characters)`;
}
/**
* Streaming XML pull tokenizer for the reader (docs/api.md §5.2, §8). Internal.
*
* - Push-fed: `feed()` text chunks as they are inflated, then `end()`. Only
*   the unfinished tail of a chunk is kept, so a part is never held whole.
* - Linear in the input, however the chunks fall (JSE-43). An unfinished
*   token (tag, comment, CDATA section, PI) is collected as a list of chunks;
*   each new chunk alone is searched for the token's end, with the scan state
*   (the open quote of a start tag, or the last characters that may begin a
*   `-->`) carried over. The chunks are joined once, when the end is found.
*   One token is limited to `maxXmlTokenLength` characters while it is read.
*   Text is never collected: it is passed on chunk by chunk.
* - Iterative, never recursive. Element depth is limited (`maxXmlDepth`).
* - Any `<!DOCTYPE` is rejected (XML_DTD_FORBIDDEN), so there is no entity
*   expansion and nothing external is ever fetched. Only the five predefined
*   entities and numeric character references are decoded.
* - Well-formedness is checked as far as the reader needs: tags must nest and
*   match, attributes must be quoted, references must be valid.
* - Names are reported without their namespace prefix (`x:row` -> `row`), so
*   prefixed SpreadsheetML and ISO 29500 Strict parts read like transitional
*   ones. Attributes keep their qualified names; see `XmlAttrs`.
*/
/** Attributes of one start tag. Names are never used as object keys. */
var XmlAttrs = class {
	items;
	/** Flat [qname, value, qname, value, ...]. */
	constructor(items) {
		this.items = items;
	}
	/** Value of the unprefixed attribute `local`. */
	get(local) {
		const items = this.items;
		for (let i = 0; i < items.length; i += 2) if (items[i] === local) return items[i + 1];
	}
	/**
	* Value of a prefixed attribute with local name `local` (e.g. `r:id` for
	* "id"), whatever the prefix; `xml:` and `xmlns:` are skipped.
	*/
	getPrefixed(local) {
		const items = this.items;
		for (let i = 0; i < items.length; i += 2) {
			const q = items[i];
			const colon = q.indexOf(":");
			if (colon <= 0 || q.slice(colon + 1) !== local) continue;
			const prefix = q.slice(0, colon);
			if (prefix === "xml" || prefix === "xmlns") continue;
			return items[i + 1];
		}
	}
	/** Value of the attribute with exactly this qualified name (e.g. `xml:space`, `xmlns`). */
	getQualified(qname) {
		return this.get(qname);
	}
	/** Every [qualified name, value] pair, in document order. */
	*entries() {
		for (let i = 0; i < this.items.length; i += 2) yield [this.items[i], this.items[i + 1]];
	}
};
function malformed(message) {
	return new FormatError("XML_MALFORMED", message);
}
var EMPTY_ATTRS = new XmlAttrs([]);
var Wait = {
	None: 0,
	/** A plain terminator: `delim`. */
	Delim: 1,
	/** The '>' that ends a start tag (or a '<', which is an error), outside quoted values. */
	Tag: 2
};
/** The longest reference pump() may keep unfinished: `&` plus 11 characters (a `;` after that makes it invalid anyway). */
var MAX_REF_TAIL = 12;
/**
* `details.value` is `max + 1`, meaning "more than max": the limit trips
* before the token's end is read, so its real length is not known, and how
* much of it was buffered depends on how the chunks fell.
*/
function tokenLimit(max) {
	return new LimitError("LIMIT_EXCEEDED", `An XML tag, comment, CDATA section or processing instruction is longer than maxXmlTokenLength (${max}).`, { details: {
		limit: "maxXmlTokenLength",
		value: max + 1,
		max
	} });
}
/** Unfinished-token chunks shorter than this are appended to the previous one, so 1-character chunks do not make a huge parts list. */
var MIN_PART = 4096;
var XmlTokenizer = class {
	handler;
	maxDepth;
	maxToken;
	onDeclaration;
	buf = "";
	stack = [];
	/** While skipping: the end tag being searched for ("</qname"), and the depth to keep. */
	skipTag;
	skipDepth = 0;
	/** While skipping: how many characters of `skipTag` the input seen so far ends with. */
	skipMatched = 0;
	rootSeen = false;
	rootClosed = false;
	pendingCR = false;
	/** An unfinished token, from its '<': the chunks fed so far (`buf` is empty meanwhile). */
	wait = Wait.None;
	parts = [];
	partsLength = 0;
	/** Wait.Delim: the terminator, and the end of the searched text that may begin it. */
	delim = "";
	carry = "";
	/** Wait.Tag: the open quote (34 or 39), or 0. */
	quote = 0;
	/** Characters examined or copied so far. A test hook for proving the scan is linear. */
	work = 0;
	constructor(handler, maxDepth, maxToken = DEFAULT_LIMITS.maxXmlTokenLength, onDeclaration) {
		this.handler = handler;
		this.maxDepth = maxDepth;
		this.maxToken = maxToken;
		this.onDeclaration = onDeclaration;
		handler.attach?.(this);
	}
	depth() {
		return this.stack.length;
	}
	skipToEndOf(depth) {
		if (depth < 1 || depth > this.stack.length) throw new RangeError(`skipToEndOf: no open element at depth ${depth}`);
		this.skipTag = `</${this.stack[depth - 1]}`;
		this.skipDepth = depth;
		this.skipMatched = 0;
	}
	feed(chunk) {
		if (this.wait !== Wait.None) {
			if (!this.resume(chunk)) return;
		} else if (this.buf.length === 0) this.buf = chunk;
		else {
			this.work += this.buf.length + chunk.length;
			this.buf += chunk;
		}
		this.pump(false);
	}
	end() {
		if (this.wait !== Wait.None) this.unsuspend();
		this.pump(true);
		if (this.skipTag !== void 0) throw malformed(`Element <${excerpt(this.skipTag.slice(2))}> is not closed.`);
		if (this.buf.trim() !== "") throw malformed("Unexpected end of XML data.");
		if (this.stack.length > 0) throw malformed(`Element <${excerpt(this.stack.at(-1))}> is not closed.`);
		if (!this.rootSeen) throw malformed("XML part has no root element.");
	}
	/**
	* Feeds one chunk to the unfinished token: only `chunk` is searched. Returns
	* true when the token's end is in it; the chunks are then joined into `buf`
	* and pump() reads the token from its start, exactly as if it had arrived
	* whole. Throws when the token grows past maxXmlTokenLength.
	*/
	resume(chunk) {
		this.work += chunk.length;
		const last = this.parts.length - 1;
		if (this.parts[last].length < MIN_PART) this.parts[last] += chunk;
		else this.parts.push(chunk);
		this.partsLength += chunk.length;
		let found;
		if (this.wait === Wait.Tag) {
			const e = scanTag(chunk, 0, chunk.length, this.quote);
			found = e >= 0;
			if (!found) this.quote = -1 - e;
		} else {
			const s = this.carry + chunk;
			found = s.indexOf(this.delim) !== -1;
			if (!found) this.carry = s.slice(Math.max(0, s.length - (this.delim.length - 1)));
		}
		if (!found) {
			if (this.partsLength > this.maxToken) throw tokenLimit(this.maxToken);
			return false;
		}
		this.unsuspend();
		return true;
	}
	/** Parks the unfinished token that starts at `buf[i]`. */
	suspend(buf, i, wait, delim = "", searchFrom = 0) {
		this.wait = wait;
		this.parts = [buf.slice(i)];
		this.partsLength = buf.length - i;
		this.delim = delim;
		this.carry = wait === Wait.Delim ? buf.slice(Math.max(searchFrom, buf.length - (delim.length - 1))) : "";
		this.buf = "";
	}
	unsuspend() {
		this.buf = this.parts.length === 1 ? this.parts[0] : this.parts.join("");
		this.work += this.buf.length;
		this.wait = Wait.None;
		this.parts = [];
		this.partsLength = 0;
		this.carry = "";
	}
	/** A token of `length` characters (from '<' to the end of its terminator) is complete. */
	checkToken(length) {
		if (length > this.maxToken) throw tokenLimit(this.maxToken);
	}
	/**
	* The token at `buf[i]` has no end in `buf`. Throws past the limit or at the
	* end of the input; otherwise parks it until more input arrives.
	*/
	unfinished(buf, i, final, message, wait, delim = "", searchFrom = 0) {
		if (buf.length - i > this.maxToken) throw tokenLimit(this.maxToken);
		if (final) throw malformed(message);
		this.suspend(buf, i, wait, delim, searchFrom);
	}
	pump(final) {
		let buf = this.buf;
		let len = buf.length;
		this.work += len;
		let i = 0;
		while (i < len) {
			if (this.skipTag !== void 0) {
				const tag = this.skipTag;
				const end = this.skipTo(buf, i);
				if (end === -1) {
					if (final) throw malformed(`Element <${excerpt(tag.slice(2))}> is not closed.`);
					i = len;
					break;
				}
				this.stack.length = this.skipDepth;
				this.skipTag = void 0;
				if (end >= tag.length) i = end - tag.length;
				else {
					buf = tag + buf.slice(end);
					len = buf.length;
					this.work += len;
					i = 0;
				}
				continue;
			}
			if (buf.charCodeAt(i) !== 60) {
				let j = buf.indexOf("<", i);
				if (j === -1) {
					if (!final) {
						const amp = buf.lastIndexOf("&");
						j = amp >= i && buf.indexOf(";", amp) === -1 ? amp : len;
						if (j > i) this.chars(buf.slice(i, j));
						if (j < len && len - j > MAX_REF_TAIL) this.chars(buf.slice(j));
						i = j;
						break;
					}
					j = len;
				}
				this.chars(buf.slice(i, j));
				i = j;
				continue;
			}
			if (len - i < 9 && !final && buf.startsWith("<!", i)) break;
			const c1 = buf.charCodeAt(i + 1);
			if (c1 === 63) {
				const e = buf.indexOf("?>", i + 2);
				if (e === -1) return this.unfinished(buf, i, final, "Unterminated processing instruction.", Wait.Delim, "?>", i + 2);
				this.checkToken(e + 2 - i);
				if (this.onDeclaration && /^<\?xml(?:[ \t\r\n?]|$)/i.test(buf.slice(i, i + 6))) this.onDeclaration(buf.slice(i, e + 2));
				i = e + 2;
				continue;
			}
			if (c1 === 33) {
				if (buf.startsWith("<!--", i)) {
					const e = buf.indexOf("-->", i + 4);
					if (e === -1) return this.unfinished(buf, i, final, "Unterminated comment.", Wait.Delim, "-->", i + 4);
					this.checkToken(e + 3 - i);
					i = e + 3;
					continue;
				}
				if (buf.startsWith("<![CDATA[", i)) {
					const e = buf.indexOf("]]>", i + 9);
					if (e === -1) return this.unfinished(buf, i, final, "Unterminated CDATA section.", Wait.Delim, "]]>", i + 9);
					this.checkToken(e + 3 - i);
					if (this.stack.length === 0) throw malformed("CDATA outside the root element.");
					this.handler.text(normaliseNewlines(buf.slice(i + 9, e)));
					i = e + 3;
					continue;
				}
				if (/^<!DOCTYPE/i.test(buf.slice(i, i + 9))) throw new FormatError("XML_DTD_FORBIDDEN", "XML parts must not contain a document type declaration (<!DOCTYPE).");
				throw malformed("Unexpected markup declaration.");
			}
			if (c1 === 47) {
				const e = buf.indexOf(">", i + 2);
				if (e === -1) return this.unfinished(buf, i, final, "Unterminated end tag.", Wait.Delim, ">", i + 2);
				this.checkToken(e + 1 - i);
				const qname = buf.slice(i + 2, e).trim();
				const open = this.stack.pop();
				if (open === void 0 || open !== qname) throw malformed(open === void 0 ? `Unexpected end tag </${excerpt(qname)}>.` : `End tag </${excerpt(qname)}> does not match <${excerpt(open)}>.`);
				if (this.stack.length === 0) this.rootClosed = true;
				this.handler.close(localName(qname));
				i = e + 1;
				continue;
			}
			if (len - i === 1 && !final) break;
			const e = scanTag(buf, i + 1, Math.min(len, i + this.maxToken), 0);
			if (e < 0) {
				this.quote = -1 - e;
				return this.unfinished(buf, i, final, "Unterminated start tag.", Wait.Tag);
			}
			if (buf.charCodeAt(e) === 60) throw malformed("'<' inside a tag.");
			this.startTag(buf, i + 1, e);
			i = e + 1;
		}
		this.buf = i >= len ? "" : buf.slice(i);
	}
	/**
	* Searches buf[from..] for the end tag being skipped (`skipTag` followed by
	* '>' or a space), continuing a match the previous chunk ended in. Returns
	* the index just after the matched `skipTag`, or -1 (then `skipMatched`
	* holds the partial match). Linear: '<' occurs in `skipTag` only at its
	* start, so after a mismatch the match can only restart at a later '<'.
	*/
	skipTo(buf, from) {
		const tag = this.skipTag;
		const len = buf.length;
		let q = this.skipMatched;
		let p = from;
		while (p < len) {
			if (q === 0) {
				const lt = buf.indexOf("<", p);
				if (lt === -1) break;
				p = lt;
			}
			while (q < tag.length && p < len && buf.charCodeAt(p) === tag.charCodeAt(q)) {
				p++;
				q++;
			}
			if (p === len) break;
			if (q === tag.length && isNameEnd(buf.charCodeAt(p))) {
				this.skipMatched = 0;
				return p;
			}
			q = 0;
		}
		this.skipMatched = q;
		return -1;
	}
	chars(raw) {
		if (this.stack.length === 0) {
			if (raw.trim() !== "") throw malformed("Text outside the root element.");
			return;
		}
		let s = raw.indexOf("&") === -1 ? raw : decodeReferences(raw);
		if (this.pendingCR) {
			if (s.charCodeAt(0) === 10) s = s.slice(1);
			this.pendingCR = false;
		}
		if (s.length > 0 && s.charCodeAt(s.length - 1) === 13) this.pendingCR = true;
		if (s.indexOf("\r") !== -1) s = s.replace(/\r\n?/g, "\n");
		if (s.length > 0) this.handler.text(s);
	}
	startTag(buf, start, end) {
		let selfClosing = false;
		let stop = end;
		if (buf.charCodeAt(end - 1) === 47) {
			selfClosing = true;
			stop = end - 1;
		}
		let p = start;
		while (p < stop && !isSpace(buf.charCodeAt(p))) p++;
		const qname = buf.slice(start, p);
		if (qname.length === 0) throw malformed("Start tag without a name.");
		if (this.rootClosed) throw malformed("Content after the root element.");
		const items = [];
		for (;;) {
			while (p < stop && isSpace(buf.charCodeAt(p))) p++;
			if (p >= stop) break;
			const nameStart = p;
			while (p < stop && buf.charCodeAt(p) !== 61 && !isSpace(buf.charCodeAt(p))) p++;
			const aname = buf.slice(nameStart, p);
			while (p < stop && isSpace(buf.charCodeAt(p))) p++;
			if (buf.charCodeAt(p) !== 61 || aname.length === 0) throw malformed(`Malformed attribute in <${excerpt(qname)}>.`);
			p++;
			while (p < stop && isSpace(buf.charCodeAt(p))) p++;
			const q = buf.charCodeAt(p);
			if (q !== 34 && q !== 39) throw malformed(`Unquoted attribute value in <${excerpt(qname)}>.`);
			const close = buf.indexOf(q === 34 ? "\"" : "'", p + 1);
			if (close === -1 || close >= stop) throw malformed(`Unterminated attribute value in <${excerpt(qname)}>.`);
			const raw = buf.slice(p + 1, close);
			if (raw.indexOf("<") !== -1) throw malformed(`'<' in an attribute value of <${excerpt(qname)}>.`);
			items.push(aname, normaliseAttr(raw));
			p = close + 1;
		}
		this.rootSeen = true;
		const attrs = items.length ? new XmlAttrs(items) : EMPTY_ATTRS;
		if (!selfClosing) {
			this.stack.push(qname);
			if (this.stack.length > this.maxDepth) throw new LimitError("LIMIT_EXCEEDED", `XML nesting is deeper than maxXmlDepth (${this.maxDepth}).`, { details: {
				limit: "maxXmlDepth",
				value: this.stack.length,
				max: this.maxDepth
			} });
		} else if (this.stack.length === 0) this.rootClosed = true;
		this.handler.open(localName(qname), attrs, selfClosing);
	}
};
function isNameEnd(c) {
	return c === 62 || isSpace(c);
}
function isSpace(c) {
	return c === 32 || c === 9 || c === 10 || c === 13;
}
function localName(qname) {
	const colon = qname.indexOf(":");
	return colon === -1 ? qname : qname.slice(colon + 1);
}
/**
* Index of the first '>' or '<' outside quoted values in buf[from, to),
* starting inside the quote `quote` (34, 39 or 0). When there is none,
* returns `-1 - q`, where q is the quote open at `to`.
*/
function scanTag(buf, from, to, quote) {
	for (let i = from; i < to; i++) {
		const c = buf.charCodeAt(i);
		if (quote !== 0) {
			if (c === quote) quote = 0;
		} else if (c === 34 || c === 39) quote = c;
		else if (c === 62 || c === 60) return i;
	}
	return -1 - quote;
}
function normaliseNewlines(s) {
	return s.indexOf("\r") === -1 ? s : s.replace(/\r\n?/g, "\n");
}
/** Attribute-value normalisation (XML 1.0 §3.3.3): literal TAB, CR, LF become spaces; references are decoded after. */
function normaliseAttr(raw) {
	let s = raw;
	if (/[\t\n\r]/.test(s)) s = s.replace(/\r\n|[\t\n\r]/g, " ");
	return s.indexOf("&") === -1 ? s : decodeReferences(s);
}
/** Decodes the five predefined entities and numeric character references. */
function decodeReferences(s) {
	let out = "";
	let last = 0;
	for (let i = s.indexOf("&"); i !== -1; i = s.indexOf("&", last)) {
		const semi = s.indexOf(";", i + 1);
		if (semi === -1 || semi - i > 12) throw malformed("Unterminated character or entity reference.");
		const ref = s.slice(i + 1, semi);
		let ch;
		switch (ref) {
			case "lt":
				ch = "<";
				break;
			case "gt":
				ch = ">";
				break;
			case "amp":
				ch = "&";
				break;
			case "quot":
				ch = "\"";
				break;
			case "apos":
				ch = "'";
				break;
			default: {
				let cp;
				if (/^#x[0-9A-Fa-f]{1,6}$/.test(ref)) cp = parseInt(ref.slice(2), 16);
				else if (/^#[0-9]{1,7}$/.test(ref)) cp = parseInt(ref.slice(1), 10);
				else throw malformed(`Unknown entity &${ref}; (only the five predefined entities are allowed).`);
				if (!isXmlChar(cp)) throw malformed(`Character reference &${ref}; is not a valid XML character.`);
				ch = String.fromCodePoint(cp);
			}
		}
		out += s.slice(last, i) + ch;
		last = semi + 1;
	}
	return out + s.slice(last);
}
/** XML 1.0 Char production. */
function isXmlChar(cp) {
	return cp === 9 || cp === 10 || cp === 13 || cp >= 32 && cp <= 55295 || cp >= 57344 && cp <= 65533 || cp >= 65536 && cp <= 1114111;
}
/**
* Per-read state shared by the part parsers: the zip, the limits, the
* warning collector, the abort signal and progress reporting. Internal.
*/
/** Bytes of one part tokenized between two abort checks (stored entries arrive whole). */
var PARSE_SLICE = 262144;
var ReadContext = class {
	zip;
	limits;
	signal;
	onWarning;
	cap;
	warnings;
	/** Names of the parts read so far (for keeping the others, see InternalReadOptions). */
	consumed = /* @__PURE__ */ new Set();
	cells = 0;
	/** Items other than cells built so far (maxItems). */
	items = 0;
	constructor(zip, limits, signal, onWarning, onProgress) {
		this.zip = zip;
		this.limits = limits;
		this.signal = signal;
		this.onWarning = onWarning;
		this.onProgress = throttleProgress(onProgress);
		this.cap = new WarningCap(limits.maxWarnings);
		this.warnings = this.cap.warnings;
	}
	onProgress;
	/** Sees every warning before the cap applies (inspect collects UNSUPPORTED_PART with it, JSE-71). */
	tap;
	/**
	* inspect (JSE-71): for every part parsed as XML, a sniffer that sees its
	* inflated bytes (however the inflater splits them) and, from the tokenizer,
	* every processing instruction whose target is `xml` in any case.
	*/
	sniff;
	/** inspect (JSE-71): sees every relationship part the package parses, with its relationships. */
	relsParsed;
	/** Returns to the event loop about every 16 ms between chunks, so a big read does not freeze the page (JSE-24). */
	pause = createYielder();
	/**
	* Records a warning, subject to the cap (internal/warning-cap.ts). The first
	* dropped warning adds WARNINGS_TRUNCATED at that point, as in 2.0.0; its
	* `dropped` counts grow until the read ends.
	*/
	warn(code, message, where) {
		const w = {
			code,
			message
		};
		if (where?.part !== void 0) w.part = where.part;
		if (where?.sheet !== void 0) w.sheet = where.sheet;
		if (where?.ref !== void 0) w.ref = where.ref;
		if (where?.partKind !== void 0) w.partKind = where.partKind;
		if (where?.parts !== void 0) w.parts = where.parts;
		if (where?.relationshipTypes !== void 0) w.relationshipTypes = where.relationshipTypes;
		this.tap?.(w);
		if (this.cap.add(w, (dropped) => {
			const t = {
				code: "WARNINGS_TRUNCATED",
				message: `More than maxWarnings (${this.limits.maxWarnings}) warnings; later ones were dropped.`,
				dropped
			};
			this.cap.warnings.push(t);
			this.onWarning?.(t);
		})) this.onWarning?.(w);
	}
	/** Counts one cell against maxCells. */
	countCell() {
		if (++this.cells > this.limits.maxCells) throw new LimitError("LIMIT_EXCEEDED", `The workbook has more than maxCells (${this.limits.maxCells}) cells.`, { details: {
			limit: "maxCells",
			value: this.cells,
			max: this.limits.maxCells
		} });
	}
	/**
	* Counts `n` items the reader builds besides cells (column and row property
	* objects, merges, hyperlinks, selections, defined names, style records,
	* custom properties, rich-text runs after the first of a string) against
	* maxItems, before they are built (JSE-52). A workbook can list one small
	* part under many sheet entries, or one `<col>` can stand for 16,384 column
	* objects, so these need a budget; maxCells keeps counting cells only, as in
	* 2.1. `details.value` is `max + 1` ("more than max"), also when a batch
	* (a sheet's column objects) jumps past the limit.
	*/
	charge(n) {
		this.items += n;
		if (this.items > this.limits.maxItems) {
			const max = this.limits.maxItems;
			throw new LimitError("LIMIT_EXCEEDED", `The workbook builds more than maxItems (${max}) items besides cells (column and row properties, merges, hyperlinks, defined names, styles, rich-text runs).`, { details: {
				limit: "maxItems",
				value: max + 1,
				max
			} });
		}
	}
	checkAbort() {
		throwIfAborted$1(this.signal);
	}
	/**
	* For loops over workbook-level lists (sheet entries, defined names): consults
	* the signal and, once the yield budget has passed, returns a promise to await
	* before the next item (JSE-52). Returns undefined otherwise, so a loop pays
	* no microtask per item.
	*/
	step() {
		this.checkAbort();
		const pause = this.pause();
		return pause ? pause.then(() => this.checkAbort()) : void 0;
	}
	progress(p) {
		this.onProgress?.(p);
	}
	/** Reads a whole part as text (for small parts: rels, content types, workbook). */
	async text(entry) {
		this.consumed.add(entry.name);
		const bytes = await this.zip.read(entry, this.signal);
		return newDecoder(bytes).decode(stripBom(bytes));
	}
	/**
	* Streams a part through the XML tokenizer. Errors from the tokenizer are
	* re-thrown with the part name in the message and `details.part`.
	*/
	async parse(entry, handler, onChunk) {
		this.consumed.add(entry.name);
		const sniffer = this.sniff?.(entry.name);
		const tok = new XmlTokenizer(handler, this.limits.maxXmlDepth, this.limits.maxXmlTokenLength, sniffer && ((pi) => sniffer.pi(pi)));
		let decoder;
		try {
			for await (const chunk of this.zip.stream(entry, this.signal)) {
				sniffer?.feed(chunk);
				let bytes = chunk;
				if (!decoder) {
					decoder = newDecoder(chunk);
					bytes = stripBom(chunk);
				}
				let at = 0;
				for (;;) {
					const piece = bytes.length - at > 262144 ? bytes.subarray(at, at + PARSE_SLICE) : at === 0 ? bytes : bytes.subarray(at);
					at += piece.length;
					tok.feed(decoder.decode(piece, { stream: true }));
					if (at >= bytes.length) break;
					this.checkAbort();
					const pause = this.pause();
					if (pause) {
						await pause;
						this.checkAbort();
					}
				}
				onChunk?.(chunk.length);
				this.checkAbort();
				const pause = this.pause();
				if (pause) {
					await pause;
					this.checkAbort();
				}
			}
			if (decoder) tok.feed(decoder.decode());
			tok.end();
			sniffer?.end();
		} catch (err) {
			throw withPart(err, entry.name);
		}
	}
};
function withPart(err, part) {
	if (err instanceof FormatError && (err.code === "XML_MALFORMED" || err.code === "XML_DTD_FORBIDDEN") && !err.details?.["part"]) return new FormatError(err.code, `${excerpt(part)}: ${err.message}`, {
		details: {
			...err.details,
			part
		},
		cause: err
	});
	const limit = err instanceof LimitError ? err.details?.["limit"] : void 0;
	if (err instanceof LimitError && (limit === "maxXmlDepth" || limit === "maxXmlTokenLength" || limit === "maxCellTextLength") && !err.details?.["part"]) return new LimitError(err.code, `${excerpt(part)}: ${err.message}`, {
		details: {
			...err.details,
			part
		},
		cause: err
	});
	return err;
}
function newDecoder(first) {
	const Ctor = globalThis.TextDecoder;
	if (first[0] === 255 && first[1] === 254) return new Ctor("utf-16le");
	if (first[0] === 254 && first[1] === 255) return new Ctor("utf-16be");
	return new Ctor("utf-8");
}
function stripBom(b) {
	if (b[0] === 239 && b[1] === 187 && b[2] === 191) return b.subarray(3);
	if (b[0] === 255 && b[1] === 254 || b[0] === 254 && b[1] === 255) return b.subarray(2);
	return b;
}
/**
* Open Packaging Conventions for the reader: part lookup by part-name
* equivalence (percent-decoded once, case-insensitive, as OPC requires),
* [Content_Types].xml and relationship parts. Internal.
*/
/** A URI scheme (RFC 3986) at the start, after spaces; a network-path reference (`//`); or a backslash anywhere. */
function pointsOutside(target) {
	if (target.includes("\\")) return true;
	const t = target.trimStart();
	return t.startsWith("//") || /^[A-Za-z][A-Za-z0-9+.-]*:/.test(t);
}
/**
* Whether the attributes of a `<Relationship>` read as internal may name a
* target outside the package (Relationship.outside). One pass over the
* attributes as written (duplicates included), linear in the tag.
*/
function outsideByAttributes(a) {
	let modes = 0;
	for (const [q, v] of a.entries()) {
		const colon = q.indexOf(":");
		if (q === "xmlns" || colon > 0 && q.slice(0, colon) === "xmlns") continue;
		const len = q.length - colon - 1;
		if (len !== 10 && len !== 6) continue;
		const local = (colon === -1 ? q : q.slice(colon + 1)).toLowerCase();
		if (local === "targetmode") {
			if (q !== "TargetMode" || ++modes > 1) return true;
			const mode = v.toLowerCase();
			if (mode !== "internal" && mode !== "external") return true;
		} else if (local === "target" && pointsOutside(v)) return true;
	}
	return false;
}
var Package = class {
	ctx;
	/** partKey(name) -> entry. */
	parts = /* @__PURE__ */ new Map();
	/** entry -> partKey(entry.name), computed once. */
	keys = /* @__PURE__ */ new Map();
	/**
	* Names OPC forbids, in the order found: zip entries (see `forbiddenName`),
	* then `[Content_Types].xml` when one of its PartNames is forbidden.
	*/
	forbiddenNames = [];
	/**
	* Relationships that are not well-formed, by relationships part (entry
	* name): an element without `Id` (or with an empty one) or without
	* `Target`. They are left out of `rels()`, so the model ignores them as
	* 2.4.0 did, but the package scan classifies them. One without `Type` is
	* listed with type '' (nothing to classify).
	*/
	malformedRels = /* @__PURE__ */ new Map();
	/** 2.4.0's override table (raw lower-case PartName, last wins), for format detection only. */
	legacyOverrides = /* @__PURE__ */ new Map();
	/** partKey(part name) -> content types, in the order [Content_Types].xml lists them. */
	overrides = /* @__PURE__ */ new Map();
	/** Extension (lower case) -> content types. */
	defaults = /* @__PURE__ */ new Map();
	/**
	* Indexes the zip entries by part name. Two entries whose names are
	* equivalent (equal in canonical form, case-insensitively) make the package
	* invalid: ZIP_INVALID, as OPC requires. Consults the signal for every
	* entry (each costs work linear in its name, up to 64 KB).
	*/
	constructor(ctx) {
		this.ctx = ctx;
		const entries = ctx.zip.entries;
		for (let i = 0; i < entries.length; i++) {
			ctx.checkAbort();
			const e = entries[i];
			if (e.name.endsWith("/")) continue;
			const key = partKey(e.name);
			const earlier = this.parts.get(key);
			if (earlier) {
				const how = earlier.name.toLowerCase() === e.name.toLowerCase() ? "differ only in case" : "are equivalent (they differ only in case or percent-encoding)";
				throw new FormatError("ZIP_INVALID", `Part names ${excerpt(earlier.name)} and ${excerpt(e.name)} ${how}.`, { details: { entry: e.name } });
			}
			this.parts.set(key, e);
			this.keys.set(e, key);
			if (forbiddenName(e.name, false)) this.forbiddenNames.push(e.name);
		}
		ctx.checkAbort();
	}
	/** The lookup key of a zip entry of this package (partKey of its name, computed once). */
	keyOf(entry) {
		return this.keys.get(entry) ?? partKey(entry.name);
	}
	part(name) {
		if (name.length > 196605) return void 0;
		return this.parts.get(partKey(name));
	}
	get partNames() {
		return [...this.parts.values()].map((e) => e.name);
	}
	async loadContentTypes() {
		const entry = this.part("[Content_Types].xml");
		if (!entry) return;
		let badPartName = false;
		await this.ctx.parse(entry, {
			open: (name, a) => {
				if (name === "Default") {
					const ext = a.get("Extension");
					const type = a.get("ContentType");
					if (ext && type) push(this.defaults, ext.toLowerCase(), type);
				} else if (name === "Override") {
					const part = a.get("PartName");
					const type = a.get("ContentType");
					if (!part || !type) return;
					this.legacyOverrides.set(stripSlash(part).toLowerCase(), type);
					if (part.length > 196605) {
						badPartName = true;
						return;
					}
					if (forbiddenName(part, false)) badPartName = true;
					const key = partKey(part);
					push(this.overrides, key, type);
					const decoded = partKey(resolveTarget("", part));
					if (decoded !== key) push(this.overrides, decoded, type);
				}
			},
			close: () => {},
			text: () => {}
		});
		if (badPartName) this.forbiddenNames.push(entry.name);
	}
	/** The content type of a part for format decisions, exactly as 2.4.0: the last Override with the same raw PartName (case-insensitive), else the last Default for its extension. */
	contentType(name) {
		const key = stripSlash(name).toLowerCase();
		const o = this.legacyOverrides.get(key);
		if (o) return o;
		const dot = key.lastIndexOf(".");
		return dot === -1 ? void 0 : this.defaults.get(key.slice(dot + 1))?.at(-1);
	}
	/**
	* Every content type [Content_Types].xml gives the part: all Overrides with
	* an equivalent part name, else all Defaults for its extension. The package
	* scan checks each, so a later passive entry cannot hide an active one.
	*/
	contentTypes(name) {
		if (name.length > 196605) return [];
		const key = partKey(name);
		const o = this.overrides.get(key);
		if (o) return o;
		const dot = key.lastIndexOf(".");
		return (dot > key.lastIndexOf("/") ? this.defaults.get(key.slice(dot + 1)) : void 0) ?? [];
	}
	/** Content types of the overrides for format detection: one per raw PartName, the last given, exactly as 2.4.0. */
	get overrideTypes() {
		return [...this.legacyOverrides.values()];
	}
	/** The relationships part of `source` ('' for the package), whether or not it exists. */
	relsPartOf(source) {
		const src = stripSlash(source);
		const slash = src.lastIndexOf("/");
		return `${slash === -1 ? "" : src.slice(0, slash + 1)}_rels/${slash === -1 ? src : src.slice(slash + 1)}.rels`;
	}
	/**
	* Relationships of `source` ('' for the package). Missing rels part: [].
	* Each relationships part is parsed once per read and the result shared, so
	* callers must not change the array. With `peek`, a part not read before is
	* not marked as consumed (InternalReadOptions.retainParts still keeps it).
	*/
	async rels(source, options) {
		const entry = this.part(this.relsPartOf(source));
		if (!entry) return [];
		const consumed = this.ctx.consumed;
		const cached = this.relsCache.get(entry.name);
		if (cached) {
			if (!options?.peek) consumed.add(entry.name);
			return cached;
		}
		const wasConsumed = consumed.has(entry.name);
		try {
			const out = await this.parseRels(entry, source);
			this.relsCache.set(entry.name, out);
			return out;
		} finally {
			if (options?.peek && !wasConsumed) consumed.delete(entry.name);
		}
	}
	relsCache = /* @__PURE__ */ new Map();
	async parseRels(entry, source) {
		const src = stripSlash(source);
		const slash = src.lastIndexOf("/");
		const dir = slash === -1 ? "" : src.slice(0, slash + 1);
		const out = [];
		const malformed = [];
		await this.ctx.parse(entry, {
			open: (name, a) => {
				if (name !== "Relationship") return;
				const id = a.get("Id");
				const type = a.get("Type") ?? "";
				const target = a.get("Target");
				const external = (a.get("TargetMode") ?? "").toLowerCase() === "external";
				const rel = {
					id: id ?? "",
					type,
					kind: type.slice(type.lastIndexOf("/") + 1),
					target: "",
					external
				};
				if (!external && outsideByAttributes(a)) rel.outside = true;
				if (target === void 0) {
					malformed.push(rel);
					return;
				}
				if (external) rel.target = target;
				else if (target.trim().length > 196605) {
					rel.tooLong = true;
					rel.forbidden = true;
				} else {
					const readings = resolveReadings(dir, target);
					rel.target = readings.target;
					const key = partKey(rel.target);
					if (forbiddenName(stripFragment(target), true) || isPackageMetadata(key)) rel.forbidden = true;
					if (readings.alt !== void 0) {
						const altKey = partKey(readings.alt);
						if (altKey !== key) {
							rel.altTarget = readings.alt;
							if (isPackageMetadata(altKey)) rel.forbidden = true;
						}
					}
				}
				if (!id || !type) malformed.push(rel);
				else out.push(rel);
			},
			close: () => {},
			text: () => {}
		});
		if (malformed.length) this.malformedRels.set(entry.name, malformed);
		this.ctx.relsParsed?.(entry.name, out);
		return out;
	}
};
/**
* A relationships part (`…/_rels/<name>.rels`) or `[Content_Types].xml`, by
* part key: package metadata that OPC forbids as a relationship target.
*/
function isPackageMetadata(key) {
	if (key === "[content_types].xml") return true;
	if (!key.endsWith(".rels")) return false;
	const slash = key.lastIndexOf("/");
	const parent = key.slice(0, slash === -1 ? 0 : slash);
	return parent === "_rels" || parent.endsWith("/_rels");
}
/** The owner of a relationships part (`a/_rels/b.xml.rels` -> `a/b.xml`, `_rels/.rels` -> ''), or undefined if `name` is not one. */
function relsOwner(name) {
	const slash = name.lastIndexOf("/");
	const file = name.slice(slash + 1);
	if (slash === -1 || !/\.rels$/i.test(file)) return void 0;
	const parent = name.slice(0, slash);
	const parentSlash = parent.lastIndexOf("/");
	if (parent.slice(parentSlash + 1).toLowerCase() !== "_rels") return void 0;
	return parent.slice(0, parentSlash + 1) + file.slice(0, -5);
}
function stripSlash(name) {
	return name.startsWith("/") ? name.slice(1) : name;
}
function push(map, key, value) {
	const list = map.get(key);
	if (list) list.push(value);
	else map.set(key, [value]);
}
function stripFragment(target) {
	const hash = target.indexOf("#");
	return hash === -1 ? target : target.slice(0, hash);
}
/**
* True when a part name or relationship target uses a segment OPC forbids
* (ECMA-376 Part 2 §6.2.2): one containing `%2F` or `%5C`, a percent-encoded
* dot segment (`%2E`, `%2E%2E`, `.%2E`, `%2E.`), or one ending in a dot. For
* a relationship target (`isTarget`), the literal `.` and `..` segments of a
* relative reference are allowed; in a zip entry name they are forbidden too.
* Segments are split on `/` and, in a target, on `\`. Linear in the length.
*/
function forbiddenName(name, isTarget) {
	const n = name.length;
	let segStart = 0;
	for (let i = 0; i <= n; i++) {
		const c = i < n ? name.charCodeAt(i) : 47;
		if (c !== 47 && !(isTarget && c === 92)) continue;
		if (i > segStart && forbiddenSegment(name, segStart, i, isTarget)) return true;
		segStart = i + 1;
	}
	return false;
}
function forbiddenSegment(s, from, to, isTarget) {
	let lastIsDot = false;
	let literalDotSegment = true;
	for (let i = from; i < to; i++) {
		const c = s.charCodeAt(i);
		if (c === 37 && i + 2 < to) {
			const h = s.charCodeAt(i + 1) << 8 | (s.charCodeAt(i + 2) | 32);
			if (h === 12902 || h === 13667) return true;
			if (h === 12901) {
				lastIsDot = true;
				literalDotSegment = false;
				i += 2;
				continue;
			}
		}
		lastIsDot = c === 46;
		if (!lastIsDot) literalDotSegment = false;
	}
	if (!lastIsDot) return false;
	if (isTarget && literalDotSegment && to - from <= 2) return false;
	return true;
}
/**
* Part-name equivalence (OPC, ECMA-376 Part 2 §6.2.2.3 and the zip mapping of
* §7.3.4): `name` with its percent-escapes decoded once, as UTF-8. Kept
* encoded (upper-case hex), so that nothing decoded can act as structure or
* as a new escape: `%2F`, `%5C`, `%25`, a `%` that does not start an escape
* (written `%25`), and each byte that is not part of a valid UTF-8 sequence.
* Not lower-cased. Idempotent: canonicalPartName(canonicalPartName(s)) ===
* canonicalPartName(s). One linear pass, no decoder calls.
*/
function canonicalPartName(name) {
	let i = name.indexOf("%");
	if (i === -1) return name;
	const n = name.length;
	let out = "";
	/** Start of the input not yet copied: text that canonicalises to itself is copied in one slice. */
	let from = 0;
	const emit = (end, text, next) => {
		out += name.slice(from, end) + text;
		from = next;
	};
	while (i < n) {
		if (name.charCodeAt(i) !== 37) {
			i = name.indexOf("%", i);
			if (i === -1) break;
			continue;
		}
		const b = hexByte(name, i);
		if (b < 0) {
			emit(i, "%25", i + 1);
			i++;
			continue;
		}
		if (b === 37 || b === 47 || b === 92 || b >= 128) {
			const len = b >= 128 ? utf8Length(name, i, b) : 0;
			if (len) {
				let cp = len === 2 ? b & 31 : len === 3 ? b & 15 : b & 7;
				for (let k = 1; k < len; k++) cp = cp << 6 | hexByte(name, i + 3 * k) & 63;
				emit(i, String.fromCodePoint(cp), i + 3 * len);
				i += 3 * len;
			} else {
				if (name.charCodeAt(i + 1) > 96 || name.charCodeAt(i + 2) > 96) emit(i, HEX[b], i + 3);
				i += 3;
			}
			continue;
		}
		emit(i, String.fromCharCode(b), i + 3);
		i += 3;
	}
	return from === 0 ? name : out + name.slice(from);
}
var HEX = Array.from({ length: 256 }, (_, b) => `%${b.toString(16).toUpperCase().padStart(2, "0")}`);
/**
* The length in bytes of the valid UTF-8 sequence whose lead byte `b` is the
* escape at `i` (its continuation bytes are the escapes that follow), or 0.
* Rejects overlong forms, surrogates and code points above U+10FFFF.
*/
function utf8Length(name, i, b) {
	const len = b >= 194 && b <= 223 ? 2 : b >= 224 && b <= 239 ? 3 : b >= 240 && b <= 244 ? 4 : 0;
	for (let k = 1; k < len; k++) {
		const cb = hexByte(name, i + 3 * k);
		if (cb < 0 || (cb & 192) !== 128) return 0;
		if (k === 1 && (b === 224 && cb < 160 || b === 237 && cb > 159 || b === 240 && cb < 144 || b === 244 && cb > 143)) return 0;
	}
	return len;
}
/** The byte of the escape `%XX` at `i`, or -1. */
function hexByte(s, i) {
	if (s.charCodeAt(i) !== 37 || i + 2 >= s.length) return -1;
	const h = hexDigit(s.charCodeAt(i + 1));
	const l = hexDigit(s.charCodeAt(i + 2));
	return h < 0 || l < 0 ? -1 : h << 4 | l;
}
function hexDigit(c) {
	if (c >= 48 && c <= 57) return c - 48;
	const l = c | 32;
	return l >= 97 && l <= 102 ? l - 97 + 10 : -1;
}
/** The lookup key of a part name: canonical, no leading '/', lower case (part names compare case-insensitively). */
function partKey(name) {
	return canonicalPartName(stripSlash(name)).toLowerCase();
}
/**
* Resolves a relationship target against the source part's folder, as a
* decoder reads it (and as 2.4.0 did): `/`, `\`, `%2F` and `%5C` separate
* segments, and a segment that is `.` or `..` once `%2E` is decoded is a dot
* segment. Each other segment is put in canonical form once. For a target
* OPC allows this is the only reading; for others, see resolveTargetLiteral.
*/
function resolveTarget(baseDir, target) {
	return resolveReadings(baseDir, target).target;
}
/**
* Both readings of a relationship target. `target` is the one `read` uses,
* as 2.4.0 resolved it: decoded (resolveTargetDecoded), or, when the target
* has an escape that is not valid UTF-8 or a `%` that starts no escape (2.4.0's
* decodeURIComponent threw and the target was kept raw), literal
* (resolveTargetLiteral). `alt` is the other reading, when the target has
* an escape that can change its structure (`%2F`, `%5C`, `%2E`).
*/
function resolveReadings(baseDir, target) {
	const t = stripFragment(target);
	const structural = /%(2f|5c|2e)/i.test(t);
	if (malformedEscapes(t)) {
		const literal = resolveTargetLiteral(baseDir, t);
		return structural ? {
			target: literal,
			alt: resolveTargetDecoded(baseDir, t)
		} : { target: literal };
	}
	const decoded = resolveTargetDecoded(baseDir, t);
	return structural ? {
		target: decoded,
		alt: resolveTargetLiteral(baseDir, t)
	} : { target: decoded };
}
/** True when decodeURIComponent would throw: a `%` that starts no escape, or escapes that are not valid UTF-8. Linear. */
function malformedEscapes(name) {
	let i = name.indexOf("%");
	while (i !== -1) {
		const b = hexByte(name, i);
		if (b < 0) return true;
		if (b < 128) i += 3;
		else {
			const len = utf8Length(name, i, b);
			if (!len) return true;
			i += 3 * len;
		}
		i = name.indexOf("%", i);
	}
	return false;
}
/**
* The decoder's reading: `/`, `\`, `%2F` and `%5C` separate segments, and a
* segment that is `.` or `..` once `%2E` is decoded is a dot segment. Each
* other segment is put in canonical form once.
*/
function resolveTargetDecoded(baseDir, target) {
	const t = stripFragment(target).replace(/%2f|%5c|\\/gi, "/");
	const segments = t.startsWith("/") ? [] : baseDir.split("/").filter((s) => s !== "");
	for (const seg of t.split("/")) {
		const dots = seg.length <= 6 ? seg.replace(/%2e/gi, ".") : seg;
		if (dots === "" || dots === ".") continue;
		if (dots === "..") segments.pop();
		else segments.push(canonicalPartName(seg));
	}
	return segments.join("/");
}
/**
* Resolves a relationship target taking every escape literally: only `/` and
* `\` separate segments and only literal `.` and `..` are dot segments, so
* `%2E%2E`, `%2F` and `%5C` stay part of a name.
*/
function resolveTargetLiteral(baseDir, target) {
	const t = stripFragment(target).replace(/\\/g, "/");
	const segments = t.startsWith("/") ? [] : baseDir.split("/").filter((s) => s !== "");
	for (const seg of t.split("/")) {
		if (seg === "" || seg === ".") continue;
		if (seg === "..") segments.pop();
		else segments.push(canonicalPartName(seg));
	}
	return segments.join("/");
}
/**
* Zip container reader (docs/api.md §6, §8). Internal.
*
* `openZip` parses the central directory synchronously and validates the whole
* layout before any data is inflated:
* - end-of-central-directory record, with zip64 records when present;
* - single-disk archives only;
* - every entry's local header must agree with its central record;
* - entry data must not overlap other entries or the central directory;
* - duplicate names, encryption and methods other than 0 and 8 are rejected.
*
* Reading an entry counts the actual decompressed bytes against the limits
* (never trusting declared sizes), stops when an entry produces more than it
* declared, and verifies its CRC-32.
*/
/** The zip-related defaults of docs/api.md §5.2, the same values as DEFAULT_READ_LIMITS (measured in JSE-6). */
var DEFAULT_ZIP_LIMITS = Object.freeze({
	maxInputBytes: 268435456,
	maxEntries: 1e4,
	maxEntryBytes: 536870912,
	maxTotalBytes: 1073741824,
	maxRatio: 1e3
});
var SIG_LOCAL = 67324752;
var SIG_CENTRAL = 33639248;
var SIG_EOCD = 101010256;
var SIG_ZIP64_EOCD = 101075792;
var SIG_ZIP64_LOCATOR = 117853008;
var FLAG_ENCRYPTED = 1;
var FLAG_DATA_DESCRIPTOR = 8;
var FLAG_UTF8 = 2048;
var EXTRA_ZIP64 = 1;
var EXTRA_UNICODE_PATH = 28789;
var METHOD_AES = 99;
/** Code page 437, bytes 0x80..0xFF: the spec's default encoding for names without bit 11. */
var CP437_HIGH = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\xA0";
function invalid(message, details) {
	return new FormatError("ZIP_INVALID", message, details ? { details } : void 0);
}
function limitError(limit, value, max, what) {
	return new LimitError("LIMIT_EXCEEDED", `${what} exceeds the ${limit} limit (${max}).`, { details: {
		limit,
		value,
		max
	} });
}
var Cursor = class {
	bytes;
	pos;
	view;
	constructor(bytes, pos) {
		this.bytes = bytes;
		this.pos = pos;
		this.view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
	}
	need(n) {
		if (this.pos < 0 || this.pos + n > this.bytes.length) throw invalid("Unexpected end of zip data.");
	}
	u16() {
		this.need(2);
		const v = this.view.getUint16(this.pos, true);
		this.pos += 2;
		return v;
	}
	u32() {
		this.need(4);
		const v = this.view.getUint32(this.pos, true);
		this.pos += 4;
		return v;
	}
	u64() {
		const lo = this.u32();
		const v = this.u32() * 4294967296 + lo;
		if (!Number.isSafeInteger(v)) throw invalid("Zip64 value out of range.");
		return v;
	}
	take(n) {
		this.need(n);
		const out = this.bytes.subarray(this.pos, this.pos + n);
		this.pos += n;
		return out;
	}
};
function decodeName(raw, flags, extra) {
	if (flags & FLAG_UTF8) try {
		return decodeUtf8Strict(raw);
	} catch {
		throw invalid("Entry name is not valid UTF-8.");
	}
	const unicode = findExtra(extra, EXTRA_UNICODE_PATH);
	if (unicode && unicode.length >= 5 && unicode[0] === 1) {
		if (new Cursor(unicode, 1).u32() === crc32(raw)) try {
			return decodeUtf8Strict(unicode.subarray(5));
		} catch {}
	}
	let s = "";
	for (const b of raw) s += b < 128 ? String.fromCharCode(b) : CP437_HIGH[b - 128];
	return s;
}
function findExtra(extra, id) {
	const c = new Cursor(extra, 0);
	while (c.pos + 4 <= extra.length) {
		const tag = c.u16();
		const len = c.u16();
		if (c.pos + len > extra.length) return void 0;
		const body = c.take(len);
		if (tag === id) return body;
	}
}
function findEocd(bytes) {
	const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
	const last = bytes.length - 22;
	const first = Math.max(0, last - 65535);
	for (let p = last; p >= first; p--) if (view.getUint32(p, true) === SIG_EOCD) {
		const commentLength = view.getUint16(p + 20, true);
		if (p + 22 + commentLength <= bytes.length) return p;
	}
	throw invalid("Not a zip file: no end-of-central-directory record.");
}
/** Bytes of a stored entry checksummed between two abort checks. */
var STORED_CRC_STEP = 1048576;
/** Parses and validates the archive layout. Does not inflate anything. */
function openZip(bytes, options = {}) {
	const limits = {
		...DEFAULT_ZIP_LIMITS,
		...options.limits
	};
	const codec = options.codec ?? nativeCodec;
	if (bytes.length > limits.maxInputBytes) throw limitError("maxInputBytes", bytes.length, limits.maxInputBytes, "Input size");
	if (bytes.length < 22) throw invalid("Not a zip file: too short.");
	const eocdPos = findEocd(bytes);
	const e = new Cursor(bytes, eocdPos + 4);
	const disk = e.u16();
	const cdDisk = e.u16();
	const entriesOnDisk = e.u16();
	let entryCount = e.u16();
	let cdSize = e.u32();
	let cdOffset = e.u32();
	let cdLimit = eocdPos;
	if (eocdPos >= 20 && new Cursor(bytes, eocdPos - 20).u32() === SIG_ZIP64_LOCATOR) {
		const l = new Cursor(bytes, eocdPos - 16);
		const z64Disk = l.u32();
		const z64Pos = l.u64();
		const totalDisks = l.u32();
		if (z64Disk !== 0 || totalDisks > 1) throw invalid("Multi-disk zip archives are not supported.");
		if (z64Pos + 56 > eocdPos - 20) throw invalid("Zip64 end-of-central-directory record out of range.");
		const z = new Cursor(bytes, z64Pos);
		if (z.u32() !== SIG_ZIP64_EOCD) throw invalid("Bad zip64 end-of-central-directory signature.");
		z.u64();
		z.u16();
		z.u16();
		const z64ThisDisk = z.u32();
		const z64CdDisk = z.u32();
		z.u64();
		entryCount = z.u64();
		cdSize = z.u64();
		cdOffset = z.u64();
		if (z64ThisDisk !== 0 || z64CdDisk !== 0) throw invalid("Multi-disk zip archives are not supported.");
		cdLimit = z64Pos;
	} else {
		if (disk !== 0 || cdDisk !== 0 || entriesOnDisk !== entryCount) throw invalid("Multi-disk zip archives are not supported.");
		if (entryCount === 65535 || cdSize === 4294967295 || cdOffset === 4294967295) throw invalid("Zip64 values without a zip64 end-of-central-directory locator.");
	}
	if (entryCount > limits.maxEntries) throw limitError("maxEntries", entryCount, limits.maxEntries, "Entry count");
	if (cdOffset + cdSize > cdLimit) throw invalid("Central directory out of range.");
	if (entryCount * 46 > cdSize) throw invalid("Central directory too small for its entry count.");
	const entries = [];
	const byName = /* @__PURE__ */ new Map();
	const spans = [];
	const c = new Cursor(bytes.subarray(0, cdOffset + cdSize), cdOffset);
	for (let i = 0; i < entryCount; i++) {
		if (c.u32() !== SIG_CENTRAL) throw invalid("Bad central directory signature.", { index: i });
		c.u16();
		c.u16();
		const flags = c.u16();
		const method = c.u16();
		const time = c.u16();
		const date = c.u16();
		const crc = c.u32();
		let compressedSize = c.u32();
		let size = c.u32();
		const nameLength = c.u16();
		const extraLength = c.u16();
		const commentLength = c.u16();
		let diskStart = c.u16();
		c.u16();
		c.u32();
		let localOffset = c.u32();
		const rawName = c.take(nameLength);
		const extra = c.take(extraLength);
		c.take(commentLength);
		const z64 = findExtra(extra, EXTRA_ZIP64);
		if (z64) {
			const x = new Cursor(z64, 0);
			if (size === 4294967295) size = x.u64();
			if (compressedSize === 4294967295) compressedSize = x.u64();
			if (localOffset === 4294967295) localOffset = x.u64();
			if (diskStart === 65535) diskStart = x.u32();
		}
		if (diskStart !== 0) throw invalid("Multi-disk zip archives are not supported.");
		const name = decodeName(rawName, flags, extra);
		if (flags & 65 || method === METHOD_AES) throw new FormatError("ZIP_ENCRYPTED", `Entry ${excerpt(name)} is encrypted.`, { details: { entry: name } });
		if (method !== 0 && method !== 8) throw new FormatError("ZIP_UNSUPPORTED_METHOD", `Entry ${excerpt(name)} uses compression method ${method}.`, { details: {
			entry: name,
			method
		} });
		if (method === 0 && compressedSize !== size) throw invalid(`Stored entry ${excerpt(name)} has mismatched sizes.`);
		if (byName.has(name)) throw invalid(`Duplicate entry name: ${excerpt(name)}`, { entry: name });
		const l = new Cursor(bytes, localOffset);
		if (localOffset + 30 > cdOffset || l.u32() !== SIG_LOCAL) throw invalid(`Bad local header for ${excerpt(name)}.`, { entry: name });
		l.u16();
		const lFlags = l.u16();
		const lMethod = l.u16();
		l.u16();
		l.u16();
		const lCrc = l.u32();
		const lCompressed = l.u32();
		const lSize = l.u32();
		const lNameLength = l.u16();
		const lExtraLength = l.u16();
		const lName = l.take(lNameLength);
		l.take(lExtraLength);
		let agrees = lNameLength === nameLength && lName.every((b, k) => b === rawName[k]) && lMethod === method && (lFlags & FLAG_ENCRYPTED) === 0;
		if (agrees && !(lFlags & FLAG_DATA_DESCRIPTOR)) agrees = lCrc === crc && (lCompressed === compressedSize || lCompressed === 4294967295) && (lSize === size || lSize === 4294967295);
		if (!agrees) throw invalid(`Local header disagrees with the central directory for ${excerpt(name)}.`, { entry: name });
		const dataOffset = l.pos;
		const dataEnd = dataOffset + compressedSize;
		if (dataEnd > cdOffset) throw invalid(`Data of ${excerpt(name)} runs into the central directory.`, { entry: name });
		spans.push({
			start: localOffset,
			end: dataEnd,
			name
		});
		const info = Object.freeze({
			name,
			method,
			flags,
			crc32: crc,
			compressedSize,
			size,
			modified: fromDosDateTime(date, time),
			dataOffset
		});
		entries.push(info);
		byName.set(name, info);
	}
	spans.sort((a, b) => a.start - b.start);
	for (let i = 1; i < spans.length; i++) if (spans[i].start < spans[i - 1].end) throw invalid(`Entries ${excerpt(spans[i - 1].name)} and ${excerpt(spans[i].name)} overlap.`);
	let totalBytesRead = 0;
	const resolve = (entry) => {
		const info = typeof entry === "string" ? byName.get(entry) : entry;
		if (!info || byName.get(info.name) !== info) throw new Error(`No such zip entry: ${typeof entry === "string" ? entry : entry.name}`);
		return info;
	};
	const countTotal = (n) => {
		totalBytesRead += n;
		if (totalBytesRead > limits.maxTotalBytes) throw limitError("maxTotalBytes", totalBytesRead, limits.maxTotalBytes, "Total decompressed size");
	};
	async function* stream(entry, signal) {
		const info = resolve(entry);
		throwIfAborted$1(signal);
		if (info.size > limits.maxEntryBytes) throw limitError("maxEntryBytes", info.size, limits.maxEntryBytes, `Entry ${excerpt(info.name)}`);
		const data = bytes.subarray(info.dataOffset, info.dataOffset + info.compressedSize);
		let crc = 0;
		let produced = 0;
		if (info.method === 0) {
			countTotal(data.length);
			for (let at = 0; at < data.length; at += STORED_CRC_STEP) {
				if (at > 0) throwIfAborted$1(signal);
				crc = crc32(data.subarray(at, at + STORED_CRC_STEP), crc);
			}
			produced = data.length;
			if (crc !== info.crc32) throw crcMismatch(info);
			yield data;
			return;
		}
		const chunks = codec.inflateRaw(data, {
			maxOutputBytes: limits.maxEntryBytes,
			maxRatio: limits.maxRatio
		}, signal);
		for await (const chunk of chunks) {
			produced += chunk.length;
			if (produced > info.size) throw invalid(`Entry ${excerpt(info.name)} is larger than declared.`, { entry: info.name });
			countTotal(chunk.length);
			crc = crc32(chunk, crc);
			yield chunk;
		}
		if (produced !== info.size) throw invalid(`Entry ${excerpt(info.name)} is smaller than declared.`, { entry: info.name });
		if (crc !== info.crc32) throw crcMismatch(info);
	}
	return {
		entries,
		get: (name) => byName.get(name),
		stream,
		async read(entry, signal) {
			const parts = [];
			for await (const chunk of stream(entry, signal)) parts.push(chunk);
			return concatBytes(parts);
		},
		get totalBytesRead() {
			return totalBytesRead;
		}
	};
}
function crcMismatch(info) {
	return new FormatError("ZIP_CRC_MISMATCH", `CRC-32 mismatch in ${excerpt(info.name)}.`, { details: { entry: info.name } });
}
/**
* A1 reference shifter for shared formulas (docs/api.md §12 Q6). Internal.
*
* Shifts relative cell references, `$` anchors stay; handles ranges, whole
* column (`A:C`) and whole row (`1:3`) ranges and sheet-qualified references.
* String literals, quoted sheet names and bracketed parts (structured
* references, external workbook indexes) are copied unchanged. Returns
* undefined when a shifted reference would leave the sheet, so the caller
* keeps the cached value only.
*
* A master formula is scanned once (`compileFormula`) into the text between its
* references and the references themselves; each cell that shares it then costs
* its number of references plus the length of its own text (`shiftCompiled`),
* and whether its references stay on the sheet is known in constant time
* (`canShift`). Before JSE-62 every cell rescanned the master character by
* character and built its text with `+=`, so N cells sharing a long formula
* cost N times the master's length in time and much more in memory.
*/
var MAX_ROW = 1048576;
var MAX_COL = 16384;
function colNumber(letters) {
	let n = 0;
	for (let i = 0; i < letters.length; i++) n = n * 26 + (letters.toUpperCase().charCodeAt(i) - 64);
	return n;
}
function colLetters(n) {
	let s = "";
	while (n > 0) {
		const r = (n - 1) % 26;
		s = String.fromCharCode(65 + r) + s;
		n = Math.floor((n - 1) / 26);
	}
	return s;
}
/** A letter or digit, by character code (JSE-62: a regex test per character made long masters slow). */
function isAlnumCode(c) {
	return c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122;
}
/** Part of a word: a letter, digit, `_`, `.` or `\\`. */
function isWordCode(c) {
	return isAlnumCode(c) || c === 95 || c === 46 || c === 92;
}
/**
* Excel's own limit on the length of a formula. A shared formula's master that
* is longer is not expanded into the cells that share it (JSE-62): no
* spreadsheet application writes one, and expanding it multiplied a few KB of
* file into gigabytes.
*/
var MAX_SHARED_FORMULA_LENGTH = 8192;
/** Work done by the shifter, for the bounded-work tests (JSE-62). */
var shiftWork = {
	compiles: 0,
	compiledChars: 0,
	shifts: 0,
	shiftedChars: 0
};
var COLS_REF = 0;
var ROWS_REF = 1;
var CELL_REF = 2;
/**
* Scans `formula` once, in time proportional to its length. With `boundsOnly`
* only the relative bounds are kept (for `canShift`; no text can be built from
* the result): what importDataset needs.
*/
function compileFormula(formula, boundsOnly = false) {
	shiftWork.compiles++;
	shiftWork.compiledChars += formula.length;
	const segs = [];
	const refs = [];
	let rowMin = Infinity;
	let rowMax = -Infinity;
	let colMin = Infinity;
	let colMax = -Infinity;
	const relRow = (anchor, v) => {
		if (anchor === "$") return;
		if (v < rowMin) rowMin = v;
		if (v > rowMax) rowMax = v;
	};
	const relCol = (anchor, v) => {
		if (anchor === "$") return;
		if (v < colMin) colMin = v;
		if (v > colMax) colMax = v;
	};
	let segStart = 0;
	let i = 0;
	const n = formula.length;
	while (i < n) {
		const code = formula.charCodeAt(i);
		if (code === 34 || code === 39) {
			let j = i + 1;
			for (; j < n; j++) if (formula.charCodeAt(j) === code) {
				if (formula.charCodeAt(j + 1) === code) j++;
				else break;
			}
			i = j + 1;
			continue;
		}
		if (code === 91) {
			let depth = 0;
			let j = i;
			for (; j < n; j++) {
				const c = formula.charCodeAt(j);
				if (c === 91) depth++;
				else if (c === 93 && --depth === 0) break;
			}
			i = j + 1;
			continue;
		}
		const prev = i > 0 ? formula.charCodeAt(i - 1) : -1;
		if ((code === 36 || isAlnumCode(code)) && !isWordCode(prev) && prev !== 36) {
			const ref = parseRef$1(formula, i);
			if (ref) {
				const r = ref.ref;
				if (!boundsOnly) {
					segs.push(formula.slice(segStart, i));
					refs.push(r);
				}
				if (r.kind === COLS_REF) {
					relCol(r.aAnchor, r.a);
					relCol(r.bAnchor, r.b);
				} else if (r.kind === ROWS_REF) {
					relRow(r.aAnchor, r.a);
					relRow(r.bAnchor, r.b);
				} else {
					relCol(r.aAnchor, r.a);
					relRow(r.bAnchor, r.b);
				}
				i = segStart = ref.end;
				continue;
			}
			let j = i + 1;
			while (j < n && isWordCode(formula.charCodeAt(j))) j++;
			i = j;
			continue;
		}
		i++;
	}
	if (boundsOnly) return {
		source: formula,
		segs: [],
		slots: [],
		uniq: [],
		literalLength: 0,
		rowMin,
		rowMax,
		colMin,
		colMax
	};
	segs.push(formula.slice(segStart));
	const outSegs = [segs[0]];
	const slots = [];
	const uniq = [];
	const index = /* @__PURE__ */ new Map();
	for (let k = 0; k < refs.length; k++) {
		const r = refs[k];
		const next = segs[k + 1];
		if (r.aAnchor === "$" && r.bAnchor === "$") {
			outSegs[outSegs.length - 1] += refText(r, 0, 0) + next;
			continue;
		}
		const key = `${r.kind}${r.aAnchor}${r.a},${r.bAnchor}${r.b}`;
		let u = index.get(key);
		if (u === void 0) {
			u = uniq.length;
			uniq.push(r);
			index.set(key, u);
		}
		slots.push(u);
		outSegs.push(next);
	}
	let literalLength = 0;
	for (const t of outSegs) literalLength += t.length;
	return {
		source: formula,
		segs: outSegs,
		slots,
		uniq,
		literalLength,
		rowMin,
		rowMax,
		colMin,
		colMax
	};
}
/** Column letters, cached: shifted references format the same columns over and over. */
var LETTERS = [];
function letters(n) {
	return LETTERS[n] ??= colLetters(n);
}
/** The text of `r` shifted by (dRow, dCol); every relative part must stay on the sheet (canShift). */
function refText(r, dRow, dCol) {
	if (r.kind === COLS_REF) return `${r.aAnchor}${letters(shiftPart(r.aAnchor, r.a, dCol, MAX_COL))}:${r.bAnchor}${letters(shiftPart(r.bAnchor, r.b, dCol, MAX_COL))}`;
	if (r.kind === ROWS_REF) return `${r.aAnchor}${shiftPart(r.aAnchor, r.a, dRow, MAX_ROW)}:${r.bAnchor}${shiftPart(r.bAnchor, r.b, dRow, MAX_ROW)}`;
	return `${r.aAnchor}${letters(shiftPart(r.aAnchor, r.a, dCol, MAX_COL))}${r.bAnchor}${shiftPart(r.bAnchor, r.b, dRow, MAX_ROW)}`;
}
/** Whether every relative reference of `c` stays on the sheet when shifted by (dRow, dCol). Constant time. */
function canShift(c, dRow, dCol) {
	if (dRow === 0 && dCol === 0) return true;
	if (c.rowMin !== Infinity && (c.rowMin + dRow < 1 || c.rowMax + dRow > MAX_ROW)) return false;
	if (c.colMin !== Infinity && (c.colMin + dCol < 1 || c.colMax + dCol > MAX_COL)) return false;
	return true;
}
/**
* The text of `c` shifted by (dRow, dCol), built once as a flat string; or,
* when that text would be longer than `maxLength`, its length (nothing is
* built). The caller checks `canShift` first.
*/
function shiftCompiled(c, dRow, dCol, maxLength = Infinity) {
	if (dRow === 0 && dCol === 0) return c.source.length > maxLength ? c.source.length : c.source;
	const { segs, slots, uniq } = c;
	const texts = [];
	for (let u = 0; u < uniq.length; u++) texts.push(refText(uniq[u], dRow, dCol));
	let length = c.literalLength;
	for (let k = 0; k < slots.length; k++) length += texts[slots[k]].length;
	if (length > maxLength) return length;
	const parts = [segs[0]];
	for (let k = 0; k < slots.length; k++) parts.push(texts[slots[k]], segs[k + 1]);
	const out = parts.join("");
	shiftWork.shifts++;
	shiftWork.shiftedChars += out.length;
	return out;
}
/** The length of a copy shifted by (dRow, dCol), from formulaShape's `fixed` and partsOf's records; the offset must pass `canShift`. */
function shiftedLength(fixed, parts, dRow, dCol) {
	let n = fixed;
	for (let i = 0; i < parts.length; i += 3) {
		const v = parts[i + 1] + (parts[i] ? dRow : dCol);
		n += parts[i + 2] * (parts[i] ? digitCount(v) : v <= 26 ? 1 : v <= 702 ? 2 : 3);
	}
	return n;
}
function digitCount(v) {
	let d = 1;
	while (v >= 10) {
		v = Math.floor(v / 10);
		d++;
	}
	return d;
}
/**
* One pass over a master's text (JSE-71), allocating nothing per reference:
* the relative bounds as compileFormula gives them, the range of a copy's
* length and the characters that never change (the tests compute both from
* the compiled formula too); with `collectParts`, the relative parts. It walks the text as
* compileFormula does and recognises references as parseRef does (the tests
* compare the two on seeded formulas), so a copy's text is the original's
* with each reference re-printed as refText prints it.
*/
function formulaShape(formula, collectParts) {
	let rowMin = Infinity;
	let rowMax = -Infinity;
	let colMin = Infinity;
	let colMax = -Infinity;
	let fixed = formula.length;
	let relCols = 0;
	let relRows = 0;
	const keys = [];
	const col = (anchored, v) => {
		if (anchored) fixed += 1 + (v <= 26 ? 1 : v <= 702 ? 2 : 3);
		else {
			relCols++;
			if (v < colMin) colMin = v;
			if (v > colMax) colMax = v;
			if (collectParts) keys.push(v * 2);
		}
	};
	const row = (anchored, v) => {
		if (anchored) fixed += 1 + digitCount(v);
		else {
			relRows++;
			if (v < rowMin) rowMin = v;
			if (v > rowMax) rowMax = v;
			if (collectParts) keys.push(v * 2 + 1);
		}
	};
	const n = formula.length;
	let i = 0;
	while (i < n) {
		const code = formula.charCodeAt(i);
		if (code === 34 || code === 39) {
			let j = i + 1;
			for (; j < n; j++) if (formula.charCodeAt(j) === code) {
				if (formula.charCodeAt(j + 1) === code) j++;
				else break;
			}
			i = j + 1;
			continue;
		}
		if (code === 91) {
			let depth = 0;
			let j = i;
			for (; j < n; j++) {
				const c = formula.charCodeAt(j);
				if (c === 91) depth++;
				else if (c === 93 && --depth === 0) break;
			}
			i = j + 1;
			continue;
		}
		const prev = i > 0 ? formula.charCodeAt(i - 1) : -1;
		if ((code === 36 || isAlnumCode(code)) && !isWordCode(prev) && prev !== 36) {
			const end = refAt(formula, i);
			if (end >= 0) {
				fixed -= end - i;
				const r = REF;
				if (r.kind === COLS_REF) {
					col(r.aAnchored, r.a);
					col(r.bAnchored, r.b);
					fixed += 1;
				} else if (r.kind === ROWS_REF) {
					row(r.aAnchored, r.a);
					row(r.bAnchored, r.b);
					fixed += 1;
				} else {
					col(r.aAnchored, r.a);
					row(r.bAnchored, r.b);
				}
				i = end;
				continue;
			}
			let j = i + 1;
			while (j < n && isWordCode(formula.charCodeAt(j))) j++;
			i = j;
			continue;
		}
		i++;
	}
	return {
		rowMin,
		rowMax,
		colMin,
		colMax,
		min: fixed + relCols + relRows,
		max: fixed + 3 * relCols + 7 * relRows,
		fixed,
		keys
	};
}
/** refAt's result, reused (formulaShape reads it before the next call). */
var REF = {
	kind: CELL_REF,
	aAnchored: false,
	a: 0,
	bAnchored: false,
	b: 0
};
/** parseRef without allocating: the reference at `i` into REF and the index after it, or -1. */
function refAt(f, i) {
	const n = f.length;
	const aAnchored = f.charCodeAt(i) === 36;
	const p = i + (aAnchored ? 1 : 0);
	let la = 0;
	while (la < 3 && p + la < n && isLetterCode(f.charCodeAt(p + la))) la++;
	let da = 0;
	if (la === 0) while (da < 7 && p + da < n && isDigitCode(f.charCodeAt(p + da))) da++;
	const first = la || da;
	if (first > 0 && f.charCodeAt(p + first) === 58) {
		const q = p + first + 1;
		const bAnchored = q < n && f.charCodeAt(q) === 36;
		const r = q + (bAnchored ? 1 : 0);
		let second = 0;
		if (la) while (second < 3 && r + second < n && isLetterCode(f.charCodeAt(r + second))) second++;
		else while (second < 7 && r + second < n && isDigitCode(f.charCodeAt(r + second))) second++;
		if (second > 0 && isEnd(f, r + second)) {
			if (la) {
				const a = colAt(f, p, la);
				const b = colAt(f, r, second);
				if (a > MAX_COL || b > MAX_COL) return -1;
				return setRef(COLS_REF, aAnchored, a, bAnchored, b, r + second);
			}
			return setRef(ROWS_REF, aAnchored, digitsAt(f, p, da), bAnchored, digitsAt(f, r, second), r + second);
		}
	}
	if (la > 0) {
		const q = p + la;
		const bAnchored = f.charCodeAt(q) === 36;
		const r = q + (bAnchored ? 1 : 0);
		let digits = 0;
		while (digits < 7 && r + digits < n && isDigitCode(f.charCodeAt(r + digits))) digits++;
		if (digits > 0 && isEnd(f, r + digits)) {
			const c = colAt(f, p, la);
			if (c > MAX_COL) return -1;
			return setRef(CELL_REF, aAnchored, c, bAnchored, digitsAt(f, r, digits), r + digits);
		}
	}
	return -1;
}
function setRef(kind, aAnchored, a, bAnchored, b, end) {
	REF.kind = kind;
	REF.aAnchored = aAnchored;
	REF.a = a;
	REF.bAnchored = bAnchored;
	REF.b = b;
	return end;
}
/** formulaShape's keys as records: triples (isRow, value, count), one per distinct relative part. */
/** partsOf's sort buffer, reused so that sorting allocates nothing. */
var sortScratch = /* @__PURE__ */ new Int32Array(256);
function partsOf(list) {
	if (sortScratch.length < list.length) sortScratch = new Int32Array(Math.max(list.length, 2 * sortScratch.length));
	const keys = sortScratch.subarray(0, list.length);
	keys.set(list);
	keys.sort();
	let distinct = 0;
	for (let i = 0; i < keys.length; i++) if (i === 0 || keys[i] !== keys[i - 1]) distinct++;
	const out = new Array(distinct * 3).fill(0);
	let o = -3;
	for (let i = 0; i < keys.length; i++) {
		const k = keys[i];
		if (i === 0 || k !== keys[i - 1]) {
			o += 3;
			out[o] = k & 1;
			out[o + 1] = Math.floor(k / 2);
		}
		out[o + 2] = out[o + 2] + 1;
	}
	return out;
}
/** Whether a reference may end before `end`: no word character, `(`, `!` or `$` follows. */
/** colNumber(f.slice(at, at + n)) without the slice; `n` ASCII letters. */
function colAt(f, at, n) {
	let v = 0;
	for (let k = 0; k < n; k++) v = v * 26 + ((f.charCodeAt(at + k) & -33) - 64);
	return v;
}
/** Number(f.slice(at, at + n)) without the slice; `n` (at most 7) ASCII digits. */
function digitsAt(f, at, n) {
	let v = 0;
	for (let k = 0; k < n; k++) v = v * 10 + (f.charCodeAt(at + k) - 48);
	return v;
}
function isEnd(f, end) {
	if (end >= f.length) return true;
	const c = f.charCodeAt(end);
	return !(isWordCode(c) || c === 40 || c === 33 || c === 36);
}
/** A reference at `i`, or undefined if there is none. Does not depend on the offset. */
function parseRef$1(f, i) {
	const n = f.length;
	const aAnchor = f.charCodeAt(i) === 36 ? "$" : "";
	const p = i + aAnchor.length;
	const la = run(f, p, isLetterCode, 3);
	const da = la === 0 ? run(f, p, isDigitCode, 7) : 0;
	const first = la || da;
	if (first > 0 && f.charCodeAt(p + first) === 58) {
		const q = p + first + 1;
		const bAnchor = q < n && f.charCodeAt(q) === 36 ? "$" : "";
		const r = q + bAnchor.length;
		const second = run(f, r, la ? isLetterCode : isDigitCode, la ? 3 : 7);
		if (second > 0 && isEnd(f, r + second)) {
			if (la) {
				const a = colNumber(f.slice(p, p + la));
				const b = colNumber(f.slice(r, r + second));
				if (a > MAX_COL || b > MAX_COL) return void 0;
				return {
					ref: {
						kind: COLS_REF,
						aAnchor,
						a,
						bAnchor,
						b
					},
					end: r + second
				};
			}
			return {
				ref: {
					kind: ROWS_REF,
					aAnchor,
					a: Number(f.slice(p, p + da)),
					bAnchor,
					b: Number(f.slice(r, r + second))
				},
				end: r + second
			};
		}
	}
	if (la > 0) {
		const q = p + la;
		const bAnchor = f.charCodeAt(q) === 36 ? "$" : "";
		const r = q + bAnchor.length;
		const digits = run(f, r, isDigitCode, 7);
		if (digits > 0 && isEnd(f, r + digits)) {
			const col = colNumber(f.slice(p, p + la));
			if (col > MAX_COL) return void 0;
			return {
				ref: {
					kind: CELL_REF,
					aAnchor,
					a: col,
					bAnchor,
					b: Number(f.slice(r, r + digits))
				},
				end: r + digits
			};
		}
	}
}
function isLetterCode(c) {
	return c >= 65 && c <= 90 || c >= 97 && c <= 122;
}
function isDigitCode(c) {
	return c >= 48 && c <= 57;
}
/** Length of the run of `test` characters at `i`, at most `max` (a longer run then fails on the character after: no pattern accepts it there). */
function run(f, i, test, max) {
	let k = 0;
	while (k < max && i + k < f.length && test(f.charCodeAt(i + k))) k++;
	return k;
}
function shiftPart(anchor, value, delta, max) {
	if (anchor === "$") return value;
	const v = value + delta;
	return v >= 1 && v <= max ? v : void 0;
}
var EMPTY_STYLES = {
	style: () => void 0,
	numFmt: () => void 0,
	size: 0,
	indexedColors: void 0
};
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
var H_ALIGN = /* @__PURE__ */ new Set([
	"general",
	"left",
	"center",
	"right",
	"fill",
	"justify",
	"centerContinuous",
	"distributed"
]);
var V_ALIGN = /* @__PURE__ */ new Set([
	"top",
	"center",
	"bottom",
	"justify",
	"distributed"
]);
var UNDERLINE = /* @__PURE__ */ new Set([
	"single",
	"double",
	"singleAccounting",
	"doubleAccounting"
]);
function bool(v, dflt = true) {
	if (v === void 0) return dflt;
	return v === "1" || v === "true" || v === "on";
}
function num(v) {
	if (v === void 0 || v === "") return void 0;
	const n = Number(v);
	return Number.isFinite(n) ? n : void 0;
}
function int(v) {
	const n = num(v);
	return n === void 0 ? void 0 : Math.trunc(n);
}
/** CT_Color -> model colour (object forms only, §3.5.6). */
function color(a) {
	const rgb = a.get("rgb");
	if (rgb !== void 0 && /^[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$/.test(rgb)) return { rgb: (rgb.length === 6 ? `FF${rgb}` : rgb).toUpperCase() };
	const theme = int(a.get("theme"));
	if (theme !== void 0 && theme >= 0) {
		const tint = num(a.get("tint"));
		return tint === void 0 || tint === 0 ? { theme } : {
			theme,
			tint
		};
	}
	const indexed = int(a.get("indexed"));
	if (indexed !== void 0 && indexed >= 0) return { indexed };
	if (bool(a.get("auto"), false)) return { auto: true };
}
/** Parser for font properties: <font> in styles.xml and <rPr> in rich text. */
var FontBuilder = class {
	font = {};
	/** Handles one child element of <font>/<rPr>. */
	child(name, a) {
		const f = this.font;
		const val = a.get("val");
		switch (name) {
			case "name":
			case "rFont":
				if (val !== void 0) f.name = val;
				break;
			case "sz": {
				const n = num(val);
				if (n !== void 0) f.size = n;
				break;
			}
			case "color": {
				const c = color(a);
				if (c) f.color = c;
				break;
			}
			case "b":
				f.bold = bool(val);
				break;
			case "i":
				f.italic = bool(val);
				break;
			case "strike":
				f.strike = bool(val);
				break;
			case "outline":
				f.outline = bool(val);
				break;
			case "shadow":
				f.shadow = bool(val);
				break;
			case "condense":
				f.condense = bool(val);
				break;
			case "extend":
				f.extend = bool(val);
				break;
			case "u":
				if (val === void 0 || val === "single") f.underline = true;
				else if (UNDERLINE.has(val)) f.underline = val;
				else if (val === "none") f.underline = false;
				break;
			case "vertAlign":
				if (val === "superscript" || val === "subscript" || val === "baseline") f.vertAlign = val;
				break;
			case "family": {
				const n = int(val);
				if (n !== void 0) f.family = n;
				break;
			}
			case "charset": {
				const n = int(val);
				if (n !== void 0) f.charset = n;
				break;
			}
			case "scheme": if (val === "major" || val === "minor" || val === "none") f.scheme = val;
		}
	}
};
/** Streaming handler state for styles.xml. */
var StylesParser = class {
	full;
	charge;
	numFmts = /* @__PURE__ */ new Map();
	fonts = [];
	fills = [];
	borders = [];
	xfs = [];
	indexed;
	section = "";
	font;
	fill;
	fillColorTarget;
	border;
	xf;
	/**
	* @param charge Counts each record kept (number format, xf, font, fill, border,
	*   gradient stop, indexed colour) against the read's maxItems budget (JSE-52). With `styles: false`
	*   fonts, fills, gradient stops and borders are not kept and not counted.
	*/
	constructor(full, charge = () => {}) {
		this.full = full;
		this.charge = charge;
	}
	open(name, a, empty) {
		switch (name) {
			case "numFmts":
			case "fonts":
			case "fills":
			case "borders":
			case "cellXfs":
			case "cellStyleXfs":
			case "dxfs":
			case "indexedColors":
			case "colors":
			case "cellStyles":
			case "tableStyles":
			case "extLst":
				if (!empty) this.section = name;
				return;
		}
		const sec = this.section;
		if (sec === "numFmts" && name === "numFmt") {
			const id = int(a.get("numFmtId"));
			const code = a.get("formatCode");
			if (id !== void 0 && code !== void 0) {
				this.charge(1);
				this.numFmts.set(id, code);
			}
			return;
		}
		if (sec === "cellXfs" && name === "xf") {
			this.xf = {
				numFmtId: int(a.get("numFmtId")) ?? 0,
				fontId: int(a.get("fontId")) ?? 0,
				fillId: int(a.get("fillId")) ?? 0,
				borderId: int(a.get("borderId")) ?? 0
			};
			this.charge(1);
			this.xfs.push(this.xf);
			if (empty) this.xf = void 0;
			return;
		}
		if (sec === "indexedColors" && name === "rgbColor") {
			const rgb = a.get("rgb");
			if (rgb && /^[0-9A-Fa-f]{8}$/.test(rgb)) {
				this.charge(1);
				(this.indexed ??= []).push(rgb.toUpperCase());
			}
			return;
		}
		if (!this.full) return;
		if (sec === "cellXfs" && this.xf) {
			if (name === "alignment") this.xf.alignment = alignment(a);
			else if (name === "protection") {
				const p = {};
				if (a.get("locked") !== void 0) p.locked = bool(a.get("locked"));
				if (a.get("hidden") !== void 0) p.hidden = bool(a.get("hidden"));
				this.xf.protection = p;
			}
			return;
		}
		if (sec === "fonts") {
			if (name === "font") {
				this.font = new FontBuilder();
				if (empty) this.endFont();
			} else this.font?.child(name, a);
			return;
		}
		if (sec === "fills") {
			if (name === "fill") {
				this.fill = {};
				if (empty) this.endFill();
			} else if (name === "patternFill" && this.fill) {
				const t = a.get("patternType") ?? "none";
				this.fill.pattern = {
					type: "pattern",
					pattern: PATTERNS.has(t) ? t : "none"
				};
			} else if (name === "gradientFill" && this.fill) {
				const g = {
					type: "gradient",
					gradient: a.get("type") === "path" ? "path" : "linear",
					stops: []
				};
				for (const k of [
					"degree",
					"left",
					"right",
					"top",
					"bottom"
				]) {
					const n = num(a.get(k));
					if (n !== void 0) g[k] = n;
				}
				this.fill.gradient = g;
			} else if (name === "stop" && this.fill?.gradient) {
				this.fill.stop = num(a.get("position")) ?? 0;
				this.fillColorTarget = "stop";
			} else if ((name === "fgColor" || name === "bgColor") && this.fill?.pattern) {
				const c = color(a);
				if (c) this.fill.pattern[name] = c;
			} else if (name === "color" && this.fillColorTarget === "stop" && this.fill?.gradient) {
				const c = color(a);
				if (c) this.charge(1);
				if (c) this.fill.gradient.stops.push({
					position: this.fill.stop ?? 0,
					color: c
				});
			}
			return;
		}
		if (sec === "borders") {
			if (name === "border") {
				const b = {};
				if (a.get("diagonalUp") !== void 0) b.diagonalUp = bool(a.get("diagonalUp"));
				if (a.get("diagonalDown") !== void 0) b.diagonalDown = bool(a.get("diagonalDown"));
				this.border = { b };
				if (empty) this.endBorder();
			} else if (this.border && (name === "left" || name === "right" || name === "top" || name === "bottom" || name === "diagonal" || name === "start" || name === "end")) {
				const side = name === "start" ? "left" : name === "end" ? "right" : name;
				const st = a.get("style");
				if (st !== void 0 && st !== "none" && BORDER_STYLES.has(st)) {
					this.border.b[side] = { style: st };
					this.border.side = empty ? void 0 : side;
				} else this.border.side = void 0;
			} else if (name === "color" && this.border?.side) {
				const c = color(a);
				const s = this.border.b[this.border.side];
				if (c && s) s.color = c;
			}
		}
	}
	close(name) {
		switch (name) {
			case "numFmts":
			case "fonts":
			case "fills":
			case "borders":
			case "cellXfs":
			case "cellStyleXfs":
			case "dxfs":
			case "indexedColors":
			case "colors":
			case "cellStyles":
			case "tableStyles":
			case "extLst":
				this.section = name === "indexedColors" ? "colors" : "";
				return;
			case "font":
				if (this.section === "fonts") this.endFont();
				return;
			case "fill":
				if (this.section === "fills") this.endFill();
				return;
			case "stop":
				this.fillColorTarget = void 0;
				return;
			case "border":
				if (this.section === "borders") this.endBorder();
				return;
			case "left":
			case "right":
			case "top":
			case "bottom":
			case "diagonal":
			case "start":
			case "end":
				if (this.border) this.border.side = void 0;
				return;
			case "xf":
				this.xf = void 0;
				return;
			default: return;
		}
	}
	text() {}
	endFont() {
		if (this.font) {
			this.charge(1);
			this.fonts.push(this.font.font);
		}
		this.font = void 0;
	}
	endFill() {
		const f = this.fill;
		let out;
		if (f?.gradient) out = f.gradient;
		else if (f?.pattern && f.pattern.pattern !== "none") out = f.pattern;
		if (this.full) this.charge(1);
		this.fills.push(out);
		this.fill = void 0;
	}
	endBorder() {
		if (this.border) {
			const b = this.border.b;
			this.charge(1);
			this.borders.push(Object.keys(b).length ? b : void 0);
		}
		this.border = void 0;
	}
	/** Builds the shared, frozen styles. */
	result() {
		const xfs = this.xfs;
		const numFmts = this.numFmts;
		const full = this.full;
		const fmtOf = (x) => {
			const custom = numFmts.get(x.numFmtId);
			if (custom !== void 0) return custom === "General" ? void 0 : custom;
			return x.numFmtId === 0 ? void 0 : x.numFmtId;
		};
		const styles = new Array(xfs.length);
		const built = new Array(xfs.length).fill(false);
		const fonts = this.fonts;
		const fills = this.fills;
		const borders = this.borders;
		const make = (i) => {
			const x = xfs[i];
			const s = {};
			const font = fonts[x.fontId];
			if (font && x.fontId !== 0 && Object.keys(font).length) s.font = font;
			const fill = fills[x.fillId];
			if (fill && x.fillId > 1) s.fill = fill;
			const border = borders[x.borderId];
			if (border && x.borderId !== 0) s.border = border;
			if (x.alignment && Object.keys(x.alignment).length) s.alignment = x.alignment;
			const nf = fmtOf(x);
			if (nf !== void 0) s.numFmt = nf;
			if (x.protection && Object.keys(x.protection).length) s.protection = x.protection;
			return Object.keys(s).length ? deepFreeze(s) : void 0;
		};
		return {
			size: xfs.length,
			indexedColors: this.indexed,
			numFmt: (i) => {
				const x = xfs[i];
				return x ? fmtOf(x) : void 0;
			},
			style: (i) => {
				if (!full || i <= 0 || i >= xfs.length) return void 0;
				if (!built[i]) {
					styles[i] = make(i);
					built[i] = true;
				}
				return styles[i];
			}
		};
	}
};
function alignment(a) {
	const al = {};
	const h = a.get("horizontal");
	if (h !== void 0 && H_ALIGN.has(h)) al.horizontal = h;
	const v = a.get("vertical");
	if (v !== void 0 && V_ALIGN.has(v)) al.vertical = v;
	if (a.get("wrapText") !== void 0) al.wrapText = bool(a.get("wrapText"));
	if (a.get("shrinkToFit") !== void 0) al.shrinkToFit = bool(a.get("shrinkToFit"));
	if (a.get("justifyLastLine") !== void 0) al.justifyLastLine = bool(a.get("justifyLastLine"));
	const indent = int(a.get("indent"));
	if (indent !== void 0 && indent > 0) al.indent = indent;
	const rot = int(a.get("textRotation"));
	if (rot !== void 0 && rot !== 0) {
		if (rot === 255) al.rotation = "vertical";
		else if (rot >= 1 && rot <= 90) al.rotation = rot;
		else if (rot > 90 && rot <= 180) al.rotation = -(rot - 90);
	}
	const ro = int(a.get("readingOrder"));
	if (ro === 1) al.readingOrder = "ltr";
	else if (ro === 2) al.readingOrder = "rtl";
	return al;
}
function deepFreeze(o) {
	if (o && typeof o === "object" && !Object.isFrozen(o)) {
		Object.freeze(o);
		for (const v of Object.values(o)) deepFreeze(v);
	}
	return o;
}
/**
* Shared strings (xl/sharedStrings.xml) and inline strings (<is>). Internal.
*
* `<si>`/`<is>` hold either one `<t>` (plain text) or `<r>` runs with optional
* `<rPr>` fonts. Phonetic runs (`<rPh>`) are not part of the cell text and are
* skipped. Text is ST_Xstring: `_xHHHH_` escapes are decoded.
*/
/** Decodes ST_Xstring `_xHHHH_` escapes (`_x005F_` is a literal underscore). */
function decodeXstring(s) {
	if (s.indexOf("_x") === -1) return s;
	return s.replace(/_x([0-9A-Fa-f]{4})_/g, (_, hex) => String.fromCharCode(parseInt(hex, 16)));
}
/**
* The length a text will have once `decodeXstring` has run on it, counted
* chunk by chunk as the text streams in (JSE-58), so a cell's text can be
* refused before it is held whole. `committed` never exceeds the final
* length: up to six trailing characters that may start an escape are held
* back until the next chunk or `end()`. With `decode` false the text is
* counted as it is (`<v>` of number, date, error and boolean cells).
*/
var XstringLength = class {
	decode;
	/** Characters known so far. */
	committed = 0;
	tail = "";
	constructor(decode = true) {
		this.decode = decode;
	}
	add(chunk) {
		if (!this.decode) {
			this.committed += chunk.length;
			return;
		}
		const s = this.tail.length ? this.tail + chunk : chunk;
		const n = s.length;
		let i = 0;
		let escapes = 0;
		for (let j = s.indexOf("_x"); j !== -1 && j + 7 <= n; j = s.indexOf("_x", i)) if (isHex(s.charCodeAt(j + 2)) && isHex(s.charCodeAt(j + 3)) && isHex(s.charCodeAt(j + 4)) && isHex(s.charCodeAt(j + 5)) && s.charCodeAt(j + 6) === 95) {
			escapes++;
			i = j + 7;
		} else i = j + 1;
		const cut = Math.max(i, n - 6);
		this.committed += cut - 6 * escapes;
		this.tail = cut < n ? s.slice(cut) : "";
	}
	/** Settles the held-back characters and returns the final length. */
	end() {
		this.committed += this.tail.length;
		this.tail = "";
		return this.committed;
	}
};
function isHex(c) {
	return c >= 48 && c <= 57 || c >= 65 && c <= 70 || c >= 97 && c <= 102;
}
/** The LimitError for a cell's text over maxCellTextLength; `value` is max + 1, "more than max" (JSE-58). */
function cellTextTooLong(max, details = {}) {
	const where = typeof details["ref"] === "string" && details["ref"] !== "" ? `Cell ${details["ref"]}: its` : "A cell's";
	return new LimitError("LIMIT_EXCEEDED", `${where} text is longer than maxCellTextLength (${max}) characters.`, { details: {
		limit: "maxCellTextLength",
		value: max + 1,
		max,
		...details
	} });
}
/**
* Counts text the reader keeps outside cells (header and footer text, a
* defined name's formula, a document property's value) against
* maxCellTextLength as it streams in, so it is refused before it is held
* whole (JSE-58 review). This text is kept as written, so it is counted as
* written. `what` names it in the error message.
*/
var TextBudget = class {
	max;
	what;
	n = 0;
	constructor(max, what) {
		this.max = max;
		this.what = what;
	}
	add(s) {
		this.n += s.length;
		if (this.n > this.max) throw new LimitError("LIMIT_EXCEEDED", `${this.what} is longer than maxCellTextLength (${this.max}) characters.`, { details: {
			limit: "maxCellTextLength",
			value: this.max + 1,
			max: this.max
		} });
	}
};
/**
* Collects one string item (<si> or <is>). Feed it the events between the
* item's open and close; `value()` gives the string or rich text.
*/
var StringItem = class {
	charge;
	max;
	details;
	/**
	* @param charge Counts each run after the first against the read's maxItems budget (JSE-52).
	* @param max maxCellTextLength: the item's text (all runs together, after decoding) may not be
	*   longer; checked as the text arrives, so a longer item is refused before it is held whole (JSE-58).
	* @param details Extra `details` for the LimitError (a sheet cell's `ref`).
	*/
	constructor(charge = () => {}, max = Infinity, details = {}) {
		this.charge = charge;
		this.max = max;
		this.details = details;
	}
	/** Decoded length of the plain text and of the current run; finished runs are in `runsLength`. */
	plainLength = new XstringLength();
	runLength = new XstringLength();
	runsLength = 0;
	runs = [];
	plain = "";
	hasRuns = false;
	inT = false;
	inRun = false;
	inRPh = 0;
	runText = "";
	font;
	inRPr = false;
	open(name, a) {
		if (this.inRPh > 0) {
			this.inRPh++;
			return;
		}
		switch (name) {
			case "rPh":
				this.inRPh = 1;
				return;
			case "r":
				this.inRun = true;
				this.hasRuns = true;
				this.runText = "";
				this.runLength = new XstringLength();
				this.font = void 0;
				return;
			case "rPr":
				this.inRPr = true;
				this.font = new FontBuilder();
				return;
			case "t":
				this.inT = true;
				return;
			default: if (this.inRPr) this.font?.child(name, a);
		}
	}
	close(name) {
		if (this.inRPh > 0) {
			this.inRPh--;
			return;
		}
		switch (name) {
			case "t":
				this.inT = false;
				return;
			case "rPr":
				this.inRPr = false;
				return;
			case "r": {
				this.runsLength += this.runLength.end();
				this.check(0);
				if (this.runs.length > 0) this.charge(1);
				const run = { text: decodeXstring(this.runText) };
				if (this.font && Object.keys(this.font.font).length) run.font = this.font.font;
				this.runs.push(run);
				this.inRun = false;
				return;
			}
			default: return;
		}
	}
	text(s) {
		if (!this.inT || this.inRPh > 0) return;
		if (this.inRun) {
			this.runLength.add(s);
			this.check(this.runLength.committed);
			this.runText += s;
		} else {
			this.plainLength.add(s);
			this.check(0);
			this.plain += s;
		}
	}
	/** Throws once the text known so far (`current`: the open run's) is longer than max. */
	check(current) {
		if (this.plainLength.committed + this.runsLength + current > this.max) throw cellTextTooLong(this.max, this.details);
	}
	value(mode) {
		this.plainLength.end();
		this.check(0);
		if (!this.hasRuns) return decodeXstring(this.plain);
		if (mode === "plain") return this.runs.map((r) => r.text).join("");
		return { richText: this.runs };
	}
};
/** Handler for sharedStrings.xml. */
var SharedStringsParser = class {
	mode;
	max;
	stopAfter;
	charge;
	maxText;
	keep;
	strings = [];
	/** Items decoded so far; with `keep` false, the only record of them (inspect, JSE-71). */
	count = 0;
	item;
	depth = 0;
	control;
	/**
	* `stopAfter`: decode only the first `stopAfter` items, then jump to the
	* end of the part without tokenizing the rest (previews, ReadOptions.maxRows).
	*/
	constructor(mode, max, stopAfter = Infinity, charge = () => {}, maxText = Infinity, keep = true) {
		this.mode = mode;
		this.max = max;
		this.stopAfter = stopAfter;
		this.charge = charge;
		this.maxText = maxText;
		this.keep = keep;
	}
	attach(control) {
		this.control = control;
		if (this.stopAfter <= 0) this.stopped = true;
	}
	/** True once stopAfter items were decoded and the rest of the part is skipped. */
	stopped = false;
	push(item) {
		if (this.keep) this.strings.push(item);
		this.count++;
		if (this.count >= this.stopAfter && !this.stopped && this.control) {
			this.stopped = true;
			this.control.skipToEndOf(1);
		}
	}
	open(name, a, empty) {
		if (this.stopped && !this.item && name === "si") {
			if (!empty) this.control?.skipToEndOf(1);
			return;
		}
		if (this.item) {
			if (!empty) this.depth++;
			this.item.open(name, a);
			if (empty) this.item.close(name);
			return;
		}
		if (name === "si") {
			if (this.count >= this.max) throw new LimitError("LIMIT_EXCEEDED", `More than maxSharedStrings (${this.max}) shared strings.`, { details: {
				limit: "maxSharedStrings",
				value: this.count + 1,
				max: this.max
			} });
			if (empty) this.push("");
			else {
				this.item = new StringItem(this.charge, this.maxText);
				this.depth = 0;
			}
		}
	}
	close(name) {
		if (!this.item) return;
		if (this.depth === 0 && name === "si") {
			const value = this.item.value(this.mode);
			this.item = void 0;
			this.push(value);
			return;
		}
		this.depth--;
		this.item.close(name);
	}
	text(s) {
		this.item?.text(s);
	}
};
var MAX_ROWS = 1048576;
var MAX_COLS = 16384;
/** `<col>` ranges kept before they are applied together (see SheetParser.flushCols). */
var COL_BATCH = 16384;
var ERROR_CODES = /* @__PURE__ */ new Set([
	"#NULL!",
	"#DIV/0!",
	"#VALUE!",
	"#REF!",
	"#NAME?",
	"#NUM!",
	"#N/A",
	"#GETTING_DATA",
	"#SPILL!",
	"#CALC!",
	"#FIELD!",
	"#BLOCKED!",
	"#CONNECT!",
	"#UNKNOWN!",
	"#BUSY!",
	"#PYTHON!",
	"#EXTERNAL!"
]);
/**
* Shared-string cells whose text is filled in after the sheets are parsed
* (ReadOptions.maxRows): the reader then decodes only the shared strings
* up to the highest index the read rows use. Parallel arrays, one entry per
* cell, kept small because a capped read can still hold many cells.
*/
var DeferredStrings = class {
	cells = [];
	indexes = [];
	rows = [];
	cols = [];
	refs = [];
	sheets = [];
	parts = [];
	maxIndex = -1;
	/** Fills each cell from `sst`; a missing entry is reported and the cell dropped unless it has a formula or style, as on the full path. */
	resolve(sst, warn, checkAbort) {
		for (let i = 0; i < this.cells.length; i++) {
			if (checkAbort && (i & 4095) === 4095) checkAbort();
			const cell = this.cells[i];
			const str = sst[this.indexes[i]];
			if (str === void 0) {
				warn(this.refs[i], this.sheets[i], this.parts[i], this.indexes[i]);
				delete cell.value;
				cell.type = "empty";
				const row = this.rows[i];
				if (cell.formula === void 0 && cell.style === void 0 && row[this.cols[i]] === cell) row[this.cols[i]] = void 0;
				continue;
			}
			cell.value = str;
			cell.type = typeof str === "string" ? "string" : "richText";
		}
	}
};
/** Bytes (UTF-8) of shared-formula masters a sheet keeps, at most, until a copy needs them (inspect, JSE-71). */
var PENDING_TEXT = 8388608;
/**
* A shared formula's master as inspect keeps it (keepCells false, JSE-71):
* numbers only, in one small object; the bounds are canShift's.
*/
var UTF8 = new globalThis.TextEncoder();
var UTF8_TEXT = new globalThis.TextDecoder();
var LeanMaster = class {
	row;
	col;
	length;
	rowMin = Infinity;
	rowMax = -Infinity;
	colMin = Infinity;
	colMax = -Infinity;
	/** Whether every copy fits maxCellTextLength; `parts`, when set, decides per copy instead. */
	fits = false;
	fixed = 0;
	parts = void 0;
	/** The master's text, as UTF-8, until it is shaped (setLean); then undefined. */
	text = void 0;
	constructor(row, col, length) {
		this.row = row;
		this.col = col;
		this.length = length;
	}
};
/** Maximum digit width of Calibri 11 in pixels; the writer uses the same value (internal/write/sheet-features.ts). */
var MAX_DIGIT_WIDTH = 7;
/**
* A column width as stored in the file (characters plus padding, ECMA-376
* §18.3.1.13) to the width Excel's UI shows, which the model uses (§3.3).
* The inverse of the writer's conversion: 20 is written as 20.7109375 and
* reads back as 20.
*/
function fileWidthToChars(width) {
	if (width <= 0) return 0;
	const px = Math.trunc((256 * width + Math.trunc(128 / MAX_DIGIT_WIDTH)) / 256 * MAX_DIGIT_WIDTH);
	return Math.max(0, Math.trunc((px - 5) / MAX_DIGIT_WIDTH * 100 + .5) / 100);
}
/** Parses "B12" -> [row 11, col 1]; undefined if not an A1 cell reference. */
function parseRef(ref) {
	const n = ref.length;
	let i = 0;
	if (ref.charCodeAt(0) === 36) i++;
	let col = 0;
	const colStart = i;
	for (; i < n; i++) {
		let c = ref.charCodeAt(i);
		if (c >= 97 && c <= 122) c -= 32;
		if (c < 65 || c > 90) break;
		col = col * 26 + (c - 64);
	}
	const letters = i - colStart;
	if (letters < 1 || letters > 3) return void 0;
	if (ref.charCodeAt(i) === 36) i++;
	let row = 0;
	const rowStart = i;
	for (; i < n; i++) {
		const c = ref.charCodeAt(i);
		if (c < 48 || c > 57) return void 0;
		row = row * 10 + (c - 48);
	}
	const digits = i - rowStart;
	if (digits < 1 || digits > 7) return void 0;
	return [row - 1, col - 1];
}
/** "A1:B2" -> A1 with the dollar signs removed (sheet qualification stripped). */
function cleanRange(ref) {
	const bang = ref.lastIndexOf("!");
	return (bang === -1 ? ref : ref.slice(bang + 1)).replace(/\$/g, "");
}
/**
* A date-formatted number as a Date, or undefined when it is not a valid
* serial: negative, beyond 9999-12-31, or the 1900 system's fictitious
* 1900-02-29 (serial 60), which `serialToDate` maps to 1900-03-01.
*/
function dateOf(serial, date1904, dateZone) {
	if (!date1904 && Math.floor(serial) === 60) return void 0;
	try {
		return serialToDate(serial, {
			date1904,
			dateZone
		});
	} catch {
		return;
	}
}
var SheetParser = class {
	ctx;
	styles;
	opts;
	part;
	sheet;
	rows = [];
	rowProps = [];
	colProps = [];
	/** `<col>` ranges not applied yet, in document order: [first, end) columns, zero-based. */
	colRanges = [];
	/** Per column, the properties of the last `<col>` element that covers it, as far as applied. */
	colOwner = [];
	/** Columns that `colOwner` holds. */
	colCount = 0;
	/** The columns [colLo, colHi) that `colOwner` can hold. */
	colLo = MAX_COLS;
	colHi = 0;
	/** Steps spent on `<col>` ranges, from the first batch to the column objects in finish() (for the linear-work tests, JSE-52). */
	colWork = 0;
	merges = [];
	hyperlinks = [];
	/** Shared formula masters by `si`; compiled when the first cell that shares one needs it. */
	shared = /* @__PURE__ */ new Map();
	view;
	print;
	fitToPage = false;
	fitTo;
	path = [];
	curRow = -1;
	nextCol = 0;
	cell;
	textTarget;
	buf = "";
	inline;
	inlineDepth = 0;
	viewCount = 0;
	activePane;
	selections = [];
	headerKey;
	minRow = Infinity;
	minCol = Infinity;
	maxRow = -1;
	maxCol = -1;
	truncated = false;
	control;
	/** opts.keepCells (default true). */
	keep;
	/** Cells kept (or, without keepCells, that would have been), as maxCells counts them. */
	cellCount = 0;
	/** Without keepCells: the shared-formula masters by si, their reference records, and the masters whose text is pending (setLean). */
	lean = /* @__PURE__ */ new Map();
	leanRecords = 0;
	pending = [];
	pendingHead = 0;
	/** Masters in `pending` that still wait (have text); the others are dropped by compactPending. */
	pendingLive = 0;
	pendingText = 0;
	/** Without keepCells: the rows that had properties, one bit per row (for counting each once, as `rowProps` does). */
	rowPropSeen;
	constructor(name, state, ctx, styles, opts, part) {
		this.ctx = ctx;
		this.styles = styles;
		this.opts = opts;
		this.part = part;
		this.sheet = {
			name,
			rows: this.rows
		};
		if (state && state !== "visible") this.sheet.state = state;
		this.keep = opts.keepCells !== false;
	}
	attach(control) {
		this.control = control;
	}
	open(name, a, empty) {
		if (this.inline) {
			if (!empty) this.inlineDepth++;
			this.inline.open(name, a);
			if (empty) this.inline.close(name);
			return;
		}
		const parent = this.path.at(-1);
		if (!empty) this.path.push(name);
		switch (name) {
			case "c":
				if (parent === "row") this.openCell(a, empty);
				return;
			case "v":
				if (this.cell) this.startText("v");
				return;
			case "f":
				if (this.cell) {
					this.cell.fType = a.get("t");
					this.cell.fRef = a.get("ref");
					this.cell.fSi = a.get("si");
					this.cell.f = "";
					if (!empty) this.startText("f");
				}
				return;
			case "is":
				if (this.cell && !empty) {
					this.inline = new StringItem((n) => this.ctx.charge(n), this.ctx.limits.maxCellTextLength, this.cell.ref ? { ref: this.cell.ref } : {});
					this.inlineDepth = 0;
				}
				return;
			case "row":
				if (parent === "sheetData") this.openRow(a);
				return;
			case "col":
				if (parent === "cols") this.openCol(a);
				return;
			case "mergeCell": {
				const ref = a.get("ref");
				if (ref) {
					this.ctx.charge(1);
					if (this.keep) this.merges.push(cleanRange(ref));
				}
				return;
			}
			case "hyperlink":
				if (parent === "hyperlinks") {
					const ref = a.get("ref");
					if (ref) this.ctx.charge(1);
					if (ref && (this.keep || this.mayBeTooWide(ref))) this.hyperlinks.push({
						ref: cleanRange(ref),
						relId: a.getPrefixed("id"),
						location: a.get("location"),
						tooltip: a.get("tooltip")
					});
				}
				return;
			case "sheetView":
				this.openView(a);
				return;
			case "pane":
				if (parent === "sheetView" && this.viewCount === 1) this.openPane(a);
				return;
			case "selection":
				if (parent === "sheetView" && this.viewCount === 1) {
					this.ctx.charge(1);
					if (this.keep) this.selections.push({
						pane: a.get("pane"),
						activeCell: a.get("activeCell"),
						sqref: a.get("sqref")
					});
				}
				return;
			case "sheetFormatPr": {
				const w = num(a.get("defaultColWidth"));
				if (w !== void 0) this.sheet.defaultColWidth = fileWidthToChars(w);
				const h = num(a.get("defaultRowHeight"));
				if (h !== void 0) this.sheet.defaultRowHeight = h;
				return;
			}
			case "tabColor":
				if (parent === "sheetPr") {
					const c = color(a);
					if (c) this.sheet.tabColor = c;
				}
				return;
			case "pageSetUpPr":
				if (parent === "sheetPr") this.fitToPage = bool(a.get("fitToPage"), false);
				return;
			case "autoFilter":
				if (parent === "worksheet") {
					const ref = a.get("ref");
					if (ref) this.sheet.autoFilter = cleanRange(ref);
				}
				return;
			case "printOptions":
				this.openPrintOptions(a);
				return;
			case "pageMargins":
				this.openMargins(a);
				return;
			case "pageSetup":
				if (parent === "worksheet") this.openPageSetup(a);
				return;
			case "oddHeader":
			case "oddFooter":
			case "evenHeader":
			case "evenFooter":
			case "firstHeader":
			case "firstFooter":
				if (parent === "headerFooter" && !empty) {
					this.headerKey = name;
					this.startText("hf");
				}
				return;
			default: return;
		}
	}
	close(name) {
		if (this.inline) {
			if (this.inlineDepth === 0 && name === "is") {
				if (this.cell) this.cell.inline = this.inline.value(this.opts.richText);
				this.inline = void 0;
				this.path.pop();
				return;
			}
			this.inlineDepth--;
			this.inline.close(name);
			return;
		}
		this.path.pop();
		switch (name) {
			case "v":
				this.endText();
				if (this.cell && this.textTarget === "v") this.cell.v = this.buf;
				this.textTarget = void 0;
				return;
			case "f":
				this.endText();
				if (this.cell && this.textTarget === "f") this.cell.f = decodeXstring(this.buf);
				this.textTarget = void 0;
				return;
			case "c":
				if (this.cell) this.finishCell();
				return;
			case "sheetView": return;
			case "oddHeader":
			case "oddFooter":
			case "evenHeader":
			case "evenFooter":
			case "firstHeader":
			case "firstFooter":
				if (this.textTarget === "hf" && this.headerKey) this.setHeaderFooter(this.headerKey, this.buf);
				this.textTarget = void 0;
				this.headerKey = void 0;
				return;
			default: return;
		}
	}
	text(s) {
		if (this.inline) {
			this.inline.text(s);
			return;
		}
		if (!this.textTarget) return;
		if (this.textTarget === "hf") this.hfBudget?.add(s);
		const len = this.textLength;
		if (len) {
			len.add(s);
			if (len.committed > this.ctx.limits.maxCellTextLength) this.textTooLong();
		}
		this.buf += s;
	}
	/**
	* Counts the text of a cell's `<v>` or `<f>` against maxCellTextLength as it
	* arrives (JSE-58), decoded as the cell's value will be: `_xHHHH_` escapes
	* count once in strings and formulas; other `<v>` text is kept as written.
	* Header and footer text is not cell text.
	*/
	textLength;
	hfBudget;
	endText() {
		const len = this.textLength;
		this.textLength = void 0;
		if (len && len.end() > this.ctx.limits.maxCellTextLength) this.textTooLong();
	}
	textTooLong() {
		const ref = this.cell?.ref;
		throw cellTextTooLong(this.ctx.limits.maxCellTextLength, ref ? { ref } : {});
	}
	startText(target) {
		this.textTarget = target;
		this.buf = "";
		const t = this.cell?.t;
		this.textLength = target === "hf" ? void 0 : new XstringLength(target === "f" || t === "str" || t === "inlineStr");
		this.hfBudget = target === "hf" ? new TextBudget(this.ctx.limits.maxCellTextLength, "Header or footer text") : void 0;
	}
	openRow(a) {
		const r = int(a.get("r"));
		if (r !== void 0 && r >= 1) {
			if (r > 1048576) {
				this.curRow = MAX_ROWS;
				this.ctx.warn("CELL_OUT_OF_BOUNDS", `Row ${r} is beyond the format limit (${MAX_ROWS}); its cells were skipped.`, {
					part: this.part,
					sheet: this.sheet.name
				});
			} else this.curRow = r - 1;
		} else this.curRow++;
		this.nextCol = 0;
		if (this.curRow >= 1048576) return;
		if (this.curRow >= this.opts.maxRows) {
			this.truncate();
			return;
		}
		const p = {};
		const ht = num(a.get("ht"));
		if (ht !== void 0 && bool(a.get("customHeight"), false)) p.height = ht;
		if (bool(a.get("hidden"), false)) p.hidden = true;
		const ol = int(a.get("outlineLevel"));
		if (ol !== void 0 && ol > 0) p.outlineLevel = ol;
		if (bool(a.get("collapsed"), false)) p.collapsed = true;
		const s = int(a.get("s"));
		if (s !== void 0 && bool(a.get("customFormat"), false)) {
			const st = this.styles.style(s);
			if (st) p.style = st;
		}
		if (Object.keys(p).length) {
			if (!this.keep) {
				const seen = this.rowPropSeen ??= /* @__PURE__ */ new Uint8Array(131072);
				const bit = 1 << (this.curRow & 7);
				if (!(seen[this.curRow >> 3] & bit)) this.ctx.charge(1);
				seen[this.curRow >> 3] |= bit;
				return;
			}
			if (this.rowProps[this.curRow] === void 0) this.ctx.charge(1);
			this.rowProps[this.curRow] = p;
		}
	}
	openCol(a) {
		const min = int(a.get("min"));
		const max = int(a.get("max"));
		if (min === void 0 || max === void 0 || min < 1 || max < min) return;
		const p = {};
		const w = num(a.get("width"));
		if (w !== void 0 && (bool(a.get("customWidth"), false) || a.get("customWidth") === void 0)) p.width = fileWidthToChars(w);
		if (bool(a.get("hidden"), false)) p.hidden = true;
		const ol = int(a.get("outlineLevel"));
		if (ol !== void 0 && ol > 0) p.outlineLevel = ol;
		if (bool(a.get("collapsed"), false)) p.collapsed = true;
		const s = int(a.get("style"));
		if (s !== void 0) {
			const st = this.styles.style(s);
			if (st) p.style = st;
		}
		if (!Object.keys(p).length) return;
		const end = Math.min(max, MAX_COLS);
		if (min - 1 >= end) return;
		this.colRanges.push({
			first: min - 1,
			end,
			p
		});
		if (this.colRanges.length >= COL_BATCH) this.flushCols();
	}
	/**
	* Applies the pending `<col>` ranges: where they overlap, the later element
	* wins, as when each range was written out in document order. Writing every
	* column of every range cost up to 16,384 steps per element, so a tiny
	* compressed part of repeated `<col min="1" max="16384">` took minutes
	* (JSE-52). The batch is applied from last to first instead, and a column
	* already taken by a later range is jumped over (`next`, with path halving),
	* so a batch costs about its size plus the columns it covers. Batches are
	* applied in order, so a later batch still wins over an earlier one.
	*/
	flushCols() {
		const ranges = this.colRanges;
		if (!ranges.length) return;
		this.colRanges = [];
		let lo = MAX_COLS;
		let top = 0;
		for (const r of ranges) {
			if (r.end > top) top = r.end;
			if (r.first < lo) lo = r.first;
		}
		this.colWork += ranges.length;
		if (lo < this.colLo) this.colLo = lo;
		if (top > this.colHi) this.colHi = top;
		const owner = this.colOwner;
		const next = new Int32Array(top - lo + 1);
		for (let i = 0; i < next.length; i++) next[i] = i;
		this.colWork += next.length;
		const find = (col) => {
			let x = col - lo;
			while (next[x] !== x) {
				next[x] = next[next[x]];
				x = next[x];
				this.colWork++;
			}
			return x + lo;
		};
		for (let i = ranges.length - 1; i >= 0; i--) {
			const { first, end, p } = ranges[i];
			this.colWork++;
			for (let c = find(first); c < end; c = find(c + 1)) {
				if (owner[c] === void 0) this.colCount++;
				owner[c] = p;
				next[c - lo] = c + 1 - lo;
				this.colWork++;
			}
		}
	}
	openCell(a, empty) {
		let row = this.curRow;
		let col = this.nextCol;
		const r = a.get("r");
		if (r !== void 0) {
			const pos = parseRef(r);
			if (!pos) {
				this.ctx.warn("INVALID_CELL_REF", `Cell reference "${excerpt(r)}" is not valid; the cell was skipped.`, {
					part: this.part,
					sheet: this.sheet.name
				});
				this.skipCell(empty);
				return;
			}
			[row, col] = pos;
		}
		if (row < 0) row = 0;
		this.nextCol = col + 1;
		if (row >= this.opts.maxRows && row < 1048576) {
			this.truncate();
			if (!this.control) this.skipCell(empty);
			return;
		}
		if (row >= 1048576 || col >= 16384) {
			this.ctx.warn("CELL_OUT_OF_BOUNDS", `Cell ${excerpt(r ?? `${colLetters(col + 1)}${row + 1}`)} is beyond the format limits; it was skipped.`, {
				part: this.part,
				sheet: this.sheet.name
			});
			this.skipCell(empty);
			return;
		}
		this.cell = {
			row,
			col,
			ref: `${colLetters(col + 1)}${row + 1}`,
			t: a.get("t") ?? "n",
			s: int(a.get("s")) ?? 0,
			v: void 0,
			f: void 0,
			fType: void 0,
			fRef: void 0,
			fSi: void 0,
			inline: void 0
		};
		if (empty) this.finishCell();
	}
	/** maxRows reached: the rest of sheetData is tokenized but no cells are built; later elements (merges, views, …) are still read. */
	truncate() {
		if (this.truncated) return;
		this.truncated = true;
		this.ctx.warn("ROWS_TRUNCATED", `Sheet "${excerpt(this.sheet.name)}" has rows beyond maxRows (${this.opts.maxRows}); they were not read.`, {
			part: this.part,
			sheet: this.sheet.name
		});
		const depth = this.path.lastIndexOf("sheetData") + 1;
		if (this.control && depth > 0) {
			this.cell = void 0;
			this.inline = void 0;
			this.textTarget = void 0;
			this.path.length = depth;
			this.control.skipToEndOf(depth);
		}
	}
	skipCell(empty) {
		this.cell = void 0;
		if (!empty) this.cell = {
			row: -1,
			col: -1,
			ref: "",
			t: "n",
			s: 0,
			v: void 0,
			f: void 0,
			fType: void 0,
			fRef: void 0,
			fSi: void 0,
			inline: void 0
		};
	}
	finishCell() {
		const p = this.cell;
		this.cell = void 0;
		if (p.row < 0) return;
		const cell = this.convert(p);
		if (!cell) return;
		if (p.col >= this.ctx.limits.maxColumns) this.tooWide(p.col, p.ref);
		this.ctx.countCell();
		this.cellCount++;
		if (!this.keep) {
			this.pendingIndex = -1;
			this.extend(p.row, p.col);
			return;
		}
		let row = this.rows[p.row];
		if (!row) row = this.rows[p.row] = [];
		if (row[p.col] !== void 0) this.ctx.warn("DUPLICATE_CELL", `Cell ${p.ref} appears more than once; the last one was kept.`, {
			part: this.part,
			sheet: this.sheet.name,
			ref: p.ref
		});
		row[p.col] = cell;
		if (this.pendingIndex >= 0) {
			const d = this.deferred;
			d.cells.push(cell);
			d.indexes.push(this.pendingIndex);
			d.rows.push(row);
			d.cols.push(p.col);
			d.refs.push(p.ref);
			d.sheets.push(this.sheet.name);
			d.parts.push(this.part);
			if (this.pendingIndex > d.maxIndex) d.maxIndex = this.pendingIndex;
			this.pendingIndex = -1;
		}
		this.extend(p.row, p.col);
	}
	/** Widens the sheet's dimension to a kept cell. */
	extend(row, col) {
		if (row < this.minRow) this.minRow = row;
		if (row > this.maxRow) this.maxRow = row;
		if (col < this.minCol) this.minCol = col;
		if (col > this.maxCol) this.maxCol = col;
	}
	/** Without keepCells: whether a hyperlink on `ref` could fail maxColumns when the sheet is finished (attachHyperlink). */
	mayBeTooWide(ref) {
		const pos = parseRef(cleanRange(ref).split(":")[0]);
		return pos !== void 0 && pos[1] >= this.ctx.limits.maxColumns;
	}
	/**
	* A kept cell in a column past maxColumns (JSE-68). Counted on the cells the
	* sheet actually has, as each is kept, never on `<dimension>`.
	*/
	tooWide(col, ref) {
		const max = this.ctx.limits.maxColumns;
		throw new LimitError("LIMIT_EXCEEDED", `Sheet "${excerpt(this.sheet.name)}" has a cell in column ${colLetters(col + 1)} (${col + 1}); maxColumns is ${max}.`, { details: {
			limit: "maxColumns",
			value: col + 1,
			max,
			part: this.part,
			ref
		} });
	}
	convert(p) {
		const style = this.styles.style(p.s);
		let value;
		let type = "empty";
		let deferredIndex = -1;
		/** Set when the value came from a number or ISO-date `<v>`: the text for `cell.rawText`. */
		let raw;
		const v = p.v;
		switch (p.t) {
			case "s": {
				if (v === void 0) break;
				const idx = Number(v);
				if (this.deferred && Number.isInteger(idx) && idx >= 0) {
					value = "";
					type = "string";
					deferredIndex = idx;
					break;
				}
				const sst = this.sharedStrings;
				const count = this.sharedStringCount;
				const str = Number.isInteger(idx) && idx >= 0 ? count === void 0 ? sst[idx] : idx < count ? "" : void 0 : void 0;
				if (str === void 0) {
					if (p.col >= this.ctx.limits.maxColumns) this.tooWide(p.col, p.ref);
					this.ctx.warn("INVALID_SHARED_STRING", `Cell ${p.ref} refers to shared string ${excerpt(v)}, which does not exist; the cell was left empty.`, {
						part: this.part,
						sheet: this.sheet.name,
						ref: p.ref
					});
					break;
				}
				value = str;
				type = typeof str === "string" ? "string" : "richText";
				break;
			}
			case "inlineStr":
				if (p.inline !== void 0) {
					value = p.inline;
					type = typeof p.inline === "string" ? "string" : "richText";
				} else if (v !== void 0) {
					value = decodeXstring(v);
					type = "string";
				}
				break;
			case "str":
				if (v !== void 0) {
					value = decodeXstring(v);
					type = "string";
				}
				break;
			case "b":
				if (v !== void 0) {
					value = v.trim() === "1" || v.trim().toLowerCase() === "true";
					type = "boolean";
				}
				break;
			case "e":
				if (v !== void 0) {
					const code = v.trim();
					if (ERROR_CODES.has(code)) {
						value = { error: code };
						type = "error";
					} else {
						value = code;
						type = "string";
					}
				}
				break;
			case "d":
				if (v !== void 0) {
					if (v.trim() !== "") raw = v;
					const d = parseIsoDate(v.trim().replace(/(\.\d{3})\d+/, "$1"), this.opts.dateZone);
					if (d) {
						value = d;
						type = "date";
					} else {
						value = v;
						type = "string";
					}
				}
				break;
			default: {
				if (v === void 0 || v.trim() === "") break;
				raw = v;
				const n = Number(v);
				if (!Number.isFinite(n)) {
					value = v;
					type = "string";
					break;
				}
				value = n;
				type = "number";
				if (this.opts.dates === "date" && isDateFormat(this.styles.numFmt(p.s))) {
					const d = dateOf(n, this.opts.date1904, this.opts.dateZone);
					if (d) {
						value = d;
						type = "date";
					} else this.ctx.warn("INVALID_DATE_SERIAL", `Cell ${p.ref} has a date format but ${n} is not a valid date serial; it was returned as a number.`, {
						part: this.part,
						sheet: this.sheet.name,
						ref: p.ref
					});
				}
			}
		}
		const formula = this.formula(p);
		if (value === void 0 && formula === void 0 && !style) return void 0;
		const cell = { type };
		if (value !== void 0) cell.value = value;
		if (raw !== void 0 && this.opts.rawText) cell.rawText = raw;
		if (formula !== void 0) {
			cell.formula = formula.text;
			if (formula.arrayRef) cell.arrayRef = formula.arrayRef;
		}
		if (style) cell.style = style;
		if (deferredIndex >= 0) this.pendingIndex = deferredIndex;
		return cell;
	}
	/** Set by convert() for a deferred shared-string cell; consumed by finishCell(). */
	pendingIndex = -1;
	formula(p) {
		if (p.f === void 0 || !this.opts.formulas) return void 0;
		if (p.fType === "shared" && p.fSi !== void 0) {
			if (!this.keep) return this.leanFormula(p);
			if (p.f !== "") {
				this.shared.set(p.fSi, {
					formula: p.f,
					row: p.row,
					col: p.col,
					ref: p.ref,
					compiled: void 0
				});
				return { text: p.f };
			}
			const master = this.shared.get(p.fSi);
			const masterText = this.opts.sharedFormulaText === "master";
			if (master && !masterText && master.formula.length > 8192) {
				this.unresolved(p, `: its master formula in cell ${master.ref} has ${master.formula.length} characters, more than Excel's limit of ${MAX_SHARED_FORMULA_LENGTH}`);
				return;
			}
			const dRow = master ? p.row - master.row : 0;
			const dCol = master ? p.col - master.col : 0;
			const compiled = master && (dRow !== 0 || dCol !== 0) ? master.compiled ??= compileFormula(master.formula, masterText) : void 0;
			if (!master || compiled && !canShift(compiled, dRow, dCol)) {
				this.unresolved(p, "");
				return;
			}
			if (!compiled || masterText) return { text: master.formula };
			const max = this.ctx.limits.maxCellTextLength;
			const text = shiftCompiled(compiled, dRow, dCol, max);
			if (typeof text === "number") {
				this.unresolved(p, `: shifted, it would have ${text} characters, more than maxCellTextLength (${max})`);
				return;
			}
			return { text };
		}
		if (p.fType === "dataTable") return void 0;
		if (p.f === "") return void 0;
		if (p.fType === "array" && p.fRef) return {
			text: p.f,
			arrayRef: cleanRange(p.fRef)
		};
		return { text: p.f };
	}
	/**
	* keepCells false (JSE-71): a shared formula decided as formula() decides
	* it, in the same order, from a LeanMaster instead of the master's text.
	* Only whether the cell has a formula matters here, so a resolved one
	* returns an empty text.
	*/
	leanFormula(p) {
		const si = p.fSi;
		if (p.f !== "") {
			this.setLean(si, p);
			return { text: "" };
		}
		const m = this.lean.get(si);
		if (m && m.length > 8192) {
			this.unresolved(p, `: its master formula in cell ${colLetters(m.col + 1)}${m.row + 1} has ${m.length} characters, more than Excel's limit of ${MAX_SHARED_FORMULA_LENGTH}`);
			return;
		}
		if (!m) {
			this.unresolved(p, "");
			return;
		}
		const dRow = p.row - m.row;
		const dCol = p.col - m.col;
		if (dRow === 0 && dCol === 0) return { text: "" };
		if (m.text !== void 0) this.shape(m, p);
		if (!canShift(m, dRow, dCol)) {
			this.unresolved(p, "");
			return;
		}
		const max = this.ctx.limits.maxCellTextLength;
		if (m.parts ? shiftedLength(m.fixed, m.parts, dRow, dCol) <= max : m.fits) return { text: "" };
		this.unresolved(p, `: shifted, it would have more than maxCellTextLength (${max}) characters`);
	}
	/**
	* Keeps a master as a LeanMaster. Its text is kept only until a copy needs
	* it (as read compiles a master only then), and only while the text pending
	* on this sheet is at most PENDING_TEXT characters; past that, the oldest
	* pending masters are shaped and their text dropped. Shaping (formula.ts
	* formulaShape) keeps numbers only: the bounds, and whether copies fit
	* maxCellTextLength from the range of lengths a copy can have, or, when the
	* limit falls inside that range, records of the relative parts (partsOf).
	* Every live master (one per si: a redefinition replaces it, its pending
	* text and its records) and every record counts against maxItems (budget()).
	*/
	setLean(si, p) {
		const f = p.f;
		const old = this.lean.get(si);
		if (old) this.release(old);
		const m = new LeanMaster(p.row, p.col, f.length);
		this.lean.set(si, m);
		if (f.length <= 8192) {
			m.text = f.length > 12 ? UTF8.encode(f) : (" " + f).slice(1);
			this.pendingText += m.text.length;
			this.pending.push(m);
			this.pendingLive++;
			while (this.pendingText > PENDING_TEXT) {
				const next = this.pending[this.pendingHead++];
				if (next.text !== void 0) this.shape(next, p);
			}
			this.compactPending();
		}
		this.budget(p);
	}
	/** A master's numbers from its text, which is then dropped (setLean). */
	shape(m, p) {
		const bytes = m.text;
		m.text = void 0;
		this.pendingText -= bytes.length;
		this.pendingLive--;
		const f = typeof bytes === "string" ? bytes : UTF8_TEXT.decode(bytes);
		const limit = this.ctx.limits.maxCellTextLength;
		const shape = formulaShape(f, 7 * f.length > limit);
		if (shape.min <= limit && shape.max > limit) {
			m.parts = partsOf(shape.keys);
			this.leanRecords += m.parts.length / 3;
		}
		m.rowMin = shape.rowMin;
		m.rowMax = shape.rowMax;
		m.colMin = shape.colMin;
		m.colMax = shape.colMax;
		m.fixed = shape.fixed;
		m.fits = shape.max <= limit;
		if (m.parts) this.budget(p);
	}
	/** A replaced master: its pending text and its records no longer count. */
	release(m) {
		if (m.text !== void 0) {
			this.pendingText -= m.text.length;
			this.pendingLive--;
			m.text = void 0;
		}
		if (m.parts) this.leanRecords -= m.parts.length / 3;
		m.parts = void 0;
	}
	/**
	* Drops the masters that no longer wait (shaped, or replaced by a
	* redefinition) from `pending` once they outnumber the waiting ones, so a
	* replaced master is unreachable and nothing is kept per redefinition.
	* Amortised constant time per master.
	*/
	compactPending() {
		if (this.pending.length - this.pendingHead <= 2 * this.pendingLive + 64) return;
		const live = [];
		for (let i = this.pendingHead; i < this.pending.length; i++) if (this.pending[i].text !== void 0) live.push(this.pending[i]);
		this.pending = live;
		this.pendingHead = 0;
	}
	/**
	* inspect's own budget, the one documented exception to "the same error as
	* read" (docs/api.md §5.2.1): live masters and reference records, with the
	* items the read built besides cells, may not pass maxItems.
	*/
	budget(p) {
		const most = this.ctx.limits.maxItems;
		if (this.ctx.items + this.lean.size + this.leanRecords <= most) return;
		throw new LimitError("LIMIT_EXCEEDED", `Sheet "${excerpt(this.sheet.name)}": its shared formulas need more than maxItems (${most}) masters and reference records, with the items the read built besides cells, to be checked without their text.`, { details: {
			limit: "maxItems",
			value: most + 1,
			max: most,
			part: this.part,
			ref: p.ref,
			sharedFormulaMasters: this.lean.size,
			sharedFormulaReferences: this.leanRecords
		} });
	}
	unresolved(p, why) {
		this.ctx.warn("SHARED_FORMULA_UNRESOLVED", `The shared formula of cell ${p.ref} could not be resolved${why}; only its cached value was read.`, {
			part: this.part,
			sheet: this.sheet.name,
			ref: p.ref
		});
	}
	/** Set before parsing; the shared strings table. */
	sharedStrings = [];
	/** Set instead of `sharedStrings` when they were counted, not kept (inspect, JSE-71). */
	sharedStringCount;
	/** When set, shared-string cells are collected here and filled in later (ReadOptions.maxRows). */
	deferred;
	openView(a) {
		this.viewCount++;
		if (this.viewCount !== 1) return;
		const v = {};
		if (bool(a.get("rightToLeft"), false)) v.rightToLeft = true;
		if (a.get("showGridLines") !== void 0 && !bool(a.get("showGridLines"))) v.showGridLines = false;
		if (a.get("showRowColHeaders") !== void 0 && !bool(a.get("showRowColHeaders"))) v.showRowColHeaders = false;
		const zoom = int(a.get("zoomScale"));
		if (zoom !== void 0 && zoom !== 100 && zoom >= 10 && zoom <= 400) v.zoom = zoom;
		this.view = v;
	}
	openPane(a) {
		const state = a.get("state") ?? "split";
		this.activePane = a.get("activePane");
		if (state === "frozen" || state === "frozenSplit") {
			const freeze = {};
			const ys = int(a.get("ySplit"));
			const xs = int(a.get("xSplit"));
			if (ys !== void 0 && ys > 0) freeze.rows = ys;
			if (xs !== void 0 && xs > 0) freeze.cols = xs;
			if (Object.keys(freeze).length && this.view) this.view.freeze = freeze;
		} else this.ctx.warn("SPLIT_PANE_IGNORED", "The sheet has a split (not frozen) pane, which the model does not represent; it was ignored.", {
			part: this.part,
			sheet: this.sheet.name
		});
	}
	printSetup() {
		return this.print ??= {};
	}
	openPrintOptions(a) {
		const p = this.printSetup();
		if (bool(a.get("gridLines"), false)) p.gridLines = true;
		if (bool(a.get("headings"), false)) p.headings = true;
		const h = bool(a.get("horizontalCentered"), false);
		const v = bool(a.get("verticalCentered"), false);
		if (h || v) {
			p.center = {};
			if (h) p.center.horizontal = true;
			if (v) p.center.vertical = true;
		}
		if (!Object.keys(p).length) this.print = void 0;
	}
	openMargins(a) {
		const m = {};
		for (const k of [
			"left",
			"right",
			"top",
			"bottom",
			"header",
			"footer"
		]) {
			const n = num(a.get(k));
			if (n !== void 0) m[k] = n;
		}
		if (Object.keys(m).length) this.printSetup().margins = m;
	}
	openPageSetup(a) {
		const p = this.printSetup();
		const o = a.get("orientation");
		if (o === "portrait" || o === "landscape") p.orientation = o;
		const paper = int(a.get("paperSize"));
		if (paper !== void 0) p.paperSize = paper;
		const scale = int(a.get("scale"));
		if (scale !== void 0 && scale !== 100) p.scale = scale;
		const fw = int(a.get("fitToWidth"));
		const fh = int(a.get("fitToHeight"));
		this.fitTo = {
			width: fw ?? 1,
			height: fh ?? 1
		};
	}
	setHeaderFooter(key, text) {
		const p = this.printSetup();
		const kind = key.endsWith("Header") ? "header" : "footer";
		const which = key.startsWith("odd") ? "odd" : key.startsWith("even") ? "even" : "first";
		(p[kind] ??= {})[which] = text;
	}
	/** Applies hyperlinks, merges and layout once the part is parsed. */
	finish(rels) {
		const sheet = this.sheet;
		this.flushCols();
		const owner = this.colOwner;
		if (this.colCount) {
			this.ctx.charge(this.colCount);
			for (let c = this.colLo; c < this.colHi; c++) {
				this.colWork++;
				const p = owner[c];
				if (p) this.colProps[c] = { ...p };
			}
		}
		if (this.rowProps.length) sheet.rowProps = this.rowProps;
		if (this.colProps.length) sheet.colProps = this.colProps;
		if (this.merges.length) sheet.merges = this.merges;
		if (this.view) {
			const sel = this.selections.find((s) => s.pane === this.activePane) ?? this.selections[0];
			if (sel?.activeCell && sel.activeCell !== "A1") this.view.activeCell = sel.activeCell;
			if (sel?.sqref && sel.sqref !== "A1" && sel.sqref !== sel.activeCell) this.view.selection = sel.sqref.split(" ")[0];
			if (Object.keys(this.view).length) sheet.view = this.view;
		}
		if (this.fitToPage && this.fitTo) this.printSetup().fitTo = this.fitTo;
		if (this.print && Object.keys(this.print).length) sheet.print = this.print;
		if (this.hyperlinks.length) {
			const byId = /* @__PURE__ */ new Map();
			for (let i = 0; i < rels.length; i++) {
				if ((i & 4095) === 4095) this.ctx.checkAbort();
				const r = rels[i];
				if (!byId.has(r.id)) byId.set(r.id, r);
			}
			for (let i = 0; i < this.hyperlinks.length; i++) {
				if ((i & 4095) === 4095) this.ctx.checkAbort();
				this.attachHyperlink(this.hyperlinks[i], byId);
			}
		}
		if (this.maxRow >= 0) {
			const tl = `${colLetters(this.minCol + 1)}${this.minRow + 1}`;
			const br = `${colLetters(this.maxCol + 1)}${this.maxRow + 1}`;
			sheet.dimension = tl === br ? tl : `${tl}:${br}`;
		}
		return sheet;
	}
	attachHyperlink(h, rels) {
		const first = h.ref.split(":")[0];
		const pos = parseRef(first);
		if (!pos) return;
		if (h.ref.includes(":") && h.ref.split(":")[1] !== first) this.ctx.warn("HYPERLINK_RANGE_REDUCED", `The hyperlink on ${excerpt(h.ref)} was attached to its top-left cell ${excerpt(first)}.`, {
			part: this.part,
			sheet: this.sheet.name,
			ref: h.ref
		});
		let link;
		if (h.relId) {
			const rel = rels.get(h.relId);
			if (rel) {
				const target = h.location ? `${rel.target}#${h.location}` : rel.target;
				link = h.tooltip !== void 0 ? {
					target,
					tooltip: h.tooltip
				} : { target };
			}
		} else if (h.location !== void 0) link = h.tooltip !== void 0 ? {
			location: h.location,
			tooltip: h.tooltip
		} : { location: h.location };
		if (!link) return;
		const [r, c] = pos;
		if (r >= 1048576 || c >= 16384) return;
		if (c >= this.ctx.limits.maxColumns) this.tooWide(c, `${colLetters(c + 1)}${r + 1}`);
		if (!this.keep) return;
		let row = this.rows[r];
		if (!row) row = this.rows[r] = [];
		const cell = row[c] ?? (row[c] = { type: "empty" });
		cell.hyperlink = link;
	}
};
/**
* The package scan (JSE-72): walks the whole relationship graph from the
* package root and classifies every part the model does not represent, and
* lists the parts no relationship reaches. `read` uses it; it is kept in one
* function so that other entry points can reuse it. Internal.
*/
/**
* Relationship kinds (the type URI's last segment) of parts the model does not
* represent, with the words the UNSUPPORTED_PART message uses for them.
*/
var UNSUPPORTED_RELATIONSHIPS = /* @__PURE__ */ new Map([
	["drawing", "drawings (charts, images, shapes)"],
	["vmlDrawing", "legacy drawings (VML)"],
	["comments", "comments"],
	["threadedComment", "threaded comments"],
	["pivotTable", "pivot tables"],
	["pivotCacheDefinition", "pivot caches"],
	["table", "tables (ListObjects)"],
	["oleObject", "embedded OLE objects"],
	["ctrlProp", "form controls"],
	["image", "images"],
	["vbaProject", "VBA macros"],
	["externalLink", "external links"],
	["connections", "data connections"],
	["queryTable", "query tables"],
	["slicer", "slicers"],
	["slicerCache", "slicer caches"],
	["timeline", "timelines"],
	["chartsheet", "chart sheets"],
	["dialogsheet", "dialog sheets"],
	["macrosheet", "macro sheets"]
]);
/** Words for the kinds the scan adds (since 2.5). `unreferencedPart` has its own message. */
var SCANNED_KINDS = /* @__PURE__ */ new Map([
	["activeX", "ActiveX controls"],
	["embeddedPackage", "embedded packages (files such as documents embedded in the workbook)"],
	["customUI", "custom ribbon UI (customUI)"],
	["webExtension", "Office web add-ins"]
]);
/**
* Relationship kinds, lower case (relationship types compare
* case-insensitively), that name a kind other than their own last segment.
*/
var RELATIONSHIP_ALIASES = /* @__PURE__ */ new Map([
	["control", "activeX"],
	["activexcontrolbinary", "activeX"],
	["package", "embeddedPackage"],
	["xlmacrosheet", "macrosheet"],
	["xlintlmacrosheet", "macrosheet"],
	["webextensiontaskpanes", "webExtension"],
	["webextension", "webExtension"],
	["attachedtoolbars", "vbaProject"],
	["vbaprojectsignature", "vbaProject"],
	["vbaprojectsignatureagile", "vbaProject"],
	["vbaprojectsignaturev3", "vbaProject"],
	["wordvbadata", "vbaProject"]
]);
/** UNSUPPORTED_RELATIONSHIPS keyed by lower-case kind. */
var RELATIONSHIP_KINDS = new Map([...UNSUPPORTED_RELATIONSHIPS.keys()].map((k) => [k.toLowerCase(), k]));
/**
* Content types (lower case) of active or embedded content: a part with one
* of these is reported as its kind whatever relationship reaches it.
*/
var CONTENT_TYPES = /* @__PURE__ */ new Map([
	["application/vnd.ms-office.activex+xml", "activeX"],
	["application/vnd.ms-office.activex", "activeX"],
	["application/vnd.openxmlformats-officedocument.oleobject", "oleObject"],
	["application/vnd.ms-office.oleobject", "oleObject"],
	["application/vnd.ms-office.vbaproject", "vbaProject"],
	["application/vnd.ms-office.vbaprojectsignature", "vbaProject"],
	["application/vnd.ms-excel.attachedtoolbars", "vbaProject"],
	["application/vnd.ms-excel.macrosheet+xml", "macrosheet"],
	["application/vnd.ms-excel.intlmacrosheet+xml", "macrosheet"],
	["application/vnd.ms-office.webextension+xml", "webExtension"],
	["application/vnd.ms-office.webextensiontaskpanes+xml", "webExtension"],
	["application/vnd.openxmlformats-officedocument.wordprocessingml.document", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.presentationml.presentation", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.presentationml.slideshow", "embeddedPackage"],
	["application/vnd.ms-word.document.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-excel.sheet.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-excel.sheet.binary.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-powerpoint.presentation.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-powerpoint.slideshow.macroenabled.12", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.spreadsheetml.template", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.wordprocessingml.template", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.presentationml.template", "embeddedPackage"],
	["application/vnd.openxmlformats-officedocument.presentationml.slide", "embeddedPackage"],
	["application/vnd.ms-excel.template.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-excel.addin.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-word.template.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-powerpoint.template.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-powerpoint.slide.macroenabled.12", "embeddedPackage"],
	["application/vnd.ms-powerpoint.addin.macroenabled.12", "embeddedPackage"]
]);
/**
* Kinds `read` reports wherever the scan finds them: on any sheet (also one
* left out by `sheets`) and under any part (a drawing, a table, ...). These are
* active or embedded content and links out of the file. The other kinds
* (drawings, images, comments, tables, pivots, ...) are reported, as before
* 2.5, from the workbook's and the read sheets' own relationships only.
*/
var REPORTED_ANYWHERE = /* @__PURE__ */ new Set([
	"activeX",
	"embeddedPackage",
	"customUI",
	"oleObject",
	"vbaProject",
	"externalLink",
	"connections",
	"queryTable",
	"macrosheet",
	"webExtension"
]);
/**
* Hyperlink relationship types (lower case), transitional and strict: their
* external targets open only when a user follows the link, so they are not
* reported as `externalTarget` (JSE-85). Compared as whole URIs, not by last
* segment, so a made-up type ending in `/hyperlink` is reported.
*/
var HYPERLINK_TYPES = /* @__PURE__ */ new Set(["http://schemas.openxmlformats.org/officedocument/2006/relationships/hyperlink", "http://purl.oclc.org/ooxml/officedocument/relationships/hyperlink"]);
var HYPERLINK_TYPE_LENGTH = Math.max(...[...HYPERLINK_TYPES].map((t) => t.length));
/**
* The kind a relationship names, by its type alone: the last segment of the
* type URI, compared without regard to case, or an alias (RELATIONSHIP_ALIASES).
* customUI is matched on the whole type (`.../ui/extensibility`).
*/
function relationshipKindOf(rel) {
	const kind = rel.kind.toLowerCase();
	if (kind === "extensibility" && /\/ui\/extensibility$/i.test(rel.type)) return "customUI";
	return RELATIONSHIP_ALIASES.get(kind) ?? RELATIONSHIP_KINDS.get(kind);
}
/**
* What a relationship and its target's content type make of a part; undefined
* for parts the model reads or that need no report. A kind in REPORTED_ANYWHERE
* wins: an active content type behind a passive or unknown relationship (an
* `image` relationship to an OLE object) is reported by its content type.
*/
function partKindOf(rel, contentTypes) {
	const byRel = relationshipKindOf(rel);
	if (byRel !== void 0 && REPORTED_ANYWHERE.has(byRel)) return byRel;
	for (const t of contentTypes) {
		const byType = CONTENT_TYPES.get(t.toLowerCase().split(";")[0].trim());
		if (byType) return byType;
	}
	return byRel;
}
/**
* Walks the relationship graph of `pkg` from the package root, breadth first.
* Reads only relationships parts (each at most once per read, through the
* zip and XML limits of `pkg.ctx`, without marking them consumed) and the
* content types already loaded; never inflates the parts it classifies.
* A target OPC forbids is followed both as a decoder reads it and literally,
* so content behind it is found either way. Consults the signal per part and
* every 4,096 relationships or zip entries. A relationships part that is not
* well-formed XML is treated as unreferenced instead of failing the read;
* limit and DTD errors are thrown as anywhere else.
*/
async function scanPackageParts(pkg) {
	const ctx = pkg.ctx;
	const found = [];
	const foundKeys = /* @__PURE__ */ new Set();
	const forbidden = new Set(pkg.forbiddenNames);
	/** partKey of the parts accounted for (reached from the package root). */
	const reached = /* @__PURE__ */ new Set([partKey("[Content_Types].xml")]);
	/** partKey of the parts whose relationships are queued: a part reached as a target is queued even if it was accounted for otherwise (a relationships part, [Content_Types].xml). */
	const queued = /* @__PURE__ */ new Set([""]);
	/** Relationships parts parsed, by partKey. */
	const parsed = /* @__PURE__ */ new Set();
	const queue = [{
		source: "",
		counts: true
	}];
	const external = {
		count: 0,
		parts: [],
		types: []
	};
	const externalTypes = /* @__PURE__ */ new Set();
	const visit = (target, counts) => {
		const entry = pkg.part(target);
		if (!entry) return;
		const key = pkg.keyOf(entry);
		if (counts) reached.add(key);
		if (queued.has(key)) return;
		queued.add(key);
		queue.push({
			source: entry.name,
			counts
		});
	};
	const classify = (rel, source, relsPart) => {
		const targets = rel.external || rel.tooLong || rel.target === "" ? [] : rel.altTarget === void 0 ? [rel.target] : [rel.target, rel.altTarget];
		for (const target of targets.length ? targets : [void 0]) {
			const kind = partKindOf(rel, target === void 0 ? [] : pkg.contentTypes(target));
			if (!kind) continue;
			const part = target ?? (rel.external ? source || relsPart : relsPart);
			const key = `${kind}\u0000${partKey(part)}`;
			if (foundKeys.has(key)) continue;
			foundKeys.add(key);
			found.push({
				kind,
				part,
				source,
				external: rel.external
			});
		}
	};
	const drain = async () => {
		for (let q = 0; q < queue.length; q++) {
			const pause = ctx.step();
			if (pause) await pause;
			const { source, counts } = queue[q];
			const relsEntry = pkg.part(pkg.relsPartOf(source));
			if (!relsEntry) continue;
			const relsKey = pkg.keyOf(relsEntry);
			if (parsed.has(relsKey)) continue;
			parsed.add(relsKey);
			let rels;
			try {
				rels = await pkg.rels(source, { peek: true });
			} catch (err) {
				if (err instanceof FormatError && err.code === "XML_MALFORMED") continue;
				throw err;
			}
			if (counts) reached.add(relsKey);
			const malformed = pkg.malformedRels.get(relsEntry.name) ?? [];
			if (malformed.length) forbidden.add(relsEntry.name);
			const all = malformed.length ? [...rels, ...malformed] : rels;
			let externalHere = false;
			for (let i = 0; i < all.length; i++) {
				if ((i & 4095) === 4095) ctx.checkAbort();
				const rel = all[i];
				if (rel.forbidden) forbidden.add(relsEntry.name);
				classify(rel, source, relsEntry.name);
				if ((rel.external || rel.outside) && !isHyperlink(rel)) {
					external.count++;
					if (!externalHere) {
						externalHere = true;
						external.parts.push(relsEntry.name);
					}
					if (external.types.length < 16) {
						const t = rel.type.toLowerCase();
						if (!externalTypes.has(t)) {
							externalTypes.add(t);
							external.types.push(excerpt(rel.type));
						}
					}
				}
				if (rel.external || rel.tooLong) continue;
				visit(rel.target, counts);
				if (rel.altTarget !== void 0) visit(rel.altTarget, counts);
			}
		}
		queue.length = 0;
	};
	await drain();
	const entries = ctx.zip.entries;
	for (let i = 0; i < entries.length; i++) {
		if ((i & 4095) === 4095) ctx.checkAbort();
		const e = entries[i];
		if (e.name.endsWith("/") || parsed.has(pkg.keyOf(e))) continue;
		const owner = relsOwner(pkg.keyOf(e));
		if (owner === void 0) continue;
		queue.push({
			source: owner,
			counts: false
		});
		await drain();
	}
	const unreferenced = [];
	for (let i = 0; i < entries.length; i++) {
		if ((i & 4095) === 4095) ctx.checkAbort();
		const e = entries[i];
		if (e.name.endsWith("/")) continue;
		if (!reached.has(pkg.keyOf(e))) unreferenced.push(e.name);
	}
	return {
		found,
		unreferenced,
		forbidden: [...forbidden],
		external
	};
}
/** A hyperlink relationship (HYPERLINK_TYPES): never reported as `externalTarget`. */
function isHyperlink(rel) {
	return rel.type.length <= HYPERLINK_TYPE_LENGTH && HYPERLINK_TYPES.has(rel.type.toLowerCase());
}
/** Container signatures, checked in order. */
var CONTAINERS = [
	{
		kind: "cfb",
		magic: [
			208,
			207,
			17,
			224,
			161,
			177,
			26,
			225
		]
	},
	{
		kind: "zip",
		magic: [
			80,
			75,
			3,
			4
		]
	},
	{
		kind: "zip",
		magic: [
			80,
			75,
			5,
			6
		]
	}
];
/** OPC workbook formats by the content type of their workbook part. */
var WORKBOOK_FORMATS = [
	{
		format: "xlsx",
		contentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml",
		decoder: "spreadsheetml",
		label: "Excel workbook (.xlsx)"
	},
	{
		format: "xltx",
		contentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.template.main+xml",
		decoder: "spreadsheetml",
		label: "Excel template (.xltx)"
	},
	{
		format: "xlsm",
		contentType: "application/vnd.ms-excel.sheet.macroEnabled.main+xml",
		decoder: "spreadsheetml",
		macros: true,
		label: "macro-enabled workbook (.xlsm)"
	},
	{
		format: "xltm",
		contentType: "application/vnd.ms-excel.template.macroEnabled.main+xml",
		decoder: "spreadsheetml",
		macros: true,
		label: "macro-enabled template (.xltm)"
	},
	{
		format: "xlsb",
		contentType: "application/vnd.ms-excel.sheet.binary.macroEnabled.main",
		macros: true,
		label: "binary workbook (.xlsb)"
	}
];
/** Formats recognised by something other than a workbook content type. */
var OTHER_FORMATS = {
	ods: { label: "OpenDocument spreadsheet (.ods)" },
	cfb: { label: "legacy .xls file or a password-protected (encrypted) workbook" },
	unknown: { label: "file that is not a spreadsheet package" }
};
function sniffContainer(b) {
	for (const c of CONTAINERS) if (c.magic.every((x, i) => b[i] === x)) return c.kind;
	return "unknown";
}
/**
* The workbook format for a workbook part, from its content type; when the
* content type is missing or unknown, from the part's extension (.bin is
* binary, anything else is read as SpreadsheetML).
*/
function workbookFormat(contentType, partName) {
	const ct = (contentType ?? "").toLowerCase();
	const known = WORKBOOK_FORMATS.find((f) => f.contentType.toLowerCase() === ct);
	if (known) return known;
	if (partName.toLowerCase().endsWith(".bin")) return WORKBOOK_FORMATS.find((f) => f.format === "xlsb");
	return WORKBOOK_FORMATS[0];
}
var WorkbookParser = class {
	maxSheets;
	part;
	checkAbort;
	charge;
	maxText;
	sheets = [];
	definedNames = [];
	date1904 = false;
	activeTab;
	fullCalcOnLoad;
	/** The root element's namespace, to tell Strict from transitional. */
	rootNamespace;
	name;
	nameText = "";
	seenView = false;
	/**
	* @param maxSheets Sheet entries allowed (ReadLimits.maxSheets); one more throws LimitError while the part is parsed.
	* @param part The workbook part's name, for the error.
	* @param checkAbort Called every SHEET_ABORT_INTERVAL sheet entries, so a long sheet list cannot outrun the signal.
	*/
	constructor(maxSheets = Infinity, part = "", checkAbort, charge = () => {}, maxText = Infinity) {
		this.maxSheets = maxSheets;
		this.part = part;
		this.checkAbort = checkAbort;
		this.charge = charge;
		this.maxText = maxText;
	}
	nameBudget;
	open(name, a, empty) {
		switch (name) {
			case "workbook":
				this.rootNamespace = a.get("xmlns") ?? [...a.entries()].find(([k]) => k.startsWith("xmlns:"))?.[1];
				return;
			case "workbookPr":
				this.date1904 = bool(a.get("date1904"), false);
				return;
			case "workbookView":
				if (!this.seenView) {
					this.seenView = true;
					this.activeTab = int(a.get("activeTab"));
				}
				return;
			case "sheet": {
				const n = a.get("name");
				if (n === void 0) return;
				if (this.sheets.length >= this.maxSheets) throw new LimitError("LIMIT_EXCEEDED", `The workbook declares more than maxSheets (${this.maxSheets}) sheets.`, { details: {
					limit: "maxSheets",
					value: this.sheets.length + 1,
					max: this.maxSheets,
					part: this.part
				} });
				if (this.checkAbort && this.sheets.length % 256 === 0) this.checkAbort();
				const st = a.get("state");
				this.sheets.push({
					name: n,
					relId: a.getPrefixed("id"),
					state: st === "hidden" || st === "veryHidden" ? st : "visible"
				});
				return;
			}
			case "definedName": {
				const n = a.get("name");
				if (n === void 0) return;
				this.charge(1);
				const d = {
					name: n,
					ref: ""
				};
				const local = int(a.get("localSheetId"));
				if (local !== void 0) d.sheet = local;
				if (a.get("hidden") !== void 0) d.hidden = bool(a.get("hidden"));
				const comment = a.get("comment");
				if (comment !== void 0) d.comment = comment;
				this.nameText = "";
				if (empty) this.definedNames.push(d);
				else this.name = d;
				return;
			}
			case "calcPr":
				if (a.get("fullCalcOnLoad") !== void 0) this.fullCalcOnLoad = bool(a.get("fullCalcOnLoad"));
				return;
			default: return;
		}
	}
	close(name) {
		if (name === "definedName" && this.name) {
			this.nameBudget = void 0;
			this.name.ref = this.nameText;
			this.definedNames.push(this.name);
			this.name = void 0;
		}
	}
	text(s) {
		if (!this.name) return;
		(this.nameBudget ??= new TextBudget(this.maxText, `The formula of defined name "${excerpt(this.name.name)}"`)).add(s);
		this.nameText += s;
	}
};
var SCHEME_ORDER = [
	"dk1",
	"lt1",
	"dk2",
	"lt2",
	"accent1",
	"accent2",
	"accent3",
	"accent4",
	"accent5",
	"accent6",
	"hlink",
	"folHlink"
];
var ThemeParser = class {
	colors = /* @__PURE__ */ new Map();
	slot;
	fontGroup;
	major;
	minor;
	inScheme = false;
	open(name, a) {
		if (name === "clrScheme") this.inScheme = true;
		else if (this.inScheme && SCHEME_ORDER.includes(name)) this.slot = name;
		else if (this.slot && (name === "srgbClr" || name === "sysClr")) {
			const v = name === "srgbClr" ? a.get("val") : a.get("lastClr") ?? a.get("val");
			if (v && /^[0-9A-Fa-f]{6}$/.test(v) && !this.colors.has(this.slot)) this.colors.set(this.slot, `FF${v.toUpperCase()}`);
		} else if (name === "majorFont") this.fontGroup = "major";
		else if (name === "minorFont") this.fontGroup = "minor";
		else if (name === "latin" && this.fontGroup) {
			const tf = a.get("typeface");
			if (tf !== void 0) this[this.fontGroup] = tf;
		}
	}
	close(name) {
		if (name === "clrScheme") this.inScheme = false;
		else if (name === this.slot) this.slot = void 0;
		else if (name === "majorFont" || name === "minorFont") this.fontGroup = void 0;
	}
	text() {}
	result() {
		if (this.colors.size === 0 && this.major === void 0 && this.minor === void 0) return void 0;
		const t = { colors: SCHEME_ORDER.map((k) => this.colors.get(k) ?? "") };
		if (this.major !== void 0) t.majorFont = this.major;
		if (this.minor !== void 0) t.minorFont = this.minor;
		return t;
	}
};
var CORE_FIELDS = {
	title: "title",
	subject: "subject",
	creator: "creator",
	keywords: "keywords",
	description: "description",
	lastModifiedBy: "lastModifiedBy",
	category: "category",
	created: "created",
	modified: "modified",
	Company: "company",
	Manager: "manager",
	Application: "application"
};
/** docProps/core.xml and docProps/app.xml: simple elements with text. */
var PropsParser = class {
	props;
	maxText;
	field;
	value = "";
	depth = 0;
	/** @param maxText maxCellTextLength, for each property's value (JSE-58 review). */
	constructor(props, maxText = Infinity) {
		this.props = props;
		this.maxText = maxText;
	}
	budget;
	open(name, _a, empty) {
		if (empty) return;
		this.depth++;
		if (this.depth === 2 && Object.prototype.hasOwnProperty.call(CORE_FIELDS, name)) {
			this.field = CORE_FIELDS[name];
			this.value = "";
			this.budget = new TextBudget(this.maxText, `Document property ${name}`);
		}
	}
	close() {
		if (this.depth === 2 && this.field) {
			const f = this.field;
			const v = this.value;
			if (f === "created" || f === "modified") {
				const d = parseIsoDate(v.trim().replace(/(\.\d{3})\d+/, "$1"), "utc");
				if (d) this.props[f] = d;
			} else if (v !== "" && f !== "custom") this.props[f] = v;
			this.field = void 0;
		}
		this.depth--;
	}
	text(s) {
		if (!this.field) return;
		this.budget?.add(s);
		this.value += s;
	}
};
/** docProps/custom.xml. */
var CustomPropsParser = class {
	charge;
	maxText;
	items = [];
	/** @param charge Counts each property kept against the read's maxItems budget (JSE-52). */
	/** @param maxText maxCellTextLength, for each property's value (JSE-58 review). */
	constructor(charge = () => {}, maxText = Infinity) {
		this.charge = charge;
		this.maxText = maxText;
	}
	budget;
	name;
	kind;
	value = "";
	open(name, a) {
		if (name === "property") {
			this.name = a.get("name");
			this.kind = void 0;
		} else if (this.name !== void 0 && this.kind === void 0) {
			this.kind = name;
			this.value = "";
			this.budget = new TextBudget(this.maxText, `Custom document property "${excerpt(this.name)}"`);
		}
	}
	close(name) {
		if (name === "property") {
			this.name = void 0;
			return;
		}
		if (this.name === void 0 || name !== this.kind) return;
		const v = this.value;
		let out;
		switch (name) {
			case "lpwstr":
			case "lpstr":
			case "bstr":
				out = v;
				break;
			case "bool":
				out = v === "true" || v === "1";
				break;
			case "filetime":
			case "date":
				out = parseIsoDate(v.trim(), "utc");
				break;
			default: if (/^(i[1248]|ui[1248]|int|uint|r4|r8|decimal)$/.test(name)) {
				const n = Number(v);
				if (Number.isFinite(n)) out = n;
			}
		}
		if (out !== void 0) this.charge(1);
		if (out !== void 0) this.items.push({
			name: this.name,
			value: out
		});
		this.kind = "";
	}
	text(s) {
		if (!this.kind) return;
		this.budget?.add(s);
		this.value += s;
	}
};
function unsupported(format, message) {
	return new FormatError("UNSUPPORTED_FORMAT", message, { details: { format } });
}
function limitsOf(options) {
	const l = { ...DEFAULT_LIMITS };
	const given = options?.limits;
	if (given) for (const k of Object.keys(DEFAULT_LIMITS)) {
		const v = given[k];
		if (v === void 0) continue;
		if (typeof v !== "number" || !(v > 0)) throw new TypeError(`limits.${k} must be a positive number`);
		l[k] = v;
	}
	return l;
}
function throwIfAborted(signal) {
	if (signal?.aborted) {
		if (signal.reason !== void 0) throw signal.reason;
		const err = /* @__PURE__ */ new Error("The operation was aborted.");
		err.name = "AbortError";
		throw err;
	}
}
/** Opens the package and finds the workbook part, rejecting formats the reader has no decoder for. */
async function openPackage(bytes, limits, ctxOf) {
	const container = sniffContainer(bytes);
	if (container === "cfb") throw unsupported("cfb", `This is a ${OTHER_FORMATS.cfb.label}. Only .xlsx-family files can be read.`);
	if (container !== "zip") throw unsupported("unknown", "The input is not an .xlsx file (no zip signature).");
	const ctx = ctxOf(openZipChecked(bytes, limits));
	const pkg = new Package(ctx);
	const mimetype = pkg.part("mimetype");
	if (mimetype && (await ctx.text(mimetype)).trim().startsWith("application/vnd.oasis.opendocument.spreadsheet")) throw unsupported("ods", `This is an ${OTHER_FORMATS.ods.label}. Only .xlsx-family files can be read.`);
	await pkg.loadContentTypes();
	const office = (await pkg.rels("")).find((r) => r.kind === "officeDocument" && !r.external && pkg.part(r.target));
	if (!office) throw new FormatError("NOT_XLSX", "The zip has no workbook part (no officeDocument relationship).");
	const format = workbookFormat(pkg.contentType(office.target), office.target);
	if (!format.decoder) throw unsupported(format.format, `This is a ${format.label}, which this version cannot read.`);
	return {
		pkg,
		workbookPart: office.target,
		format
	};
}
function openZipChecked(bytes, limits) {
	return openZip(bytes, { limits: {
		maxInputBytes: limits.maxInputBytes,
		maxEntries: limits.maxEntries,
		maxEntryBytes: limits.maxEntryBytes,
		maxTotalBytes: limits.maxTotalBytes,
		maxRatio: limits.maxRatio
	} });
}
async function parseWorkbook(pkg, part) {
	const ctx = pkg.ctx;
	const wb = new WorkbookParser(ctx.limits.maxSheets, part, () => ctx.checkAbort(), (n) => ctx.charge(n), ctx.limits.maxCellTextLength);
	await ctx.parse(pkg.part(part), wb);
	return wb;
}
/** Detects the file format from the bytes. Never throws for unreadable input. */
async function detectFormatImpl(bytes) {
	const container = sniffContainer(bytes);
	if (container !== "zip") return container;
	try {
		const ctx = new ReadContext(openZipChecked(bytes, DEFAULT_LIMITS), DEFAULT_LIMITS, void 0, void 0, void 0);
		const pkg = new Package(ctx);
		const mimetype = pkg.part("mimetype");
		if (mimetype && (await ctx.text(mimetype)).trim().startsWith("application/vnd.oasis.opendocument.spreadsheet")) return "ods";
		if (!pkg.part("[Content_Types].xml")) return "zip";
		await pkg.loadContentTypes();
		const office = (await pkg.rels("")).find((r) => r.kind === "officeDocument" && !r.external && pkg.part(r.target));
		if (office) return workbookFormat(pkg.contentType(office.target), office.target).format;
		for (const t of pkg.overrideTypes) {
			const f = WORKBOOK_FORMATS.find((w) => w.contentType === t);
			if (f) return f.format;
		}
		return "zip";
	} catch {
		return "zip";
	}
}
/** Lists the worksheets (name, index, visibility) without parsing any sheet. */
async function readSheetNamesImpl(bytes, options) {
	const limits = limitsOf(options);
	throwIfAborted(options?.signal);
	const { pkg, workbookPart } = await openPackage(bytes, limits, (zip) => new ReadContext(zip, limits, options?.signal, void 0, void 0));
	const wb = await parseWorkbook(pkg, workbookPart);
	const rels = await pkg.rels(workbookPart);
	return (await worksheetsOf(pkg.ctx, wb.sheets, rels)).map((s, index) => ({
		name: s.entry.name,
		index,
		state: s.entry.state
	}));
}
/**
* The worksheets among the workbook's sheet entries, with their relationships,
* in book order. Relationships are looked up by id in a map built once (the
* first relationship of an id wins, as a linear search found it), so this is
* linear in sheets plus relationships (JSE-52). The signal is consulted per
* entry. `other` is called, in book order, for each entry whose relationship
* is not a worksheet (chart, dialog and macro sheets).
*/
async function worksheetsOf(ctx, sheets, rels, other) {
	const byId = /* @__PURE__ */ new Map();
	for (let i = 0; i < rels.length; i++) {
		if ((i & 4095) === 4095) ctx.checkAbort();
		const r = rels[i];
		if (!byId.has(r.id)) byId.set(r.id, r);
	}
	const out = [];
	for (let bookIndex = 0; bookIndex < sheets.length; bookIndex++) {
		const pause = ctx.step();
		if (pause) await pause;
		const entry = sheets[bookIndex];
		const rel = entry.relId ? byId.get(entry.relId) : void 0;
		if (rel && rel.kind !== "worksheet") {
			other?.(rel);
			continue;
		}
		out.push({
			entry,
			rel,
			bookIndex
		});
	}
	return out;
}
/**
* One UNSUPPORTED_PART warning per kind of part the model does not represent
* (`seen` holds the kinds already reported). Consults the signal every 4,096
* relationships (JSE-52).
*/
function warnUnsupportedParts(ctx, rels, part, seen) {
	for (let i = 0; i < rels.length; i++) {
		if ((i & 4095) === 4095) ctx.checkAbort();
		const r = rels[i];
		const kind = relationshipKindOf(r);
		const what = kind === void 0 ? void 0 : UNSUPPORTED_RELATIONSHIPS.get(kind);
		if (kind && what && !seen.has(kind)) {
			seen.add(kind);
			ctx.warn("UNSUPPORTED_PART", `The workbook contains ${what}, which are not read.`, {
				part: r.external ? part : r.target,
				partKind: kind
			});
		}
	}
}
/**
* After the sheets (JSE-72): the kinds in REPORTED_ANYWHERE that the
* workbook's and the read sheets' relationships did not already report,
* wherever the package scan found them, then one `externalTarget` warning
* for all non-hyperlink relationships that point, or may point, outside the
* package, whatever their kind (JSE-85), one `invalidPartName` warning
* for all names OPC forbids and one `unreferencedPart` warning for all parts
* no relationship reaches, each listing every name in `parts`.
*/
async function warnScannedParts(pkg, seen) {
	const ctx = pkg.ctx;
	const scan = await scanPackageParts(pkg);
	for (const f of scan.found) {
		if (!REPORTED_ANYWHERE.has(f.kind) || seen.has(f.kind)) continue;
		seen.add(f.kind);
		const what = SCANNED_KINDS.get(f.kind) ?? UNSUPPORTED_RELATIONSHIPS.get(f.kind);
		ctx.warn("UNSUPPORTED_PART", `The workbook contains ${what}, which are not read.`, {
			part: f.part,
			partKind: f.kind
		});
	}
	const ext = scan.external;
	if (ext.count > 0) {
		const first = ext.parts[0];
		const message = ext.count === 1 ? `The package has 1 relationship to a target outside the file (in "${excerpt(first)}"); it is not read or fetched, but Excel may fetch it when the file is opened.` : `The package has ${ext.count} relationships to targets outside the file (in ${ext.parts.length} relationships part${ext.parts.length === 1 ? "" : "s"}; first in "${excerpt(first)}"); they are not read or fetched, but Excel may fetch them when the file is opened.`;
		ctx.warn("UNSUPPORTED_PART", message, {
			part: first,
			partKind: "externalTarget",
			parts: ext.parts,
			relationshipTypes: ext.types
		});
	}
	const bad = scan.forbidden;
	if (bad.length > 0) {
		const first = bad[0];
		const message = bad.length === 1 ? `The package uses a part name or relationship target that OPC forbids (in "${excerpt(first)}"); it is not read.` : `The package uses ${bad.length} part names or relationship targets that OPC forbids (first in "${excerpt(first)}"); they are not read.`;
		ctx.warn("UNSUPPORTED_PART", message, {
			part: first,
			partKind: "invalidPartName",
			parts: bad
		});
	}
	const n = scan.unreferenced.length;
	if (n > 0) {
		const first = scan.unreferenced[0];
		const message = n === 1 ? `The package contains 1 part that no relationship refers to ("${excerpt(first)}"), which is not read.` : `The package contains ${n} parts that no relationship refers to (first: "${excerpt(first)}"), which are not read.`;
		ctx.warn("UNSUPPORTED_PART", message, {
			part: first,
			partKind: "unreferencedPart",
			parts: scan.unreferenced
		});
	}
}
/** Reads an .xlsx-family file into the model. */
async function readImpl(input, options, internal) {
	const o = options ?? {};
	const limits = limitsOf(o);
	checkEnum("dates", o.dates, ["date", "serial"]);
	checkEnum("dateZone", o.dateZone, ["local", "utc"]);
	checkEnum("richText", o.richText, ["runs", "plain"]);
	if (o.rawText !== void 0 && typeof o.rawText !== "boolean") throw new TypeError(`rawText must be a boolean, got ${typeof o.rawText}`);
	if (o.maxRows !== void 0 && (!Number.isInteger(o.maxRows) || o.maxRows < 0)) throw new TypeError(`maxRows must be a non-negative integer, got ${String(o.maxRows)}`);
	throwIfAborted(o.signal);
	const bytes = await toBytes(input, "read");
	throwIfAborted(o.signal);
	let ctx;
	const { pkg, workbookPart, format } = await openPackage(bytes, limits, (zip) => {
		ctx = new ReadContext(zip, limits, o.signal, o.onWarning, o.onProgress);
		if (internal?.inspect) {
			ctx.sniff = internal.inspect.sniff;
			ctx.relsParsed = internal.inspect.relsParsed;
		}
		return ctx;
	});
	ctx.progress({
		phase: "unzip",
		ratio: .02
	});
	const inspect = internal?.inspect;
	if (inspect) {
		inspect.ctx = ctx;
		inspect.pkg = pkg;
		inspect.format = format;
		ctx.tap = (w) => {
			if (w.code === "UNSUPPORTED_PART") inspect.unsupported.push(w);
			else if (w.code === "BROKEN_OPTIONAL_PART" && w.part !== void 0) inspect.broken.add(w.part);
		};
	}
	const wbp = await parseWorkbook(pkg, workbookPart);
	const wbRels = await pkg.rels(workbookPart);
	const seen = /* @__PURE__ */ new Set();
	const warnUnsupported = (rels, part) => warnUnsupportedParts(ctx, rels, part, seen);
	if (format.macros) {
		seen.add("vbaProject");
		ctx.warn("UNSUPPORTED_PART", `The workbook is a ${format.label}; its VBA macros are not read or run.`, {
			part: workbookPart,
			partKind: "vbaProject"
		});
	}
	warnUnsupported(wbRels, workbookPart);
	const relOf = (kind) => wbRels.find((r) => r.kind === kind && !r.external);
	let styles = EMPTY_STYLES;
	const stylesRel = relOf("styles");
	if (stylesRel) {
		const entry = pkg.part(stylesRel.target);
		if (!entry) ctx.warn("MISSING_PART", `The styles part ${excerpt(stylesRel.target)} is missing; default styles were used.`, {
			part: stylesRel.target,
			partKind: "styles"
		});
		else {
			const sp = new StylesParser(o.styles !== false, (n) => ctx.charge(n));
			await ctx.parse(entry, sp);
			styles = sp.result();
		}
	}
	ctx.progress({
		phase: "styles",
		ratio: .05
	});
	let theme;
	const themeRel = relOf("theme");
	if (themeRel && o.styles !== false) {
		const entry = pkg.part(themeRel.target);
		if (!entry) ctx.warn("MISSING_PART", `The theme part ${excerpt(themeRel.target)} is missing; the default theme applies.`, {
			part: themeRel.target,
			partKind: "theme"
		});
		else {
			const tp = new ThemeParser();
			if (await optional(ctx, entry.name, "theme", () => ctx.parse(entry, tp))) theme = tp.result();
		}
	}
	let sst = [];
	const deferred = o.maxRows !== void 0 ? new DeferredStrings() : void 0;
	let sstEntry;
	const sstRel = relOf("sharedStrings");
	if (sstRel) {
		const entry = pkg.part(sstRel.target);
		if (!entry) ctx.warn("MISSING_PART", `The shared strings part ${excerpt(sstRel.target)} is missing; cells that use it are empty.`, {
			part: sstRel.target,
			partKind: "sharedStrings"
		});
		else if (deferred) sstEntry = entry;
		else {
			const sp = new SharedStringsParser(o.richText ?? "runs", limits.maxSharedStrings, Infinity, (n) => ctx.charge(n), limits.maxCellTextLength, !inspect);
			await ctx.parse(entry, sp);
			sst = sp.strings;
			if (inspect) inspect.sharedStrings = sp.count;
		}
	}
	const properties = await readProperties(pkg, ctx);
	const listed = await worksheetsOf(ctx, wbp.sheets, wbRels, (rel) => warnUnsupported([rel], workbookPart));
	const wanted = selector(o.sheets);
	let totalBytes = 0;
	for (let i = 0; i < listed.length; i++) {
		const s = listed[i];
		if (s.rel && wanted(s.entry.name, i)) totalBytes += pkg.part(s.rel.target)?.size ?? 0;
	}
	totalBytes ||= 1;
	let doneBytes = 0;
	const sheets = [];
	const done = (parser, part, sheet) => {
		sheets.push(sheet);
		inspect?.sheets.push({
			part: part?.name,
			cells: parser.cellCount
		});
	};
	for (let i = 0; i < listed.length; i++) {
		const pause = ctx.step();
		if (pause) await pause;
		const { entry, rel } = listed[i];
		const parser = new SheetParser(entry.name, entry.state, ctx, styles, {
			formulas: o.formulas !== false,
			sharedFormulaText: internal?.sharedFormulaText ?? "shifted",
			dates: o.dates ?? "date",
			dateZone: o.dateZone ?? "local",
			richText: o.richText ?? "runs",
			rawText: o.rawText === true,
			date1904: wbp.date1904,
			maxRows: o.maxRows ?? 1048576,
			keepCells: !inspect
		}, rel?.target ?? workbookPart);
		parser.sharedStrings = sst;
		if (inspect) parser.sharedStringCount = inspect.sharedStrings;
		parser.deferred = deferred;
		const part = rel ? pkg.part(rel.target) : void 0;
		if (!part) {
			ctx.warn("MISSING_PART", `The part for sheet "${excerpt(entry.name)}" is missing; the sheet is empty.`, {
				sheet: entry.name,
				partKind: "worksheet"
			});
			done(parser, part, parser.finish([]));
			continue;
		}
		if (!wanted(entry.name, i)) {
			done(parser, part, parser.finish([]));
			continue;
		}
		const sheetRels = await pkg.rels(part.name);
		warnUnsupported(sheetRels, part.name);
		const base = doneBytes;
		ctx.progress({
			phase: "parse",
			sheet: entry.name,
			ratio: .1 + .9 * (base / totalBytes)
		});
		let read = 0;
		await ctx.parse(part, parser, (n) => {
			read += n;
			ctx.progress({
				phase: "parse",
				sheet: entry.name,
				ratio: .1 + .9 * (Math.min(base + read, totalBytes) / totalBytes)
			});
		});
		doneBytes += part.size;
		done(parser, part, parser.finish(sheetRels));
	}
	await warnScannedParts(pkg, seen);
	if (sstEntry && deferred && deferred.cells.length === 0) ctx.consumed.add(sstEntry.name);
	if (deferred && deferred.cells.length > 0) {
		if (sstEntry) {
			const sp = new SharedStringsParser(o.richText ?? "runs", limits.maxSharedStrings, deferred.maxIndex + 1, (n) => ctx.charge(n), limits.maxCellTextLength);
			await ctx.parse(sstEntry, sp);
			sst = sp.strings;
		}
		deferred.resolve(sst, (ref, sheet, part, index) => ctx.warn("INVALID_SHARED_STRING", `Cell ${ref} refers to shared string ${index}, which does not exist; the cell was left empty.`, {
			part,
			sheet,
			ref
		}), () => ctx.checkAbort());
	}
	const bookToSheet = /* @__PURE__ */ new Map();
	listed.forEach((s, i) => bookToSheet.set(s.bookIndex, i));
	const definedNames = [];
	for (const d of wbp.definedNames) {
		const pause = ctx.step();
		if (pause) await pause;
		const local = d.sheet === void 0 ? void 0 : bookToSheet.get(d.sheet);
		if (d.sheet !== void 0 && local === void 0) continue;
		const sheet = local === void 0 ? void 0 : sheets[local];
		if (d.name === "_xlnm._FilterDatabase") continue;
		if (sheet && d.name === "_xlnm.Print_Area") {
			(sheet.print ??= {}).printArea = refsOnly(d.ref);
			continue;
		}
		if (sheet && d.name === "_xlnm.Print_Titles") {
			const titles = {};
			for (const part of refsOnly(d.ref).split(",")) if (/^\d+:\d+$/.test(part)) titles.rows = part;
			else if (/^[A-Za-z]+:[A-Za-z]+$/.test(part)) titles.cols = part;
			if (Object.keys(titles).length) (sheet.print ??= {}).printTitles = titles;
			continue;
		}
		const out = { ...d };
		if (local === void 0) delete out.sheet;
		else out.sheet = local;
		definedNames.push(out);
	}
	const workbook = { sheets };
	if (wbp.activeTab !== void 0) {
		const active = bookToSheet.get(wbp.activeTab);
		if (active !== void 0 && active !== 0) workbook.activeSheet = active;
	}
	if (wbp.date1904) workbook.date1904 = true;
	if (properties) workbook.properties = properties;
	if (definedNames.length) workbook.definedNames = definedNames;
	if (theme) workbook.theme = theme;
	if (styles.indexedColors) workbook.indexedColors = styles.indexedColors;
	if (wbp.fullCalcOnLoad !== void 0) workbook.calc = { fullCalcOnLoad: wbp.fullCalcOnLoad };
	const result = {
		workbook,
		warnings: ctx.warnings
	};
	if (internal?.retainParts) {
		const parts = /* @__PURE__ */ new Map();
		for (const name of pkg.partNames) {
			if (ctx.consumed.has(name)) continue;
			parts.set(name, await ctx.zip.read(name, o.signal));
		}
		result.parts = parts;
	}
	ctx.progress({
		phase: "parse",
		ratio: 1
	});
	return result;
}
function checkEnum(name, v, allowed) {
	if (v !== void 0 && !allowed.includes(v)) throw new TypeError(`${name} must be one of ${allowed.map((a) => `'${a}'`).join(", ")}`);
}
function selector(sheets) {
	if (!sheets) return () => true;
	if (!Array.isArray(sheets)) throw new TypeError("sheets must be an array of names or indices");
	const byName = /* @__PURE__ */ new Set();
	const byIndex = /* @__PURE__ */ new Set();
	for (const s of sheets) if (typeof s === "number") byIndex.add(s);
	else if (typeof s === "string") byName.add(s.toLowerCase());
	else throw new TypeError("sheets must contain names or indices");
	return (name, index) => byIndex.has(index) || byName.has(name.toLowerCase());
}
/** "'My Sheet'!$A$1:$F$40" -> "A1:F40"; several areas keep their commas. */
function refsOnly(ref) {
	return ref.split(",").map((p) => {
		const bang = p.lastIndexOf("!");
		return (bang === -1 ? p : p.slice(bang + 1)).replace(/\$/g, "").trim();
	}).join(",");
}
/** Parses an optional part; on a format problem, warns BROKEN_OPTIONAL_PART and returns false. */
async function optional(ctx, part, partKind, fn) {
	try {
		await fn();
		return true;
	} catch (err) {
		if (err instanceof FormatError && err.code === "XML_MALFORMED") {
			ctx.warn("BROKEN_OPTIONAL_PART", `${excerpt(part)} is not well-formed XML and was skipped.`, {
				part,
				partKind
			});
			return false;
		}
		throw err;
	}
}
async function readProperties(pkg, ctx) {
	const rels = await pkg.rels("");
	const props = {};
	for (const [kind, partKind] of [
		["core-properties", "coreProperties"],
		["metadata/core-properties", "coreProperties"],
		["extended-properties", "extendedProperties"]
	]) {
		const rel = rels.find((r) => (r.kind === kind || r.type.endsWith(`/${kind}`)) && !r.external);
		const entry = rel ? pkg.part(rel.target) : void 0;
		if (!entry) continue;
		const handler = new PropsParser(props, ctx.limits.maxCellTextLength);
		await optional(ctx, entry.name, partKind, () => ctx.parse(entry, handler));
	}
	const customRel = rels.find((r) => r.kind === "custom-properties" && !r.external);
	const custom = customRel ? pkg.part(customRel.target) : void 0;
	if (custom) {
		const cp = new CustomPropsParser((n) => ctx.charge(n), ctx.limits.maxCellTextLength);
		if (await optional(ctx, custom.name, "customProperties", () => ctx.parse(custom, cp)) && cp.items.length) props.custom = cp.items;
	}
	return Object.keys(props).length ? props : void 0;
}
/**
* inspect (docs/api.md §5.2.1, JSE-71): checks a workbook part by part with
* read's zip and XML safety, without building cells. Internal.
*
* The workbook is read by readImpl itself, with every check read makes, in
* the same order, but with no cells and no shared strings kept (the sheet
* and shared-strings parsers count instead). So inspect refuses what read
* refuses, with the same error, and reports the part kinds read reports;
* whatever readImpl learns to check or report, inspect does too. Only once
* that read has succeeded come the checks read does not make:
* - every XML part (by content type, by name, or as the target of a
*   relationship of a kind that is not binary, from the relationships read's
*   package scan parsed), including the parts read parses, must be in UTF-8
*   or UTF-16, as OPC requires;
* - every zip entry the read did not parse, or parsed only up to an error it
*   forgave (a broken optional part), is inflated (zip limits, CRC) and its
*   bytes searched for `<!DOCTYPE`, whatever its name or content type.
*/
/**
* `<!DOCTYPE` in the bytes of a part, read one byte per character: ASCII and
* UTF-8 text, UTF-16 (one NUL between the characters) and UTF-32 (three), in
* either byte order; and UTF-7, where `<` and `!` are base64 runs. In any
* case, as the tokenizer refuses it.
*/
var DOCTYPE = /<(\u0000{0,3})!\1d\1o\1c\1t\1y\1p\1e|\+ADw(?:-!|AIQ-|-\+ACE-)doctype/i;
/** A processing instruction whose target is `xml` in any case, in the same byte forms as DOCTYPE. */
var XML_PI = /<(\u0000{0,3})\?\1x\1m\1l\1[ \t\r\n?]/gi;
/** Reads bytes as characters one to one (windows-1252: ASCII and NUL map to themselves). */
var BYTES = new TextDecoder("latin1");
/** Relationship kinds (lower case) whose target is not XML. Every other internal target is treated as an XML part. */
var BINARY_KINDS = /* @__PURE__ */ new Set([
	"image",
	"oleobject",
	"package",
	"vbaproject",
	"vbaprojectsignature",
	"vbaprojectsignatureagile",
	"vbaprojectsignaturev3",
	"attachedtoolbars",
	"printersettings",
	"activexcontrolbinary",
	"thumbnail",
	"font",
	"media",
	"audio",
	"video",
	"hyperlink",
	"attachedtemplate",
	"externallinkpath",
	"xlbinaryindex"
]);
/** Parts whose content type or name says XML. */
function isXmlByName(pkg, name) {
	const type = (pkg.contentType(name) ?? "").toLowerCase();
	return /[+/]xml\s*(;|$)/.test(type) || type.endsWith("vmldrawing") || /\.(xml|rels|vml|svg)$/i.test(name);
}
/**
* The encoding a part's first four bytes show when OPC does not allow it
* (ECMA-376 Part 2: UTF-8 or UTF-16), else undefined: a UTF-32 or UCS-4 byte
* order mark or `<`, the EBCDIC bytes of `<?xml`, the UTF-7 signature
* (`+/v`) or a UTF-7 `<` (`+ADw`).
*/
function signatureEncoding(b) {
	const [b0, b1, b2, b3] = [
		b[0],
		b[1],
		b[2],
		b[3]
	];
	if (b0 === 0 && b1 === 0 && b2 === 254 && b3 === 255) return "UTF-32BE";
	if (b0 === 255 && b1 === 254 && b2 === 0 && b3 === 0) return "UTF-32LE";
	if (b0 === 0 && b1 === 0 && b2 === 0 && b3 === 60) return "UTF-32BE";
	if (b0 === 60 && b1 === 0 && b2 === 0 && b3 === 0) return "UTF-32LE";
	if (b0 === 0 && b1 === 0 && b2 === 60 && b3 === 0 || b0 === 0 && b1 === 60 && b2 === 0 && b3 === 0) return "UCS-4";
	if (b0 === 76 && b1 === 111 && b2 === 167 && b3 === 148) return "EBCDIC";
	if (b0 === 43 && b1 === 47 && b2 === 118) return "UTF-7";
	if (b0 === 43 && b1 === 65 && b2 === 68 && (b3 === 119 || b3 === 120)) return "UTF-7";
}
/**
* The XMLDecl production (XML 1.0 §2.8), strictly: `<?xml`, then version,
* encoding and standalone in that order, each once, quoted, only the first
* required, with spaces as XML counts them.
*/
var XML_DECLARATION = /^<\?xml[ \t\r\n]+version[ \t\r\n]*=[ \t\r\n]*(?:"1\.[0-9]+"|'1\.[0-9]+')(?:[ \t\r\n]+encoding[ \t\r\n]*=[ \t\r\n]*(?:"([A-Za-z][A-Za-z0-9._-]*)"|'([A-Za-z][A-Za-z0-9._-]*)'))?(?:[ \t\r\n]+standalone[ \t\r\n]*=[ \t\r\n]*(?:"(?:yes|no)"|'(?:yes|no)'))?[ \t\r\n]*\?>$/;
/** A whole declaration at the start of a part: undefined when it is well-formed and names UTF-8, UTF-16 or nothing. */
function checkDeclaration(part, declaration) {
	const m = XML_DECLARATION.exec(declaration);
	if (!m) return new FormatError("XML_MALFORMED", `${excerpt(part)}: the XML declaration is not well-formed (XML 1.0 XMLDecl).`, { details: {
		part,
		declaration: printable(declaration)
	} });
	const name = m[1] ?? m[2];
	return name === void 0 || /^utf-?(8|16(le|be)?)$/i.test(name) ? void 0 : encodingError(part, printable(name));
}
function misplacedDeclaration(part) {
	return new FormatError("XML_MALFORMED", `${excerpt(part)}: an XML declaration (<?xml …?>) appears other than at the very start of the part.`, { details: { part } });
}
/** File text for `details`: printable ASCII only, at most 40 characters. */
function printable(s) {
	const clean = s.replace(/[^\x20-\x7e]/g, "?");
	return clean.length > 40 ? `${clean.slice(0, 37)}...` : clean;
}
function encodingError(part, encoding) {
	return new FormatError("XML_MALFORMED", `${excerpt(part)}: the part is encoded in ${encoding}; XML parts must be UTF-8 or UTF-16.`, { details: {
		part,
		encoding
	} });
}
function doctype() {
	return new FormatError("XML_DTD_FORBIDDEN", "XML parts must not contain a document type declaration (<!DOCTYPE).");
}
async function inspectImpl(bytes, options) {
	let deferred;
	const maxToken = options?.limits?.maxXmlTokenLength ?? DEFAULT_LIMITS.maxXmlTokenLength;
	const xmlTargets = /* @__PURE__ */ new Set();
	const relsDone = /* @__PURE__ */ new Set();
	const sink = {
		unsupported: [],
		broken: /* @__PURE__ */ new Set(),
		sharedStrings: 0,
		sheets: [],
		sniff: (part) => new PartCheck(part, maxToken, (err) => deferred ??= err),
		relsParsed: (part, rels) => {
			relsDone.add(part);
			for (const r of rels) {
				if (r.external || r.tooLong || r.target === "" || BINARY_KINDS.has(r.kind.toLowerCase())) continue;
				xmlTargets.add(partKey(r.target));
				if (r.altTarget !== void 0) xmlTargets.add(partKey(r.altTarget));
			}
		}
	};
	const { workbook } = await readImpl(bytes, {
		limits: options?.limits,
		signal: options?.signal
	}, { inspect: sink });
	const ctx = sink.ctx;
	const pkg = sink.pkg;
	if (deferred !== void 0) throw deferred;
	for (const entry of ctx.zip.entries) {
		if ((ctx.consumed.has(entry.name) || relsDone.has(entry.name)) && !sink.broken.has(entry.name)) continue;
		const pause = ctx.step();
		if (pause) await pause;
		await scanPart(ctx, entry, isXmlByName(pkg, entry.name) || xmlTargets.has(pkg.keyOf(entry)));
	}
	const kinds = /* @__PURE__ */ new Set();
	for (const w of sink.unsupported) if (w.partKind !== void 0) kinds.add(w.partKind);
	const sheets = workbook.sheets.map((s, index) => {
		const out = {
			name: s.name,
			index,
			state: s.state ?? "visible",
			cells: sink.sheets[index].cells
		};
		const part = sink.sheets[index].part;
		if (part !== void 0) out.part = part;
		if (s.dimension !== void 0) out.dimension = s.dimension;
		return out;
	});
	return {
		format: sink.format.format,
		sheets,
		partKinds: [...kinds],
		warnings: sink.unsupported,
		parts: pkg.partNames.length,
		inflatedBytes: ctx.zip.totalBytesRead,
		cells: ctx.cells,
		sharedStrings: sink.sharedStrings
	};
}
/**
* Inflates one entry to its end, so the zip limits and its CRC are checked;
* searches its bytes for `<!DOCTYPE`; and, for an XML part, checks the
* encoding of its first bytes. The bytes are searched in PARSE_SLICE pieces
* with the signal consulted and the event loop given a turn between them, as
* ctx.parse does, so a large stored entry is not one long step.
*/
async function scanPart(ctx, entry, xml) {
	let tail = "";
	let offset = 0;
	let lastPi = -1;
	let failure;
	const check = xml ? new PartCheck(entry.name, ctx.limits.maxXmlTokenLength, (err) => failure ??= err) : void 0;
	try {
		for await (const chunk of ctx.zip.stream(entry, ctx.signal)) {
			check?.feed(chunk);
			if (failure !== void 0) throw failure;
			for (let at = 0; at < chunk.length;) {
				const piece = chunk.subarray(at, at + PARSE_SLICE);
				const s = tail + BYTES.decode(piece);
				if (DOCTYPE.test(s)) throw doctype();
				if (check) {
					const base = offset + at - tail.length;
					XML_PI.lastIndex = 0;
					for (let m = XML_PI.exec(s); m; m = XML_PI.exec(s)) if (base + m.index > lastPi) {
						lastPi = base + m.index;
						check.pi();
					}
				}
				at += piece.length;
				tail = s.slice(-32);
				if (at < chunk.length) {
					const pause = ctx.step();
					if (pause) await pause;
				}
			}
			offset += chunk.length;
			const pause = ctx.step();
			if (pause) await pause;
		}
		check?.end();
		if (failure !== void 0) throw failure;
	} catch (err) {
		throw withPart(err, entry.name);
	}
}
/**
* The checks of one XML part, parsed by read (through ctx.sniff) or not
* (scanPart): its first bytes and its declaration (DeclarationReader), and
* that no `<?xml` processing instruction stands anywhere but at the very start.
* What it finds is reported once, through `fail`.
*/
var PartCheck = class {
	part;
	fail;
	reader;
	instructions = 0;
	failed = false;
	constructor(part, maxToken, fail) {
		this.part = part;
		this.fail = fail;
		this.reader = new DeclarationReader(part, maxToken);
	}
	feed(chunk) {
		if (!this.failed) this.report(() => this.reader.feed(chunk));
	}
	pi() {
		this.instructions++;
	}
	end() {
		if (!this.failed) this.report(() => this.reader.end());
		if (!this.failed && this.instructions > (this.reader.hasDeclaration ? 1 : 0)) this.report(() => misplacedDeclaration(this.part));
	}
	report(step) {
		let err;
		try {
			err = step();
		} catch (thrown) {
			err = withPart(thrown, this.part);
		}
		if (err !== void 0) {
			this.failed = true;
			this.fail(err);
		}
	}
};
/**
* Reads the start of an XML part, however it is chunked: its first four bytes
* (signatureEncoding), then, decoded as UTF-8 or UTF-16 by its byte order mark
* or, without one, by `<?` in UTF-16, its XML declaration up to `?>`, bounded
* like any token by maxXmlTokenLength, which must stand at the very start
* (checkDeclaration). Linear: each chunk is decoded and searched once.
*/
var DeclarationReader = class {
	part;
	maxToken;
	hasDeclaration = false;
	pending = [];
	pendingLength = 0;
	decoder;
	text = "";
	searched = 0;
	done = false;
	constructor(part, maxToken) {
		this.part = part;
		this.maxToken = maxToken;
	}
	feed(chunk) {
		if (this.done) return void 0;
		if (!this.decoder) {
			this.pending.push(chunk);
			this.pendingLength += chunk.length;
			if (this.pendingLength < 4) return void 0;
			return this.start();
		}
		return this.more(this.decoder.decode(chunk, { stream: true }));
	}
	end() {
		if (this.done) return void 0;
		if (!this.decoder) {
			const found = this.start();
			if (found !== void 0 || this.done) return found;
		}
		return this.more(this.decoder.decode(), true);
	}
	start() {
		const head = new Uint8Array(this.pendingLength);
		let at = 0;
		for (const p of this.pending) {
			head.set(p, at);
			at += p.length;
		}
		this.pending = [];
		const sig = signatureEncoding(head);
		if (sig !== void 0) {
			this.done = true;
			return encodingError(this.part, sig);
		}
		const Ctor = globalThis.TextDecoder;
		if (head[0] === 60 && head[1] === 0 && head[2] === 63 && head[3] === 0) this.decoder = new Ctor("utf-16le");
		else if (head[0] === 0 && head[1] === 60 && head[2] === 0 && head[3] === 63) this.decoder = new Ctor("utf-16be");
		else this.decoder = newDecoder(head);
		return this.more(this.decoder.decode(head, { stream: true }));
	}
	more(text, final = false) {
		this.text += text;
		const t = this.text;
		if (t.length < 6 && !final && "<?xml".startsWith(t.slice(0, 5).toLowerCase())) return this.bound();
		if (!/^<\?xml[ \t\r\n?]/i.test(t)) {
			this.done = true;
			return;
		}
		this.hasDeclaration = true;
		const close = t.indexOf("?>", Math.max(0, this.searched - 1));
		if (close === -1) {
			this.searched = t.length;
			if (!final) return this.bound();
			this.done = true;
			return checkDeclaration(this.part, t);
		}
		this.done = true;
		if (close + 2 > this.maxToken) this.bound(true);
		return checkDeclaration(this.part, t.slice(0, close + 2));
	}
	/** A declaration longer than maxXmlTokenLength is refused, as the tokenizer refuses a token. */
	bound(over = false) {
		if (over || this.text.length > this.maxToken) throw new LimitError("LIMIT_EXCEEDED", `An XML tag, comment, CDATA section or processing instruction is longer than maxXmlTokenLength (${this.maxToken}).`, { details: {
			limit: "maxXmlTokenLength",
			value: this.maxToken + 1,
			max: this.maxToken
		} });
	}
};
/** Default limits (docs/api.md §5.2; the measurements behind each value are listed there). */
var DEFAULT_READ_LIMITS = DEFAULT_LIMITS;
/** Detects the file format from the bytes. Never throws for unreadable input; returns `'unknown'` or `'zip'` instead. */
async function detectFormat(input) {
	return detectFormatImpl(await toBytes(input, "detectFormat"));
}
/** Lists the worksheets (name, index, visibility) without parsing any sheet. */
async function readSheetNames(input, options) {
	return readSheetNamesImpl(await toBytes(input, "readSheetNames"), options);
}
/** Reads an .xlsx, .xlsm, .xltx or .xltm file into the model. */
async function read(input, options) {
	const { workbook, warnings } = await readImpl(input, options);
	return {
		workbook,
		warnings
	};
}
/**
* Checks an .xlsx, .xlsm, .xltx or .xltm file part by part without building
* its cells: every part `read` parses is parsed with the same checks and
* limits (every sheet to its end), every other part is inflated and its
* bytes searched for a DOCTYPE, and XML parts must be UTF-8 or UTF-16. Throws what `read` throws for any file
* `read` refuses under the same limits (docs/api.md §5.2.1).
*/
async function inspect(input, options) {
	return inspectImpl(await toBytes(input, "inspect"), options);
}
//#endregion
export { DEFAULT_READ_LIMITS, detectFormat, inspect, isDataLossWarning, read, readSheetNames };
