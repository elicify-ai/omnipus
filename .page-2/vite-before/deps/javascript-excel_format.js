import { t as dateToSerial } from "./dates-CIL1z9EY-DL89Gle2.js";
import { t as cellText } from "./cells-CrMF8h_t-BW7We3MH.js";
import { t as BUILTIN_NUM_FMTS } from "./numfmt-Ci_oW11p-Cp7PJUH3.js";
//#region node_modules/javascript-excel/dist/format.js
var COLOR_NAMES = /* @__PURE__ */ new Set([
	"black",
	"blue",
	"cyan",
	"green",
	"magenta",
	"red",
	"white",
	"yellow"
]);
/** Splits a code at top-level semicolons (not inside quotes, brackets or after a backslash). */
function splitSections(code) {
	const out = [];
	let start = 0;
	for (let i = 0; i < code.length; i++) {
		const ch = code[i];
		if (ch === "\\" || ch === "_" || ch === "*") i++;
		else if (ch === "\"") {
			const end = code.indexOf("\"", i + 1);
			i = end === -1 ? code.length : end;
		} else if (ch === "[") {
			const end = code.indexOf("]", i + 1);
			if (end !== -1) i = end;
		} else if (ch === ";") {
			out.push(code.slice(start, i));
			start = i + 1;
		}
	}
	out.push(code.slice(start));
	return out;
}
var COND = /^(<=|>=|<>|<|>|=)\s*(-?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)$/;
function bracket(sec, toks, inner) {
	const lower = inner.toLowerCase();
	if (COLOR_NAMES.has(lower)) {
		sec.color = { name: lower };
		return;
	}
	const colorN = /^color\s*(\d{1,2})$/.exec(lower);
	if (colorN) {
		const n = Number(colorN[1]);
		if (n >= 1 && n <= 56) sec.color = { index: n };
		return;
	}
	const cond = COND.exec(inner.trim());
	if (cond) {
		sec.cond = {
			op: cond[1],
			v: Number(cond[2])
		};
		return;
	}
	if (/^(h+|m+|s+)$/.test(lower)) {
		toks.push({
			t: "elapsed",
			k: lower[0],
			n: lower.length
		});
		return;
	}
	if (inner.startsWith("$")) {
		const dash = inner.indexOf("-", 1);
		const symbol = dash === -1 ? inner.slice(1) : inner.slice(1, dash);
		const tag = dash === -1 ? "" : inner.slice(dash + 1).toLowerCase();
		if (symbol) toks.push({
			t: "lit",
			s: symbol
		});
		if (tag === "x-sysdate") sec.system = "longDate";
		else if (tag === "x-systime") sec.system = "time";
		else if (/^[0-9a-f]{1,8}$/.test(tag)) {
			const id = Number.parseInt(tag, 16) & 65535;
			if (id === 63488) sec.system = "longDate";
			else if (id === 62464) sec.system = "time";
			else sec.lcid = id;
		}
		return;
	}
}
function tokenize(src) {
	const sec = {
		toks: [],
		kind: "literal"
	};
	const toks = sec.toks;
	const lit = (s) => {
		const last = toks[toks.length - 1];
		if (last?.t === "lit") last.s += s;
		else toks.push({
			t: "lit",
			s
		});
	};
	for (let i = 0; i < src.length; i++) {
		const ch = src[i];
		const rest = (n) => src.slice(i, i + n).toLowerCase();
		switch (ch) {
			case "\"": {
				const end = src.indexOf("\"", i + 1);
				const stop = end === -1 ? src.length : end;
				if (stop > i + 1) lit(src.slice(i + 1, stop));
				i = stop;
				continue;
			}
			case "\\":
				if (i + 1 < src.length) lit(src[++i]);
				continue;
			case "_":
				if (i + 1 < src.length) i++;
				toks.push({ t: "space" });
				continue;
			case "*":
				if (i + 1 < src.length) toks.push({
					t: "fill",
					c: src[++i]
				});
				continue;
			case "[": {
				const end = src.indexOf("]", i + 1);
				if (end === -1) {
					lit(src.slice(i));
					i = src.length;
					continue;
				}
				bracket(sec, toks, src.slice(i + 1, end));
				i = end;
				continue;
			}
			case "0":
			case "#":
			case "?":
				toks.push({
					t: "digit",
					c: ch
				});
				continue;
			case ".":
				toks.push({ t: "point" });
				continue;
			case ",":
				toks.push({ t: "comma" });
				continue;
			case "%":
				toks.push({ t: "pct" });
				continue;
			case "/":
				toks.push({ t: "slash" });
				continue;
			case "@":
				toks.push({ t: "text" });
				continue;
		}
		if (rest(7) === "general") {
			toks.push({ t: "general" });
			i += 6;
			continue;
		}
		if (rest(5) === "am/pm") {
			toks.push({
				t: "ampm",
				s: src.slice(i, i + 5)
			});
			i += 4;
			continue;
		}
		if (rest(3) === "a/p") {
			toks.push({
				t: "ampm",
				s: src.slice(i, i + 3)
			});
			i += 2;
			continue;
		}
		if ((ch === "E" || ch === "e") && (src[i + 1] === "+" || src[i + 1] === "-")) {
			toks.push({
				t: "exp",
				s: src.slice(i, i + 2)
			});
			i++;
			continue;
		}
		const k = ch.toLowerCase();
		if (k === "y" || k === "m" || k === "d" || k === "h" || k === "s" || k === "e" || k === "b" || k === "g") {
			let n = 1;
			while (i + n < src.length && src[i + n].toLowerCase() === k) n++;
			toks.push({
				t: "date",
				k,
				n
			});
			i += n - 1;
			continue;
		}
		lit(ch);
	}
	return sec;
}
var isDateTok = (t) => t.t === "date" || t.t === "elapsed" || t.t === "ampm" || t.t === "minute";
/** Classifies a section and resolves date-only tokens (minutes vs months, sub-seconds). */
function finish(sec) {
	const toks = sec.toks;
	if (toks.some(isDateTok)) {
		sec.kind = "date";
		const dateIdx = toks.map((t, i) => isDateTok(t) ? i : -1).filter((i) => i >= 0);
		dateIdx.forEach((idx, j) => {
			const t = toks[idx];
			if (t.t !== "date" || t.k !== "m" || t.n > 2) return;
			const prev = j > 0 ? toks[dateIdx[j - 1]] : void 0;
			const next = j + 1 < dateIdx.length ? toks[dateIdx[j + 1]] : void 0;
			const afterHour = prev?.t === "date" && prev.k === "h" || prev?.t === "elapsed" && prev.k === "h";
			const beforeSecond = next?.t === "date" && next.k === "s" || next?.t === "elapsed" && next.k === "s";
			if (afterHour || beforeSecond) toks[idx] = {
				t: "minute",
				n: t.n
			};
		});
		const out = [];
		let seenSeconds = false;
		for (let i = 0; i < toks.length; i++) {
			const t = toks[i];
			if (t.t === "date" && t.k === "s" || t.t === "elapsed" && t.k === "s") seenSeconds = true;
			if (t.t === "point" && seenSeconds && toks[i + 1]?.t === "digit" && toks[i + 1].c === "0") {
				let n = 0;
				while (toks[i + 1 + n]?.t === "digit" && toks[i + 1 + n].c === "0") n++;
				out.push({
					t: "subsec",
					n: Math.min(n, 3)
				});
				i += n;
				continue;
			}
			out.push(literalInDate(t));
		}
		sec.toks = mergeLits(out);
		return sec;
	}
	if (toks.some((t) => t.t === "text")) sec.kind = "text";
	else if (toks.some((t) => t.t === "digit")) sec.kind = "number";
	else if (toks.some((t) => t.t === "general")) sec.kind = "general";
	else sec.kind = "literal";
	return sec;
}
function literalInDate(t) {
	switch (t.t) {
		case "digit": return {
			t: "lit",
			s: t.c
		};
		case "point": return {
			t: "lit",
			s: "."
		};
		case "comma": return {
			t: "lit",
			s: ","
		};
		case "pct": return {
			t: "lit",
			s: "%"
		};
		case "slash": return {
			t: "lit",
			s: "/"
		};
		case "exp": return {
			t: "lit",
			s: t.s
		};
		default: return t;
	}
}
function mergeLits(toks) {
	const out = [];
	for (const t of toks) {
		const last = out[out.length - 1];
		if (t.t === "lit" && last?.t === "lit") last.s += t.s;
		else out.push(t);
	}
	return out;
}
/** Compiles a format code. At most four sections are used, as in Excel. */
function compile(code) {
	return { sections: splitSections(code).slice(0, 4).map((s) => finish(tokenize(s))) };
}
var cache = /* @__PURE__ */ new Map();
function supported(tag) {
	try {
		return Intl.getCanonicalLocales(tag)[0] ?? "en-US";
	} catch {
		return "en-US";
	}
}
/** Locale data for a requested tag, cached by the tag as given (canonicalising is not free). */
function localeData(requested) {
	const key = requested ?? "en-US";
	let data = cache.get(key);
	if (!data) {
		const tag = supported(key);
		data = (tag !== key ? cache.get(tag) : void 0) ?? build(tag);
		if (cache.size > 50) cache.clear();
		cache.set(key, data);
		cache.set(tag, data);
	}
	return data;
}
function build(tag) {
	const parts = new Intl.NumberFormat(tag, {
		useGrouping: true,
		minimumFractionDigits: 1
	}).formatToParts(1234567.5);
	const decimal = parts.find((p) => p.type === "decimal")?.value ?? ".";
	const group = parts.find((p) => p.type === "group")?.value ?? ",";
	const names = (opts, n, at) => {
		const f = new Intl.DateTimeFormat(tag, {
			...opts,
			timeZone: "UTC"
		});
		return Array.from({ length: n }, (_, i) => f.format(at(i)));
	};
	const month = (i) => Date.UTC(2021, i, 15);
	const day = (i) => Date.UTC(2021, 0, 3 + i);
	const shortDate = [];
	for (const p of new Intl.DateTimeFormat(tag, {
		year: "numeric",
		month: "numeric",
		day: "numeric",
		timeZone: "UTC"
	}).formatToParts(Date.UTC(2021, 10, 25))) if (p.type === "year") shortDate.push("yyyy");
	else if (p.type === "month") shortDate.push("m");
	else if (p.type === "day") shortDate.push("d");
	else if (p.type === "literal") shortDate.push(`"${p.value.replace(/"/g, "")}"`);
	const short = new Intl.DateTimeFormat(tag, {
		dateStyle: "short",
		timeZone: "UTC"
	}).formatToParts(Date.UTC(2021, 0, 5));
	if (short.find((p) => p.type === "day")?.value === "05") {
		for (let i = 0; i < shortDate.length; i++) if (shortDate[i] === "d") shortDate[i] = "dd";
	}
	if (short.find((p) => p.type === "month")?.value === "01") {
		for (let i = 0; i < shortDate.length; i++) if (shortDate[i] === "m") shortDate[i] = "mm";
	}
	return {
		tag,
		decimal,
		group,
		monthsShort: names({ month: "short" }, 12, month),
		monthsLong: names({ month: "long" }, 12, month),
		daysShort: names({ weekday: "short" }, 7, day),
		daysLong: names({ weekday: "long" }, 7, day),
		shortDate
	};
}
/**
* Windows locale ids (LCIDs) seen in [$-xxxx] tags, mapped to BCP 47 tags.
* Only the common ones; an unknown id falls back to the caller's locale.
* Source: [MS-LCID] `[to verify for each entry used in real files]`.
*/
var LCIDS = /* @__PURE__ */ new Map([
	[1025, "ar-SA"],
	[1028, "zh-TW"],
	[1029, "cs-CZ"],
	[1030, "da-DK"],
	[1031, "de-DE"],
	[1032, "el-GR"],
	[1033, "en-US"],
	[1034, "es-ES"],
	[1035, "fi-FI"],
	[1036, "fr-FR"],
	[1037, "he-IL"],
	[1038, "hu-HU"],
	[1040, "it-IT"],
	[1041, "ja-JP"],
	[1042, "ko-KR"],
	[1043, "nl-NL"],
	[1044, "nb-NO"],
	[1045, "pl-PL"],
	[1046, "pt-BR"],
	[1049, "ru-RU"],
	[1053, "sv-SE"],
	[1054, "th-TH"],
	[1055, "tr-TR"],
	[1057, "id-ID"],
	[1058, "uk-UA"],
	[1066, "vi-VN"],
	[1081, "hi-IN"],
	[2052, "zh-CN"],
	[2055, "de-CH"],
	[2057, "en-GB"],
	[2058, "es-MX"],
	[2070, "pt-PT"],
	[3079, "de-AT"],
	[3081, "en-AU"],
	[3082, "es-ES"],
	[3084, "fr-CA"],
	[4105, "en-CA"],
	[4108, "fr-CH"],
	[5129, "en-NZ"],
	[6153, "en-IE"],
	[16393, "en-IN"]
]);
function lcidLocale(id) {
	return LCIDS.get(id);
}
/** The eight colour names of format codes, as ARGB. */
var NAMED_COLORS = {
	black: "FF000000",
	blue: "FF0000FF",
	cyan: "FF00FFFF",
	green: "FF00FF00",
	magenta: "FFFF00FF",
	red: "FFFF0000",
	white: "FFFFFFFF",
	yellow: "FFFFFF00"
};
/**
* The default indexed palette, entries 8–63 (ECMA-376 §18.8.27), as RGB.
* [ColorN] is entry N + 7. `[to verify: conformance.md, 12-colours]`
*/
var PALETTE = "000000 FFFFFF FF0000 00FF00 0000FF FFFF00 FF00FF 00FFFF 800000 008000 000080 808000 800080 008080 C0C0C0 808080 9999FF 993366 FFFFCC CCFFFF 660066 FF8080 0066CC CCCCFF 000080 FF00FF FFFF00 00FFFF 800080 800000 008080 0000FF 00CCFF CCFFFF CCFFCC FFFF99 99CCFF FF99CC CC99FF FFCC99 3366FF 33CCCC 99CC00 FFCC00 FF9900 FF6600 666699 969696 003366 339966 003300 333300 993300 993366 333399 333333".split(" ");
/** ARGB of [ColorN], from the workbook's palette when given (64 entries, ARGB), else the default. */
function paletteColor(n, indexedColors) {
	const custom = indexedColors?.[n + 7];
	if (custom && /^[0-9a-f]{8}$/i.test(custom)) return custom.toUpperCase();
	return `FF${PALETTE[n - 1] ?? "000000"}`;
}
/**
* Date and time rendering from Excel serials (docs/api.md §5.7). Pure
* arithmetic on the serial: no Date in the local zone is ever built, so the
* output does not depend on the machine's time zone.
*/
var DAY = 86400;
/** Largest serial Excel shows as a date: 9999-12-31 in the 1900 system. */
var MAX_1900 = 2958465;
var MAX_1904 = 2957003;
function parts(serial, date1904, digits) {
	const unit = 10 ** digits;
	const units = Math.round(serial * DAY * unit);
	const totalS = Math.floor(units / unit);
	const sub = units - totalS * unit;
	const days = Math.floor(totalS / DAY);
	const secs = totalS - days * DAY;
	let y;
	let mo;
	let d;
	if (!date1904 && days === 60) [y, mo, d] = [
		1900,
		2,
		29
	];
	else if (!date1904 && days === 0) [y, mo, d] = [
		1900,
		1,
		0
	];
	else {
		const t = new Date((date1904 ? Date.UTC(1904, 0, 1) : days < 60 ? Date.UTC(1899, 11, 31) : Date.UTC(1899, 11, 30)) + days * DAY * 1e3);
		[y, mo, d] = [
			t.getUTCFullYear(),
			t.getUTCMonth() + 1,
			t.getUTCDate()
		];
	}
	const wd = date1904 ? ((days + 5) % 7 + 7) % 7 : ((days + 6) % 7 + 7) % 7;
	return {
		y,
		mo,
		d,
		wd,
		H: Math.floor(secs / 3600),
		M: Math.floor(secs % 3600 / 60),
		S: secs % 60,
		sub,
		totalH: Math.floor(totalS / 3600),
		totalM: Math.floor(totalS / 60),
		totalS
	};
}
var two = (n) => String(n).padStart(2, "0");
/** Formats a serial with a date section. Returns null when Excel would show a cell full of '#'. */
function formatDate(sec, serial, date1904, loc) {
	const hasElapsed = sec.toks.some((t) => t.t === "elapsed");
	if (!Number.isFinite(serial) || serial < 0 && !hasElapsed || serial > (date1904 ? MAX_1904 : MAX_1900) + 1) return null;
	if (sec.system) return { text: systemFormat(sec.system, serial, date1904, loc) };
	const names = sec.lcid !== void 0 ? localeData(lcidLocale(sec.lcid) ?? loc.tag) : loc;
	const digits = sec.toks.reduce((m, t) => t.t === "subsec" ? Math.max(m, t.n) : m, 0);
	const neg = serial < 0;
	const p = parts(Math.abs(serial), date1904, digits);
	const ampm = sec.toks.some((t) => t.t === "ampm");
	const elapsedKind = sec.toks.find((t) => t.t === "elapsed");
	let text = neg ? "-" : "";
	let fill;
	for (const t of sec.toks) switch (t.t) {
		case "lit":
			text += t.s;
			break;
		case "space":
			text += " ";
			break;
		case "fill":
			if (!fill) fill = {
				char: t.c,
				at: text.length
			};
			break;
		case "elapsed": {
			const v = t.k === "h" ? p.totalH : t.k === "m" ? elapsedKind?.k === "h" ? p.M : p.totalM : elapsedKind?.k === "s" ? p.totalS : p.S;
			text += String(v).padStart(t.n, "0");
			break;
		}
		case "minute": {
			const m = elapsedKind?.k === "m" ? p.totalM : p.M;
			text += t.n >= 2 ? two(m) : String(m);
			break;
		}
		case "subsec":
			text += loc.decimal + String(p.sub).padStart(digits, "0").slice(0, t.n);
			break;
		case "ampm": {
			const pm = p.H >= 12;
			const lower = t.s[0] === t.s[0].toLowerCase();
			const word = t.s.length === 3 ? pm ? "P" : "A" : pm ? "PM" : "AM";
			text += lower ? word.toLowerCase() : word;
			break;
		}
		case "date": text += dateToken(t.k, t.n, p, ampm, names);
	}
	return fill ? {
		text,
		fill
	} : { text };
}
function dateToken(k, n, p, ampm, loc) {
	switch (k) {
		case "y":
		case "e": return k === "y" && n <= 2 ? two(p.y % 100) : String(p.y);
		case "b": {
			const by = p.y + 543;
			return n <= 2 ? two(by % 100) : String(by);
		}
		case "g": return "";
		case "m":
			if (n === 1) return String(p.mo);
			if (n === 2) return two(p.mo);
			if (n === 3) return loc.monthsShort[p.mo - 1] ?? "";
			if (n === 5) return (loc.monthsLong[p.mo - 1] ?? "").slice(0, 1);
			return loc.monthsLong[p.mo - 1] ?? "";
		case "d":
			if (n === 1) return String(p.d);
			if (n === 2) return two(p.d);
			if (n === 3) return loc.daysShort[p.wd] ?? "";
			return loc.daysLong[p.wd] ?? "";
		case "h": {
			const h = ampm ? p.H % 12 || 12 : p.H;
			return n >= 2 ? two(h) : String(h);
		}
		case "s": return n >= 2 ? two(p.S) : String(p.S);
		default: return "";
	}
}
var systemCache = /* @__PURE__ */ new Map();
/** Excel's system long date ([$-F800]) and time ([$-F400]), from Intl `[to verify against Windows settings]`. */
function systemFormat(kind, serial, date1904, loc) {
	const p = parts(serial, date1904, 0);
	const t = Date.UTC(p.y, p.mo - 1, Math.max(1, p.d), p.H, p.M, p.S);
	const opts = kind === "longDate" ? {
		dateStyle: "full",
		timeZone: "UTC"
	} : {
		timeStyle: "medium",
		timeZone: "UTC"
	};
	return new Intl.DateTimeFormat(loc.tag, opts).format(t);
}
/** The locale's numeric short date with a four-digit year, as a compiled section (built-in id 14). */
function shortDateSection(loc, withTime) {
	const code = loc.shortDate.join("") + (withTime ? " h:mm" : "");
	let sec = systemCache.get(code);
	if (!sec) {
		sec = compile(code).sections[0];
		systemCache.set(code, sec);
	}
	return sec;
}
function decimalOf(v) {
	if (v === 0) return {
		digits: "",
		point: 0
	};
	const [mant, e] = Math.abs(v).toPrecision(15).split("e");
	const [ip, fp = ""] = mant.split(".");
	let digits = ip + fp;
	let point = ip.length + (e ? Number(e) : 0);
	let i = 0;
	while (i < digits.length - 1 && digits[i] === "0") {
		i++;
		point--;
	}
	digits = digits.slice(i).replace(/0+$/, "");
	return digits === "" ? {
		digits: "",
		point: 0
	} : {
		digits,
		point
	};
}
var shift = (d, k) => d.digits === "" ? d : {
	digits: d.digits,
	point: d.point + k
};
/** Rounds half away from zero to `decimals` places: integer digits ("" for zero) and exactly `decimals` fraction digits. */
function roundDec(d, decimals) {
	const keep = d.point + decimals;
	if (d.digits === "" || keep < 0) return {
		int: "",
		frac: "0".repeat(decimals)
	};
	let kept = d.digits.slice(0, keep).padEnd(keep, "0");
	const next = d.digits[keep];
	if (next !== void 0 && next >= "5") kept = increment(kept);
	const full = kept.padStart(decimals, "0");
	return {
		int: full.slice(0, full.length - decimals).replace(/^0+/, ""),
		frac: decimals > 0 ? full.slice(full.length - decimals) : ""
	};
}
function increment(s) {
	const a = s.split("");
	let i = a.length - 1;
	while (i >= 0) if (a[i] === "9") {
		a[i] = "0";
		i--;
	} else {
		a[i] = String(Number(a[i]) + 1);
		return a.join("");
	}
	return `1${a.join("")}`;
}
/** Collects the output, tracking a `*x` fill position. */
var Out = class {
	text = "";
	fill;
	push(s) {
		this.text += s;
	}
	tok(t, text) {
		switch (t.t) {
			case "lit":
				this.text += t.s;
				return true;
			case "space":
				this.text += " ";
				return true;
			case "fill":
				if (!this.fill) this.fill = {
					char: t.c,
					at: this.text.length
				};
				return true;
			case "text":
				this.text += text ?? "";
				return true;
			default: return false;
		}
	}
	result() {
		return this.fill ? {
			text: this.text,
			fill: this.fill
		} : { text: this.text };
	}
};
/** Formats a non-negative value with a number section (the caller adds any minus sign). */
function formatNumber(sec, v, loc, generalWidth) {
	const toks = sec.toks;
	const expAt = toks.findIndex((t) => t.t === "exp");
	if (expAt !== -1) return scientific(toks, expAt, v, loc);
	const slashAt = fractionSlash(toks);
	if (slashAt !== -1) return fraction(toks, slashAt, v, loc);
	return plain(toks, v, loc, generalWidth);
}
/** Index of a slash with digit placeholders before it and placeholders or digits after it, else -1. */
function fractionSlash(toks) {
	for (let i = 0; i < toks.length; i++) {
		if (toks[i].t !== "slash") continue;
		const before = toks[i - 1];
		const after = toks[i + 1];
		if (before?.t === "digit" && (after?.t === "digit" || after?.t === "lit" && /^[1-9]/.test(after.s))) return i;
	}
	return -1;
}
function layout(toks, from, to) {
	const intToks = [];
	const fracToks = [];
	let pointAt = -1;
	let scale = 0;
	for (let i = from; i < to; i++) {
		const t = toks[i];
		if (t.t === "point" && pointAt === -1) pointAt = i;
		else if (t.t === "digit") (pointAt === -1 ? intToks : fracToks).push(i);
		else if (t.t === "pct") scale += 2;
	}
	const commaRole = /* @__PURE__ */ new Map();
	let grouping = false;
	const lastInt = intToks[intToks.length - 1] ?? -1;
	const firstInt = intToks[0] ?? -1;
	const lastDigit = fracToks[fracToks.length - 1] ?? lastInt;
	for (let i = from; i < to; i++) {
		if (toks[i].t !== "comma") continue;
		if (i > firstInt && i < lastInt && firstInt !== -1) {
			commaRole.set(i, "group");
			grouping = true;
		} else if (lastDigit !== -1 && i > lastDigit) {
			let j = lastDigit + 1;
			while (j < i && toks[j].t === "comma") j++;
			if (j === i) {
				commaRole.set(i, "scale");
				scale -= 3;
			} else commaRole.set(i, "lit");
		} else commaRole.set(i, "lit");
	}
	return {
		intToks,
		fracToks,
		pointAt,
		grouping,
		scale,
		commaRole
	};
}
/** Places integer digits into placeholders, right to left; extra digits go to the leftmost one. */
function placeInt(toks, idx, digits) {
	const out = /* @__PURE__ */ new Map();
	let d = digits.length;
	for (let k = idx.length - 1; k >= 0; k--) {
		const c = toks[idx[k]].c;
		let s = d > 0 ? digits[--d] : c === "0" ? "0" : c === "?" ? " " : "";
		if (k === 0 && d > 0) s = digits.slice(0, d) + s;
		out.set(idx[k], s);
	}
	return out;
}
function group(s, sep) {
	let out = "";
	let count = 0;
	for (let i = s.length - 1; i >= 0; i--) {
		const ch = s[i];
		if (ch >= "0" && ch <= "9") {
			if (count > 0 && count % 3 === 0) out = sep + out;
			count++;
		}
		out = ch + out;
	}
	return out;
}
function placeFrac(toks, idx, frac) {
	const out = /* @__PURE__ */ new Map();
	let trim = true;
	for (let k = idx.length - 1; k >= 0; k--) {
		const c = toks[idx[k]].c;
		const digit = frac[k] ?? "0";
		if (trim && digit === "0" && c !== "0") out.set(idx[k], c === "?" ? " " : "");
		else {
			trim = false;
			out.set(idx[k], digit);
		}
	}
	return out;
}
function plain(toks, v, loc, generalWidth) {
	const lay = layout(toks, 0, toks.length);
	const r = roundDec(shift(decimalOf(v), lay.scale), lay.fracToks.length);
	const ints = placeInt(toks, lay.intToks, r.int);
	const fracs = placeFrac(toks, lay.fracToks, r.frac);
	const out = new Out();
	let intText = "";
	const flushInt = () => {
		if (intText) out.push(lay.grouping ? group(intText, loc.group) : intText);
		intText = "";
	};
	const firstInt = lay.intToks[0] ?? -1;
	const lastInt = lay.intToks[lay.intToks.length - 1] ?? -1;
	for (let i = 0; i < toks.length; i++) {
		const t = toks[i];
		const inInt = i >= firstInt && i <= lastInt && firstInt !== -1;
		if (t.t === "digit") {
			if (ints.has(i)) intText += ints.get(i);
			else out.push(fracs.get(i) ?? "");
			if (i === lastInt) flushInt();
			continue;
		}
		if (inInt) {
			if (t.t === "comma") continue;
			if (t.t === "lit" || t.t === "space") {
				intText += t.t === "lit" ? t.s : " ";
				continue;
			}
		}
		switch (t.t) {
			case "point":
				if (i === lay.pointAt) out.push(loc.decimal);
				else out.push(".");
				break;
			case "comma":
				if (lay.commaRole.get(i) === "lit") out.push(",");
				break;
			case "pct":
				out.push("%");
				break;
			case "slash":
				out.push("/");
				break;
			case "exp":
				out.push(t.s);
				break;
			case "general":
				out.push(general(v, loc, generalWidth));
				break;
			default: out.tok(t);
		}
	}
	flushInt();
	return out.result();
}
function scientific(toks, expAt, v, loc) {
	const lay = layout(toks, 0, expAt);
	const intCount = Math.max(1, lay.intToks.length);
	const engineering = lay.intToks.some((i) => toks[i].c === "#") && lay.intToks.length > 1;
	const d = decimalOf(v);
	let exp = 0;
	let r = {
		int: "",
		frac: "0".repeat(lay.fracToks.length)
	};
	if (d.digits !== "") {
		const e10 = d.point - 1;
		exp = engineering ? Math.floor(e10 / intCount) * intCount : e10 - (intCount - 1);
		r = roundDec(shift(d, -exp), lay.fracToks.length);
		if (r.int.length > intCount) {
			exp += engineering ? intCount : 1;
			r = roundDec(shift(d, -exp), lay.fracToks.length);
		}
	}
	const ints = placeInt(toks, lay.intToks, r.int);
	const fracs = placeFrac(toks, lay.fracToks, r.frac);
	const out = new Out();
	for (let i = 0; i < expAt; i++) {
		const t = toks[i];
		if (t.t === "digit") out.push(ints.get(i) ?? fracs.get(i) ?? "");
		else if (t.t === "point") out.push(i === lay.pointAt ? loc.decimal : ".");
		else if (t.t === "pct") out.push("%");
		else if (t.t === "comma") continue;
		else out.tok(t);
	}
	const expTok = toks[expAt];
	out.push(expTok.s[0]);
	if (exp < 0) out.push("-");
	else if (expTok.s[1] === "+") out.push("+");
	const expDigits = String(Math.abs(exp));
	const after = toks.slice(expAt + 1);
	const minDigits = after.filter((t) => t.t === "digit" && t.c === "0").length;
	let placed = false;
	for (const t of after) {
		if (t.t === "digit") {
			if (!placed) {
				out.push(expDigits.padStart(minDigits, "0"));
				placed = true;
			}
			continue;
		}
		out.tok(t);
	}
	if (!placed) out.push(expDigits);
	return out.result();
}
function fraction(toks, slashAt, v, loc) {
	let numStart = slashAt - 1;
	while (numStart > 0 && toks[numStart - 1].t === "digit") numStart--;
	const numIdx = range(numStart, slashAt);
	const intIdx = [];
	for (let i = 0; i < numStart; i++) if (toks[i].t === "digit") intIdx.push(i);
	const after = toks[slashAt + 1];
	let denEnd = slashAt + 1;
	let fixedDen = 0;
	let denIdx = [];
	if (after.t === "lit") {
		const m = /^[1-9]\d*/.exec(after.s);
		fixedDen = Number(m[0]);
		denEnd = slashAt + 2;
	} else {
		while (toks[denEnd]?.t === "digit") denEnd++;
		denIdx = range(slashAt + 1, denEnd);
	}
	const hasInt = intIdx.length > 0;
	let whole = hasInt ? Math.floor(v) : 0;
	const part = hasInt ? v - whole : v;
	let num;
	let den;
	if (fixedDen) {
		den = fixedDen;
		num = Math.round(part * den);
	} else [num, den] = approximate(part, 10 ** denIdx.length - 1);
	if (hasInt && num === den) {
		whole += 1;
		num = 0;
	}
	const out = new Out();
	const ints = placeInt(toks, intIdx, whole === 0 && !(hasInt && num === 0) ? "" : String(whole));
	const blankFraction = hasInt && num === 0;
	const numText = pad(String(num), numIdx.map((i) => toks[i].c), true);
	const denText = fixedDen ? String(fixedDen) : pad(String(den), denIdx.map((i) => toks[i].c), false);
	for (let i = 0; i < toks.length; i++) {
		const t = toks[i];
		if (i < numStart) {
			if (t.t === "digit") out.push(ints.get(i) ?? "");
			else if (t.t === "point") out.push(loc.decimal);
			else if (t.t === "comma") continue;
			else out.tok(t);
			continue;
		}
		if (i === numStart) {
			out.push(blankFraction ? " ".repeat(numText.length) : numText);
			continue;
		}
		if (i > numStart && i < slashAt) continue;
		if (i === slashAt) {
			out.push(blankFraction ? " " : "/");
			continue;
		}
		if (i === slashAt + 1) {
			out.push(blankFraction ? " ".repeat(denText.length) : denText);
			if (fixedDen && t.t === "lit") {
				const rest = t.s.slice(String(fixedDen).length);
				if (rest) out.push(rest);
			}
			continue;
		}
		if (i < denEnd) continue;
		out.tok(t);
	}
	return out.result();
}
function range(a, b) {
	return Array.from({ length: Math.max(0, b - a) }, (_, i) => a + i);
}
/** Pads per placeholders: '0' zero, '?' space, '#' nothing. Numerators pad on the left, denominators on the right. */
function pad(s, cs, left) {
	if (s.length >= cs.length) return s;
	const fill = cs.slice(0, cs.length - s.length).map((c) => c === "0" ? "0" : c === "?" ? " " : "");
	if (left) return fill.join("") + s;
	return s + fill.map((f) => f === "" ? "" : " ").join("");
}
/** Best fraction num/den ≈ x with den ≤ maxDen (continued fractions, then the closest semiconvergent). */
function approximate(x, maxDen) {
	if (maxDen < 1) maxDen = 1;
	let [p0, q0, p1, q1] = [
		0,
		1,
		1,
		0
	];
	let y = x;
	for (let iter = 0; iter < 64; iter++) {
		const a = Math.floor(y);
		const q2 = q0 + a * q1;
		if (q2 > maxDen) {
			const k = Math.floor((maxDen - q0) / q1);
			const [pk, qk] = [p0 + k * p1, q0 + k * q1];
			return Math.abs(x - pk / qk) < Math.abs(x - p1 / q1) ? [pk, qk] : [p1, q1];
		}
		[p0, q0, p1, q1] = [
			p1,
			q1,
			p0 + a * p1,
			q2
		];
		const frac = y - a;
		if (frac < 1e-12 || Math.abs(x - p1 / q1) < 1e-15) break;
		y = 1 / frac;
	}
	return [p1, q1];
}
/**
* Excel's General format for a number: as many digits as fit in `width`
* characters (11 by default, the standard column), switching to scientific
* notation for numbers of 1E+11 and above, and below 1E-04 `[to verify]`.
*/
function general(v, loc, width) {
	if (!Number.isFinite(v)) return "#NUM!";
	if (v === 0) return "0";
	const neg = v < 0;
	const d = decimalOf(v);
	const e10 = d.point - 1;
	const room = width - (neg ? 1 : 0);
	const sign = neg ? "-" : "";
	if (e10 >= -4 && e10 < room) {
		const intLen = Math.max(1, d.point);
		const r = roundDec(d, Math.max(0, room - intLen - 1));
		if ((r.int || "0").length <= room) {
			const frac = r.frac.replace(/0+$/, "");
			return sign + (r.int || "0") + (frac ? loc.decimal + frac : "");
		}
	}
	let exp = e10;
	let expText = (exp < 0 ? "-" : "+") + String(Math.abs(exp)).padStart(2, "0");
	let decimals = Math.max(0, room - 2 - 1 - expText.length);
	let r = roundDec(shift(d, -exp), decimals);
	if (r.int.length > 1) {
		exp += 1;
		expText = (exp < 0 ? "-" : "+") + String(Math.abs(exp)).padStart(2, "0");
		decimals = Math.max(0, room - 2 - 1 - expText.length);
		r = roundDec(shift(d, -exp), decimals);
	}
	const frac = r.frac.replace(/0+$/, "");
	return `${sign}${r.int || "0"}${frac ? loc.decimal + frac : ""}E${expText}`;
}
var BUILTIN_EXTRA = {
	5: "\"$\"#,##0_);\\(\"$\"#,##0\\)",
	6: "\"$\"#,##0_);[Red]\\(\"$\"#,##0\\)",
	7: "\"$\"#,##0.00_);\\(\"$\"#,##0.00\\)",
	8: "\"$\"#,##0.00_);[Red]\\(\"$\"#,##0.00\\)",
	41: "_(* #,##0_);_(* \\(#,##0\\);_(* \"-\"_);_(@_)",
	42: "_(\"$\"* #,##0_);_(\"$\"* \\(#,##0\\);_(\"$\"* \"-\"_);_(@_)",
	43: "_(* #,##0.00_);_(* \\(#,##0.00\\);_(* \"-\"??_);_(@_)",
	44: "_(\"$\"* #,##0.00_);_(\"$\"* \\(#,##0.00\\);_(\"$\"* \"-\"??_);_(@_)"
};
/** Ids that show the locale's short date: 14, and the East Asian ids 27–31, 36 and 50–58 `[to verify per locale]`. */
var SHORT_DATE_IDS = /* @__PURE__ */ new Set([
	14,
	27,
	28,
	29,
	30,
	31,
	36,
	50,
	51,
	52,
	53,
	54,
	55,
	56,
	57,
	58
]);
/** Ids 32–35 are times in the East Asian locales that define them; shown as h:mm:ss, as LibreOffice does in en-US `[to verify]`. */
var TIME_IDS = /* @__PURE__ */ new Set([
	32,
	33,
	34,
	35
]);
var compiled = /* @__PURE__ */ new Map();
var GENERAL = compile("General");
function compileCached(code) {
	let c = compiled.get(code);
	if (!c) {
		c = compile(code);
		if (compiled.size >= 1e3) compiled.clear();
		compiled.set(code, c);
	}
	return c;
}
/** The compiled format for a NumFmt, or null for the locale short date (with or without time). */
function resolve(numFmt, loc) {
	if (numFmt === void 0 || numFmt === 0 || numFmt === "General") return GENERAL;
	if (typeof numFmt === "number") {
		if (SHORT_DATE_IDS.has(numFmt)) return { sections: [shortDateSection(loc, false)] };
		if (numFmt === 22) return { sections: [shortDateSection(loc, true)] };
		if (TIME_IDS.has(numFmt)) return compileCached("h:mm:ss");
		const code = BUILTIN_NUM_FMTS[numFmt] ?? BUILTIN_EXTRA[numFmt];
		return code === void 0 ? GENERAL : compileCached(code);
	}
	return compileCached(numFmt);
}
var holds = (cond, x) => {
	switch (cond.op) {
		case "<": return x < cond.v;
		case "<=": return x <= cond.v;
		case ">": return x > cond.v;
		case ">=": return x >= cond.v;
		case "=": return x === cond.v;
		default: return x !== cond.v;
	}
};
/**
* Picks the section for a number and whether its minus sign is shown.
* Without conditions: one section for all; two: non-negative, negative (shown without its sign);
* three: positive, negative, zero. With a condition on the first or second section, the first
* section whose condition holds wins, and the next section without a condition takes the rest.
* A conditional section that only admits negative numbers ([<0], [<=-1]) drops the sign, like the
* implicit negative section; other conditional sections keep it `[to verify against Excel]`.
*/
function pick(sections, v) {
	const n = Math.min(sections.length, 3);
	const [a, b, c] = sections;
	const signed = (s) => !(s?.cond && (s.cond.op === "<" ? s.cond.v <= 0 : s.cond.op === "<=" ? s.cond.v < 0 : false));
	if (a?.cond || n >= 2 && b?.cond) {
		if (!a?.cond || holds(a.cond, v)) return {
			sec: a,
			signed: signed(a)
		};
		if (n < 2) return {
			sec: void 0,
			signed: true
		};
		if (!b.cond || holds(b.cond, v)) return {
			sec: b,
			signed: signed(b)
		};
		return {
			sec: n >= 3 ? c : void 0,
			signed: true
		};
	}
	if (n >= 3 && v === 0) return {
		sec: c,
		signed: false
	};
	if (n >= 2 && v < 0) return {
		sec: b,
		signed: false
	};
	return {
		sec: a,
		signed: true
	};
}
function colorOf(sec, opts) {
	const c = sec?.color;
	if (!c) return void 0;
	return "name" in c ? NAMED_COLORS[c.name] : paletteColor(c.index, opts?.indexedColors);
}
function done(text, align, sec, opts, fill) {
	const out = {
		text,
		align
	};
	const color = colorOf(sec, opts);
	if (color) out.color = color;
	if (fill) out.fill = fill;
	return out;
}
function formatNumberValue(v, fmt, loc, opts) {
	const width = opts?.generalWidth ?? 11;
	if (!Number.isFinite(v)) return done("#NUM!", "center");
	const { sec, signed } = pick(fmt.sections, v);
	if (!sec) return done(general(v, loc, width), "right");
	const minus = signed && v < 0 ? "-" : "";
	const abs = Math.abs(v);
	switch (sec.kind) {
		case "date": {
			const r = formatDate(sec, signed ? v : abs, opts?.date1904 === true, loc);
			if (r === null) return done("", "right", void 0, void 0, {
				char: "#",
				at: 0
			});
			return done(r.text, "right", sec, opts, r.fill);
		}
		case "general":
		case "number": {
			const r = formatNumber(sec, abs, loc, width);
			const showMinus = minus && /[1-9]/.test(r.text);
			return done(showMinus ? `-${r.text}` : r.text, "right", sec, opts, r.fill ? {
				char: r.fill.char,
				at: r.fill.at + (showMinus ? 1 : 0)
			} : void 0);
		}
		case "text": return done(general(v, loc, width), "right", sec, opts);
		default: {
			const r = formatNumber(sec, abs, loc, width);
			return done(minus + r.text, "right", sec, opts, r.fill ? {
				char: r.fill.char,
				at: r.fill.at + minus.length
			} : void 0);
		}
	}
}
function formatText(s, fmt, opts, loc) {
	const sections = fmt.sections;
	const sec = sections.length === 4 ? sections[3] : sections.find((x) => x.kind === "text");
	if (!sec) return done(s, "left");
	let text = "";
	let fill;
	for (const t of sec.toks) if (t.t === "text") text += s;
	else if (t.t === "lit") text += t.s;
	else if (t.t === "space") text += " ";
	else if (t.t === "fill") fill ??= {
		char: t.c,
		at: text.length
	};
	else if (t.t === "point") text += loc.decimal;
	else if (t.t === "digit") text += t.c;
	return done(text, "left", sec, opts, fill);
}
/**
* Formats a value with a number format, as Excel shows it in a cell.
*
* `numFmt` is a built-in id or a format code (§3.5.5); undefined is General.
* Numbers are serials for date formats. A Date is converted with
* `dateToSerial` (`dateZone`, `date1904`). Text uses the format's text
* section; booleans show TRUE/FALSE and errors as written, whatever the format.
*/
function formatValue(value, numFmt, options) {
	const loc = localeData(options?.locale);
	if (value === null || value === void 0) return {
		text: "",
		align: "left"
	};
	if (typeof value === "boolean") return {
		text: value ? "TRUE" : "FALSE",
		align: "center"
	};
	if (value instanceof Date) {
		let serial;
		try {
			serial = dateToSerial(value, {
				date1904: options?.date1904,
				dateZone: options?.dateZone
			});
		} catch {
			return {
				text: "",
				align: "right",
				fill: {
					char: "#",
					at: 0
				}
			};
		}
		return formatNumberValue(serial, resolve(numFmt, loc), loc, options);
	}
	if (typeof value === "number") return formatNumberValue(value === 0 ? 0 : value, resolve(numFmt, loc), loc, options);
	if (typeof value === "string") return formatText(value, resolve(numFmt, loc), options, loc);
	if ("error" in value) return {
		text: value.error,
		align: "center"
	};
	return formatText(cellText(value), resolve(numFmt, loc), options, loc);
}
/**
* Formats a cell (§3.4) with its own number format (`cell.style.numFmt`).
* A formula cell shows its cached value; without one the text is empty.
*/
function formatCell(cell, options) {
	if (cell === null || cell === void 0) return {
		text: "",
		align: "left"
	};
	if (typeof cell !== "object" || cell instanceof Date || "error" in cell || "richText" in cell) return formatValue(cell, void 0, options);
	const c = cell;
	return formatValue(c.value, c.style?.numFmt, options);
}
//#endregion
export { formatCell, formatValue };
