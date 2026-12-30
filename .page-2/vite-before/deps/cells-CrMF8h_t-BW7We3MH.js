//#region node_modules/javascript-excel/dist/iso-date-CXnn-9mT.js
/** ISO 8601 date text and parsing, shared by the CSV writer, `cellText`, `fromTable` and `fromDataset`. */
/** YYYY-MM-DD, or YYYY-MM-DDTHH:mm:ss(.sss) when there is a time of day, in `zone`. */
function isoDate(d, zone) {
	const utc = zone === "utc";
	const y = utc ? d.getUTCFullYear() : d.getFullYear();
	const mo = (utc ? d.getUTCMonth() : d.getMonth()) + 1;
	const day = utc ? d.getUTCDate() : d.getDate();
	const h = utc ? d.getUTCHours() : d.getHours();
	const mi = utc ? d.getUTCMinutes() : d.getMinutes();
	const s = utc ? d.getUTCSeconds() : d.getSeconds();
	const ms = utc ? d.getUTCMilliseconds() : d.getMilliseconds();
	const date = `${y >= 0 && y <= 9999 ? pad(y, 4) : (y < 0 ? "-" : "+") + pad(Math.abs(y), 6)}-${pad(mo, 2)}-${pad(day, 2)}`;
	if (h === 0 && mi === 0 && s === 0 && ms === 0) return date;
	const time = `${pad(h, 2)}:${pad(mi, 2)}:${pad(s, 2)}`;
	return ms === 0 ? `${date}T${time}` : `${date}T${time}.${pad(ms, 3)}`;
}
function pad(n, w) {
	return String(n).padStart(w, "0");
}
var ISO_DATE = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3})\d*)?)?(Z|[+-]\d{2}:?\d{2})?)?$/;
/** ISO 8601 date or date-time. Without a zone, the local wall-clock time (dateZone 'local'). */
function parseIsoDate(s) {
	const m = ISO_DATE.exec(s.trim());
	if (!m) return void 0;
	const [y, mo, d, h = "0", mi = "0", sec = "0", ms = "0", zone] = m.slice(1);
	const parts = [
		Number(y),
		Number(mo) - 1,
		Number(d),
		Number(h),
		Number(mi),
		Number(sec),
		Number(ms.padEnd(3, "0"))
	];
	let date;
	if (zone) {
		const off = zone === "Z" ? 0 : (zone[0] === "-" ? -1 : 1) * (Number(zone.slice(1, 3)) * 60 + Number(zone.slice(-2)));
		date = /* @__PURE__ */ new Date(Date.UTC(...parts) - off * 6e4);
	} else date = new Date(...parts);
	const wall = zone ? new Date(Date.UTC(...parts)) : date;
	const [month, day] = zone ? [wall.getUTCMonth(), wall.getUTCDate()] : [wall.getMonth(), wall.getDate()];
	if (month !== parts[1] || day !== parts[2]) return void 0;
	return Number.isFinite(date.getTime()) ? date : void 0;
}
//#endregion
//#region node_modules/javascript-excel/dist/cells-CrMF8h_t.js
/**
* Cell helpers (docs/api.md §4.2).
*/
function valueText(v, zone) {
	if (v === null || v === void 0) return "";
	if (typeof v === "string") return v;
	if (typeof v === "number") return String(v);
	if (typeof v === "boolean") return v ? "TRUE" : "FALSE";
	if (v instanceof Date) return Number.isFinite(v.getTime()) ? isoDate(v, zone) : "";
	if (typeof v === "object" && "error" in v) return String(v.error);
	if (typeof v === "object" && "richText" in v && Array.isArray(v.richText)) return v.richText.map((r) => r.text).join("");
	return "";
}
/**
* Plain text of a cell: strings as they are, numbers as `String(n)`, booleans
* as TRUE/FALSE, dates as ISO 8601, errors as their code, rich text joined.
* A formula cell gives its cached value's text ('' when there is none).
* Number formats are not applied.
*/
function cellText(cell, options) {
	const zone = options?.dateZone ?? "local";
	if (cell === null || cell === void 0) return "";
	if (typeof cell !== "object" || cell instanceof Date || "error" in cell || "richText" in cell) return valueText(cell, zone);
	return valueText(cell.value, zone);
}
//#endregion
export { isoDate as n, parseIsoDate as r, cellText as t };
