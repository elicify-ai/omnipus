//#region node_modules/javascript-excel/dist/errors-BQE62PFo.js
var BRAND = Symbol.for("javascript-excel.error");
/** Base class of every error the library throws. */
var ExcelError = class extends Error {
	code;
	constructor(code, message, options) {
		super(message, options?.cause === void 0 ? void 0 : { cause: options.cause });
		this.name = new.target.name;
		this.code = code;
		if (options?.details !== void 0) this.details = options.details;
		Object.defineProperty(this, BRAND, { value: true });
	}
};
/** The model or options cannot be written. */
var ValidationError = class extends ExcelError {};
/** The input is not a readable xlsx or zip file, or (readCsv) not text. */
var FormatError = class extends ExcelError {};
/** A read limit was exceeded; `details.limit` names it. */
var LimitError = class extends ExcelError {};
/** Malformed CSV in strict mode. */
var CsvError = class extends ExcelError {};
/** A required platform API is missing. */
var EnvironmentError = class extends ExcelError {};
/** True for any error thrown by this library, across ESM/CJS copies and realms. */
function isExcelError(e) {
	return typeof e === "object" && e !== null && e[BRAND] === true;
}
//#endregion
//#region node_modules/javascript-excel/dist/dates-CIL1z9EY.js
/**
* Date ↔ serial conversion (docs/api.md §3.4.1, §4.5).
*
* 1900 system: serial 1 = 1900-01-01. Excel treats 1900 as a leap year, so
* serial 60 is the non-existent 1900-02-29: dates before 1900-03-01 use the
* epoch 1899-12-31, later dates 1899-12-30.
* 1904 system: serial 0 = 1904-01-01.
*
* `dateZone: 'local'` (default) reads and builds dates from their local
* calendar fields, so `new Date(2024, 0, 15)` is serial 45306 in every zone.
* `'utc'` uses the UTC fields.
*/
var DAY_MS = 864e5;
var EPOCH_1900 = Date.UTC(1899, 11, 30);
var EPOCH_1900_EARLY = Date.UTC(1899, 11, 31);
var LEAP_BUG_START = Date.UTC(1900, 2, 1);
var EPOCH_1904 = Date.UTC(1904, 0, 1);
/** Excel's day 0 ("1900-01-00", 1899-12-31): time-only values live there, serials 0 to <1. */
var MIN_1900 = Date.UTC(1899, 11, 31);
var MAX = Date.UTC(9999, 11, 31, 23, 59, 59, 999);
/** Wall-clock time of `d` in the chosen zone, as UTC milliseconds. */
function wallClock(d, zone) {
	if (zone === "utc") return d.getTime();
	const year = d.getFullYear();
	if (year < 1e3) return NaN;
	return Date.UTC(year, d.getMonth(), d.getDate(), d.getHours(), d.getMinutes(), d.getSeconds(), d.getMilliseconds());
}
/**
* Converts a Date to an Excel serial number.
* Throws `INVALID_DATE` for an invalid Date or one outside the date system's
* range: 1899-12-31 (Excel's day 0, where time-only values live, as serials
* 0 to <1; serialToDate returns those) or 1904-01-01, to 9999-12-31.
*/
function dateToSerial(d, options) {
	const ms = Number.isFinite(d.getTime()) ? wallClock(d, options?.dateZone ?? "local") : NaN;
	const min = options?.date1904 ? EPOCH_1904 : MIN_1900;
	if (!Number.isFinite(ms) || ms < min || ms > MAX) throw new ValidationError("INVALID_DATE", `Date ${String(d)} is outside the range Excel can store.`, { details: { value: Number.isFinite(d.getTime()) ? d.toISOString() : "Invalid Date" } });
	if (options?.date1904) return (ms - EPOCH_1904) / DAY_MS;
	return (ms - (ms < LEAP_BUG_START ? EPOCH_1900_EARLY : EPOCH_1900)) / DAY_MS;
}
/**
* Converts an Excel serial number to a Date (inverse of `dateToSerial`).
* - 1900 system: serials 0 to <1 are Excel's day 0 ("1900-01-00", i.e.
*   1899-12-31), which is how time-only values such as 0.5 (12:00) are
*   stored. Serial 60 (the fictitious 1900-02-29) has no real date and gives
*   1900-03-01; callers that must flag it (the reader) check for it themselves.
* - 1904 system: serial 0 = 1904-01-01.
* Throws `INVALID_DATE` for negative, non-finite or out-of-range serials.
*/
function serialToDate(serial, options) {
	const max = options?.date1904 ? (MAX - EPOCH_1904) / DAY_MS : (MAX - EPOCH_1900) / DAY_MS;
	if (!Number.isFinite(serial) || serial < 0 || serial > max) throw new ValidationError("INVALID_DATE", `Serial ${serial} is not a valid date.`, { details: { value: serial } });
	let ms;
	if (options?.date1904) ms = EPOCH_1904 + Math.round(serial * DAY_MS);
	else if (serial < 60) ms = EPOCH_1900_EARLY + Math.round(serial * DAY_MS);
	else if (serial < 61) ms = EPOCH_1900 + Math.round((serial + 1) * DAY_MS);
	else ms = EPOCH_1900 + Math.round(serial * DAY_MS);
	if ((options?.dateZone ?? "local") === "utc") return new Date(ms);
	const u = new Date(ms);
	return new Date(u.getUTCFullYear(), u.getUTCMonth(), u.getUTCDate(), u.getUTCHours(), u.getUTCMinutes(), u.getUTCSeconds(), u.getUTCMilliseconds());
}
//#endregion
export { ExcelError as a, ValidationError as c, EnvironmentError as i, isExcelError as l, serialToDate as n, FormatError as o, CsvError as r, LimitError as s, dateToSerial as t };
