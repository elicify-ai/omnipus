import { n as __esmMin, o as __toCommonJS, r as __exportAll, t as __commonJSMin } from "./rolldown-runtime-DjZvzdoc.js";
//#region node_modules/fast-formula-parser/grammar/type/collection.js
var require_collection = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	/**
	* Represents unions.
	* (A1, A1:C5, ...)
	*/
	var Collection = class {
		constructor(data, refs) {
			if (data == null && refs == null) {
				this._data = [];
				this._refs = [];
			} else {
				if (data.length !== refs.length) throw Error("Collection: data length should match references length.");
				this._data = data;
				this._refs = refs;
			}
		}
		get data() {
			return this._data;
		}
		get refs() {
			return this._refs;
		}
		get length() {
			return this._data.length;
		}
		/**
		* Add data and references to this collection.
		* @param {{}} obj - data
		* @param {{}} ref - reference
		*/
		add(obj, ref) {
			this._data.push(obj);
			this._refs.push(ref);
		}
	};
	module.exports = Collection;
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/helpers.js
var require_helpers = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var Collection = require_collection();
	var Types = {
		NUMBER: 0,
		ARRAY: 1,
		BOOLEAN: 2,
		STRING: 3,
		RANGE_REF: 4,
		CELL_REF: 5,
		COLLECTIONS: 6,
		NUMBER_NO_BOOLEAN: 10
	};
	var Factorials = [
		1,
		1,
		2,
		6,
		24,
		120,
		720,
		5040,
		40320,
		362880,
		3628800,
		39916800,
		479001600,
		6227020800,
		87178291200,
		1307674368e3,
		20922789888e3,
		355687428096e3,
		6402373705728e3,
		0x1b02b9306890000,
		0x21c3677c82b40000,
		0x2c5077d36b8c40000,
		0x3ceea4c2b3e0d80000,
		2585201673888498e7,
		6204484017332394e8,
		15511210043330986e9,
		40329146112660565e10,
		10888869450418352e12,
		30488834461171387e13,
		8841761993739702e15,
		26525285981219107e16,
		8222838654177922e18,
		2631308369336935e20,
		8683317618811886e21,
		29523279903960416e22,
		10333147966386145e24,
		37199332678990125e25,
		13763753091226346e27,
		5230226174666011e29,
		20397882081197444e30,
		8159152832478977e32,
		3345252661316381e34,
		140500611775288e37,
		6041526306337383e37,
		2658271574788449e39,
		11962222086548019e40,
		5502622159812089e42,
		25862324151116818e43,
		12413915592536073e45,
		6082818640342675e47,
		30414093201713376e48,
		15511187532873822e50,
		8065817517094388e52,
		42748832840600255e53,
		2308436973392414e56,
		12696403353658276e57,
		7109985878048635e59,
		40526919504877214e60,
		23505613312828785e62,
		13868311854568984e64,
		832098711274139e67,
		5075802138772248e68,
		3146997326038794e70,
		198260831540444e73,
		12688693218588417e73,
		8247650592082472e75,
		5443449390774431e77,
		3647111091818868e79,
		24800355424368305e80,
		1711224524281413e83,
		11978571669969892e84,
		8504785885678623e86,
		61234458376886085e87,
		44701154615126844e89,
		3307885441519386e92,
		248091408113954e95,
		18854947016660504e95,
		14518309202828587e97,
		11324281178206297e99,
		8946182130782976e101,
		7156945704626381e103,
		5797126020747368e105,
		4753643337012842e107,
		3945523969720659e109,
		3314240134565353e111,
		281710411438055e114,
		24227095383672734e114,
		2107757298379528e117,
		18548264225739844e118,
		1650795516090846e121,
		14857159644817615e122,
		1352001527678403e125,
		12438414054641308e126,
		11567725070816416e128,
		1087366156656743e131,
		1032997848823906e133,
		9916779348709496e134,
		9619275968248212e136,
		9426890448883248e138,
		9332621544394415e140,
		9332621544394415e142
	];
	var ReversedTypes = {};
	Object.keys(Types).forEach((key) => {
		ReversedTypes[Types[key]] = key;
	});
	/**
	* Formula helpers.
	*/
	var FormulaHelpers = class {
		constructor() {
			this.Types = Types;
			this.type2Number = {
				number: Types.NUMBER,
				boolean: Types.BOOLEAN,
				string: Types.STRING,
				object: -1
			};
		}
		checkFunctionResult(result) {
			if (typeof result === "number") {
				if (isNaN(result)) return FormulaError.VALUE;
				else if (!isFinite(result)) return FormulaError.NUM;
			}
			if (result === void 0 || result === null) return FormulaError.NULL;
			return result;
		}
		/**
		* Flatten an array
		* @param {Array} arr1
		* @returns {*}
		*/
		flattenDeep(arr1) {
			return arr1.reduce((acc, val) => Array.isArray(val) ? acc.concat(this.flattenDeep(val)) : acc.concat(val), []);
		}
		/**
		*
		* @param obj
		* @param isArray - if it is an array: [1,2,3], will extract the first element
		* @param allowBoolean - Allow parse boolean into number
		* @returns {number|FormulaError}
		*/
		acceptNumber(obj, isArray = true, allowBoolean = true) {
			if (obj instanceof FormulaError) return obj;
			let number;
			if (typeof obj === "number") number = obj;
			else if (typeof obj === "boolean") {
				if (allowBoolean) number = Number(obj);
				else throw FormulaError.VALUE;
			} else if (typeof obj === "string") {
				if (obj.length === 0) throw FormulaError.VALUE;
				number = Number(obj);
				if (number !== number) throw FormulaError.VALUE;
			} else if (Array.isArray(obj)) {
				if (!isArray) {
					if (obj[0].length === 1) number = this.acceptNumber(obj[0][0]);
					else throw FormulaError.VALUE;
				} else number = this.acceptNumber(obj[0][0]);
			} else throw Error("Unknown type in FormulaHelpers.acceptNumber");
			return number;
		}
		/**
		* Flatten parameters to 1D array.
		* @see {@link FormulaHelpers.accept}
		* @param {Array} params - Parameter that needs to flatten.
		* @param {Types|null} valueType - The type each item should be,
		*                          null if allows any type. This only applies to literals.
		* @param {boolean} allowUnion - Allow union, e.g. (A1:C1, E4:F3)
		* @param {function} hook - Invoked after parsing each item.
		*                         of the array.
		* @param {*} [defValue=null] - The value if an param is omitted. i.e. SUM(1,2,,,,,)
		* @param {number} [minSize=1] - The minimum size of the parameters
		*/
		flattenParams(params, valueType, allowUnion, hook, defValue = null, minSize = 1) {
			if (params.length < minSize) throw FormulaError.ARG_MISSING([valueType]);
			if (defValue == null) defValue = valueType === Types.NUMBER ? 0 : valueType == null ? null : "";
			params.forEach((param) => {
				const { isCellRef, isRangeRef, isArray } = param;
				const isUnion = param.value instanceof Collection;
				const isLiteral = !isCellRef && !isRangeRef && !isArray && !isUnion;
				const info = {
					isLiteral,
					isCellRef,
					isRangeRef,
					isArray,
					isUnion
				};
				if (isLiteral) {
					if (param.omitted) param = defValue;
					else param = this.accept(param, valueType, defValue);
					hook(param, info);
				} else if (isCellRef) hook(param.value, info);
				else if (isUnion) {
					if (!allowUnion) throw FormulaError.VALUE;
					param = param.value.data;
					param = this.flattenDeep(param);
					param.forEach((item) => {
						hook(item, info);
					});
				} else if (isRangeRef || isArray) {
					param = this.flattenDeep(param.value);
					param.forEach((item) => {
						hook(item, info);
					});
				}
			});
		}
		/**
		* Check if the param valid, return the parsed param.
		* If type is not given, return the un-parsed param.
		* @param {*} param
		* @param {number|null} [type] - The expected type
		*           NUMBER: Expect a single number,
		*           ARRAY: Expect an flatten array,
		*           BOOLEAN: Expect a single boolean,
		*           STRING: Expect a single string,
		*           COLLECTIONS: Expect an Array of the above types
		*           null: Do not parse the value, return it directly.
		*           The collection is not a flatted array.
		* @param {*} [defValue] - Default value if the param is not given.
		*               if undefined, this param is required, a Error will throw if not given.
		*               if null, and param is undefined, null will be returned.
		* @param {boolean} [flat=true] - If the array should be flattened,
		*                      only applicable when type is ARRAY.
		*                      If false, collection is disallowed.
		* @param {boolean} allowSingleValue - If pack single value into 2d array,
		*                     only applicable when type is ARRAY.
		* @return {string|number|boolean|{}|Array}
		*/
		accept(param, type = null, defValue, flat = true, allowSingleValue = false) {
			if (Array.isArray(type)) type = type[0];
			if (param == null && defValue === void 0) throw FormulaError.ARG_MISSING([type]);
			else if (param == null) return defValue;
			if (typeof param !== "object" || Array.isArray(param)) return param;
			const isArray = param.isArray;
			if (param.value != null) param = param.value;
			if (type == null) return param;
			if (param instanceof FormulaError) throw param;
			if (type === Types.ARRAY) {
				if (Array.isArray(param)) return flat ? this.flattenDeep(param) : param;
				else if (param instanceof Collection) throw FormulaError.VALUE;
				else if (allowSingleValue) return flat ? [param] : [[param]];
				throw FormulaError.VALUE;
			} else if (type === Types.COLLECTIONS) return param;
			if (isArray) param = param[0][0];
			const paramType = this.type(param);
			if (type === Types.STRING) {
				if (paramType === Types.BOOLEAN) param = param ? "TRUE" : "FALSE";
				else param = `${param}`;
			} else if (type === Types.BOOLEAN) {
				if (paramType === Types.STRING) throw FormulaError.VALUE;
				if (paramType === Types.NUMBER) param = Boolean(param);
			} else if (type === Types.NUMBER) param = this.acceptNumber(param, false);
			else if (type === Types.NUMBER_NO_BOOLEAN) param = this.acceptNumber(param, false, false);
			else throw FormulaError.VALUE;
			return param;
		}
		type(variable) {
			let type = this.type2Number[typeof variable];
			if (type === -1) {
				if (Array.isArray(variable)) type = Types.ARRAY;
				else if (variable.ref) {
					if (variable.ref.from) type = Types.RANGE_REF;
					else type = Types.CELL_REF;
				} else if (variable instanceof Collection) type = Types.COLLECTIONS;
			}
			return type;
		}
		isRangeRef(param) {
			return param.ref && param.ref.from;
		}
		isCellRef(param) {
			return param.ref && !param.ref.from;
		}
		/**
		* Helper function for SUMIF, AVERAGEIF,...
		* @param context
		* @param range1
		* @param range2
		*/
		retrieveRanges(context, range1, range2) {
			range2 = Address.extend(range1, range2);
			range1 = this.retrieveArg(context, range1);
			range1 = H.accept(range1, Types.ARRAY, void 0, false, true);
			if (range2 !== range1) {
				range2 = this.retrieveArg(context, range2);
				range2 = H.accept(range2, Types.ARRAY, void 0, false, true);
			} else range2 = range1;
			return [range1, range2];
		}
		retrieveArg(context, arg) {
			if (arg === null) return {
				value: 0,
				isArray: false,
				omitted: true
			};
			const res = context.utils.extractRefValue(arg);
			return {
				value: res.val,
				isArray: res.isArray,
				ref: arg.ref
			};
		}
	};
	var H = new FormulaHelpers();
	var WildCard = {
		/**
		* @param {string|*} obj
		* @returns {*}
		*/
		isWildCard: (obj) => {
			if (typeof obj === "string") return /[*?]/.test(obj);
			return false;
		},
		toRegex: (lookupText, flags) => {
			return RegExp(lookupText.replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/([^~]??)[?]/g, "$1.").replace(/([^~]??)[*]/g, "$1.*").replace(/~([?*])/g, "$1"), flags);
		}
	};
	var Criteria = { 
	/**
	* Parse criteria, support comparison and wild card match.
	* @param {string|number} criteria
	* @return {{op: string, value: string|number|boolean|RegExp, match: boolean|undefined}} - The parsed criteria.
	*/
parse: (criteria) => {
		const type = typeof criteria;
		if (type === "string") {
			const upper = criteria.toUpperCase();
			if (upper === "TRUE" || upper === "FALSE") return {
				op: "=",
				value: upper === "TRUE"
			};
			const res = criteria.match(/(<>|>=|<=|>|<|=)(.*)/);
			if (res) {
				let op = res[1], value;
				if (isNaN(res[2])) {
					const upper = res[2].toUpperCase();
					if (upper === "TRUE" || upper === "FALSE") value = upper === "TRUE";
					else if (/#NULL!|#DIV\/0!|#VALUE!|#NAME\?|#NUM!|#N\/A|#REF!/.test(res[2])) value = new FormulaError(res[2]);
					else {
						value = res[2];
						if (WildCard.isWildCard(value)) return {
							op: "wc",
							value: WildCard.toRegex(value),
							match: op === "="
						};
					}
				} else value = Number(res[2]);
				return {
					op,
					value
				};
			} else if (WildCard.isWildCard(criteria)) return {
				op: "wc",
				value: WildCard.toRegex(criteria),
				match: true
			};
			else return {
				op: "=",
				value: criteria
			};
		} else if (type === "boolean" || type === "number" || Array.isArray(criteria) || criteria instanceof FormulaError) return {
			op: "=",
			value: criteria
		};
		else throw Error(`Criteria.parse: type ${typeof criteria} not support`);
	} };
	var Address = {
		columnNumberToName: (number) => {
			let dividend = number;
			let name = "";
			let modulo = 0;
			while (dividend > 0) {
				modulo = (dividend - 1) % 26;
				name = String.fromCharCode("A".charCodeAt(0) + modulo) + name;
				dividend = Math.floor((dividend - modulo) / 26);
			}
			return name;
		},
		columnNameToNumber: (columnName) => {
			columnName = columnName.toUpperCase();
			const len = columnName.length;
			let number = 0;
			for (let i = 0; i < len; i++) {
				const code = columnName.charCodeAt(i);
				if (!isNaN(code)) number += (code - 64) * 26 ** (len - i - 1);
			}
			return number;
		},
		/**
		* Extend range2 to match with the dimension in range1.
		* @param {{ref: {}}} range1
		* @param {{ref: {}}} [range2]
		*/
		extend: (range1, range2) => {
			if (range2 == null) return range1;
			let rowOffset, colOffset;
			if (H.isCellRef(range1)) {
				rowOffset = 0;
				colOffset = 0;
			} else if (H.isRangeRef(range1)) {
				rowOffset = range1.ref.to.row - range1.ref.from.row;
				colOffset = range1.ref.to.col - range1.ref.from.col;
			} else throw Error("Address.extend should not reach here.");
			if (H.isCellRef(range2)) {
				if (rowOffset > 0 || colOffset > 0) range2 = { ref: {
					from: {
						col: range2.ref.col,
						row: range2.ref.row
					},
					to: {
						row: range2.ref.row + rowOffset,
						col: range2.ref.col + colOffset
					}
				} };
			} else {
				range2.ref.to.row = range2.ref.from.row + rowOffset;
				range2.ref.to.col = range2.ref.from.col + colOffset;
			}
			return range2;
		}
	};
	module.exports = {
		FormulaHelpers: H,
		Types,
		ReversedTypes,
		Factorials,
		WildCard,
		Criteria,
		Address
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/error.js
var require_error = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	/**
	* Formula Error.
	*/
	var FormulaError = class FormulaError extends Error {
		/**
		* @param {string} error - error code, i.e. #NUM!
		* @param {string} [msg] - detailed error message
		* @param {object|Error} [details]
		* @returns {FormulaError}
		*/
		constructor(error, msg, details) {
			super(msg);
			if (msg == null && details == null && FormulaError.errorMap.has(error)) return FormulaError.errorMap.get(error);
			else if (msg == null && details == null) {
				this._error = error;
				FormulaError.errorMap.set(error, this);
			} else this._error = error;
			this.details = details;
		}
		/**
		* Get the error name.
		* @returns {string} formula error
		*/
		get error() {
			return this._error;
		}
		get name() {
			return this._error;
		}
		/**
		* Return true if two errors are same.
		* @param {FormulaError} err
		* @returns {boolean} if two errors are same.
		*/
		equals(err) {
			return err instanceof FormulaError && err._error === this._error;
		}
		/**
		* Return the formula error in string representation.
		* @returns {string} the formula error in string representation.
		*/
		toString() {
			return this._error;
		}
	};
	FormulaError.errorMap = /* @__PURE__ */ new Map();
	/**
	* DIV0 error
	* @type {FormulaError}
	*/
	FormulaError.DIV0 = new FormulaError("#DIV/0!");
	/**
	* NA error
	* @type {FormulaError}
	*/
	FormulaError.NA = new FormulaError("#N/A");
	/**
	* NAME error
	* @type {FormulaError}
	*/
	FormulaError.NAME = new FormulaError("#NAME?");
	/**
	* NULL error
	* @type {FormulaError}
	*/
	FormulaError.NULL = new FormulaError("#NULL!");
	/**
	* NUM error
	* @type {FormulaError}
	*/
	FormulaError.NUM = new FormulaError("#NUM!");
	/**
	* REF error
	* @type {FormulaError}
	*/
	FormulaError.REF = new FormulaError("#REF!");
	/**
	* VALUE error
	* @type {FormulaError}
	*/
	FormulaError.VALUE = new FormulaError("#VALUE!");
	/**
	* NOT_IMPLEMENTED error
	* @param {string} functionName - the name of the not implemented function
	* @returns {FormulaError}
	* @constructor
	*/
	FormulaError.NOT_IMPLEMENTED = (functionName) => {
		return new FormulaError("#NAME?", `Function ${functionName} is not implemented.`);
	};
	/**
	* TOO_MANY_ARGS error
	* @param functionName - the name of the errored function
	* @returns {FormulaError}
	* @constructor
	*/
	FormulaError.TOO_MANY_ARGS = (functionName) => {
		return new FormulaError("#N/A", `Function ${functionName} has too many arguments.`);
	};
	/**
	* ARG_MISSING error
	* @param args - the name of the errored function
	* @returns {FormulaError}
	* @constructor
	*/
	FormulaError.ARG_MISSING = (args) => {
		const { Types } = require_helpers();
		return new FormulaError("#N/A", `Argument type ${args.map((arg) => Types[arg]).join(", ")} is missing.`);
	};
	/**
	* #ERROR!
	* Parse/Lex error or other unexpected errors
	* @param {string} msg
	* @param {object|Error} [details]
	* @return {FormulaError}
	* @constructor
	*/
	FormulaError.ERROR = (msg, details) => {
		return new FormulaError("#ERROR!", msg, details);
	};
	module.exports = FormulaError;
}));
//#endregion
//#region node_modules/fast-formula-parser/ssf/ssf.js
var require_ssf = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	/**
	* Spreadsheet formatter.
	* @type {{}}
	*/
	var SSF = class {};
	/**
	* The version of SSF.
	* @type {string}
	*/
	SSF.version = "0.10.3";
	function _strrev(x) {
		let o = "", i = x.length - 1;
		while (i >= 0) o += x.charAt(i--);
		return o;
	}
	function fill(c, l) {
		let o = "";
		while (o.length < l) o += c;
		return o;
	}
	function pad0(v, d) {
		let t = "" + v;
		return t.length >= d ? t : fill("0", d - t.length) + t;
	}
	function pad_(v, d) {
		let t = "" + v;
		return t.length >= d ? t : fill(" ", d - t.length) + t;
	}
	function rpad_(v, d) {
		let t = "" + v;
		return t.length >= d ? t : t + fill(" ", d - t.length);
	}
	function pad0r1(v, d) {
		let t = "" + Math.round(v);
		return t.length >= d ? t : fill("0", d - t.length) + t;
	}
	function pad0r2(v, d) {
		let t = "" + v;
		return t.length >= d ? t : fill("0", d - t.length) + t;
	}
	var p2_32 = Math.pow(2, 32);
	function pad0r(v, d) {
		if (v > p2_32 || v < -p2_32) return pad0r1(v, d);
		return pad0r2(Math.round(v), d);
	}
	function isgeneral(s, i) {
		i = i || 0;
		return s.length >= 7 + i && (s.charCodeAt(i) | 32) === 103 && (s.charCodeAt(i + 1) | 32) === 101 && (s.charCodeAt(i + 2) | 32) === 110 && (s.charCodeAt(i + 3) | 32) === 101 && (s.charCodeAt(i + 4) | 32) === 114 && (s.charCodeAt(i + 5) | 32) === 97 && (s.charCodeAt(i + 6) | 32) === 108;
	}
	var days = [
		["Sun", "Sunday"],
		["Mon", "Monday"],
		["Tue", "Tuesday"],
		["Wed", "Wednesday"],
		["Thu", "Thursday"],
		["Fri", "Friday"],
		["Sat", "Saturday"]
	];
	var months = [
		[
			"J",
			"Jan",
			"January"
		],
		[
			"F",
			"Feb",
			"February"
		],
		[
			"M",
			"Mar",
			"March"
		],
		[
			"A",
			"Apr",
			"April"
		],
		[
			"M",
			"May",
			"May"
		],
		[
			"J",
			"Jun",
			"June"
		],
		[
			"J",
			"Jul",
			"July"
		],
		[
			"A",
			"Aug",
			"August"
		],
		[
			"S",
			"Sep",
			"September"
		],
		[
			"O",
			"Oct",
			"October"
		],
		[
			"N",
			"Nov",
			"November"
		],
		[
			"D",
			"Dec",
			"December"
		]
	];
	function init_table(t) {
		t[0] = "General";
		t[1] = "0";
		t[2] = "0.00";
		t[3] = "#,##0";
		t[4] = "#,##0.00";
		t[9] = "0%";
		t[10] = "0.00%";
		t[11] = "0.00E+00";
		t[12] = "# ?/?";
		t[13] = "# ??/??";
		t[14] = "m/d/yy";
		t[15] = "d-mmm-yy";
		t[16] = "d-mmm";
		t[17] = "mmm-yy";
		t[18] = "h:mm AM/PM";
		t[19] = "h:mm:ss AM/PM";
		t[20] = "h:mm";
		t[21] = "h:mm:ss";
		t[22] = "m/d/yy h:mm";
		t[37] = "#,##0 ;(#,##0)";
		t[38] = "#,##0 ;[Red](#,##0)";
		t[39] = "#,##0.00;(#,##0.00)";
		t[40] = "#,##0.00;[Red](#,##0.00)";
		t[45] = "mm:ss";
		t[46] = "[h]:mm:ss";
		t[47] = "mmss.0";
		t[48] = "##0.0E+0";
		t[49] = "@";
		t[56] = "\"上午/下午 \"hh\"時\"mm\"分\"ss\"秒 \"";
		t[65535] = "General";
	}
	var table_fmt = {};
	init_table(table_fmt);
	function frac(x, D, mixed) {
		const sgn = x < 0 ? -1 : 1;
		let B = x * sgn;
		let P_2 = 0, P_1 = 1, P = 0;
		let Q_2 = 1, Q_1 = 0, Q = 0;
		let A = Math.floor(B);
		while (Q_1 < D) {
			A = Math.floor(B);
			P = A * P_1 + P_2;
			Q = A * Q_1 + Q_2;
			if (B - A < 5e-8) break;
			B = 1 / (B - A);
			P_2 = P_1;
			P_1 = P;
			Q_2 = Q_1;
			Q_1 = Q;
		}
		if (Q > D) {
			if (Q_1 > D) {
				Q = Q_2;
				P = P_2;
			} else {
				Q = Q_1;
				P = P_1;
			}
		}
		if (!mixed) return [
			0,
			sgn * P,
			Q
		];
		const q = Math.floor(sgn * P / Q);
		return [
			q,
			sgn * P - q * Q,
			Q
		];
	}
	function parse_date_code(v, opts, b2) {
		if (v > 2958465 || v < 0) return null;
		let date = v | 0, time = Math.floor(86400 * (v - date)), dow = 0;
		let dout = [];
		const out = {
			D: date,
			T: time,
			u: 86400 * (v - date) - time,
			y: 0,
			m: 0,
			d: 0,
			H: 0,
			M: 0,
			S: 0,
			q: 0
		};
		if (Math.abs(out.u) < 1e-6) out.u = 0;
		if (opts && opts.date1904) date += 1462;
		if (out.u > .9999) {
			out.u = 0;
			if (++time === 86400) {
				out.T = time = 0;
				++date;
				++out.D;
			}
		}
		if (date === 60) {
			dout = b2 ? [
				1317,
				10,
				29
			] : [
				1900,
				2,
				29
			];
			dow = 3;
		} else if (date === 0) {
			dout = b2 ? [
				1317,
				8,
				29
			] : [
				1900,
				1,
				0
			];
			dow = 6;
		} else {
			if (date > 60) --date;
			const d = new Date(1900, 0, 1);
			d.setDate(d.getDate() + date - 1);
			dout = [
				d.getFullYear(),
				d.getMonth() + 1,
				d.getDate()
			];
			dow = d.getDay();
			if (date < 60) dow = (dow + 6) % 7;
			if (b2) dow = fix_hijri(d, dout);
		}
		out.y = dout[0];
		out.m = dout[1];
		out.d = dout[2];
		out.S = time % 60;
		time = Math.floor(time / 60);
		out.M = time % 60;
		time = Math.floor(time / 60);
		out.H = time;
		out.q = dow;
		return out;
	}
	SSF.parse_date_code = parse_date_code;
	var basedate = new Date(1899, 11, 31, 0, 0, 0);
	var dnthresh = basedate.getTime();
	var base1904 = new Date(1900, 2, 1, 0, 0, 0);
	function datenum_local(v, date1904) {
		let epoch = v.getTime();
		if (date1904) epoch -= 1262304e5;
		else if (v >= base1904) epoch += 864e5;
		return (epoch - (dnthresh + (v.getTimezoneOffset() - basedate.getTimezoneOffset()) * 6e4)) / 864e5;
	}
	function general_fmt_int(v) {
		return v.toString(10);
	}
	SSF._general_int = general_fmt_int;
	var general_fmt_num = (function make_general_fmt_num() {
		const gnr1 = /\.(\d*[1-9])0+$/, gnr2 = /\.0*$/, gnr4 = /\.(\d*[1-9])0+/, gnr5 = /\.0*[Ee]/, gnr6 = /(E[+-])(\d)$/;
		function gfn2(v) {
			const w = v < 0 ? 12 : 11;
			let o = gfn5(v.toFixed(12));
			if (o.length <= w) return o;
			o = v.toPrecision(10);
			if (o.length <= w) return o;
			return v.toExponential(5);
		}
		function gfn3(v) {
			let o = v.toFixed(11).replace(gnr1, ".$1");
			if (o.length > (v < 0 ? 12 : 11)) o = v.toPrecision(6);
			return o;
		}
		function gfn4(o) {
			for (let i = 0; i !== o.length; ++i) if ((o.charCodeAt(i) | 32) === 101) return o.replace(gnr4, ".$1").replace(gnr5, "E").replace("e", "E").replace(gnr6, "$10$2");
			return o;
		}
		function gfn5(o) {
			return o.indexOf(".") > -1 ? o.replace(gnr2, "").replace(gnr1, ".$1") : o;
		}
		return function general_fmt_num(v) {
			let V = Math.floor(Math.log(Math.abs(v)) * Math.LOG10E), o;
			if (V >= -4 && V <= -1) o = v.toPrecision(10 + V);
			else if (Math.abs(V) <= 9) o = gfn2(v);
			else if (V === 10) o = v.toFixed(10).substr(0, 12);
			else o = gfn3(v);
			return gfn5(gfn4(o));
		};
	})();
	SSF._general_num = general_fmt_num;
	function general_fmt(v, opts) {
		switch (typeof v) {
			case "string": return v;
			case "boolean": return v ? "TRUE" : "FALSE";
			case "number": return (v | 0) === v ? general_fmt_int(v) : general_fmt_num(v);
			case "undefined": return "";
			case "object":
				if (v == null) return "";
				if (v instanceof Date) return format(14, datenum_local(v, opts && opts.date1904), opts);
		}
		throw new Error("unsupported value in General format: " + v);
	}
	SSF._general = general_fmt;
	function fix_hijri() {
		return 0;
	}
	function write_date(type, fmt, val, ss0) {
		let o = "", ss = 0, tt = 0, y = val.y, out, outl = 0;
		switch (type) {
			case 98: y = val.y + 543;
			case 121:
				switch (fmt.length) {
					case 1:
					case 2:
						out = y % 100;
						outl = 2;
						break;
					default:
						out = y % 1e4;
						outl = 4;
				}
				break;
			case 109:
				switch (fmt.length) {
					case 1:
					case 2:
						out = val.m;
						outl = fmt.length;
						break;
					case 3: return months[val.m - 1][1];
					case 5: return months[val.m - 1][0];
					default: return months[val.m - 1][2];
				}
				break;
			case 100:
				switch (fmt.length) {
					case 1:
					case 2:
						out = val.d;
						outl = fmt.length;
						break;
					case 3: return days[val.q][0];
					default: return days[val.q][1];
				}
				break;
			case 104:
				switch (fmt.length) {
					case 1:
					case 2:
						out = 1 + (val.H + 11) % 12;
						outl = fmt.length;
						break;
					default: throw "bad hour format: " + fmt;
				}
				break;
			case 72:
				switch (fmt.length) {
					case 1:
					case 2:
						out = val.H;
						outl = fmt.length;
						break;
					default: throw "bad hour format: " + fmt;
				}
				break;
			case 77:
				switch (fmt.length) {
					case 1:
					case 2:
						out = val.M;
						outl = fmt.length;
						break;
					default: throw "bad minute format: " + fmt;
				}
				break;
			case 115:
				if (fmt !== "s" && fmt !== "ss" && fmt !== ".0" && fmt !== ".00" && fmt !== ".000") throw "bad second format: " + fmt;
				if (val.u === 0 && (fmt === "s" || fmt === "ss")) return pad0(val.S, fmt.length);
				if (ss0 >= 2) tt = ss0 === 3 ? 1e3 : 100;
				else tt = ss0 === 1 ? 10 : 1;
				ss = Math.round(tt * (val.S + val.u));
				if (ss >= 60 * tt) ss = 0;
				if (fmt === "s") return ss === 0 ? "0" : "" + ss / tt;
				o = pad0(ss, 2 + ss0);
				if (fmt === "ss") return o.substr(0, 2);
				return "." + o.substr(2, fmt.length - 1);
			case 90:
				switch (fmt) {
					case "[h]":
					case "[hh]":
						out = val.D * 24 + val.H;
						break;
					case "[m]":
					case "[mm]":
						out = (val.D * 24 + val.H) * 60 + val.M;
						break;
					case "[s]":
					case "[ss]":
						out = ((val.D * 24 + val.H) * 60 + val.M) * 60 + Math.round(val.S + val.u);
						break;
					default: throw "bad abstime format: " + fmt;
				}
				outl = fmt.length === 3 ? 1 : 2;
				break;
			case 101:
				out = y;
				outl = 1;
		}
		if (outl > 0) return pad0(out, outl);
		else return "";
	}
	function commaify(s) {
		const w = 3;
		if (s.length <= w) return s;
		let j = s.length % w, o = s.substr(0, j);
		for (; j !== s.length; j += w) o += (o.length > 0 ? "," : "") + s.substr(j, w);
		return o;
	}
	var write_num = (function make_write_num() {
		const pct1 = /%/g;
		function write_num_pct(type, fmt, val) {
			const sfmt = fmt.replace(pct1, ""), mul = fmt.length - sfmt.length;
			return write_num(type, sfmt, val * Math.pow(10, 2 * mul)) + fill("%", mul);
		}
		function write_num_cm(type, fmt, val) {
			let idx = fmt.length - 1;
			while (fmt.charCodeAt(idx - 1) === 44) --idx;
			return write_num(type, fmt.substr(0, idx), val / Math.pow(10, 3 * (fmt.length - idx)));
		}
		function write_num_exp(fmt, val) {
			let o;
			let idx = fmt.indexOf("E") - fmt.indexOf(".") - 1;
			if (fmt.match(/^#+0.0E\+0$/)) {
				if (val === 0) return "0.0E+0";
				else if (val < 0) return "-" + write_num_exp(fmt, -val);
				let period = fmt.indexOf(".");
				if (period === -1) period = fmt.indexOf("E");
				let ee = Math.floor(Math.log(val) * Math.LOG10E) % period;
				if (ee < 0) ee += period;
				o = (val / Math.pow(10, ee)).toPrecision(idx + 1 + (period + ee) % period);
				if (o.indexOf("e") === -1) {
					const fakee = Math.floor(Math.log(val) * Math.LOG10E);
					if (o.indexOf(".") === -1) o = o.charAt(0) + "." + o.substr(1) + "E+" + (fakee - o.length + ee);
					else o += "E+" + (fakee - ee);
					while (o.substr(0, 2) === "0.") {
						o = o.charAt(0) + o.substr(2, period) + "." + o.substr(2 + period);
						o = o.replace(/^0+([1-9])/, "$1").replace(/^0+\./, "0.");
					}
					o = o.replace(/\+-/, "-");
				}
				o = o.replace(/^([+-]?)(\d*)\.(\d*)[Ee]/, function($$, $1, $2, $3) {
					return $1 + $2 + $3.substr(0, (period + ee) % period) + "." + $3.substr(ee) + "E";
				});
			} else o = val.toExponential(idx);
			if (fmt.match(/E\+00$/) && o.match(/e[+-]\d$/)) o = o.substr(0, o.length - 1) + "0" + o.charAt(o.length - 1);
			if (fmt.match(/E\-/) && o.match(/e\+/)) o = o.replace(/e\+/, "e");
			return o.replace("e", "E");
		}
		const frac1 = /# (\?+)( ?)\/( ?)(\d+)/;
		function write_num_f1(r, aval, sign) {
			const den = parseInt(r[4], 10), rr = Math.round(aval * den), base = Math.floor(rr / den);
			let myn = rr - base * den, myd = den;
			return sign + (base === 0 ? "" : "" + base) + " " + (myn === 0 ? fill(" ", r[1].length + 1 + r[4].length) : pad_(myn, r[1].length) + r[2] + "/" + r[3] + pad0(myd, r[4].length));
		}
		function write_num_f2(r, aval, sign) {
			return sign + (aval === 0 ? "" : "" + aval) + fill(" ", r[1].length + 2 + r[4].length);
		}
		const dec1 = /^#*0*\.([0#]+)/;
		const closeparen = /\).*[0#]/;
		const phone = /\(###\) ###\\?-####/;
		function hashq(str) {
			let o = "", cc;
			for (let i = 0; i !== str.length; ++i) switch (cc = str.charCodeAt(i)) {
				case 35: break;
				case 63:
					o += " ";
					break;
				case 48:
					o += "0";
					break;
				default: o += String.fromCharCode(cc);
			}
			return o;
		}
		function rnd(val, d) {
			const dd = Math.pow(10, d);
			return "" + Math.round(val * dd) / dd;
		}
		function dec(val, d) {
			if (d < ("" + Math.round((val - Math.floor(val)) * Math.pow(10, d))).length) return 0;
			return Math.round((val - Math.floor(val)) * Math.pow(10, d));
		}
		function carry(val, d) {
			if (d < ("" + Math.round((val - Math.floor(val)) * Math.pow(10, d))).length) return 1;
			return 0;
		}
		function flr(val) {
			if (val < 2147483647 && val > -2147483648) return "" + (val >= 0 ? val | 0 : val - 1 | 0);
			return "" + Math.floor(val);
		}
		function write_num_flt(type, fmt, val) {
			if (type.charCodeAt(0) === 40 && !fmt.match(closeparen)) {
				const ffmt = fmt.replace(/\( */, "").replace(/ \)/, "").replace(/\)/, "");
				if (val >= 0) return write_num_flt("n", ffmt, val);
				return "(" + write_num_flt("n", ffmt, -val) + ")";
			}
			if (fmt.charCodeAt(fmt.length - 1) === 44) return write_num_cm(type, fmt, val);
			if (fmt.indexOf("%") !== -1) return write_num_pct(type, fmt, val);
			if (fmt.indexOf("E") !== -1) return write_num_exp(fmt, val);
			if (fmt.charCodeAt(0) === 36) return "$" + write_num_flt(type, fmt.substr(fmt.charAt(1) == " " ? 2 : 1), val);
			let o;
			let r, ri, ff, aval = Math.abs(val), sign = val < 0 ? "-" : "";
			if (fmt.match(/^00+$/)) return sign + pad0r(aval, fmt.length);
			if (fmt.match(/^[#?]+$/)) {
				o = pad0r(val, 0);
				if (o === "0") o = "";
				return o.length > fmt.length ? o : hashq(fmt.substr(0, fmt.length - o.length)) + o;
			}
			if (r = fmt.match(frac1)) return write_num_f1(r, aval, sign);
			if (fmt.match(/^#+0+$/)) return sign + pad0r(aval, fmt.length - fmt.indexOf("0"));
			if (r = fmt.match(dec1)) {
				o = rnd(val, r[1].length).replace(/^([^\.]+)$/, "$1." + hashq(r[1])).replace(/\.$/, "." + hashq(r[1])).replace(/\.(\d*)$/, function($$, $1) {
					return "." + $1 + fill("0", hashq(r[1]).length - $1.length);
				});
				return fmt.indexOf("0.") !== -1 ? o : o.replace(/^0\./, ".");
			}
			fmt = fmt.replace(/^#+([0.])/, "$1");
			if (r = fmt.match(/^(0*)\.(#*)$/)) return sign + rnd(aval, r[2].length).replace(/\.(\d*[1-9])0*$/, ".$1").replace(/^(-?\d*)$/, "$1.").replace(/^0\./, r[1].length ? "0." : ".");
			if (r = fmt.match(/^#{1,3},##0(\.?)$/)) return sign + commaify(pad0r(aval, 0));
			if (r = fmt.match(/^#,##0\.([#0]*0)$/)) return val < 0 ? "-" + write_num_flt(type, fmt, -val) : commaify("" + (Math.floor(val) + carry(val, r[1].length))) + "." + pad0(dec(val, r[1].length), r[1].length);
			if (r = fmt.match(/^#,#*,#0/)) return write_num_flt(type, fmt.replace(/^#,#*,/, ""), val);
			if (r = fmt.match(/^([0#]+)(\\?-([0#]+))+$/)) {
				o = _strrev(write_num_flt(type, fmt.replace(/[\\-]/g, ""), val));
				ri = 0;
				return _strrev(_strrev(fmt.replace(/\\/g, "")).replace(/[0#]/g, function(x) {
					return ri < o.length ? o.charAt(ri++) : x === "0" ? "0" : "";
				}));
			}
			if (fmt.match(phone)) {
				o = write_num_flt(type, "##########", val);
				return "(" + o.substr(0, 3) + ") " + o.substr(3, 3) + "-" + o.substr(6);
			}
			let oa = "";
			if (r = fmt.match(/^([#0?]+)( ?)\/( ?)([#0?]+)/)) {
				ri = Math.min(r[4].length, 7);
				ff = frac(aval, Math.pow(10, ri) - 1, false);
				o = "" + sign;
				oa = write_num("n", r[1], ff[1]);
				if (oa.charAt(oa.length - 1) === " ") oa = oa.substr(0, oa.length - 1) + "0";
				o += oa + r[2] + "/" + r[3];
				oa = rpad_(ff[2], ri);
				if (oa.length < r[4].length) oa = hashq(r[4].substr(r[4].length - oa.length)) + oa;
				o += oa;
				return o;
			}
			if (r = fmt.match(/^# ([#0?]+)( ?)\/( ?)([#0?]+)/)) {
				ri = Math.min(Math.max(r[1].length, r[4].length), 7);
				ff = frac(aval, Math.pow(10, ri) - 1, true);
				return sign + (ff[0] || (ff[1] ? "" : "0")) + " " + (ff[1] ? pad_(ff[1], ri) + r[2] + "/" + r[3] + rpad_(ff[2], ri) : fill(" ", 2 * ri + 1 + r[2].length + r[3].length));
			}
			if (r = fmt.match(/^[#0?]+$/)) {
				o = pad0r(val, 0);
				if (fmt.length <= o.length) return o;
				return hashq(fmt.substr(0, fmt.length - o.length)) + o;
			}
			if (r = fmt.match(/^([#0?]+)\.([#0]+)$/)) {
				o = "" + val.toFixed(Math.min(r[2].length, 10)).replace(/([^0])0+$/, "$1");
				ri = o.indexOf(".");
				const lres = fmt.indexOf(".") - ri, rres = fmt.length - o.length - lres;
				return hashq(fmt.substr(0, lres) + o + fmt.substr(fmt.length - rres));
			}
			if (r = fmt.match(/^00,000\.([#0]*0)$/)) {
				ri = dec(val, r[1].length);
				return val < 0 ? "-" + write_num_flt(type, fmt, -val) : commaify(flr(val)).replace(/^\d,\d{3}$/, "0$&").replace(/^\d*$/, function($$) {
					return "00," + ($$.length < 3 ? pad0(0, 3 - $$.length) : "") + $$;
				}) + "." + pad0(ri, r[1].length);
			}
			switch (fmt) {
				case "###,##0.00": return write_num_flt(type, "#,##0.00", val);
				case "###,###":
				case "##,###":
				case "#,###":
					const x = commaify(pad0r(aval, 0));
					return x !== "0" ? sign + x : "";
				case "###,###.00": return write_num_flt(type, "###,##0.00", val).replace(/^0\./, ".");
				case "#,###.00": return write_num_flt(type, "#,##0.00", val).replace(/^0\./, ".");
			}
			throw new Error("unsupported format |" + fmt + "|");
		}
		function write_num_cm2(type, fmt, val) {
			let idx = fmt.length - 1;
			while (fmt.charCodeAt(idx - 1) === 44) --idx;
			return write_num(type, fmt.substr(0, idx), val / Math.pow(10, 3 * (fmt.length - idx)));
		}
		function write_num_pct2(type, fmt, val) {
			const sfmt = fmt.replace(pct1, ""), mul = fmt.length - sfmt.length;
			return write_num(type, sfmt, val * Math.pow(10, 2 * mul)) + fill("%", mul);
		}
		function write_num_exp2(fmt, val) {
			let o;
			let idx = fmt.indexOf("E") - fmt.indexOf(".") - 1;
			if (fmt.match(/^#+0.0E\+0$/)) {
				if (val === 0) return "0.0E+0";
				else if (val < 0) return "-" + write_num_exp2(fmt, -val);
				let period = fmt.indexOf(".");
				if (period === -1) period = fmt.indexOf("E");
				let ee = Math.floor(Math.log(val) * Math.LOG10E) % period;
				if (ee < 0) ee += period;
				o = (val / Math.pow(10, ee)).toPrecision(idx + 1 + (period + ee) % period);
				if (!o.match(/[Ee]/)) {
					const fakee = Math.floor(Math.log(val) * Math.LOG10E);
					if (o.indexOf(".") === -1) o = o.charAt(0) + "." + o.substr(1) + "E+" + (fakee - o.length + ee);
					else o += "E+" + (fakee - ee);
					o = o.replace(/\+-/, "-");
				}
				o = o.replace(/^([+-]?)(\d*)\.(\d*)[Ee]/, function($$, $1, $2, $3) {
					return $1 + $2 + $3.substr(0, (period + ee) % period) + "." + $3.substr(ee) + "E";
				});
			} else o = val.toExponential(idx);
			if (fmt.match(/E\+00$/) && o.match(/e[+-]\d$/)) o = o.substr(0, o.length - 1) + "0" + o.charAt(o.length - 1);
			if (fmt.match(/E\-/) && o.match(/e\+/)) o = o.replace(/e\+/, "e");
			return o.replace("e", "E");
		}
		function write_num_int(type, fmt, val) {
			if (type.charCodeAt(0) === 40 && !fmt.match(closeparen)) {
				const ffmt = fmt.replace(/\( */, "").replace(/ \)/, "").replace(/\)/, "");
				if (val >= 0) return write_num_int("n", ffmt, val);
				return "(" + write_num_int("n", ffmt, -val) + ")";
			}
			if (fmt.charCodeAt(fmt.length - 1) === 44) return write_num_cm2(type, fmt, val);
			if (fmt.indexOf("%") !== -1) return write_num_pct2(type, fmt, val);
			if (fmt.indexOf("E") !== -1) return write_num_exp2(fmt, val);
			if (fmt.charCodeAt(0) === 36) return "$" + write_num_int(type, fmt.substr(fmt.charAt(1) == " " ? 2 : 1), val);
			let o;
			let r, ri, ff, aval = Math.abs(val), sign = val < 0 ? "-" : "";
			if (fmt.match(/^00+$/)) return sign + pad0(aval, fmt.length);
			if (fmt.match(/^[#?]+$/)) {
				o = "" + val;
				if (val === 0) o = "";
				return o.length > fmt.length ? o : hashq(fmt.substr(0, fmt.length - o.length)) + o;
			}
			if (r = fmt.match(frac1)) return write_num_f2(r, aval, sign);
			if (fmt.match(/^#+0+$/)) return sign + pad0(aval, fmt.length - fmt.indexOf("0"));
			if (r = fmt.match(dec1)) {
				o = ("" + val).replace(/^([^\.]+)$/, "$1." + hashq(r[1])).replace(/\.$/, "." + hashq(r[1]));
				o = o.replace(/\.(\d*)$/, function($$, $1) {
					return "." + $1 + fill("0", hashq(r[1]).length - $1.length);
				});
				return fmt.indexOf("0.") !== -1 ? o : o.replace(/^0\./, ".");
			}
			fmt = fmt.replace(/^#+([0.])/, "$1");
			if (r = fmt.match(/^(0*)\.(#*)$/)) return sign + ("" + aval).replace(/\.(\d*[1-9])0*$/, ".$1").replace(/^(-?\d*)$/, "$1.").replace(/^0\./, r[1].length ? "0." : ".");
			if (r = fmt.match(/^#{1,3},##0(\.?)$/)) return sign + commaify("" + aval);
			if (r = fmt.match(/^#,##0\.([#0]*0)$/)) return val < 0 ? "-" + write_num_int(type, fmt, -val) : commaify("" + val) + "." + fill("0", r[1].length);
			if (r = fmt.match(/^#,#*,#0/)) return write_num_int(type, fmt.replace(/^#,#*,/, ""), val);
			if (r = fmt.match(/^([0#]+)(\\?-([0#]+))+$/)) {
				o = _strrev(write_num_int(type, fmt.replace(/[\\-]/g, ""), val));
				ri = 0;
				return _strrev(_strrev(fmt.replace(/\\/g, "")).replace(/[0#]/g, function(x) {
					return ri < o.length ? o.charAt(ri++) : x === "0" ? "0" : "";
				}));
			}
			if (fmt.match(phone)) {
				o = write_num_int(type, "##########", val);
				return "(" + o.substr(0, 3) + ") " + o.substr(3, 3) + "-" + o.substr(6);
			}
			let oa = "";
			if (r = fmt.match(/^([#0?]+)( ?)\/( ?)([#0?]+)/)) {
				ri = Math.min(r[4].length, 7);
				ff = frac(aval, Math.pow(10, ri) - 1, false);
				o = "" + sign;
				oa = write_num("n", r[1], ff[1]);
				if (oa.charAt(oa.length - 1) == " ") oa = oa.substr(0, oa.length - 1) + "0";
				o += oa + r[2] + "/" + r[3];
				oa = rpad_(ff[2], ri);
				if (oa.length < r[4].length) oa = hashq(r[4].substr(r[4].length - oa.length)) + oa;
				o += oa;
				return o;
			}
			if (r = fmt.match(/^# ([#0?]+)( ?)\/( ?)([#0?]+)/)) {
				ri = Math.min(Math.max(r[1].length, r[4].length), 7);
				ff = frac(aval, Math.pow(10, ri) - 1, true);
				return sign + (ff[0] || (ff[1] ? "" : "0")) + " " + (ff[1] ? pad_(ff[1], ri) + r[2] + "/" + r[3] + rpad_(ff[2], ri) : fill(" ", 2 * ri + 1 + r[2].length + r[3].length));
			}
			if (r = fmt.match(/^[#0?]+$/)) {
				o = "" + val;
				if (fmt.length <= o.length) return o;
				return hashq(fmt.substr(0, fmt.length - o.length)) + o;
			}
			if (r = fmt.match(/^([#0]+)\.([#0]+)$/)) {
				o = "" + val.toFixed(Math.min(r[2].length, 10)).replace(/([^0])0+$/, "$1");
				ri = o.indexOf(".");
				let lres = fmt.indexOf(".") - ri, rres = fmt.length - o.length - lres;
				return hashq(fmt.substr(0, lres) + o + fmt.substr(fmt.length - rres));
			}
			if (r = fmt.match(/^00,000\.([#0]*0)$/)) return val < 0 ? "-" + write_num_int(type, fmt, -val) : commaify("" + val).replace(/^\d,\d{3}$/, "0$&").replace(/^\d*$/, function($$) {
				return "00," + ($$.length < 3 ? pad0(0, 3 - $$.length) : "") + $$;
			}) + "." + pad0(0, r[1].length);
			switch (fmt) {
				case "###,###":
				case "##,###":
				case "#,###":
					const x = commaify("" + aval);
					return x !== "0" ? sign + x : "";
				default: if (fmt.match(/\.[0#?]*$/)) return write_num_int(type, fmt.slice(0, fmt.lastIndexOf(".")), val) + hashq(fmt.slice(fmt.lastIndexOf(".")));
			}
			throw new Error("unsupported format |" + fmt + "|");
		}
		return function write_num(type, fmt, val) {
			return (val | 0) === val ? write_num_int(type, fmt, val) : write_num_flt(type, fmt, val);
		};
	})();
	function split_fmt(fmt) {
		const out = [];
		let in_str = false, j = 0;
		for (let i = 0; i < fmt.length; ++i) switch (fmt.charCodeAt(i)) {
			case 34:
				in_str = !in_str;
				break;
			case 95:
			case 42:
			case 92:
				++i;
				break;
			case 59:
				out[out.length] = fmt.substr(j, i - j);
				j = i + 1;
		}
		out[out.length] = fmt.substr(j);
		if (in_str === true) throw new Error("Format |" + fmt + "| unterminated string ");
		return out;
	}
	SSF._split = split_fmt;
	var abstime = /\[[HhMmSs]*\]/;
	function fmt_is_date(fmt) {
		let i = 0, c = "", o = "";
		while (i < fmt.length) switch (c = fmt.charAt(i)) {
			case "G":
				if (isgeneral(fmt, i)) i += 6;
				i++;
				break;
			case "\"":
				for (; fmt.charCodeAt(++i) !== 34 && i < fmt.length;) ++i;
				++i;
				break;
			case "\\":
				i += 2;
				break;
			case "_":
				i += 2;
				break;
			case "@":
				++i;
				break;
			case "B":
			case "b": if (fmt.charAt(i + 1) === "1" || fmt.charAt(i + 1) === "2") return true;
			case "M":
			case "D":
			case "Y":
			case "H":
			case "S":
			case "E":
			case "m":
			case "d":
			case "y":
			case "h":
			case "s":
			case "e":
			case "g": return true;
			case "A":
			case "a":
				if (fmt.substr(i, 3).toUpperCase() === "A/P") return true;
				if (fmt.substr(i, 5).toUpperCase() === "AM/PM") return true;
				++i;
				break;
			case "[":
				o = c;
				while (fmt.charAt(i++) !== "]" && i < fmt.length) o += fmt.charAt(i);
				if (o.match(abstime)) return true;
				break;
			case ".":
			case "0":
			case "#":
				while (i < fmt.length && ("0#?.,E+-%".indexOf(c = fmt.charAt(++i)) > -1 || c == "\\" && fmt.charAt(i + 1) == "-" && "0#".indexOf(fmt.charAt(i + 2)) > -1));
				break;
			case "?":
				while (fmt.charAt(++i) === c);
				break;
			case "*":
				++i;
				if (fmt.charAt(i) === " " || fmt.charAt(i) === "*") ++i;
				break;
			case "(":
			case ")":
				++i;
				break;
			case "1":
			case "2":
			case "3":
			case "4":
			case "5":
			case "6":
			case "7":
			case "8":
			case "9":
				while (i < fmt.length && "0123456789".indexOf(fmt.charAt(++i)) > -1);
				break;
			case " ":
				++i;
				break;
			default: ++i;
		}
		return false;
	}
	SSF.is_date = fmt_is_date;
	function eval_fmt(fmt, v, opts, flen) {
		let out = [], o = "", i = 0, c = "", lst = "t", dt, j, cc;
		let hr = "H";
		while (i < fmt.length) switch (c = fmt.charAt(i)) {
			case "G":
				if (!isgeneral(fmt, i)) throw new Error("unrecognized character " + c + " in " + fmt);
				out[out.length] = {
					t: "G",
					v: "General"
				};
				i += 7;
				break;
			case "\"":
				for (o = ""; (cc = fmt.charCodeAt(++i)) !== 34 && i < fmt.length;) o += String.fromCharCode(cc);
				out[out.length] = {
					t: "t",
					v: o
				};
				++i;
				break;
			case "\\":
				const w = fmt.charAt(++i), t = w === "(" || w === ")" ? w : "t";
				out[out.length] = {
					t,
					v: w
				};
				++i;
				break;
			case "_":
				out[out.length] = {
					t: "t",
					v: " "
				};
				i += 2;
				break;
			case "@":
				out[out.length] = {
					t: "T",
					v
				};
				++i;
				break;
			case "B":
			case "b": if (fmt.charAt(i + 1) === "1" || fmt.charAt(i + 1) === "2") {
				if (dt == null) {
					dt = parse_date_code(v, opts, fmt.charAt(i + 1) === "2");
					if (dt == null) return "";
				}
				out[out.length] = {
					t: "X",
					v: fmt.substr(i, 2)
				};
				lst = c;
				i += 2;
				break;
			}
			case "M":
			case "D":
			case "Y":
			case "H":
			case "S":
			case "E": c = c.toLowerCase();
			case "m":
			case "d":
			case "y":
			case "h":
			case "s":
			case "e":
			case "g":
				if (v < 0) return "";
				if (dt == null) {
					dt = parse_date_code(v, opts);
					if (dt == null) return "";
				}
				o = c;
				while (++i < fmt.length && fmt.charAt(i).toLowerCase() === c) o += c;
				if (c === "m" && lst.toLowerCase() === "h") c = "M";
				if (c === "h") c = hr;
				out[out.length] = {
					t: c,
					v: o
				};
				lst = c;
				break;
			case "A":
			case "a":
				const q = {
					t: c,
					v: c
				};
				if (dt == null) dt = parse_date_code(v, opts);
				if (fmt.substr(i, 3).toUpperCase() === "A/P") {
					if (dt != null) q.v = dt.H >= 12 ? "P" : "A";
					q.t = "T";
					hr = "h";
					i += 3;
				} else if (fmt.substr(i, 5).toUpperCase() === "AM/PM") {
					if (dt != null) q.v = dt.H >= 12 ? "PM" : "AM";
					q.t = "T";
					i += 5;
					hr = "h";
				} else {
					q.t = "t";
					++i;
				}
				if (dt == null && q.t === "T") return "";
				out[out.length] = q;
				lst = c;
				break;
			case "[":
				o = c;
				while (fmt.charAt(i++) !== "]" && i < fmt.length) o += fmt.charAt(i);
				if (o.slice(-1) !== "]") throw "unterminated \"[\" block: |" + o + "|";
				if (o.match(abstime)) {
					if (dt == null) {
						dt = parse_date_code(v, opts);
						if (dt == null) return "";
					}
					out[out.length] = {
						t: "Z",
						v: o.toLowerCase()
					};
					lst = o.charAt(1);
				} else if (o.indexOf("$") > -1) {
					o = (o.match(/\$([^-\[\]]*)/) || [])[1] || "$";
					if (!fmt_is_date(fmt)) out[out.length] = {
						t: "t",
						v: o
					};
				}
				break;
			case ".": if (dt != null) {
				o = c;
				while (++i < fmt.length && (c = fmt.charAt(i)) === "0") o += c;
				out[out.length] = {
					t: "s",
					v: o
				};
				break;
			}
			case "0":
			case "#":
				o = c;
				while (++i < fmt.length && "0#?.,E+-%".indexOf(c = fmt.charAt(i)) > -1 || c == "\\" && fmt.charAt(i + 1) == "-" && i < fmt.length - 2 && "0#".indexOf(fmt.charAt(i + 2)) > -1) o += c;
				out[out.length] = {
					t: "n",
					v: o
				};
				break;
			case "?":
				o = c;
				while (fmt.charAt(++i) === c) o += c;
				out[out.length] = {
					t: c,
					v: o
				};
				lst = c;
				break;
			case "*":
				++i;
				if (fmt.charAt(i) === " " || fmt.charAt(i) === "*") ++i;
				break;
			case "(":
			case ")":
				out[out.length] = {
					t: flen === 1 || typeof v === "number" && v < 0 ? "t" : c,
					v: c
				};
				++i;
				break;
			case "1":
			case "2":
			case "3":
			case "4":
			case "5":
			case "6":
			case "7":
			case "8":
			case "9":
				o = c;
				while (i < fmt.length && "0123456789".indexOf(fmt.charAt(++i)) > -1) o += fmt.charAt(i);
				out[out.length] = {
					t: "D",
					v: o
				};
				break;
			case " ":
				out[out.length] = {
					t: c,
					v: c
				};
				++i;
				break;
			default:
				if (",$-+/():!^&'~{}<>=€acfijklopqrtuvwxzP".indexOf(c) === -1) throw new Error("unrecognized character " + c + " in " + fmt);
				out[out.length] = {
					t: "t",
					v: c
				};
				++i;
		}
		let bt = 0, ss0 = 0, ssm;
		for (i = out.length - 1, lst = "t"; i >= 0; --i) switch (out[i].t) {
			case "h":
			case "H":
				out[i].t = hr;
				lst = "h";
				if (bt < 1) bt = 1;
				break;
			case "s":
				if (ssm = out[i].v.match(/\.0+$/)) ss0 = Math.max(ss0, ssm[0].length - 1);
				if (bt < 3) bt = 3;
			case "d":
			case "y":
			case "M":
			case "e":
				lst = out[i].t;
				break;
			case "m":
				if (lst === "s") {
					out[i].t = "M";
					if (bt < 2) bt = 2;
				}
				break;
			case "X": break;
			case "Z":
				if (bt < 1 && out[i].v.match(/[Hh]/)) bt = 1;
				if (bt < 2 && out[i].v.match(/[Mm]/)) bt = 2;
				if (bt < 3 && out[i].v.match(/[Ss]/)) bt = 3;
		}
		switch (bt) {
			case 0: break;
			case 1:
				if (dt.u >= .5) {
					dt.u = 0;
					++dt.S;
				}
				if (dt.S >= 60) {
					dt.S = 0;
					++dt.M;
				}
				if (dt.M >= 60) {
					dt.M = 0;
					++dt.H;
				}
				break;
			case 2:
				if (dt.u >= .5) {
					dt.u = 0;
					++dt.S;
				}
				if (dt.S >= 60) {
					dt.S = 0;
					++dt.M;
				}
		}
		let nstr = "", jj;
		for (i = 0; i < out.length; ++i) switch (out[i].t) {
			case "t":
			case "T":
			case " ":
			case "D": break;
			case "X":
				out[i].v = "";
				out[i].t = ";";
				break;
			case "d":
			case "m":
			case "y":
			case "h":
			case "H":
			case "M":
			case "s":
			case "e":
			case "b":
			case "Z":
				out[i].v = write_date(out[i].t.charCodeAt(0), out[i].v, dt, ss0);
				out[i].t = "t";
				break;
			case "n":
			case "(":
			case "?":
				jj = i + 1;
				while (out[jj] != null && ((c = out[jj].t) === "?" || c === "D" || (c === " " || c === "t") && out[jj + 1] != null && (out[jj + 1].t === "?" || out[jj + 1].t === "t" && out[jj + 1].v === "/") || out[i].t === "(" && (c === " " || c === "n" || c === ")") || c === "t" && (out[jj].v === "/" || out[jj].v === " " && out[jj + 1] != null && out[jj + 1].t === "?"))) {
					out[i].v += out[jj].v;
					out[jj] = {
						v: "",
						t: ";"
					};
					++jj;
				}
				nstr += out[i].v;
				i = jj - 1;
				break;
			case "G":
				out[i].t = "t";
				out[i].v = general_fmt(v, opts);
		}
		let vv = "", myv, ostr;
		if (nstr.length > 0) {
			if (nstr.charCodeAt(0) === 40) {
				myv = v < 0 && nstr.charCodeAt(0) === 45 ? -v : v;
				ostr = write_num("(", nstr, myv);
			} else {
				myv = v < 0 && flen > 1 ? -v : v;
				ostr = write_num("n", nstr, myv);
				if (myv < 0 && out[0] && out[0].t === "t") {
					ostr = ostr.substr(1);
					out[0].v = "-" + out[0].v;
				}
			}
			jj = ostr.length - 1;
			let decpt = out.length;
			for (i = 0; i < out.length; ++i) if (out[i] != null && out[i].t !== "t" && out[i].v.indexOf(".") > -1) {
				decpt = i;
				break;
			}
			let lasti = out.length;
			if (decpt === out.length && ostr.indexOf("E") === -1) {
				for (i = out.length - 1; i >= 0; --i) {
					if (out[i] == null || "n?(".indexOf(out[i].t) === -1) continue;
					if (jj >= out[i].v.length - 1) {
						jj -= out[i].v.length;
						out[i].v = ostr.substr(jj + 1, out[i].v.length);
					} else if (jj < 0) out[i].v = "";
					else {
						out[i].v = ostr.substr(0, jj + 1);
						jj = -1;
					}
					out[i].t = "t";
					lasti = i;
				}
				if (jj >= 0 && lasti < out.length) out[lasti].v = ostr.substr(0, jj + 1) + out[lasti].v;
			} else if (decpt !== out.length && ostr.indexOf("E") === -1) {
				jj = ostr.indexOf(".") - 1;
				for (i = decpt; i >= 0; --i) {
					if (out[i] == null || "n?(".indexOf(out[i].t) === -1) continue;
					j = out[i].v.indexOf(".") > -1 && i === decpt ? out[i].v.indexOf(".") - 1 : out[i].v.length - 1;
					vv = out[i].v.substr(j + 1);
					for (; j >= 0; --j) if (jj >= 0 && (out[i].v.charAt(j) === "0" || out[i].v.charAt(j) === "#")) vv = ostr.charAt(jj--) + vv;
					out[i].v = vv;
					out[i].t = "t";
					lasti = i;
				}
				if (jj >= 0 && lasti < out.length) out[lasti].v = ostr.substr(0, jj + 1) + out[lasti].v;
				jj = ostr.indexOf(".") + 1;
				for (i = decpt; i < out.length; ++i) {
					if (out[i] == null || "n?(".indexOf(out[i].t) === -1 && i !== decpt) continue;
					j = out[i].v.indexOf(".") > -1 && i === decpt ? out[i].v.indexOf(".") + 1 : 0;
					vv = out[i].v.substr(0, j);
					for (; j < out[i].v.length; ++j) if (jj < ostr.length) vv += ostr.charAt(jj++);
					out[i].v = vv;
					out[i].t = "t";
					lasti = i;
				}
			}
		}
		for (i = 0; i < out.length; ++i) if (out[i] != null && "n(?".indexOf(out[i].t) > -1) {
			myv = flen > 1 && v < 0 && i > 0 && out[i - 1].v === "-" ? -v : v;
			out[i].v = write_num(out[i].t, out[i].v, myv);
			out[i].t = "t";
		}
		let retval = "";
		for (i = 0; i !== out.length; ++i) if (out[i] != null) retval += out[i].v;
		return retval;
	}
	SSF._eval = eval_fmt;
	var cfregex = /\[[=<>]/;
	var cfregex2 = /\[([=<>]*)(-?\d+\.?\d*)\]/;
	function chkcond(v, rr) {
		if (rr == null) return false;
		const thresh = parseFloat(rr[2]);
		switch (rr[1]) {
			case "=":
				if (v === thresh) return true;
				break;
			case ">":
				if (v > thresh) return true;
				break;
			case "<":
				if (v < thresh) return true;
				break;
			case "<>":
				if (v !== thresh) return true;
				break;
			case ">=":
				if (v >= thresh) return true;
				break;
			case "<=": if (v <= thresh) return true;
		}
		return false;
	}
	function choose_fmt(f, v) {
		let fmt = split_fmt(f);
		let l = fmt.length, lat = fmt[l - 1].indexOf("@");
		if (l < 4 && lat > -1) --l;
		if (fmt.length > 4) throw new Error("cannot find right format for |" + fmt.join("|") + "|");
		if (typeof v !== "number") return [4, fmt.length === 4 || lat > -1 ? fmt[fmt.length - 1] : "@"];
		switch (fmt.length) {
			case 1:
				fmt = lat > -1 ? [
					"General",
					"General",
					"General",
					fmt[0]
				] : [
					fmt[0],
					fmt[0],
					fmt[0],
					"@"
				];
				break;
			case 2:
				fmt = lat > -1 ? [
					fmt[0],
					fmt[0],
					fmt[0],
					fmt[1]
				] : [
					fmt[0],
					fmt[1],
					fmt[0],
					"@"
				];
				break;
			case 3: fmt = lat > -1 ? [
				fmt[0],
				fmt[1],
				fmt[0],
				fmt[2]
			] : [
				fmt[0],
				fmt[1],
				fmt[2],
				"@"
			];
		}
		const ff = v > 0 ? fmt[0] : v < 0 ? fmt[1] : fmt[2];
		if (fmt[0].indexOf("[") === -1 && fmt[1].indexOf("[") === -1) return [l, ff];
		if (fmt[0].match(cfregex) != null || fmt[1].match(cfregex) != null) {
			const m1 = fmt[0].match(cfregex2);
			const m2 = fmt[1].match(cfregex2);
			return chkcond(v, m1) ? [l, fmt[0]] : chkcond(v, m2) ? [l, fmt[1]] : [l, fmt[m1 != null && m2 != null ? 2 : 1]];
		}
		return [l, ff];
	}
	function format(fmt, v, o) {
		if (o == null) o = {};
		let sfmt = "";
		switch (typeof fmt) {
			case "string":
				if (fmt === "m/d/yy" && o.dateNF) sfmt = o.dateNF;
				else sfmt = fmt;
				break;
			case "number": if (fmt === 14 && o.dateNF) sfmt = o.dateNF;
			else sfmt = (o.table != null ? o.table : table_fmt)[fmt];
		}
		if (isgeneral(sfmt, 0)) return general_fmt(v, o);
		if (v instanceof Date) v = datenum_local(v, o.date1904);
		const f = choose_fmt(sfmt, v);
		if (isgeneral(f[1])) return general_fmt(v, o);
		if (v === true) v = "TRUE";
		else if (v === false) v = "FALSE";
		else if (v === "" || v == null) return "";
		return eval_fmt(f[1], v, o, f[0]);
	}
	function load_entry(fmt, idx) {
		if (typeof idx !== "number") {
			idx = +idx || -1;
			for (let i = 0; i < 392; ++i) {
				if (table_fmt[i] === void 0) {
					if (idx < 0) idx = i;
					continue;
				}
				if (table_fmt[i] === fmt) {
					idx = i;
					break;
				}
			}
			if (idx < 0) idx = 391;
		}
		table_fmt[idx] = fmt;
		return idx;
	}
	/**
	* Load format string
	* @param fmt - format
	* @param [idx] - index
	* @returns {number}
	*/
	SSF.load = load_entry;
	/**
	* The underlying object, mapping numeric keys to format strings.
	* return {{}}
	*/
	SSF._table = table_fmt;
	/**
	* Gets the internal format table (number to format mapping).
	* @return {{}}
	*/
	SSF.get_table = function get_table() {
		return table_fmt;
	};
	SSF.load_table = function load_table(tbl) {
		for (let i = 0; i !== 392; ++i) if (tbl[i] !== void 0) load_entry(tbl[i], i);
	};
	SSF.init_table = init_table;
	/**
	* Render value using format string or code.
	* If fmt is a string, it will be parsed and evaluated. If fmt is a number, the actual format will be the
	* corresponding entry in the internal format table. For a raw numeric format like 000, the value should be
	* passed as a string.
	*
	* Date arguments are interpreted in the local time of the JS client.
	*
	* @param {string|number} fmt - format
	* @param {any} v - values
	* @param {{date1904: boolean}|undefined} [o] - options
	* @returns {string|*|string|undefined}
	*/
	SSF.format = format;
	module.exports = SSF;
}));
//#endregion
//#region node_modules/bahttext/src/index.js
var require_src = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var defaultResult = "ศูนย์บาทถ้วน";
	var singleUnitStrs = [
		"",
		"หนึ่ง",
		"สอง",
		"สาม",
		"สี่",
		"ห้า",
		"หก",
		"เจ็ด",
		"แปด",
		"เก้า"
	];
	var placeNameStrs = [
		"",
		"สิบ",
		"ร้อย",
		"พัน",
		"หมื่น",
		"แสน",
		"ล้าน"
	];
	/**
	* @param {number[]} nums
	* @returns {string}
	*/
	function num2Word(nums) {
		let result = "";
		const len = nums.length;
		const maxLen = 7;
		if (len > maxLen) {
			const overflowIndex = len - maxLen + 1;
			const overflowNums = nums.slice(0, overflowIndex);
			const remainingNumbs = nums.slice(overflowIndex);
			return num2Word(overflowNums) + "ล้าน" + num2Word(remainingNumbs);
		} else for (let i = 0; i < len; i++) {
			const digit = nums[i];
			if (digit > 0) result += singleUnitStrs[digit] + placeNameStrs[len - i - 1];
		}
		return result;
	}
	/**
	* @param {string} str
	* @returns {string}
	*/
	function grammarFix(str) {
		let result = str;
		result = result.replace("หนึ่งสิบ", "สิบ");
		result = result.replace("สองสิบ", "ยี่สิบ");
		const neungLen = 5;
		if (result.length > neungLen && result.length - result.lastIndexOf("หนึ่ง") === neungLen) result = result.substr(0, result.length - neungLen) + "เอ็ด";
		return result;
	}
	/**
	* Combine baht and satang
	* and also adding unit
	*
	* @param {string} baht
	* @param {string} satang
	* @returns {string}
	*/
	function combine(baht, satang) {
		let result = "";
		if (baht === "" && satang === "") result = defaultResult;
		else if (baht !== "" && satang === "") result = baht + "บาทถ้วน";
		else if (baht === "" && satang !== "") result = satang + "สตางค์";
		else result = baht + "บาท" + satang + "สตางค์";
		return result;
	}
	/**
	* Change number to Thai pronunciation string
	*
	* @param {number} num
	* @returns {string}
	*/
	function bahttext(num) {
		let result = defaultResult;
		if (isNaN(num)) return result;
		if (num >= Number.MAX_SAFE_INTEGER) return result;
		/** @type {string} */
		const bahtStr = Math.floor(num).toString();
		/** @type {string} */
		const satangStr = Math.round(num % 1 * 100).toString();
		/** @type {number[]} */
		const bahtArr = Array.from(bahtStr).map(Number);
		/** @type {number[]} */
		const satangArr = Array.from(satangStr).map(Number);
		let baht = num2Word(bahtArr);
		let satang = num2Word(satangArr);
		baht = grammarFix(baht);
		satang = grammarFix(satang);
		result = combine(baht, satang);
		return result;
	}
	if (typeof module !== "undefined" && module.exports != null) module.exports = bahttext;
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/text.js
var require_text = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types, WildCard } = require_helpers();
	var H = FormulaHelpers;
	var ssf = require_ssf();
	var bahttext = require_src();
	var charsets = {
		latin: {
			halfRE: /[!-~]/g,
			fullRE: /[！-～]/g,
			delta: 65248
		},
		hangul1: {
			halfRE: /[ﾡ-ﾾ]/g,
			fullRE: /[ᆨ-ᇂ]/g,
			delta: -60921
		},
		hangul2: {
			halfRE: /[ￂ-ￜ]/g,
			fullRE: /[ᅡ-ᅵ]/g,
			delta: -61025
		},
		kana: {
			delta: 0,
			half: "｡｢｣､･ｦｧｨｩｪｫｬｭｮｯｰｱｲｳｴｵｶｷｸｹｺｻｼｽｾｿﾀﾁﾂﾃﾄﾅﾆﾇﾈﾉﾊﾋﾌﾍﾎﾏﾐﾑﾒﾓﾔﾕﾖﾗﾘﾙﾚﾛﾜﾝﾞﾟ",
			full: "。「」、・ヲァィゥェォャュョッーアイウエオカキクケコサシスセソタチツテトナニヌネノハヒフヘホマミムメモヤユヨラリルレロワン゛゜"
		},
		extras: {
			delta: 0,
			half: "¢£¬¯¦¥₩ |←↑→↓■°",
			full: "￠￡￢￣￤￥￦　￨￩￪￫￬￭￮"
		}
	};
	var toFull = (set) => (c) => set.delta ? String.fromCharCode(c.charCodeAt(0) + set.delta) : [...set.full][[...set.half].indexOf(c)];
	var toHalf = (set) => (c) => set.delta ? String.fromCharCode(c.charCodeAt(0) - set.delta) : [...set.half][[...set.full].indexOf(c)];
	var re = (set, way) => set[way + "RE"] || new RegExp("[" + set[way] + "]", "g");
	var sets = Object.keys(charsets).map((i) => charsets[i]);
	var toFullWidth = (str0) => sets.reduce((str, set) => str.replace(re(set, "half"), toFull(set)), str0);
	var toHalfWidth = (str0) => sets.reduce((str, set) => str.replace(re(set, "full"), toHalf(set)), str0);
	var TextFunctions = {
		ASC: (text) => {
			text = H.accept(text, Types.STRING);
			return toHalfWidth(text);
		},
		BAHTTEXT: (number) => {
			number = H.accept(number, Types.NUMBER);
			try {
				return bahttext(number);
			} catch (e) {
				throw Error(`Error in https://github.com/jojoee/bahttext \n${e.toString()}`);
			}
		},
		CHAR: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number > 255 || number < 1) throw FormulaError.VALUE;
			return String.fromCharCode(number);
		},
		CLEAN: (text) => {
			text = H.accept(text, Types.STRING);
			return text.replace(/[\x00-\x1F]/g, "");
		},
		CODE: (text) => {
			text = H.accept(text, Types.STRING);
			if (text.length === 0) throw FormulaError.VALUE;
			return text.charCodeAt(0);
		},
		CONCAT: (...params) => {
			let text = "";
			H.flattenParams(params, Types.STRING, false, (item) => {
				item = H.accept(item, Types.STRING);
				text += item;
			});
			return text;
		},
		CONCATENATE: (...params) => {
			let text = "";
			if (params.length === 0) throw Error("CONCATENATE need at least one argument.");
			params.forEach((param) => {
				param = H.accept(param, Types.STRING);
				text += param;
			});
			return text;
		},
		DBCS: (text) => {
			text = H.accept(text, Types.STRING);
			return toFullWidth(text);
		},
		DOLLAR: (number, decimals) => {
			number = H.accept(number, Types.NUMBER);
			decimals = H.accept(decimals, Types.NUMBER, 2);
			const decimalString = Array(decimals).fill("0").join("");
			return ssf.format(`$#,##0.${decimalString}_);($#,##0.${decimalString})`, number).trim();
		},
		EXACT: (text1, text2) => {
			text1 = H.accept(text1, [Types.STRING]);
			text2 = H.accept(text2, [Types.STRING]);
			return text1 === text2;
		},
		FIND: (findText, withinText, startNum) => {
			findText = H.accept(findText, Types.STRING);
			withinText = H.accept(withinText, Types.STRING);
			startNum = H.accept(startNum, Types.NUMBER, 1);
			if (startNum < 1 || startNum > withinText.length) throw FormulaError.VALUE;
			const res = withinText.indexOf(findText, startNum - 1);
			if (res === -1) throw FormulaError.VALUE;
			return res + 1;
		},
		FINDB: (...params) => {
			return TextFunctions.FIND(...params);
		},
		FIXED: (number, decimals, noCommas) => {
			number = H.accept(number, Types.NUMBER);
			decimals = H.accept(decimals, Types.NUMBER, 2);
			noCommas = H.accept(noCommas, Types.BOOLEAN, false);
			const decimalString = Array(decimals).fill("0").join("");
			const comma = noCommas ? "" : "#,";
			return ssf.format(`${comma}##0.${decimalString}_);(${comma}##0.${decimalString})`, number).trim();
		},
		LEFT: (text, numChars) => {
			text = H.accept(text, Types.STRING);
			numChars = H.accept(numChars, Types.NUMBER, 1);
			if (numChars < 0) throw FormulaError.VALUE;
			if (numChars > text.length) return text;
			return text.slice(0, numChars);
		},
		LEFTB: (...params) => {
			return TextFunctions.LEFT(...params);
		},
		LEN: (text) => {
			text = H.accept(text, Types.STRING);
			return text.length;
		},
		LENB: (...params) => {
			return TextFunctions.LEN(...params);
		},
		LOWER: (text) => {
			text = H.accept(text, Types.STRING);
			return text.toLowerCase();
		},
		MID: (text, startNum, numChars) => {
			text = H.accept(text, Types.STRING);
			startNum = H.accept(startNum, Types.NUMBER);
			numChars = H.accept(numChars, Types.NUMBER);
			if (startNum > text.length) return "";
			if (startNum < 1 || numChars < 1) throw FormulaError.VALUE;
			return text.slice(startNum - 1, startNum + numChars - 1);
		},
		MIDB: (...params) => {
			return TextFunctions.MID(...params);
		},
		NUMBERVALUE: (text, decimalSeparator, groupSeparator) => {
			text = H.accept(text, Types.STRING);
			decimalSeparator = H.accept(decimalSeparator, Types.STRING, ".");
			groupSeparator = H.accept(groupSeparator, Types.STRING, ",");
			if (text.length === 0) return 0;
			if (decimalSeparator.length === 0 || groupSeparator.length === 0) throw FormulaError.VALUE;
			decimalSeparator = decimalSeparator[0];
			groupSeparator = groupSeparator[0];
			if (decimalSeparator === groupSeparator || text.indexOf(decimalSeparator) < text.lastIndexOf(groupSeparator)) throw FormulaError.VALUE;
			const res = text.replace(groupSeparator, "").replace(decimalSeparator, ".").replace(/[^\-0-9.%()]/g, "").match(/([(-]*)([0-9]*[.]*[0-9]+)([)]?)([%]*)/);
			if (!res) throw FormulaError.VALUE;
			const leftParenOrMinus = res[1].length, rightParen = res[3].length, percent = res[4].length;
			let number = Number(res[2]);
			if (leftParenOrMinus > 1 || leftParenOrMinus && !rightParen || !leftParenOrMinus && rightParen || isNaN(number)) throw FormulaError.VALUE;
			number = number / 100 ** percent;
			return leftParenOrMinus ? -number : number;
		},
		PHONETIC: () => {},
		PROPER: (text) => {
			text = H.accept(text, [Types.STRING]);
			text = text.toLowerCase();
			text = text.charAt(0).toUpperCase() + text.slice(1);
			return text.replace(/(?:[^a-zA-Z])([a-zA-Z])/g, (letter) => letter.toUpperCase());
		},
		REPLACE: (old_text, start_num, num_chars, new_text) => {
			old_text = H.accept(old_text, [Types.STRING]);
			start_num = H.accept(start_num, [Types.NUMBER]);
			num_chars = H.accept(num_chars, [Types.NUMBER]);
			new_text = H.accept(new_text, [Types.STRING]);
			let arr = old_text.split("");
			arr.splice(start_num - 1, num_chars, new_text);
			return arr.join("");
		},
		REPLACEB: (...params) => {
			return TextFunctions.REPLACE(...params);
		},
		REPT: (text, number_times) => {
			text = H.accept(text, Types.STRING);
			number_times = H.accept(number_times, Types.NUMBER);
			let str = "";
			for (let i = 0; i < number_times; i++) str += text;
			return str;
		},
		RIGHT: (text, numChars) => {
			text = H.accept(text, Types.STRING);
			numChars = H.accept(numChars, Types.NUMBER, 1);
			if (numChars < 0) throw FormulaError.VALUE;
			const len = text.length;
			if (numChars > len) return text;
			return text.slice(len - numChars);
		},
		RIGHTB: (...params) => {
			return TextFunctions.RIGHT(...params);
		},
		SEARCH: (findText, withinText, startNum) => {
			findText = H.accept(findText, Types.STRING);
			withinText = H.accept(withinText, Types.STRING);
			startNum = H.accept(startNum, Types.NUMBER, 1);
			if (startNum < 1 || startNum > withinText.length) throw FormulaError.VALUE;
			let findTextRegex = WildCard.isWildCard(findText) ? WildCard.toRegex(findText, "i") : findText;
			const res = withinText.slice(startNum - 1).search(findTextRegex);
			if (res === -1) throw FormulaError.VALUE;
			return res + startNum;
		},
		SEARCHB: (...params) => {
			return TextFunctions.SEARCH(...params);
		},
		SUBSTITUTE: (...params) => {},
		T: (value) => {
			value = H.accept(value);
			if (typeof value === "string") return value;
			return "";
		},
		TEXT: (value, formatText) => {
			value = H.accept(value, Types.NUMBER);
			formatText = H.accept(formatText, Types.STRING);
			try {
				return ssf.format(formatText, value);
			} catch (e) {
				console.error(e);
				throw FormulaError.VALUE;
			}
		},
		TEXTJOIN: (...params) => {},
		TRIM: (text) => {
			text = H.accept(text, [Types.STRING]);
			return text.replace(/^\s+|\s+$/g, "");
		},
		UNICHAR: (number) => {
			number = H.accept(number, [Types.NUMBER]);
			if (number <= 0) throw FormulaError.VALUE;
			return String.fromCharCode(number);
		},
		UNICODE: (text) => {
			return TextFunctions.CODE(text);
		}
	};
	module.exports = TextFunctions;
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/operators.js
var require_operators = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers } = require_helpers();
	var Prefix = { unaryOp: (prefixes, value, isArray) => {
		let sign = 1;
		prefixes.forEach((prefix) => {
			if (prefix === "+") {} else if (prefix === "-") sign = -sign;
			else throw new Error(`Unrecognized prefix: ${prefix}`);
		});
		if (value == null) value = 0;
		if (sign === 1) return value;
		try {
			value = FormulaHelpers.acceptNumber(value, isArray);
		} catch (e) {
			if (e instanceof FormulaError) {
				if (Array.isArray(value)) value = value[0][0];
			} else throw e;
		}
		if (typeof value === "number" && isNaN(value)) return FormulaError.VALUE;
		return -value;
	} };
	var Postfix = { percentOp: (value, postfix, isArray) => {
		try {
			value = FormulaHelpers.acceptNumber(value, isArray);
		} catch (e) {
			if (e instanceof FormulaError) return e;
			throw e;
		}
		if (postfix === "%") return value / 100;
		throw new Error(`Unrecognized postfix: ${postfix}`);
	} };
	var type2Number = {
		"boolean": 3,
		"string": 2,
		"number": 1
	};
	module.exports = {
		Prefix,
		Postfix,
		Infix: {
			compareOp: (value1, infix, value2, isArray1, isArray2) => {
				if (value1 == null) value1 = 0;
				if (value2 == null) value2 = 0;
				if (isArray1) value1 = value1[0][0];
				if (isArray2) value2 = value2[0][0];
				const type1 = typeof value1, type2 = typeof value2;
				if (type1 === type2) switch (infix) {
					case "=": return value1 === value2;
					case ">": return value1 > value2;
					case "<": return value1 < value2;
					case "<>": return value1 !== value2;
					case "<=": return value1 <= value2;
					case ">=": return value1 >= value2;
				}
				else switch (infix) {
					case "=": return false;
					case ">": return type2Number[type1] > type2Number[type2];
					case "<": return type2Number[type1] < type2Number[type2];
					case "<>": return true;
					case "<=": return type2Number[type1] <= type2Number[type2];
					case ">=": return type2Number[type1] >= type2Number[type2];
				}
				throw Error("Infix.compareOp: Should not reach here.");
			},
			concatOp: (value1, infix, value2, isArray1, isArray2) => {
				if (value1 == null) value1 = "";
				if (value2 == null) value2 = "";
				if (isArray1) value1 = value1[0][0];
				if (isArray2) value2 = value2[0][0];
				const type1 = typeof value1, type2 = typeof value2;
				if (type1 === "boolean") value1 = value1 ? "TRUE" : "FALSE";
				if (type2 === "boolean") value2 = value2 ? "TRUE" : "FALSE";
				return "" + value1 + value2;
			},
			mathOp: (value1, infix, value2, isArray1, isArray2) => {
				if (value1 == null) value1 = 0;
				if (value2 == null) value2 = 0;
				try {
					value1 = FormulaHelpers.acceptNumber(value1, isArray1);
					value2 = FormulaHelpers.acceptNumber(value2, isArray2);
				} catch (e) {
					if (e instanceof FormulaError) return e;
					throw e;
				}
				switch (infix) {
					case "+": return value1 + value2;
					case "-": return value1 - value2;
					case "*": return value1 * value2;
					case "/":
						if (value2 === 0) return FormulaError.DIV0;
						return value1 / value2;
					case "^": return value1 ** value2;
				}
				throw Error("Infix.mathOp: Should not reach here.");
			}
		},
		Operators: {
			compareOp: [
				"<",
				">",
				"=",
				"<>",
				"<=",
				">="
			],
			concatOp: ["&"],
			mathOp: [
				"+",
				"-",
				"*",
				"/",
				"^"
			]
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/math.js
var require_math = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types, Factorials, Criteria } = require_helpers();
	var { Infix } = require_operators();
	var H = FormulaHelpers;
	var f = [];
	var fd = [];
	function factorial(n) {
		if (n <= 100) return Factorials[n];
		if (f[n] > 0) return f[n];
		return f[n] = factorial(n - 1) * n;
	}
	function factorialDouble(n) {
		if (n === 1 || n === 0) return 1;
		if (n === 2) return 2;
		if (fd[n] > 0) return fd[n];
		return fd[n] = factorialDouble(n - 2) * n;
	}
	var MathFunctions = {
		ABS: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.abs(number);
		},
		AGGREGATE: (functionNum, options, ref1, ...refs) => {},
		ARABIC: (text) => {
			text = H.accept(text, Types.STRING).toUpperCase();
			if (!/^M*(?:D?C{0,3}|C[MD])(?:L?X{0,3}|X[CL])(?:V?I{0,3}|I[XV])$/.test(text)) throw new FormulaError("#VALUE!", "Invalid roman numeral in ARABIC evaluation.");
			let r = 0;
			text.replace(/[MDLV]|C[MD]?|X[CL]?|I[XV]?/g, function(i) {
				r += {
					M: 1e3,
					CM: 900,
					D: 500,
					CD: 400,
					C: 100,
					XC: 90,
					L: 50,
					XL: 40,
					X: 10,
					IX: 9,
					V: 5,
					IV: 4,
					I: 1
				}[i];
			});
			return r;
		},
		BASE: (number, radix, minLength) => {
			number = H.accept(number, Types.NUMBER);
			if (number < 0 || number >= 2 ** 53) throw FormulaError.NUM;
			radix = H.accept(radix, Types.NUMBER);
			if (radix < 2 || radix > 36) throw FormulaError.NUM;
			minLength = H.accept(minLength, Types.NUMBER, 0);
			if (minLength < 0) throw FormulaError.NUM;
			const result = number.toString(radix).toUpperCase();
			return new Array(Math.max(minLength + 1 - result.length, 0)).join("0") + result;
		},
		CEILING: (number, significance) => {
			number = H.accept(number, Types.NUMBER);
			significance = H.accept(significance, Types.NUMBER);
			if (significance === 0) return 0;
			if (number / significance % 1 === 0) return number;
			const absSignificance = Math.abs(significance);
			const times = Math.floor(Math.abs(number) / absSignificance);
			if (number < 0) return significance < 0 ? -absSignificance * (times + 1) : -absSignificance * times;
			else return (times + 1) * absSignificance;
		},
		"CEILING.MATH": (number, significance, mode) => {
			number = H.accept(number, Types.NUMBER);
			significance = H.accept(significance, Types.NUMBER, number > 0 ? 1 : -1);
			mode = H.accept(mode, Types.NUMBER, 0);
			if (number >= 0) return MathFunctions.CEILING(number, significance);
			const offset = mode ? significance : 0;
			return MathFunctions.CEILING(number, significance) - offset;
		},
		"CEILING.PRECISE": (number, significance) => {
			number = H.accept(number, Types.NUMBER);
			significance = H.accept(significance, Types.NUMBER, 1);
			return MathFunctions.CEILING(number, Math.abs(significance));
		},
		COMBIN: (number, numberChosen) => {
			number = H.accept(number, Types.NUMBER);
			numberChosen = H.accept(numberChosen, Types.NUMBER);
			if (number < 0 || numberChosen < 0 || number < numberChosen) throw FormulaError.NUM;
			return MathFunctions.FACT(number) / MathFunctions.FACT(numberChosen) / MathFunctions.FACT(number - numberChosen);
		},
		COMBINA: (number, numberChosen) => {
			number = H.accept(number, Types.NUMBER);
			numberChosen = H.accept(numberChosen, Types.NUMBER);
			if ((number === 0 || number === 1) && numberChosen === 0) return 1;
			if (number < 0 || numberChosen < 0) throw FormulaError.NUM;
			return MathFunctions.COMBIN(number + numberChosen - 1, number - 1);
		},
		DECIMAL: (text, radix) => {
			text = H.accept(text, Types.STRING);
			radix = H.accept(radix, Types.NUMBER);
			radix = Math.trunc(radix);
			if (radix < 2 || radix > 36) throw FormulaError.NUM;
			const res = parseInt(text, radix);
			if (isNaN(res)) throw FormulaError.NUM;
			return res;
		},
		DEGREES: (radians) => {
			radians = H.accept(radians, Types.NUMBER);
			return radians * (180 / Math.PI);
		},
		EVEN: (number) => {
			return MathFunctions.CEILING(number, -2);
		},
		EXP: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.exp(number);
		},
		FACT: (number) => {
			number = H.accept(number, Types.NUMBER);
			number = Math.trunc(number);
			if (number > 170 || number < 0) throw FormulaError.NUM;
			if (number <= 100) return Factorials[number];
			return factorial(number);
		},
		FACTDOUBLE: (number) => {
			number = H.accept(number, Types.NUMBER);
			number = Math.trunc(number);
			if (number < -1) throw FormulaError.NUM;
			if (number === -1) return 1;
			return factorialDouble(number);
		},
		FLOOR: (number, significance) => {
			number = H.accept(number, Types.NUMBER);
			significance = H.accept(significance, Types.NUMBER);
			if (significance === 0) return 0;
			if (number > 0 && significance < 0) throw FormulaError.NUM;
			if (number / significance % 1 === 0) return number;
			const absSignificance = Math.abs(significance);
			const times = Math.floor(Math.abs(number) / absSignificance);
			if (number < 0) return significance < 0 ? -absSignificance * times : -absSignificance * (times + 1);
			else return times * absSignificance;
		},
		"FLOOR.MATH": (number, significance, mode) => {
			number = H.accept(number, Types.NUMBER);
			significance = H.accept(significance, Types.NUMBER, number > 0 ? 1 : -1);
			mode = H.accept(mode, Types.NUMBER, 0);
			if (mode === 0 || number >= 0) return MathFunctions.FLOOR(number, Math.abs(significance));
			return MathFunctions.FLOOR(number, significance) + significance;
		},
		"FLOOR.PRECISE": (number, significance) => {
			number = H.accept(number, Types.NUMBER);
			significance = H.accept(significance, Types.NUMBER, 1);
			return MathFunctions.FLOOR(number, Math.abs(significance));
		},
		GCD: (...params) => {
			const arr = [];
			H.flattenParams(params, null, false, (param) => {
				param = typeof param === "boolean" ? NaN : Number(param);
				if (!isNaN(param)) {
					if (param < 0 || param > 9007199254740990) throw FormulaError.NUM;
					arr.push(Math.trunc(param));
				} else throw FormulaError.VALUE;
			}, 0);
			let i, y, n = params.length, x = Math.abs(arr[0]);
			for (i = 1; i < n; i++) {
				y = Math.abs(arr[i]);
				while (x && y) x > y ? x %= y : y %= x;
				x += y;
			}
			return x;
		},
		INT: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.floor(number);
		},
		"ISO.CEILING": (...params) => {
			return MathFunctions["CEILING.PRECISE"](...params);
		},
		LCM: (...params) => {
			const arr = [];
			H.flattenParams(params, null, false, (param) => {
				param = typeof param === "boolean" ? NaN : Number(param);
				if (!isNaN(param)) {
					if (param < 0 || param > 9007199254740990) throw FormulaError.NUM;
					arr.push(Math.trunc(param));
				} else throw FormulaError.VALUE;
			}, 1);
			let n = arr.length, a = Math.abs(arr[0]);
			for (let i = 1; i < n; i++) {
				let b = Math.abs(arr[i]), c = a;
				while (a && b) a > b ? a %= b : b %= a;
				a = Math.abs(c * arr[i]) / (a + b);
			}
			return a;
		},
		LN: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.log(number);
		},
		LOG: (number, base) => {
			number = H.accept(number, Types.NUMBER);
			base = H.accept(base, Types.NUMBER, 10);
			return Math.log(number) / Math.log(base);
		},
		LOG10: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.log10(number);
		},
		MDETERM: (array) => {
			array = H.accept(array, Types.ARRAY, void 0, false, true);
			if (array[0].length !== array.length) throw FormulaError.VALUE;
			const numRow = array.length, numCol = array[0].length;
			let det = 0, diagLeft, diagRight;
			if (numRow === 1) return array[0][0];
			else if (numRow === 2) return array[0][0] * array[1][1] - array[0][1] * array[1][0];
			for (let col = 0; col < numCol; col++) {
				diagLeft = array[0][col];
				diagRight = array[0][col];
				for (let row = 1; row < numRow; row++) {
					diagRight *= array[row][((col + row) % numCol + numCol) % numCol];
					diagLeft *= array[row][((col - row) % numCol + numCol) % numCol];
				}
				det += diagRight - diagLeft;
			}
			return det;
		},
		MINVERSE: (array) => {},
		MMULT: (array1, array2) => {
			array1 = H.accept(array1, Types.ARRAY, void 0, false, true);
			array2 = H.accept(array2, Types.ARRAY, void 0, false, true);
			const aNumRows = array1.length, aNumCols = array1[0].length, bNumRows = array2.length, bNumCols = array2[0].length, m = new Array(aNumRows);
			if (aNumCols !== bNumRows) throw FormulaError.VALUE;
			for (let r = 0; r < aNumRows; r++) {
				m[r] = new Array(bNumCols);
				for (let c = 0; c < bNumCols; c++) {
					m[r][c] = 0;
					for (let i = 0; i < aNumCols; i++) {
						const v1 = array1[r][i], v2 = array2[i][c];
						if (typeof v1 !== "number" || typeof v2 !== "number") throw FormulaError.VALUE;
						m[r][c] += array1[r][i] * array2[i][c];
					}
				}
			}
			return m;
		},
		MOD: (number, divisor) => {
			number = H.accept(number, Types.NUMBER);
			divisor = H.accept(divisor, Types.NUMBER);
			if (divisor === 0) throw FormulaError.DIV0;
			return number - divisor * MathFunctions.INT(number / divisor);
		},
		MROUND: (number, multiple) => {
			number = H.accept(number, Types.NUMBER);
			multiple = H.accept(multiple, Types.NUMBER);
			if (multiple === 0) return 0;
			if (number > 0 && multiple < 0 || number < 0 && multiple > 0) throw FormulaError.NUM;
			if (number / multiple % 1 === 0) return number;
			return Math.round(number / multiple) * multiple;
		},
		MULTINOMIAL: (...numbers) => {
			let numerator = 0, denominator = 1;
			H.flattenParams(numbers, Types.NUMBER, false, (number) => {
				if (number < 0) throw FormulaError.NUM;
				numerator += number;
				denominator *= factorial(number);
			});
			return factorial(numerator) / denominator;
		},
		MUNIT: (dimension) => {
			dimension = H.accept(dimension, Types.NUMBER);
			const matrix = [];
			for (let row = 0; row < dimension; row++) {
				const rowArr = [];
				for (let col = 0; col < dimension; col++) if (row === col) rowArr.push(1);
				else rowArr.push(0);
				matrix.push(rowArr);
			}
			return matrix;
		},
		ODD: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number === 0) return 1;
			let temp = Math.ceil(Math.abs(number));
			temp = temp & 1 ? temp : temp + 1;
			return number > 0 ? temp : -temp;
		},
		PI: () => {
			return Math.PI;
		},
		POWER: (number, power) => {
			number = H.accept(number, Types.NUMBER);
			power = H.accept(power, Types.NUMBER);
			return number ** power;
		},
		PRODUCT: (...numbers) => {
			let product = 1;
			H.flattenParams(numbers, null, true, (number, info) => {
				const parsedNumber = Number(number);
				if (info.isLiteral && !isNaN(parsedNumber)) product *= parsedNumber;
				else if (typeof number === "number") product *= number;
			}, 1);
			return product;
		},
		QUOTIENT: (numerator, denominator) => {
			numerator = H.accept(numerator, Types.NUMBER);
			denominator = H.accept(denominator, Types.NUMBER);
			return Math.trunc(numerator / denominator);
		},
		RADIANS: (degrees) => {
			degrees = H.accept(degrees, Types.NUMBER);
			return degrees / 180 * Math.PI;
		},
		RAND: () => {
			return Math.random();
		},
		RANDBETWEEN: (bottom, top) => {
			bottom = H.accept(bottom, Types.NUMBER);
			top = H.accept(top, Types.NUMBER);
			return Math.floor(Math.random() * (top - bottom + 1) + bottom);
		},
		ROMAN: (number, form) => {
			number = H.accept(number, Types.NUMBER);
			form = H.accept(form, Types.NUMBER, 0);
			if (form !== 0) throw Error("ROMAN: only allows form=0 (classic form).");
			const digits = String(number).split("");
			const key = [
				"",
				"C",
				"CC",
				"CCC",
				"CD",
				"D",
				"DC",
				"DCC",
				"DCCC",
				"CM",
				"",
				"X",
				"XX",
				"XXX",
				"XL",
				"L",
				"LX",
				"LXX",
				"LXXX",
				"XC",
				"",
				"I",
				"II",
				"III",
				"IV",
				"V",
				"VI",
				"VII",
				"VIII",
				"IX"
			];
			let roman = "", i = 3;
			while (i--) roman = (key[+digits.pop() + i * 10] || "") + roman;
			return new Array(+digits.join("") + 1).join("M") + roman;
		},
		ROUND: (number, digits) => {
			number = H.accept(number, Types.NUMBER);
			digits = H.accept(digits, Types.NUMBER);
			const multiplier = Math.pow(10, Math.abs(digits));
			const sign = number > 0 ? 1 : -1;
			if (digits > 0) return sign * Math.round(Math.abs(number) * multiplier) / multiplier;
			else if (digits === 0) return sign * Math.round(Math.abs(number));
			else return sign * Math.round(Math.abs(number) / multiplier) * multiplier;
		},
		ROUNDDOWN: (number, digits) => {
			number = H.accept(number, Types.NUMBER);
			digits = H.accept(digits, Types.NUMBER);
			const multiplier = Math.pow(10, Math.abs(digits));
			const sign = number > 0 ? 1 : -1;
			if (digits > 0) {
				const offset = 1 / multiplier * .5;
				return sign * Math.round((Math.abs(number) - offset) * multiplier) / multiplier;
			} else if (digits === 0) return sign * Math.round(Math.abs(number) - .5);
			else {
				const offset = multiplier * .5;
				return sign * Math.round((Math.abs(number) - offset) / multiplier) * multiplier;
			}
		},
		ROUNDUP: (number, digits) => {
			number = H.accept(number, Types.NUMBER);
			digits = H.accept(digits, Types.NUMBER);
			const multiplier = Math.pow(10, Math.abs(digits));
			const sign = number > 0 ? 1 : -1;
			if (digits > 0) {
				const offset = 1 / multiplier * .5;
				return sign * Math.round((Math.abs(number) + offset) * multiplier) / multiplier;
			} else if (digits === 0) return sign * Math.round(Math.abs(number) + .5);
			else {
				const offset = multiplier * .5;
				return sign * Math.round((Math.abs(number) + offset) / multiplier) * multiplier;
			}
		},
		SERIESSUM: (x, n, m, coefficients) => {
			x = H.accept(x, Types.NUMBER);
			n = H.accept(n, Types.NUMBER);
			m = H.accept(m, Types.NUMBER);
			let i = 0, result;
			H.flattenParams([coefficients], Types.NUMBER, false, (coefficient) => {
				if (typeof coefficient !== "number") throw FormulaError.VALUE;
				if (i === 0) result = coefficient * Math.pow(x, n);
				else result += coefficient * Math.pow(x, n + i * m);
				i++;
			});
			return result;
		},
		SIGN: (number) => {
			number = H.accept(number, Types.NUMBER);
			return number > 0 ? 1 : number === 0 ? 0 : -1;
		},
		SQRT: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number < 0) throw FormulaError.NUM;
			return Math.sqrt(number);
		},
		SQRTPI: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number < 0) throw FormulaError.NUM;
			return Math.sqrt(number * Math.PI);
		},
		SUBTOTAL: () => {},
		SUM: (...params) => {
			let result = 0;
			H.flattenParams(params, Types.NUMBER, true, (item, info) => {
				if (info.isLiteral) result += item;
				else if (typeof item === "number") result += item;
			});
			return result;
		},
		/**
		* This functions requires instance of {@link FormulaParser}.
		*/
		SUMIF: (context, range, criteria, sumRange) => {
			const ranges = H.retrieveRanges(context, range, sumRange);
			range = ranges[0];
			sumRange = ranges[1];
			criteria = H.retrieveArg(context, criteria);
			const isCriteriaArray = criteria.isArray;
			criteria = Criteria.parse(H.accept(criteria));
			let sum = 0;
			range.forEach((row, rowNum) => {
				row.forEach((value, colNum) => {
					const valueToAdd = sumRange[rowNum][colNum];
					if (typeof valueToAdd !== "number") return;
					if (criteria.op === "wc") {
						if (criteria.match === criteria.value.test(value)) sum += valueToAdd;
					} else if (Infix.compareOp(value, criteria.op, criteria.value, Array.isArray(value), isCriteriaArray)) sum += valueToAdd;
				});
			});
			return sum;
		},
		SUMIFS: () => {},
		SUMPRODUCT: (array1, ...arrays) => {
			array1 = H.accept(array1, Types.ARRAY, void 0, false, true);
			arrays.forEach((array) => {
				array = H.accept(array, Types.ARRAY, void 0, false, true);
				if (array1[0].length !== array[0].length || array1.length !== array.length) throw FormulaError.VALUE;
				for (let i = 0; i < array1.length; i++) for (let j = 0; j < array1[0].length; j++) {
					if (typeof array1[i][j] !== "number") array1[i][j] = 0;
					if (typeof array[i][j] !== "number") array[i][j] = 0;
					array1[i][j] *= array[i][j];
				}
			});
			let result = 0;
			array1.forEach((row) => {
				row.forEach((value) => {
					result += value;
				});
			});
			return result;
		},
		SUMSQ: (...params) => {
			let result = 0;
			H.flattenParams(params, Types.NUMBER, true, (item, info) => {
				if (info.isLiteral) result += item ** 2;
				else if (typeof item === "number") result += item ** 2;
			});
			return result;
		},
		SUMX2MY2: (arrayX, arrayY) => {
			const x = [], y = [];
			let sum = 0;
			H.flattenParams([arrayX], null, false, (item, info) => {
				x.push(item);
			});
			H.flattenParams([arrayY], null, false, (item, info) => {
				y.push(item);
			});
			if (x.length !== y.length) throw FormulaError.NA;
			for (let i = 0; i < x.length; i++) if (typeof x[i] === "number" && typeof y[i] === "number") sum += x[i] ** 2 - y[i] ** 2;
			return sum;
		},
		SUMX2PY2: (arrayX, arrayY) => {
			const x = [], y = [];
			let sum = 0;
			H.flattenParams([arrayX], null, false, (item, info) => {
				x.push(item);
			});
			H.flattenParams([arrayY], null, false, (item, info) => {
				y.push(item);
			});
			if (x.length !== y.length) throw FormulaError.NA;
			for (let i = 0; i < x.length; i++) if (typeof x[i] === "number" && typeof y[i] === "number") sum += x[i] ** 2 + y[i] ** 2;
			return sum;
		},
		SUMXMY2: (arrayX, arrayY) => {
			const x = [], y = [];
			let sum = 0;
			H.flattenParams([arrayX], null, false, (item, info) => {
				x.push(item);
			});
			H.flattenParams([arrayY], null, false, (item, info) => {
				y.push(item);
			});
			if (x.length !== y.length) throw FormulaError.NA;
			for (let i = 0; i < x.length; i++) if (typeof x[i] === "number" && typeof y[i] === "number") sum += (x[i] - y[i]) ** 2;
			return sum;
		},
		TRUNC: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.trunc(number);
		}
	};
	module.exports = MathFunctions;
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/trigonometry.js
var require_trigonometry = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	var MAX_NUMBER = 2 ** 27 - 1;
	module.exports = {
		ACOS: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number > 1 || number < -1) throw FormulaError.NUM;
			return Math.acos(number);
		},
		ACOSH: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number < 1) throw FormulaError.NUM;
			return Math.acosh(number);
		},
		ACOT: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.PI / 2 - Math.atan(number);
		},
		ACOTH: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) <= 1) throw FormulaError.NUM;
			return Math.atanh(1 / number);
		},
		ASIN: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number > 1 || number < -1) throw FormulaError.NUM;
			return Math.asin(number);
		},
		ASINH: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.asinh(number);
		},
		ATAN: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.atan(number);
		},
		ATAN2: (x, y) => {
			x = H.accept(x, Types.NUMBER);
			y = H.accept(y, Types.NUMBER);
			if (y === 0 && x === 0) throw FormulaError.DIV0;
			return Math.atan2(y, x);
		},
		ATANH: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > 1) throw FormulaError.NUM;
			return Math.atanh(number);
		},
		COS: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > MAX_NUMBER) throw FormulaError.NUM;
			return Math.cos(number);
		},
		COSH: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.cosh(number);
		},
		COT: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > MAX_NUMBER) throw FormulaError.NUM;
			if (number === 0) throw FormulaError.DIV0;
			return 1 / Math.tan(number);
		},
		COTH: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number === 0) throw FormulaError.DIV0;
			return 1 / Math.tanh(number);
		},
		CSC: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > MAX_NUMBER) throw FormulaError.NUM;
			return 1 / Math.sin(number);
		},
		CSCH: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (number === 0) throw FormulaError.DIV0;
			return 1 / Math.sinh(number);
		},
		SEC: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > MAX_NUMBER) throw FormulaError.NUM;
			return 1 / Math.cos(number);
		},
		SECH: (number) => {
			number = H.accept(number, Types.NUMBER);
			return 1 / Math.cosh(number);
		},
		SIN: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > MAX_NUMBER) throw FormulaError.NUM;
			return Math.sin(number);
		},
		SINH: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.sinh(number);
		},
		TAN: (number) => {
			number = H.accept(number, Types.NUMBER);
			if (Math.abs(number) > MAX_NUMBER) throw FormulaError.NUM;
			return Math.tan(number);
		},
		TANH: (number) => {
			number = H.accept(number, Types.NUMBER);
			return Math.tanh(number);
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/logical.js
var require_logical = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	/**
	* Get the number of values that evaluate to true and false.
	* Cast Number and "TRUE", "FALSE" to boolean.
	* Ignore unrelated values.
	* @ignore
	* @param {any[]} params
	* @return {number[]}
	*/
	function getNumLogicalValue(params) {
		let numTrue = 0, numFalse = 0;
		H.flattenParams(params, null, true, (val) => {
			const type = typeof val;
			if (type === "string") {
				if (val === "TRUE") val = true;
				else if (val === "FALSE") val = false;
			} else if (type === "number") val = Boolean(val);
			if (typeof val === "boolean") {
				if (val === true) numTrue++;
				else numFalse++;
			}
		});
		return [numTrue, numFalse];
	}
	module.exports = {
		AND: (...params) => {
			const [numTrue, numFalse] = getNumLogicalValue(params);
			if (numTrue === 0 && numFalse === 0) return FormulaError.VALUE;
			return numTrue > 0 && numFalse === 0;
		},
		FALSE: () => {
			return false;
		},
		IF: (context, logicalTest, valueIfTrue, valueIfFalse) => {
			logicalTest = H.accept(logicalTest, Types.BOOLEAN);
			valueIfTrue = H.accept(valueIfTrue);
			valueIfFalse = H.accept(valueIfFalse, null, false);
			return logicalTest ? valueIfTrue : valueIfFalse;
		},
		IFERROR: (value, valueIfError) => {
			return value.value instanceof FormulaError ? H.accept(valueIfError) : H.accept(value);
		},
		IFNA: function(value, valueIfNa) {
			if (arguments.length > 2) throw FormulaError.TOO_MANY_ARGS("IFNA");
			return FormulaError.NA.equals(value.value) ? H.accept(valueIfNa) : H.accept(value);
		},
		IFS: (...params) => {
			if (params.length % 2 !== 0) return new FormulaError("#N/A", "IFS expects all arguments after position 0 to be in pairs.");
			for (let i = 0; i < params.length / 2; i++) {
				const logicalTest = H.accept(params[i * 2], Types.BOOLEAN);
				const valueIfTrue = H.accept(params[i * 2 + 1]);
				if (logicalTest) return valueIfTrue;
			}
			return FormulaError.NA;
		},
		NOT: (logical) => {
			logical = H.accept(logical, Types.BOOLEAN);
			return !logical;
		},
		OR: (...params) => {
			const [numTrue, numFalse] = getNumLogicalValue(params);
			if (numTrue === 0 && numFalse === 0) return FormulaError.VALUE;
			return numTrue > 0;
		},
		SWITCH: (...params) => {},
		TRUE: () => {
			return true;
		},
		XOR: (...params) => {
			const [numTrue, numFalse] = getNumLogicalValue(params);
			if (numTrue === 0 && numFalse === 0) return FormulaError.VALUE;
			return numTrue % 2 === 1;
		}
	};
}));
//#endregion
//#region node_modules/bessel/bessel.js
var require_bessel = /* @__PURE__ */ __commonJSMin(((exports) => {
	(function(factory) {
		if (typeof DO_NOT_EXPORT_BESSEL === "undefined") {
			if ("object" === typeof exports) factory(exports);
			else if ("function" === typeof define && define.amd) define(function() {
				var module = {};
				factory(module);
				return module;
			});
			else factory({});
		} else factory({});
	})(function(BESSEL) {
		BESSEL.version = "1.0.2";
		var M = Math;
		function _horner(arr, v) {
			for (var i = 0, z = 0; i < arr.length; ++i) z = v * z + arr[i];
			return z;
		}
		function _bessel_iter(x, n, f0, f1, sign) {
			if (n === 0) return f0;
			if (n === 1) return f1;
			var tdx = 2 / x, f2 = f1;
			for (var o = 1; o < n; ++o) {
				f2 = f1 * o * tdx + sign * f0;
				f0 = f1;
				f1 = f2;
			}
			return f2;
		}
		function _bessel_wrap(bessel0, bessel1, name, nonzero, sign) {
			return function bessel(x, n) {
				if (nonzero) {
					if (x === 0) return nonzero == 1 ? -Infinity : Infinity;
					else if (x < 0) return NaN;
				}
				if (n === 0) return bessel0(x);
				if (n === 1) return bessel1(x);
				if (n < 0) return NaN;
				n |= 0;
				var b0 = bessel0(x), b1 = bessel1(x);
				return _bessel_iter(x, n, b0, b1, sign);
			};
		}
		var besselj = (function() {
			var W = .636619772;
			var b0_a1a = [
				57568490574,
				-13362590354,
				651619640.7,
				-11214424.18,
				77392.33017,
				-184.9052456
			].reverse();
			var b0_a2a = [
				57568490411,
				1029532985,
				9494680.718,
				59272.64853,
				267.8532712,
				1
			].reverse();
			var b0_a1b = [
				1,
				-.001098628627,
				2734510407e-14,
				-2073370639e-15,
				2.093887211e-7
			].reverse();
			var b0_a2b = [
				-.01562499995,
				.0001430488765,
				-6911147651e-15,
				7.621095161e-7,
				-9.34935152e-8
			].reverse();
			function bessel0(x) {
				var a = 0, a1 = 0, a2 = 0, y = x * x;
				if (x < 8) {
					a1 = _horner(b0_a1a, y);
					a2 = _horner(b0_a2a, y);
					a = a1 / a2;
				} else {
					var xx = x - .785398164;
					y = 64 / y;
					a1 = _horner(b0_a1b, y);
					a2 = _horner(b0_a2b, y);
					a = M.sqrt(W / x) * (M.cos(xx) * a1 - M.sin(xx) * a2 * 8 / x);
				}
				return a;
			}
			var b1_a1a = [
				72362614232,
				-7895059235,
				242396853.1,
				-2972611.439,
				15704.4826,
				-30.16036606
			].reverse();
			var b1_a2a = [
				144725228442,
				2300535178,
				18583304.74,
				99447.43394,
				376.9991397,
				1
			].reverse();
			var b1_a1b = [
				1,
				.00183105,
				-3516396496e-14,
				2457520174e-15,
				-2.40337019e-7
			].reverse();
			var b1_a2b = [
				.04687499995,
				-.0002002690873,
				8449199096e-15,
				-8.8228987e-7,
				1.05787412e-7
			].reverse();
			function bessel1(x) {
				var a = 0, a1 = 0, a2 = 0, y = x * x, xx = M.abs(x) - 2.356194491;
				if (Math.abs(x) < 8) {
					a1 = x * _horner(b1_a1a, y);
					a2 = _horner(b1_a2a, y);
					a = a1 / a2;
				} else {
					y = 64 / y;
					a1 = _horner(b1_a1b, y);
					a2 = _horner(b1_a2b, y);
					a = M.sqrt(W / M.abs(x)) * (M.cos(xx) * a1 - M.sin(xx) * a2 * 8 / M.abs(x));
					if (x < 0) a = -a;
				}
				return a;
			}
			return function besselj(x, n) {
				n = Math.round(n);
				if (!isFinite(x)) return isNaN(x) ? x : 0;
				if (n < 0) return (n % 2 ? -1 : 1) * besselj(x, -n);
				if (x < 0) return (n % 2 ? -1 : 1) * besselj(-x, n);
				if (n === 0) return bessel0(x);
				if (n === 1) return bessel1(x);
				if (x === 0) return 0;
				var ret = 0;
				if (x > n) ret = _bessel_iter(x, n, bessel0(x), bessel1(x), -1);
				else {
					var m = 2 * M.floor((n + M.floor(M.sqrt(40 * n))) / 2);
					var jsum = false;
					var bjp = 0, sum = 0;
					var bj = 1, bjm = 0;
					var tox = 2 / x;
					for (var j = m; j > 0; j--) {
						bjm = j * tox * bj - bjp;
						bjp = bj;
						bj = bjm;
						if (M.abs(bj) > 1e10) {
							bj *= 1e-10;
							bjp *= 1e-10;
							ret *= 1e-10;
							sum *= 1e-10;
						}
						if (jsum) sum += bj;
						jsum = !jsum;
						if (j == n) ret = bjp;
					}
					sum = 2 * sum - bj;
					ret /= sum;
				}
				return ret;
			};
		})();
		var bessely = (function() {
			var W = .636619772;
			var b0_a1a = [
				-2957821389,
				7062834065,
				-512359803.6,
				10879881.29,
				-86327.92757,
				228.4622733
			].reverse();
			var b0_a2a = [
				40076544269,
				745249964.8,
				7189466.438,
				47447.2647,
				226.1030244,
				1
			].reverse();
			var b0_a1b = [
				1,
				-.001098628627,
				2734510407e-14,
				-2073370639e-15,
				2.093887211e-7
			].reverse();
			var b0_a2b = [
				-.01562499995,
				.0001430488765,
				-6911147651e-15,
				7.621095161e-7,
				-9.34945152e-8
			].reverse();
			function bessel0(x) {
				var a = 0, a1 = 0, a2 = 0, y = x * x, xx = x - .785398164;
				if (x < 8) {
					a1 = _horner(b0_a1a, y);
					a2 = _horner(b0_a2a, y);
					a = a1 / a2 + W * besselj(x, 0) * M.log(x);
				} else {
					y = 64 / y;
					a1 = _horner(b0_a1b, y);
					a2 = _horner(b0_a2b, y);
					a = M.sqrt(W / x) * (M.sin(xx) * a1 + M.cos(xx) * a2 * 8 / x);
				}
				return a;
			}
			var b1_a1a = [
				-4900604943e3,
				127527439e4,
				-51534381390,
				734926455.1,
				-4237922.726,
				8511.937935
			].reverse();
			var b1_a2a = [
				249958057e5,
				424441966400,
				3733650367,
				22459040.02,
				102042.605,
				354.9632885,
				1
			].reverse();
			var b1_a1b = [
				1,
				.00183105,
				-3516396496e-14,
				2457520174e-15,
				-2.40337019e-7
			].reverse();
			var b1_a2b = [
				.04687499995,
				-.0002002690873,
				8449199096e-15,
				-8.8228987e-7,
				1.05787412e-7
			].reverse();
			function bessel1(x) {
				var a = 0, a1 = 0, a2 = 0, y = x * x, xx = x - 2.356194491;
				if (x < 8) {
					a1 = x * _horner(b1_a1a, y);
					a2 = _horner(b1_a2a, y);
					a = a1 / a2 + W * (besselj(x, 1) * M.log(x) - 1 / x);
				} else {
					y = 64 / y;
					a1 = _horner(b1_a1b, y);
					a2 = _horner(b1_a2b, y);
					a = M.sqrt(W / x) * (M.sin(xx) * a1 + M.cos(xx) * a2 * 8 / x);
				}
				return a;
			}
			return _bessel_wrap(bessel0, bessel1, "BESSELY", 1, -1);
		})();
		var besseli = (function() {
			var b0_a = [
				1,
				3.5156229,
				3.0899424,
				1.2067492,
				.2659732,
				.0360768,
				.0045813
			].reverse();
			var b0_b = [
				.39894228,
				.01328592,
				.00225319,
				-.00157565,
				.00916281,
				-.02057706,
				.02635537,
				-.01647633,
				.00392377
			].reverse();
			function bessel0(x) {
				if (x <= 3.75) return _horner(b0_a, x * x / 14.0625);
				return M.exp(M.abs(x)) / M.sqrt(M.abs(x)) * _horner(b0_b, 3.75 / M.abs(x));
			}
			var b1_a = [
				.5,
				.87890594,
				.51498869,
				.15084934,
				.02658733,
				.00301532,
				32411e-8
			].reverse();
			var b1_b = [
				.39894228,
				-.03988024,
				-.00362018,
				.00163801,
				-.01031555,
				.02282967,
				-.02895312,
				.01787654,
				-.00420059
			].reverse();
			function bessel1(x) {
				if (x < 3.75) return x * _horner(b1_a, x * x / 14.0625);
				return (x < 0 ? -1 : 1) * M.exp(M.abs(x)) / M.sqrt(M.abs(x)) * _horner(b1_b, 3.75 / M.abs(x));
			}
			return function besseli(x, n) {
				n = Math.round(n);
				if (n === 0) return bessel0(x);
				if (n === 1) return bessel1(x);
				if (n < 0) return NaN;
				if (M.abs(x) === 0) return 0;
				if (x == Infinity) return Infinity;
				var ret = 0, j, tox = 2 / M.abs(x), bip = 0, bi = 1, bim = 0;
				for (j = 2 * M.round((n + M.round(M.sqrt(40 * n))) / 2); j > 0; j--) {
					bim = j * tox * bi + bip;
					bip = bi;
					bi = bim;
					if (M.abs(bi) > 1e10) {
						bi *= 1e-10;
						bip *= 1e-10;
						ret *= 1e-10;
					}
					if (j == n) ret = bip;
				}
				ret *= besseli(x, 0) / bi;
				return x < 0 && n % 2 ? -ret : ret;
			};
		})();
		var besselk = (function() {
			var b0_a = [
				-.57721566,
				.4227842,
				.23069756,
				.0348859,
				.00262698,
				1075e-7,
				74e-7
			].reverse();
			var b0_b = [
				1.25331414,
				-.07832358,
				.02189568,
				-.01062446,
				.00587872,
				-.0025154,
				53208e-8
			].reverse();
			function bessel0(x) {
				if (x <= 2) return -M.log(x / 2) * besseli(x, 0) + _horner(b0_a, x * x / 4);
				return M.exp(-x) / M.sqrt(x) * _horner(b0_b, 2 / x);
			}
			var b1_a = [
				1,
				.15443144,
				-.67278579,
				-.18156897,
				-.01919402,
				-.00110404,
				-4686e-8
			].reverse();
			var b1_b = [
				1.25331414,
				.23498619,
				-.0365562,
				.01504268,
				-.00780353,
				.00325614,
				-68245e-8
			].reverse();
			function bessel1(x) {
				if (x <= 2) return M.log(x / 2) * besseli(x, 1) + 1 / x * _horner(b1_a, x * x / 4);
				return M.exp(-x) / M.sqrt(x) * _horner(b1_b, 2 / x);
			}
			return _bessel_wrap(bessel0, bessel1, "BESSELK", 2, 1);
		})();
		BESSEL.besselj = besselj;
		BESSEL.bessely = bessely;
		BESSEL.besseli = besseli;
		BESSEL.besselk = besselk;
	});
}));
//#endregion
//#region node_modules/jstat/dist/jstat.js
var require_jstat = /* @__PURE__ */ __commonJSMin(((exports, module, this$2) => {
	(function(window, factory) {
		if (typeof exports === "object") module.exports = factory();
		else if (typeof define === "function" && define.amd) define(factory);
		else window.jStat = factory();
	})(this$2, function() {
		var jStat = function(Math, undefined) {
			var concat = Array.prototype.concat;
			var slice = Array.prototype.slice;
			var toString = Object.prototype.toString;
			function calcRdx(n, m) {
				var val = n > m ? n : m;
				return Math.pow(10, 17 - ~~(Math.log(val > 0 ? val : -val) * Math.LOG10E));
			}
			var isArray = Array.isArray || function isArray(arg) {
				return toString.call(arg) === "[object Array]";
			};
			function isFunction(arg) {
				return toString.call(arg) === "[object Function]";
			}
			function isNumber(num) {
				return typeof num === "number" ? num - num === 0 : false;
			}
			function toVector(arr) {
				return concat.apply([], arr);
			}
			function jStat() {
				return new jStat._init(arguments);
			}
			jStat.fn = jStat.prototype;
			jStat._init = function _init(args) {
				if (isArray(args[0])) {
					if (isArray(args[0][0])) {
						if (isFunction(args[1])) args[0] = jStat.map(args[0], args[1]);
						for (var i = 0; i < args[0].length; i++) this[i] = args[0][i];
						this.length = args[0].length;
					} else {
						this[0] = isFunction(args[1]) ? jStat.map(args[0], args[1]) : args[0];
						this.length = 1;
					}
				} else if (isNumber(args[0])) {
					this[0] = jStat.seq.apply(null, args);
					this.length = 1;
				} else if (args[0] instanceof jStat) return jStat(args[0].toArray());
				else {
					this[0] = [];
					this.length = 1;
				}
				return this;
			};
			jStat._init.prototype = jStat.prototype;
			jStat._init.constructor = jStat;
			jStat.utils = {
				calcRdx,
				isArray,
				isFunction,
				isNumber,
				toVector
			};
			jStat._random_fn = Math.random;
			jStat.setRandom = function setRandom(fn) {
				if (typeof fn !== "function") throw new TypeError("fn is not a function");
				jStat._random_fn = fn;
			};
			jStat.extend = function extend(obj) {
				var i, j;
				if (arguments.length === 1) {
					for (j in obj) jStat[j] = obj[j];
					return this;
				}
				for (i = 1; i < arguments.length; i++) for (j in arguments[i]) obj[j] = arguments[i][j];
				return obj;
			};
			jStat.rows = function rows(arr) {
				return arr.length || 1;
			};
			jStat.cols = function cols(arr) {
				return arr[0].length || 1;
			};
			jStat.dimensions = function dimensions(arr) {
				return {
					rows: jStat.rows(arr),
					cols: jStat.cols(arr)
				};
			};
			jStat.row = function row(arr, index) {
				if (isArray(index)) return index.map(function(i) {
					return jStat.row(arr, i);
				});
				return arr[index];
			};
			jStat.rowa = function rowa(arr, i) {
				return jStat.row(arr, i);
			};
			jStat.col = function col(arr, index) {
				if (isArray(index)) {
					var submat = jStat.arange(arr.length).map(function() {
						return new Array(index.length);
					});
					index.forEach(function(ind, i) {
						jStat.arange(arr.length).forEach(function(j) {
							submat[j][i] = arr[j][ind];
						});
					});
					return submat;
				}
				var column = new Array(arr.length);
				for (var i = 0; i < arr.length; i++) column[i] = [arr[i][index]];
				return column;
			};
			jStat.cola = function cola(arr, i) {
				return jStat.col(arr, i).map(function(a) {
					return a[0];
				});
			};
			jStat.diag = function diag(arr) {
				var nrow = jStat.rows(arr);
				var res = new Array(nrow);
				for (var row = 0; row < nrow; row++) res[row] = [arr[row][row]];
				return res;
			};
			jStat.antidiag = function antidiag(arr) {
				var nrow = jStat.rows(arr) - 1;
				var res = new Array(nrow);
				for (var i = 0; nrow >= 0; nrow--, i++) res[i] = [arr[i][nrow]];
				return res;
			};
			jStat.transpose = function transpose(arr) {
				var obj = [];
				var objArr, rows, cols, j, i;
				if (!isArray(arr[0])) arr = [arr];
				rows = arr.length;
				cols = arr[0].length;
				for (i = 0; i < cols; i++) {
					objArr = new Array(rows);
					for (j = 0; j < rows; j++) objArr[j] = arr[j][i];
					obj.push(objArr);
				}
				return obj.length === 1 ? obj[0] : obj;
			};
			jStat.map = function map(arr, func, toAlter) {
				var row, nrow, ncol, res, col;
				if (!isArray(arr[0])) arr = [arr];
				nrow = arr.length;
				ncol = arr[0].length;
				res = toAlter ? arr : new Array(nrow);
				for (row = 0; row < nrow; row++) {
					if (!res[row]) res[row] = new Array(ncol);
					for (col = 0; col < ncol; col++) res[row][col] = func(arr[row][col], row, col);
				}
				return res.length === 1 ? res[0] : res;
			};
			jStat.cumreduce = function cumreduce(arr, func, toAlter) {
				var row, nrow, ncol, res, col;
				if (!isArray(arr[0])) arr = [arr];
				nrow = arr.length;
				ncol = arr[0].length;
				res = toAlter ? arr : new Array(nrow);
				for (row = 0; row < nrow; row++) {
					if (!res[row]) res[row] = new Array(ncol);
					if (ncol > 0) res[row][0] = arr[row][0];
					for (col = 1; col < ncol; col++) res[row][col] = func(res[row][col - 1], arr[row][col]);
				}
				return res.length === 1 ? res[0] : res;
			};
			jStat.alter = function alter(arr, func) {
				return jStat.map(arr, func, true);
			};
			jStat.create = function create(rows, cols, func) {
				var res = new Array(rows);
				var i, j;
				if (isFunction(cols)) {
					func = cols;
					cols = rows;
				}
				for (i = 0; i < rows; i++) {
					res[i] = new Array(cols);
					for (j = 0; j < cols; j++) res[i][j] = func(i, j);
				}
				return res;
			};
			function retZero() {
				return 0;
			}
			jStat.zeros = function zeros(rows, cols) {
				if (!isNumber(cols)) cols = rows;
				return jStat.create(rows, cols, retZero);
			};
			function retOne() {
				return 1;
			}
			jStat.ones = function ones(rows, cols) {
				if (!isNumber(cols)) cols = rows;
				return jStat.create(rows, cols, retOne);
			};
			jStat.rand = function rand(rows, cols) {
				if (!isNumber(cols)) cols = rows;
				return jStat.create(rows, cols, jStat._random_fn);
			};
			function retIdent(i, j) {
				return i === j ? 1 : 0;
			}
			jStat.identity = function identity(rows, cols) {
				if (!isNumber(cols)) cols = rows;
				return jStat.create(rows, cols, retIdent);
			};
			jStat.symmetric = function symmetric(arr) {
				var size = arr.length;
				var row, col;
				if (arr.length !== arr[0].length) return false;
				for (row = 0; row < size; row++) for (col = 0; col < size; col++) if (arr[col][row] !== arr[row][col]) return false;
				return true;
			};
			jStat.clear = function clear(arr) {
				return jStat.alter(arr, retZero);
			};
			jStat.seq = function seq(min, max, length, func) {
				if (!isFunction(func)) func = false;
				var arr = [];
				var hival = calcRdx(min, max);
				var step = (max * hival - min * hival) / ((length - 1) * hival);
				var current = min;
				var cnt = 0;
				for (; current <= max && cnt < length; cnt++, current = (min * hival + step * hival * cnt) / hival) arr.push(func ? func(current, cnt) : current);
				return arr;
			};
			jStat.arange = function arange(start, end, step) {
				var rl = [];
				var i;
				step = step || 1;
				if (end === undefined) {
					end = start;
					start = 0;
				}
				if (start === end || step === 0) return [];
				if (start < end && step < 0) return [];
				if (start > end && step > 0) return [];
				if (step > 0) for (i = start; i < end; i += step) rl.push(i);
				else for (i = start; i > end; i += step) rl.push(i);
				return rl;
			};
			jStat.slice = function() {
				function _slice(list, start, end, step) {
					var i;
					var rl = [];
					var length = list.length;
					if (start === undefined && end === undefined && step === undefined) return jStat.copy(list);
					start = start || 0;
					end = end || list.length;
					start = start >= 0 ? start : length + start;
					end = end >= 0 ? end : length + end;
					step = step || 1;
					if (start === end || step === 0) return [];
					if (start < end && step < 0) return [];
					if (start > end && step > 0) return [];
					if (step > 0) for (i = start; i < end; i += step) rl.push(list[i]);
					else for (i = start; i > end; i += step) rl.push(list[i]);
					return rl;
				}
				function slice(list, rcSlice) {
					var colSlice, rowSlice;
					rcSlice = rcSlice || {};
					if (isNumber(rcSlice.row)) {
						if (isNumber(rcSlice.col)) return list[rcSlice.row][rcSlice.col];
						var row = jStat.rowa(list, rcSlice.row);
						colSlice = rcSlice.col || {};
						return _slice(row, colSlice.start, colSlice.end, colSlice.step);
					}
					if (isNumber(rcSlice.col)) {
						var col = jStat.cola(list, rcSlice.col);
						rowSlice = rcSlice.row || {};
						return _slice(col, rowSlice.start, rowSlice.end, rowSlice.step);
					}
					rowSlice = rcSlice.row || {};
					colSlice = rcSlice.col || {};
					return _slice(list, rowSlice.start, rowSlice.end, rowSlice.step).map(function(row) {
						return _slice(row, colSlice.start, colSlice.end, colSlice.step);
					});
				}
				return slice;
			}();
			jStat.sliceAssign = function sliceAssign(A, rcSlice, B) {
				var nl, ml;
				if (isNumber(rcSlice.row)) {
					if (isNumber(rcSlice.col)) return A[rcSlice.row][rcSlice.col] = B;
					rcSlice.col = rcSlice.col || {};
					rcSlice.col.start = rcSlice.col.start || 0;
					rcSlice.col.end = rcSlice.col.end || A[0].length;
					rcSlice.col.step = rcSlice.col.step || 1;
					nl = jStat.arange(rcSlice.col.start, Math.min(A.length, rcSlice.col.end), rcSlice.col.step);
					var m = rcSlice.row;
					nl.forEach(function(n, i) {
						A[m][n] = B[i];
					});
					return A;
				}
				if (isNumber(rcSlice.col)) {
					rcSlice.row = rcSlice.row || {};
					rcSlice.row.start = rcSlice.row.start || 0;
					rcSlice.row.end = rcSlice.row.end || A.length;
					rcSlice.row.step = rcSlice.row.step || 1;
					ml = jStat.arange(rcSlice.row.start, Math.min(A[0].length, rcSlice.row.end), rcSlice.row.step);
					var n = rcSlice.col;
					ml.forEach(function(m, j) {
						A[m][n] = B[j];
					});
					return A;
				}
				if (B[0].length === undefined) B = [B];
				rcSlice.row.start = rcSlice.row.start || 0;
				rcSlice.row.end = rcSlice.row.end || A.length;
				rcSlice.row.step = rcSlice.row.step || 1;
				rcSlice.col.start = rcSlice.col.start || 0;
				rcSlice.col.end = rcSlice.col.end || A[0].length;
				rcSlice.col.step = rcSlice.col.step || 1;
				ml = jStat.arange(rcSlice.row.start, Math.min(A.length, rcSlice.row.end), rcSlice.row.step);
				nl = jStat.arange(rcSlice.col.start, Math.min(A[0].length, rcSlice.col.end), rcSlice.col.step);
				ml.forEach(function(m, i) {
					nl.forEach(function(n, j) {
						A[m][n] = B[i][j];
					});
				});
				return A;
			};
			jStat.diagonal = function diagonal(diagArray) {
				var mat = jStat.zeros(diagArray.length, diagArray.length);
				diagArray.forEach(function(t, i) {
					mat[i][i] = t;
				});
				return mat;
			};
			jStat.copy = function copy(A) {
				return A.map(function(row) {
					if (isNumber(row)) return row;
					return row.map(function(t) {
						return t;
					});
				});
			};
			var jProto = jStat.prototype;
			jProto.length = 0;
			jProto.push = Array.prototype.push;
			jProto.sort = Array.prototype.sort;
			jProto.splice = Array.prototype.splice;
			jProto.slice = Array.prototype.slice;
			jProto.toArray = function toArray() {
				return this.length > 1 ? slice.call(this) : slice.call(this)[0];
			};
			jProto.map = function map(func, toAlter) {
				return jStat(jStat.map(this, func, toAlter));
			};
			jProto.cumreduce = function cumreduce(func, toAlter) {
				return jStat(jStat.cumreduce(this, func, toAlter));
			};
			jProto.alter = function alter(func) {
				jStat.alter(this, func);
				return this;
			};
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jProto[passfunc] = function(func) {
						var self = this, results;
						if (func) {
							setTimeout(function() {
								func.call(self, jProto[passfunc].call(self));
							});
							return this;
						}
						results = jStat[passfunc](this);
						return isArray(results) ? jStat(results) : results;
					};
				})(funcs[i]);
			})("transpose clear symmetric rows cols dimensions diag antidiag".split(" "));
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jProto[passfunc] = function(index, func) {
						var self = this;
						if (func) {
							setTimeout(function() {
								func.call(self, jProto[passfunc].call(self, index));
							});
							return this;
						}
						return jStat(jStat[passfunc](this, index));
					};
				})(funcs[i]);
			})("row col".split(" "));
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jProto[passfunc] = function() {
						return jStat(jStat[passfunc].apply(null, arguments));
					};
				})(funcs[i]);
			})("create zeros ones rand identity".split(" "));
			return jStat;
		}(Math);
		(function(jStat, Math) {
			var isFunction = jStat.utils.isFunction;
			function ascNum(a, b) {
				return a - b;
			}
			function clip(arg, min, max) {
				return Math.max(min, Math.min(arg, max));
			}
			jStat.sum = function sum(arr) {
				var sum = 0;
				var i = arr.length;
				while (--i >= 0) sum += arr[i];
				return sum;
			};
			jStat.sumsqrd = function sumsqrd(arr) {
				var sum = 0;
				var i = arr.length;
				while (--i >= 0) sum += arr[i] * arr[i];
				return sum;
			};
			jStat.sumsqerr = function sumsqerr(arr) {
				var mean = jStat.mean(arr);
				var sum = 0;
				var i = arr.length;
				var tmp;
				while (--i >= 0) {
					tmp = arr[i] - mean;
					sum += tmp * tmp;
				}
				return sum;
			};
			jStat.sumrow = function sumrow(arr) {
				var sum = 0;
				var i = arr.length;
				while (--i >= 0) sum += arr[i];
				return sum;
			};
			jStat.product = function product(arr) {
				var prod = 1;
				var i = arr.length;
				while (--i >= 0) prod *= arr[i];
				return prod;
			};
			jStat.min = function min(arr) {
				var low = arr[0];
				var i = 0;
				while (++i < arr.length) if (arr[i] < low) low = arr[i];
				return low;
			};
			jStat.max = function max(arr) {
				var high = arr[0];
				var i = 0;
				while (++i < arr.length) if (arr[i] > high) high = arr[i];
				return high;
			};
			jStat.unique = function unique(arr) {
				var hash = {}, _arr = [];
				for (var i = 0; i < arr.length; i++) if (!hash[arr[i]]) {
					hash[arr[i]] = true;
					_arr.push(arr[i]);
				}
				return _arr;
			};
			jStat.mean = function mean(arr) {
				return jStat.sum(arr) / arr.length;
			};
			jStat.meansqerr = function meansqerr(arr) {
				return jStat.sumsqerr(arr) / arr.length;
			};
			jStat.geomean = function geomean(arr) {
				var logs = arr.map(Math.log);
				var meanOfLogs = jStat.mean(logs);
				return Math.exp(meanOfLogs);
			};
			jStat.median = function median(arr) {
				var arrlen = arr.length;
				var _arr = arr.slice().sort(ascNum);
				return !(arrlen & 1) ? (_arr[arrlen / 2 - 1] + _arr[arrlen / 2]) / 2 : _arr[arrlen / 2 | 0];
			};
			jStat.cumsum = function cumsum(arr) {
				return jStat.cumreduce(arr, function(a, b) {
					return a + b;
				});
			};
			jStat.cumprod = function cumprod(arr) {
				return jStat.cumreduce(arr, function(a, b) {
					return a * b;
				});
			};
			jStat.diff = function diff(arr) {
				var diffs = [];
				var arrLen = arr.length;
				var i = 1;
				for (; i < arrLen; i++) diffs.push(arr[i] - arr[i - 1]);
				return diffs;
			};
			jStat.rank = function(arr) {
				var i;
				var distinctNumbers = [];
				var numberCounts = {};
				for (i = 0; i < arr.length; i++) {
					var number = arr[i];
					if (numberCounts[number]) numberCounts[number]++;
					else {
						numberCounts[number] = 1;
						distinctNumbers.push(number);
					}
				}
				var sortedDistinctNumbers = distinctNumbers.sort(ascNum);
				var numberRanks = {};
				var currentRank = 1;
				for (i = 0; i < sortedDistinctNumbers.length; i++) {
					var number = sortedDistinctNumbers[i];
					var count = numberCounts[number];
					numberRanks[number] = (currentRank + (currentRank + count - 1)) / 2;
					currentRank += count;
				}
				return arr.map(function(number) {
					return numberRanks[number];
				});
			};
			jStat.mode = function mode(arr) {
				var arrLen = arr.length;
				var _arr = arr.slice().sort(ascNum);
				var count = 1;
				var maxCount = 0;
				var numMaxCount = 0;
				var mode_arr = [];
				var i = 0;
				for (; i < arrLen; i++) if (_arr[i] === _arr[i + 1]) count++;
				else {
					if (count > maxCount) {
						mode_arr = [_arr[i]];
						maxCount = count;
						numMaxCount = 0;
					} else if (count === maxCount) {
						mode_arr.push(_arr[i]);
						numMaxCount++;
					}
					count = 1;
				}
				return numMaxCount === 0 ? mode_arr[0] : mode_arr;
			};
			jStat.range = function range(arr) {
				return jStat.max(arr) - jStat.min(arr);
			};
			jStat.variance = function variance(arr, flag) {
				return jStat.sumsqerr(arr) / (arr.length - (flag ? 1 : 0));
			};
			jStat.pooledvariance = function pooledvariance(arr) {
				return arr.reduce(function(a, samples) {
					return a + jStat.sumsqerr(samples);
				}, 0) / (arr.reduce(function(a, samples) {
					return a + samples.length;
				}, 0) - arr.length);
			};
			jStat.deviation = function(arr) {
				var mean = jStat.mean(arr);
				var arrlen = arr.length;
				var dev = new Array(arrlen);
				for (var i = 0; i < arrlen; i++) dev[i] = arr[i] - mean;
				return dev;
			};
			jStat.stdev = function stdev(arr, flag) {
				return Math.sqrt(jStat.variance(arr, flag));
			};
			jStat.pooledstdev = function pooledstdev(arr) {
				return Math.sqrt(jStat.pooledvariance(arr));
			};
			jStat.meandev = function meandev(arr) {
				var mean = jStat.mean(arr);
				var a = [];
				for (var i = arr.length - 1; i >= 0; i--) a.push(Math.abs(arr[i] - mean));
				return jStat.mean(a);
			};
			jStat.meddev = function meddev(arr) {
				var median = jStat.median(arr);
				var a = [];
				for (var i = arr.length - 1; i >= 0; i--) a.push(Math.abs(arr[i] - median));
				return jStat.median(a);
			};
			jStat.coeffvar = function coeffvar(arr) {
				return jStat.stdev(arr) / jStat.mean(arr);
			};
			jStat.quartiles = function quartiles(arr) {
				var arrlen = arr.length;
				var _arr = arr.slice().sort(ascNum);
				return [
					_arr[Math.round(arrlen / 4) - 1],
					_arr[Math.round(arrlen / 2) - 1],
					_arr[Math.round(arrlen * 3 / 4) - 1]
				];
			};
			jStat.quantiles = function quantiles(arr, quantilesArray, alphap, betap) {
				var sortedArray = arr.slice().sort(ascNum);
				var quantileVals = [quantilesArray.length];
				var n = arr.length;
				var i, p, m, aleph, k, gamma;
				if (typeof alphap === "undefined") alphap = 3 / 8;
				if (typeof betap === "undefined") betap = 3 / 8;
				for (i = 0; i < quantilesArray.length; i++) {
					p = quantilesArray[i];
					m = alphap + p * (1 - alphap - betap);
					aleph = n * p + m;
					k = Math.floor(clip(aleph, 1, n - 1));
					gamma = clip(aleph - k, 0, 1);
					quantileVals[i] = (1 - gamma) * sortedArray[k - 1] + gamma * sortedArray[k];
				}
				return quantileVals;
			};
			jStat.percentile = function percentile(arr, k, exclusive) {
				var _arr = arr.slice().sort(ascNum);
				var realIndex = k * (_arr.length + (exclusive ? 1 : -1)) + (exclusive ? 0 : 1);
				var index = parseInt(realIndex);
				var frac = realIndex - index;
				if (index + 1 < _arr.length) return _arr[index - 1] + frac * (_arr[index] - _arr[index - 1]);
				else return _arr[index - 1];
			};
			jStat.percentileOfScore = function percentileOfScore(arr, score, kind) {
				var counter = 0;
				var len = arr.length;
				var strict = false;
				var value, i;
				if (kind === "strict") strict = true;
				for (i = 0; i < len; i++) {
					value = arr[i];
					if (strict && value < score || !strict && value <= score) counter++;
				}
				return counter / len;
			};
			jStat.histogram = function histogram(arr, binCnt) {
				binCnt = binCnt || 4;
				var first = jStat.min(arr);
				var binWidth = (jStat.max(arr) - first) / binCnt;
				var len = arr.length;
				var bins = [];
				var i = 0;
				for (; i < binCnt; i++) bins[i] = 0;
				for (i = 0; i < len; i++) bins[Math.min(Math.floor((arr[i] - first) / binWidth), binCnt - 1)] += 1;
				return bins;
			};
			jStat.covariance = function covariance(arr1, arr2) {
				var u = jStat.mean(arr1);
				var v = jStat.mean(arr2);
				var arr1Len = arr1.length;
				var sq_dev = new Array(arr1Len);
				var i = 0;
				for (; i < arr1Len; i++) sq_dev[i] = (arr1[i] - u) * (arr2[i] - v);
				return jStat.sum(sq_dev) / (arr1Len - 1);
			};
			jStat.corrcoeff = function corrcoeff(arr1, arr2) {
				return jStat.covariance(arr1, arr2) / jStat.stdev(arr1, 1) / jStat.stdev(arr2, 1);
			};
			jStat.spearmancoeff = function(arr1, arr2) {
				arr1 = jStat.rank(arr1);
				arr2 = jStat.rank(arr2);
				return jStat.corrcoeff(arr1, arr2);
			};
			jStat.stanMoment = function stanMoment(arr, n) {
				var mu = jStat.mean(arr);
				var sigma = jStat.stdev(arr);
				var len = arr.length;
				var skewSum = 0;
				for (var i = 0; i < len; i++) skewSum += Math.pow((arr[i] - mu) / sigma, n);
				return skewSum / arr.length;
			};
			jStat.skewness = function skewness(arr) {
				return jStat.stanMoment(arr, 3);
			};
			jStat.kurtosis = function kurtosis(arr) {
				return jStat.stanMoment(arr, 4) - 3;
			};
			var jProto = jStat.prototype;
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jProto[passfunc] = function(fullbool, func) {
						var arr = [];
						var i = 0;
						var tmpthis = this;
						if (isFunction(fullbool)) {
							func = fullbool;
							fullbool = false;
						}
						if (func) {
							setTimeout(function() {
								func.call(tmpthis, jProto[passfunc].call(tmpthis, fullbool));
							});
							return this;
						}
						if (this.length > 1) {
							tmpthis = fullbool === true ? this : this.transpose();
							for (; i < tmpthis.length; i++) arr[i] = jStat[passfunc](tmpthis[i]);
							return arr;
						}
						return jStat[passfunc](this[0], fullbool);
					};
				})(funcs[i]);
			})("cumsum cumprod".split(" "));
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jProto[passfunc] = function(fullbool, func) {
						var arr = [];
						var i = 0;
						var tmpthis = this;
						if (isFunction(fullbool)) {
							func = fullbool;
							fullbool = false;
						}
						if (func) {
							setTimeout(function() {
								func.call(tmpthis, jProto[passfunc].call(tmpthis, fullbool));
							});
							return this;
						}
						if (this.length > 1) {
							if (passfunc !== "sumrow") tmpthis = fullbool === true ? this : this.transpose();
							for (; i < tmpthis.length; i++) arr[i] = jStat[passfunc](tmpthis[i]);
							return fullbool === true ? jStat[passfunc](jStat.utils.toVector(arr)) : arr;
						}
						return jStat[passfunc](this[0], fullbool);
					};
				})(funcs[i]);
			})("sum sumsqrd sumsqerr sumrow product min max unique mean meansqerr geomean median diff rank mode range variance deviation stdev meandev meddev coeffvar quartiles histogram skewness kurtosis".split(" "));
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jProto[passfunc] = function() {
						var arr = [];
						var i = 0;
						var tmpthis = this;
						var args = Array.prototype.slice.call(arguments);
						var callbackFunction;
						if (isFunction(args[args.length - 1])) {
							callbackFunction = args[args.length - 1];
							var argsToPass = args.slice(0, args.length - 1);
							setTimeout(function() {
								callbackFunction.call(tmpthis, jProto[passfunc].apply(tmpthis, argsToPass));
							});
							return this;
						} else {
							callbackFunction = void 0;
							var curriedFunction = function curriedFunction(vector) {
								return jStat[passfunc].apply(tmpthis, [vector].concat(args));
							};
						}
						if (this.length > 1) {
							tmpthis = tmpthis.transpose();
							for (; i < tmpthis.length; i++) arr[i] = curriedFunction(tmpthis[i]);
							return arr;
						}
						return curriedFunction(this[0]);
					};
				})(funcs[i]);
			})("quantiles percentileOfScore".split(" "));
		})(jStat, Math);
		(function(jStat, Math) {
			jStat.gammaln = function gammaln(x) {
				var j = 0;
				var cof = [
					76.18009172947146,
					-86.50532032941678,
					24.01409824083091,
					-1.231739572450155,
					.001208650973866179,
					-5395239384953e-18
				];
				var ser = 1.000000000190015;
				var xx, y, tmp = (y = xx = x) + 5.5;
				tmp -= (xx + .5) * Math.log(tmp);
				for (; j < 6; j++) ser += cof[j] / ++y;
				return Math.log(2.5066282746310007 * ser / xx) - tmp;
			};
			jStat.loggam = function loggam(x) {
				var x0, x2, xp, gl, gl0;
				var k, n;
				var a = [
					.08333333333333333,
					-.002777777777777778,
					.0007936507936507937,
					-.0005952380952380952,
					.0008417508417508418,
					-.001917526917526918,
					.00641025641025641,
					-.02955065359477124,
					.1796443723688307,
					-1.3924322169059
				];
				x0 = x;
				n = 0;
				if (x == 1 || x == 2) return 0;
				if (x <= 7) {
					n = Math.floor(7 - x);
					x0 = x + n;
				}
				x2 = 1 / (x0 * x0);
				xp = 2 * Math.PI;
				gl0 = a[9];
				for (k = 8; k >= 0; k--) {
					gl0 *= x2;
					gl0 += a[k];
				}
				gl = gl0 / x0 + .5 * Math.log(xp) + (x0 - .5) * Math.log(x0) - x0;
				if (x <= 7) for (k = 1; k <= n; k++) {
					gl -= Math.log(x0 - 1);
					x0 -= 1;
				}
				return gl;
			};
			jStat.gammafn = function gammafn(x) {
				var p = [
					-1.716185138865495,
					24.76565080557592,
					-379.80425647094563,
					629.3311553128184,
					866.9662027904133,
					-31451.272968848367,
					-36144.413418691176,
					66456.14382024054
				];
				var q = [
					-30.8402300119739,
					315.35062697960416,
					-1015.1563674902192,
					-3107.771671572311,
					22538.11842098015,
					4755.846277527881,
					-134659.9598649693,
					-115132.2596755535
				];
				var fact = false;
				var n = 0;
				var xden = 0;
				var xnum = 0;
				var y = x;
				var i, z, yi, res;
				if (x > 171.6243769536076) return Infinity;
				if (y <= 0) {
					res = y % 1 + 36e-17;
					if (res) {
						fact = (!(y & 1) ? 1 : -1) * Math.PI / Math.sin(Math.PI * res);
						y = 1 - y;
					} else return Infinity;
				}
				yi = y;
				if (y < 1) z = y++;
				else z = (y -= n = (y | 0) - 1) - 1;
				for (i = 0; i < 8; ++i) {
					xnum = (xnum + p[i]) * z;
					xden = xden * z + q[i];
				}
				res = xnum / xden + 1;
				if (yi < y) res /= yi;
				else if (yi > y) for (i = 0; i < n; ++i) {
					res *= y;
					y++;
				}
				if (fact) res = fact / res;
				return res;
			};
			jStat.gammap = function gammap(a, x) {
				return jStat.lowRegGamma(a, x) * jStat.gammafn(a);
			};
			jStat.lowRegGamma = function lowRegGamma(a, x) {
				var aln = jStat.gammaln(a);
				var ap = a;
				var sum = 1 / a;
				var del = sum;
				var b = x + 1 - a;
				var c = 1 / 1e-30;
				var d = 1 / b;
				var h = d;
				var i = 1;
				var ITMAX = -~(Math.log(a >= 1 ? a : 1 / a) * 8.5 + a * .4 + 17);
				var an;
				if (x < 0 || a <= 0) return NaN;
				else if (x < a + 1) {
					for (; i <= ITMAX; i++) sum += del *= x / ++ap;
					return sum * Math.exp(-x + a * Math.log(x) - aln);
				}
				for (; i <= ITMAX; i++) {
					an = -i * (i - a);
					b += 2;
					d = an * d + b;
					c = b + an / c;
					d = 1 / d;
					h *= d * c;
				}
				return 1 - h * Math.exp(-x + a * Math.log(x) - aln);
			};
			jStat.factorialln = function factorialln(n) {
				return n < 0 ? NaN : jStat.gammaln(n + 1);
			};
			jStat.factorial = function factorial(n) {
				return n < 0 ? NaN : jStat.gammafn(n + 1);
			};
			jStat.combination = function combination(n, m) {
				return n > 170 || m > 170 ? Math.exp(jStat.combinationln(n, m)) : jStat.factorial(n) / jStat.factorial(m) / jStat.factorial(n - m);
			};
			jStat.combinationln = function combinationln(n, m) {
				return jStat.factorialln(n) - jStat.factorialln(m) - jStat.factorialln(n - m);
			};
			jStat.permutation = function permutation(n, m) {
				return jStat.factorial(n) / jStat.factorial(n - m);
			};
			jStat.betafn = function betafn(x, y) {
				if (x <= 0 || y <= 0) return void 0;
				return x + y > 170 ? Math.exp(jStat.betaln(x, y)) : jStat.gammafn(x) * jStat.gammafn(y) / jStat.gammafn(x + y);
			};
			jStat.betaln = function betaln(x, y) {
				return jStat.gammaln(x) + jStat.gammaln(y) - jStat.gammaln(x + y);
			};
			jStat.betacf = function betacf(x, a, b) {
				var fpmin = 1e-30;
				var m = 1;
				var qab = a + b;
				var qap = a + 1;
				var qam = a - 1;
				var c = 1;
				var d = 1 - qab * x / qap;
				var m2, aa, del, h;
				if (Math.abs(d) < fpmin) d = fpmin;
				d = 1 / d;
				h = d;
				for (; m <= 100; m++) {
					m2 = 2 * m;
					aa = m * (b - m) * x / ((qam + m2) * (a + m2));
					d = 1 + aa * d;
					if (Math.abs(d) < fpmin) d = fpmin;
					c = 1 + aa / c;
					if (Math.abs(c) < fpmin) c = fpmin;
					d = 1 / d;
					h *= d * c;
					aa = -(a + m) * (qab + m) * x / ((a + m2) * (qap + m2));
					d = 1 + aa * d;
					if (Math.abs(d) < fpmin) d = fpmin;
					c = 1 + aa / c;
					if (Math.abs(c) < fpmin) c = fpmin;
					d = 1 / d;
					del = d * c;
					h *= del;
					if (Math.abs(del - 1) < 3e-7) break;
				}
				return h;
			};
			jStat.gammapinv = function gammapinv(p, a) {
				var j = 0;
				var a1 = a - 1;
				var EPS = 1e-8;
				var gln = jStat.gammaln(a);
				var x, err, t, u, pp, lna1, afac;
				if (p >= 1) return Math.max(100, a + 100 * Math.sqrt(a));
				if (p <= 0) return 0;
				if (a > 1) {
					lna1 = Math.log(a1);
					afac = Math.exp(a1 * (lna1 - 1) - gln);
					pp = p < .5 ? p : 1 - p;
					t = Math.sqrt(-2 * Math.log(pp));
					x = (2.30753 + t * .27061) / (1 + t * (.99229 + t * .04481)) - t;
					if (p < .5) x = -x;
					x = Math.max(.001, a * Math.pow(1 - 1 / (9 * a) - x / (3 * Math.sqrt(a)), 3));
				} else {
					t = 1 - a * (.253 + a * .12);
					if (p < t) x = Math.pow(p / t, 1 / a);
					else x = 1 - Math.log(1 - (p - t) / (1 - t));
				}
				for (; j < 12; j++) {
					if (x <= 0) return 0;
					err = jStat.lowRegGamma(a, x) - p;
					if (a > 1) t = afac * Math.exp(-(x - a1) + a1 * (Math.log(x) - lna1));
					else t = Math.exp(-x + a1 * Math.log(x) - gln);
					u = err / t;
					x -= t = u / (1 - .5 * Math.min(1, u * ((a - 1) / x - 1)));
					if (x <= 0) x = .5 * (x + t);
					if (Math.abs(t) < EPS * x) break;
				}
				return x;
			};
			jStat.erf = function erf(x) {
				var cof = [
					-1.3026537197817094,
					.6419697923564902,
					.019476473204185836,
					-.00956151478680863,
					-.000946595344482036,
					.000366839497852761,
					42523324806907e-18,
					-20278578112534e-18,
					-1624290004647e-18,
					130365583558e-17,
					1.5626441722e-8,
					-8.5238095915e-8,
					6.529054439e-9,
					5.059343495e-9,
					-991364156e-18,
					-227365122e-18,
					96467911e-18,
					2394038e-18,
					-6886027e-18,
					894487e-18,
					313092e-18,
					-112708e-18,
					381e-18,
					7106e-18,
					-1523e-18,
					-94e-18,
					121e-18,
					-28e-18
				];
				var j = cof.length - 1;
				var isneg = false;
				var d = 0;
				var dd = 0;
				var t, ty, tmp, res;
				if (x < 0) {
					x = -x;
					isneg = true;
				}
				t = 2 / (2 + x);
				ty = 4 * t - 2;
				for (; j > 0; j--) {
					tmp = d;
					d = ty * d - dd + cof[j];
					dd = tmp;
				}
				res = t * Math.exp(-x * x + .5 * (cof[0] + ty * d) - dd);
				return isneg ? res - 1 : 1 - res;
			};
			jStat.erfc = function erfc(x) {
				return 1 - jStat.erf(x);
			};
			jStat.erfcinv = function erfcinv(p) {
				var j = 0;
				var x, err, t, pp;
				if (p >= 2) return -100;
				if (p <= 0) return 100;
				pp = p < 1 ? p : 2 - p;
				t = Math.sqrt(-2 * Math.log(pp / 2));
				x = -.70711 * ((2.30753 + t * .27061) / (1 + t * (.99229 + t * .04481)) - t);
				for (; j < 2; j++) {
					err = jStat.erfc(x) - pp;
					x += err / (1.1283791670955126 * Math.exp(-x * x) - x * err);
				}
				return p < 1 ? x : -x;
			};
			jStat.ibetainv = function ibetainv(p, a, b) {
				var EPS = 1e-8;
				var a1 = a - 1;
				var b1 = b - 1;
				var j = 0;
				var lna, lnb, pp, t, u, err, x, al, h, w, afac;
				if (p <= 0) return 0;
				if (p >= 1) return 1;
				if (a >= 1 && b >= 1) {
					pp = p < .5 ? p : 1 - p;
					t = Math.sqrt(-2 * Math.log(pp));
					x = (2.30753 + t * .27061) / (1 + t * (.99229 + t * .04481)) - t;
					if (p < .5) x = -x;
					al = (x * x - 3) / 6;
					h = 2 / (1 / (2 * a - 1) + 1 / (2 * b - 1));
					w = x * Math.sqrt(al + h) / h - (1 / (2 * b - 1) - 1 / (2 * a - 1)) * (al + 5 / 6 - 2 / (3 * h));
					x = a / (a + b * Math.exp(2 * w));
				} else {
					lna = Math.log(a / (a + b));
					lnb = Math.log(b / (a + b));
					t = Math.exp(a * lna) / a;
					u = Math.exp(b * lnb) / b;
					w = t + u;
					if (p < t / w) x = Math.pow(a * w * p, 1 / a);
					else x = 1 - Math.pow(b * w * (1 - p), 1 / b);
				}
				afac = -jStat.gammaln(a) - jStat.gammaln(b) + jStat.gammaln(a + b);
				for (; j < 10; j++) {
					if (x === 0 || x === 1) return x;
					err = jStat.ibeta(x, a, b) - p;
					t = Math.exp(a1 * Math.log(x) + b1 * Math.log(1 - x) + afac);
					u = err / t;
					x -= t = u / (1 - .5 * Math.min(1, u * (a1 / x - b1 / (1 - x))));
					if (x <= 0) x = .5 * (x + t);
					if (x >= 1) x = .5 * (x + t + 1);
					if (Math.abs(t) < EPS * x && j > 0) break;
				}
				return x;
			};
			jStat.ibeta = function ibeta(x, a, b) {
				var bt = x === 0 || x === 1 ? 0 : Math.exp(jStat.gammaln(a + b) - jStat.gammaln(a) - jStat.gammaln(b) + a * Math.log(x) + b * Math.log(1 - x));
				if (x < 0 || x > 1) return false;
				if (x < (a + 1) / (a + b + 2)) return bt * jStat.betacf(x, a, b) / a;
				return 1 - bt * jStat.betacf(1 - x, b, a) / b;
			};
			jStat.randn = function randn(n, m) {
				var u, v, x, y, q;
				if (!m) m = n;
				if (n) return jStat.create(n, m, function() {
					return jStat.randn();
				});
				do {
					u = jStat._random_fn();
					v = 1.7156 * (jStat._random_fn() - .5);
					x = u - .449871;
					y = Math.abs(v) + .386595;
					q = x * x + y * (.196 * y - .25472 * x);
				} while (q > .27597 && (q > .27846 || v * v > -4 * Math.log(u) * u * u));
				return v / u;
			};
			jStat.randg = function randg(shape, n, m) {
				var oalph = shape;
				var a1, a2, u, v, x, mat;
				if (!m) m = n;
				if (!shape) shape = 1;
				if (n) {
					mat = jStat.zeros(n, m);
					mat.alter(function() {
						return jStat.randg(shape);
					});
					return mat;
				}
				if (shape < 1) shape += 1;
				a1 = shape - 1 / 3;
				a2 = 1 / Math.sqrt(9 * a1);
				do {
					do {
						x = jStat.randn();
						v = 1 + a2 * x;
					} while (v <= 0);
					v = v * v * v;
					u = jStat._random_fn();
				} while (u > 1 - .331 * Math.pow(x, 4) && Math.log(u) > .5 * x * x + a1 * (1 - v + Math.log(v)));
				if (shape == oalph) return a1 * v;
				do
					u = jStat._random_fn();
				while (u === 0);
				return Math.pow(u, 1 / oalph) * a1 * v;
			};
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jStat.fn[passfunc] = function() {
						return jStat(jStat.map(this, function(value) {
							return jStat[passfunc](value);
						}));
					};
				})(funcs[i]);
			})("gammaln gammafn factorial factorialln".split(" "));
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jStat.fn[passfunc] = function() {
						return jStat(jStat[passfunc].apply(null, arguments));
					};
				})(funcs[i]);
			})("randn".split(" "));
		})(jStat, Math);
		(function(jStat, Math) {
			(function(list) {
				for (var i = 0; i < list.length; i++) (function(func) {
					jStat[func] = function f(a, b, c) {
						if (!(this instanceof f)) return new f(a, b, c);
						this._a = a;
						this._b = b;
						this._c = c;
						return this;
					};
					jStat.fn[func] = function(a, b, c) {
						var newthis = jStat[func](a, b, c);
						newthis.data = this;
						return newthis;
					};
					jStat[func].prototype.sample = function(arr) {
						var a = this._a;
						var b = this._b;
						var c = this._c;
						if (arr) return jStat.alter(arr, function() {
							return jStat[func].sample(a, b, c);
						});
						else return jStat[func].sample(a, b, c);
					};
					(function(vals) {
						for (var i = 0; i < vals.length; i++) (function(fnfunc) {
							jStat[func].prototype[fnfunc] = function(x) {
								var a = this._a;
								var b = this._b;
								var c = this._c;
								if (!x && x !== 0) x = this.data;
								if (typeof x !== "number") return jStat.fn.map.call(x, function(x) {
									return jStat[func][fnfunc](x, a, b, c);
								});
								return jStat[func][fnfunc](x, a, b, c);
							};
						})(vals[i]);
					})("pdf cdf inv".split(" "));
					(function(vals) {
						for (var i = 0; i < vals.length; i++) (function(fnfunc) {
							jStat[func].prototype[fnfunc] = function() {
								return jStat[func][fnfunc](this._a, this._b, this._c);
							};
						})(vals[i]);
					})("mean median mode variance".split(" "));
				})(list[i]);
			})("beta centralF cauchy chisquare exponential gamma invgamma kumaraswamy laplace lognormal noncentralt normal pareto studentt weibull uniform binomial negbin hypgeom poisson triangular tukey arcsine".split(" "));
			jStat.extend(jStat.beta, {
				pdf: function pdf(x, alpha, beta) {
					if (x > 1 || x < 0) return 0;
					if (alpha == 1 && beta == 1) return 1;
					if (alpha < 512 && beta < 512) return Math.pow(x, alpha - 1) * Math.pow(1 - x, beta - 1) / jStat.betafn(alpha, beta);
					else return Math.exp((alpha - 1) * Math.log(x) + (beta - 1) * Math.log(1 - x) - jStat.betaln(alpha, beta));
				},
				cdf: function cdf(x, alpha, beta) {
					return x > 1 || x < 0 ? (x > 1) * 1 : jStat.ibeta(x, alpha, beta);
				},
				inv: function inv(x, alpha, beta) {
					return jStat.ibetainv(x, alpha, beta);
				},
				mean: function mean(alpha, beta) {
					return alpha / (alpha + beta);
				},
				median: function median(alpha, beta) {
					return jStat.ibetainv(.5, alpha, beta);
				},
				mode: function mode(alpha, beta) {
					return (alpha - 1) / (alpha + beta - 2);
				},
				sample: function sample(alpha, beta) {
					var u = jStat.randg(alpha);
					return u / (u + jStat.randg(beta));
				},
				variance: function variance(alpha, beta) {
					return alpha * beta / (Math.pow(alpha + beta, 2) * (alpha + beta + 1));
				}
			});
			jStat.extend(jStat.centralF, {
				pdf: function pdf(x, df1, df2) {
					var p, q, f;
					if (x < 0) return 0;
					if (df1 <= 2) {
						if (x === 0 && df1 < 2) return Infinity;
						if (x === 0 && df1 === 2) return 1;
						return 1 / jStat.betafn(df1 / 2, df2 / 2) * Math.pow(df1 / df2, df1 / 2) * Math.pow(x, df1 / 2 - 1) * Math.pow(1 + df1 / df2 * x, -(df1 + df2) / 2);
					}
					p = df1 * x / (df2 + x * df1);
					q = df2 / (df2 + x * df1);
					f = df1 * q / 2;
					return f * jStat.binomial.pdf((df1 - 2) / 2, (df1 + df2 - 2) / 2, p);
				},
				cdf: function cdf(x, df1, df2) {
					if (x < 0) return 0;
					return jStat.ibeta(df1 * x / (df1 * x + df2), df1 / 2, df2 / 2);
				},
				inv: function inv(x, df1, df2) {
					return df2 / (df1 * (1 / jStat.ibetainv(x, df1 / 2, df2 / 2) - 1));
				},
				mean: function mean(df1, df2) {
					return df2 > 2 ? df2 / (df2 - 2) : void 0;
				},
				mode: function mode(df1, df2) {
					return df1 > 2 ? df2 * (df1 - 2) / (df1 * (df2 + 2)) : void 0;
				},
				sample: function sample(df1, df2) {
					var x1 = jStat.randg(df1 / 2) * 2;
					var x2 = jStat.randg(df2 / 2) * 2;
					return x1 / df1 / (x2 / df2);
				},
				variance: function variance(df1, df2) {
					if (df2 <= 4) return void 0;
					return 2 * df2 * df2 * (df1 + df2 - 2) / (df1 * (df2 - 2) * (df2 - 2) * (df2 - 4));
				}
			});
			jStat.extend(jStat.cauchy, {
				pdf: function pdf(x, local, scale) {
					if (scale < 0) return 0;
					return scale / (Math.pow(x - local, 2) + Math.pow(scale, 2)) / Math.PI;
				},
				cdf: function cdf(x, local, scale) {
					return Math.atan((x - local) / scale) / Math.PI + .5;
				},
				inv: function(p, local, scale) {
					return local + scale * Math.tan(Math.PI * (p - .5));
				},
				median: function median(local) {
					return local;
				},
				mode: function mode(local) {
					return local;
				},
				sample: function sample(local, scale) {
					return jStat.randn() * Math.sqrt(1 / (2 * jStat.randg(.5))) * scale + local;
				}
			});
			jStat.extend(jStat.chisquare, {
				pdf: function pdf(x, dof) {
					if (x < 0) return 0;
					return x === 0 && dof === 2 ? .5 : Math.exp((dof / 2 - 1) * Math.log(x) - x / 2 - dof / 2 * Math.log(2) - jStat.gammaln(dof / 2));
				},
				cdf: function cdf(x, dof) {
					if (x < 0) return 0;
					return jStat.lowRegGamma(dof / 2, x / 2);
				},
				inv: function(p, dof) {
					return 2 * jStat.gammapinv(p, .5 * dof);
				},
				mean: function(dof) {
					return dof;
				},
				median: function median(dof) {
					return dof * Math.pow(1 - 2 / (9 * dof), 3);
				},
				mode: function mode(dof) {
					return dof - 2 > 0 ? dof - 2 : 0;
				},
				sample: function sample(dof) {
					return jStat.randg(dof / 2) * 2;
				},
				variance: function variance(dof) {
					return 2 * dof;
				}
			});
			jStat.extend(jStat.exponential, {
				pdf: function pdf(x, rate) {
					return x < 0 ? 0 : rate * Math.exp(-rate * x);
				},
				cdf: function cdf(x, rate) {
					return x < 0 ? 0 : 1 - Math.exp(-rate * x);
				},
				inv: function(p, rate) {
					return -Math.log(1 - p) / rate;
				},
				mean: function(rate) {
					return 1 / rate;
				},
				median: function(rate) {
					return 1 / rate * Math.log(2);
				},
				mode: function mode() {
					return 0;
				},
				sample: function sample(rate) {
					return -1 / rate * Math.log(jStat._random_fn());
				},
				variance: function(rate) {
					return Math.pow(rate, -2);
				}
			});
			jStat.extend(jStat.gamma, {
				pdf: function pdf(x, shape, scale) {
					if (x < 0) return 0;
					return x === 0 && shape === 1 ? 1 / scale : Math.exp((shape - 1) * Math.log(x) - x / scale - jStat.gammaln(shape) - shape * Math.log(scale));
				},
				cdf: function cdf(x, shape, scale) {
					if (x < 0) return 0;
					return jStat.lowRegGamma(shape, x / scale);
				},
				inv: function(p, shape, scale) {
					return jStat.gammapinv(p, shape) * scale;
				},
				mean: function(shape, scale) {
					return shape * scale;
				},
				mode: function mode(shape, scale) {
					if (shape > 1) return (shape - 1) * scale;
				},
				sample: function sample(shape, scale) {
					return jStat.randg(shape) * scale;
				},
				variance: function variance(shape, scale) {
					return shape * scale * scale;
				}
			});
			jStat.extend(jStat.invgamma, {
				pdf: function pdf(x, shape, scale) {
					if (x <= 0) return 0;
					return Math.exp(-(shape + 1) * Math.log(x) - scale / x - jStat.gammaln(shape) + shape * Math.log(scale));
				},
				cdf: function cdf(x, shape, scale) {
					if (x <= 0) return 0;
					return 1 - jStat.lowRegGamma(shape, scale / x);
				},
				inv: function(p, shape, scale) {
					return scale / jStat.gammapinv(1 - p, shape);
				},
				mean: function(shape, scale) {
					return shape > 1 ? scale / (shape - 1) : void 0;
				},
				mode: function mode(shape, scale) {
					return scale / (shape + 1);
				},
				sample: function sample(shape, scale) {
					return scale / jStat.randg(shape);
				},
				variance: function variance(shape, scale) {
					if (shape <= 2) return void 0;
					return scale * scale / ((shape - 1) * (shape - 1) * (shape - 2));
				}
			});
			jStat.extend(jStat.kumaraswamy, {
				pdf: function pdf(x, alpha, beta) {
					if (x === 0 && alpha === 1) return beta;
					else if (x === 1 && beta === 1) return alpha;
					return Math.exp(Math.log(alpha) + Math.log(beta) + (alpha - 1) * Math.log(x) + (beta - 1) * Math.log(1 - Math.pow(x, alpha)));
				},
				cdf: function cdf(x, alpha, beta) {
					if (x < 0) return 0;
					else if (x > 1) return 1;
					return 1 - Math.pow(1 - Math.pow(x, alpha), beta);
				},
				inv: function inv(p, alpha, beta) {
					return Math.pow(1 - Math.pow(1 - p, 1 / beta), 1 / alpha);
				},
				mean: function(alpha, beta) {
					return beta * jStat.gammafn(1 + 1 / alpha) * jStat.gammafn(beta) / jStat.gammafn(1 + 1 / alpha + beta);
				},
				median: function median(alpha, beta) {
					return Math.pow(1 - Math.pow(2, -1 / beta), 1 / alpha);
				},
				mode: function mode(alpha, beta) {
					if (!(alpha >= 1 && beta >= 1 && alpha !== 1 && beta !== 1)) return void 0;
					return Math.pow((alpha - 1) / (alpha * beta - 1), 1 / alpha);
				},
				variance: function variance() {
					throw new Error("variance not yet implemented");
				}
			});
			jStat.extend(jStat.lognormal, {
				pdf: function pdf(x, mu, sigma) {
					if (x <= 0) return 0;
					return Math.exp(-Math.log(x) - .5 * Math.log(2 * Math.PI) - Math.log(sigma) - Math.pow(Math.log(x) - mu, 2) / (2 * sigma * sigma));
				},
				cdf: function cdf(x, mu, sigma) {
					if (x < 0) return 0;
					return .5 + .5 * jStat.erf((Math.log(x) - mu) / Math.sqrt(2 * sigma * sigma));
				},
				inv: function(p, mu, sigma) {
					return Math.exp(-1.4142135623730951 * sigma * jStat.erfcinv(2 * p) + mu);
				},
				mean: function mean(mu, sigma) {
					return Math.exp(mu + sigma * sigma / 2);
				},
				median: function median(mu) {
					return Math.exp(mu);
				},
				mode: function mode(mu, sigma) {
					return Math.exp(mu - sigma * sigma);
				},
				sample: function sample(mu, sigma) {
					return Math.exp(jStat.randn() * sigma + mu);
				},
				variance: function variance(mu, sigma) {
					return (Math.exp(sigma * sigma) - 1) * Math.exp(2 * mu + sigma * sigma);
				}
			});
			jStat.extend(jStat.noncentralt, {
				pdf: function pdf(x, dof, ncp) {
					var tol = 1e-14;
					if (Math.abs(ncp) < tol) return jStat.studentt.pdf(x, dof);
					if (Math.abs(x) < tol) return Math.exp(jStat.gammaln((dof + 1) / 2) - ncp * ncp / 2 - .5 * Math.log(Math.PI * dof) - jStat.gammaln(dof / 2));
					return dof / x * (jStat.noncentralt.cdf(x * Math.sqrt(1 + 2 / dof), dof + 2, ncp) - jStat.noncentralt.cdf(x, dof, ncp));
				},
				cdf: function cdf(x, dof, ncp) {
					var tol = 1e-14;
					var min_iterations = 200;
					if (Math.abs(ncp) < tol) return jStat.studentt.cdf(x, dof);
					var flip = false;
					if (x < 0) {
						flip = true;
						ncp = -ncp;
					}
					var prob = jStat.normal.cdf(-ncp, 0, 1);
					var value = tol + 1;
					var lastvalue = value;
					var y = x * x / (x * x + dof);
					var j = 0;
					var p = Math.exp(-ncp * ncp / 2);
					var q = Math.exp(-ncp * ncp / 2 - .5 * Math.log(2) - jStat.gammaln(3 / 2)) * ncp;
					while (j < min_iterations || lastvalue > tol || value > tol) {
						lastvalue = value;
						if (j > 0) {
							p *= ncp * ncp / (2 * j);
							q *= ncp * ncp / (2 * (j + 1 / 2));
						}
						value = p * jStat.beta.cdf(y, j + .5, dof / 2) + q * jStat.beta.cdf(y, j + 1, dof / 2);
						prob += .5 * value;
						j++;
					}
					return flip ? 1 - prob : prob;
				}
			});
			jStat.extend(jStat.normal, {
				pdf: function pdf(x, mean, std) {
					return Math.exp(-.5 * Math.log(2 * Math.PI) - Math.log(std) - Math.pow(x - mean, 2) / (2 * std * std));
				},
				cdf: function cdf(x, mean, std) {
					return .5 * (1 + jStat.erf((x - mean) / Math.sqrt(2 * std * std)));
				},
				inv: function(p, mean, std) {
					return -1.4142135623730951 * std * jStat.erfcinv(2 * p) + mean;
				},
				mean: function(mean) {
					return mean;
				},
				median: function median(mean) {
					return mean;
				},
				mode: function(mean) {
					return mean;
				},
				sample: function sample(mean, std) {
					return jStat.randn() * std + mean;
				},
				variance: function(mean, std) {
					return std * std;
				}
			});
			jStat.extend(jStat.pareto, {
				pdf: function pdf(x, scale, shape) {
					if (x < scale) return 0;
					return shape * Math.pow(scale, shape) / Math.pow(x, shape + 1);
				},
				cdf: function cdf(x, scale, shape) {
					if (x < scale) return 0;
					return 1 - Math.pow(scale / x, shape);
				},
				inv: function inv(p, scale, shape) {
					return scale / Math.pow(1 - p, 1 / shape);
				},
				mean: function mean(scale, shape) {
					if (shape <= 1) return void 0;
					return shape * Math.pow(scale, shape) / (shape - 1);
				},
				median: function median(scale, shape) {
					return scale * (shape * Math.SQRT2);
				},
				mode: function mode(scale) {
					return scale;
				},
				variance: function(scale, shape) {
					if (shape <= 2) return void 0;
					return scale * scale * shape / (Math.pow(shape - 1, 2) * (shape - 2));
				}
			});
			jStat.extend(jStat.studentt, {
				pdf: function pdf(x, dof) {
					dof = dof > 1e100 ? 1e100 : dof;
					return 1 / (Math.sqrt(dof) * jStat.betafn(.5, dof / 2)) * Math.pow(1 + x * x / dof, -((dof + 1) / 2));
				},
				cdf: function cdf(x, dof) {
					var dof2 = dof / 2;
					return jStat.ibeta((x + Math.sqrt(x * x + dof)) / (2 * Math.sqrt(x * x + dof)), dof2, dof2);
				},
				inv: function(p, dof) {
					var x = jStat.ibetainv(2 * Math.min(p, 1 - p), .5 * dof, .5);
					x = Math.sqrt(dof * (1 - x) / x);
					return p > .5 ? x : -x;
				},
				mean: function mean(dof) {
					return dof > 1 ? 0 : void 0;
				},
				median: function median() {
					return 0;
				},
				mode: function mode() {
					return 0;
				},
				sample: function sample(dof) {
					return jStat.randn() * Math.sqrt(dof / (2 * jStat.randg(dof / 2)));
				},
				variance: function variance(dof) {
					return dof > 2 ? dof / (dof - 2) : dof > 1 ? Infinity : void 0;
				}
			});
			jStat.extend(jStat.weibull, {
				pdf: function pdf(x, scale, shape) {
					if (x < 0 || scale < 0 || shape < 0) return 0;
					return shape / scale * Math.pow(x / scale, shape - 1) * Math.exp(-Math.pow(x / scale, shape));
				},
				cdf: function cdf(x, scale, shape) {
					return x < 0 ? 0 : 1 - Math.exp(-Math.pow(x / scale, shape));
				},
				inv: function(p, scale, shape) {
					return scale * Math.pow(-Math.log(1 - p), 1 / shape);
				},
				mean: function(scale, shape) {
					return scale * jStat.gammafn(1 + 1 / shape);
				},
				median: function median(scale, shape) {
					return scale * Math.pow(Math.log(2), 1 / shape);
				},
				mode: function mode(scale, shape) {
					if (shape <= 1) return 0;
					return scale * Math.pow((shape - 1) / shape, 1 / shape);
				},
				sample: function sample(scale, shape) {
					return scale * Math.pow(-Math.log(jStat._random_fn()), 1 / shape);
				},
				variance: function variance(scale, shape) {
					return scale * scale * jStat.gammafn(1 + 2 / shape) - Math.pow(jStat.weibull.mean(scale, shape), 2);
				}
			});
			jStat.extend(jStat.uniform, {
				pdf: function pdf(x, a, b) {
					return x < a || x > b ? 0 : 1 / (b - a);
				},
				cdf: function cdf(x, a, b) {
					if (x < a) return 0;
					else if (x < b) return (x - a) / (b - a);
					return 1;
				},
				inv: function(p, a, b) {
					return a + p * (b - a);
				},
				mean: function mean(a, b) {
					return .5 * (a + b);
				},
				median: function median(a, b) {
					return jStat.mean(a, b);
				},
				mode: function mode() {
					throw new Error("mode is not yet implemented");
				},
				sample: function sample(a, b) {
					return a / 2 + b / 2 + (b / 2 - a / 2) * (2 * jStat._random_fn() - 1);
				},
				variance: function variance(a, b) {
					return Math.pow(b - a, 2) / 12;
				}
			});
			function betinc(x, a, b, eps) {
				var a0 = 0;
				var b0 = 1;
				var a1 = 1;
				var b1 = 1;
				var m9 = 0;
				var a2 = 0;
				var c9;
				while (Math.abs((a1 - a2) / a1) > eps) {
					a2 = a1;
					c9 = -(a + m9) * (a + b + m9) * x / (a + 2 * m9) / (a + 2 * m9 + 1);
					a0 = a1 + c9 * a0;
					b0 = b1 + c9 * b0;
					m9 = m9 + 1;
					c9 = m9 * (b - m9) * x / (a + 2 * m9 - 1) / (a + 2 * m9);
					a1 = a0 + c9 * a1;
					b1 = b0 + c9 * b1;
					a0 = a0 / b1;
					b0 = b0 / b1;
					a1 = a1 / b1;
					b1 = 1;
				}
				return a1 / a;
			}
			jStat.extend(jStat.binomial, {
				pdf: function pdf(k, n, p) {
					return p === 0 || p === 1 ? n * p === k ? 1 : 0 : jStat.combination(n, k) * Math.pow(p, k) * Math.pow(1 - p, n - k);
				},
				cdf: function cdf(x, n, p) {
					var betacdf;
					var eps = 1e-10;
					if (x < 0) return 0;
					if (x >= n) return 1;
					if (p < 0 || p > 1 || n <= 0) return NaN;
					x = Math.floor(x);
					var z = p;
					var a = x + 1;
					var b = n - x;
					var s = a + b;
					var bt = Math.exp(jStat.gammaln(s) - jStat.gammaln(b) - jStat.gammaln(a) + a * Math.log(z) + b * Math.log(1 - z));
					if (z < (a + 1) / (s + 2)) betacdf = bt * betinc(z, a, b, eps);
					else betacdf = 1 - bt * betinc(1 - z, b, a, eps);
					return Math.round((1 - betacdf) * (1 / eps)) / (1 / eps);
				}
			});
			jStat.extend(jStat.negbin, {
				pdf: function pdf(k, r, p) {
					if (k !== k >>> 0) return false;
					if (k < 0) return 0;
					return jStat.combination(k + r - 1, r - 1) * Math.pow(1 - p, k) * Math.pow(p, r);
				},
				cdf: function cdf(x, r, p) {
					var sum = 0, k = 0;
					if (x < 0) return 0;
					for (; k <= x; k++) sum += jStat.negbin.pdf(k, r, p);
					return sum;
				}
			});
			jStat.extend(jStat.hypgeom, {
				pdf: function pdf(k, N, m, n) {
					if (k !== k | 0) return false;
					else if (k < 0 || k < m - (N - n)) return 0;
					else if (k > n || k > m) return 0;
					else if (m * 2 > N) {
						if (n * 2 > N) return jStat.hypgeom.pdf(N - m - n + k, N, N - m, N - n);
						else return jStat.hypgeom.pdf(n - k, N, N - m, n);
					} else if (n * 2 > N) return jStat.hypgeom.pdf(m - k, N, m, N - n);
					else if (m < n) return jStat.hypgeom.pdf(k, N, n, m);
					else {
						var scaledPDF = 1;
						var samplesDone = 0;
						for (var i = 0; i < k; i++) {
							while (scaledPDF > 1 && samplesDone < n) {
								scaledPDF *= 1 - m / (N - samplesDone);
								samplesDone++;
							}
							scaledPDF *= (n - i) * (m - i) / ((i + 1) * (N - m - n + i + 1));
						}
						for (; samplesDone < n; samplesDone++) scaledPDF *= 1 - m / (N - samplesDone);
						return Math.min(1, Math.max(0, scaledPDF));
					}
				},
				cdf: function cdf(x, N, m, n) {
					if (x < 0 || x < m - (N - n)) return 0;
					else if (x >= n || x >= m) return 1;
					else if (m * 2 > N) {
						if (n * 2 > N) return jStat.hypgeom.cdf(N - m - n + x, N, N - m, N - n);
						else return 1 - jStat.hypgeom.cdf(n - x - 1, N, N - m, n);
					} else if (n * 2 > N) return 1 - jStat.hypgeom.cdf(m - x - 1, N, m, N - n);
					else if (m < n) return jStat.hypgeom.cdf(x, N, n, m);
					else {
						var scaledCDF = 1;
						var scaledPDF = 1;
						var samplesDone = 0;
						for (var i = 0; i < x; i++) {
							while (scaledCDF > 1 && samplesDone < n) {
								var factor = 1 - m / (N - samplesDone);
								scaledPDF *= factor;
								scaledCDF *= factor;
								samplesDone++;
							}
							scaledPDF *= (n - i) * (m - i) / ((i + 1) * (N - m - n + i + 1));
							scaledCDF += scaledPDF;
						}
						for (; samplesDone < n; samplesDone++) scaledCDF *= 1 - m / (N - samplesDone);
						return Math.min(1, Math.max(0, scaledCDF));
					}
				}
			});
			jStat.extend(jStat.poisson, {
				pdf: function pdf(k, l) {
					if (l < 0 || k % 1 !== 0 || k < 0) return 0;
					return Math.pow(l, k) * Math.exp(-l) / jStat.factorial(k);
				},
				cdf: function cdf(x, l) {
					var sumarr = [], k = 0;
					if (x < 0) return 0;
					for (; k <= x; k++) sumarr.push(jStat.poisson.pdf(k, l));
					return jStat.sum(sumarr);
				},
				mean: function(l) {
					return l;
				},
				variance: function(l) {
					return l;
				},
				sampleSmall: function sampleSmall(l) {
					var p = 1, k = 0, L = Math.exp(-l);
					do {
						k++;
						p *= jStat._random_fn();
					} while (p > L);
					return k - 1;
				},
				sampleLarge: function sampleLarge(l) {
					var lam = l;
					var k;
					var U, V, slam = Math.sqrt(lam), loglam = Math.log(lam), a, b = .931 + 2.53 * slam, invalpha, vr, us;
					a = -.059 + .02483 * b;
					invalpha = 1.1239 + 1.1328 / (b - 3.4);
					vr = .9277 - 3.6224 / (b - 2);
					while (1) {
						U = Math.random() - .5;
						V = Math.random();
						us = .5 - Math.abs(U);
						k = Math.floor((2 * a / us + b) * U + lam + .43);
						if (us >= .07 && V <= vr) return k;
						if (k < 0 || us < .013 && V > us) continue;
						if (Math.log(V) + Math.log(invalpha) - Math.log(a / (us * us) + b) <= -lam + k * loglam - jStat.loggam(k + 1)) return k;
					}
				},
				sample: function sample(l) {
					if (l < 10) return this.sampleSmall(l);
					else return this.sampleLarge(l);
				}
			});
			jStat.extend(jStat.triangular, {
				pdf: function pdf(x, a, b, c) {
					if (b <= a || c < a || c > b) return NaN;
					else if (x < a || x > b) return 0;
					else if (x < c) return 2 * (x - a) / ((b - a) * (c - a));
					else if (x === c) return 2 / (b - a);
					else return 2 * (b - x) / ((b - a) * (b - c));
				},
				cdf: function cdf(x, a, b, c) {
					if (b <= a || c < a || c > b) return NaN;
					if (x <= a) return 0;
					else if (x >= b) return 1;
					if (x <= c) return Math.pow(x - a, 2) / ((b - a) * (c - a));
					else return 1 - Math.pow(b - x, 2) / ((b - a) * (b - c));
				},
				inv: function inv(p, a, b, c) {
					if (b <= a || c < a || c > b) return NaN;
					else if (p <= (c - a) / (b - a)) return a + (b - a) * Math.sqrt(p * ((c - a) / (b - a)));
					else return a + (b - a) * (1 - Math.sqrt((1 - p) * (1 - (c - a) / (b - a))));
				},
				mean: function mean(a, b, c) {
					return (a + b + c) / 3;
				},
				median: function median(a, b, c) {
					if (c <= (a + b) / 2) return b - Math.sqrt((b - a) * (b - c)) / Math.sqrt(2);
					else if (c > (a + b) / 2) return a + Math.sqrt((b - a) * (c - a)) / Math.sqrt(2);
				},
				mode: function mode(a, b, c) {
					return c;
				},
				sample: function sample(a, b, c) {
					var u = jStat._random_fn();
					if (u < (c - a) / (b - a)) return a + Math.sqrt(u * (b - a) * (c - a));
					return b - Math.sqrt((1 - u) * (b - a) * (b - c));
				},
				variance: function variance(a, b, c) {
					return (a * a + b * b + c * c - a * b - a * c - b * c) / 18;
				}
			});
			jStat.extend(jStat.arcsine, {
				pdf: function pdf(x, a, b) {
					if (b <= a) return NaN;
					return x <= a || x >= b ? 0 : 2 / Math.PI * Math.pow(Math.pow(b - a, 2) - Math.pow(2 * x - a - b, 2), -.5);
				},
				cdf: function cdf(x, a, b) {
					if (x < a) return 0;
					else if (x < b) return 2 / Math.PI * Math.asin(Math.sqrt((x - a) / (b - a)));
					return 1;
				},
				inv: function(p, a, b) {
					return a + (.5 - .5 * Math.cos(Math.PI * p)) * (b - a);
				},
				mean: function mean(a, b) {
					if (b <= a) return NaN;
					return (a + b) / 2;
				},
				median: function median(a, b) {
					if (b <= a) return NaN;
					return (a + b) / 2;
				},
				mode: function mode() {
					throw new Error("mode is not yet implemented");
				},
				sample: function sample(a, b) {
					return (a + b) / 2 + (b - a) / 2 * Math.sin(2 * Math.PI * jStat.uniform.sample(0, 1));
				},
				variance: function variance(a, b) {
					if (b <= a) return NaN;
					return Math.pow(b - a, 2) / 8;
				}
			});
			function laplaceSign(x) {
				return x / Math.abs(x);
			}
			jStat.extend(jStat.laplace, {
				pdf: function pdf(x, mu, b) {
					return b <= 0 ? 0 : Math.exp(-Math.abs(x - mu) / b) / (2 * b);
				},
				cdf: function cdf(x, mu, b) {
					if (b <= 0) return 0;
					if (x < mu) return .5 * Math.exp((x - mu) / b);
					else return 1 - .5 * Math.exp(-(x - mu) / b);
				},
				mean: function(mu) {
					return mu;
				},
				median: function(mu) {
					return mu;
				},
				mode: function(mu) {
					return mu;
				},
				variance: function(mu, b) {
					return 2 * b * b;
				},
				sample: function sample(mu, b) {
					var u = jStat._random_fn() - .5;
					return mu - b * laplaceSign(u) * Math.log(1 - 2 * Math.abs(u));
				}
			});
			function tukeyWprob(w, rr, cc) {
				var nleg = 12;
				var ihalf = 6;
				var C1 = -30;
				var C2 = -50;
				var C3 = 60;
				var bb = 8;
				var wlar = 3;
				var wincr1 = 2;
				var wincr2 = 3;
				var xleg = [
					.9815606342467192,
					.9041172563704749,
					.7699026741943047,
					.5873179542866175,
					.3678314989981802,
					.1252334085114689
				];
				var aleg = [
					.04717533638651183,
					.10693932599531843,
					.16007832854334622,
					.20316742672306592,
					.2334925365383548,
					.24914704581340277
				];
				var qsqz = w * .5;
				if (qsqz >= bb) return 1;
				var pr_w = 2 * jStat.normal.cdf(qsqz, 0, 1, 1, 0) - 1;
				if (pr_w >= Math.exp(C2 / cc)) pr_w = Math.pow(pr_w, cc);
				else pr_w = 0;
				var wincr;
				if (w > wlar) wincr = wincr1;
				else wincr = wincr2;
				var blb = qsqz;
				var binc = (bb - qsqz) / wincr;
				var bub = blb + binc;
				var einsum = 0;
				var cc1 = cc - 1;
				for (var wi = 1; wi <= wincr; wi++) {
					var elsum = 0;
					var a = .5 * (bub + blb);
					var b = .5 * (bub - blb);
					for (var jj = 1; jj <= nleg; jj++) {
						var j, xx;
						if (ihalf < jj) {
							j = nleg - jj + 1;
							xx = xleg[j - 1];
						} else {
							j = jj;
							xx = -xleg[j - 1];
						}
						var ac = a + b * xx;
						var qexpo = ac * ac;
						if (qexpo > C3) break;
						var pplus = 2 * jStat.normal.cdf(ac, 0, 1, 1, 0);
						var pminus = 2 * jStat.normal.cdf(ac, w, 1, 1, 0);
						var rinsum = pplus * .5 - pminus * .5;
						if (rinsum >= Math.exp(C1 / cc1)) {
							rinsum = aleg[j - 1] * Math.exp(-(.5 * qexpo)) * Math.pow(rinsum, cc1);
							elsum += rinsum;
						}
					}
					elsum *= 2 * b * cc / Math.sqrt(2 * Math.PI);
					einsum += elsum;
					blb = bub;
					bub += binc;
				}
				pr_w += einsum;
				if (pr_w <= Math.exp(C1 / rr)) return 0;
				pr_w = Math.pow(pr_w, rr);
				if (pr_w >= 1) return 1;
				return pr_w;
			}
			function tukeyQinv(p, c, v) {
				var p0 = .322232421088;
				var q0 = .099348462606;
				var p1 = -1;
				var q1 = .588581570495;
				var p2 = -.342242088547;
				var q2 = .531103462366;
				var p3 = -.204231210125;
				var q3 = .10353775285;
				var p4 = -453642210148e-16;
				var q4 = .0038560700634;
				var c1 = .8832;
				var c2 = .2368;
				var c3 = 1.214;
				var c4 = 1.208;
				var c5 = 1.4142;
				var vmax = 120;
				var ps = .5 - .5 * p;
				var yi = Math.sqrt(Math.log(1 / (ps * ps)));
				var t = yi + ((((yi * p4 + p3) * yi + p2) * yi + p1) * yi + p0) / ((((yi * q4 + q3) * yi + q2) * yi + q1) * yi + q0);
				if (v < vmax) t += (t * t * t + t) / v / 4;
				var q = c1 - c2 * t;
				if (v < vmax) q += -c3 / v + c4 * t / v;
				return t * (q * Math.log(c - 1) + c5);
			}
			jStat.extend(jStat.tukey, {
				cdf: function cdf(q, nmeans, df) {
					var rr = 1;
					var cc = nmeans;
					var nlegq = 16;
					var ihalfq = 8;
					var eps1 = -30;
					var eps2 = 1e-14;
					var dhaf = 100;
					var dquar = 800;
					var deigh = 5e3;
					var dlarg = 25e3;
					var ulen1 = 1;
					var ulen2 = .5;
					var ulen3 = .25;
					var ulen4 = .125;
					var xlegq = [
						.9894009349916499,
						.9445750230732326,
						.8656312023878318,
						.755404408355003,
						.6178762444026438,
						.45801677765722737,
						.2816035507792589,
						.09501250983763744
					];
					var alegq = [
						.027152459411754096,
						.062253523938647894,
						.09515851168249279,
						.12462897125553388,
						.14959598881657674,
						.16915651939500254,
						.18260341504492358,
						.1894506104550685
					];
					if (q <= 0) return 0;
					if (df < 2 || rr < 1 || cc < 2) return NaN;
					if (!Number.isFinite(q)) return 1;
					if (df > dlarg) return tukeyWprob(q, rr, cc);
					var f2 = df * .5;
					var f2lf = f2 * Math.log(df) - df * Math.log(2) - jStat.gammaln(f2);
					var f21 = f2 - 1;
					var ff4 = df * .25;
					var ulen;
					if (df <= dhaf) ulen = ulen1;
					else if (df <= dquar) ulen = ulen2;
					else if (df <= deigh) ulen = ulen3;
					else ulen = ulen4;
					f2lf += Math.log(ulen);
					var ans = 0;
					for (var i = 1; i <= 50; i++) {
						var otsum = 0;
						var twa1 = (2 * i - 1) * ulen;
						for (var jj = 1; jj <= nlegq; jj++) {
							var j, t1;
							if (ihalfq < jj) {
								j = jj - ihalfq - 1;
								t1 = f2lf + f21 * Math.log(twa1 + xlegq[j] * ulen) - (xlegq[j] * ulen + twa1) * ff4;
							} else {
								j = jj - 1;
								t1 = f2lf + f21 * Math.log(twa1 - xlegq[j] * ulen) + (xlegq[j] * ulen - twa1) * ff4;
							}
							var qsqz;
							if (t1 >= eps1) {
								if (ihalfq < jj) qsqz = q * Math.sqrt((xlegq[j] * ulen + twa1) * .5);
								else qsqz = q * Math.sqrt((-(xlegq[j] * ulen) + twa1) * .5);
								var rotsum = tukeyWprob(qsqz, rr, cc) * alegq[j] * Math.exp(t1);
								otsum += rotsum;
							}
						}
						if (i * ulen >= 1 && otsum <= eps2) break;
						ans += otsum;
					}
					if (otsum > eps2) throw new Error("tukey.cdf failed to converge");
					if (ans > 1) ans = 1;
					return ans;
				},
				inv: function(p, nmeans, df) {
					var rr = 1;
					var cc = nmeans;
					var eps = 1e-4;
					var maxiter = 50;
					if (df < 2 || rr < 1 || cc < 2) return NaN;
					if (p < 0 || p > 1) return NaN;
					if (p === 0) return 0;
					if (p === 1) return Infinity;
					var x0 = tukeyQinv(p, cc, df);
					var valx0 = jStat.tukey.cdf(x0, nmeans, df) - p;
					var x1;
					if (valx0 > 0) x1 = Math.max(0, x0 - 1);
					else x1 = x0 + 1;
					var valx1 = jStat.tukey.cdf(x1, nmeans, df) - p;
					var ans;
					for (var iter = 1; iter < maxiter; iter++) {
						ans = x1 - valx1 * (x1 - x0) / (valx1 - valx0);
						valx0 = valx1;
						x0 = x1;
						if (ans < 0) {
							ans = 0;
							valx1 = -p;
						}
						valx1 = jStat.tukey.cdf(ans, nmeans, df) - p;
						x1 = ans;
						if (Math.abs(x1 - x0) < eps) return ans;
					}
					throw new Error("tukey.inv failed to converge");
				}
			});
		})(jStat, Math);
		(function(jStat, Math) {
			var push = Array.prototype.push;
			var isArray = jStat.utils.isArray;
			function isUsable(arg) {
				return isArray(arg) || arg instanceof jStat;
			}
			jStat.extend({
				add: function add(arr, arg) {
					if (isUsable(arg)) {
						if (!isUsable(arg[0])) arg = [arg];
						return jStat.map(arr, function(value, row, col) {
							return value + arg[row][col];
						});
					}
					return jStat.map(arr, function(value) {
						return value + arg;
					});
				},
				subtract: function subtract(arr, arg) {
					if (isUsable(arg)) {
						if (!isUsable(arg[0])) arg = [arg];
						return jStat.map(arr, function(value, row, col) {
							return value - arg[row][col] || 0;
						});
					}
					return jStat.map(arr, function(value) {
						return value - arg;
					});
				},
				divide: function divide(arr, arg) {
					if (isUsable(arg)) {
						if (!isUsable(arg[0])) arg = [arg];
						return jStat.multiply(arr, jStat.inv(arg));
					}
					return jStat.map(arr, function(value) {
						return value / arg;
					});
				},
				multiply: function multiply(arr, arg) {
					var row, col, nrescols, sum, nrow, ncol, res, rescols;
					if (arr.length === void 0 && arg.length === void 0) return arr * arg;
					nrow = arr.length, ncol = arr[0].length, res = jStat.zeros(nrow, nrescols = isUsable(arg) ? arg[0].length : ncol), rescols = 0;
					if (isUsable(arg)) {
						for (; rescols < nrescols; rescols++) for (row = 0; row < nrow; row++) {
							sum = 0;
							for (col = 0; col < ncol; col++) sum += arr[row][col] * arg[col][rescols];
							res[row][rescols] = sum;
						}
						return nrow === 1 && rescols === 1 ? res[0][0] : res;
					}
					return jStat.map(arr, function(value) {
						return value * arg;
					});
				},
				outer: function outer(A, B) {
					return jStat.multiply(A.map(function(t) {
						return [t];
					}), [B]);
				},
				dot: function dot(arr, arg) {
					if (!isUsable(arr[0])) arr = [arr];
					if (!isUsable(arg[0])) arg = [arg];
					var left = arr[0].length === 1 && arr.length !== 1 ? jStat.transpose(arr) : arr, right = arg[0].length === 1 && arg.length !== 1 ? jStat.transpose(arg) : arg, res = [], row = 0, nrow = left.length, ncol = left[0].length, sum, col;
					for (; row < nrow; row++) {
						res[row] = [];
						sum = 0;
						for (col = 0; col < ncol; col++) sum += left[row][col] * right[row][col];
						res[row] = sum;
					}
					return res.length === 1 ? res[0] : res;
				},
				pow: function pow(arr, arg) {
					return jStat.map(arr, function(value) {
						return Math.pow(value, arg);
					});
				},
				exp: function exp(arr) {
					return jStat.map(arr, function(value) {
						return Math.exp(value);
					});
				},
				log: function exp(arr) {
					return jStat.map(arr, function(value) {
						return Math.log(value);
					});
				},
				abs: function abs(arr) {
					return jStat.map(arr, function(value) {
						return Math.abs(value);
					});
				},
				norm: function norm(arr, p) {
					var nnorm = 0, i = 0;
					if (isNaN(p)) p = 2;
					if (isUsable(arr[0])) arr = arr[0];
					for (; i < arr.length; i++) nnorm += Math.pow(Math.abs(arr[i]), p);
					return Math.pow(nnorm, 1 / p);
				},
				angle: function angle(arr, arg) {
					return Math.acos(jStat.dot(arr, arg) / (jStat.norm(arr) * jStat.norm(arg)));
				},
				aug: function aug(a, b) {
					var newarr = [];
					var i = 0;
					for (; i < a.length; i++) newarr.push(a[i].slice());
					for (i = 0; i < newarr.length; i++) push.apply(newarr[i], b[i]);
					return newarr;
				},
				inv: function inv(a) {
					var rows = a.length;
					var cols = a[0].length;
					var b = jStat.identity(rows, cols);
					var c = jStat.gauss_jordan(a, b);
					var result = [];
					var i = 0;
					var j;
					for (; i < rows; i++) {
						result[i] = [];
						for (j = cols; j < c[0].length; j++) result[i][j - cols] = c[i][j];
					}
					return result;
				},
				det: function det(a) {
					if (a.length === 2) return a[0][0] * a[1][1] - a[0][1] * a[1][0];
					var determinant = 0;
					for (var i = 0; i < a.length; i++) {
						var submatrix = [];
						for (var row = 1; row < a.length; row++) {
							submatrix[row - 1] = [];
							for (var col = 0; col < a.length; col++) if (col < i) submatrix[row - 1][col] = a[row][col];
							else if (col > i) submatrix[row - 1][col - 1] = a[row][col];
						}
						var sign = i % 2 ? -1 : 1;
						determinant += det(submatrix) * a[0][i] * sign;
					}
					return determinant;
				},
				gauss_elimination: function gauss_elimination(a, b) {
					var i = 0, j = 0, n = a.length, m = a[0].length, factor = 1, sum = 0, x = [], maug, pivot, temp, k;
					a = jStat.aug(a, b);
					maug = a[0].length;
					for (i = 0; i < n; i++) {
						pivot = a[i][i];
						j = i;
						for (k = i + 1; k < m; k++) if (pivot < Math.abs(a[k][i])) {
							pivot = a[k][i];
							j = k;
						}
						if (j != i) for (k = 0; k < maug; k++) {
							temp = a[i][k];
							a[i][k] = a[j][k];
							a[j][k] = temp;
						}
						for (j = i + 1; j < n; j++) {
							factor = a[j][i] / a[i][i];
							for (k = i; k < maug; k++) a[j][k] = a[j][k] - factor * a[i][k];
						}
					}
					for (i = n - 1; i >= 0; i--) {
						sum = 0;
						for (j = i + 1; j <= n - 1; j++) sum = sum + x[j] * a[i][j];
						x[i] = (a[i][maug - 1] - sum) / a[i][i];
					}
					return x;
				},
				gauss_jordan: function gauss_jordan(a, b) {
					var m = jStat.aug(a, b);
					var h = m.length;
					var w = m[0].length;
					var c = 0;
					var x, y = 0, y2;
					for (; y < h; y++) {
						var maxrow = y;
						for (y2 = y + 1; y2 < h; y2++) if (Math.abs(m[y2][y]) > Math.abs(m[maxrow][y])) maxrow = y2;
						var tmp = m[y];
						m[y] = m[maxrow];
						m[maxrow] = tmp;
						for (y2 = y + 1; y2 < h; y2++) {
							c = m[y2][y] / m[y][y];
							for (x = y; x < w; x++) m[y2][x] -= m[y][x] * c;
						}
					}
					for (y = h - 1; y >= 0; y--) {
						c = m[y][y];
						for (y2 = 0; y2 < y; y2++) for (x = w - 1; x > y - 1; x--) m[y2][x] -= m[y][x] * m[y2][y] / c;
						m[y][y] /= c;
						for (x = h; x < w; x++) m[y][x] /= c;
					}
					return m;
				},
				triaUpSolve: function triaUpSolve(A, b) {
					var size = A[0].length;
					var x = jStat.zeros(1, size)[0];
					var parts;
					var matrix_mode = false;
					if (b[0].length != void 0) {
						b = b.map(function(i) {
							return i[0];
						});
						matrix_mode = true;
					}
					jStat.arange(size - 1, -1, -1).forEach(function(i) {
						parts = jStat.arange(i + 1, size).map(function(j) {
							return x[j] * A[i][j];
						});
						x[i] = (b[i] - jStat.sum(parts)) / A[i][i];
					});
					if (matrix_mode) return x.map(function(i) {
						return [i];
					});
					return x;
				},
				triaLowSolve: function triaLowSolve(A, b) {
					var size = A[0].length;
					var x = jStat.zeros(1, size)[0];
					var parts;
					var matrix_mode = false;
					if (b[0].length != void 0) {
						b = b.map(function(i) {
							return i[0];
						});
						matrix_mode = true;
					}
					jStat.arange(size).forEach(function(i) {
						parts = jStat.arange(i).map(function(j) {
							return A[i][j] * x[j];
						});
						x[i] = (b[i] - jStat.sum(parts)) / A[i][i];
					});
					if (matrix_mode) return x.map(function(i) {
						return [i];
					});
					return x;
				},
				lu: function lu(A) {
					var size = A.length;
					var L = jStat.identity(size);
					var R = jStat.zeros(A.length, A[0].length);
					var parts;
					jStat.arange(size).forEach(function(t) {
						R[0][t] = A[0][t];
					});
					jStat.arange(1, size).forEach(function(l) {
						jStat.arange(l).forEach(function(i) {
							parts = jStat.arange(i).map(function(jj) {
								return L[l][jj] * R[jj][i];
							});
							L[l][i] = (A[l][i] - jStat.sum(parts)) / R[i][i];
						});
						jStat.arange(l, size).forEach(function(j) {
							parts = jStat.arange(l).map(function(jj) {
								return L[l][jj] * R[jj][j];
							});
							R[l][j] = A[parts.length][j] - jStat.sum(parts);
						});
					});
					return [L, R];
				},
				cholesky: function cholesky(A) {
					var size = A.length;
					var T = jStat.zeros(A.length, A[0].length);
					var parts;
					jStat.arange(size).forEach(function(i) {
						parts = jStat.arange(i).map(function(t) {
							return Math.pow(T[i][t], 2);
						});
						T[i][i] = Math.sqrt(A[i][i] - jStat.sum(parts));
						jStat.arange(i + 1, size).forEach(function(j) {
							parts = jStat.arange(i).map(function(t) {
								return T[i][t] * T[j][t];
							});
							T[j][i] = (A[i][j] - jStat.sum(parts)) / T[i][i];
						});
					});
					return T;
				},
				gauss_jacobi: function gauss_jacobi(a, b, x, r) {
					var i = 0;
					var j = 0;
					var n = a.length;
					var l = [];
					var u = [];
					var d = [];
					var xv, c, h, xk;
					for (; i < n; i++) {
						l[i] = [];
						u[i] = [];
						d[i] = [];
						for (j = 0; j < n; j++) if (i > j) {
							l[i][j] = a[i][j];
							u[i][j] = d[i][j] = 0;
						} else if (i < j) {
							u[i][j] = a[i][j];
							l[i][j] = d[i][j] = 0;
						} else {
							d[i][j] = a[i][j];
							l[i][j] = u[i][j] = 0;
						}
					}
					h = jStat.multiply(jStat.multiply(jStat.inv(d), jStat.add(l, u)), -1);
					c = jStat.multiply(jStat.inv(d), b);
					xv = x;
					xk = jStat.add(jStat.multiply(h, x), c);
					i = 2;
					while (Math.abs(jStat.norm(jStat.subtract(xk, xv))) > r) {
						xv = xk;
						xk = jStat.add(jStat.multiply(h, xv), c);
						i++;
					}
					return xk;
				},
				gauss_seidel: function gauss_seidel(a, b, x, r) {
					var i = 0;
					var n = a.length;
					var l = [];
					var u = [];
					var d = [];
					var j, xv, c, h, xk;
					for (; i < n; i++) {
						l[i] = [];
						u[i] = [];
						d[i] = [];
						for (j = 0; j < n; j++) if (i > j) {
							l[i][j] = a[i][j];
							u[i][j] = d[i][j] = 0;
						} else if (i < j) {
							u[i][j] = a[i][j];
							l[i][j] = d[i][j] = 0;
						} else {
							d[i][j] = a[i][j];
							l[i][j] = u[i][j] = 0;
						}
					}
					h = jStat.multiply(jStat.multiply(jStat.inv(jStat.add(d, l)), u), -1);
					c = jStat.multiply(jStat.inv(jStat.add(d, l)), b);
					xv = x;
					xk = jStat.add(jStat.multiply(h, x), c);
					i = 2;
					while (Math.abs(jStat.norm(jStat.subtract(xk, xv))) > r) {
						xv = xk;
						xk = jStat.add(jStat.multiply(h, xv), c);
						i = i + 1;
					}
					return xk;
				},
				SOR: function SOR(a, b, x, r, w) {
					var i = 0;
					var n = a.length;
					var l = [];
					var u = [];
					var d = [];
					var j, xv, c, h, xk;
					for (; i < n; i++) {
						l[i] = [];
						u[i] = [];
						d[i] = [];
						for (j = 0; j < n; j++) if (i > j) {
							l[i][j] = a[i][j];
							u[i][j] = d[i][j] = 0;
						} else if (i < j) {
							u[i][j] = a[i][j];
							l[i][j] = d[i][j] = 0;
						} else {
							d[i][j] = a[i][j];
							l[i][j] = u[i][j] = 0;
						}
					}
					h = jStat.multiply(jStat.inv(jStat.add(d, jStat.multiply(l, w))), jStat.subtract(jStat.multiply(d, 1 - w), jStat.multiply(u, w)));
					c = jStat.multiply(jStat.multiply(jStat.inv(jStat.add(d, jStat.multiply(l, w))), b), w);
					xv = x;
					xk = jStat.add(jStat.multiply(h, x), c);
					i = 2;
					while (Math.abs(jStat.norm(jStat.subtract(xk, xv))) > r) {
						xv = xk;
						xk = jStat.add(jStat.multiply(h, xv), c);
						i++;
					}
					return xk;
				},
				householder: function householder(a) {
					var m = a.length;
					var n = a[0].length;
					var i = 0;
					var w = [];
					var p = [];
					var alpha, r, k, j, factor;
					for (; i < m - 1; i++) {
						alpha = 0;
						for (j = i + 1; j < n; j++) alpha += a[j][i] * a[j][i];
						factor = a[i + 1][i] > 0 ? -1 : 1;
						alpha = factor * Math.sqrt(alpha);
						r = Math.sqrt((alpha * alpha - a[i + 1][i] * alpha) / 2);
						w = jStat.zeros(m, 1);
						w[i + 1][0] = (a[i + 1][i] - alpha) / (2 * r);
						for (k = i + 2; k < m; k++) w[k][0] = a[k][i] / (2 * r);
						p = jStat.subtract(jStat.identity(m, n), jStat.multiply(jStat.multiply(w, jStat.transpose(w)), 2));
						a = jStat.multiply(p, jStat.multiply(a, p));
					}
					return a;
				},
				QR: function() {
					var sum = jStat.sum;
					var range = jStat.arange;
					function qr2(x) {
						var n = x.length;
						var p = x[0].length;
						var r = jStat.zeros(p, p);
						x = jStat.copy(x);
						var i, j = 0, k;
						for (; j < p; j++) {
							r[j][j] = Math.sqrt(sum(range(n).map(function(i) {
								return x[i][j] * x[i][j];
							})));
							for (i = 0; i < n; i++) x[i][j] = x[i][j] / r[j][j];
							for (k = j + 1; k < p; k++) {
								r[j][k] = sum(range(n).map(function(i) {
									return x[i][j] * x[i][k];
								}));
								for (i = 0; i < n; i++) x[i][k] = x[i][k] - x[i][j] * r[j][k];
							}
						}
						return [x, r];
					}
					return qr2;
				}(),
				lstsq: function() {
					function R_I(A) {
						A = jStat.copy(A);
						var size = A.length;
						var I = jStat.identity(size);
						jStat.arange(size - 1, -1, -1).forEach(function(i) {
							jStat.sliceAssign(I, { row: i }, jStat.divide(jStat.slice(I, { row: i }), A[i][i]));
							jStat.sliceAssign(A, { row: i }, jStat.divide(jStat.slice(A, { row: i }), A[i][i]));
							jStat.arange(i).forEach(function(j) {
								var c = jStat.multiply(A[j][i], -1);
								var Aj = jStat.slice(A, { row: j });
								var cAi = jStat.multiply(jStat.slice(A, { row: i }), c);
								jStat.sliceAssign(A, { row: j }, jStat.add(Aj, cAi));
								var Ij = jStat.slice(I, { row: j });
								var cIi = jStat.multiply(jStat.slice(I, { row: i }), c);
								jStat.sliceAssign(I, { row: j }, jStat.add(Ij, cIi));
							});
						});
						return I;
					}
					function qr_solve(A, b) {
						var array_mode = false;
						if (b[0].length === void 0) {
							b = b.map(function(x) {
								return [x];
							});
							array_mode = true;
						}
						var QR = jStat.QR(A);
						var Q = QR[0];
						var R = QR[1];
						var attrs = A[0].length;
						var Q1 = jStat.slice(Q, { col: { end: attrs } });
						var RI = R_I(jStat.slice(R, { row: { end: attrs } }));
						var Q2 = jStat.transpose(Q1);
						if (Q2[0].length === void 0) Q2 = [Q2];
						var x = jStat.multiply(jStat.multiply(RI, Q2), b);
						if (x.length === void 0) x = [[x]];
						if (array_mode) return x.map(function(i) {
							return i[0];
						});
						return x;
					}
					return qr_solve;
				}(),
				jacobi: function jacobi(a) {
					var condition = 1;
					var n = a.length;
					var e = jStat.identity(n, n);
					var ev = [];
					var b, i, j, p, q, maxim, theta, s;
					while (condition === 1) {
						maxim = a[0][1];
						p = 0;
						q = 1;
						for (i = 0; i < n; i++) for (j = 0; j < n; j++) if (i != j) {
							if (maxim < Math.abs(a[i][j])) {
								maxim = Math.abs(a[i][j]);
								p = i;
								q = j;
							}
						}
						if (a[p][p] === a[q][q]) theta = a[p][q] > 0 ? Math.PI / 4 : -Math.PI / 4;
						else theta = Math.atan(2 * a[p][q] / (a[p][p] - a[q][q])) / 2;
						s = jStat.identity(n, n);
						s[p][p] = Math.cos(theta);
						s[p][q] = -Math.sin(theta);
						s[q][p] = Math.sin(theta);
						s[q][q] = Math.cos(theta);
						e = jStat.multiply(e, s);
						b = jStat.multiply(jStat.multiply(jStat.inv(s), a), s);
						a = b;
						condition = 0;
						for (i = 1; i < n; i++) for (j = 1; j < n; j++) if (i != j && Math.abs(a[i][j]) > .001) condition = 1;
					}
					for (i = 0; i < n; i++) ev.push(a[i][i]);
					return [e, ev];
				},
				rungekutta: function rungekutta(f, h, p, t_j, u_j, order) {
					var k1, k2, u_j1, k3, k4;
					if (order === 2) while (t_j <= p) {
						k1 = h * f(t_j, u_j);
						k2 = h * f(t_j + h, u_j + k1);
						u_j1 = u_j + (k1 + k2) / 2;
						u_j = u_j1;
						t_j = t_j + h;
					}
					if (order === 4) while (t_j <= p) {
						k1 = h * f(t_j, u_j);
						k2 = h * f(t_j + h / 2, u_j + k1 / 2);
						k3 = h * f(t_j + h / 2, u_j + k2 / 2);
						k4 = h * f(t_j + h, u_j + k3);
						u_j1 = u_j + (k1 + 2 * k2 + 2 * k3 + k4) / 6;
						u_j = u_j1;
						t_j = t_j + h;
					}
					return u_j;
				},
				romberg: function romberg(f, a, b, order) {
					var i = 0;
					var h = (b - a) / 2;
					var x = [];
					var h1 = [];
					var g = [];
					var m, a1, j, k, I;
					while (i < order / 2) {
						I = f(a);
						for (j = a, k = 0; j <= b; j = j + h, k++) x[k] = j;
						m = x.length;
						for (j = 1; j < m - 1; j++) I += (j % 2 !== 0 ? 4 : 2) * f(x[j]);
						I = h / 3 * (I + f(b));
						g[i] = I;
						h /= 2;
						i++;
					}
					a1 = g.length;
					m = 1;
					while (a1 !== 1) {
						for (j = 0; j < a1 - 1; j++) h1[j] = (Math.pow(4, m) * g[j + 1] - g[j]) / (Math.pow(4, m) - 1);
						a1 = h1.length;
						g = h1;
						h1 = [];
						m++;
					}
					return g;
				},
				richardson: function richardson(X, f, x, h) {
					function pos(X, x) {
						var i = 0;
						var n = X.length;
						var p;
						for (; i < n; i++) if (X[i] === x) p = i;
						return p;
					}
					var h_min = Math.abs(x - X[pos(X, x) + 1]);
					var i = 0;
					var g = [];
					var h1 = [];
					var y1, y2, m, a, j;
					while (h >= h_min) {
						y1 = pos(X, x + h);
						y2 = pos(X, x);
						g[i] = (f[y1] - 2 * f[y2] + f[2 * y2 - y1]) / (h * h);
						h /= 2;
						i++;
					}
					a = g.length;
					m = 1;
					while (a != 1) {
						for (j = 0; j < a - 1; j++) h1[j] = (Math.pow(4, m) * g[j + 1] - g[j]) / (Math.pow(4, m) - 1);
						a = h1.length;
						g = h1;
						h1 = [];
						m++;
					}
					return g;
				},
				simpson: function simpson(f, a, b, n) {
					var h = (b - a) / n;
					var I = f(a);
					var x = [];
					var j = a;
					var k = 0;
					var i = 1;
					var m;
					for (; j <= b; j = j + h, k++) x[k] = j;
					m = x.length;
					for (; i < m - 1; i++) I += (i % 2 !== 0 ? 4 : 2) * f(x[i]);
					return h / 3 * (I + f(b));
				},
				hermite: function hermite(X, F, dF, value) {
					var n = X.length;
					var p = 0;
					var i = 0;
					var l = [];
					var dl = [];
					var A = [];
					var B = [];
					var j;
					for (; i < n; i++) {
						l[i] = 1;
						for (j = 0; j < n; j++) if (i != j) l[i] *= (value - X[j]) / (X[i] - X[j]);
						dl[i] = 0;
						for (j = 0; j < n; j++) if (i != j) dl[i] += 1 / (X[i] - X[j]);
						A[i] = (1 - 2 * (value - X[i]) * dl[i]) * (l[i] * l[i]);
						B[i] = (value - X[i]) * (l[i] * l[i]);
						p += A[i] * F[i] + B[i] * dF[i];
					}
					return p;
				},
				lagrange: function lagrange(X, F, value) {
					var p = 0;
					var i = 0;
					var j, l;
					var n = X.length;
					for (; i < n; i++) {
						l = F[i];
						for (j = 0; j < n; j++) if (i != j) l *= (value - X[j]) / (X[i] - X[j]);
						p += l;
					}
					return p;
				},
				cubic_spline: function cubic_spline(X, F, value) {
					var n = X.length;
					var i = 0, j;
					var A = [];
					var B = [];
					var alpha = [];
					var c = [];
					var h = [];
					var b = [];
					var d = [];
					for (; i < n - 1; i++) h[i] = X[i + 1] - X[i];
					alpha[0] = 0;
					for (i = 1; i < n - 1; i++) alpha[i] = 3 / h[i] * (F[i + 1] - F[i]) - 3 / h[i - 1] * (F[i] - F[i - 1]);
					for (i = 1; i < n - 1; i++) {
						A[i] = [];
						B[i] = [];
						A[i][i - 1] = h[i - 1];
						A[i][i] = 2 * (h[i - 1] + h[i]);
						A[i][i + 1] = h[i];
						B[i][0] = alpha[i];
					}
					c = jStat.multiply(jStat.inv(A), B);
					for (j = 0; j < n - 1; j++) {
						b[j] = (F[j + 1] - F[j]) / h[j] - h[j] * (c[j + 1][0] + 2 * c[j][0]) / 3;
						d[j] = (c[j + 1][0] - c[j][0]) / (3 * h[j]);
					}
					for (j = 0; j < n; j++) if (X[j] > value) break;
					j -= 1;
					return F[j] + (value - X[j]) * b[j] + jStat.sq(value - X[j]) * c[j] + (value - X[j]) * jStat.sq(value - X[j]) * d[j];
				},
				gauss_quadrature: function gauss_quadrature() {
					throw new Error("gauss_quadrature not yet implemented");
				},
				PCA: function PCA(X) {
					var m = X.length;
					var n = X[0].length;
					var i = 0;
					var j, temp1;
					var u = [];
					var D = [];
					var result = [];
					var temp2 = [];
					var Y = [];
					var Bt = [];
					var B = [];
					var C = [];
					var V = [];
					var Vt = [];
					for (i = 0; i < m; i++) u[i] = jStat.sum(X[i]) / n;
					for (i = 0; i < n; i++) {
						B[i] = [];
						for (j = 0; j < m; j++) B[i][j] = X[j][i] - u[j];
					}
					B = jStat.transpose(B);
					for (i = 0; i < m; i++) {
						C[i] = [];
						for (j = 0; j < m; j++) C[i][j] = jStat.dot([B[i]], [B[j]]) / (n - 1);
					}
					result = jStat.jacobi(C);
					V = result[0];
					D = result[1];
					Vt = jStat.transpose(V);
					for (i = 0; i < D.length; i++) for (j = i; j < D.length; j++) if (D[i] < D[j]) {
						temp1 = D[i];
						D[i] = D[j];
						D[j] = temp1;
						temp2 = Vt[i];
						Vt[i] = Vt[j];
						Vt[j] = temp2;
					}
					Bt = jStat.transpose(B);
					for (i = 0; i < m; i++) {
						Y[i] = [];
						for (j = 0; j < Bt.length; j++) Y[i][j] = jStat.dot([Vt[i]], [Bt[j]]);
					}
					return [
						X,
						D,
						Vt,
						Y
					];
				}
			});
			(function(funcs) {
				for (var i = 0; i < funcs.length; i++) (function(passfunc) {
					jStat.fn[passfunc] = function(arg, func) {
						var tmpthis = this;
						if (func) {
							setTimeout(function() {
								func.call(tmpthis, jStat.fn[passfunc].call(tmpthis, arg));
							}, 15);
							return this;
						}
						if (typeof jStat[passfunc](this, arg) === "number") return jStat[passfunc](this, arg);
						else return jStat(jStat[passfunc](this, arg));
					};
				})(funcs[i]);
			})("add divide multiply subtract dot pow exp log abs norm angle".split(" "));
		})(jStat, Math);
		(function(jStat, Math) {
			var slice = [].slice;
			var isNumber = jStat.utils.isNumber;
			var isArray = jStat.utils.isArray;
			jStat.extend({
				zscore: function zscore() {
					var args = slice.call(arguments);
					if (isNumber(args[1])) return (args[0] - args[1]) / args[2];
					return (args[0] - jStat.mean(args[1])) / jStat.stdev(args[1], args[2]);
				},
				ztest: function ztest() {
					var args = slice.call(arguments);
					var z;
					if (isArray(args[1])) {
						z = jStat.zscore(args[0], args[1], args[3]);
						return args[2] === 1 ? jStat.normal.cdf(-Math.abs(z), 0, 1) : jStat.normal.cdf(-Math.abs(z), 0, 1) * 2;
					} else if (args.length > 2) {
						z = jStat.zscore(args[0], args[1], args[2]);
						return args[3] === 1 ? jStat.normal.cdf(-Math.abs(z), 0, 1) : jStat.normal.cdf(-Math.abs(z), 0, 1) * 2;
					} else {
						z = args[0];
						return args[1] === 1 ? jStat.normal.cdf(-Math.abs(z), 0, 1) : jStat.normal.cdf(-Math.abs(z), 0, 1) * 2;
					}
				}
			});
			jStat.extend(jStat.fn, {
				zscore: function zscore(value, flag) {
					return (value - this.mean()) / this.stdev(flag);
				},
				ztest: function ztest(value, sides, flag) {
					var zscore = Math.abs(this.zscore(value, flag));
					return sides === 1 ? jStat.normal.cdf(-zscore, 0, 1) : jStat.normal.cdf(-zscore, 0, 1) * 2;
				}
			});
			jStat.extend({
				tscore: function tscore() {
					var args = slice.call(arguments);
					return args.length === 4 ? (args[0] - args[1]) / (args[2] / Math.sqrt(args[3])) : (args[0] - jStat.mean(args[1])) / (jStat.stdev(args[1], true) / Math.sqrt(args[1].length));
				},
				ttest: function ttest() {
					var args = slice.call(arguments);
					var tscore;
					if (args.length === 5) {
						tscore = Math.abs(jStat.tscore(args[0], args[1], args[2], args[3]));
						return args[4] === 1 ? jStat.studentt.cdf(-tscore, args[3] - 1) : jStat.studentt.cdf(-tscore, args[3] - 1) * 2;
					}
					if (isNumber(args[1])) {
						tscore = Math.abs(args[0]);
						return args[2] == 1 ? jStat.studentt.cdf(-tscore, args[1] - 1) : jStat.studentt.cdf(-tscore, args[1] - 1) * 2;
					}
					tscore = Math.abs(jStat.tscore(args[0], args[1]));
					return args[2] == 1 ? jStat.studentt.cdf(-tscore, args[1].length - 1) : jStat.studentt.cdf(-tscore, args[1].length - 1) * 2;
				}
			});
			jStat.extend(jStat.fn, {
				tscore: function tscore(value) {
					return (value - this.mean()) / (this.stdev(true) / Math.sqrt(this.cols()));
				},
				ttest: function ttest(value, sides) {
					return sides === 1 ? 1 - jStat.studentt.cdf(Math.abs(this.tscore(value)), this.cols() - 1) : jStat.studentt.cdf(-Math.abs(this.tscore(value)), this.cols() - 1) * 2;
				}
			});
			jStat.extend({
				anovafscore: function anovafscore() {
					var args = slice.call(arguments), expVar, sample, sampMean, sampSampMean, tmpargs, unexpVar, i, j;
					if (args.length === 1) {
						tmpargs = new Array(args[0].length);
						for (i = 0; i < args[0].length; i++) tmpargs[i] = args[0][i];
						args = tmpargs;
					}
					sample = new Array();
					for (i = 0; i < args.length; i++) sample = sample.concat(args[i]);
					sampMean = jStat.mean(sample);
					expVar = 0;
					for (i = 0; i < args.length; i++) expVar = expVar + args[i].length * Math.pow(jStat.mean(args[i]) - sampMean, 2);
					expVar /= args.length - 1;
					unexpVar = 0;
					for (i = 0; i < args.length; i++) {
						sampSampMean = jStat.mean(args[i]);
						for (j = 0; j < args[i].length; j++) unexpVar += Math.pow(args[i][j] - sampSampMean, 2);
					}
					unexpVar /= sample.length - args.length;
					return expVar / unexpVar;
				},
				anovaftest: function anovaftest() {
					var args = slice.call(arguments), df1, df2, n, i;
					if (isNumber(args[0])) return 1 - jStat.centralF.cdf(args[0], args[1], args[2]);
					var anovafscore = jStat.anovafscore(args);
					df1 = args.length - 1;
					n = 0;
					for (i = 0; i < args.length; i++) n = n + args[i].length;
					df2 = n - df1 - 1;
					return 1 - jStat.centralF.cdf(anovafscore, df1, df2);
				},
				ftest: function ftest(fscore, df1, df2) {
					return 1 - jStat.centralF.cdf(fscore, df1, df2);
				}
			});
			jStat.extend(jStat.fn, {
				anovafscore: function anovafscore() {
					return jStat.anovafscore(this.toArray());
				},
				anovaftes: function anovaftes() {
					var n = 0;
					var i = 0;
					for (; i < this.length; i++) n = n + this[i].length;
					return jStat.ftest(this.anovafscore(), this.length - 1, n - this.length);
				}
			});
			jStat.extend({
				qscore: function qscore() {
					var args = slice.call(arguments);
					var mean1, mean2, n1, n2, sd;
					if (isNumber(args[0])) {
						mean1 = args[0];
						mean2 = args[1];
						n1 = args[2];
						n2 = args[3];
						sd = args[4];
					} else {
						mean1 = jStat.mean(args[0]);
						mean2 = jStat.mean(args[1]);
						n1 = args[0].length;
						n2 = args[1].length;
						sd = args[2];
					}
					return Math.abs(mean1 - mean2) / (sd * Math.sqrt((1 / n1 + 1 / n2) / 2));
				},
				qtest: function qtest() {
					var args = slice.call(arguments);
					var qscore;
					if (args.length === 3) {
						qscore = args[0];
						args = args.slice(1);
					} else if (args.length === 7) {
						qscore = jStat.qscore(args[0], args[1], args[2], args[3], args[4]);
						args = args.slice(5);
					} else {
						qscore = jStat.qscore(args[0], args[1], args[2]);
						args = args.slice(3);
					}
					var n = args[0];
					var k = args[1];
					return 1 - jStat.tukey.cdf(qscore, k, n - k);
				},
				tukeyhsd: function tukeyhsd(arrays) {
					var sd = jStat.pooledstdev(arrays);
					var means = arrays.map(function(arr) {
						return jStat.mean(arr);
					});
					var n = arrays.reduce(function(n, arr) {
						return n + arr.length;
					}, 0);
					var results = [];
					for (var i = 0; i < arrays.length; ++i) for (var j = i + 1; j < arrays.length; ++j) {
						var p = jStat.qtest(means[i], means[j], arrays[i].length, arrays[j].length, sd, n, arrays.length);
						results.push([[i, j], p]);
					}
					return results;
				}
			});
			jStat.extend({
				normalci: function normalci() {
					var args = slice.call(arguments), ans = new Array(2), change;
					if (args.length === 4) change = Math.abs(jStat.normal.inv(args[1] / 2, 0, 1) * args[2] / Math.sqrt(args[3]));
					else change = Math.abs(jStat.normal.inv(args[1] / 2, 0, 1) * jStat.stdev(args[2]) / Math.sqrt(args[2].length));
					ans[0] = args[0] - change;
					ans[1] = args[0] + change;
					return ans;
				},
				tci: function tci() {
					var args = slice.call(arguments), ans = new Array(2), change;
					if (args.length === 4) change = Math.abs(jStat.studentt.inv(args[1] / 2, args[3] - 1) * args[2] / Math.sqrt(args[3]));
					else change = Math.abs(jStat.studentt.inv(args[1] / 2, args[2].length - 1) * jStat.stdev(args[2], true) / Math.sqrt(args[2].length));
					ans[0] = args[0] - change;
					ans[1] = args[0] + change;
					return ans;
				},
				significant: function significant(pvalue, alpha) {
					return pvalue < alpha;
				}
			});
			jStat.extend(jStat.fn, {
				normalci: function normalci(value, alpha) {
					return jStat.normalci(value, alpha, this.toArray());
				},
				tci: function tci(value, alpha) {
					return jStat.tci(value, alpha, this.toArray());
				}
			});
			function differenceOfProportions(p1, n1, p2, n2) {
				if (p1 > 1 || p2 > 1 || p1 <= 0 || p2 <= 0) throw new Error("Proportions should be greater than 0 and less than 1");
				var pooled = (p1 * n1 + p2 * n2) / (n1 + n2);
				var se = Math.sqrt(pooled * (1 - pooled) * (1 / n1 + 1 / n2));
				return (p1 - p2) / se;
			}
			jStat.extend(jStat.fn, {
				oneSidedDifferenceOfProportions: function oneSidedDifferenceOfProportions(p1, n1, p2, n2) {
					var z = differenceOfProportions(p1, n1, p2, n2);
					return jStat.ztest(z, 1);
				},
				twoSidedDifferenceOfProportions: function twoSidedDifferenceOfProportions(p1, n1, p2, n2) {
					var z = differenceOfProportions(p1, n1, p2, n2);
					return jStat.ztest(z, 2);
				}
			});
		})(jStat, Math);
		jStat.models = (function() {
			function sub_regress(exog) {
				var var_count = exog[0].length;
				return jStat.arange(var_count).map(function(endog_index) {
					var exog_index = jStat.arange(var_count).filter(function(i) {
						return i !== endog_index;
					});
					return ols(jStat.col(exog, endog_index).map(function(x) {
						return x[0];
					}), jStat.col(exog, exog_index));
				});
			}
			function ols(endog, exog) {
				var nobs = endog.length;
				var df_model = exog[0].length - 1;
				var df_resid = nobs - df_model - 1;
				var coef = jStat.lstsq(exog, endog);
				var predict = jStat.multiply(exog, coef.map(function(x) {
					return [x];
				})).map(function(p) {
					return p[0];
				});
				var resid = jStat.subtract(endog, predict);
				var ybar = jStat.mean(endog);
				var SSE = jStat.sum(predict.map(function(f) {
					return Math.pow(f - ybar, 2);
				}));
				var SSR = jStat.sum(endog.map(function(y, i) {
					return Math.pow(y - predict[i], 2);
				}));
				var SST = SSE + SSR;
				return {
					exog,
					endog,
					nobs,
					df_model,
					df_resid,
					coef,
					predict,
					resid,
					ybar,
					SST,
					SSE,
					SSR,
					R2: SSE / SST
				};
			}
			function t_test(model) {
				var subModelList = sub_regress(model.exog);
				var sigmaHat = Math.sqrt(model.SSR / model.df_resid);
				var seBetaHat = subModelList.map(function(mod) {
					var SST = mod.SST;
					var R2 = mod.R2;
					return sigmaHat / Math.sqrt(SST * (1 - R2));
				});
				var tStatistic = model.coef.map(function(coef, i) {
					return (coef - 0) / seBetaHat[i];
				});
				var pValue = tStatistic.map(function(t) {
					var leftppf = jStat.studentt.cdf(t, model.df_resid);
					return (leftppf > .5 ? 1 - leftppf : leftppf) * 2;
				});
				var c = jStat.studentt.inv(.975, model.df_resid);
				return {
					se: seBetaHat,
					t: tStatistic,
					p: pValue,
					sigmaHat,
					interval95: model.coef.map(function(coef, i) {
						var d = c * seBetaHat[i];
						return [coef - d, coef + d];
					})
				};
			}
			function F_test(model) {
				var F_statistic = model.R2 / model.df_model / ((1 - model.R2) / model.df_resid);
				var fcdf = function(x, n1, n2) {
					return jStat.beta.cdf(x / (n2 / n1 + x), n1 / 2, n2 / 2);
				};
				return {
					F_statistic,
					pvalue: 1 - fcdf(F_statistic, model.df_model, model.df_resid)
				};
			}
			function ols_wrap(endog, exog) {
				var model = ols(endog, exog);
				var ttest = t_test(model);
				var ftest = F_test(model);
				var adjust_R2 = 1 - (1 - model.R2) * ((model.nobs - 1) / model.df_resid);
				model.t = ttest;
				model.f = ftest;
				model.adjust_R2 = adjust_R2;
				return model;
			}
			return { ols: ols_wrap };
		})();
		jStat.extend({
			buildxmatrix: function buildxmatrix() {
				var matrixRows = new Array(arguments.length);
				for (var i = 0; i < arguments.length; i++) matrixRows[i] = [1].concat(arguments[i]);
				return jStat(matrixRows);
			},
			builddxmatrix: function builddxmatrix() {
				var matrixRows = new Array(arguments[0].length);
				for (var i = 0; i < arguments[0].length; i++) matrixRows[i] = [1].concat(arguments[0][i]);
				return jStat(matrixRows);
			},
			buildjxmatrix: function buildjxmatrix(jMat) {
				var pass = new Array(jMat.length);
				for (var i = 0; i < jMat.length; i++) pass[i] = jMat[i];
				return jStat.builddxmatrix(pass);
			},
			buildymatrix: function buildymatrix(array) {
				return jStat(array).transpose();
			},
			buildjymatrix: function buildjymatrix(jMat) {
				return jMat.transpose();
			},
			matrixmult: function matrixmult(A, B) {
				var i, j, k, result, sum;
				if (A.cols() == B.rows()) {
					if (B.rows() > 1) {
						result = [];
						for (i = 0; i < A.rows(); i++) {
							result[i] = [];
							for (j = 0; j < B.cols(); j++) {
								sum = 0;
								for (k = 0; k < A.cols(); k++) sum += A.toArray()[i][k] * B.toArray()[k][j];
								result[i][j] = sum;
							}
						}
						return jStat(result);
					}
					result = [];
					for (i = 0; i < A.rows(); i++) {
						result[i] = [];
						for (j = 0; j < B.cols(); j++) {
							sum = 0;
							for (k = 0; k < A.cols(); k++) sum += A.toArray()[i][k] * B.toArray()[j];
							result[i][j] = sum;
						}
					}
					return jStat(result);
				}
			},
			regress: function regress(jMatX, jMatY) {
				var innerinv = jStat.xtranspxinv(jMatX);
				var xtransp = jMatX.transpose();
				var next = jStat.matrixmult(jStat(innerinv), xtransp);
				return jStat.matrixmult(next, jMatY);
			},
			regresst: function regresst(jMatX, jMatY, sides) {
				var beta = jStat.regress(jMatX, jMatY);
				var compile = {};
				compile.anova = {};
				var jMatYBar = jStat.jMatYBar(jMatX, beta);
				compile.yBar = jMatYBar;
				var yAverage = jMatY.mean();
				compile.anova.residuals = jStat.residuals(jMatY, jMatYBar);
				compile.anova.ssr = jStat.ssr(jMatYBar, yAverage);
				compile.anova.msr = compile.anova.ssr / (jMatX[0].length - 1);
				compile.anova.sse = jStat.sse(jMatY, jMatYBar);
				compile.anova.mse = compile.anova.sse / (jMatY.length - (jMatX[0].length - 1) - 1);
				compile.anova.sst = jStat.sst(jMatY, yAverage);
				compile.anova.mst = compile.anova.sst / (jMatY.length - 1);
				compile.anova.r2 = 1 - compile.anova.sse / compile.anova.sst;
				if (compile.anova.r2 < 0) compile.anova.r2 = 0;
				compile.anova.fratio = compile.anova.msr / compile.anova.mse;
				compile.anova.pvalue = jStat.anovaftest(compile.anova.fratio, jMatX[0].length - 1, jMatY.length - (jMatX[0].length - 1) - 1);
				compile.anova.rmse = Math.sqrt(compile.anova.mse);
				compile.anova.r2adj = 1 - compile.anova.mse / compile.anova.mst;
				if (compile.anova.r2adj < 0) compile.anova.r2adj = 0;
				compile.stats = new Array(jMatX[0].length);
				var covar = jStat.xtranspxinv(jMatX);
				var sds, ts, ps;
				for (var i = 0; i < beta.length; i++) {
					sds = Math.sqrt(compile.anova.mse * Math.abs(covar[i][i]));
					ts = Math.abs(beta[i] / sds);
					ps = jStat.ttest(ts, jMatY.length - jMatX[0].length - 1, sides);
					compile.stats[i] = [
						beta[i],
						sds,
						ts,
						ps
					];
				}
				compile.regress = beta;
				return compile;
			},
			xtranspx: function xtranspx(jMatX) {
				return jStat.matrixmult(jMatX.transpose(), jMatX);
			},
			xtranspxinv: function xtranspxinv(jMatX) {
				var inner = jStat.matrixmult(jMatX.transpose(), jMatX);
				return jStat.inv(inner);
			},
			jMatYBar: function jMatYBar(jMatX, beta) {
				return new jStat(jStat.matrixmult(jMatX, beta));
			},
			residuals: function residuals(jMatY, jMatYBar) {
				return jStat.matrixsubtract(jMatY, jMatYBar);
			},
			ssr: function ssr(jMatYBar, yAverage) {
				var ssr = 0;
				for (var i = 0; i < jMatYBar.length; i++) ssr += Math.pow(jMatYBar[i] - yAverage, 2);
				return ssr;
			},
			sse: function sse(jMatY, jMatYBar) {
				var sse = 0;
				for (var i = 0; i < jMatY.length; i++) sse += Math.pow(jMatY[i] - jMatYBar[i], 2);
				return sse;
			},
			sst: function sst(jMatY, yAverage) {
				var sst = 0;
				for (var i = 0; i < jMatY.length; i++) sst += Math.pow(jMatY[i] - yAverage, 2);
				return sst;
			},
			matrixsubtract: function matrixsubtract(A, B) {
				var ans = new Array(A.length);
				for (var i = 0; i < A.length; i++) {
					ans[i] = new Array(A[i].length);
					for (var j = 0; j < A[i].length; j++) ans[i][j] = A[i][j] - B[i][j];
				}
				return jStat(ans);
			}
		});
		jStat.jStat = jStat;
		return jStat;
	});
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/engineering.js
var require_engineering = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var TextFunctions = require_text();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	var bessel = require_bessel();
	var jStat = require_jstat();
	var MAX_OCT = 536870911;
	var MIN_OCT = -536870912;
	var MAX_BIN = 511;
	var MIN_BIN = -512;
	var numberRegex = /^\s?[+-]?\s?[0-9]+[.]?[0-9]*([eE][+\-][0-9]+)?\s?$/;
	var IMWithoutRealRegex = /^\s?([+-]?\s?([0-9]+[.]?[0-9]*([eE][+\-][0-9]+)?)?)\s?[ij]\s?$/;
	var IMRegex = /^\s?([+-]?\s?[0-9]+[.]?[0-9]*([eE][+\-][0-9]+)?)\s?([+-]?\s?([0-9]+[.]?[0-9]*([eE][+\-][0-9]+)?)?)\s?[ij]\s?$/;
	function parseIM(textOrNumber) {
		textOrNumber = H.accept(textOrNumber);
		let real = 0, im = 0, unit = "i";
		if (typeof textOrNumber === "number") return {
			real: textOrNumber,
			im,
			unit
		};
		if (typeof textOrNumber === "boolean") throw FormulaError.VALUE;
		let match = textOrNumber.match(numberRegex);
		if (match) {
			real = Number(match[0]);
			return {
				real,
				im,
				unit
			};
		}
		match = textOrNumber.match(IMWithoutRealRegex);
		if (match) {
			im = Number(/^\s?[+-]?\s?$/.test(match[1]) ? match[1] + "1" : match[1]);
			unit = match[0].slice(-1);
			return {
				real,
				im,
				unit
			};
		}
		match = textOrNumber.match(IMRegex);
		if (match) {
			real = Number(match[1]);
			im = Number(/^\s?[+-]?\s?$/.test(match[3]) ? match[3] + "1" : match[3]);
			unit = match[0].slice(-1);
			return {
				real,
				im,
				unit
			};
		}
		throw FormulaError.NUM;
	}
	var EngineeringFunctions = {
		BESSELI: (x, n) => {
			x = H.accept(x, Types.NUMBER_NO_BOOLEAN);
			n = H.accept(n, Types.NUMBER_NO_BOOLEAN);
			n = Math.trunc(n);
			if (n < 0) throw FormulaError.NUM;
			return bessel.besseli(x, n);
		},
		BESSELJ: (x, n) => {
			x = H.accept(x, Types.NUMBER_NO_BOOLEAN);
			n = H.accept(n, Types.NUMBER_NO_BOOLEAN);
			n = Math.trunc(n);
			if (n < 0) throw FormulaError.NUM;
			return bessel.besselj(x, n);
		},
		BESSELK: (x, n) => {
			x = H.accept(x, Types.NUMBER_NO_BOOLEAN);
			n = H.accept(n, Types.NUMBER_NO_BOOLEAN);
			n = Math.trunc(n);
			if (n < 0) throw FormulaError.NUM;
			return bessel.besselk(x, n);
		},
		BESSELY: (x, n) => {
			x = H.accept(x, Types.NUMBER_NO_BOOLEAN);
			n = H.accept(n, Types.NUMBER_NO_BOOLEAN);
			n = Math.trunc(n);
			if (n < 0) throw FormulaError.NUM;
			return bessel.bessely(x, n);
		},
		BIN2DEC: (number) => {
			number = H.accept(number, Types.NUMBER_NO_BOOLEAN);
			let numberStr = number.toString();
			if (numberStr.length > 10) throw FormulaError.NUM;
			if (numberStr.length === 10 && numberStr.substring(0, 1) === "1") return parseInt(numberStr.substring(1), 2) + MIN_BIN;
			else return parseInt(numberStr, 2);
		},
		BIN2HEX: (number, places) => {
			number = H.accept(number, Types.NUMBER_NO_BOOLEAN);
			places = H.accept(places, Types.NUMBER_NO_BOOLEAN, null);
			const numberStr = number.toString();
			if (numberStr.length > 10) throw FormulaError.NUM;
			if (numberStr.length === 10 && numberStr.substring(0, 1) === "1") return (parseInt(numberStr.substring(1), 2) + 0xfffffffe00).toString(16).toUpperCase();
			const result = parseInt(number, 2).toString(16);
			if (places == null) return result.toUpperCase();
			else {
				if (places < 0) throw FormulaError.NUM;
				places = Math.trunc(places);
				if (places >= result.length) return (TextFunctions.REPT("0", places - result.length) + result).toUpperCase();
				else throw FormulaError.NUM;
			}
		},
		BIN2OCT: (number, places) => {
			number = H.accept(number, Types.NUMBER_NO_BOOLEAN);
			places = H.accept(places, Types.NUMBER, null);
			let numberStr = number.toString();
			if (numberStr.length > 10) throw FormulaError.NUM;
			if (numberStr.length === 10 && numberStr.substr(0, 1) === "1") return (parseInt(numberStr.substr(1), 2) + 1073741312).toString(8);
			let result = parseInt(number, 2).toString(8);
			if (places == null) return result.toUpperCase();
			else {
				if (places < 0) throw FormulaError.NUM;
				places = Math.trunc(places);
				if (places >= result.length) return TextFunctions.REPT("0", places - result.length) + result;
				else throw FormulaError.NUM;
			}
		},
		BITAND: (number1, number2) => {
			number1 = H.accept(number1, Types.NUMBER);
			number2 = H.accept(number2, Types.NUMBER);
			if (number1 < 0 || number2 < 0) throw FormulaError.NUM;
			if (Math.floor(number1) !== number1 || Math.floor(number2) !== number2) throw FormulaError.NUM;
			if (number1 > 0xffffffffffff || number2 > 0xffffffffffff) throw FormulaError.NUM;
			return number1 & number2;
		},
		BITLSHIFT: (number, shiftAmount) => {
			number = H.accept(number, Types.NUMBER);
			shiftAmount = H.accept(shiftAmount, Types.NUMBER);
			shiftAmount = Math.trunc(shiftAmount);
			if (Math.abs(shiftAmount) > 53) throw FormulaError.NUM;
			if (number < 0 || Math.floor(number) !== number || number > 0xffffffffffff) throw FormulaError.NUM;
			const result = shiftAmount >= 0 ? number * 2 ** shiftAmount : Math.trunc(number / 2 ** -shiftAmount);
			if (result > 0xffffffffffff) throw FormulaError.NUM;
			else return result;
		},
		BITOR: (number1, number2) => {
			number1 = H.accept(number1, Types.NUMBER);
			number2 = H.accept(number2, Types.NUMBER);
			if (number1 < 0 || number2 < 0) throw FormulaError.NUM;
			if (Math.floor(number1) !== number1 || Math.floor(number2) !== number2) throw FormulaError.NUM;
			if (number1 > 0xffffffffffff || number2 > 0xffffffffffff) throw FormulaError.NUM;
			return number1 | number2;
		},
		BITRSHIFT: (number, shiftAmount) => {
			number = H.accept(number, Types.NUMBER);
			shiftAmount = H.accept(shiftAmount, Types.NUMBER);
			return EngineeringFunctions.BITLSHIFT(number, -shiftAmount);
		},
		BITXOR: (number1, number2) => {
			number1 = H.accept(number1, Types.NUMBER);
			number2 = H.accept(number2, Types.NUMBER);
			if (number1 < 0 || number1 > 0xffffffffffff || Math.floor(number1) !== number1) throw FormulaError.NUM;
			if (number2 < 0 || number2 > 0xffffffffffff || Math.floor(number2) !== number2) throw FormulaError.NUM;
			return number1 ^ number2;
		},
		COMPLEX: (realNum, iNum, suffix) => {
			realNum = H.accept(realNum, Types.NUMBER_NO_BOOLEAN);
			iNum = H.accept(iNum, Types.NUMBER_NO_BOOLEAN);
			suffix = H.accept(suffix, Types.STRING, "i");
			if (suffix !== "i" && suffix !== "j") throw FormulaError.VALUE;
			if (realNum === 0 && iNum === 0) return 0;
			else if (realNum === 0) {
				if (iNum === 1) return suffix;
				else if (iNum === -1) return "-" + suffix;
				else return iNum.toString() + suffix;
			} else if (iNum === 0) return realNum.toString();
			else {
				let sign = iNum > 0 ? "+" : "";
				if (iNum === 1) return realNum.toString() + sign + suffix;
				else if (iNum === -1) return realNum.toString() + sign + "-" + suffix;
				else return realNum.toString() + sign + iNum.toString() + suffix;
			}
		},
		DEC2BIN: (number, places) => {
			number = H.accept(number, Types.NUMBER);
			places = H.accept(places, Types.NUMBER, null);
			if (number < MIN_BIN || number > MAX_BIN) throw FormulaError.NUM;
			if (number < 0) return "1" + TextFunctions.REPT("0", 9 - (512 + number).toString(2).length) + (512 + number).toString(2);
			let result = parseInt(number, 10).toString(2);
			if (places == null) return result;
			else {
				places = Math.trunc(places);
				if (places <= 0) throw FormulaError.NUM;
				if (places < result.length) throw FormulaError.NUM;
				return TextFunctions.REPT("0", places - result.length) + result;
			}
		},
		DEC2HEX: (number, places) => {
			number = H.accept(number, Types.NUMBER);
			places = H.accept(places, Types.NUMBER, null);
			if (number < -549755813888 || number > 549755813888) throw FormulaError.NUM;
			if (number < 0) return (1099511627776 + number).toString(16).toUpperCase();
			let result = parseInt(number, 10).toString(16);
			if (places == null) return result.toUpperCase();
			else {
				places = Math.trunc(places);
				if (places <= 0) throw FormulaError.NUM;
				if (places < result.length) throw FormulaError.NUM;
				return TextFunctions.REPT("0", places - result.length) + result.toUpperCase();
			}
		},
		DEC2OCT: (number, places) => {
			number = H.accept(number, Types.NUMBER);
			places = H.accept(places, Types.NUMBER, null);
			if (number < -536870912 || number > 536870912) throw FormulaError.NUM;
			if (number < 0) return (number + 1073741824).toString(8);
			let result = parseInt(number, 10).toString(8);
			if (places == null) return result.toUpperCase();
			else {
				places = Math.trunc(places);
				if (places <= 0) throw FormulaError.NUM;
				if (places < result.length) throw FormulaError.NUM;
				return TextFunctions.REPT("0", places - result.length) + result;
			}
		},
		DELTA: (number1, number2) => {
			number1 = H.accept(number1, Types.NUMBER_NO_BOOLEAN);
			number2 = H.accept(number2, Types.NUMBER_NO_BOOLEAN, 0);
			return number1 === number2 ? 1 : 0;
		},
		ERF: (lowerLimit, upperLimit) => {
			lowerLimit = H.accept(lowerLimit, Types.NUMBER_NO_BOOLEAN);
			upperLimit = H.accept(upperLimit, Types.NUMBER_NO_BOOLEAN, 0);
			return jStat.erf(lowerLimit);
		},
		ERFC: (x) => {
			x = H.accept(x, Types.NUMBER_NO_BOOLEAN);
			return jStat.erfc(x);
		},
		GESTEP: (number, step) => {
			number = H.accept(number, Types.NUMBER_NO_BOOLEAN);
			step = H.accept(step, Types.NUMBER_NO_BOOLEAN, 0);
			return number >= step ? 1 : 0;
		},
		HEX2BIN: (number, places) => {
			number = H.accept(number, Types.STRING);
			places = H.accept(places, Types.NUMBER, null);
			if (number.length > 10 || !/^[0-9a-fA-F]*$/.test(number)) throw FormulaError.NUM;
			let ifNegative = number.length === 10 && number.substr(0, 1).toLowerCase() === "f";
			let toDecimal = ifNegative ? parseInt(number, 16) - 1099511627776 : parseInt(number, 16);
			if (toDecimal < MIN_BIN || toDecimal > MAX_BIN) throw FormulaError.NUM;
			if (ifNegative) return "1" + TextFunctions.REPT("0", 9 - (toDecimal + 512).toString(2).length) + (toDecimal + 512).toString(2);
			let toBinary = toDecimal.toString(2);
			if (places == null) return toBinary;
			else {
				places = Math.trunc(places);
				if (places <= 0 || places < toBinary.length) throw FormulaError.NUM;
				return TextFunctions.REPT("0", places - toBinary.length) + toBinary;
			}
		},
		HEX2DEC: (number) => {
			number = H.accept(number, Types.STRING);
			if (number.length > 10 || !/^[0-9a-fA-F]*$/.test(number)) throw FormulaError.NUM;
			let result = parseInt(number, 16);
			return result >= 549755813888 ? result - 1099511627776 : result;
		},
		HEX2OCT: (number, places) => {
			number = H.accept(number, Types.STRING);
			if (number.length > 10 || !/^[0-9a-fA-F]*$/.test(number)) throw FormulaError.NUM;
			let toDecimal = EngineeringFunctions.HEX2DEC(number);
			if (toDecimal > MAX_OCT || toDecimal < MIN_OCT) throw FormulaError.NUM;
			return EngineeringFunctions.DEC2OCT(toDecimal, places);
		},
		IMABS: (iNumber) => {
			const { real, im } = parseIM(iNumber);
			return Math.sqrt(Math.pow(real, 2) + Math.pow(im, 2));
		},
		IMAGINARY: (iNumber) => {
			return parseIM(iNumber).im;
		},
		IMARGUMENT: (iNumber) => {
			const { real, im } = parseIM(iNumber);
			if (real === 0 && im === 0) throw FormulaError.DIV0;
			if (real === 0 && im > 0) return Math.PI / 2;
			if (real === 0 && im < 0) return -Math.PI / 2;
			if (real < 0 && im === 0) return Math.PI;
			if (real > 0 && im === 0) return 0;
			if (real > 0) return Math.atan(im / real);
			else if (real < 0 && im > 0) return Math.atan(im / real) + Math.PI;
			else return Math.atan(im / real) - Math.PI;
		},
		IMCONJUGATE: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			return im !== 0 ? EngineeringFunctions.COMPLEX(real, -im, unit) : "" + real;
		},
		IMCOS: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let realInput = Math.cos(real) * (Math.exp(im) + Math.exp(-im)) / 2;
			let imaginaryInput = -Math.sin(real) * (Math.exp(im) - Math.exp(-im)) / 2;
			return EngineeringFunctions.COMPLEX(realInput, imaginaryInput, unit);
		},
		IMCOSH: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let realInput = Math.cos(im) * (Math.exp(real) + Math.exp(-real)) / 2;
			let imaginaryInput = -Math.sin(im) * (Math.exp(real) - Math.exp(-real)) / 2;
			return EngineeringFunctions.COMPLEX(realInput, -imaginaryInput, unit);
		},
		IMCOT: (iNumber) => {
			iNumber = H.accept(iNumber);
			let real = EngineeringFunctions.IMCOS(iNumber);
			let imaginary = EngineeringFunctions.IMSIN(iNumber);
			return EngineeringFunctions.IMDIV(real, imaginary);
		},
		IMCSC: (iNumber) => {
			iNumber = H.accept(iNumber);
			return EngineeringFunctions.IMDIV("1", EngineeringFunctions.IMSIN(iNumber));
		},
		IMCSCH: (iNumber) => {
			iNumber = H.accept(iNumber);
			return EngineeringFunctions.IMDIV("1", EngineeringFunctions.IMSINH(iNumber));
		},
		IMDIV: (iNumber1, iNumber2) => {
			const res1 = parseIM(iNumber1);
			const a = res1.real, b = res1.im, unit1 = res1.unit;
			const res2 = parseIM(iNumber2);
			const c = res2.real, d = res2.im, unit2 = res2.unit;
			if (c === 0 && d === 0 || unit1 !== unit2) throw FormulaError.NUM;
			let unit = unit1;
			let denominator = Math.pow(c, 2) + Math.pow(d, 2);
			return EngineeringFunctions.COMPLEX((a * c + b * d) / denominator, (b * c - a * d) / denominator, unit);
		},
		IMEXP: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let e = Math.exp(real);
			return EngineeringFunctions.COMPLEX(e * Math.cos(im), e * Math.sin(im), unit);
		},
		IMLN: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			return EngineeringFunctions.COMPLEX(Math.log(Math.sqrt(Math.pow(real, 2) + Math.pow(im, 2))), Math.atan(im / real), unit);
		},
		IMLOG10: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let realInput = Math.log(Math.sqrt(Math.pow(real, 2) + Math.pow(im, 2))) / Math.log(10);
			let imaginaryInput = Math.atan(im / real) / Math.log(10);
			return EngineeringFunctions.COMPLEX(realInput, imaginaryInput, unit);
		},
		IMLOG2: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let realInput = Math.log(Math.sqrt(Math.pow(real, 2) + Math.pow(im, 2))) / Math.log(2);
			let imaginaryInput = Math.atan(im / real) / Math.log(2);
			return EngineeringFunctions.COMPLEX(realInput, imaginaryInput, unit);
		},
		IMPOWER: (iNumber, number) => {
			let { unit } = parseIM(iNumber);
			number = H.accept(number, Types.NUMBER_NO_BOOLEAN);
			let p = Math.pow(EngineeringFunctions.IMABS(iNumber), number);
			let t = EngineeringFunctions.IMARGUMENT(iNumber);
			let real = p * Math.cos(number * t);
			let imaginary = p * Math.sin(number * t);
			return EngineeringFunctions.COMPLEX(real, imaginary, unit);
		},
		IMPRODUCT: (...params) => {
			let result;
			let i = 0;
			H.flattenParams(params, null, false, (item) => {
				if (i === 0) {
					result = H.accept(item);
					parseIM(result);
				} else {
					const res1 = parseIM(result);
					const a = res1.real, b = res1.im, unit1 = res1.unit;
					const res2 = parseIM(item);
					const c = res2.real, d = res2.im;
					if (unit1 !== res2.unit) throw FormulaError.VALUE;
					result = EngineeringFunctions.COMPLEX(a * c - b * d, a * d + b * c);
				}
				i++;
			}, 1);
			return result;
		},
		IMREAL: (iNumber) => {
			return parseIM(iNumber).real;
		},
		IMSEC: (iNumber) => {
			return EngineeringFunctions.IMDIV("1", EngineeringFunctions.IMCOS(iNumber));
		},
		IMSECH: (iNumber) => {
			return EngineeringFunctions.IMDIV("1", EngineeringFunctions.IMCOSH(iNumber));
		},
		IMSIN: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let realInput = Math.sin(real) * (Math.exp(im) + Math.exp(-im)) / 2;
			let imaginaryInput = Math.cos(real) * (Math.exp(im) - Math.exp(-im)) / 2;
			return EngineeringFunctions.COMPLEX(realInput, imaginaryInput, unit);
		},
		IMSINH: (iNumber) => {
			const { real, im, unit } = parseIM(iNumber);
			let realInput = Math.cos(im) * (Math.exp(real) - Math.exp(-real)) / 2;
			let imaginaryInput = Math.sin(im) * (Math.exp(real) + Math.exp(-real)) / 2;
			return EngineeringFunctions.COMPLEX(realInput, imaginaryInput, unit);
		},
		IMSQRT: (iNumber) => {
			const { unit } = parseIM(iNumber);
			let power = Math.sqrt(EngineeringFunctions.IMABS(iNumber));
			let argument = EngineeringFunctions.IMARGUMENT(iNumber);
			return EngineeringFunctions.COMPLEX(power * Math.cos(argument / 2), power * Math.sin(argument / 2), unit);
		},
		IMSUB: (iNumber1, iNumber2) => {
			const res1 = parseIM(iNumber1);
			const a = res1.real, b = res1.im, unit1 = res1.unit;
			const res2 = parseIM(iNumber2);
			const c = res2.real, d = res2.im;
			if (unit1 !== res2.unit) throw FormulaError.VALUE;
			return EngineeringFunctions.COMPLEX(a - c, b - d, unit1);
		},
		IMSUM: (...params) => {
			let realSum = 0, imSum = 0, prevUnit;
			H.flattenParams(params, null, false, (item) => {
				const { real, im, unit } = parseIM(item);
				if (!prevUnit) prevUnit = unit;
				if (prevUnit !== unit) throw FormulaError.VALUE;
				realSum += real;
				imSum += im;
			});
			return EngineeringFunctions.COMPLEX(realSum, imSum, prevUnit);
		},
		IMTAN: (iNumber) => {
			const { unit } = parseIM(iNumber);
			return EngineeringFunctions.IMDIV(EngineeringFunctions.IMSIN(iNumber), EngineeringFunctions.IMCOS(iNumber), unit);
		},
		OCT2BIN: (number, places) => {
			number = H.accept(number, Types.STRING);
			places = H.accept(places, Types.NUMBER, null);
			if (number.length > 10) throw FormulaError.NUM;
			if (places > 10) throw FormulaError.NUM;
			if (places !== null && places < 0) throw FormulaError.NUM;
			places = Math.trunc(places);
			let isNegative = number.length === 10 && number.substring(0, 1) === "7";
			let toDecimal = EngineeringFunctions.OCT2DEC(number);
			if (toDecimal < MIN_BIN || toDecimal > MAX_BIN) return FormulaError.NUM;
			if (isNegative) return "1" + TextFunctions.REPT("0", 9 - (512 + toDecimal).toString(2).length) + (512 + toDecimal).toString(2);
			let result = toDecimal.toString(2);
			if (places === 0) return result;
			if (places < result.length) throw FormulaError.NUM;
			return TextFunctions.REPT("0", places - result.length) + result;
		},
		OCT2DEC: (number) => {
			number = H.accept(number, Types.STRING);
			if (number.length > 10) throw FormulaError.NUM;
			for (const n of number) if (n < "0" || n > "7") throw FormulaError.NUM;
			let result = parseInt(number, 8);
			return result >= 536870912 ? result - 1073741824 : result;
		},
		OCT2HEX: (number, places) => {
			number = H.accept(number, Types.STRING);
			places = H.accept(places, Types.NUMBER_NO_BOOLEAN, null);
			if (number.length > 10) throw FormulaError.NUM;
			for (const n of number) if (n < "0" || n > "7") throw FormulaError.NUM;
			places = Math.trunc(places);
			if (places < 0 || places > 10) throw FormulaError.NUM;
			let toDecimal = EngineeringFunctions.OCT2DEC(number);
			let toHex = EngineeringFunctions.DEC2HEX(toDecimal);
			if (places === 0) return toHex;
			if (places < toHex.length) throw FormulaError.NUM;
			else return TextFunctions.REPT("0", places - toHex.length) + toHex;
		}
	};
	module.exports = EngineeringFunctions;
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/reference.js
var require_reference = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types, WildCard, Address } = require_helpers();
	var Collection = require_collection();
	var H = FormulaHelpers;
	module.exports = {
		ADDRESS: (rowNumber, columnNumber, absNum, a1, sheetText) => {
			rowNumber = H.accept(rowNumber, Types.NUMBER);
			columnNumber = H.accept(columnNumber, Types.NUMBER);
			absNum = H.accept(absNum, Types.NUMBER, 1);
			a1 = H.accept(a1, Types.BOOLEAN, true);
			sheetText = H.accept(sheetText, Types.STRING, "");
			if (rowNumber < 1 || columnNumber < 1 || absNum < 1 || absNum > 4) throw FormulaError.VALUE;
			let result = "";
			if (sheetText.length > 0) {
				if (/[^A-Za-z_.\d\u007F-\uFFFF]/.test(sheetText)) result += `'${sheetText}'!`;
				else result += sheetText + "!";
			}
			if (a1) {
				result += absNum === 1 || absNum === 3 ? "$" : "";
				result += Address.columnNumberToName(columnNumber);
				result += absNum === 1 || absNum === 2 ? "$" : "";
				result += rowNumber;
			} else {
				result += "R";
				result += absNum === 4 || absNum === 3 ? `[${rowNumber}]` : rowNumber;
				result += "C";
				result += absNum === 4 || absNum === 2 ? `[${columnNumber}]` : columnNumber;
			}
			return result;
		},
		AREAS: (refs) => {
			refs = H.accept(refs);
			if (refs instanceof Collection) return refs.length;
			return 1;
		},
		CHOOSE: (indexNum, ...values) => {},
		COLUMN: (context, obj) => {
			if (obj == null) {
				if (context.position.col != null) return context.position.col;
				else throw Error("FormulaParser.parse is called without position parameter.");
			} else {
				if (typeof obj !== "object" || Array.isArray(obj)) throw FormulaError.VALUE;
				if (H.isCellRef(obj)) return obj.ref.col;
				else if (H.isRangeRef(obj)) return obj.ref.from.col;
				else throw Error("ReferenceFunctions.COLUMN should not reach here.");
			}
		},
		COLUMNS: (context, obj) => {
			if (obj == null) throw Error("COLUMNS requires one argument");
			if (typeof obj != "object" || Array.isArray(obj)) throw FormulaError.VALUE;
			if (H.isCellRef(obj)) return 1;
			else if (H.isRangeRef(obj)) return Math.abs(obj.ref.from.col - obj.ref.to.col) + 1;
			else throw Error("ReferenceFunctions.COLUMNS should not reach here.");
		},
		HLOOKUP: (lookupValue, tableArray, rowIndexNum, rangeLookup) => {
			lookupValue = H.accept(lookupValue);
			try {
				tableArray = H.accept(tableArray, Types.ARRAY, void 0, false);
			} catch (e) {
				if (e instanceof FormulaError) throw FormulaError.NA;
				throw e;
			}
			rowIndexNum = H.accept(rowIndexNum, Types.NUMBER);
			rangeLookup = H.accept(rangeLookup, Types.BOOLEAN, true);
			if (rowIndexNum < 1) throw FormulaError.VALUE;
			if (tableArray[rowIndexNum - 1] === void 0) throw FormulaError.REF;
			const lookupType = typeof lookupValue;
			if (rangeLookup) {
				let prevValue = lookupType === typeof tableArray[0][0] ? tableArray[0][0] : null;
				for (let i = 1; i < tableArray[0].length; i++) {
					const currValue = tableArray[0][i];
					if (typeof currValue !== lookupType) continue;
					if (prevValue > lookupValue && currValue > lookupValue) throw FormulaError.NA;
					if (currValue === lookupValue) return tableArray[rowIndexNum - 1][i];
					if (prevValue != null && currValue > lookupValue && prevValue <= lookupValue) return tableArray[rowIndexNum - 1][i - 1];
					prevValue = currValue;
				}
				if (prevValue == null) throw FormulaError.NA;
				return prevValue;
			} else {
				let index = -1;
				if (WildCard.isWildCard(lookupValue)) index = tableArray[0].findIndex((item) => {
					return WildCard.toRegex(lookupValue, "i").test(item);
				});
				else index = tableArray[0].findIndex((item) => {
					return item === lookupValue;
				});
				if (index === -1) throw FormulaError.NA;
				return tableArray[rowIndexNum - 1][index];
			}
		},
		INDEX: (context, ranges, rowNum, colNum, areaNum) => {
			rowNum = context.utils.extractRefValue(rowNum);
			rowNum = {
				value: rowNum.val,
				isArray: rowNum.isArray
			};
			rowNum = H.accept(rowNum, Types.NUMBER);
			rowNum = Math.trunc(rowNum);
			if (colNum == null) colNum = 1;
			else {
				colNum = context.utils.extractRefValue(colNum);
				colNum = {
					value: colNum.val,
					isArray: colNum.isArray
				};
				colNum = H.accept(colNum, Types.NUMBER, 1);
				colNum = Math.trunc(colNum);
			}
			if (areaNum == null) areaNum = 1;
			else {
				areaNum = context.utils.extractRefValue(areaNum);
				areaNum = {
					value: areaNum.val,
					isArray: areaNum.isArray
				};
				areaNum = H.accept(areaNum, Types.NUMBER, 1);
				areaNum = Math.trunc(areaNum);
			}
			let range = ranges;
			if (ranges instanceof Collection) range = ranges.refs[areaNum - 1];
			else if (areaNum > 1) throw FormulaError.REF;
			if (rowNum === 0 && colNum === 0) return range;
			if (rowNum === 0) {
				if (H.isRangeRef(range)) {
					if (range.ref.to.col - range.ref.from.col < colNum - 1) throw FormulaError.REF;
					range.ref.from.col += colNum - 1;
					range.ref.to.col = range.ref.from.col;
					return range;
				} else if (Array.isArray(range)) {
					const res = [];
					range.forEach((row) => res.push([row[colNum - 1]]));
					return res;
				}
			}
			if (colNum === 0) {
				if (H.isRangeRef(range)) {
					if (range.ref.to.row - range.ref.from.row < rowNum - 1) throw FormulaError.REF;
					range.ref.from.row += rowNum - 1;
					range.ref.to.row = range.ref.from.row;
					return range;
				} else if (Array.isArray(range)) return range[colNum - 1];
			}
			if (rowNum !== 0 && colNum !== 0) {
				if (H.isRangeRef(range)) {
					range = range.ref;
					if (range.to.row - range.from.row < rowNum - 1 || range.to.col - range.from.col < colNum - 1) throw FormulaError.REF;
					return { ref: {
						row: range.from.row + rowNum - 1,
						col: range.from.col + colNum - 1
					} };
				} else if (H.isCellRef(range)) {
					range = range.ref;
					if (rowNum > 1 || colNum > 1) throw FormulaError.REF;
					return { ref: {
						row: range.row + rowNum - 1,
						col: range.col + colNum - 1
					} };
				} else if (Array.isArray(range)) {
					if (range.length < rowNum || range[0].length < colNum) throw FormulaError.REF;
					return range[rowNum - 1][colNum - 1];
				}
			}
		},
		MATCH: () => {},
		ROW: (context, obj) => {
			if (obj == null) {
				if (context.position.row != null) return context.position.row;
				else throw Error("FormulaParser.parse is called without position parameter.");
			} else {
				if (typeof obj !== "object" || Array.isArray(obj)) throw FormulaError.VALUE;
				if (H.isCellRef(obj)) return obj.ref.row;
				else if (H.isRangeRef(obj)) return obj.ref.from.row;
				else throw Error("ReferenceFunctions.ROW should not reach here.");
			}
		},
		ROWS: (context, obj) => {
			if (obj == null) throw Error("ROWS requires one argument");
			if (typeof obj != "object" || Array.isArray(obj)) throw FormulaError.VALUE;
			if (H.isCellRef(obj)) return 1;
			else if (H.isRangeRef(obj)) return Math.abs(obj.ref.from.row - obj.ref.to.row) + 1;
			else throw Error("ReferenceFunctions.ROWS should not reach here.");
		},
		TRANSPOSE: (array) => {
			array = H.accept(array, Types.ARRAY, void 0, false);
			const result = [];
			for (let i = 0; i < array[0].length; i++) {
				result[i] = [];
				for (let j = 0; j < array.length; j++) result[i][j] = array[j][i];
			}
			return result;
		},
		VLOOKUP: (lookupValue, tableArray, colIndexNum, rangeLookup) => {
			lookupValue = H.accept(lookupValue);
			try {
				tableArray = H.accept(tableArray, Types.ARRAY, void 0, false);
			} catch (e) {
				if (e instanceof FormulaError) throw FormulaError.NA;
				throw e;
			}
			colIndexNum = H.accept(colIndexNum, Types.NUMBER);
			rangeLookup = H.accept(rangeLookup, Types.BOOLEAN, true);
			if (colIndexNum < 1) throw FormulaError.VALUE;
			if (tableArray[0][colIndexNum - 1] === void 0) throw FormulaError.REF;
			const lookupType = typeof lookupValue;
			if (rangeLookup) {
				let prevValue = lookupType === typeof tableArray[0][0] ? tableArray[0][0] : null;
				for (let i = 1; i < tableArray.length; i++) {
					const currRow = tableArray[i];
					const currValue = tableArray[i][0];
					if (typeof currValue !== lookupType) continue;
					if (prevValue > lookupValue && currValue > lookupValue) throw FormulaError.NA;
					if (currValue === lookupValue) return currRow[colIndexNum - 1];
					if (prevValue != null && currValue > lookupValue && prevValue <= lookupValue) return tableArray[i - 1][colIndexNum - 1];
					prevValue = currValue;
				}
				if (prevValue == null) throw FormulaError.NA;
				return prevValue;
			} else {
				let index = -1;
				if (WildCard.isWildCard(lookupValue)) index = tableArray.findIndex((currRow) => {
					return WildCard.toRegex(lookupValue, "i").test(currRow[0]);
				});
				else index = tableArray.findIndex((currRow) => {
					return currRow[0] === lookupValue;
				});
				if (index === -1) throw FormulaError.NA;
				return tableArray[index][colIndexNum - 1];
			}
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/information.js
var require_information = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	var error2Number = {
		"#NULL!": 1,
		"#DIV/0!": 2,
		"#VALUE!": 3,
		"#REF!": 4,
		"#NAME?": 5,
		"#NUM!": 6,
		"#N/A": 7
	};
	module.exports = {
		CELL: (infoType, reference) => {},
		"ERROR.TYPE": (value) => {
			value = H.accept(value);
			if (value instanceof FormulaError) return error2Number[value.toString()];
			throw FormulaError.NA;
		},
		INFO: () => {},
		ISBLANK: (value) => {
			if (!value.ref) return false;
			return value.value == null || value.value === "";
		},
		ISERR: (value) => {
			value = H.accept(value);
			return value instanceof FormulaError && value.toString() !== "#N/A";
		},
		ISERROR: (value) => {
			value = H.accept(value);
			return value instanceof FormulaError;
		},
		ISEVEN: (number) => {
			number = H.accept(number, Types.NUMBER);
			number = Math.trunc(number);
			return number % 2 === 0;
		},
		ISLOGICAL: (value) => {
			value = H.accept(value);
			return typeof value === "boolean";
		},
		ISNA: (value) => {
			value = H.accept(value);
			return value instanceof FormulaError && value.toString() === "#N/A";
		},
		ISNONTEXT: (value) => {
			value = H.accept(value);
			return typeof value !== "string";
		},
		ISNUMBER: (value) => {
			value = H.accept(value);
			return typeof value === "number";
		},
		ISREF: (value) => {
			if (!value.ref) return false;
			if (H.isCellRef(value) && (value.ref.row > 1048576 || value.ref.col > 16384)) return false;
			if (H.isRangeRef(value) && (value.ref.from.row > 1048576 || value.ref.from.col > 16384 || value.ref.to.row > 1048576 || value.ref.to.col > 16384)) return false;
			value = H.accept(value);
			return !(value instanceof FormulaError && value.toString() === "#REF!");
		},
		ISTEXT: (value) => {
			value = H.accept(value);
			return typeof value === "string";
		},
		N: (value) => {
			value = H.accept(value);
			const type = typeof value;
			if (type === "number") return value;
			else if (type === "boolean") return Number(value);
			else if (value instanceof FormulaError) throw value;
			return 0;
		},
		NA: () => {
			throw FormulaError.NA;
		},
		TYPE: (value) => {
			if (value.ref) {
				if (H.isRangeRef(value)) return 16;
				else if (H.isCellRef(value)) {
					value = H.accept(value);
					if (typeof value === "string" && value.length === 0) return 1;
				}
			}
			value = H.accept(value);
			const type = typeof value;
			if (type === "number") return 1;
			else if (type === "string") return 2;
			else if (type === "boolean") return 4;
			else if (value instanceof FormulaError) return 16;
			else if (Array.isArray(value)) return 64;
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/distribution.js
var require_distribution = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	var jStat = require_jstat();
	var MathFunctions = require_math();
	var SQRT2PI = 2.5066282746310002;
	var DistributionFunctions = {
		"BETA.DIST": (x, alpha, beta, cumulative, a, b) => {
			x = H.accept(x, Types.NUMBER);
			alpha = H.accept(alpha, Types.NUMBER);
			beta = H.accept(beta, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			a = H.accept(a, Types.NUMBER, 0);
			b = H.accept(b, Types.NUMBER, 1);
			if (alpha <= 0 || beta <= 0 || x < a || x > b || a === b) throw FormulaError.NUM;
			x = (x - a) / (b - a);
			return cumulative ? jStat.beta.cdf(x, alpha, beta) : jStat.beta.pdf(x, alpha, beta) / (b - a);
		},
		"BETA.INV": (probability, alpha, beta, a, b) => {
			probability = H.accept(probability, Types.NUMBER);
			alpha = H.accept(alpha, Types.NUMBER);
			beta = H.accept(beta, Types.NUMBER);
			a = H.accept(a, Types.NUMBER, 0);
			b = H.accept(b, Types.NUMBER, 1);
			if (alpha <= 0 || beta <= 0 || probability <= 0 || probability > 1) throw FormulaError.NUM;
			return jStat.beta.inv(probability, alpha, beta) * (b - a) + a;
		},
		"BINOM.DIST": (numberS, trials, probabilityS, cumulative) => {
			numberS = H.accept(numberS, Types.NUMBER);
			trials = H.accept(trials, Types.NUMBER);
			probabilityS = H.accept(probabilityS, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (trials < 0 || probabilityS < 0 || probabilityS > 1 || numberS < 0 || numberS > trials) throw FormulaError.NUM;
			return cumulative ? jStat.binomial.cdf(numberS, trials, probabilityS) : jStat.binomial.pdf(numberS, trials, probabilityS);
		},
		"BINOM.DIST.RANGE": (trials, probabilityS, numberS, numberS2) => {
			trials = H.accept(trials, Types.NUMBER);
			probabilityS = H.accept(probabilityS, Types.NUMBER);
			numberS = H.accept(numberS, Types.NUMBER);
			numberS2 = H.accept(numberS2, Types.NUMBER, numberS);
			if (trials < 0 || probabilityS < 0 || probabilityS > 1 || numberS < 0 || numberS > trials || numberS2 < numberS || numberS2 > trials) throw FormulaError.NUM;
			let result = 0;
			for (let i = numberS; i <= numberS2; i++) result += MathFunctions.COMBIN(trials, i) * Math.pow(probabilityS, i) * Math.pow(1 - probabilityS, trials - i);
			return result;
		},
		"BINOM.INV": (trials, probabilityS, alpha) => {
			trials = H.accept(trials, Types.NUMBER);
			probabilityS = H.accept(probabilityS, Types.NUMBER);
			alpha = H.accept(alpha, Types.NUMBER);
			if (trials < 0 || probabilityS < 0 || probabilityS > 1 || alpha < 0 || alpha > 1) throw FormulaError.NUM;
			let x = 0;
			while (x <= trials) {
				if (jStat.binomial.cdf(x, trials, probabilityS) >= alpha) return x;
				x++;
			}
		},
		"CHISQ.DIST": (x, degFreedom, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			degFreedom = H.accept(degFreedom, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.NUMBER);
			degFreedom = Math.trunc(degFreedom);
			if (x < 0 || degFreedom < 1 || degFreedom > 10 ** 10) throw FormulaError.NUM;
			return cumulative ? jStat.chisquare.cdf(x, degFreedom) : jStat.chisquare.pdf(x, degFreedom);
		},
		"CHISQ.DIST.RT": (x, degFreedom) => {
			x = H.accept(x, Types.NUMBER);
			degFreedom = H.accept(degFreedom, Types.NUMBER);
			degFreedom = Math.trunc(degFreedom);
			if (x < 0 || degFreedom < 1 || degFreedom > 10 ** 10) throw FormulaError.NUM;
			return 1 - jStat.chisquare.cdf(x, degFreedom);
		},
		"CHISQ.INV": (probability, degFreedom) => {
			probability = H.accept(probability, Types.NUMBER);
			degFreedom = H.accept(degFreedom, Types.NUMBER);
			degFreedom = Math.trunc(degFreedom);
			if (probability < 0 || probability > 1 || degFreedom < 1 || degFreedom > 10 ** 10) throw FormulaError.NUM;
			return jStat.chisquare.inv(probability, degFreedom);
		},
		"CHISQ.INV.RT": (probability, degFreedom) => {
			probability = H.accept(probability, Types.NUMBER);
			degFreedom = H.accept(degFreedom, Types.NUMBER);
			degFreedom = Math.trunc(degFreedom);
			if (probability < 0 || probability > 1 || degFreedom < 1 || degFreedom > 10 ** 10) throw FormulaError.NUM;
			return jStat.chisquare.inv(1 - probability, degFreedom);
		},
		"CHISQ.TEST": (actualRange, expectedRange) => {
			const actual = H.accept(actualRange, Types.ARRAY, void 0, false, false);
			const expected = H.accept(expectedRange, Types.ARRAY, void 0, false, false);
			if (actual.length !== expected.length || actual[0].length !== expected[0].length || actual.length === 1 && actual[0].length === 1) throw FormulaError.NA;
			const row = actual.length;
			const col = actual[0].length;
			let dof = (row - 1) * (col - 1);
			if (row === 1) dof = col - 1;
			else dof = row - 1;
			let xsqr = 0;
			for (let i = 0; i < row; i++) for (let j = 0; j < col; j++) {
				if (typeof actual[i][j] !== "number" || typeof expected[i][j] !== "number") continue;
				if (expected[i][j] === 0) throw FormulaError.DIV0;
				xsqr += Math.pow(actual[i][j] - expected[i][j], 2) / expected[i][j];
			}
			let p = Math.exp(-.5 * xsqr);
			if (dof % 2 === 1) p = p * Math.sqrt(2 * xsqr / Math.PI);
			let k = dof;
			while (k >= 2) {
				p = p * xsqr / k;
				k = k - 2;
			}
			let t = p, a = dof;
			while (t > 1e-15 * p) {
				a = a + 2;
				t = t * xsqr / a;
				p = p + t;
			}
			return 1 - p;
		},
		"CONFIDENCE.NORM": (alpha, std, size) => {
			alpha = H.accept(alpha, Types.NUMBER);
			std = H.accept(std, Types.NUMBER);
			size = H.accept(size, Types.NUMBER);
			size = Math.trunc(size);
			if (alpha <= 0 || alpha >= 1 || std <= 0 || size < 1) throw FormulaError.NUM;
			return jStat.normalci(1, alpha, std, size)[1] - 1;
		},
		"CONFIDENCE.T": (alpha, std, size) => {
			alpha = H.accept(alpha, Types.NUMBER);
			std = H.accept(std, Types.NUMBER);
			size = H.accept(size, Types.NUMBER);
			size = Math.trunc(size);
			if (alpha <= 0 || alpha >= 1 || std <= 0 || size < 1) throw FormulaError.NUM;
			if (size === 1) throw FormulaError.DIV0;
			return jStat.tci(1, alpha, std, size)[1] - 1;
		},
		CORREL: (array1, array2) => {
			array1 = H.accept(array1, Types.ARRAY, void 0, true, true);
			array2 = H.accept(array2, Types.ARRAY, void 0, true, true);
			if (array1.length !== array2.length) throw FormulaError.NA;
			const filterArr1 = [], filterArr2 = [];
			for (let i = 0; i < array1.length; i++) {
				if (typeof array1[i] !== "number" || typeof array2[i] !== "number") continue;
				filterArr1.push(array1[i]);
				filterArr2.push(array2[i]);
			}
			if (filterArr1.length <= 1) throw FormulaError.DIV0;
			return jStat.corrcoeff(filterArr1, filterArr2);
		},
		"COVARIANCE.P": (array1, array2) => {
			array1 = H.accept(array1, Types.ARRAY, void 0, true, true);
			array2 = H.accept(array2, Types.ARRAY, void 0, true, true);
			if (array1.length !== array2.length) throw FormulaError.NA;
			const filterArr1 = [], filterArr2 = [];
			for (let i = 0; i < array1.length; i++) {
				if (typeof array1[i] !== "number" || typeof array2[i] !== "number") continue;
				filterArr1.push(array1[i]);
				filterArr2.push(array2[i]);
			}
			const mean1 = jStat.mean(filterArr1), mean2 = jStat.mean(filterArr2);
			let result = 0;
			for (let i = 0; i < filterArr1.length; i++) result += (filterArr1[i] - mean1) * (filterArr2[i] - mean2);
			return result / filterArr1.length;
		},
		"COVARIANCE.S": (array1, array2) => {
			array1 = H.accept(array1, Types.ARRAY, void 0, true, true);
			array2 = H.accept(array2, Types.ARRAY, void 0, true, true);
			if (array1.length !== array2.length) throw FormulaError.NA;
			const filterArr1 = [], filterArr2 = [];
			for (let i = 0; i < array1.length; i++) {
				if (typeof array1[i] !== "number" || typeof array2[i] !== "number") continue;
				filterArr1.push(array1[i]);
				filterArr2.push(array2[i]);
			}
			if (filterArr1.length <= 1) throw FormulaError.DIV0;
			return jStat.covariance(filterArr1, filterArr2);
		},
		DEVSQ: (...numbers) => {
			let sum = 0, x = [];
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				if (typeof item === "number") {
					sum += item;
					x.push(item);
				}
			});
			const mean = sum / x.length;
			sum = 0;
			for (let i = 0; i < x.length; i++) sum += (x[i] - mean) ** 2;
			return sum;
		},
		"EXPON.DIST": (x, lambda, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			lambda = H.accept(lambda, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (x < 0 || lambda <= 0) throw FormulaError.NUM;
			return cumulative ? jStat.exponential.cdf(x, lambda) : jStat.exponential.pdf(x, lambda);
		},
		"F.DIST": (x, d1, d2, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			d1 = H.accept(d1, Types.NUMBER);
			d2 = H.accept(d2, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (x < 0 || d1 < 1 || d2 < 1) throw FormulaError.NUM;
			d1 = Math.trunc(d1);
			d2 = Math.trunc(d2);
			return cumulative ? jStat.centralF.cdf(x, d1, d2) : jStat.centralF.pdf(x, d1, d2);
		},
		"F.DIST.RT": (x, d1, d2) => {
			x = H.accept(x, Types.NUMBER);
			d1 = H.accept(d1, Types.NUMBER);
			d2 = H.accept(d2, Types.NUMBER);
			if (x < 0 || d1 < 1 || d2 < 1) throw FormulaError.NUM;
			d1 = Math.trunc(d1);
			d2 = Math.trunc(d2);
			return 1 - jStat.centralF.cdf(x, d1, d2);
		},
		"F.INV": (probability, d1, d2) => {
			probability = H.accept(probability, Types.NUMBER);
			d1 = H.accept(d1, Types.NUMBER);
			d2 = H.accept(d2, Types.NUMBER);
			if (probability < 0 || probability > 1) throw FormulaError.NUM;
			if (d1 < 1 || d2 < 1) throw FormulaError.NUM;
			d1 = Math.trunc(d1);
			d2 = Math.trunc(d2);
			return jStat.centralF.inv(probability, d1, d2);
		},
		"F.INV.RT": (probability, d1, d2) => {
			probability = H.accept(probability, Types.NUMBER);
			d1 = H.accept(d1, Types.NUMBER);
			d2 = H.accept(d2, Types.NUMBER);
			if (probability < 0 || probability > 1) throw FormulaError.NUM;
			if (d1 < 1 || d1 >= Math.pow(10, 10)) throw FormulaError.NUM;
			if (d2 < 1 || d2 >= Math.pow(10, 10)) throw FormulaError.NUM;
			d1 = Math.trunc(d1);
			d2 = Math.trunc(d2);
			return jStat.centralF.inv(1 - probability, d1, d2);
		},
		/**
		* https://en.wikipedia.org/wiki/F-test_of_equality_of_variances
		*/
		"F.TEST": (array1, array2) => {
			array1 = H.accept(array1, Types.ARRAY, void 0, true, true);
			array2 = H.accept(array2, Types.ARRAY, void 0, true, true);
			const x1 = [], x2 = [];
			let x1Mean = 0, x2Mean = 0;
			for (let i = 0; i < Math.max(array1.length, array2.length); i++) {
				if (typeof array1[i] === "number") {
					x1.push(array1[i]);
					x1Mean += array1[i];
				}
				if (typeof array2[i] === "number") {
					x2.push(array2[i]);
					x2Mean += array2[i];
				}
			}
			if (x1.length <= 1 || x2.length <= 1) throw FormulaError.DIV0;
			x1Mean /= x1.length;
			x2Mean /= x2.length;
			let s1 = 0, s2 = 0;
			for (let i = 0; i < x1.length; i++) s1 += (x1Mean - x1[i]) ** 2;
			s1 /= x1.length - 1;
			for (let i = 0; i < x2.length; i++) s2 += (x2Mean - x2[i]) ** 2;
			s2 /= x2.length - 1;
			return jStat.centralF.cdf(s1 / s2, x1.length - 1, x2.length - 1) * 2;
		},
		FISHER: (x) => {
			x = H.accept(x, Types.NUMBER);
			if (x <= -1 || x >= 1) throw FormulaError.NUM;
			return Math.log((1 + x) / (1 - x)) / 2;
		},
		FISHERINV: (x) => {
			x = H.accept(x, Types.NUMBER);
			let e2y = Math.exp(2 * x);
			return (e2y - 1) / (e2y + 1);
		},
		FORECAST: (x, knownYs, knownXs) => {
			x = H.accept(x, Types.NUMBER);
			knownYs = H.accept(knownYs, Types.ARRAY, void 0, true, true);
			knownXs = H.accept(knownXs, Types.ARRAY, void 0, true, true);
			if (knownXs.length !== knownYs.length) throw FormulaError.NA;
			const filteredY = [], filteredX = [];
			let xAllEqual = true;
			for (let i = 0; i < knownYs.length; i++) {
				if (typeof knownYs[i] !== "number" || typeof knownXs[i] !== "number") continue;
				filteredY.push(knownYs[i]);
				filteredX.push(knownXs[i]);
				if (knownXs[i] !== knownXs[0]) xAllEqual = false;
			}
			if (xAllEqual) throw FormulaError.DIV0;
			const yMean = jStat.mean(filteredY);
			const xMean = jStat.mean(filteredX);
			let numerator = 0, denominator = 0;
			for (let i = 0; i < filteredY.length; i++) {
				numerator += (filteredX[i] - xMean) * (filteredY[i] - yMean);
				denominator += (filteredX[i] - xMean) ** 2;
			}
			const b = numerator / denominator;
			return yMean - b * xMean + b * x;
		},
		"FORECAST.ETS": () => {},
		"FORECAST.ETS.CONFINT": () => {},
		"FORECAST.ETS.SEASONALITY": () => {},
		"FORECAST.ETS.STAT": () => {},
		"FORECAST.LINEAR": (...params) => {
			return DistributionFunctions.FORECAST(...params);
		},
		FREQUENCY: (dataArray, binsArray) => {
			dataArray = H.accept(dataArray, Types.ARRAY, void 0, true, true);
			binsArray = H.accept(binsArray, Types.ARRAY, void 0, true, true);
			const binsArrayFiltered = [];
			for (let i = 0; i < binsArray.length; i++) {
				if (typeof binsArray[i] !== "number") continue;
				binsArrayFiltered.push(binsArray[i]);
			}
			binsArrayFiltered.sort();
			binsArrayFiltered.push(Infinity);
			const result = [];
			for (let j = 0; j < binsArrayFiltered.length; j++) {
				result[j] = [];
				result[j][0] = 0;
				for (let i = 0; i < dataArray.length; i++) {
					if (typeof dataArray[i] !== "number") continue;
					if (dataArray[i] <= binsArrayFiltered[j]) {
						result[j][0]++;
						dataArray[i] = null;
					}
				}
			}
			return result;
		},
		GAMMA: (x) => {
			x = H.accept(x, Types.NUMBER);
			if (x === 0 || x < 0 && x === Math.trunc(x)) throw FormulaError.NUM;
			return jStat.gammafn(x);
		},
		"GAMMA.DIST": (x, alpha, beta, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			alpha = H.accept(alpha, Types.NUMBER);
			beta = H.accept(beta, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (x < 0 || alpha <= 0 || beta <= 0) throw FormulaError.NUM;
			return cumulative ? jStat.gamma.cdf(x, alpha, beta, true) : jStat.gamma.pdf(x, alpha, beta, false);
		},
		"GAMMA.INV": (probability, alpha, beta) => {
			probability = H.accept(probability, Types.NUMBER);
			alpha = H.accept(alpha, Types.NUMBER);
			beta = H.accept(beta, Types.NUMBER);
			if (probability < 0 || probability > 1 || alpha <= 0 || beta <= 0) throw FormulaError.NUM;
			return jStat.gamma.inv(probability, alpha, beta);
		},
		GAMMALN: (x) => {
			x = H.accept(x, Types.NUMBER);
			if (x <= 0) throw FormulaError.NUM;
			return jStat.gammaln(x);
		},
		"GAMMALN.PRECISE": (x) => {
			x = H.accept(x, Types.NUMBER);
			if (x <= 0) throw FormulaError.NUM;
			return jStat.gammaln(x);
		},
		GAUSS: (z) => {
			z = H.accept(z, Types.NUMBER);
			return jStat.normal.cdf(z, 0, 1) - .5;
		},
		GEOMEAN: (...numbers) => {
			const filterArr = [];
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				if (typeof item === "number") filterArr.push(item);
			});
			return jStat.geomean(filterArr);
		},
		GROWTH: (knownY, knownX, newX, useConst) => {
			knownY = H.accept(knownY, Types.ARRAY, void 0, true, true);
			for (let i = 0; i < knownY.length; i++) if (typeof knownY[i] !== "number") throw FormulaError.VALUE;
			knownX = H.accept(knownX, Types.ARRAY, null, true, true);
			const isKnownXOmitted = knownX == null;
			if (knownX == null) {
				knownX = [];
				for (let i = 1; i <= knownY.length; i++) knownX.push(i);
			} else {
				if (knownX.length !== knownY.length) throw FormulaError.REF;
				for (let i = 0; i < knownX.length; i++) if (typeof knownX[i] !== "number") throw FormulaError.VALUE;
			}
			newX = H.accept(newX, Types.ARRAY, null, false, true);
			if (newX == null && isKnownXOmitted) {
				newX = [];
				for (let i = 1; i <= knownY.length; i++) newX.push(i);
				newX = [newX];
			} else if (newX == null) newX = Array.isArray(knownX[0]) ? knownX : [knownX];
			useConst = H.accept(useConst, Types.BOOLEAN, true);
			const n = knownY.length;
			let avg_x = 0, avg_y = 0, avg_xy = 0, avg_xx = 0;
			for (let i = 0; i < n; i++) {
				const x = knownX[i];
				const y = Math.log(knownY[i]);
				avg_x += x;
				avg_y += y;
				avg_xy += x * y;
				avg_xx += x * x;
			}
			avg_x /= n;
			avg_y /= n;
			avg_xy /= n;
			avg_xx /= n;
			let beta;
			let alpha;
			if (useConst) {
				beta = (avg_xy - avg_x * avg_y) / (avg_xx - avg_x * avg_x);
				alpha = avg_y - beta * avg_x;
			} else {
				beta = avg_xy / avg_xx;
				alpha = 0;
			}
			const new_y = [];
			for (let i = 0; i < newX.length; i++) {
				new_y[i] = [];
				for (let j = 0; j < newX[0].length; j++) {
					if (typeof newX[i][j] !== "number") throw FormulaError.VALUE;
					new_y[i][j] = Math.exp(alpha + beta * newX[i][j]);
				}
			}
			return new_y;
		},
		HARMEAN: (...numbers) => {
			let cnt = 0, denominator = 0;
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				if (typeof item === "number") {
					denominator += 1 / item;
					cnt++;
				}
			});
			return cnt / denominator;
		},
		"HYPGEOM.DIST": (sample_s, number_sample, population_s, number_pop, cumulative) => {
			sample_s = H.accept(sample_s, Types.NUMBER);
			number_sample = H.accept(number_sample, Types.NUMBER);
			population_s = H.accept(population_s, Types.NUMBER);
			number_pop = H.accept(number_pop, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			sample_s = Math.trunc(sample_s);
			number_sample = Math.trunc(number_sample);
			population_s = Math.trunc(population_s);
			number_pop = Math.trunc(number_pop);
			if (number_pop <= 0 || sample_s < 0 || number_sample <= 0 || population_s <= 0) throw FormulaError.NUM;
			if (number_sample > number_pop) throw FormulaError.NUM;
			if (population_s > number_pop) throw FormulaError.NUM;
			if (number_sample < sample_s || population_s < sample_s) throw FormulaError.NUM;
			if (sample_s < number_sample - number_pop + population_s) throw FormulaError.NUM;
			function pdf(x, n, M, N) {
				return MathFunctions.COMBIN(M, x) * MathFunctions.COMBIN(N - M, n - x) / MathFunctions.COMBIN(N, n);
			}
			function cdf(x, n, M, N) {
				let result = 0;
				for (let i = 0; i <= x; i++) result += pdf(i, n, M, N);
				return result;
			}
			return cumulative ? cdf(sample_s, number_sample, population_s, number_pop) : pdf(sample_s, number_sample, population_s, number_pop);
		},
		INTERCEPT: (knownYs, knownXs) => {
			knownYs = H.accept(knownYs, Types.ARRAY, void 0, true, true);
			knownXs = H.accept(knownXs, Types.ARRAY, void 0, true, true);
			if (knownXs.length !== knownYs.length) throw FormulaError.NA;
			const filteredY = [], filteredX = [];
			for (let i = 0; i < knownYs.length; i++) {
				if (typeof knownYs[i] !== "number" || typeof knownXs[i] !== "number") continue;
				filteredY.push(knownYs[i]);
				filteredX.push(knownXs[i]);
			}
			if (filteredY.length <= 1) throw FormulaError.DIV0;
			const yMean = jStat.mean(filteredY);
			const xMean = jStat.mean(filteredX);
			let numerator = 0, denominator = 0;
			for (let i = 0; i < filteredY.length; i++) {
				numerator += (filteredX[i] - xMean) * (filteredY[i] - yMean);
				denominator += (filteredX[i] - xMean) ** 2;
			}
			return yMean - numerator / denominator * xMean;
		},
		KURT: (...numbers) => {
			let mean = 0, range = [];
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				if (typeof item === "number") {
					mean += item;
					range.push(item);
				}
			});
			const n = range.length;
			mean /= n;
			let sigma = 0;
			for (let i = 0; i < n; i++) sigma += Math.pow(range[i] - mean, 4);
			sigma = sigma / Math.pow(jStat.stdev(range, true), 4);
			return n * (n + 1) / ((n - 1) * (n - 2) * (n - 3)) * sigma - 3 * (n - 1) * (n - 1) / ((n - 2) * (n - 3));
		},
		LINEST: () => {},
		LOGEST: () => {},
		"LOGNORM.DIST": (x, mean, standard_dev, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			mean = H.accept(mean, Types.NUMBER);
			standard_dev = H.accept(standard_dev, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (x <= 0 || standard_dev <= 0) throw FormulaError.NUM;
			return cumulative ? jStat.lognormal.cdf(x, mean, standard_dev) : jStat.lognormal.pdf(x, mean, standard_dev);
		},
		"LOGNORM.INV": (probability, mean, standard_dev) => {
			probability = H.accept(probability, Types.NUMBER);
			mean = H.accept(mean, Types.NUMBER);
			standard_dev = H.accept(standard_dev, Types.NUMBER);
			if (probability <= 0 || probability >= 1) throw FormulaError.NUM;
			if (standard_dev <= 0) throw FormulaError.NUM;
			return jStat.lognormal.inv(probability, mean, standard_dev);
		},
		"MODE.MULT": () => {},
		"MODE.SNGL": () => {},
		"NEGBINOM.DIST": (number_f, number_s, probability_s, cumulative) => {
			number_f = H.accept(number_f, Types.NUMBER);
			number_s = H.accept(number_s, Types.NUMBER);
			probability_s = H.accept(probability_s, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			number_f = Math.trunc(number_f);
			number_s = Math.trunc(number_s);
			if (probability_s < 0 || probability_s > 1) throw FormulaError.NUM;
			if (number_f < 0 || number_s < 1) throw FormulaError.NUM;
			return cumulative ? jStat.negbin.cdf(number_f, number_s, probability_s) : jStat.negbin.pdf(number_f, number_s, probability_s);
		},
		"NORM.DIST": (x, mean, standard_dev, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			mean = H.accept(mean, Types.NUMBER);
			standard_dev = H.accept(standard_dev, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (standard_dev <= 0) throw FormulaError.NUM;
			return cumulative ? jStat.normal.cdf(x, mean, standard_dev) : jStat.normal.pdf(x, mean, standard_dev);
		},
		"NORM.INV": (probability, mean, standard_dev) => {
			probability = H.accept(probability, Types.NUMBER);
			mean = H.accept(mean, Types.NUMBER);
			standard_dev = H.accept(standard_dev, Types.NUMBER);
			if (probability <= 0 || probability >= 1) throw FormulaError.NUM;
			if (standard_dev <= 0) throw FormulaError.NUM;
			return jStat.normal.inv(probability, mean, standard_dev);
		},
		"NORM.S.DIST": (z, cumulative) => {
			z = H.accept(z, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			return cumulative ? jStat.normal.cdf(z, 0, 1) : jStat.normal.pdf(z, 0, 1);
		},
		"NORM.S.INV": (probability) => {
			probability = H.accept(probability, Types.NUMBER);
			if (probability <= 0 || probability >= 1) throw FormulaError.NUM;
			return jStat.normal.inv(probability, 0, 1);
		},
		PEARSON: () => {},
		"PERCENTILE.EXC": () => {},
		"PERCENTILE.INC": () => {},
		"PERCENTRANK.EXC": () => {},
		"PERCENTRANK.INC": () => {},
		PERMUTATIONA: () => {},
		PHI: (x) => {
			x = H.accept(x, Types.NUMBER);
			return Math.exp(-.5 * x * x) / SQRT2PI;
		},
		"POISSON.DIST": (x, mean, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			mean = H.accept(mean, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (x < 0 || mean < 0) throw FormulaError.NUM;
			x = Math.trunc(x);
			return cumulative ? jStat.poisson.cdf(x, mean) : jStat.poisson.pdf(x, mean);
		},
		"PROB": () => {},
		"QUARTILE.EXC": () => {},
		"QUARTILE.INC": () => {},
		"RANK.AVG": () => {},
		"RANK.EQ": () => {},
		RSQ: () => {},
		SKEW: () => {},
		"SKEW.P": () => {},
		SLOPE: () => {},
		STANDARDIZE: (x, mean, standard_dev) => {
			x = H.accept(x, Types.NUMBER);
			mean = H.accept(mean, Types.NUMBER);
			standard_dev = H.accept(standard_dev, Types.NUMBER);
			if (standard_dev <= 0) throw FormulaError.NUM;
			return (x - mean) / standard_dev;
		},
		"STDEV.P": () => {},
		"STDEV.S": () => {},
		STDEVA: () => {},
		STDEVPA: () => {},
		STEYX: () => {},
		"T.DIST": (x, deg_freedom, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			deg_freedom = H.accept(deg_freedom, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (deg_freedom < 1) throw FormulaError.NUM;
			return cumulative ? jStat.studentt.cdf(x, deg_freedom) : jStat.studentt.pdf(x, deg_freedom);
		},
		"T.DIST.2T": (x, deg_freedom) => {
			x = H.accept(x, Types.NUMBER);
			deg_freedom = H.accept(deg_freedom, Types.NUMBER);
			if (deg_freedom < 1 || x < 0) throw FormulaError.NUM;
			return (1 - jStat.studentt.cdf(x, deg_freedom)) * 2;
		},
		"T.DIST.RT": (x, deg_freedom) => {
			x = H.accept(x, Types.NUMBER);
			deg_freedom = H.accept(deg_freedom, Types.NUMBER);
			if (deg_freedom < 1) throw FormulaError.NUM;
			return 1 - jStat.studentt.cdf(x, deg_freedom);
		},
		"T.INV": (probability, deg_freedom) => {
			probability = H.accept(probability, Types.NUMBER);
			deg_freedom = H.accept(deg_freedom, Types.NUMBER);
			if (probability <= 0 || probability > 1 || deg_freedom < 1) throw FormulaError.NUM;
			deg_freedom = deg_freedom % 1 === 0 ? deg_freedom : Math.trunc(deg_freedom);
			return jStat.studentt.inv(probability, deg_freedom);
		},
		"T.INV.2T": (probability, deg_freedom) => {
			probability = H.accept(probability, Types.NUMBER);
			deg_freedom = H.accept(deg_freedom, Types.NUMBER);
			if (probability <= 0 || probability > 1 || deg_freedom < 1) throw FormulaError.NUM;
			deg_freedom = deg_freedom % 1 === 0 ? deg_freedom : Math.trunc(deg_freedom);
			return Math.abs(jStat.studentt.inv(probability / 2, deg_freedom));
		},
		"T.TEST": () => {},
		TREND: () => {},
		TRIMMEAN: () => {},
		"VAR.P": () => {},
		"VAR.S": () => {},
		"VARA": () => {},
		"VARPA": () => {},
		"WEIBULL.DIST": (x, alpha, beta, cumulative) => {
			x = H.accept(x, Types.NUMBER);
			alpha = H.accept(alpha, Types.NUMBER);
			beta = H.accept(beta, Types.NUMBER);
			cumulative = H.accept(cumulative, Types.BOOLEAN);
			if (x < 0 || alpha <= 0 || beta <= 0) throw FormulaError.NUM;
			return cumulative ? 1 - Math.exp(-Math.pow(x / beta, alpha)) : Math.pow(x, alpha - 1) * Math.exp(-Math.pow(x / beta, alpha)) * alpha / Math.pow(beta, alpha);
		},
		"Z.TEST": () => {}
	};
	module.exports = { DistributionFunctions };
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/statistical.js
var require_statistical = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types, Criteria, Address } = require_helpers();
	var { Infix } = require_operators();
	var H = FormulaHelpers;
	var { DistributionFunctions } = require_distribution();
	module.exports = Object.assign({
		AVEDEV: (...numbers) => {
			let sum = 0;
			const arr = [];
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				if (typeof item === "number") {
					sum += item;
					arr.push(item);
				}
			});
			const avg = sum / arr.length;
			sum = 0;
			for (let i = 0; i < arr.length; i++) sum += Math.abs(arr[i] - avg);
			return sum / arr.length;
		},
		AVERAGE: (...numbers) => {
			let sum = 0, cnt = 0;
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				if (typeof item === "number") {
					sum += item;
					cnt++;
				}
			});
			return sum / cnt;
		},
		AVERAGEA: (...numbers) => {
			let sum = 0, cnt = 0;
			H.flattenParams(numbers, Types.NUMBER, true, (item, info) => {
				const type = typeof item;
				if (type === "number") {
					sum += item;
					cnt++;
				} else if (type === "string") cnt++;
			});
			return sum / cnt;
		},
		AVERAGEIF: (context, range, criteria, averageRange) => {
			const ranges = H.retrieveRanges(context, range, averageRange);
			range = ranges[0];
			averageRange = ranges[1];
			criteria = H.retrieveArg(context, criteria);
			const isCriteriaArray = criteria.isArray;
			criteria = Criteria.parse(H.accept(criteria));
			let sum = 0, cnt = 0;
			range.forEach((row, rowNum) => {
				row.forEach((value, colNum) => {
					const valueToAdd = averageRange[rowNum][colNum];
					if (typeof valueToAdd !== "number") return;
					if (criteria.op === "wc") {
						if (criteria.match === criteria.value.test(value)) {
							sum += valueToAdd;
							cnt++;
						}
					} else if (Infix.compareOp(value, criteria.op, criteria.value, Array.isArray(value), isCriteriaArray)) {
						sum += valueToAdd;
						cnt++;
					}
				});
			});
			if (cnt === 0) throw FormulaError.DIV0;
			return sum / cnt;
		},
		AVERAGEIFS: () => {},
		COUNT: (...ranges) => {
			let cnt = 0;
			H.flattenParams(ranges, null, true, (item, info) => {
				if (info.isLiteral && !isNaN(item)) cnt++;
				else if (typeof item === "number") cnt++;
			});
			return cnt;
		},
		COUNTIF: (range, criteria) => {
			range = H.accept(range, Types.ARRAY, void 0, false, true);
			const isCriteriaArray = criteria.isArray;
			criteria = H.accept(criteria);
			let cnt = 0;
			criteria = Criteria.parse(criteria);
			range.forEach((row) => {
				row.forEach((value) => {
					if (criteria.op === "wc") {
						if (criteria.match === criteria.value.test(value)) cnt++;
					} else if (Infix.compareOp(value, criteria.op, criteria.value, Array.isArray(value), isCriteriaArray)) cnt++;
				});
			});
			return cnt;
		},
		LARGE: () => {},
		MAX: () => {},
		MAXA: () => {},
		MAXIFS: () => {},
		MEDIAN: () => {},
		MIN: () => {},
		MINA: () => {},
		MINIFS: () => {},
		PERMUT: () => {},
		PERMUTATIONA: () => {},
		SMALL: () => {}
	}, DistributionFunctions);
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/date.js
var require_date = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	var MS_PER_DAY = 864e5;
	var d1900 = new Date(Date.UTC(1900, 0, 1));
	var WEEK_STARTS = [
		void 0,
		0,
		1,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		1,
		2,
		3,
		4,
		5,
		6,
		0
	];
	var WEEK_TYPES = [
		void 0,
		[
			1,
			2,
			3,
			4,
			5,
			6,
			7
		],
		[
			7,
			1,
			2,
			3,
			4,
			5,
			6
		],
		[
			6,
			0,
			1,
			2,
			3,
			4,
			5
		],
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		void 0,
		[
			7,
			1,
			2,
			3,
			4,
			5,
			6
		],
		[
			6,
			7,
			1,
			2,
			3,
			4,
			5
		],
		[
			5,
			6,
			7,
			1,
			2,
			3,
			4
		],
		[
			4,
			5,
			6,
			7,
			1,
			2,
			3
		],
		[
			3,
			4,
			5,
			6,
			7,
			1,
			2
		],
		[
			2,
			3,
			4,
			5,
			6,
			7,
			1
		],
		[
			1,
			2,
			3,
			4,
			5,
			6,
			7
		]
	];
	var WEEKEND_TYPES = [
		void 0,
		[6, 0],
		[0, 1],
		[1, 2],
		[2, 3],
		[3, 4],
		[4, 5],
		[5, 6],
		void 0,
		void 0,
		void 0,
		[0],
		[1],
		[2],
		[3],
		[4],
		[5],
		[6]
	];
	var timeRegex = /^\s*(\d\d?)\s*(:\s*\d\d?)?\s*(:\s*\d\d?)?\s*(pm|am)?\s*$/i;
	var dateRegex1 = /^\s*((\d\d?)\s*([-\/])\s*(\d\d?))([\d:.apm\s]*)$/i;
	var dateRegex2 = /^\s*((\d\d?)\s*([-/])\s*(jan\w*|feb\w*|mar\w*|apr\w*|may\w*|jun\w*|jul\w*|aug\w*|sep\w*|oct\w*|nov\w*|dec\w*))([\d:.apm\s]*)$/i;
	var dateRegex3 = /^\s*((jan\w*|feb\w*|mar\w*|apr\w*|may\w*|jun\w*|jul\w*|aug\w*|sep\w*|oct\w*|nov\w*|dec\w*)\s*([-/])\s*(\d\d?))([\d:.apm\s]*)$/i;
	function parseSimplifiedDate(text) {
		const fmt1 = text.match(dateRegex1);
		const fmt2 = text.match(dateRegex2);
		const fmt3 = text.match(dateRegex3);
		if (fmt1) text = fmt1[1] + fmt1[3] + (/* @__PURE__ */ new Date()).getFullYear() + fmt1[5];
		else if (fmt2) text = fmt2[1] + fmt2[3] + (/* @__PURE__ */ new Date()).getFullYear() + fmt2[5];
		else if (fmt3) text = fmt3[1] + fmt3[3] + (/* @__PURE__ */ new Date()).getFullYear() + fmt3[5];
		return new Date(Date.parse(`${text} UTC`));
	}
	/**
	* Parse time string to date in UTC.
	* @param {string} text
	*/
	function parseTime(text) {
		const res = text.match(timeRegex);
		if (!res) return;
		const minutes = res[2] ? res[2] : ":00";
		const seconds = res[3] ? res[3] : ":00";
		const ampm = res[4] ? " " + res[4] : "";
		const date = new Date(Date.parse(`1/1/1900 ${res[1] + minutes + seconds + ampm} UTC`));
		let now = /* @__PURE__ */ new Date();
		now = new Date(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate(), now.getHours(), now.getMinutes(), now.getSeconds(), now.getMilliseconds()));
		return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), date.getUTCHours(), date.getUTCMinutes(), date.getUTCSeconds(), date.getUTCMilliseconds()));
	}
	/**
	* Parse a UTC date to excel serial number.
	* @param {Date|number} date - A UTC date.
	* @returns {number}
	*/
	function toSerial(date) {
		const addOn = date > -22038912e5 ? 2 : 1;
		return Math.floor((date - d1900) / 864e5) + addOn;
	}
	/**
	* Parse an excel serial number to UTC date.
	* @param serial
	* @returns {Date}
	*/
	function toDate(serial) {
		if (serial < 0) throw FormulaError.VALUE;
		if (serial <= 60) return new Date(d1900.getTime() + (serial - 1) * 864e5);
		return new Date(d1900.getTime() + (serial - 2) * 864e5);
	}
	function parseDateWithExtra(serialOrString) {
		if (serialOrString instanceof Date) return { date: serialOrString };
		serialOrString = H.accept(serialOrString);
		let isDateGiven = true, date;
		if (!isNaN(serialOrString)) {
			serialOrString = Number(serialOrString);
			date = toDate(serialOrString);
		} else {
			date = parseTime(serialOrString);
			if (!date) date = parseSimplifiedDate(serialOrString);
			else isDateGiven = false;
		}
		return {
			date,
			isDateGiven
		};
	}
	function parseDate(serialOrString) {
		return parseDateWithExtra(serialOrString).date;
	}
	function compareDateIgnoreTime(date1, date2) {
		return date1.getUTCFullYear() === date2.getUTCFullYear() && date1.getUTCMonth() === date2.getUTCMonth() && date1.getUTCDate() === date2.getUTCDate();
	}
	function isLeapYear(year) {
		if (year === 1900) return true;
		return new Date(year, 1, 29).getMonth() === 1;
	}
	var DateFunctions = {
		DATE: (year, month, day) => {
			year = H.accept(year, Types.NUMBER);
			month = H.accept(month, Types.NUMBER);
			day = H.accept(day, Types.NUMBER);
			if (year < 0 || year >= 1e4) throw FormulaError.NUM;
			if (year < 1900) year += 1900;
			return toSerial(Date.UTC(year, month - 1, day));
		},
		DATEDIF: (startDate, endDate, unit) => {
			startDate = parseDate(startDate);
			endDate = parseDate(endDate);
			unit = H.accept(unit, Types.STRING).toLowerCase();
			if (startDate > endDate) throw FormulaError.NUM;
			const yearDiff = endDate.getUTCFullYear() - startDate.getUTCFullYear();
			const monthDiff = endDate.getUTCMonth() - startDate.getUTCMonth();
			const dayDiff = endDate.getUTCDate() - startDate.getUTCDate();
			let offset;
			switch (unit) {
				case "y":
					offset = monthDiff < 0 || monthDiff === 0 && dayDiff < 0 ? -1 : 0;
					return offset + yearDiff;
				case "m":
					offset = dayDiff < 0 ? -1 : 0;
					return yearDiff * 12 + monthDiff + offset;
				case "d": return Math.floor(endDate - startDate) / MS_PER_DAY;
				case "md":
					startDate.setUTCFullYear(endDate.getUTCFullYear());
					if (dayDiff < 0) startDate.setUTCMonth(endDate.getUTCMonth() - 1);
					else startDate.setUTCMonth(endDate.getUTCMonth());
					return Math.floor(endDate - startDate) / MS_PER_DAY;
				case "ym":
					offset = dayDiff < 0 ? -1 : 0;
					return (offset + yearDiff * 12 + monthDiff) % 12;
				case "yd":
					if (monthDiff < 0 || monthDiff === 0 && dayDiff < 0) startDate.setUTCFullYear(endDate.getUTCFullYear() - 1);
					else startDate.setUTCFullYear(endDate.getUTCFullYear());
					return Math.floor(endDate - startDate) / MS_PER_DAY;
			}
		},
		/**
		* Limitation: Year must be four digit, only support ISO 8016 date format.
		* Does not support date without year, i.e. "5-JUL".
		* @param {string} dateText
		*/
		DATEVALUE: (dateText) => {
			dateText = H.accept(dateText, Types.STRING);
			const { date, isDateGiven } = parseDateWithExtra(dateText);
			if (!isDateGiven) return 0;
			const serial = toSerial(date);
			if (serial < 0 || serial > 2958465) throw FormulaError.VALUE;
			return serial;
		},
		DAY: (serialOrString) => {
			return parseDate(serialOrString).getUTCDate();
		},
		DAYS: (endDate, startDate) => {
			endDate = parseDate(endDate);
			startDate = parseDate(startDate);
			let offset = 0;
			if (startDate < -22038912e5 && -22038912e5 < endDate) offset = 1;
			return Math.floor(endDate - startDate) / MS_PER_DAY + offset;
		},
		DAYS360: (startDate, endDate, method) => {
			startDate = parseDate(startDate);
			endDate = parseDate(endDate);
			method = H.accept(method, Types.BOOLEAN, false);
			if (startDate.getUTCDate() === 31) startDate.setUTCDate(30);
			if (!method && startDate.getUTCDate() < 30 && endDate.getUTCDate() > 30) endDate.setUTCMonth(endDate.getUTCMonth() + 1, 1);
			else if (endDate.getUTCDate() === 31) endDate.setUTCDate(30);
			const yearDiff = endDate.getUTCFullYear() - startDate.getUTCFullYear();
			const monthDiff = endDate.getUTCMonth() - startDate.getUTCMonth();
			const dayDiff = endDate.getUTCDate() - startDate.getUTCDate();
			return monthDiff * 30 + dayDiff + yearDiff * 12 * 30;
		},
		EDATE: (startDate, months) => {
			startDate = parseDate(startDate);
			months = H.accept(months, Types.NUMBER);
			startDate.setUTCMonth(startDate.getUTCMonth() + months);
			return toSerial(startDate);
		},
		EOMONTH: (startDate, months) => {
			startDate = parseDate(startDate);
			months = H.accept(months, Types.NUMBER);
			startDate.setUTCMonth(startDate.getUTCMonth() + months + 1, 0);
			return toSerial(startDate);
		},
		HOUR: (serialOrString) => {
			return parseDate(serialOrString).getUTCHours();
		},
		ISOWEEKNUM: (serialOrString) => {
			const date = parseDate(serialOrString);
			const d = new Date(Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()));
			const dayNum = d.getUTCDay();
			d.setUTCDate(d.getUTCDate() + 4 - dayNum);
			const yearStart = new Date(Date.UTC(d.getUTCFullYear(), 0, 1));
			return Math.ceil(((d - yearStart) / 864e5 + 1) / 7);
		},
		MINUTE: (serialOrString) => {
			return parseDate(serialOrString).getUTCMinutes();
		},
		MONTH: (serialOrString) => {
			return parseDate(serialOrString).getUTCMonth() + 1;
		},
		NETWORKDAYS: (startDate, endDate, holidays) => {
			startDate = parseDate(startDate);
			endDate = parseDate(endDate);
			let sign = 1;
			if (startDate > endDate) {
				sign = -1;
				const temp = startDate;
				startDate = endDate;
				endDate = temp;
			}
			const holidaysArr = [];
			if (holidays != null) H.flattenParams([holidays], Types.NUMBER, false, (item) => {
				holidaysArr.push(parseDate(item));
			});
			let numWorkDays = 0;
			while (startDate <= endDate) {
				if (startDate.getUTCDay() !== 0 && startDate.getUTCDay() !== 6) {
					let found = false;
					for (let i = 0; i < holidaysArr.length; i++) if (compareDateIgnoreTime(startDate, holidaysArr[i])) {
						found = true;
						break;
					}
					if (!found) numWorkDays++;
				}
				startDate.setUTCDate(startDate.getUTCDate() + 1);
			}
			return sign * numWorkDays;
		},
		"NETWORKDAYS.INTL": (startDate, endDate, weekend, holidays) => {
			startDate = parseDate(startDate);
			endDate = parseDate(endDate);
			let sign = 1;
			if (startDate > endDate) {
				sign = -1;
				const temp = startDate;
				startDate = endDate;
				endDate = temp;
			}
			weekend = H.accept(weekend, null, 1);
			if (weekend === "1111111") return 0;
			if (typeof weekend === "string" && Number(weekend).toString() !== weekend) {
				if (weekend.length !== 7) throw FormulaError.VALUE;
				weekend = weekend.charAt(6) + weekend.slice(0, 6);
				const weekendArr = [];
				for (let i = 0; i < weekend.length; i++) if (weekend.charAt(i) === "1") weekendArr.push(i);
				weekend = weekendArr;
			} else {
				if (typeof weekend !== "number") throw FormulaError.VALUE;
				weekend = WEEKEND_TYPES[weekend];
			}
			const holidaysArr = [];
			if (holidays != null) H.flattenParams([holidays], Types.NUMBER, false, (item) => {
				holidaysArr.push(parseDate(item));
			});
			let numWorkDays = 0;
			while (startDate <= endDate) {
				let skip = false;
				for (let i = 0; i < weekend.length; i++) if (weekend[i] === startDate.getUTCDay()) {
					skip = true;
					break;
				}
				if (!skip) {
					let found = false;
					for (let i = 0; i < holidaysArr.length; i++) if (compareDateIgnoreTime(startDate, holidaysArr[i])) {
						found = true;
						break;
					}
					if (!found) numWorkDays++;
				}
				startDate.setUTCDate(startDate.getUTCDate() + 1);
			}
			return sign * numWorkDays;
		},
		NOW: () => {
			const now = /* @__PURE__ */ new Date();
			return toSerial(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate(), now.getHours(), now.getMinutes(), now.getSeconds(), now.getMilliseconds())) + (3600 * now.getHours() + 60 * now.getMinutes() + now.getSeconds()) / 86400;
		},
		SECOND: (serialOrString) => {
			return parseDate(serialOrString).getUTCSeconds();
		},
		TIME: (hour, minute, second) => {
			hour = H.accept(hour, Types.NUMBER);
			minute = H.accept(minute, Types.NUMBER);
			second = H.accept(second, Types.NUMBER);
			if (hour < 0 || hour > 32767 || minute < 0 || minute > 32767 || second < 0 || second > 32767) throw FormulaError.NUM;
			return (3600 * hour + 60 * minute + second) / 86400;
		},
		TIMEVALUE: (timeText) => {
			timeText = parseDate(timeText);
			return (3600 * timeText.getUTCHours() + 60 * timeText.getUTCMinutes() + timeText.getUTCSeconds()) / 86400;
		},
		TODAY: () => {
			const now = /* @__PURE__ */ new Date();
			return toSerial(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate()));
		},
		WEEKDAY: (serialOrString, returnType) => {
			const date = parseDate(serialOrString);
			returnType = H.accept(returnType, Types.NUMBER, 1);
			const day = date.getUTCDay();
			const weekTypes = WEEK_TYPES[returnType];
			if (!weekTypes) throw FormulaError.NUM;
			return weekTypes[day];
		},
		WEEKNUM: (serialOrString, returnType) => {
			const date = parseDate(serialOrString);
			returnType = H.accept(returnType, Types.NUMBER, 1);
			if (returnType === 21) return DateFunctions.ISOWEEKNUM(serialOrString);
			const weekStart = WEEK_STARTS[returnType];
			const yearStart = new Date(Date.UTC(date.getUTCFullYear(), 0, 1));
			const offset = yearStart.getUTCDay() < weekStart ? 1 : 0;
			return Math.ceil(((date - yearStart) / 864e5 + 1) / 7) + offset;
		},
		WORKDAY: (startDate, days, holidays) => {
			return DateFunctions["WORKDAY.INTL"](startDate, days, 1, holidays);
		},
		"WORKDAY.INTL": (startDate, days, weekend, holidays) => {
			startDate = parseDate(startDate);
			days = H.accept(days, Types.NUMBER);
			weekend = H.accept(weekend, null, 1);
			if (weekend === "1111111") throw FormulaError.VALUE;
			if (typeof weekend === "string" && Number(weekend).toString() !== weekend) {
				if (weekend.length !== 7) throw FormulaError.VALUE;
				weekend = weekend.charAt(6) + weekend.slice(0, 6);
				const weekendArr = [];
				for (let i = 0; i < weekend.length; i++) if (weekend.charAt(i) === "1") weekendArr.push(i);
				weekend = weekendArr;
			} else {
				if (typeof weekend !== "number") throw FormulaError.VALUE;
				weekend = WEEKEND_TYPES[weekend];
				if (weekend == null) throw FormulaError.NUM;
			}
			const holidaysArr = [];
			if (holidays != null) H.flattenParams([holidays], Types.NUMBER, false, (item) => {
				holidaysArr.push(parseDate(item));
			});
			startDate.setUTCDate(startDate.getUTCDate() + 1);
			let cnt = 0;
			while (cnt < days) {
				let skip = false;
				for (let i = 0; i < weekend.length; i++) if (weekend[i] === startDate.getUTCDay()) {
					skip = true;
					break;
				}
				if (!skip) {
					let found = false;
					for (let i = 0; i < holidaysArr.length; i++) if (compareDateIgnoreTime(startDate, holidaysArr[i])) {
						found = true;
						break;
					}
					if (!found) cnt++;
				}
				startDate.setUTCDate(startDate.getUTCDate() + 1);
			}
			return toSerial(startDate) - 1;
		},
		YEAR: (serialOrString) => {
			return parseDate(serialOrString).getUTCFullYear();
		},
		YEARFRAC: (startDate, endDate, basis) => {
			startDate = parseDate(startDate);
			endDate = parseDate(endDate);
			if (startDate > endDate) {
				const temp = startDate;
				startDate = endDate;
				endDate = temp;
			}
			basis = H.accept(basis, Types.NUMBER, 0);
			basis = Math.trunc(basis);
			if (basis < 0 || basis > 4) throw FormulaError.VALUE;
			let sd = startDate.getUTCDate();
			const sm = startDate.getUTCMonth() + 1;
			const sy = startDate.getUTCFullYear();
			let ed = endDate.getUTCDate();
			const em = endDate.getUTCMonth() + 1;
			const ey = endDate.getUTCFullYear();
			switch (basis) {
				case 0:
					if (sd === 31 && ed === 31) {
						sd = 30;
						ed = 30;
					} else if (sd === 31) sd = 30;
					else if (sd === 30 && ed === 31) ed = 30;
					return Math.abs(ed + em * 30 + ey * 360 - (sd + sm * 30 + sy * 360)) / 360;
				case 1: if (ey - sy < 2) {
					const yLength = isLeapYear(sy) && sy !== 1900 ? 366 : 365;
					return DateFunctions.DAYS(endDate, startDate) / yLength;
				} else {
					const years = ey - sy + 1;
					const average = (new Date(ey + 1, 0, 1) - new Date(sy, 0, 1)) / 1e3 / 60 / 60 / 24 / years;
					return DateFunctions.DAYS(endDate, startDate) / average;
				}
				case 2: return Math.abs(DateFunctions.DAYS(endDate, startDate) / 360);
				case 3: return Math.abs(DateFunctions.DAYS(endDate, startDate) / 365);
				case 4: return Math.abs(ed + em * 30 + ey * 360 - (sd + sm * 30 + sy * 360)) / 360;
			}
		}
	};
	module.exports = DateFunctions;
}));
//#endregion
//#region node_modules/fast-formula-parser/formulas/functions/web.js
var require_web = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types } = require_helpers();
	var H = FormulaHelpers;
	module.exports = {
		ENCODEURL: (text) => {
			return encodeURIComponent(H.accept(text, Types.STRING));
		},
		FILTERXML: () => {},
		WEBSERVICE: (context, url) => {
			throw FormulaError.ERROR("WEBSERVICE is not supported in sync mode.");
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/version.js
var VERSION$1;
var init_version = __esmMin((() => {
	VERSION$1 = "7.1.2";
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/utils/utils.js
function isEmpty(arr) {
	return arr && arr.length === 0;
}
function keys(obj) {
	if (obj === void 0 || obj === null) return [];
	return Object.keys(obj);
}
function values(obj) {
	var vals = [];
	var keys = Object.keys(obj);
	for (var i = 0; i < keys.length; i++) vals.push(obj[keys[i]]);
	return vals;
}
function mapValues(obj, callback) {
	var result = [];
	var objKeys = keys(obj);
	for (var idx = 0; idx < objKeys.length; idx++) {
		var currKey = objKeys[idx];
		result.push(callback.call(null, obj[currKey], currKey));
	}
	return result;
}
function map(arr, callback) {
	var result = [];
	for (var idx = 0; idx < arr.length; idx++) result.push(callback.call(null, arr[idx], idx));
	return result;
}
function flatten(arr) {
	var result = [];
	for (var idx = 0; idx < arr.length; idx++) {
		var currItem = arr[idx];
		if (Array.isArray(currItem)) result = result.concat(flatten(currItem));
		else result.push(currItem);
	}
	return result;
}
function first$1(arr) {
	return isEmpty(arr) ? void 0 : arr[0];
}
function last(arr) {
	var len = arr && arr.length;
	return len ? arr[len - 1] : void 0;
}
function forEach(collection, iteratorCallback) {
	/* istanbul ignore else */
	if (Array.isArray(collection)) for (var i = 0; i < collection.length; i++) iteratorCallback.call(null, collection[i], i);
	else if (isObject(collection)) {
		var colKeys = keys(collection);
		for (var i = 0; i < colKeys.length; i++) {
			var key = colKeys[i];
			var value = collection[key];
			iteratorCallback.call(null, value, key);
		}
	} else throw Error("non exhaustive match");
}
function isString(item) {
	return typeof item === "string";
}
function isUndefined(item) {
	return item === void 0;
}
function isFunction(item) {
	return item instanceof Function;
}
function drop(arr, howMuch) {
	if (howMuch === void 0) howMuch = 1;
	return arr.slice(howMuch, arr.length);
}
function dropRight(arr, howMuch) {
	if (howMuch === void 0) howMuch = 1;
	return arr.slice(0, arr.length - howMuch);
}
function filter(arr, predicate) {
	var result = [];
	if (Array.isArray(arr)) for (var i = 0; i < arr.length; i++) {
		var item = arr[i];
		if (predicate.call(null, item)) result.push(item);
	}
	return result;
}
function reject(arr, predicate) {
	return filter(arr, function(item) {
		return !predicate(item);
	});
}
function pick(obj, predicate) {
	var keys = Object.keys(obj);
	var result = {};
	for (var i = 0; i < keys.length; i++) {
		var currKey = keys[i];
		var currItem = obj[currKey];
		if (predicate(currItem)) result[currKey] = currItem;
	}
	return result;
}
function has(obj, prop) {
	if (isObject(obj)) return obj.hasOwnProperty(prop);
	return false;
}
function contains(arr, item) {
	return find(arr, function(currItem) {
		return currItem === item;
	}) !== void 0 ? true : false;
}
/**
* shallow clone
*/
function cloneArr(arr) {
	var newArr = [];
	for (var i = 0; i < arr.length; i++) newArr.push(arr[i]);
	return newArr;
}
/**
* shallow clone
*/
function cloneObj(obj) {
	var clonedObj = {};
	for (var key in obj)
 /* istanbul ignore else */
	if (Object.prototype.hasOwnProperty.call(obj, key)) clonedObj[key] = obj[key];
	return clonedObj;
}
function find(arr, predicate) {
	for (var i = 0; i < arr.length; i++) {
		var item = arr[i];
		if (predicate.call(null, item)) return item;
	}
}
function findAll(arr, predicate) {
	var found = [];
	for (var i = 0; i < arr.length; i++) {
		var item = arr[i];
		if (predicate.call(null, item)) found.push(item);
	}
	return found;
}
function reduce(arrOrObj, iterator, initial) {
	var isArr = Array.isArray(arrOrObj);
	var vals = isArr ? arrOrObj : values(arrOrObj);
	var objKeys = isArr ? [] : keys(arrOrObj);
	var accumulator = initial;
	for (var i = 0; i < vals.length; i++) accumulator = iterator.call(null, accumulator, vals[i], isArr ? i : objKeys[i]);
	return accumulator;
}
function compact(arr) {
	return reject(arr, function(item) {
		return item === null || item === void 0;
	});
}
function uniq(arr, identity) {
	if (identity === void 0) identity = function(item) {
		return item;
	};
	var identities = [];
	return reduce(arr, function(result, currItem) {
		var currIdentity = identity(currItem);
		if (contains(identities, currIdentity)) return result;
		else {
			identities.push(currIdentity);
			return result.concat(currItem);
		}
	}, []);
}
function isArray(obj) {
	return Array.isArray(obj);
}
function isRegExp(obj) {
	return obj instanceof RegExp;
}
function isObject(obj) {
	return obj instanceof Object;
}
function every(arr, predicate) {
	for (var i = 0; i < arr.length; i++) if (!predicate(arr[i], i)) return false;
	return true;
}
function difference(arr, values) {
	return reject(arr, function(item) {
		return contains(values, item);
	});
}
function some(arr, predicate) {
	for (var i = 0; i < arr.length; i++) if (predicate(arr[i])) return true;
	return false;
}
function indexOf(arr, value) {
	for (var i = 0; i < arr.length; i++) if (arr[i] === value) return i;
	return -1;
}
/**
* mutates! (and returns) target
*/
function assign(target) {
	var sources = [];
	for (var _i = 1; _i < arguments.length; _i++) sources[_i - 1] = arguments[_i];
	for (var i = 0; i < sources.length; i++) {
		var curSource = sources[i];
		var currSourceKeys = keys(curSource);
		for (var j = 0; j < currSourceKeys.length; j++) {
			var currKey = currSourceKeys[j];
			target[currKey] = curSource[currKey];
		}
	}
	return target;
}
/**
* mutates! (and returns) target
*/
function assignNoOverwrite(target) {
	var sources = [];
	for (var _i = 1; _i < arguments.length; _i++) sources[_i - 1] = arguments[_i];
	for (var i = 0; i < sources.length; i++) {
		var curSource = sources[i];
		var currSourceKeys = keys(curSource);
		for (var j = 0; j < currSourceKeys.length; j++) {
			var currKey = currSourceKeys[j];
			if (!has(target, currKey)) target[currKey] = curSource[currKey];
		}
	}
	return target;
}
function defaults() {
	var sources = [];
	for (var _i = 0; _i < arguments.length; _i++) sources[_i] = arguments[_i];
	return assignNoOverwrite.apply(null, [{}].concat(sources));
}
function groupBy(arr, groupKeyFunc) {
	var result = {};
	forEach(arr, function(item) {
		var currGroupKey = groupKeyFunc(item);
		var currGroupArr = result[currGroupKey];
		if (currGroupArr) currGroupArr.push(item);
		else result[currGroupKey] = [item];
	});
	return result;
}
/**
* Merge obj2 into obj1.
* Will overwrite existing properties with the same name
*/
function merge(obj1, obj2) {
	var result = cloneObj(obj1);
	var keys2 = keys(obj2);
	for (var i = 0; i < keys2.length; i++) {
		var key = keys2[i];
		result[key] = obj2[key];
	}
	return result;
}
function NOOP() {}
function IDENTITY(item) {
	return item;
}
/**
* Will return a new packed array with same values.
*/
function packArray(holeyArr) {
	var result = [];
	for (var i = 0; i < holeyArr.length; i++) {
		var orgValue = holeyArr[i];
		result.push(orgValue !== void 0 ? orgValue : void 0);
	}
	return result;
}
function PRINT_ERROR(msg) {
	/* istanbul ignore else - can't override global.console in node.js */
	if (console && console.error) console.error("Error: " + msg);
}
function PRINT_WARNING(msg) {
	/* istanbul ignore else - can't override global.console in node.js*/
	if (console && console.warn) console.warn("Warning: " + msg);
}
function isES2015MapSupported() {
	return typeof Map === "function";
}
function applyMixins(derivedCtor, baseCtors) {
	baseCtors.forEach(function(baseCtor) {
		var baseProto = baseCtor.prototype;
		Object.getOwnPropertyNames(baseProto).forEach(function(propName) {
			if (propName === "constructor") return;
			var basePropDescriptor = Object.getOwnPropertyDescriptor(baseProto, propName);
			if (basePropDescriptor && (basePropDescriptor.get || basePropDescriptor.set)) Object.defineProperty(derivedCtor.prototype, propName, basePropDescriptor);
			else derivedCtor.prototype[propName] = baseCtor.prototype[propName];
		});
	});
}
function toFastProperties(toBecomeFast) {
	function FakeConstructor() {}
	FakeConstructor.prototype = toBecomeFast;
	var fakeInstance = new FakeConstructor();
	function fakeAccess() {
		return typeof fakeInstance.bar;
	}
	fakeAccess();
	fakeAccess();
	return toBecomeFast;
}
function peek(arr) {
	return arr[arr.length - 1];
}
/* istanbul ignore next - for performance tracing*/
function timer(func) {
	var start = (/* @__PURE__ */ new Date()).getTime();
	var val = func();
	return {
		time: (/* @__PURE__ */ new Date()).getTime() - start,
		value: val
	};
}
var init_utils = __esmMin((() => {}));
//#endregion
//#region node_modules/regexp-to-ast/lib/regexp-to-ast.js
var require_regexp_to_ast = /* @__PURE__ */ __commonJSMin(((exports, module, this$1) => {
	(function(root, factory) {
		// istanbul ignore next
		if (typeof define === "function" && define.amd)
 // istanbul ignore next
		define([], factory);
		else if (typeof module === "object" && module.exports) module.exports = factory();
		else
 // istanbul ignore next
		root.regexpToAst = factory();
	})(typeof self !== "undefined" ? self : this$1, function() {
		function RegExpParser() {}
		RegExpParser.prototype.saveState = function() {
			return {
				idx: this.idx,
				input: this.input,
				groupIdx: this.groupIdx
			};
		};
		RegExpParser.prototype.restoreState = function(newState) {
			this.idx = newState.idx;
			this.input = newState.input;
			this.groupIdx = newState.groupIdx;
		};
		RegExpParser.prototype.pattern = function(input) {
			this.idx = 0;
			this.input = input;
			this.groupIdx = 0;
			this.consumeChar("/");
			var value = this.disjunction();
			this.consumeChar("/");
			var flags = {
				type: "Flags",
				loc: {
					begin: this.idx,
					end: input.length
				},
				global: false,
				ignoreCase: false,
				multiLine: false,
				unicode: false,
				sticky: false
			};
			while (this.isRegExpFlag()) switch (this.popChar()) {
				case "g":
					addFlag(flags, "global");
					break;
				case "i":
					addFlag(flags, "ignoreCase");
					break;
				case "m":
					addFlag(flags, "multiLine");
					break;
				case "u":
					addFlag(flags, "unicode");
					break;
				case "y": addFlag(flags, "sticky");
			}
			if (this.idx !== this.input.length) throw Error("Redundant input: " + this.input.substring(this.idx));
			return {
				type: "Pattern",
				flags,
				value,
				loc: this.loc(0)
			};
		};
		RegExpParser.prototype.disjunction = function() {
			var alts = [];
			var begin = this.idx;
			alts.push(this.alternative());
			while (this.peekChar() === "|") {
				this.consumeChar("|");
				alts.push(this.alternative());
			}
			return {
				type: "Disjunction",
				value: alts,
				loc: this.loc(begin)
			};
		};
		RegExpParser.prototype.alternative = function() {
			var terms = [];
			var begin = this.idx;
			while (this.isTerm()) terms.push(this.term());
			return {
				type: "Alternative",
				value: terms,
				loc: this.loc(begin)
			};
		};
		RegExpParser.prototype.term = function() {
			if (this.isAssertion()) return this.assertion();
			else return this.atom();
		};
		RegExpParser.prototype.assertion = function() {
			var begin = this.idx;
			switch (this.popChar()) {
				case "^": return {
					type: "StartAnchor",
					loc: this.loc(begin)
				};
				case "$": return {
					type: "EndAnchor",
					loc: this.loc(begin)
				};
				case "\\":
					switch (this.popChar()) {
						case "b": return {
							type: "WordBoundary",
							loc: this.loc(begin)
						};
						case "B": return {
							type: "NonWordBoundary",
							loc: this.loc(begin)
						};
					}
					// istanbul ignore next
					throw Error("Invalid Assertion Escape");
				case "(":
					this.consumeChar("?");
					var type;
					switch (this.popChar()) {
						case "=":
							type = "Lookahead";
							break;
						case "!": type = "NegativeLookahead";
					}
					ASSERT_EXISTS(type);
					var disjunction = this.disjunction();
					this.consumeChar(")");
					return {
						type,
						value: disjunction,
						loc: this.loc(begin)
					};
			}
			// istanbul ignore next
			ASSERT_NEVER_REACH_HERE();
		};
		RegExpParser.prototype.quantifier = function(isBacktracking) {
			var range;
			var begin = this.idx;
			switch (this.popChar()) {
				case "*":
					range = {
						atLeast: 0,
						atMost: Infinity
					};
					break;
				case "+":
					range = {
						atLeast: 1,
						atMost: Infinity
					};
					break;
				case "?":
					range = {
						atLeast: 0,
						atMost: 1
					};
					break;
				case "{":
					var atLeast = this.integerIncludingZero();
					switch (this.popChar()) {
						case "}":
							range = {
								atLeast,
								atMost: atLeast
							};
							break;
						case ",":
							var atMost;
							if (this.isDigit()) {
								atMost = this.integerIncludingZero();
								range = {
									atLeast,
									atMost
								};
							} else range = {
								atLeast,
								atMost: Infinity
							};
							this.consumeChar("}");
					}
					if (isBacktracking === true && range === void 0) return;
					ASSERT_EXISTS(range);
			}
			if (isBacktracking === true && range === void 0) return;
			ASSERT_EXISTS(range);
			if (this.peekChar(0) === "?") {
				this.consumeChar("?");
				range.greedy = false;
			} else range.greedy = true;
			range.type = "Quantifier";
			range.loc = this.loc(begin);
			return range;
		};
		RegExpParser.prototype.atom = function() {
			var atom;
			var begin = this.idx;
			switch (this.peekChar()) {
				case ".":
					atom = this.dotAll();
					break;
				case "\\":
					atom = this.atomEscape();
					break;
				case "[":
					atom = this.characterClass();
					break;
				case "(": atom = this.group();
			}
			if (atom === void 0 && this.isPatternCharacter()) atom = this.patternCharacter();
			ASSERT_EXISTS(atom);
			atom.loc = this.loc(begin);
			if (this.isQuantifier()) atom.quantifier = this.quantifier();
			return atom;
		};
		RegExpParser.prototype.dotAll = function() {
			this.consumeChar(".");
			return {
				type: "Set",
				complement: true,
				value: [
					cc("\n"),
					cc("\r"),
					cc("\u2028"),
					cc("\u2029")
				]
			};
		};
		RegExpParser.prototype.atomEscape = function() {
			this.consumeChar("\\");
			switch (this.peekChar()) {
				case "1":
				case "2":
				case "3":
				case "4":
				case "5":
				case "6":
				case "7":
				case "8":
				case "9": return this.decimalEscapeAtom();
				case "d":
				case "D":
				case "s":
				case "S":
				case "w":
				case "W": return this.characterClassEscape();
				case "f":
				case "n":
				case "r":
				case "t":
				case "v": return this.controlEscapeAtom();
				case "c": return this.controlLetterEscapeAtom();
				case "0": return this.nulCharacterAtom();
				case "x": return this.hexEscapeSequenceAtom();
				case "u": return this.regExpUnicodeEscapeSequenceAtom();
				default: return this.identityEscapeAtom();
			}
		};
		RegExpParser.prototype.decimalEscapeAtom = function() {
			return {
				type: "GroupBackReference",
				value: this.positiveInteger()
			};
		};
		RegExpParser.prototype.characterClassEscape = function() {
			var set;
			var complement = false;
			switch (this.popChar()) {
				case "d":
					set = digitsCharCodes;
					break;
				case "D":
					set = digitsCharCodes;
					complement = true;
					break;
				case "s":
					set = whitespaceCodes;
					break;
				case "S":
					set = whitespaceCodes;
					complement = true;
					break;
				case "w":
					set = wordCharCodes;
					break;
				case "W":
					set = wordCharCodes;
					complement = true;
			}
			ASSERT_EXISTS(set);
			return {
				type: "Set",
				value: set,
				complement
			};
		};
		RegExpParser.prototype.controlEscapeAtom = function() {
			var escapeCode;
			switch (this.popChar()) {
				case "f":
					escapeCode = cc("\f");
					break;
				case "n":
					escapeCode = cc("\n");
					break;
				case "r":
					escapeCode = cc("\r");
					break;
				case "t":
					escapeCode = cc("	");
					break;
				case "v": escapeCode = cc("\v");
			}
			ASSERT_EXISTS(escapeCode);
			return {
				type: "Character",
				value: escapeCode
			};
		};
		RegExpParser.prototype.controlLetterEscapeAtom = function() {
			this.consumeChar("c");
			var letter = this.popChar();
			if (/[a-zA-Z]/.test(letter) === false) throw Error("Invalid ");
			return {
				type: "Character",
				value: letter.toUpperCase().charCodeAt(0) - 64
			};
		};
		RegExpParser.prototype.nulCharacterAtom = function() {
			this.consumeChar("0");
			return {
				type: "Character",
				value: cc("\0")
			};
		};
		RegExpParser.prototype.hexEscapeSequenceAtom = function() {
			this.consumeChar("x");
			return this.parseHexDigits(2);
		};
		RegExpParser.prototype.regExpUnicodeEscapeSequenceAtom = function() {
			this.consumeChar("u");
			return this.parseHexDigits(4);
		};
		RegExpParser.prototype.identityEscapeAtom = function() {
			return {
				type: "Character",
				value: cc(this.popChar())
			};
		};
		RegExpParser.prototype.classPatternCharacterAtom = function() {
			switch (this.peekChar()) {
				// istanbul ignore next
				case "\n":
				// istanbul ignore next
				case "\r":
				// istanbul ignore next
				case "\u2028":
				// istanbul ignore next
				case "\u2029":
				// istanbul ignore next
				case "\\":
				// istanbul ignore next
				case "]": throw Error("TBD");
				default: return {
					type: "Character",
					value: cc(this.popChar())
				};
			}
		};
		RegExpParser.prototype.characterClass = function() {
			var set = [];
			var complement = false;
			this.consumeChar("[");
			if (this.peekChar(0) === "^") {
				this.consumeChar("^");
				complement = true;
			}
			while (this.isClassAtom()) {
				var from = this.classAtom();
				if (from.type === "Character" && this.isRangeDash()) {
					this.consumeChar("-");
					var to = this.classAtom();
					if (to.type === "Character") {
						if (to.value < from.value) throw Error("Range out of order in character class");
						set.push({
							from: from.value,
							to: to.value
						});
					} else {
						insertToSet(from.value, set);
						set.push(cc("-"));
						insertToSet(to.value, set);
					}
				} else insertToSet(from.value, set);
			}
			this.consumeChar("]");
			return {
				type: "Set",
				complement,
				value: set
			};
		};
		RegExpParser.prototype.classAtom = function() {
			switch (this.peekChar()) {
				// istanbul ignore next
				case "]":
				// istanbul ignore next
				case "\n":
				// istanbul ignore next
				case "\r":
				// istanbul ignore next
				case "\u2028":
				// istanbul ignore next
				case "\u2029": throw Error("TBD");
				case "\\": return this.classEscape();
				default: return this.classPatternCharacterAtom();
			}
		};
		RegExpParser.prototype.classEscape = function() {
			this.consumeChar("\\");
			switch (this.peekChar()) {
				case "b":
					this.consumeChar("b");
					return {
						type: "Character",
						value: cc("\b")
					};
				case "d":
				case "D":
				case "s":
				case "S":
				case "w":
				case "W": return this.characterClassEscape();
				case "f":
				case "n":
				case "r":
				case "t":
				case "v": return this.controlEscapeAtom();
				case "c": return this.controlLetterEscapeAtom();
				case "0": return this.nulCharacterAtom();
				case "x": return this.hexEscapeSequenceAtom();
				case "u": return this.regExpUnicodeEscapeSequenceAtom();
				default: return this.identityEscapeAtom();
			}
		};
		RegExpParser.prototype.group = function() {
			var capturing = true;
			this.consumeChar("(");
			switch (this.peekChar(0)) {
				case "?":
					this.consumeChar("?");
					this.consumeChar(":");
					capturing = false;
					break;
				default: this.groupIdx++;
			}
			var value = this.disjunction();
			this.consumeChar(")");
			var groupAst = {
				type: "Group",
				capturing,
				value
			};
			if (capturing) groupAst.idx = this.groupIdx;
			return groupAst;
		};
		RegExpParser.prototype.positiveInteger = function() {
			var number = this.popChar();
			// istanbul ignore next - can't ever get here due to previous lookahead checks
			if (decimalPatternNoZero.test(number) === false) throw Error("Expecting a positive integer");
			while (decimalPattern.test(this.peekChar(0))) number += this.popChar();
			return parseInt(number, 10);
		};
		RegExpParser.prototype.integerIncludingZero = function() {
			var number = this.popChar();
			if (decimalPattern.test(number) === false) throw Error("Expecting an integer");
			while (decimalPattern.test(this.peekChar(0))) number += this.popChar();
			return parseInt(number, 10);
		};
		RegExpParser.prototype.patternCharacter = function() {
			var nextChar = this.popChar();
			switch (nextChar) {
				// istanbul ignore next
				case "\n":
				// istanbul ignore next
				case "\r":
				// istanbul ignore next
				case "\u2028":
				// istanbul ignore next
				case "\u2029":
				// istanbul ignore next
				case "^":
				// istanbul ignore next
				case "$":
				// istanbul ignore next
				case "\\":
				// istanbul ignore next
				case ".":
				// istanbul ignore next
				case "*":
				// istanbul ignore next
				case "+":
				// istanbul ignore next
				case "?":
				// istanbul ignore next
				case "(":
				// istanbul ignore next
				case ")":
				// istanbul ignore next
				case "[":
				// istanbul ignore next
				case "|":
 // istanbul ignore next
				throw Error("TBD");
				default: return {
					type: "Character",
					value: cc(nextChar)
				};
			}
		};
		RegExpParser.prototype.isRegExpFlag = function() {
			switch (this.peekChar(0)) {
				case "g":
				case "i":
				case "m":
				case "u":
				case "y": return true;
				default: return false;
			}
		};
		RegExpParser.prototype.isRangeDash = function() {
			return this.peekChar() === "-" && this.isClassAtom(1);
		};
		RegExpParser.prototype.isDigit = function() {
			return decimalPattern.test(this.peekChar(0));
		};
		RegExpParser.prototype.isClassAtom = function(howMuch) {
			if (howMuch === void 0) howMuch = 0;
			switch (this.peekChar(howMuch)) {
				case "]":
				case "\n":
				case "\r":
				case "\u2028":
				case "\u2029": return false;
				default: return true;
			}
		};
		RegExpParser.prototype.isTerm = function() {
			return this.isAtom() || this.isAssertion();
		};
		RegExpParser.prototype.isAtom = function() {
			if (this.isPatternCharacter()) return true;
			switch (this.peekChar(0)) {
				case ".":
				case "\\":
				case "[":
				case "(": return true;
				default: return false;
			}
		};
		RegExpParser.prototype.isAssertion = function() {
			switch (this.peekChar(0)) {
				case "^":
				case "$": return true;
				case "\\": switch (this.peekChar(1)) {
					case "b":
					case "B": return true;
					default: return false;
				}
				case "(": return this.peekChar(1) === "?" && (this.peekChar(2) === "=" || this.peekChar(2) === "!");
				default: return false;
			}
		};
		RegExpParser.prototype.isQuantifier = function() {
			var prevState = this.saveState();
			try {
				return this.quantifier(true) !== void 0;
			} catch (e) {
				return false;
			} finally {
				this.restoreState(prevState);
			}
		};
		RegExpParser.prototype.isPatternCharacter = function() {
			switch (this.peekChar()) {
				case "^":
				case "$":
				case "\\":
				case ".":
				case "*":
				case "+":
				case "?":
				case "(":
				case ")":
				case "[":
				case "|":
				case "/":
				case "\n":
				case "\r":
				case "\u2028":
				case "\u2029": return false;
				default: return true;
			}
		};
		RegExpParser.prototype.parseHexDigits = function(howMany) {
			var hexString = "";
			for (var i = 0; i < howMany; i++) {
				var hexChar = this.popChar();
				if (hexDigitPattern.test(hexChar) === false) throw Error("Expecting a HexDecimal digits");
				hexString += hexChar;
			}
			return {
				type: "Character",
				value: parseInt(hexString, 16)
			};
		};
		RegExpParser.prototype.peekChar = function(howMuch) {
			if (howMuch === void 0) howMuch = 0;
			return this.input[this.idx + howMuch];
		};
		RegExpParser.prototype.popChar = function() {
			var nextChar = this.peekChar(0);
			this.consumeChar();
			return nextChar;
		};
		RegExpParser.prototype.consumeChar = function(char) {
			if (char !== void 0 && this.input[this.idx] !== char) throw Error("Expected: '" + char + "' but found: '" + this.input[this.idx] + "' at offset: " + this.idx);
			if (this.idx >= this.input.length) throw Error("Unexpected end of input");
			this.idx++;
		};
		RegExpParser.prototype.loc = function(begin) {
			return {
				begin,
				end: this.idx
			};
		};
		var hexDigitPattern = /[0-9a-fA-F]/;
		var decimalPattern = /[0-9]/;
		var decimalPatternNoZero = /[1-9]/;
		function cc(char) {
			return char.charCodeAt(0);
		}
		function insertToSet(item, set) {
			if (item.length !== void 0) item.forEach(function(subItem) {
				set.push(subItem);
			});
			else set.push(item);
		}
		function addFlag(flagObj, flagKey) {
			if (flagObj[flagKey] === true) throw "duplicate flag " + flagKey;
			flagObj[flagKey] = true;
		}
		function ASSERT_EXISTS(obj) {
			// istanbul ignore next
			if (obj === void 0) throw Error("Internal Error - Should never get here!");
		}
		// istanbul ignore next
		function ASSERT_NEVER_REACH_HERE() {
			throw Error("Internal Error - Should never get here!");
		}
		var i;
		var digitsCharCodes = [];
		for (i = cc("0"); i <= cc("9"); i++) digitsCharCodes.push(i);
		var wordCharCodes = [cc("_")].concat(digitsCharCodes);
		for (i = cc("a"); i <= cc("z"); i++) wordCharCodes.push(i);
		for (i = cc("A"); i <= cc("Z"); i++) wordCharCodes.push(i);
		var whitespaceCodes = [
			cc(" "),
			cc("\f"),
			cc("\n"),
			cc("\r"),
			cc("	"),
			cc("\v"),
			cc("	"),
			cc("\xA0"),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc(" "),
			cc("\u2028"),
			cc("\u2029"),
			cc(" "),
			cc(" "),
			cc("　"),
			cc("﻿")
		];
		function BaseRegExpVisitor() {}
		BaseRegExpVisitor.prototype.visitChildren = function(node) {
			for (var key in node) {
				var child = node[key];
				/* istanbul ignore else */
				if (node.hasOwnProperty(key)) {
					if (child.type !== void 0) this.visit(child);
					else if (Array.isArray(child)) child.forEach(function(subChild) {
						this.visit(subChild);
					}, this);
				}
			}
		};
		BaseRegExpVisitor.prototype.visit = function(node) {
			switch (node.type) {
				case "Pattern":
					this.visitPattern(node);
					break;
				case "Flags":
					this.visitFlags(node);
					break;
				case "Disjunction":
					this.visitDisjunction(node);
					break;
				case "Alternative":
					this.visitAlternative(node);
					break;
				case "StartAnchor":
					this.visitStartAnchor(node);
					break;
				case "EndAnchor":
					this.visitEndAnchor(node);
					break;
				case "WordBoundary":
					this.visitWordBoundary(node);
					break;
				case "NonWordBoundary":
					this.visitNonWordBoundary(node);
					break;
				case "Lookahead":
					this.visitLookahead(node);
					break;
				case "NegativeLookahead":
					this.visitNegativeLookahead(node);
					break;
				case "Character":
					this.visitCharacter(node);
					break;
				case "Set":
					this.visitSet(node);
					break;
				case "Group":
					this.visitGroup(node);
					break;
				case "GroupBackReference":
					this.visitGroupBackReference(node);
					break;
				case "Quantifier": this.visitQuantifier(node);
			}
			this.visitChildren(node);
		};
		BaseRegExpVisitor.prototype.visitPattern = function(node) {};
		BaseRegExpVisitor.prototype.visitFlags = function(node) {};
		BaseRegExpVisitor.prototype.visitDisjunction = function(node) {};
		BaseRegExpVisitor.prototype.visitAlternative = function(node) {};
		BaseRegExpVisitor.prototype.visitStartAnchor = function(node) {};
		BaseRegExpVisitor.prototype.visitEndAnchor = function(node) {};
		BaseRegExpVisitor.prototype.visitWordBoundary = function(node) {};
		BaseRegExpVisitor.prototype.visitNonWordBoundary = function(node) {};
		BaseRegExpVisitor.prototype.visitLookahead = function(node) {};
		BaseRegExpVisitor.prototype.visitNegativeLookahead = function(node) {};
		BaseRegExpVisitor.prototype.visitCharacter = function(node) {};
		BaseRegExpVisitor.prototype.visitSet = function(node) {};
		BaseRegExpVisitor.prototype.visitGroup = function(node) {};
		BaseRegExpVisitor.prototype.visitGroupBackReference = function(node) {};
		BaseRegExpVisitor.prototype.visitQuantifier = function(node) {};
		return {
			RegExpParser,
			BaseRegExpVisitor,
			VERSION: "0.5.0"
		};
	});
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/reg_exp_parser.js
function getRegExpAst(regExp) {
	var regExpStr = regExp.toString();
	if (regExpAstCache.hasOwnProperty(regExpStr)) return regExpAstCache[regExpStr];
	else {
		var regExpAst = regExpParser.pattern(regExpStr);
		regExpAstCache[regExpStr] = regExpAst;
		return regExpAst;
	}
}
function clearRegExpParserCache() {
	regExpAstCache = {};
}
var import_regexp_to_ast$2, regExpAstCache, regExpParser;
var init_reg_exp_parser = __esmMin((() => {
	import_regexp_to_ast$2 = require_regexp_to_ast();
	regExpAstCache = {};
	regExpParser = new import_regexp_to_ast$2.RegExpParser();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/reg_exp.js
function getOptimizedStartCodesIndices(regExp, ensureOptimizations) {
	if (ensureOptimizations === void 0) ensureOptimizations = false;
	try {
		var ast = getRegExpAst(regExp);
		return firstCharOptimizedIndices(ast.value, {}, ast.flags.ignoreCase);
	} catch (e) {
		/* istanbul ignore next */
		if (e.message === complementErrorMessage) {
			if (ensureOptimizations) PRINT_WARNING("" + failedOptimizationPrefixMsg + ("	Unable to optimize: < " + regExp.toString() + " >\n") + "	Complement Sets cannot be automatically optimized.\n	This will disable the lexer's first char optimizations.\n	See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#COMPLEMENT for details.");
		} else {
			var msgSuffix = "";
			if (ensureOptimizations) msgSuffix = "\n	This will disable the lexer's first char optimizations.\n	See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#REGEXP_PARSING for details.";
			PRINT_ERROR(failedOptimizationPrefixMsg + "\n" + ("	Failed parsing: < " + regExp.toString() + " >\n") + ("	Using the regexp-to-ast library version: " + import_regexp_to_ast$1.VERSION + "\n") + "	Please open an issue at: https://github.com/bd82/regexp-to-ast/issues" + msgSuffix);
		}
	}
	return [];
}
function firstCharOptimizedIndices(ast, result, ignoreCase) {
	switch (ast.type) {
		case "Disjunction":
			for (var i = 0; i < ast.value.length; i++) firstCharOptimizedIndices(ast.value[i], result, ignoreCase);
			break;
		case "Alternative":
			var terms = ast.value;
			for (var i = 0; i < terms.length; i++) {
				var term = terms[i];
				switch (term.type) {
					case "EndAnchor":
					case "GroupBackReference":
					case "Lookahead":
					case "NegativeLookahead":
					case "StartAnchor":
					case "WordBoundary":
					case "NonWordBoundary": continue;
				}
				var atom = term;
				switch (atom.type) {
					case "Character":
						addOptimizedIdxToResult(atom.value, result, ignoreCase);
						break;
					case "Set":
						if (atom.complement === true) throw Error(complementErrorMessage);
						forEach(atom.value, function(code) {
							if (typeof code === "number") addOptimizedIdxToResult(code, result, ignoreCase);
							else {
								var range = code;
								if (ignoreCase === true) for (var rangeCode = range.from; rangeCode <= range.to; rangeCode++) addOptimizedIdxToResult(rangeCode, result, ignoreCase);
								else {
									for (var rangeCode = range.from; rangeCode <= range.to && rangeCode < 256; rangeCode++) addOptimizedIdxToResult(rangeCode, result, ignoreCase);
									if (range.to >= 256) {
										var minUnOptVal = range.from >= 256 ? range.from : 256;
										var maxUnOptVal = range.to;
										var minOptIdx = charCodeToOptimizedIndex(minUnOptVal);
										var maxOptIdx = charCodeToOptimizedIndex(maxUnOptVal);
										for (var currOptIdx = minOptIdx; currOptIdx <= maxOptIdx; currOptIdx++) result[currOptIdx] = currOptIdx;
									}
								}
							}
						});
						break;
					case "Group":
						firstCharOptimizedIndices(atom.value, result, ignoreCase);
						break;
					/* istanbul ignore next */
					default: throw Error("Non Exhaustive Match");
				}
				var isOptionalQuantifier = atom.quantifier !== void 0 && atom.quantifier.atLeast === 0;
				if (atom.type === "Group" && isWholeOptional(atom) === false || atom.type !== "Group" && isOptionalQuantifier === false) break;
			}
			break;
		/* istanbul ignore next */
		default: throw Error("non exhaustive match!");
	}
	return values(result);
}
function addOptimizedIdxToResult(code, result, ignoreCase) {
	var optimizedCharIdx = charCodeToOptimizedIndex(code);
	result[optimizedCharIdx] = optimizedCharIdx;
	if (ignoreCase === true) handleIgnoreCase(code, result);
}
function handleIgnoreCase(code, result) {
	var char = String.fromCharCode(code);
	var upperChar = char.toUpperCase();
	/* istanbul ignore else */
	if (upperChar !== char) {
		var optimizedCharIdx = charCodeToOptimizedIndex(upperChar.charCodeAt(0));
		result[optimizedCharIdx] = optimizedCharIdx;
	} else {
		var lowerChar = char.toLowerCase();
		if (lowerChar !== char) {
			var optimizedCharIdx = charCodeToOptimizedIndex(lowerChar.charCodeAt(0));
			result[optimizedCharIdx] = optimizedCharIdx;
		}
	}
}
function findCode(setNode, targetCharCodes) {
	return find(setNode.value, function(codeOrRange) {
		if (typeof codeOrRange === "number") return contains(targetCharCodes, codeOrRange);
		else {
			var range_1 = codeOrRange;
			return find(targetCharCodes, function(targetCode) {
				return range_1.from <= targetCode && targetCode <= range_1.to;
			}) !== void 0;
		}
	});
}
function isWholeOptional(ast) {
	if (ast.quantifier && ast.quantifier.atLeast === 0) return true;
	if (!ast.value) return false;
	return isArray(ast.value) ? every(ast.value, isWholeOptional) : isWholeOptional(ast.value);
}
function canMatchCharCode(charCodes, pattern) {
	if (pattern instanceof RegExp) {
		var ast = getRegExpAst(pattern);
		var charCodeFinder = new CharCodeFinder(charCodes);
		charCodeFinder.visit(ast);
		return charCodeFinder.found;
	} else return find(pattern, function(char) {
		return contains(charCodes, char.charCodeAt(0));
	}) !== void 0;
}
var import_regexp_to_ast$1, __extends$10, complementErrorMessage, failedOptimizationPrefixMsg, CharCodeFinder;
var init_reg_exp = __esmMin((() => {
	import_regexp_to_ast$1 = require_regexp_to_ast();
	init_utils();
	init_reg_exp_parser();
	init_lexer();
	__extends$10 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	complementErrorMessage = "Complement Sets are not supported for first char optimization";
	failedOptimizationPrefixMsg = "Unable to use \"first char\" lexer optimizations:\n";
	CharCodeFinder = function(_super) {
		__extends$10(CharCodeFinder, _super);
		function CharCodeFinder(targetCharCodes) {
			var _this = _super.call(this) || this;
			_this.targetCharCodes = targetCharCodes;
			_this.found = false;
			return _this;
		}
		CharCodeFinder.prototype.visitChildren = function(node) {
			if (this.found === true) return;
			switch (node.type) {
				case "Lookahead":
					this.visitLookahead(node);
					return;
				case "NegativeLookahead":
					this.visitNegativeLookahead(node);
					return;
			}
			_super.prototype.visitChildren.call(this, node);
		};
		CharCodeFinder.prototype.visitCharacter = function(node) {
			if (contains(this.targetCharCodes, node.value)) this.found = true;
		};
		CharCodeFinder.prototype.visitSet = function(node) {
			if (node.complement) {
				if (findCode(node, this.targetCharCodes) === void 0) this.found = true;
			} else if (findCode(node, this.targetCharCodes) !== void 0) this.found = true;
		};
		return CharCodeFinder;
	}(import_regexp_to_ast$1.BaseRegExpVisitor);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/lexer.js
function analyzeTokenTypes(tokenTypes, options) {
	options = defaults(options, {
		useSticky: SUPPORT_STICKY,
		debug: false,
		safeMode: false,
		positionTracking: "full",
		lineTerminatorCharacters: ["\r", "\n"],
		tracer: function(msg, action) {
			return action();
		}
	});
	var tracer = options.tracer;
	tracer("initCharCodeToOptimizedIndexMap", function() {
		initCharCodeToOptimizedIndexMap();
	});
	var onlyRelevantTypes;
	tracer("Reject Lexer.NA", function() {
		onlyRelevantTypes = reject(tokenTypes, function(currType) {
			return currType[PATTERN] === Lexer.NA;
		});
	});
	var hasCustom = false;
	var allTransformedPatterns;
	tracer("Transform Patterns", function() {
		hasCustom = false;
		allTransformedPatterns = map(onlyRelevantTypes, function(currType) {
			var currPattern = currType[PATTERN];
			/* istanbul ignore else */
			if (isRegExp(currPattern)) {
				var regExpSource = currPattern.source;
				if (regExpSource.length === 1 && regExpSource !== "^" && regExpSource !== "$" && regExpSource !== "." && !currPattern.ignoreCase) return regExpSource;
				else if (regExpSource.length === 2 && regExpSource[0] === "\\" && !contains([
					"d",
					"D",
					"s",
					"S",
					"t",
					"r",
					"n",
					"t",
					"0",
					"c",
					"b",
					"B",
					"f",
					"v",
					"w",
					"W"
				], regExpSource[1])) return regExpSource[1];
				else return options.useSticky ? addStickyFlag(currPattern) : addStartOfInput(currPattern);
			} else if (isFunction(currPattern)) {
				hasCustom = true;
				return { exec: currPattern };
			} else if (has(currPattern, "exec")) {
				hasCustom = true;
				return currPattern;
			} else if (typeof currPattern === "string") {
				if (currPattern.length === 1) return currPattern;
				else {
					var escapedRegExpString = currPattern.replace(/[\\^$.*+?()[\]{}|]/g, "\\$&");
					var wrappedRegExp = new RegExp(escapedRegExpString);
					return options.useSticky ? addStickyFlag(wrappedRegExp) : addStartOfInput(wrappedRegExp);
				}
			} else throw Error("non exhaustive match");
		});
	});
	var patternIdxToType;
	var patternIdxToGroup;
	var patternIdxToLongerAltIdx;
	var patternIdxToPushMode;
	var patternIdxToPopMode;
	tracer("misc mapping", function() {
		patternIdxToType = map(onlyRelevantTypes, function(currType) {
			return currType.tokenTypeIdx;
		});
		patternIdxToGroup = map(onlyRelevantTypes, function(clazz) {
			var groupName = clazz.GROUP;
			/* istanbul ignore next */
			if (groupName === Lexer.SKIPPED) return;
			else if (isString(groupName)) return groupName;
			else if (isUndefined(groupName)) return false;
			else throw Error("non exhaustive match");
		});
		patternIdxToLongerAltIdx = map(onlyRelevantTypes, function(clazz) {
			var longerAltType = clazz.LONGER_ALT;
			if (longerAltType) return indexOf(onlyRelevantTypes, longerAltType);
		});
		patternIdxToPushMode = map(onlyRelevantTypes, function(clazz) {
			return clazz.PUSH_MODE;
		});
		patternIdxToPopMode = map(onlyRelevantTypes, function(clazz) {
			return has(clazz, "POP_MODE");
		});
	});
	var patternIdxToCanLineTerminator;
	tracer("Line Terminator Handling", function() {
		var lineTerminatorCharCodes = getCharCodes(options.lineTerminatorCharacters);
		patternIdxToCanLineTerminator = map(onlyRelevantTypes, function(tokType) {
			return false;
		});
		if (options.positionTracking !== "onlyOffset") patternIdxToCanLineTerminator = map(onlyRelevantTypes, function(tokType) {
			if (has(tokType, "LINE_BREAKS")) return tokType.LINE_BREAKS;
			else if (checkLineBreaksIssues(tokType, lineTerminatorCharCodes) === false) return canMatchCharCode(lineTerminatorCharCodes, tokType.PATTERN);
		});
	});
	var patternIdxToIsCustom;
	var patternIdxToShort;
	var emptyGroups;
	var patternIdxToConfig;
	tracer("Misc Mapping #2", function() {
		patternIdxToIsCustom = map(onlyRelevantTypes, isCustomPattern);
		patternIdxToShort = map(allTransformedPatterns, isShortPattern);
		emptyGroups = reduce(onlyRelevantTypes, function(acc, clazz) {
			var groupName = clazz.GROUP;
			if (isString(groupName) && !(groupName === Lexer.SKIPPED)) acc[groupName] = [];
			return acc;
		}, {});
		patternIdxToConfig = map(allTransformedPatterns, function(x, idx) {
			return {
				pattern: allTransformedPatterns[idx],
				longerAlt: patternIdxToLongerAltIdx[idx],
				canLineTerminator: patternIdxToCanLineTerminator[idx],
				isCustom: patternIdxToIsCustom[idx],
				short: patternIdxToShort[idx],
				group: patternIdxToGroup[idx],
				push: patternIdxToPushMode[idx],
				pop: patternIdxToPopMode[idx],
				tokenTypeIdx: patternIdxToType[idx],
				tokenType: onlyRelevantTypes[idx]
			};
		});
	});
	var canBeOptimized = true;
	var charCodeToPatternIdxToConfig = [];
	if (!options.safeMode) tracer("First Char Optimization", function() {
		charCodeToPatternIdxToConfig = reduce(onlyRelevantTypes, function(result, currTokType, idx) {
			if (typeof currTokType.PATTERN === "string") addToMapOfArrays(result, charCodeToOptimizedIndex(currTokType.PATTERN.charCodeAt(0)), patternIdxToConfig[idx]);
			else if (isArray(currTokType.START_CHARS_HINT)) {
				var lastOptimizedIdx_1;
				forEach(currTokType.START_CHARS_HINT, function(charOrInt) {
					var currOptimizedIdx = charCodeToOptimizedIndex(typeof charOrInt === "string" ? charOrInt.charCodeAt(0) : charOrInt);
					/* istanbul ignore else */
					if (lastOptimizedIdx_1 !== currOptimizedIdx) {
						lastOptimizedIdx_1 = currOptimizedIdx;
						addToMapOfArrays(result, currOptimizedIdx, patternIdxToConfig[idx]);
					}
				});
			} else if (isRegExp(currTokType.PATTERN)) {
				if (currTokType.PATTERN.unicode) {
					canBeOptimized = false;
					if (options.ensureOptimizations) PRINT_ERROR("" + failedOptimizationPrefixMsg + ("	Unable to analyze < " + currTokType.PATTERN.toString() + " > pattern.\n") + "	The regexp unicode flag is not currently supported by the regexp-to-ast library.\n	This will disable the lexer's first char optimizations.\n	For details See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#UNICODE_OPTIMIZE");
				} else {
					var optimizedCodes = getOptimizedStartCodesIndices(currTokType.PATTERN, options.ensureOptimizations);
					/* istanbul ignore if */
					if (isEmpty(optimizedCodes)) canBeOptimized = false;
					forEach(optimizedCodes, function(code) {
						addToMapOfArrays(result, code, patternIdxToConfig[idx]);
					});
				}
			} else {
				if (options.ensureOptimizations) PRINT_ERROR("" + failedOptimizationPrefixMsg + ("	TokenType: <" + currTokType.name + "> is using a custom token pattern without providing <start_chars_hint> parameter.\n") + "	This will disable the lexer's first char optimizations.\n	For details See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#CUSTOM_OPTIMIZE");
				canBeOptimized = false;
			}
			return result;
		}, []);
	});
	tracer("ArrayPacking", function() {
		charCodeToPatternIdxToConfig = packArray(charCodeToPatternIdxToConfig);
	});
	return {
		emptyGroups,
		patternIdxToConfig,
		charCodeToPatternIdxToConfig,
		hasCustom,
		canBeOptimized
	};
}
function validatePatterns(tokenTypes, validModesNames) {
	var errors = [];
	var missingResult = findMissingPatterns(tokenTypes);
	errors = errors.concat(missingResult.errors);
	var invalidResult = findInvalidPatterns(missingResult.valid);
	var validTokenTypes = invalidResult.valid;
	errors = errors.concat(invalidResult.errors);
	errors = errors.concat(validateRegExpPattern(validTokenTypes));
	errors = errors.concat(findInvalidGroupType(validTokenTypes));
	errors = errors.concat(findModesThatDoNotExist(validTokenTypes, validModesNames));
	errors = errors.concat(findUnreachablePatterns(validTokenTypes));
	return errors;
}
function validateRegExpPattern(tokenTypes) {
	var errors = [];
	var withRegExpPatterns = filter(tokenTypes, function(currTokType) {
		return isRegExp(currTokType[PATTERN]);
	});
	errors = errors.concat(findEndOfInputAnchor(withRegExpPatterns));
	errors = errors.concat(findStartOfInputAnchor(withRegExpPatterns));
	errors = errors.concat(findUnsupportedFlags(withRegExpPatterns));
	errors = errors.concat(findDuplicatePatterns(withRegExpPatterns));
	errors = errors.concat(findEmptyMatchRegExps(withRegExpPatterns));
	return errors;
}
function findMissingPatterns(tokenTypes) {
	var tokenTypesWithMissingPattern = filter(tokenTypes, function(currType) {
		return !has(currType, PATTERN);
	});
	return {
		errors: map(tokenTypesWithMissingPattern, function(currType) {
			return {
				message: "Token Type: ->" + currType.name + "<- missing static 'PATTERN' property",
				type: LexerDefinitionErrorType.MISSING_PATTERN,
				tokenTypes: [currType]
			};
		}),
		valid: difference(tokenTypes, tokenTypesWithMissingPattern)
	};
}
function findInvalidPatterns(tokenTypes) {
	var tokenTypesWithInvalidPattern = filter(tokenTypes, function(currType) {
		var pattern = currType[PATTERN];
		return !isRegExp(pattern) && !isFunction(pattern) && !has(pattern, "exec") && !isString(pattern);
	});
	return {
		errors: map(tokenTypesWithInvalidPattern, function(currType) {
			return {
				message: "Token Type: ->" + currType.name + "<- static 'PATTERN' can only be a RegExp, a Function matching the {CustomPatternMatcherFunc} type or an Object matching the {ICustomPattern} interface.",
				type: LexerDefinitionErrorType.INVALID_PATTERN,
				tokenTypes: [currType]
			};
		}),
		valid: difference(tokenTypes, tokenTypesWithInvalidPattern)
	};
}
function findEndOfInputAnchor(tokenTypes) {
	var EndAnchorFinder = function(_super) {
		__extends$9(EndAnchorFinder, _super);
		function EndAnchorFinder() {
			var _this = _super !== null && _super.apply(this, arguments) || this;
			_this.found = false;
			return _this;
		}
		EndAnchorFinder.prototype.visitEndAnchor = function(node) {
			this.found = true;
		};
		return EndAnchorFinder;
	}(import_regexp_to_ast.BaseRegExpVisitor);
	return map(filter(tokenTypes, function(currType) {
		var pattern = currType[PATTERN];
		try {
			var regexpAst = getRegExpAst(pattern);
			var endAnchorVisitor = new EndAnchorFinder();
			endAnchorVisitor.visit(regexpAst);
			return endAnchorVisitor.found;
		} catch (e) {
			/* istanbul ignore next - cannot ensure an error in regexp-to-ast*/
			return end_of_input.test(pattern.source);
		}
	}), function(currType) {
		return {
			message: "Unexpected RegExp Anchor Error:\n	Token Type: ->" + currType.name + "<- static 'PATTERN' cannot contain end of input anchor '$'\n	See chevrotain.io/docs/guide/resolving_lexer_errors.html#ANCHORS	for details.",
			type: LexerDefinitionErrorType.EOI_ANCHOR_FOUND,
			tokenTypes: [currType]
		};
	});
}
function findEmptyMatchRegExps(tokenTypes) {
	return map(filter(tokenTypes, function(currType) {
		return currType[PATTERN].test("");
	}), function(currType) {
		return {
			message: "Token Type: ->" + currType.name + "<- static 'PATTERN' must not match an empty string",
			type: LexerDefinitionErrorType.EMPTY_MATCH_PATTERN,
			tokenTypes: [currType]
		};
	});
}
function findStartOfInputAnchor(tokenTypes) {
	var StartAnchorFinder = function(_super) {
		__extends$9(StartAnchorFinder, _super);
		function StartAnchorFinder() {
			var _this = _super !== null && _super.apply(this, arguments) || this;
			_this.found = false;
			return _this;
		}
		StartAnchorFinder.prototype.visitStartAnchor = function(node) {
			this.found = true;
		};
		return StartAnchorFinder;
	}(import_regexp_to_ast.BaseRegExpVisitor);
	return map(filter(tokenTypes, function(currType) {
		var pattern = currType[PATTERN];
		try {
			var regexpAst = getRegExpAst(pattern);
			var startAnchorVisitor = new StartAnchorFinder();
			startAnchorVisitor.visit(regexpAst);
			return startAnchorVisitor.found;
		} catch (e) {
			/* istanbul ignore next - cannot ensure an error in regexp-to-ast*/
			return start_of_input.test(pattern.source);
		}
	}), function(currType) {
		return {
			message: "Unexpected RegExp Anchor Error:\n	Token Type: ->" + currType.name + "<- static 'PATTERN' cannot contain start of input anchor '^'\n	See https://chevrotain.io/docs/guide/resolving_lexer_errors.html#ANCHORS	for details.",
			type: LexerDefinitionErrorType.SOI_ANCHOR_FOUND,
			tokenTypes: [currType]
		};
	});
}
function findUnsupportedFlags(tokenTypes) {
	return map(filter(tokenTypes, function(currType) {
		var pattern = currType[PATTERN];
		return pattern instanceof RegExp && (pattern.multiline || pattern.global);
	}), function(currType) {
		return {
			message: "Token Type: ->" + currType.name + "<- static 'PATTERN' may NOT contain global('g') or multiline('m')",
			type: LexerDefinitionErrorType.UNSUPPORTED_FLAGS_FOUND,
			tokenTypes: [currType]
		};
	});
}
function findDuplicatePatterns(tokenTypes) {
	var found = [];
	var identicalPatterns = map(tokenTypes, function(outerType) {
		return reduce(tokenTypes, function(result, innerType) {
			if (outerType.PATTERN.source === innerType.PATTERN.source && !contains(found, innerType) && innerType.PATTERN !== Lexer.NA) {
				found.push(innerType);
				result.push(innerType);
				return result;
			}
			return result;
		}, []);
	});
	identicalPatterns = compact(identicalPatterns);
	return map(filter(identicalPatterns, function(currIdenticalSet) {
		return currIdenticalSet.length > 1;
	}), function(setOfIdentical) {
		var tokenTypeNames = map(setOfIdentical, function(currType) {
			return currType.name;
		});
		return {
			message: "The same RegExp pattern ->" + first$1(setOfIdentical).PATTERN + "<-" + ("has been used in all of the following Token Types: " + tokenTypeNames.join(", ") + " <-"),
			type: LexerDefinitionErrorType.DUPLICATE_PATTERNS_FOUND,
			tokenTypes: setOfIdentical
		};
	});
}
function findInvalidGroupType(tokenTypes) {
	return map(filter(tokenTypes, function(clazz) {
		if (!has(clazz, "GROUP")) return false;
		var group = clazz.GROUP;
		return group !== Lexer.SKIPPED && group !== Lexer.NA && !isString(group);
	}), function(currType) {
		return {
			message: "Token Type: ->" + currType.name + "<- static 'GROUP' can only be Lexer.SKIPPED/Lexer.NA/A String",
			type: LexerDefinitionErrorType.INVALID_GROUP_TYPE_FOUND,
			tokenTypes: [currType]
		};
	});
}
function findModesThatDoNotExist(tokenTypes, validModes) {
	return map(filter(tokenTypes, function(clazz) {
		return clazz.PUSH_MODE !== void 0 && !contains(validModes, clazz.PUSH_MODE);
	}), function(tokType) {
		return {
			message: "Token Type: ->" + tokType.name + "<- static 'PUSH_MODE' value cannot refer to a Lexer Mode ->" + tokType.PUSH_MODE + "<-which does not exist",
			type: LexerDefinitionErrorType.PUSH_MODE_DOES_NOT_EXIST,
			tokenTypes: [tokType]
		};
	});
}
function findUnreachablePatterns(tokenTypes) {
	var errors = [];
	var canBeTested = reduce(tokenTypes, function(result, tokType, idx) {
		var pattern = tokType.PATTERN;
		if (pattern === Lexer.NA) return result;
		if (isString(pattern)) result.push({
			str: pattern,
			idx,
			tokenType: tokType
		});
		else if (isRegExp(pattern) && noMetaChar(pattern)) result.push({
			str: pattern.source,
			idx,
			tokenType: tokType
		});
		return result;
	}, []);
	forEach(tokenTypes, function(tokType, testIdx) {
		forEach(canBeTested, function(_a) {
			var str = _a.str, idx = _a.idx, tokenType = _a.tokenType;
			if (testIdx < idx && testTokenType(str, tokType.PATTERN)) {
				var msg = "Token: ->" + tokenType.name + "<- can never be matched.\n" + ("Because it appears AFTER the Token Type ->" + tokType.name + "<-") + "in the lexer's definition.\nSee https://chevrotain.io/docs/guide/resolving_lexer_errors.html#UNREACHABLE";
				errors.push({
					message: msg,
					type: LexerDefinitionErrorType.UNREACHABLE_PATTERN,
					tokenTypes: [tokType, tokenType]
				});
			}
		});
	});
	return errors;
}
function testTokenType(str, pattern) {
	/* istanbul ignore else */
	if (isRegExp(pattern)) {
		var regExpArray = pattern.exec(str);
		return regExpArray !== null && regExpArray.index === 0;
	} else if (isFunction(pattern)) return pattern(str, 0, [], {});
	else if (has(pattern, "exec")) return pattern.exec(str, 0, [], {});
	else if (typeof pattern === "string") return pattern === str;
	else throw Error("non exhaustive match");
}
function noMetaChar(regExp) {
	return find([
		".",
		"\\",
		"[",
		"]",
		"|",
		"^",
		"$",
		"(",
		")",
		"?",
		"*",
		"+",
		"{"
	], function(char) {
		return regExp.source.indexOf(char) !== -1;
	}) === void 0;
}
function addStartOfInput(pattern) {
	var flags = pattern.ignoreCase ? "i" : "";
	return new RegExp("^(?:" + pattern.source + ")", flags);
}
function addStickyFlag(pattern) {
	var flags = pattern.ignoreCase ? "iy" : "y";
	return new RegExp("" + pattern.source, flags);
}
function performRuntimeChecks(lexerDefinition, trackLines, lineTerminatorCharacters) {
	var errors = [];
	if (!has(lexerDefinition, "defaultMode")) errors.push({
		message: "A MultiMode Lexer cannot be initialized without a <" + DEFAULT_MODE + "> property in its definition\n",
		type: LexerDefinitionErrorType.MULTI_MODE_LEXER_WITHOUT_DEFAULT_MODE
	});
	if (!has(lexerDefinition, "modes")) errors.push({
		message: "A MultiMode Lexer cannot be initialized without a <" + MODES + "> property in its definition\n",
		type: LexerDefinitionErrorType.MULTI_MODE_LEXER_WITHOUT_MODES_PROPERTY
	});
	if (has(lexerDefinition, "modes") && has(lexerDefinition, "defaultMode") && !has(lexerDefinition.modes, lexerDefinition.defaultMode)) errors.push({
		message: "A MultiMode Lexer cannot be initialized with a " + DEFAULT_MODE + ": <" + lexerDefinition.defaultMode + ">which does not exist\n",
		type: LexerDefinitionErrorType.MULTI_MODE_LEXER_DEFAULT_MODE_VALUE_DOES_NOT_EXIST
	});
	if (has(lexerDefinition, "modes")) forEach(lexerDefinition.modes, function(currModeValue, currModeName) {
		forEach(currModeValue, function(currTokType, currIdx) {
			if (isUndefined(currTokType)) errors.push({
				message: "A Lexer cannot be initialized using an undefined Token Type. Mode:" + ("<" + currModeName + "> at index: <" + currIdx + ">\n"),
				type: LexerDefinitionErrorType.LEXER_DEFINITION_CANNOT_CONTAIN_UNDEFINED
			});
		});
	});
	return errors;
}
function performWarningRuntimeChecks(lexerDefinition, trackLines, lineTerminatorCharacters) {
	var warnings = [];
	var hasAnyLineBreak = false;
	var concreteTokenTypes = reject(compact(flatten(mapValues(lexerDefinition.modes, function(tokTypes) {
		return tokTypes;
	}))), function(currType) {
		return currType[PATTERN] === Lexer.NA;
	});
	var terminatorCharCodes = getCharCodes(lineTerminatorCharacters);
	if (trackLines) forEach(concreteTokenTypes, function(tokType) {
		var currIssue = checkLineBreaksIssues(tokType, terminatorCharCodes);
		if (currIssue !== false) {
			var warningDescriptor = {
				message: buildLineBreakIssueMessage(tokType, currIssue),
				type: currIssue.issue,
				tokenType: tokType
			};
			warnings.push(warningDescriptor);
		} else if (has(tokType, "LINE_BREAKS")) {
			if (tokType.LINE_BREAKS === true) hasAnyLineBreak = true;
		} else if (canMatchCharCode(terminatorCharCodes, tokType.PATTERN)) hasAnyLineBreak = true;
	});
	if (trackLines && !hasAnyLineBreak) warnings.push({
		message: "Warning: No LINE_BREAKS Found.\n	This Lexer has been defined to track line and column information,\n	But none of the Token Types can be identified as matching a line terminator.\n	See https://chevrotain.io/docs/guide/resolving_lexer_errors.html#LINE_BREAKS \n	for details.",
		type: LexerDefinitionErrorType.NO_LINE_BREAKS_FLAGS
	});
	return warnings;
}
function cloneEmptyGroups(emptyGroups) {
	var clonedResult = {};
	forEach(keys(emptyGroups), function(currKey) {
		var currGroupValue = emptyGroups[currKey];
		/* istanbul ignore else */
		if (isArray(currGroupValue)) clonedResult[currKey] = [];
		else throw Error("non exhaustive match");
	});
	return clonedResult;
}
function isCustomPattern(tokenType) {
	var pattern = tokenType.PATTERN;
	/* istanbul ignore else */
	if (isRegExp(pattern)) return false;
	else if (isFunction(pattern)) return true;
	else if (has(pattern, "exec")) return true;
	else if (isString(pattern)) return false;
	else throw Error("non exhaustive match");
}
function isShortPattern(pattern) {
	if (isString(pattern) && pattern.length === 1) return pattern.charCodeAt(0);
	else return false;
}
function checkLineBreaksIssues(tokType, lineTerminatorCharCodes) {
	if (has(tokType, "LINE_BREAKS")) return false;
	else if (isRegExp(tokType.PATTERN)) {
		try {
			canMatchCharCode(lineTerminatorCharCodes, tokType.PATTERN);
		} catch (e) {
			/* istanbul ignore next - to test this we would have to mock <canMatchCharCode> to throw an error */
			return {
				issue: LexerDefinitionErrorType.IDENTIFY_TERMINATOR,
				errMsg: e.message
			};
		}
		return false;
	} else if (isString(tokType.PATTERN)) return false;
	else if (isCustomPattern(tokType)) return { issue: LexerDefinitionErrorType.CUSTOM_LINE_BREAK };
	else throw Error("non exhaustive match");
}
function buildLineBreakIssueMessage(tokType, details) {
	/* istanbul ignore else */
	if (details.issue === LexerDefinitionErrorType.IDENTIFY_TERMINATOR) return "Warning: unable to identify line terminator usage in pattern.\n" + ("	The problem is in the <" + tokType.name + "> Token Type\n") + ("	 Root cause: " + details.errMsg + ".\n") + "	For details See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#IDENTIFY_TERMINATOR";
	else if (details.issue === LexerDefinitionErrorType.CUSTOM_LINE_BREAK) return "Warning: A Custom Token Pattern should specify the <line_breaks> option.\n" + ("	The problem is in the <" + tokType.name + "> Token Type\n") + "	For details See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#CUSTOM_LINE_BREAK";
	else throw Error("non exhaustive match");
}
function getCharCodes(charsOrCodes) {
	return map(charsOrCodes, function(numOrString) {
		if (isString(numOrString) && numOrString.length > 0) return numOrString.charCodeAt(0);
		else return numOrString;
	});
}
function addToMapOfArrays(map, key, value) {
	if (map[key] === void 0) map[key] = [value];
	else map[key].push(value);
}
/**
* We ae mapping charCode above ASCI (256) into buckets each in the size of 256.
* This is because ASCI are the most common start chars so each one of those will get its own
* possible token configs vector.
*
* Tokens starting with charCodes "above" ASCI are uncommon, so we can "afford"
* to place these into buckets of possible token configs, What we gain from
* this is avoiding the case of creating an optimization 'charCodeToPatternIdxToConfig'
* which would contain 10,000+ arrays of small size (e.g unicode Identifiers scenario).
* Our 'charCodeToPatternIdxToConfig' max size will now be:
* 256 + (2^16 / 2^8) - 1 === 511
*
* note the hack for fast division integer part extraction
* See: https://stackoverflow.com/a/4228528
*/
function charCodeToOptimizedIndex(charCode) {
	return charCode < 256 ? charCode : charCodeToOptimizedIdxMap[charCode];
}
function initCharCodeToOptimizedIndexMap() {
	if (isEmpty(charCodeToOptimizedIdxMap)) {
		charCodeToOptimizedIdxMap = new Array(65536);
		for (var i = 0; i < 65536; i++) charCodeToOptimizedIdxMap[i] = i > 255 ? 255 + ~~(i / 255) : i;
	}
}
var import_regexp_to_ast, __extends$9, PATTERN, DEFAULT_MODE, MODES, SUPPORT_STICKY, end_of_input, start_of_input, LineTerminatorOptimizedTester, charCodeToOptimizedIdxMap;
var init_lexer = __esmMin((() => {
	import_regexp_to_ast = require_regexp_to_ast();
	init_lexer_public();
	init_utils();
	init_reg_exp();
	init_reg_exp_parser();
	__extends$9 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	PATTERN = "PATTERN";
	DEFAULT_MODE = "defaultMode";
	MODES = "modes";
	SUPPORT_STICKY = typeof (/* @__PURE__ */ new RegExp("(?:)")).sticky === "boolean";
	end_of_input = /[^\\][\$]/;
	start_of_input = /[^\\[][\^]|^\^/;
	LineTerminatorOptimizedTester = {
		test: function(text) {
			var len = text.length;
			for (var i = this.lastIndex; i < len; i++) {
				var c = text.charCodeAt(i);
				if (c === 10) {
					this.lastIndex = i + 1;
					return true;
				} else if (c === 13) {
					if (text.charCodeAt(i + 1) === 10) this.lastIndex = i + 2;
					else this.lastIndex = i + 1;
					return true;
				}
			}
			return false;
		},
		lastIndex: 0
	};
	charCodeToOptimizedIdxMap = [];
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/tokens.js
function tokenStructuredMatcher(tokInstance, tokConstructor) {
	var instanceType = tokInstance.tokenTypeIdx;
	if (instanceType === tokConstructor.tokenTypeIdx) return true;
	else return tokConstructor.isParent === true && tokConstructor.categoryMatchesMap[instanceType] === true;
}
function tokenStructuredMatcherNoCategories(token, tokType) {
	return token.tokenTypeIdx === tokType.tokenTypeIdx;
}
function augmentTokenTypes(tokenTypes) {
	var tokenTypesAndParents = expandCategories(tokenTypes);
	assignTokenDefaultProps(tokenTypesAndParents);
	assignCategoriesMapProp(tokenTypesAndParents);
	assignCategoriesTokensProp(tokenTypesAndParents);
	forEach(tokenTypesAndParents, function(tokType) {
		tokType.isParent = tokType.categoryMatches.length > 0;
	});
}
function expandCategories(tokenTypes) {
	var result = cloneArr(tokenTypes);
	var categories = tokenTypes;
	var searching = true;
	while (searching) {
		categories = compact(flatten(map(categories, function(currTokType) {
			return currTokType.CATEGORIES;
		})));
		var newCategories = difference(categories, result);
		result = result.concat(newCategories);
		if (isEmpty(newCategories)) searching = false;
		else categories = newCategories;
	}
	return result;
}
function assignTokenDefaultProps(tokenTypes) {
	forEach(tokenTypes, function(currTokType) {
		if (!hasShortKeyProperty(currTokType)) {
			tokenIdxToClass[tokenShortNameIdx] = currTokType;
			currTokType.tokenTypeIdx = tokenShortNameIdx++;
		}
		if (hasCategoriesProperty(currTokType) && !isArray(currTokType.CATEGORIES)) currTokType.CATEGORIES = [currTokType.CATEGORIES];
		if (!hasCategoriesProperty(currTokType)) currTokType.CATEGORIES = [];
		if (!hasExtendingTokensTypesProperty(currTokType)) currTokType.categoryMatches = [];
		if (!hasExtendingTokensTypesMapProperty(currTokType)) currTokType.categoryMatchesMap = {};
	});
}
function assignCategoriesTokensProp(tokenTypes) {
	forEach(tokenTypes, function(currTokType) {
		currTokType.categoryMatches = [];
		forEach(currTokType.categoryMatchesMap, function(val, key) {
			currTokType.categoryMatches.push(tokenIdxToClass[key].tokenTypeIdx);
		});
	});
}
function assignCategoriesMapProp(tokenTypes) {
	forEach(tokenTypes, function(currTokType) {
		singleAssignCategoriesToksMap([], currTokType);
	});
}
function singleAssignCategoriesToksMap(path, nextNode) {
	forEach(path, function(pathNode) {
		nextNode.categoryMatchesMap[pathNode.tokenTypeIdx] = true;
	});
	forEach(nextNode.CATEGORIES, function(nextCategory) {
		var newPath = path.concat(nextNode);
		if (!contains(newPath, nextCategory)) singleAssignCategoriesToksMap(newPath, nextCategory);
	});
}
function hasShortKeyProperty(tokType) {
	return has(tokType, "tokenTypeIdx");
}
function hasCategoriesProperty(tokType) {
	return has(tokType, "CATEGORIES");
}
function hasExtendingTokensTypesProperty(tokType) {
	return has(tokType, "categoryMatches");
}
function hasExtendingTokensTypesMapProperty(tokType) {
	return has(tokType, "categoryMatchesMap");
}
function isTokenType(tokType) {
	return has(tokType, "tokenTypeIdx");
}
var tokenShortNameIdx, tokenIdxToClass;
var init_tokens = __esmMin((() => {
	init_utils();
	tokenShortNameIdx = 1;
	tokenIdxToClass = {};
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/lexer_errors_public.js
var defaultLexerErrorProvider;
var init_lexer_errors_public = __esmMin((() => {
	defaultLexerErrorProvider = {
		buildUnableToPopLexerModeMessage: function(token) {
			return "Unable to pop Lexer Mode after encountering Token ->" + token.image + "<- The Mode Stack is empty";
		},
		buildUnexpectedCharactersMessage: function(fullText, startOffset, length, line, column) {
			return "unexpected character: ->" + fullText.charAt(startOffset) + "<- at offset: " + startOffset + "," + (" skipped " + length + " characters.");
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/lexer_public.js
var LexerDefinitionErrorType, DEFAULT_LEXER_CONFIG, Lexer;
var init_lexer_public = __esmMin((() => {
	init_lexer();
	init_utils();
	init_tokens();
	init_lexer_errors_public();
	init_reg_exp_parser();
	(function(LexerDefinitionErrorType) {
		LexerDefinitionErrorType[LexerDefinitionErrorType["MISSING_PATTERN"] = 0] = "MISSING_PATTERN";
		LexerDefinitionErrorType[LexerDefinitionErrorType["INVALID_PATTERN"] = 1] = "INVALID_PATTERN";
		LexerDefinitionErrorType[LexerDefinitionErrorType["EOI_ANCHOR_FOUND"] = 2] = "EOI_ANCHOR_FOUND";
		LexerDefinitionErrorType[LexerDefinitionErrorType["UNSUPPORTED_FLAGS_FOUND"] = 3] = "UNSUPPORTED_FLAGS_FOUND";
		LexerDefinitionErrorType[LexerDefinitionErrorType["DUPLICATE_PATTERNS_FOUND"] = 4] = "DUPLICATE_PATTERNS_FOUND";
		LexerDefinitionErrorType[LexerDefinitionErrorType["INVALID_GROUP_TYPE_FOUND"] = 5] = "INVALID_GROUP_TYPE_FOUND";
		LexerDefinitionErrorType[LexerDefinitionErrorType["PUSH_MODE_DOES_NOT_EXIST"] = 6] = "PUSH_MODE_DOES_NOT_EXIST";
		LexerDefinitionErrorType[LexerDefinitionErrorType["MULTI_MODE_LEXER_WITHOUT_DEFAULT_MODE"] = 7] = "MULTI_MODE_LEXER_WITHOUT_DEFAULT_MODE";
		LexerDefinitionErrorType[LexerDefinitionErrorType["MULTI_MODE_LEXER_WITHOUT_MODES_PROPERTY"] = 8] = "MULTI_MODE_LEXER_WITHOUT_MODES_PROPERTY";
		LexerDefinitionErrorType[LexerDefinitionErrorType["MULTI_MODE_LEXER_DEFAULT_MODE_VALUE_DOES_NOT_EXIST"] = 9] = "MULTI_MODE_LEXER_DEFAULT_MODE_VALUE_DOES_NOT_EXIST";
		LexerDefinitionErrorType[LexerDefinitionErrorType["LEXER_DEFINITION_CANNOT_CONTAIN_UNDEFINED"] = 10] = "LEXER_DEFINITION_CANNOT_CONTAIN_UNDEFINED";
		LexerDefinitionErrorType[LexerDefinitionErrorType["SOI_ANCHOR_FOUND"] = 11] = "SOI_ANCHOR_FOUND";
		LexerDefinitionErrorType[LexerDefinitionErrorType["EMPTY_MATCH_PATTERN"] = 12] = "EMPTY_MATCH_PATTERN";
		LexerDefinitionErrorType[LexerDefinitionErrorType["NO_LINE_BREAKS_FLAGS"] = 13] = "NO_LINE_BREAKS_FLAGS";
		LexerDefinitionErrorType[LexerDefinitionErrorType["UNREACHABLE_PATTERN"] = 14] = "UNREACHABLE_PATTERN";
		LexerDefinitionErrorType[LexerDefinitionErrorType["IDENTIFY_TERMINATOR"] = 15] = "IDENTIFY_TERMINATOR";
		LexerDefinitionErrorType[LexerDefinitionErrorType["CUSTOM_LINE_BREAK"] = 16] = "CUSTOM_LINE_BREAK";
	})(LexerDefinitionErrorType || (LexerDefinitionErrorType = {}));
	DEFAULT_LEXER_CONFIG = {
		deferDefinitionErrorsHandling: false,
		positionTracking: "full",
		lineTerminatorsPattern: /\n|\r\n?/g,
		lineTerminatorCharacters: ["\n", "\r"],
		ensureOptimizations: false,
		safeMode: false,
		errorMessageProvider: defaultLexerErrorProvider,
		traceInitPerf: false,
		skipValidations: false
	};
	Object.freeze(DEFAULT_LEXER_CONFIG);
	Lexer = function() {
		function Lexer(lexerDefinition, config) {
			var _this = this;
			if (config === void 0) config = DEFAULT_LEXER_CONFIG;
			this.lexerDefinition = lexerDefinition;
			this.lexerDefinitionErrors = [];
			this.lexerDefinitionWarning = [];
			this.patternIdxToConfig = {};
			this.charCodeToPatternIdxToConfig = {};
			this.modes = [];
			this.emptyGroups = {};
			this.config = void 0;
			this.trackStartLines = true;
			this.trackEndLines = true;
			this.hasCustom = false;
			this.canModeBeOptimized = {};
			if (typeof config === "boolean") throw Error("The second argument to the Lexer constructor is now an ILexerConfig Object.\na boolean 2nd argument is no longer supported");
			this.config = merge(DEFAULT_LEXER_CONFIG, config);
			var traceInitVal = this.config.traceInitPerf;
			if (traceInitVal === true) {
				this.traceInitMaxIdent = Infinity;
				this.traceInitPerf = true;
			} else if (typeof traceInitVal === "number") {
				this.traceInitMaxIdent = traceInitVal;
				this.traceInitPerf = true;
			}
			this.traceInitIndent = -1;
			this.TRACE_INIT("Lexer Constructor", function() {
				var actualDefinition;
				var hasOnlySingleMode = true;
				_this.TRACE_INIT("Lexer Config handling", function() {
					if (_this.config.lineTerminatorsPattern === DEFAULT_LEXER_CONFIG.lineTerminatorsPattern) _this.config.lineTerminatorsPattern = LineTerminatorOptimizedTester;
					else if (_this.config.lineTerminatorCharacters === DEFAULT_LEXER_CONFIG.lineTerminatorCharacters) throw Error("Error: Missing <lineTerminatorCharacters> property on the Lexer config.\n	For details See: https://chevrotain.io/docs/guide/resolving_lexer_errors.html#MISSING_LINE_TERM_CHARS");
					if (config.safeMode && config.ensureOptimizations) throw Error("\"safeMode\" and \"ensureOptimizations\" flags are mutually exclusive.");
					_this.trackStartLines = /full|onlyStart/i.test(_this.config.positionTracking);
					_this.trackEndLines = /full/i.test(_this.config.positionTracking);
					if (isArray(lexerDefinition)) {
						actualDefinition = { modes: {} };
						actualDefinition.modes[DEFAULT_MODE] = cloneArr(lexerDefinition);
						actualDefinition[DEFAULT_MODE] = DEFAULT_MODE;
					} else {
						hasOnlySingleMode = false;
						actualDefinition = cloneObj(lexerDefinition);
					}
				});
				if (_this.config.skipValidations === false) {
					_this.TRACE_INIT("performRuntimeChecks", function() {
						_this.lexerDefinitionErrors = _this.lexerDefinitionErrors.concat(performRuntimeChecks(actualDefinition, _this.trackStartLines, _this.config.lineTerminatorCharacters));
					});
					_this.TRACE_INIT("performWarningRuntimeChecks", function() {
						_this.lexerDefinitionWarning = _this.lexerDefinitionWarning.concat(performWarningRuntimeChecks(actualDefinition, _this.trackStartLines, _this.config.lineTerminatorCharacters));
					});
				}
				actualDefinition.modes = actualDefinition.modes ? actualDefinition.modes : {};
				forEach(actualDefinition.modes, function(currModeValue, currModeName) {
					actualDefinition.modes[currModeName] = reject(currModeValue, function(currTokType) {
						return isUndefined(currTokType);
					});
				});
				var allModeNames = keys(actualDefinition.modes);
				forEach(actualDefinition.modes, function(currModDef, currModName) {
					_this.TRACE_INIT("Mode: <" + currModName + "> processing", function() {
						_this.modes.push(currModName);
						if (_this.config.skipValidations === false) _this.TRACE_INIT("validatePatterns", function() {
							_this.lexerDefinitionErrors = _this.lexerDefinitionErrors.concat(validatePatterns(currModDef, allModeNames));
						});
						if (isEmpty(_this.lexerDefinitionErrors)) {
							augmentTokenTypes(currModDef);
							var currAnalyzeResult_1;
							_this.TRACE_INIT("analyzeTokenTypes", function() {
								currAnalyzeResult_1 = analyzeTokenTypes(currModDef, {
									lineTerminatorCharacters: _this.config.lineTerminatorCharacters,
									positionTracking: config.positionTracking,
									ensureOptimizations: config.ensureOptimizations,
									safeMode: config.safeMode,
									tracer: _this.TRACE_INIT.bind(_this)
								});
							});
							_this.patternIdxToConfig[currModName] = currAnalyzeResult_1.patternIdxToConfig;
							_this.charCodeToPatternIdxToConfig[currModName] = currAnalyzeResult_1.charCodeToPatternIdxToConfig;
							_this.emptyGroups = merge(_this.emptyGroups, currAnalyzeResult_1.emptyGroups);
							_this.hasCustom = currAnalyzeResult_1.hasCustom || _this.hasCustom;
							_this.canModeBeOptimized[currModName] = currAnalyzeResult_1.canBeOptimized;
						}
					});
				});
				_this.defaultMode = actualDefinition.defaultMode;
				if (!isEmpty(_this.lexerDefinitionErrors) && !_this.config.deferDefinitionErrorsHandling) {
					var allErrMessagesString = map(_this.lexerDefinitionErrors, function(error) {
						return error.message;
					}).join("-----------------------\n");
					throw new Error("Errors detected in definition of Lexer:\n" + allErrMessagesString);
				}
				forEach(_this.lexerDefinitionWarning, function(warningDescriptor) {
					PRINT_WARNING(warningDescriptor.message);
				});
				_this.TRACE_INIT("Choosing sub-methods implementations", function() {
					if (SUPPORT_STICKY) {
						_this.chopInput = IDENTITY;
						_this.match = _this.matchWithTest;
					} else {
						_this.updateLastIndex = NOOP;
						_this.match = _this.matchWithExec;
					}
					if (hasOnlySingleMode) _this.handleModes = NOOP;
					if (_this.trackStartLines === false) _this.computeNewColumn = IDENTITY;
					if (_this.trackEndLines === false) _this.updateTokenEndLineColumnLocation = NOOP;
					if (/full/i.test(_this.config.positionTracking)) _this.createTokenInstance = _this.createFullToken;
					else if (/onlyStart/i.test(_this.config.positionTracking)) _this.createTokenInstance = _this.createStartOnlyToken;
					else if (/onlyOffset/i.test(_this.config.positionTracking)) _this.createTokenInstance = _this.createOffsetOnlyToken;
					else throw Error("Invalid <positionTracking> config option: \"" + _this.config.positionTracking + "\"");
					if (_this.hasCustom) {
						_this.addToken = _this.addTokenUsingPush;
						_this.handlePayload = _this.handlePayloadWithCustom;
					} else {
						_this.addToken = _this.addTokenUsingMemberAccess;
						_this.handlePayload = _this.handlePayloadNoCustom;
					}
				});
				_this.TRACE_INIT("Failed Optimization Warnings", function() {
					var unOptimizedModes = reduce(_this.canModeBeOptimized, function(cannotBeOptimized, canBeOptimized, modeName) {
						if (canBeOptimized === false) cannotBeOptimized.push(modeName);
						return cannotBeOptimized;
					}, []);
					if (config.ensureOptimizations && !isEmpty(unOptimizedModes)) throw Error("Lexer Modes: < " + unOptimizedModes.join(", ") + " > cannot be optimized.\n	 Disable the \"ensureOptimizations\" lexer config flag to silently ignore this and run the lexer in an un-optimized mode.\n	 Or inspect the console log for details on how to resolve these issues.");
				});
				_this.TRACE_INIT("clearRegExpParserCache", function() {
					clearRegExpParserCache();
				});
				_this.TRACE_INIT("toFastProperties", function() {
					toFastProperties(_this);
				});
			});
		}
		Lexer.prototype.tokenize = function(text, initialMode) {
			if (initialMode === void 0) initialMode = this.defaultMode;
			if (!isEmpty(this.lexerDefinitionErrors)) {
				var allErrMessagesString = map(this.lexerDefinitionErrors, function(error) {
					return error.message;
				}).join("-----------------------\n");
				throw new Error("Unable to Tokenize because Errors detected in definition of Lexer:\n" + allErrMessagesString);
			}
			return this.tokenizeInternal(text, initialMode);
		};
		Lexer.prototype.tokenizeInternal = function(text, initialMode) {
			var _this = this, i, j, matchAltImage, longerAltIdx, matchedImage, payload, altPayload, imageLength, group, tokType, newToken, errLength, msg, match;
			var orgText = text;
			var orgLength = orgText.length;
			var offset = 0;
			var matchedTokensIndex = 0;
			var guessedNumberOfTokens = this.hasCustom ? 0 : Math.floor(text.length / 10);
			var matchedTokens = new Array(guessedNumberOfTokens);
			var errors = [];
			var line = this.trackStartLines ? 1 : void 0;
			var column = this.trackStartLines ? 1 : void 0;
			var groups = cloneEmptyGroups(this.emptyGroups);
			var trackLines = this.trackStartLines;
			var lineTerminatorPattern = this.config.lineTerminatorsPattern;
			var currModePatternsLength = 0;
			var patternIdxToConfig = [];
			var currCharCodeToPatternIdxToConfig = [];
			var modeStack = [];
			var emptyArray = [];
			Object.freeze(emptyArray);
			var getPossiblePatterns = void 0;
			function getPossiblePatternsSlow() {
				return patternIdxToConfig;
			}
			function getPossiblePatternsOptimized(charCode) {
				var optimizedCharIdx = charCodeToOptimizedIndex(charCode);
				var possiblePatterns = currCharCodeToPatternIdxToConfig[optimizedCharIdx];
				if (possiblePatterns === void 0) return emptyArray;
				else return possiblePatterns;
			}
			var pop_mode = function(popToken) {
				if (modeStack.length === 1 && popToken.tokenType.PUSH_MODE === void 0) {
					var msg_1 = _this.config.errorMessageProvider.buildUnableToPopLexerModeMessage(popToken);
					errors.push({
						offset: popToken.startOffset,
						line: popToken.startLine !== void 0 ? popToken.startLine : void 0,
						column: popToken.startColumn !== void 0 ? popToken.startColumn : void 0,
						length: popToken.image.length,
						message: msg_1
					});
				} else {
					modeStack.pop();
					var newMode = last(modeStack);
					patternIdxToConfig = _this.patternIdxToConfig[newMode];
					currCharCodeToPatternIdxToConfig = _this.charCodeToPatternIdxToConfig[newMode];
					currModePatternsLength = patternIdxToConfig.length;
					var modeCanBeOptimized = _this.canModeBeOptimized[newMode] && _this.config.safeMode === false;
					if (currCharCodeToPatternIdxToConfig && modeCanBeOptimized) getPossiblePatterns = getPossiblePatternsOptimized;
					else getPossiblePatterns = getPossiblePatternsSlow;
				}
			};
			function push_mode(newMode) {
				modeStack.push(newMode);
				currCharCodeToPatternIdxToConfig = this.charCodeToPatternIdxToConfig[newMode];
				patternIdxToConfig = this.patternIdxToConfig[newMode];
				currModePatternsLength = patternIdxToConfig.length;
				currModePatternsLength = patternIdxToConfig.length;
				var modeCanBeOptimized = this.canModeBeOptimized[newMode] && this.config.safeMode === false;
				if (currCharCodeToPatternIdxToConfig && modeCanBeOptimized) getPossiblePatterns = getPossiblePatternsOptimized;
				else getPossiblePatterns = getPossiblePatternsSlow;
			}
			push_mode.call(this, initialMode);
			var currConfig;
			while (offset < orgLength) {
				matchedImage = null;
				var nextCharCode = orgText.charCodeAt(offset);
				var chosenPatternIdxToConfig = getPossiblePatterns(nextCharCode);
				var chosenPatternsLength = chosenPatternIdxToConfig.length;
				for (i = 0; i < chosenPatternsLength; i++) {
					currConfig = chosenPatternIdxToConfig[i];
					var currPattern = currConfig.pattern;
					payload = null;
					var singleCharCode = currConfig.short;
					if (singleCharCode !== false) {
						if (nextCharCode === singleCharCode) matchedImage = currPattern;
					} else if (currConfig.isCustom === true) {
						match = currPattern.exec(orgText, offset, matchedTokens, groups);
						if (match !== null) {
							matchedImage = match[0];
							if (match.payload !== void 0) payload = match.payload;
						} else matchedImage = null;
					} else {
						this.updateLastIndex(currPattern, offset);
						matchedImage = this.match(currPattern, text, offset);
					}
					if (matchedImage !== null) {
						longerAltIdx = currConfig.longerAlt;
						if (longerAltIdx !== void 0) {
							var longerAltConfig = patternIdxToConfig[longerAltIdx];
							var longerAltPattern = longerAltConfig.pattern;
							altPayload = null;
							if (longerAltConfig.isCustom === true) {
								match = longerAltPattern.exec(orgText, offset, matchedTokens, groups);
								if (match !== null) {
									matchAltImage = match[0];
									if (match.payload !== void 0) altPayload = match.payload;
								} else matchAltImage = null;
							} else {
								this.updateLastIndex(longerAltPattern, offset);
								matchAltImage = this.match(longerAltPattern, text, offset);
							}
							if (matchAltImage && matchAltImage.length > matchedImage.length) {
								matchedImage = matchAltImage;
								payload = altPayload;
								currConfig = longerAltConfig;
							}
						}
						break;
					}
				}
				if (matchedImage !== null) {
					imageLength = matchedImage.length;
					group = currConfig.group;
					if (group !== void 0) {
						tokType = currConfig.tokenTypeIdx;
						newToken = this.createTokenInstance(matchedImage, offset, tokType, currConfig.tokenType, line, column, imageLength);
						this.handlePayload(newToken, payload);
						if (group === false) matchedTokensIndex = this.addToken(matchedTokens, matchedTokensIndex, newToken);
						else groups[group].push(newToken);
					}
					text = this.chopInput(text, imageLength);
					offset = offset + imageLength;
					column = this.computeNewColumn(column, imageLength);
					if (trackLines === true && currConfig.canLineTerminator === true) {
						var numOfLTsInMatch = 0;
						var foundTerminator = void 0;
						var lastLTEndOffset = void 0;
						lineTerminatorPattern.lastIndex = 0;
						do {
							foundTerminator = lineTerminatorPattern.test(matchedImage);
							if (foundTerminator === true) {
								lastLTEndOffset = lineTerminatorPattern.lastIndex - 1;
								numOfLTsInMatch++;
							}
						} while (foundTerminator === true);
						if (numOfLTsInMatch !== 0) {
							line = line + numOfLTsInMatch;
							column = imageLength - lastLTEndOffset;
							this.updateTokenEndLineColumnLocation(newToken, group, lastLTEndOffset, numOfLTsInMatch, line, column, imageLength);
						}
					}
					this.handleModes(currConfig, pop_mode, push_mode, newToken);
				} else {
					var errorStartOffset = offset;
					var errorLine = line;
					var errorColumn = column;
					var foundResyncPoint = false;
					while (!foundResyncPoint && offset < orgLength) {
						orgText.charCodeAt(offset);
						text = this.chopInput(text, 1);
						offset++;
						for (j = 0; j < currModePatternsLength; j++) {
							var currConfig_1 = patternIdxToConfig[j];
							var currPattern = currConfig_1.pattern;
							var singleCharCode = currConfig_1.short;
							if (singleCharCode !== false) {
								if (orgText.charCodeAt(offset) === singleCharCode) foundResyncPoint = true;
							} else if (currConfig_1.isCustom === true) foundResyncPoint = currPattern.exec(orgText, offset, matchedTokens, groups) !== null;
							else {
								this.updateLastIndex(currPattern, offset);
								foundResyncPoint = currPattern.exec(text) !== null;
							}
							if (foundResyncPoint === true) break;
						}
					}
					errLength = offset - errorStartOffset;
					msg = this.config.errorMessageProvider.buildUnexpectedCharactersMessage(orgText, errorStartOffset, errLength, errorLine, errorColumn);
					errors.push({
						offset: errorStartOffset,
						line: errorLine,
						column: errorColumn,
						length: errLength,
						message: msg
					});
				}
			}
			if (!this.hasCustom) matchedTokens.length = matchedTokensIndex;
			return {
				tokens: matchedTokens,
				groups,
				errors
			};
		};
		Lexer.prototype.handleModes = function(config, pop_mode, push_mode, newToken) {
			if (config.pop === true) {
				var pushMode = config.push;
				pop_mode(newToken);
				if (pushMode !== void 0) push_mode.call(this, pushMode);
			} else if (config.push !== void 0) push_mode.call(this, config.push);
		};
		Lexer.prototype.chopInput = function(text, length) {
			return text.substring(length);
		};
		Lexer.prototype.updateLastIndex = function(regExp, newLastIndex) {
			regExp.lastIndex = newLastIndex;
		};
		Lexer.prototype.updateTokenEndLineColumnLocation = function(newToken, group, lastLTIdx, numOfLTsInMatch, line, column, imageLength) {
			var lastCharIsLT, fixForEndingInLT;
			if (group !== void 0) {
				lastCharIsLT = lastLTIdx === imageLength - 1;
				fixForEndingInLT = lastCharIsLT ? -1 : 0;
				if (!(numOfLTsInMatch === 1 && lastCharIsLT === true)) {
					newToken.endLine = line + fixForEndingInLT;
					newToken.endColumn = column - 1 + -fixForEndingInLT;
				}
			}
		};
		Lexer.prototype.computeNewColumn = function(oldColumn, imageLength) {
			return oldColumn + imageLength;
		};
		/* istanbul ignore next - place holder */
		Lexer.prototype.createTokenInstance = function() {
			var args = [];
			for (var _i = 0; _i < arguments.length; _i++) args[_i] = arguments[_i];
			return null;
		};
		Lexer.prototype.createOffsetOnlyToken = function(image, startOffset, tokenTypeIdx, tokenType) {
			return {
				image,
				startOffset,
				tokenTypeIdx,
				tokenType
			};
		};
		Lexer.prototype.createStartOnlyToken = function(image, startOffset, tokenTypeIdx, tokenType, startLine, startColumn) {
			return {
				image,
				startOffset,
				startLine,
				startColumn,
				tokenTypeIdx,
				tokenType
			};
		};
		Lexer.prototype.createFullToken = function(image, startOffset, tokenTypeIdx, tokenType, startLine, startColumn, imageLength) {
			return {
				image,
				startOffset,
				endOffset: startOffset + imageLength - 1,
				startLine,
				endLine: startLine,
				startColumn,
				endColumn: startColumn + imageLength - 1,
				tokenTypeIdx,
				tokenType
			};
		};
		/* istanbul ignore next - place holder */
		Lexer.prototype.addToken = function(tokenVector, index, tokenToAdd) {
			return 666;
		};
		Lexer.prototype.addTokenUsingPush = function(tokenVector, index, tokenToAdd) {
			tokenVector.push(tokenToAdd);
			return index;
		};
		Lexer.prototype.addTokenUsingMemberAccess = function(tokenVector, index, tokenToAdd) {
			tokenVector[index] = tokenToAdd;
			index++;
			return index;
		};
		/* istanbul ignore next - place holder */
		Lexer.prototype.handlePayload = function(token, payload) {};
		Lexer.prototype.handlePayloadNoCustom = function(token, payload) {};
		Lexer.prototype.handlePayloadWithCustom = function(token, payload) {
			if (payload !== null) token.payload = payload;
		};
		/* istanbul ignore next - place holder to be replaced with chosen alternative at runtime */
		Lexer.prototype.match = function(pattern, text, offset) {
			return null;
		};
		Lexer.prototype.matchWithTest = function(pattern, text, offset) {
			if (pattern.test(text) === true) return text.substring(offset, pattern.lastIndex);
			return null;
		};
		Lexer.prototype.matchWithExec = function(pattern, text) {
			var regExpArray = pattern.exec(text);
			return regExpArray !== null ? regExpArray[0] : regExpArray;
		};
		Lexer.prototype.TRACE_INIT = function(phaseDesc, phaseImpl) {
			if (this.traceInitPerf === true) {
				this.traceInitIndent++;
				var indent = new Array(this.traceInitIndent + 1).join("	");
				if (this.traceInitIndent < this.traceInitMaxIdent) console.log(indent + "--> <" + phaseDesc + ">");
				var _a = timer(phaseImpl), time = _a.time, value = _a.value;
				/* istanbul ignore next - Difficult to reproduce specific performance behavior (>10ms) in tests */
				var traceMethod = time > 10 ? console.warn : console.log;
				if (this.traceInitIndent < this.traceInitMaxIdent) traceMethod(indent + "<-- <" + phaseDesc + "> time: " + time + "ms");
				this.traceInitIndent--;
				return value;
			} else return phaseImpl();
		};
		Lexer.SKIPPED = "This marks a skipped Token pattern, this means each token identified by it willbe consumed and then thrown into oblivion, this can be used to for example to completely ignore whitespace.";
		Lexer.NA = /NOT_APPLICABLE/;
		return Lexer;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/scan/tokens_public.js
function tokenLabel(tokType) {
	if (hasTokenLabel(tokType)) return tokType.LABEL;
	else return tokType.name;
}
function tokenName(tokType) {
	return tokType.name;
}
function hasTokenLabel(obj) {
	return isString(obj.LABEL) && obj.LABEL !== "";
}
function createToken(config) {
	return createTokenInternal(config);
}
function createTokenInternal(config) {
	var pattern = config.pattern;
	var tokenType = {};
	tokenType.name = config.name;
	if (!isUndefined(pattern)) tokenType.PATTERN = pattern;
	if (has(config, PARENT)) throw "The parent property is no longer supported.\nSee: https://github.com/chevrotain/chevrotain/issues/564#issuecomment-349062346 for details.";
	if (has(config, CATEGORIES)) tokenType.CATEGORIES = config[CATEGORIES];
	augmentTokenTypes([tokenType]);
	if (has(config, LABEL)) tokenType.LABEL = config[LABEL];
	if (has(config, GROUP)) tokenType.GROUP = config[GROUP];
	if (has(config, POP_MODE)) tokenType.POP_MODE = config[POP_MODE];
	if (has(config, PUSH_MODE)) tokenType.PUSH_MODE = config[PUSH_MODE];
	if (has(config, LONGER_ALT)) tokenType.LONGER_ALT = config[LONGER_ALT];
	if (has(config, LINE_BREAKS)) tokenType.LINE_BREAKS = config[LINE_BREAKS];
	if (has(config, START_CHARS_HINT)) tokenType.START_CHARS_HINT = config[START_CHARS_HINT];
	return tokenType;
}
function createTokenInstance(tokType, image, startOffset, endOffset, startLine, endLine, startColumn, endColumn) {
	return {
		image,
		startOffset,
		endOffset,
		startLine,
		endLine,
		startColumn,
		endColumn,
		tokenTypeIdx: tokType.tokenTypeIdx,
		tokenType: tokType
	};
}
function tokenMatcher(token, tokType) {
	return tokenStructuredMatcher(token, tokType);
}
var PARENT, CATEGORIES, LABEL, GROUP, PUSH_MODE, POP_MODE, LONGER_ALT, LINE_BREAKS, START_CHARS_HINT, EOF;
var init_tokens_public = __esmMin((() => {
	init_utils();
	init_lexer_public();
	init_tokens();
	PARENT = "parent";
	CATEGORIES = "categories";
	LABEL = "label";
	GROUP = "group";
	PUSH_MODE = "push_mode";
	POP_MODE = "pop_mode";
	LONGER_ALT = "longer_alt";
	LINE_BREAKS = "line_breaks";
	START_CHARS_HINT = "start_chars_hint";
	EOF = createToken({
		name: "EOF",
		pattern: Lexer.NA
	});
	augmentTokenTypes([EOF]);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/gast/gast_public.js
function serializeGrammar(topRules) {
	return map(topRules, serializeProduction);
}
function serializeProduction(node) {
	function convertDefinition(definition) {
		return map(definition, serializeProduction);
	}
	/* istanbul ignore else */
	if (node instanceof NonTerminal) return {
		type: "NonTerminal",
		name: node.nonTerminalName,
		idx: node.idx
	};
	else if (node instanceof Alternative) return {
		type: "Alternative",
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof Option) return {
		type: "Option",
		idx: node.idx,
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof RepetitionMandatory) return {
		type: "RepetitionMandatory",
		idx: node.idx,
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof RepetitionMandatoryWithSeparator) return {
		type: "RepetitionMandatoryWithSeparator",
		idx: node.idx,
		separator: serializeProduction(new Terminal({ terminalType: node.separator })),
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof RepetitionWithSeparator) return {
		type: "RepetitionWithSeparator",
		idx: node.idx,
		separator: serializeProduction(new Terminal({ terminalType: node.separator })),
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof Repetition) return {
		type: "Repetition",
		idx: node.idx,
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof Alternation) return {
		type: "Alternation",
		idx: node.idx,
		definition: convertDefinition(node.definition)
	};
	else if (node instanceof Terminal) {
		var serializedTerminal = {
			type: "Terminal",
			name: node.terminalType.name,
			label: tokenLabel(node.terminalType),
			idx: node.idx
		};
		var pattern = node.terminalType.PATTERN;
		if (node.terminalType.PATTERN) serializedTerminal.pattern = isRegExp(pattern) ? pattern.source : pattern;
		return serializedTerminal;
	} else if (node instanceof Rule) return {
		type: "Rule",
		name: node.name,
		orgText: node.orgText,
		definition: convertDefinition(node.definition)
	};
	else throw Error("non exhaustive match");
}
var __extends$8, AbstractProduction, NonTerminal, Rule, Alternative, Option, RepetitionMandatory, RepetitionMandatoryWithSeparator, Repetition, RepetitionWithSeparator, Alternation, Terminal;
var init_gast_public = __esmMin((() => {
	init_utils();
	init_tokens_public();
	__extends$8 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	AbstractProduction = function() {
		function AbstractProduction(_definition) {
			this._definition = _definition;
		}
		Object.defineProperty(AbstractProduction.prototype, "definition", {
			get: function() {
				return this._definition;
			},
			set: function(value) {
				this._definition = value;
			},
			enumerable: false,
			configurable: true
		});
		AbstractProduction.prototype.accept = function(visitor) {
			visitor.visit(this);
			forEach(this.definition, function(prod) {
				prod.accept(visitor);
			});
		};
		return AbstractProduction;
	}();
	NonTerminal = function(_super) {
		__extends$8(NonTerminal, _super);
		function NonTerminal(options) {
			var _this = _super.call(this, []) || this;
			_this.idx = 1;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		Object.defineProperty(NonTerminal.prototype, "definition", {
			get: function() {
				if (this.referencedRule !== void 0) return this.referencedRule.definition;
				return [];
			},
			set: function(definition) {},
			enumerable: false,
			configurable: true
		});
		NonTerminal.prototype.accept = function(visitor) {
			visitor.visit(this);
		};
		return NonTerminal;
	}(AbstractProduction);
	Rule = function(_super) {
		__extends$8(Rule, _super);
		function Rule(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.orgText = "";
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return Rule;
	}(AbstractProduction);
	Alternative = function(_super) {
		__extends$8(Alternative, _super);
		function Alternative(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.ignoreAmbiguities = false;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return Alternative;
	}(AbstractProduction);
	Option = function(_super) {
		__extends$8(Option, _super);
		function Option(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.idx = 1;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return Option;
	}(AbstractProduction);
	RepetitionMandatory = function(_super) {
		__extends$8(RepetitionMandatory, _super);
		function RepetitionMandatory(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.idx = 1;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return RepetitionMandatory;
	}(AbstractProduction);
	RepetitionMandatoryWithSeparator = function(_super) {
		__extends$8(RepetitionMandatoryWithSeparator, _super);
		function RepetitionMandatoryWithSeparator(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.idx = 1;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return RepetitionMandatoryWithSeparator;
	}(AbstractProduction);
	Repetition = function(_super) {
		__extends$8(Repetition, _super);
		function Repetition(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.idx = 1;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return Repetition;
	}(AbstractProduction);
	RepetitionWithSeparator = function(_super) {
		__extends$8(RepetitionWithSeparator, _super);
		function RepetitionWithSeparator(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.idx = 1;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		return RepetitionWithSeparator;
	}(AbstractProduction);
	Alternation = function(_super) {
		__extends$8(Alternation, _super);
		function Alternation(options) {
			var _this = _super.call(this, options.definition) || this;
			_this.idx = 1;
			_this.ignoreAmbiguities = false;
			_this.hasPredicates = false;
			assign(_this, pick(options, function(v) {
				return v !== void 0;
			}));
			return _this;
		}
		Object.defineProperty(Alternation.prototype, "definition", {
			get: function() {
				return this._definition;
			},
			set: function(value) {
				this._definition = value;
			},
			enumerable: false,
			configurable: true
		});
		return Alternation;
	}(AbstractProduction);
	Terminal = function() {
		function Terminal(options) {
			this.idx = 1;
			assign(this, pick(options, function(v) {
				return v !== void 0;
			}));
		}
		Terminal.prototype.accept = function(visitor) {
			visitor.visit(this);
		};
		return Terminal;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/rest.js
function restForRepetitionWithSeparator(repSepProd, currRest, prevRest) {
	return [new Option({ definition: [new Terminal({ terminalType: repSepProd.separator })].concat(repSepProd.definition) })].concat(currRest, prevRest);
}
var RestWalker;
var init_rest = __esmMin((() => {
	init_utils();
	init_gast_public();
	RestWalker = function() {
		function RestWalker() {}
		RestWalker.prototype.walk = function(prod, prevRest) {
			var _this = this;
			if (prevRest === void 0) prevRest = [];
			forEach(prod.definition, function(subProd, index) {
				var currRest = drop(prod.definition, index + 1);
				/* istanbul ignore else */
				if (subProd instanceof NonTerminal) _this.walkProdRef(subProd, currRest, prevRest);
				else if (subProd instanceof Terminal) _this.walkTerminal(subProd, currRest, prevRest);
				else if (subProd instanceof Alternative) _this.walkFlat(subProd, currRest, prevRest);
				else if (subProd instanceof Option) _this.walkOption(subProd, currRest, prevRest);
				else if (subProd instanceof RepetitionMandatory) _this.walkAtLeastOne(subProd, currRest, prevRest);
				else if (subProd instanceof RepetitionMandatoryWithSeparator) _this.walkAtLeastOneSep(subProd, currRest, prevRest);
				else if (subProd instanceof RepetitionWithSeparator) _this.walkManySep(subProd, currRest, prevRest);
				else if (subProd instanceof Repetition) _this.walkMany(subProd, currRest, prevRest);
				else if (subProd instanceof Alternation) _this.walkOr(subProd, currRest, prevRest);
				else throw Error("non exhaustive match");
			});
		};
		RestWalker.prototype.walkTerminal = function(terminal, currRest, prevRest) {};
		RestWalker.prototype.walkProdRef = function(refProd, currRest, prevRest) {};
		RestWalker.prototype.walkFlat = function(flatProd, currRest, prevRest) {
			var fullOrRest = currRest.concat(prevRest);
			this.walk(flatProd, fullOrRest);
		};
		RestWalker.prototype.walkOption = function(optionProd, currRest, prevRest) {
			var fullOrRest = currRest.concat(prevRest);
			this.walk(optionProd, fullOrRest);
		};
		RestWalker.prototype.walkAtLeastOne = function(atLeastOneProd, currRest, prevRest) {
			var fullAtLeastOneRest = [new Option({ definition: atLeastOneProd.definition })].concat(currRest, prevRest);
			this.walk(atLeastOneProd, fullAtLeastOneRest);
		};
		RestWalker.prototype.walkAtLeastOneSep = function(atLeastOneSepProd, currRest, prevRest) {
			var fullAtLeastOneSepRest = restForRepetitionWithSeparator(atLeastOneSepProd, currRest, prevRest);
			this.walk(atLeastOneSepProd, fullAtLeastOneSepRest);
		};
		RestWalker.prototype.walkMany = function(manyProd, currRest, prevRest) {
			var fullManyRest = [new Option({ definition: manyProd.definition })].concat(currRest, prevRest);
			this.walk(manyProd, fullManyRest);
		};
		RestWalker.prototype.walkManySep = function(manySepProd, currRest, prevRest) {
			var fullManySepRest = restForRepetitionWithSeparator(manySepProd, currRest, prevRest);
			this.walk(manySepProd, fullManySepRest);
		};
		RestWalker.prototype.walkOr = function(orProd, currRest, prevRest) {
			var _this = this;
			var fullOrRest = currRest.concat(prevRest);
			forEach(orProd.definition, function(alt) {
				var prodWrapper = new Alternative({ definition: [alt] });
				_this.walk(prodWrapper, fullOrRest);
			});
		};
		return RestWalker;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/gast/gast_visitor_public.js
var GAstVisitor;
var init_gast_visitor_public = __esmMin((() => {
	init_gast_public();
	GAstVisitor = function() {
		function GAstVisitor() {}
		GAstVisitor.prototype.visit = function(node) {
			var nodeAny = node;
			switch (nodeAny.constructor) {
				case NonTerminal: return this.visitNonTerminal(nodeAny);
				case Alternative: return this.visitAlternative(nodeAny);
				case Option: return this.visitOption(nodeAny);
				case RepetitionMandatory: return this.visitRepetitionMandatory(nodeAny);
				case RepetitionMandatoryWithSeparator: return this.visitRepetitionMandatoryWithSeparator(nodeAny);
				case RepetitionWithSeparator: return this.visitRepetitionWithSeparator(nodeAny);
				case Repetition: return this.visitRepetition(nodeAny);
				case Alternation: return this.visitAlternation(nodeAny);
				case Terminal: return this.visitTerminal(nodeAny);
				case Rule: return this.visitRule(nodeAny);
				/* istanbul ignore next */
				default: throw Error("non exhaustive match");
			}
		};
		GAstVisitor.prototype.visitNonTerminal = function(node) {};
		GAstVisitor.prototype.visitAlternative = function(node) {};
		GAstVisitor.prototype.visitOption = function(node) {};
		GAstVisitor.prototype.visitRepetition = function(node) {};
		GAstVisitor.prototype.visitRepetitionMandatory = function(node) {};
		GAstVisitor.prototype.visitRepetitionMandatoryWithSeparator = function(node) {};
		GAstVisitor.prototype.visitRepetitionWithSeparator = function(node) {};
		GAstVisitor.prototype.visitAlternation = function(node) {};
		GAstVisitor.prototype.visitTerminal = function(node) {};
		GAstVisitor.prototype.visitRule = function(node) {};
		return GAstVisitor;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/gast/gast.js
function isSequenceProd(prod) {
	return prod instanceof Alternative || prod instanceof Option || prod instanceof Repetition || prod instanceof RepetitionMandatory || prod instanceof RepetitionMandatoryWithSeparator || prod instanceof RepetitionWithSeparator || prod instanceof Terminal || prod instanceof Rule;
}
function isOptionalProd(prod, alreadyVisited) {
	if (alreadyVisited === void 0) alreadyVisited = [];
	if (prod instanceof Option || prod instanceof Repetition || prod instanceof RepetitionWithSeparator) return true;
	if (prod instanceof Alternation) return some(prod.definition, function(subProd) {
		return isOptionalProd(subProd, alreadyVisited);
	});
	else if (prod instanceof NonTerminal && contains(alreadyVisited, prod)) return false;
	else if (prod instanceof AbstractProduction) {
		if (prod instanceof NonTerminal) alreadyVisited.push(prod);
		return every(prod.definition, function(subProd) {
			return isOptionalProd(subProd, alreadyVisited);
		});
	} else return false;
}
function isBranchingProd(prod) {
	return prod instanceof Alternation;
}
function getProductionDslName(prod) {
	/* istanbul ignore else */
	if (prod instanceof NonTerminal) return "SUBRULE";
	else if (prod instanceof Option) return "OPTION";
	else if (prod instanceof Alternation) return "OR";
	else if (prod instanceof RepetitionMandatory) return "AT_LEAST_ONE";
	else if (prod instanceof RepetitionMandatoryWithSeparator) return "AT_LEAST_ONE_SEP";
	else if (prod instanceof RepetitionWithSeparator) return "MANY_SEP";
	else if (prod instanceof Repetition) return "MANY";
	else if (prod instanceof Terminal) return "CONSUME";
	else throw Error("non exhaustive match");
}
function collectMethods(rule) {
	collectorVisitor.reset();
	rule.accept(collectorVisitor);
	var dslMethods = collectorVisitor.dslMethods;
	collectorVisitor.reset();
	return dslMethods;
}
var __extends$7, DslMethodsCollectorVisitor, collectorVisitor;
var init_gast = __esmMin((() => {
	init_utils();
	init_gast_public();
	init_gast_visitor_public();
	__extends$7 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	DslMethodsCollectorVisitor = function(_super) {
		__extends$7(DslMethodsCollectorVisitor, _super);
		function DslMethodsCollectorVisitor() {
			var _this = _super !== null && _super.apply(this, arguments) || this;
			_this.separator = "-";
			_this.dslMethods = {
				option: [],
				alternation: [],
				repetition: [],
				repetitionWithSeparator: [],
				repetitionMandatory: [],
				repetitionMandatoryWithSeparator: []
			};
			return _this;
		}
		DslMethodsCollectorVisitor.prototype.reset = function() {
			this.dslMethods = {
				option: [],
				alternation: [],
				repetition: [],
				repetitionWithSeparator: [],
				repetitionMandatory: [],
				repetitionMandatoryWithSeparator: []
			};
		};
		DslMethodsCollectorVisitor.prototype.visitTerminal = function(terminal) {
			var key = terminal.terminalType.name + this.separator + "Terminal";
			if (!has(this.dslMethods, key)) this.dslMethods[key] = [];
			this.dslMethods[key].push(terminal);
		};
		DslMethodsCollectorVisitor.prototype.visitNonTerminal = function(subrule) {
			var key = subrule.nonTerminalName + this.separator + "Terminal";
			if (!has(this.dslMethods, key)) this.dslMethods[key] = [];
			this.dslMethods[key].push(subrule);
		};
		DslMethodsCollectorVisitor.prototype.visitOption = function(option) {
			this.dslMethods.option.push(option);
		};
		DslMethodsCollectorVisitor.prototype.visitRepetitionWithSeparator = function(manySep) {
			this.dslMethods.repetitionWithSeparator.push(manySep);
		};
		DslMethodsCollectorVisitor.prototype.visitRepetitionMandatory = function(atLeastOne) {
			this.dslMethods.repetitionMandatory.push(atLeastOne);
		};
		DslMethodsCollectorVisitor.prototype.visitRepetitionMandatoryWithSeparator = function(atLeastOneSep) {
			this.dslMethods.repetitionMandatoryWithSeparator.push(atLeastOneSep);
		};
		DslMethodsCollectorVisitor.prototype.visitRepetition = function(many) {
			this.dslMethods.repetition.push(many);
		};
		DslMethodsCollectorVisitor.prototype.visitAlternation = function(or) {
			this.dslMethods.alternation.push(or);
		};
		return DslMethodsCollectorVisitor;
	}(GAstVisitor);
	collectorVisitor = new DslMethodsCollectorVisitor();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/first.js
function first(prod) {
	/* istanbul ignore else */
	if (prod instanceof NonTerminal) return first(prod.referencedRule);
	else if (prod instanceof Terminal) return firstForTerminal(prod);
	else if (isSequenceProd(prod)) return firstForSequence(prod);
	else if (isBranchingProd(prod)) return firstForBranching(prod);
	else throw Error("non exhaustive match");
}
function firstForSequence(prod) {
	var firstSet = [];
	var seq = prod.definition;
	var nextSubProdIdx = 0;
	var hasInnerProdsRemaining = seq.length > nextSubProdIdx;
	var currSubProd;
	var isLastInnerProdOptional = true;
	while (hasInnerProdsRemaining && isLastInnerProdOptional) {
		currSubProd = seq[nextSubProdIdx];
		isLastInnerProdOptional = isOptionalProd(currSubProd);
		firstSet = firstSet.concat(first(currSubProd));
		nextSubProdIdx = nextSubProdIdx + 1;
		hasInnerProdsRemaining = seq.length > nextSubProdIdx;
	}
	return uniq(firstSet);
}
function firstForBranching(prod) {
	return uniq(flatten(map(prod.definition, function(innerProd) {
		return first(innerProd);
	})));
}
function firstForTerminal(terminal) {
	return [terminal.terminalType];
}
var init_first = __esmMin((() => {
	init_utils();
	init_gast_public();
	init_gast();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/constants.js
var IN;
var init_constants = __esmMin((() => {
	IN = "_~IN~_";
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/follow.js
function computeAllProdsFollows(topProductions) {
	var reSyncFollows = {};
	forEach(topProductions, function(topProd) {
		assign(reSyncFollows, new ResyncFollowsWalker(topProd).startWalking());
	});
	return reSyncFollows;
}
function buildBetweenProdsFollowPrefix(inner, occurenceInParent) {
	return inner.name + occurenceInParent + IN;
}
var __extends$6, ResyncFollowsWalker;
var init_follow = __esmMin((() => {
	init_rest();
	init_first();
	init_utils();
	init_constants();
	init_gast_public();
	__extends$6 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	ResyncFollowsWalker = function(_super) {
		__extends$6(ResyncFollowsWalker, _super);
		function ResyncFollowsWalker(topProd) {
			var _this = _super.call(this) || this;
			_this.topProd = topProd;
			_this.follows = {};
			return _this;
		}
		ResyncFollowsWalker.prototype.startWalking = function() {
			this.walk(this.topProd);
			return this.follows;
		};
		ResyncFollowsWalker.prototype.walkTerminal = function(terminal, currRest, prevRest) {};
		ResyncFollowsWalker.prototype.walkProdRef = function(refProd, currRest, prevRest) {
			var followName = buildBetweenProdsFollowPrefix(refProd.referencedRule, refProd.idx) + this.topProd.name;
			var fullRest = currRest.concat(prevRest);
			var t_in_topProd_follows = first(new Alternative({ definition: fullRest }));
			this.follows[followName] = t_in_topProd_follows;
		};
		return ResyncFollowsWalker;
	}(RestWalker);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/errors_public.js
var defaultParserErrorProvider, defaultGrammarResolverErrorProvider, defaultGrammarValidatorErrorProvider;
var init_errors_public = __esmMin((() => {
	init_tokens_public();
	init_utils();
	init_gast_public();
	init_gast();
	defaultParserErrorProvider = {
		buildMismatchTokenMessage: function(_a) {
			var expected = _a.expected, actual = _a.actual;
			_a.previous;
			_a.ruleName;
			return "Expecting " + (hasTokenLabel(expected) ? "--> " + tokenLabel(expected) + " <--" : "token of type --> " + expected.name + " <--") + " but found --> '" + actual.image + "' <--";
		},
		buildNotAllInputParsedMessage: function(_a) {
			var firstRedundant = _a.firstRedundant;
			_a.ruleName;
			return "Redundant input, expecting EOF but found: " + firstRedundant.image;
		},
		buildNoViableAltMessage: function(_a) {
			var expectedPathsPerAlt = _a.expectedPathsPerAlt, actual = _a.actual;
			_a.previous;
			var customUserDescription = _a.customUserDescription;
			_a.ruleName;
			var errPrefix = "Expecting: ";
			var errSuffix = "\nbut found: '" + first$1(actual).image + "'";
			if (customUserDescription) return errPrefix + customUserDescription + errSuffix;
			else return errPrefix + ("one of these possible Token sequences:\n" + map(map(reduce(expectedPathsPerAlt, function(result, currAltPaths) {
				return result.concat(currAltPaths);
			}, []), function(currPath) {
				return "[" + map(currPath, function(currTokenType) {
					return tokenLabel(currTokenType);
				}).join(", ") + "]";
			}), function(itemMsg, idx) {
				return "  " + (idx + 1) + ". " + itemMsg;
			}).join("\n")) + errSuffix;
		},
		buildEarlyExitMessage: function(_a) {
			var expectedIterationPaths = _a.expectedIterationPaths, actual = _a.actual, customUserDescription = _a.customUserDescription;
			_a.ruleName;
			var errPrefix = "Expecting: ";
			var errSuffix = "\nbut found: '" + first$1(actual).image + "'";
			if (customUserDescription) return errPrefix + customUserDescription + errSuffix;
			else return errPrefix + ("expecting at least one iteration which starts with one of these possible Token sequences::\n  " + ("<" + map(expectedIterationPaths, function(currPath) {
				return "[" + map(currPath, function(currTokenType) {
					return tokenLabel(currTokenType);
				}).join(",") + "]";
			}).join(" ,") + ">")) + errSuffix;
		}
	};
	Object.freeze(defaultParserErrorProvider);
	defaultGrammarResolverErrorProvider = { buildRuleNotFoundError: function(topLevelRule, undefinedRule) {
		return "Invalid grammar, reference to a rule which is not defined: ->" + undefinedRule.nonTerminalName + "<-\ninside top level rule: ->" + topLevelRule.name + "<-";
	} };
	defaultGrammarValidatorErrorProvider = {
		buildDuplicateFoundError: function(topLevelRule, duplicateProds) {
			function getExtraProductionArgument(prod) {
				if (prod instanceof Terminal) return prod.terminalType.name;
				else if (prod instanceof NonTerminal) return prod.nonTerminalName;
				else return "";
			}
			var topLevelName = topLevelRule.name;
			var duplicateProd = first$1(duplicateProds);
			var index = duplicateProd.idx;
			var dslName = getProductionDslName(duplicateProd);
			var extraArgument = getExtraProductionArgument(duplicateProd);
			var hasExplicitIndex = index > 0;
			var msg = "->" + dslName + (hasExplicitIndex ? index : "") + "<- " + (extraArgument ? "with argument: ->" + extraArgument + "<-" : "") + "\n                  appears more than once (" + duplicateProds.length + " times) in the top level rule: ->" + topLevelName + "<-.                  \n                  For further details see: https://chevrotain.io/docs/FAQ.html#NUMERICAL_SUFFIXES \n                  ";
			msg = msg.replace(/[ \t]+/g, " ");
			msg = msg.replace(/\s\s+/g, "\n");
			return msg;
		},
		buildNamespaceConflictError: function(rule) {
			return "Namespace conflict found in grammar.\n" + ("The grammar has both a Terminal(Token) and a Non-Terminal(Rule) named: <" + rule.name + ">.\n") + "To resolve this make sure each Terminal and Non-Terminal names are unique\nThis is easy to accomplish by using the convention that Terminal names start with an uppercase letter\nand Non-Terminal names start with a lower case letter.";
		},
		buildAlternationPrefixAmbiguityError: function(options) {
			var pathMsg = map(options.prefixPath, function(currTok) {
				return tokenLabel(currTok);
			}).join(", ");
			var occurrence = options.alternation.idx === 0 ? "" : options.alternation.idx;
			return "Ambiguous alternatives: <" + options.ambiguityIndices.join(" ,") + "> due to common lookahead prefix\n" + ("in <OR" + occurrence + "> inside <" + options.topLevelRule.name + "> Rule,\n") + ("<" + pathMsg + "> may appears as a prefix path in all these alternatives.\n") + "See: https://chevrotain.io/docs/guide/resolving_grammar_errors.html#COMMON_PREFIX\nFor Further details.";
		},
		buildAlternationAmbiguityError: function(options) {
			var pathMsg = map(options.prefixPath, function(currtok) {
				return tokenLabel(currtok);
			}).join(", ");
			var occurrence = options.alternation.idx === 0 ? "" : options.alternation.idx;
			var currMessage = "Ambiguous Alternatives Detected: <" + options.ambiguityIndices.join(" ,") + "> in <OR" + occurrence + ">" + (" inside <" + options.topLevelRule.name + "> Rule,\n") + ("<" + pathMsg + "> may appears as a prefix path in all these alternatives.\n");
			currMessage = currMessage + "See: https://chevrotain.io/docs/guide/resolving_grammar_errors.html#AMBIGUOUS_ALTERNATIVES\nFor Further details.";
			return currMessage;
		},
		buildEmptyRepetitionError: function(options) {
			var dslName = getProductionDslName(options.repetition);
			if (options.repetition.idx !== 0) dslName += options.repetition.idx;
			return "The repetition <" + dslName + "> within Rule <" + options.topLevelRule.name + "> can never consume any tokens.\nThis could lead to an infinite loop.";
		},
		buildTokenNameError: function(options) {
			/* istanbul ignore next */
			return "deprecated";
		},
		buildEmptyAlternationError: function(options) {
			return "Ambiguous empty alternative: <" + (options.emptyChoiceIdx + 1) + ">" + (" in <OR" + options.alternation.idx + "> inside <" + options.topLevelRule.name + "> Rule.\n") + "Only the last alternative may be an empty alternative.";
		},
		buildTooManyAlternativesError: function(options) {
			return "An Alternation cannot have more than 256 alternatives:\n" + ("<OR" + options.alternation.idx + "> inside <" + options.topLevelRule.name + "> Rule.\n has " + (options.alternation.definition.length + 1) + " alternatives.");
		},
		buildLeftRecursionError: function(options) {
			var ruleName = options.topLevelRule.name;
			var pathNames = map(options.leftRecursionPath, function(currRule) {
				return currRule.name;
			});
			var leftRecursivePath = ruleName + " --> " + pathNames.concat([ruleName]).join(" --> ");
			return "Left Recursion found in grammar.\n" + ("rule: <" + ruleName + "> can be invoked from itself (directly or indirectly)\n") + ("without consuming any Tokens. The grammar path that causes this is: \n " + leftRecursivePath + "\n") + " To fix this refactor your grammar to remove the left recursion.\nsee: https://en.wikipedia.org/wiki/LL_parser#Left_Factoring.";
		},
		buildInvalidRuleNameError: function(options) {
			/* istanbul ignore next */
			return "deprecated";
		},
		buildDuplicateRuleNameError: function(options) {
			var ruleName;
			if (options.topLevelRule instanceof Rule) ruleName = options.topLevelRule.name;
			else ruleName = options.topLevelRule;
			return "Duplicate definition, rule: ->" + ruleName + "<- is already defined in the grammar: ->" + options.grammarName + "<-";
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/resolver.js
function resolveGrammar$1(topLevels, errMsgProvider) {
	var refResolver = new GastRefResolverVisitor(topLevels, errMsgProvider);
	refResolver.resolveRefs();
	return refResolver.errors;
}
var __extends$5, GastRefResolverVisitor;
var init_resolver = __esmMin((() => {
	init_parser();
	init_utils();
	init_gast_visitor_public();
	__extends$5 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	GastRefResolverVisitor = function(_super) {
		__extends$5(GastRefResolverVisitor, _super);
		function GastRefResolverVisitor(nameToTopRule, errMsgProvider) {
			var _this = _super.call(this) || this;
			_this.nameToTopRule = nameToTopRule;
			_this.errMsgProvider = errMsgProvider;
			_this.errors = [];
			return _this;
		}
		GastRefResolverVisitor.prototype.resolveRefs = function() {
			var _this = this;
			forEach(values(this.nameToTopRule), function(prod) {
				_this.currTopLevel = prod;
				prod.accept(_this);
			});
		};
		GastRefResolverVisitor.prototype.visitNonTerminal = function(node) {
			var ref = this.nameToTopRule[node.nonTerminalName];
			if (!ref) {
				var msg = this.errMsgProvider.buildRuleNotFoundError(this.currTopLevel, node);
				this.errors.push({
					message: msg,
					type: ParserDefinitionErrorType.UNRESOLVED_SUBRULE_REF,
					ruleName: this.currTopLevel.name,
					unresolvedRefName: node.nonTerminalName
				});
			} else node.referencedRule = ref;
		};
		return GastRefResolverVisitor;
	}(GAstVisitor);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/interpreter.js
function possiblePathsFrom(targetDef, maxLength, currPath) {
	if (currPath === void 0) currPath = [];
	currPath = cloneArr(currPath);
	var result = [];
	var i = 0;
	function remainingPathWith(nextDef) {
		return nextDef.concat(drop(targetDef, i + 1));
	}
	function getAlternativesForProd(definition) {
		var alternatives = possiblePathsFrom(remainingPathWith(definition), maxLength, currPath);
		return result.concat(alternatives);
	}
	/**
	* Mandatory productions will halt the loop as the paths computed from their recursive calls will already contain the
	* following (rest) of the targetDef.
	*
	* For optional productions (Option/Repetition/...) the loop will continue to represent the paths that do not include the
	* the optional production.
	*/
	while (currPath.length < maxLength && i < targetDef.length) {
		var prod = targetDef[i];
		/* istanbul ignore else */
		if (prod instanceof Alternative) return getAlternativesForProd(prod.definition);
		else if (prod instanceof NonTerminal) return getAlternativesForProd(prod.definition);
		else if (prod instanceof Option) result = getAlternativesForProd(prod.definition);
		else if (prod instanceof RepetitionMandatory) {
			var newDef = prod.definition.concat([new Repetition({ definition: prod.definition })]);
			return getAlternativesForProd(newDef);
		} else if (prod instanceof RepetitionMandatoryWithSeparator) {
			var newDef = [new Alternative({ definition: prod.definition }), new Repetition({ definition: [new Terminal({ terminalType: prod.separator })].concat(prod.definition) })];
			return getAlternativesForProd(newDef);
		} else if (prod instanceof RepetitionWithSeparator) {
			var newDef = prod.definition.concat([new Repetition({ definition: [new Terminal({ terminalType: prod.separator })].concat(prod.definition) })]);
			result = getAlternativesForProd(newDef);
		} else if (prod instanceof Repetition) {
			var newDef = prod.definition.concat([new Repetition({ definition: prod.definition })]);
			result = getAlternativesForProd(newDef);
		} else if (prod instanceof Alternation) {
			forEach(prod.definition, function(currAlt) {
				if (isEmpty(currAlt.definition) === false) result = getAlternativesForProd(currAlt.definition);
			});
			return result;
		} else if (prod instanceof Terminal) currPath.push(prod.terminalType);
		else throw Error("non exhaustive match");
		i++;
	}
	result.push({
		partialPath: currPath,
		suffixDef: drop(targetDef, i)
	});
	return result;
}
function nextPossibleTokensAfter(initialDef, tokenVector, tokMatcher, maxLookAhead) {
	var EXIT_NON_TERMINAL = "EXIT_NONE_TERMINAL";
	var EXIT_NON_TERMINAL_ARR = [EXIT_NON_TERMINAL];
	var EXIT_ALTERNATIVE = "EXIT_ALTERNATIVE";
	var foundCompletePath = false;
	var tokenVectorLength = tokenVector.length;
	var minimalAlternativesIndex = tokenVectorLength - maxLookAhead - 1;
	var result = [];
	var possiblePaths = [];
	possiblePaths.push({
		idx: -1,
		def: initialDef,
		ruleStack: [],
		occurrenceStack: []
	});
	while (!isEmpty(possiblePaths)) {
		var currPath = possiblePaths.pop();
		if (currPath === EXIT_ALTERNATIVE) {
			if (foundCompletePath && last(possiblePaths).idx <= minimalAlternativesIndex) possiblePaths.pop();
			continue;
		}
		var currDef = currPath.def;
		var currIdx = currPath.idx;
		var currRuleStack = currPath.ruleStack;
		var currOccurrenceStack = currPath.occurrenceStack;
		if (isEmpty(currDef)) continue;
		var prod = currDef[0];
		/* istanbul ignore else */
		if (prod === EXIT_NON_TERMINAL) {
			var nextPath = {
				idx: currIdx,
				def: drop(currDef),
				ruleStack: dropRight(currRuleStack),
				occurrenceStack: dropRight(currOccurrenceStack)
			};
			possiblePaths.push(nextPath);
		} else if (prod instanceof Terminal) {
			/* istanbul ignore else */
			if (currIdx < tokenVectorLength - 1) {
				var nextIdx = currIdx + 1;
				var actualToken = tokenVector[nextIdx];
				if (tokMatcher(actualToken, prod.terminalType)) {
					var nextPath = {
						idx: nextIdx,
						def: drop(currDef),
						ruleStack: currRuleStack,
						occurrenceStack: currOccurrenceStack
					};
					possiblePaths.push(nextPath);
				}
			} else if (currIdx === tokenVectorLength - 1) {
				result.push({
					nextTokenType: prod.terminalType,
					nextTokenOccurrence: prod.idx,
					ruleStack: currRuleStack,
					occurrenceStack: currOccurrenceStack
				});
				foundCompletePath = true;
			} else throw Error("non exhaustive match");
		} else if (prod instanceof NonTerminal) {
			var newRuleStack = cloneArr(currRuleStack);
			newRuleStack.push(prod.nonTerminalName);
			var newOccurrenceStack = cloneArr(currOccurrenceStack);
			newOccurrenceStack.push(prod.idx);
			var nextPath = {
				idx: currIdx,
				def: prod.definition.concat(EXIT_NON_TERMINAL_ARR, drop(currDef)),
				ruleStack: newRuleStack,
				occurrenceStack: newOccurrenceStack
			};
			possiblePaths.push(nextPath);
		} else if (prod instanceof Option) {
			var nextPathWithout = {
				idx: currIdx,
				def: drop(currDef),
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPathWithout);
			possiblePaths.push(EXIT_ALTERNATIVE);
			var nextPathWith = {
				idx: currIdx,
				def: prod.definition.concat(drop(currDef)),
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPathWith);
		} else if (prod instanceof RepetitionMandatory) {
			var secondIteration = new Repetition({
				definition: prod.definition,
				idx: prod.idx
			});
			var nextDef = prod.definition.concat([secondIteration], drop(currDef));
			var nextPath = {
				idx: currIdx,
				def: nextDef,
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPath);
		} else if (prod instanceof RepetitionMandatoryWithSeparator) {
			var separatorGast = new Terminal({ terminalType: prod.separator });
			var secondIteration = new Repetition({
				definition: [separatorGast].concat(prod.definition),
				idx: prod.idx
			});
			var nextDef = prod.definition.concat([secondIteration], drop(currDef));
			var nextPath = {
				idx: currIdx,
				def: nextDef,
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPath);
		} else if (prod instanceof RepetitionWithSeparator) {
			var nextPathWithout = {
				idx: currIdx,
				def: drop(currDef),
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPathWithout);
			possiblePaths.push(EXIT_ALTERNATIVE);
			var separatorGast = new Terminal({ terminalType: prod.separator });
			var nthRepetition = new Repetition({
				definition: [separatorGast].concat(prod.definition),
				idx: prod.idx
			});
			var nextDef = prod.definition.concat([nthRepetition], drop(currDef));
			var nextPathWith = {
				idx: currIdx,
				def: nextDef,
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPathWith);
		} else if (prod instanceof Repetition) {
			var nextPathWithout = {
				idx: currIdx,
				def: drop(currDef),
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPathWithout);
			possiblePaths.push(EXIT_ALTERNATIVE);
			var nthRepetition = new Repetition({
				definition: prod.definition,
				idx: prod.idx
			});
			var nextDef = prod.definition.concat([nthRepetition], drop(currDef));
			var nextPathWith = {
				idx: currIdx,
				def: nextDef,
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(nextPathWith);
		} else if (prod instanceof Alternation) for (var i = prod.definition.length - 1; i >= 0; i--) {
			var currAltPath = {
				idx: currIdx,
				def: prod.definition[i].definition.concat(drop(currDef)),
				ruleStack: currRuleStack,
				occurrenceStack: currOccurrenceStack
			};
			possiblePaths.push(currAltPath);
			possiblePaths.push(EXIT_ALTERNATIVE);
		}
		else if (prod instanceof Alternative) possiblePaths.push({
			idx: currIdx,
			def: prod.definition.concat(drop(currDef)),
			ruleStack: currRuleStack,
			occurrenceStack: currOccurrenceStack
		});
		else if (prod instanceof Rule) possiblePaths.push(expandTopLevelRule(prod, currIdx, currRuleStack, currOccurrenceStack));
		else throw Error("non exhaustive match");
	}
	return result;
}
function expandTopLevelRule(topRule, currIdx, currRuleStack, currOccurrenceStack) {
	var newRuleStack = cloneArr(currRuleStack);
	newRuleStack.push(topRule.name);
	var newCurrOccurrenceStack = cloneArr(currOccurrenceStack);
	newCurrOccurrenceStack.push(1);
	return {
		idx: currIdx,
		def: topRule.definition,
		ruleStack: newRuleStack,
		occurrenceStack: newCurrOccurrenceStack
	};
}
var __extends$4, AbstractNextPossibleTokensWalker, NextAfterTokenWalker, AbstractNextTerminalAfterProductionWalker, NextTerminalAfterManyWalker, NextTerminalAfterManySepWalker, NextTerminalAfterAtLeastOneWalker, NextTerminalAfterAtLeastOneSepWalker;
var init_interpreter = __esmMin((() => {
	init_rest();
	init_utils();
	init_first();
	init_gast_public();
	__extends$4 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	AbstractNextPossibleTokensWalker = function(_super) {
		__extends$4(AbstractNextPossibleTokensWalker, _super);
		function AbstractNextPossibleTokensWalker(topProd, path) {
			var _this = _super.call(this) || this;
			_this.topProd = topProd;
			_this.path = path;
			_this.possibleTokTypes = [];
			_this.nextProductionName = "";
			_this.nextProductionOccurrence = 0;
			_this.found = false;
			_this.isAtEndOfPath = false;
			return _this;
		}
		AbstractNextPossibleTokensWalker.prototype.startWalking = function() {
			this.found = false;
			if (this.path.ruleStack[0] !== this.topProd.name) throw Error("The path does not start with the walker's top Rule!");
			this.ruleStack = cloneArr(this.path.ruleStack).reverse();
			this.occurrenceStack = cloneArr(this.path.occurrenceStack).reverse();
			this.ruleStack.pop();
			this.occurrenceStack.pop();
			this.updateExpectedNext();
			this.walk(this.topProd);
			return this.possibleTokTypes;
		};
		AbstractNextPossibleTokensWalker.prototype.walk = function(prod, prevRest) {
			if (prevRest === void 0) prevRest = [];
			if (!this.found) _super.prototype.walk.call(this, prod, prevRest);
		};
		AbstractNextPossibleTokensWalker.prototype.walkProdRef = function(refProd, currRest, prevRest) {
			if (refProd.referencedRule.name === this.nextProductionName && refProd.idx === this.nextProductionOccurrence) {
				var fullRest = currRest.concat(prevRest);
				this.updateExpectedNext();
				this.walk(refProd.referencedRule, fullRest);
			}
		};
		AbstractNextPossibleTokensWalker.prototype.updateExpectedNext = function() {
			if (isEmpty(this.ruleStack)) {
				this.nextProductionName = "";
				this.nextProductionOccurrence = 0;
				this.isAtEndOfPath = true;
			} else {
				this.nextProductionName = this.ruleStack.pop();
				this.nextProductionOccurrence = this.occurrenceStack.pop();
			}
		};
		return AbstractNextPossibleTokensWalker;
	}(RestWalker);
	NextAfterTokenWalker = function(_super) {
		__extends$4(NextAfterTokenWalker, _super);
		function NextAfterTokenWalker(topProd, path) {
			var _this = _super.call(this, topProd, path) || this;
			_this.path = path;
			_this.nextTerminalName = "";
			_this.nextTerminalOccurrence = 0;
			_this.nextTerminalName = _this.path.lastTok.name;
			_this.nextTerminalOccurrence = _this.path.lastTokOccurrence;
			return _this;
		}
		NextAfterTokenWalker.prototype.walkTerminal = function(terminal, currRest, prevRest) {
			if (this.isAtEndOfPath && terminal.terminalType.name === this.nextTerminalName && terminal.idx === this.nextTerminalOccurrence && !this.found) {
				var fullRest = currRest.concat(prevRest);
				var restProd = new Alternative({ definition: fullRest });
				this.possibleTokTypes = first(restProd);
				this.found = true;
			}
		};
		return NextAfterTokenWalker;
	}(AbstractNextPossibleTokensWalker);
	AbstractNextTerminalAfterProductionWalker = function(_super) {
		__extends$4(AbstractNextTerminalAfterProductionWalker, _super);
		function AbstractNextTerminalAfterProductionWalker(topRule, occurrence) {
			var _this = _super.call(this) || this;
			_this.topRule = topRule;
			_this.occurrence = occurrence;
			_this.result = {
				token: void 0,
				occurrence: void 0,
				isEndOfRule: void 0
			};
			return _this;
		}
		AbstractNextTerminalAfterProductionWalker.prototype.startWalking = function() {
			this.walk(this.topRule);
			return this.result;
		};
		return AbstractNextTerminalAfterProductionWalker;
	}(RestWalker);
	NextTerminalAfterManyWalker = function(_super) {
		__extends$4(NextTerminalAfterManyWalker, _super);
		function NextTerminalAfterManyWalker() {
			return _super !== null && _super.apply(this, arguments) || this;
		}
		NextTerminalAfterManyWalker.prototype.walkMany = function(manyProd, currRest, prevRest) {
			if (manyProd.idx === this.occurrence) {
				var firstAfterMany = first$1(currRest.concat(prevRest));
				this.result.isEndOfRule = firstAfterMany === void 0;
				if (firstAfterMany instanceof Terminal) {
					this.result.token = firstAfterMany.terminalType;
					this.result.occurrence = firstAfterMany.idx;
				}
			} else _super.prototype.walkMany.call(this, manyProd, currRest, prevRest);
		};
		return NextTerminalAfterManyWalker;
	}(AbstractNextTerminalAfterProductionWalker);
	NextTerminalAfterManySepWalker = function(_super) {
		__extends$4(NextTerminalAfterManySepWalker, _super);
		function NextTerminalAfterManySepWalker() {
			return _super !== null && _super.apply(this, arguments) || this;
		}
		NextTerminalAfterManySepWalker.prototype.walkManySep = function(manySepProd, currRest, prevRest) {
			if (manySepProd.idx === this.occurrence) {
				var firstAfterManySep = first$1(currRest.concat(prevRest));
				this.result.isEndOfRule = firstAfterManySep === void 0;
				if (firstAfterManySep instanceof Terminal) {
					this.result.token = firstAfterManySep.terminalType;
					this.result.occurrence = firstAfterManySep.idx;
				}
			} else _super.prototype.walkManySep.call(this, manySepProd, currRest, prevRest);
		};
		return NextTerminalAfterManySepWalker;
	}(AbstractNextTerminalAfterProductionWalker);
	NextTerminalAfterAtLeastOneWalker = function(_super) {
		__extends$4(NextTerminalAfterAtLeastOneWalker, _super);
		function NextTerminalAfterAtLeastOneWalker() {
			return _super !== null && _super.apply(this, arguments) || this;
		}
		NextTerminalAfterAtLeastOneWalker.prototype.walkAtLeastOne = function(atLeastOneProd, currRest, prevRest) {
			if (atLeastOneProd.idx === this.occurrence) {
				var firstAfterAtLeastOne = first$1(currRest.concat(prevRest));
				this.result.isEndOfRule = firstAfterAtLeastOne === void 0;
				if (firstAfterAtLeastOne instanceof Terminal) {
					this.result.token = firstAfterAtLeastOne.terminalType;
					this.result.occurrence = firstAfterAtLeastOne.idx;
				}
			} else _super.prototype.walkAtLeastOne.call(this, atLeastOneProd, currRest, prevRest);
		};
		return NextTerminalAfterAtLeastOneWalker;
	}(AbstractNextTerminalAfterProductionWalker);
	NextTerminalAfterAtLeastOneSepWalker = function(_super) {
		__extends$4(NextTerminalAfterAtLeastOneSepWalker, _super);
		function NextTerminalAfterAtLeastOneSepWalker() {
			return _super !== null && _super.apply(this, arguments) || this;
		}
		NextTerminalAfterAtLeastOneSepWalker.prototype.walkAtLeastOneSep = function(atleastOneSepProd, currRest, prevRest) {
			if (atleastOneSepProd.idx === this.occurrence) {
				var firstAfterfirstAfterAtLeastOneSep = first$1(currRest.concat(prevRest));
				this.result.isEndOfRule = firstAfterfirstAfterAtLeastOneSep === void 0;
				if (firstAfterfirstAfterAtLeastOneSep instanceof Terminal) {
					this.result.token = firstAfterfirstAfterAtLeastOneSep.terminalType;
					this.result.occurrence = firstAfterfirstAfterAtLeastOneSep.idx;
				}
			} else _super.prototype.walkAtLeastOneSep.call(this, atleastOneSepProd, currRest, prevRest);
		};
		return NextTerminalAfterAtLeastOneSepWalker;
	}(AbstractNextTerminalAfterProductionWalker);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/lookahead.js
function getProdType(prod) {
	/* istanbul ignore else */
	if (prod instanceof Option) return PROD_TYPE.OPTION;
	else if (prod instanceof Repetition) return PROD_TYPE.REPETITION;
	else if (prod instanceof RepetitionMandatory) return PROD_TYPE.REPETITION_MANDATORY;
	else if (prod instanceof RepetitionMandatoryWithSeparator) return PROD_TYPE.REPETITION_MANDATORY_WITH_SEPARATOR;
	else if (prod instanceof RepetitionWithSeparator) return PROD_TYPE.REPETITION_WITH_SEPARATOR;
	else if (prod instanceof Alternation) return PROD_TYPE.ALTERNATION;
	else throw Error("non exhaustive match");
}
function buildLookaheadFuncForOr(occurrence, ruleGrammar, maxLookahead, hasPredicates, dynamicTokensEnabled, laFuncBuilder) {
	var lookAheadPaths = getLookaheadPathsForOr(occurrence, ruleGrammar, maxLookahead);
	return laFuncBuilder(lookAheadPaths, hasPredicates, areTokenCategoriesNotUsed(lookAheadPaths) ? tokenStructuredMatcherNoCategories : tokenStructuredMatcher, dynamicTokensEnabled);
}
/**
*  When dealing with an Optional production (OPTION/MANY/2nd iteration of AT_LEAST_ONE/...) we need to compare
*  the lookahead "inside" the production and the lookahead immediately "after" it in the same top level rule (context free).
*
*  Example: given a production:
*  ABC(DE)?DF
*
*  The optional '(DE)?' should only be entered if we see 'DE'. a single Token 'D' is not sufficient to distinguish between the two
*  alternatives.
*
*  @returns A Lookahead function which will return true IFF the parser should parse the Optional production.
*/
function buildLookaheadFuncForOptionalProd(occurrence, ruleGrammar, k, dynamicTokensEnabled, prodType, lookaheadBuilder) {
	var lookAheadPaths = getLookaheadPathsForOptionalProd(occurrence, ruleGrammar, prodType, k);
	var tokenMatcher = areTokenCategoriesNotUsed(lookAheadPaths) ? tokenStructuredMatcherNoCategories : tokenStructuredMatcher;
	return lookaheadBuilder(lookAheadPaths[0], tokenMatcher, dynamicTokensEnabled);
}
function buildAlternativesLookAheadFunc(alts, hasPredicates, tokenMatcher, dynamicTokensEnabled) {
	var numOfAlts = alts.length;
	var areAllOneTokenLookahead = every(alts, function(currAlt) {
		return every(currAlt, function(currPath) {
			return currPath.length === 1;
		});
	});
	if (hasPredicates)
 /**
	* @returns {number} - The chosen alternative index
	*/
	return function(orAlts) {
		var predicates = map(orAlts, function(currAlt) {
			return currAlt.GATE;
		});
		for (var t = 0; t < numOfAlts; t++) {
			var currAlt = alts[t];
			var currNumOfPaths = currAlt.length;
			var currPredicate = predicates[t];
			if (currPredicate !== void 0 && currPredicate.call(this) === false) continue;
			nextPath: for (var j = 0; j < currNumOfPaths; j++) {
				var currPath = currAlt[j];
				var currPathLength = currPath.length;
				for (var i = 0; i < currPathLength; i++) if (tokenMatcher(this.LA(i + 1), currPath[i]) === false) continue nextPath;
				return t;
			}
		}
	};
	else if (areAllOneTokenLookahead && !dynamicTokensEnabled) {
		var choiceToAlt_1 = reduce(map(alts, function(currAlt) {
			return flatten(currAlt);
		}), function(result, currAlt, idx) {
			forEach(currAlt, function(currTokType) {
				if (!has(result, currTokType.tokenTypeIdx)) result[currTokType.tokenTypeIdx] = idx;
				forEach(currTokType.categoryMatches, function(currExtendingType) {
					if (!has(result, currExtendingType)) result[currExtendingType] = idx;
				});
			});
			return result;
		}, []);
		/**
		* @returns {number} - The chosen alternative index
		*/
		return function() {
			return choiceToAlt_1[this.LA(1).tokenTypeIdx];
		};
	} else
 /**
	* @returns {number} - The chosen alternative index
	*/
	return function() {
		for (var t = 0; t < numOfAlts; t++) {
			var currAlt = alts[t];
			var currNumOfPaths = currAlt.length;
			nextPath: for (var j = 0; j < currNumOfPaths; j++) {
				var currPath = currAlt[j];
				var currPathLength = currPath.length;
				for (var i = 0; i < currPathLength; i++) if (tokenMatcher(this.LA(i + 1), currPath[i]) === false) continue nextPath;
				return t;
			}
		}
	};
}
function buildSingleAlternativeLookaheadFunction(alt, tokenMatcher, dynamicTokensEnabled) {
	var areAllOneTokenLookahead = every(alt, function(currPath) {
		return currPath.length === 1;
	});
	var numOfPaths = alt.length;
	if (areAllOneTokenLookahead && !dynamicTokensEnabled) {
		var singleTokensTypes = flatten(alt);
		if (singleTokensTypes.length === 1 && isEmpty(singleTokensTypes[0].categoryMatches)) {
			var expectedTokenUniqueKey_1 = singleTokensTypes[0].tokenTypeIdx;
			return function() {
				return this.LA(1).tokenTypeIdx === expectedTokenUniqueKey_1;
			};
		} else {
			var choiceToAlt_2 = reduce(singleTokensTypes, function(result, currTokType, idx) {
				result[currTokType.tokenTypeIdx] = true;
				forEach(currTokType.categoryMatches, function(currExtendingType) {
					result[currExtendingType] = true;
				});
				return result;
			}, []);
			return function() {
				return choiceToAlt_2[this.LA(1).tokenTypeIdx] === true;
			};
		}
	} else return function() {
		nextPath: for (var j = 0; j < numOfPaths; j++) {
			var currPath = alt[j];
			var currPathLength = currPath.length;
			for (var i = 0; i < currPathLength; i++) if (tokenMatcher(this.LA(i + 1), currPath[i]) === false) continue nextPath;
			return true;
		}
		return false;
	};
}
function initializeArrayOfArrays(size) {
	var result = new Array(size);
	for (var i = 0; i < size; i++) result[i] = [];
	return result;
}
/**
* A sort of hash function between a Path in the grammar and a string.
* Note that this returns multiple "hashes" to support the scenario of token categories.
* -  A single path with categories may match multiple **actual** paths.
*/
function pathToHashKeys(path) {
	var keys = [""];
	for (var i = 0; i < path.length; i++) {
		var tokType = path[i];
		var longerKeys = [];
		for (var j = 0; j < keys.length; j++) {
			var currShorterKey = keys[j];
			longerKeys.push(currShorterKey + "_" + tokType.tokenTypeIdx);
			for (var t = 0; t < tokType.categoryMatches.length; t++) {
				var categoriesKeySuffix = "_" + tokType.categoryMatches[t];
				longerKeys.push(currShorterKey + categoriesKeySuffix);
			}
		}
		keys = longerKeys;
	}
	return keys;
}
/**
* Imperative style due to being called from a hot spot
*/
function isUniquePrefixHash(altKnownPathsKeys, searchPathKeys, idx) {
	for (var currAltIdx = 0; currAltIdx < altKnownPathsKeys.length; currAltIdx++) {
		if (currAltIdx === idx) continue;
		var otherAltKnownPathsKeys = altKnownPathsKeys[currAltIdx];
		for (var searchIdx = 0; searchIdx < searchPathKeys.length; searchIdx++) if (otherAltKnownPathsKeys[searchPathKeys[searchIdx]] === true) return false;
	}
	return true;
}
function lookAheadSequenceFromAlternatives(altsDefs, k) {
	var partialAlts = map(altsDefs, function(currAlt) {
		return possiblePathsFrom([currAlt], 1);
	});
	var finalResult = initializeArrayOfArrays(partialAlts.length);
	var altsHashes = map(partialAlts, function(currAltPaths) {
		var dict = {};
		forEach(currAltPaths, function(item) {
			forEach(pathToHashKeys(item.partialPath), function(currKey) {
				dict[currKey] = true;
			});
		});
		return dict;
	});
	var newData = partialAlts;
	for (var pathLength = 1; pathLength <= k; pathLength++) {
		var currDataset = newData;
		newData = initializeArrayOfArrays(currDataset.length);
		var _loop_1 = function(altIdx) {
			var currAltPathsAndSuffixes = currDataset[altIdx];
			for (var currPathIdx = 0; currPathIdx < currAltPathsAndSuffixes.length; currPathIdx++) {
				var currPathPrefix = currAltPathsAndSuffixes[currPathIdx].partialPath;
				var suffixDef = currAltPathsAndSuffixes[currPathIdx].suffixDef;
				var prefixKeys = pathToHashKeys(currPathPrefix);
				if (isUniquePrefixHash(altsHashes, prefixKeys, altIdx) || isEmpty(suffixDef) || currPathPrefix.length === k) {
					var currAltResult = finalResult[altIdx];
					if (containsPath(currAltResult, currPathPrefix) === false) {
						currAltResult.push(currPathPrefix);
						for (var j = 0; j < prefixKeys.length; j++) {
							var currKey = prefixKeys[j];
							altsHashes[altIdx][currKey] = true;
						}
					}
				} else {
					var newPartialPathsAndSuffixes = possiblePathsFrom(suffixDef, pathLength + 1, currPathPrefix);
					newData[altIdx] = newData[altIdx].concat(newPartialPathsAndSuffixes);
					forEach(newPartialPathsAndSuffixes, function(item) {
						forEach(pathToHashKeys(item.partialPath), function(key) {
							altsHashes[altIdx][key] = true;
						});
					});
				}
			}
		};
		for (var altIdx = 0; altIdx < currDataset.length; altIdx++) _loop_1(altIdx);
	}
	return finalResult;
}
function getLookaheadPathsForOr(occurrence, ruleGrammar, k, orProd) {
	var visitor = new InsideDefinitionFinderVisitor(occurrence, PROD_TYPE.ALTERNATION, orProd);
	ruleGrammar.accept(visitor);
	return lookAheadSequenceFromAlternatives(visitor.result, k);
}
function getLookaheadPathsForOptionalProd(occurrence, ruleGrammar, prodType, k) {
	var insideDefVisitor = new InsideDefinitionFinderVisitor(occurrence, prodType);
	ruleGrammar.accept(insideDefVisitor);
	var insideDef = insideDefVisitor.result;
	var afterDef = new RestDefinitionFinderWalker(ruleGrammar, occurrence, prodType).startWalking();
	return lookAheadSequenceFromAlternatives([new Alternative({ definition: insideDef }), new Alternative({ definition: afterDef })], k);
}
function containsPath(alternative, searchPath) {
	compareOtherPath: for (var i = 0; i < alternative.length; i++) {
		var otherPath = alternative[i];
		if (otherPath.length !== searchPath.length) continue;
		for (var j = 0; j < otherPath.length; j++) {
			var searchTok = searchPath[j];
			var otherTok = otherPath[j];
			if ((searchTok === otherTok || otherTok.categoryMatchesMap[searchTok.tokenTypeIdx] !== void 0) === false) continue compareOtherPath;
		}
		return true;
	}
	return false;
}
function isStrictPrefixOfPath(prefix, other) {
	return prefix.length < other.length && every(prefix, function(tokType, idx) {
		var otherTokType = other[idx];
		return tokType === otherTokType || otherTokType.categoryMatchesMap[tokType.tokenTypeIdx];
	});
}
function areTokenCategoriesNotUsed(lookAheadPaths) {
	return every(lookAheadPaths, function(singleAltPaths) {
		return every(singleAltPaths, function(singlePath) {
			return every(singlePath, function(token) {
				return isEmpty(token.categoryMatches);
			});
		});
	});
}
var __extends$3, PROD_TYPE, RestDefinitionFinderWalker, InsideDefinitionFinderVisitor;
var init_lookahead = __esmMin((() => {
	init_utils();
	init_interpreter();
	init_rest();
	init_tokens();
	init_gast_public();
	init_gast_visitor_public();
	__extends$3 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	(function(PROD_TYPE) {
		PROD_TYPE[PROD_TYPE["OPTION"] = 0] = "OPTION";
		PROD_TYPE[PROD_TYPE["REPETITION"] = 1] = "REPETITION";
		PROD_TYPE[PROD_TYPE["REPETITION_MANDATORY"] = 2] = "REPETITION_MANDATORY";
		PROD_TYPE[PROD_TYPE["REPETITION_MANDATORY_WITH_SEPARATOR"] = 3] = "REPETITION_MANDATORY_WITH_SEPARATOR";
		PROD_TYPE[PROD_TYPE["REPETITION_WITH_SEPARATOR"] = 4] = "REPETITION_WITH_SEPARATOR";
		PROD_TYPE[PROD_TYPE["ALTERNATION"] = 5] = "ALTERNATION";
	})(PROD_TYPE || (PROD_TYPE = {}));
	RestDefinitionFinderWalker = function(_super) {
		__extends$3(RestDefinitionFinderWalker, _super);
		function RestDefinitionFinderWalker(topProd, targetOccurrence, targetProdType) {
			var _this = _super.call(this) || this;
			_this.topProd = topProd;
			_this.targetOccurrence = targetOccurrence;
			_this.targetProdType = targetProdType;
			return _this;
		}
		RestDefinitionFinderWalker.prototype.startWalking = function() {
			this.walk(this.topProd);
			return this.restDef;
		};
		RestDefinitionFinderWalker.prototype.checkIsTarget = function(node, expectedProdType, currRest, prevRest) {
			if (node.idx === this.targetOccurrence && this.targetProdType === expectedProdType) {
				this.restDef = currRest.concat(prevRest);
				return true;
			}
			return false;
		};
		RestDefinitionFinderWalker.prototype.walkOption = function(optionProd, currRest, prevRest) {
			if (!this.checkIsTarget(optionProd, PROD_TYPE.OPTION, currRest, prevRest)) _super.prototype.walkOption.call(this, optionProd, currRest, prevRest);
		};
		RestDefinitionFinderWalker.prototype.walkAtLeastOne = function(atLeastOneProd, currRest, prevRest) {
			if (!this.checkIsTarget(atLeastOneProd, PROD_TYPE.REPETITION_MANDATORY, currRest, prevRest)) _super.prototype.walkOption.call(this, atLeastOneProd, currRest, prevRest);
		};
		RestDefinitionFinderWalker.prototype.walkAtLeastOneSep = function(atLeastOneSepProd, currRest, prevRest) {
			if (!this.checkIsTarget(atLeastOneSepProd, PROD_TYPE.REPETITION_MANDATORY_WITH_SEPARATOR, currRest, prevRest)) _super.prototype.walkOption.call(this, atLeastOneSepProd, currRest, prevRest);
		};
		RestDefinitionFinderWalker.prototype.walkMany = function(manyProd, currRest, prevRest) {
			if (!this.checkIsTarget(manyProd, PROD_TYPE.REPETITION, currRest, prevRest)) _super.prototype.walkOption.call(this, manyProd, currRest, prevRest);
		};
		RestDefinitionFinderWalker.prototype.walkManySep = function(manySepProd, currRest, prevRest) {
			if (!this.checkIsTarget(manySepProd, PROD_TYPE.REPETITION_WITH_SEPARATOR, currRest, prevRest)) _super.prototype.walkOption.call(this, manySepProd, currRest, prevRest);
		};
		return RestDefinitionFinderWalker;
	}(RestWalker);
	InsideDefinitionFinderVisitor = function(_super) {
		__extends$3(InsideDefinitionFinderVisitor, _super);
		function InsideDefinitionFinderVisitor(targetOccurrence, targetProdType, targetRef) {
			var _this = _super.call(this) || this;
			_this.targetOccurrence = targetOccurrence;
			_this.targetProdType = targetProdType;
			_this.targetRef = targetRef;
			_this.result = [];
			return _this;
		}
		InsideDefinitionFinderVisitor.prototype.checkIsTarget = function(node, expectedProdName) {
			if (node.idx === this.targetOccurrence && this.targetProdType === expectedProdName && (this.targetRef === void 0 || node === this.targetRef)) this.result = node.definition;
		};
		InsideDefinitionFinderVisitor.prototype.visitOption = function(node) {
			this.checkIsTarget(node, PROD_TYPE.OPTION);
		};
		InsideDefinitionFinderVisitor.prototype.visitRepetition = function(node) {
			this.checkIsTarget(node, PROD_TYPE.REPETITION);
		};
		InsideDefinitionFinderVisitor.prototype.visitRepetitionMandatory = function(node) {
			this.checkIsTarget(node, PROD_TYPE.REPETITION_MANDATORY);
		};
		InsideDefinitionFinderVisitor.prototype.visitRepetitionMandatoryWithSeparator = function(node) {
			this.checkIsTarget(node, PROD_TYPE.REPETITION_MANDATORY_WITH_SEPARATOR);
		};
		InsideDefinitionFinderVisitor.prototype.visitRepetitionWithSeparator = function(node) {
			this.checkIsTarget(node, PROD_TYPE.REPETITION_WITH_SEPARATOR);
		};
		InsideDefinitionFinderVisitor.prototype.visitAlternation = function(node) {
			this.checkIsTarget(node, PROD_TYPE.ALTERNATION);
		};
		return InsideDefinitionFinderVisitor;
	}(GAstVisitor);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/checks.js
function validateGrammar$1(topLevels, globalMaxLookahead, tokenTypes, errMsgProvider, grammarName) {
	var duplicateErrors = map(topLevels, function(currTopLevel) {
		return validateDuplicateProductions(currTopLevel, errMsgProvider);
	});
	var leftRecursionErrors = map(topLevels, function(currTopRule) {
		return validateNoLeftRecursion(currTopRule, currTopRule, errMsgProvider);
	});
	var emptyAltErrors = [];
	var ambiguousAltsErrors = [];
	var emptyRepetitionErrors = [];
	if (every(leftRecursionErrors, isEmpty)) {
		emptyAltErrors = map(topLevels, function(currTopRule) {
			return validateEmptyOrAlternative(currTopRule, errMsgProvider);
		});
		ambiguousAltsErrors = map(topLevels, function(currTopRule) {
			return validateAmbiguousAlternationAlternatives(currTopRule, globalMaxLookahead, errMsgProvider);
		});
		emptyRepetitionErrors = validateSomeNonEmptyLookaheadPath(topLevels, globalMaxLookahead, errMsgProvider);
	}
	var termsNamespaceConflictErrors = checkTerminalAndNoneTerminalsNameSpace(topLevels, tokenTypes, errMsgProvider);
	var tooManyAltsErrors = map(topLevels, function(curRule) {
		return validateTooManyAlts(curRule, errMsgProvider);
	});
	var duplicateRulesError = map(topLevels, function(curRule) {
		return validateRuleDoesNotAlreadyExist(curRule, topLevels, grammarName, errMsgProvider);
	});
	return flatten(duplicateErrors.concat(emptyRepetitionErrors, leftRecursionErrors, emptyAltErrors, ambiguousAltsErrors, termsNamespaceConflictErrors, tooManyAltsErrors, duplicateRulesError));
}
function validateDuplicateProductions(topLevelRule, errMsgProvider) {
	var collectorVisitor = new OccurrenceValidationCollector();
	topLevelRule.accept(collectorVisitor);
	var allRuleProductions = collectorVisitor.allProductions;
	return map(values(pick(groupBy(allRuleProductions, identifyProductionForDuplicates), function(currGroup) {
		return currGroup.length > 1;
	})), function(currDuplicates) {
		var firstProd = first$1(currDuplicates);
		var msg = errMsgProvider.buildDuplicateFoundError(topLevelRule, currDuplicates);
		var dslName = getProductionDslName(firstProd);
		var defError = {
			message: msg,
			type: ParserDefinitionErrorType.DUPLICATE_PRODUCTIONS,
			ruleName: topLevelRule.name,
			dslName,
			occurrence: firstProd.idx
		};
		var param = getExtraProductionArgument(firstProd);
		if (param) defError.parameter = param;
		return defError;
	});
}
function identifyProductionForDuplicates(prod) {
	return getProductionDslName(prod) + "_#_" + prod.idx + "_#_" + getExtraProductionArgument(prod);
}
function getExtraProductionArgument(prod) {
	if (prod instanceof Terminal) return prod.terminalType.name;
	else if (prod instanceof NonTerminal) return prod.nonTerminalName;
	else return "";
}
function validateRuleDoesNotAlreadyExist(rule, allRules, className, errMsgProvider) {
	var errors = [];
	if (reduce(allRules, function(result, curRule) {
		if (curRule.name === rule.name) return result + 1;
		return result;
	}, 0) > 1) {
		var errMsg = errMsgProvider.buildDuplicateRuleNameError({
			topLevelRule: rule,
			grammarName: className
		});
		errors.push({
			message: errMsg,
			type: ParserDefinitionErrorType.DUPLICATE_RULE_NAME,
			ruleName: rule.name
		});
	}
	return errors;
}
function validateRuleIsOverridden(ruleName, definedRulesNames, className) {
	var errors = [];
	var errMsg;
	if (!contains(definedRulesNames, ruleName)) {
		errMsg = "Invalid rule override, rule: ->" + ruleName + "<- cannot be overridden in the grammar: ->" + className + "<-as it is not defined in any of the super grammars ";
		errors.push({
			message: errMsg,
			type: ParserDefinitionErrorType.INVALID_RULE_OVERRIDE,
			ruleName
		});
	}
	return errors;
}
function validateNoLeftRecursion(topRule, currRule, errMsgProvider, path) {
	if (path === void 0) path = [];
	var errors = [];
	var nextNonTerminals = getFirstNoneTerminal(currRule.definition);
	if (isEmpty(nextNonTerminals)) return [];
	else {
		var ruleName = topRule.name;
		if (contains(nextNonTerminals, topRule)) errors.push({
			message: errMsgProvider.buildLeftRecursionError({
				topLevelRule: topRule,
				leftRecursionPath: path
			}),
			type: ParserDefinitionErrorType.LEFT_RECURSION,
			ruleName
		});
		var errorsFromNextSteps = map(difference(nextNonTerminals, path.concat([topRule])), function(currRefRule) {
			var newPath = cloneArr(path);
			newPath.push(currRefRule);
			return validateNoLeftRecursion(topRule, currRefRule, errMsgProvider, newPath);
		});
		return errors.concat(flatten(errorsFromNextSteps));
	}
}
function getFirstNoneTerminal(definition) {
	var result = [];
	if (isEmpty(definition)) return result;
	var firstProd = first$1(definition);
	/* istanbul ignore else */
	if (firstProd instanceof NonTerminal) result.push(firstProd.referencedRule);
	else if (firstProd instanceof Alternative || firstProd instanceof Option || firstProd instanceof RepetitionMandatory || firstProd instanceof RepetitionMandatoryWithSeparator || firstProd instanceof RepetitionWithSeparator || firstProd instanceof Repetition) result = result.concat(getFirstNoneTerminal(firstProd.definition));
	else if (firstProd instanceof Alternation) result = flatten(map(firstProd.definition, function(currSubDef) {
		return getFirstNoneTerminal(currSubDef.definition);
	}));
	else if (firstProd instanceof Terminal) {} else throw Error("non exhaustive match");
	var isFirstOptional = isOptionalProd(firstProd);
	var hasMore = definition.length > 1;
	if (isFirstOptional && hasMore) {
		var rest = drop(definition);
		return result.concat(getFirstNoneTerminal(rest));
	} else return result;
}
function validateEmptyOrAlternative(topLevelRule, errMsgProvider) {
	var orCollector = new OrCollector();
	topLevelRule.accept(orCollector);
	var ors = orCollector.alternations;
	return reduce(ors, function(errors, currOr) {
		var currErrors = map(dropRight(currOr.definition), function(currAlternative, currAltIdx) {
			if (isEmpty(nextPossibleTokensAfter([currAlternative], [], null, 1))) return {
				message: errMsgProvider.buildEmptyAlternationError({
					topLevelRule,
					alternation: currOr,
					emptyChoiceIdx: currAltIdx
				}),
				type: ParserDefinitionErrorType.NONE_LAST_EMPTY_ALT,
				ruleName: topLevelRule.name,
				occurrence: currOr.idx,
				alternative: currAltIdx + 1
			};
			else return null;
		});
		return errors.concat(compact(currErrors));
	}, []);
}
function validateAmbiguousAlternationAlternatives(topLevelRule, globalMaxLookahead, errMsgProvider) {
	var orCollector = new OrCollector();
	topLevelRule.accept(orCollector);
	var ors = orCollector.alternations;
	ors = reject(ors, function(currOr) {
		return currOr.ignoreAmbiguities === true;
	});
	return reduce(ors, function(result, currOr) {
		var currOccurrence = currOr.idx;
		var alternatives = getLookaheadPathsForOr(currOccurrence, topLevelRule, currOr.maxLookahead || globalMaxLookahead, currOr);
		var altsAmbiguityErrors = checkAlternativesAmbiguities(alternatives, currOr, topLevelRule, errMsgProvider);
		var altsPrefixAmbiguityErrors = checkPrefixAlternativesAmbiguities(alternatives, currOr, topLevelRule, errMsgProvider);
		return result.concat(altsAmbiguityErrors, altsPrefixAmbiguityErrors);
	}, []);
}
function validateTooManyAlts(topLevelRule, errMsgProvider) {
	var orCollector = new OrCollector();
	topLevelRule.accept(orCollector);
	var ors = orCollector.alternations;
	return reduce(ors, function(errors, currOr) {
		if (currOr.definition.length > 255) errors.push({
			message: errMsgProvider.buildTooManyAlternativesError({
				topLevelRule,
				alternation: currOr
			}),
			type: ParserDefinitionErrorType.TOO_MANY_ALTS,
			ruleName: topLevelRule.name,
			occurrence: currOr.idx
		});
		return errors;
	}, []);
}
function validateSomeNonEmptyLookaheadPath(topLevelRules, maxLookahead, errMsgProvider) {
	var errors = [];
	forEach(topLevelRules, function(currTopRule) {
		var collectorVisitor = new RepetionCollector();
		currTopRule.accept(collectorVisitor);
		var allRuleProductions = collectorVisitor.allProductions;
		forEach(allRuleProductions, function(currProd) {
			var prodType = getProdType(currProd);
			var actualMaxLookahead = currProd.maxLookahead || maxLookahead;
			var currOccurrence = currProd.idx;
			var pathsInsideProduction = getLookaheadPathsForOptionalProd(currOccurrence, currTopRule, prodType, actualMaxLookahead)[0];
			if (isEmpty(flatten(pathsInsideProduction))) {
				var errMsg = errMsgProvider.buildEmptyRepetitionError({
					topLevelRule: currTopRule,
					repetition: currProd
				});
				errors.push({
					message: errMsg,
					type: ParserDefinitionErrorType.NO_NON_EMPTY_LOOKAHEAD,
					ruleName: currTopRule.name
				});
			}
		});
	});
	return errors;
}
function checkAlternativesAmbiguities(alternatives, alternation, rule, errMsgProvider) {
	var foundAmbiguousPaths = [];
	return map(reduce(alternatives, function(result, currAlt, currAltIdx) {
		if (alternation.definition[currAltIdx].ignoreAmbiguities === true) return result;
		forEach(currAlt, function(currPath) {
			var altsCurrPathAppearsIn = [currAltIdx];
			forEach(alternatives, function(currOtherAlt, currOtherAltIdx) {
				if (currAltIdx !== currOtherAltIdx && containsPath(currOtherAlt, currPath) && alternation.definition[currOtherAltIdx].ignoreAmbiguities !== true) altsCurrPathAppearsIn.push(currOtherAltIdx);
			});
			if (altsCurrPathAppearsIn.length > 1 && !containsPath(foundAmbiguousPaths, currPath)) {
				foundAmbiguousPaths.push(currPath);
				result.push({
					alts: altsCurrPathAppearsIn,
					path: currPath
				});
			}
		});
		return result;
	}, []), function(currAmbDescriptor) {
		var ambgIndices = map(currAmbDescriptor.alts, function(currAltIdx) {
			return currAltIdx + 1;
		});
		return {
			message: errMsgProvider.buildAlternationAmbiguityError({
				topLevelRule: rule,
				alternation,
				ambiguityIndices: ambgIndices,
				prefixPath: currAmbDescriptor.path
			}),
			type: ParserDefinitionErrorType.AMBIGUOUS_ALTS,
			ruleName: rule.name,
			occurrence: alternation.idx,
			alternatives: [currAmbDescriptor.alts]
		};
	});
}
function checkPrefixAlternativesAmbiguities(alternatives, alternation, rule, errMsgProvider) {
	var errors = [];
	var pathsAndIndices = reduce(alternatives, function(result, currAlt, idx) {
		var currPathsAndIdx = map(currAlt, function(currPath) {
			return {
				idx,
				path: currPath
			};
		});
		return result.concat(currPathsAndIdx);
	}, []);
	forEach(pathsAndIndices, function(currPathAndIdx) {
		if (alternation.definition[currPathAndIdx.idx].ignoreAmbiguities === true) return;
		var targetIdx = currPathAndIdx.idx;
		var targetPath = currPathAndIdx.path;
		var currPathPrefixErrors = map(findAll(pathsAndIndices, function(searchPathAndIdx) {
			return alternation.definition[searchPathAndIdx.idx].ignoreAmbiguities !== true && searchPathAndIdx.idx < targetIdx && isStrictPrefixOfPath(searchPathAndIdx.path, targetPath);
		}), function(currAmbPathAndIdx) {
			var ambgIndices = [currAmbPathAndIdx.idx + 1, targetIdx + 1];
			var occurrence = alternation.idx === 0 ? "" : alternation.idx;
			return {
				message: errMsgProvider.buildAlternationPrefixAmbiguityError({
					topLevelRule: rule,
					alternation,
					ambiguityIndices: ambgIndices,
					prefixPath: currAmbPathAndIdx.path
				}),
				type: ParserDefinitionErrorType.AMBIGUOUS_PREFIX_ALTS,
				ruleName: rule.name,
				occurrence,
				alternatives: ambgIndices
			};
		});
		errors = errors.concat(currPathPrefixErrors);
	});
	return errors;
}
function checkTerminalAndNoneTerminalsNameSpace(topLevels, tokenTypes, errMsgProvider) {
	var errors = [];
	var tokenNames = map(tokenTypes, function(currToken) {
		return currToken.name;
	});
	forEach(topLevels, function(currRule) {
		var currRuleName = currRule.name;
		if (contains(tokenNames, currRuleName)) {
			var errMsg = errMsgProvider.buildNamespaceConflictError(currRule);
			errors.push({
				message: errMsg,
				type: ParserDefinitionErrorType.CONFLICT_TOKENS_RULES_NAMESPACE,
				ruleName: currRuleName
			});
		}
	});
	return errors;
}
var __extends$2, OccurrenceValidationCollector, OrCollector, RepetionCollector;
var init_checks = __esmMin((() => {
	init_utils();
	init_parser();
	init_gast();
	init_lookahead();
	init_interpreter();
	init_gast_public();
	init_gast_visitor_public();
	__extends$2 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	OccurrenceValidationCollector = function(_super) {
		__extends$2(OccurrenceValidationCollector, _super);
		function OccurrenceValidationCollector() {
			var _this = _super !== null && _super.apply(this, arguments) || this;
			_this.allProductions = [];
			return _this;
		}
		OccurrenceValidationCollector.prototype.visitNonTerminal = function(subrule) {
			this.allProductions.push(subrule);
		};
		OccurrenceValidationCollector.prototype.visitOption = function(option) {
			this.allProductions.push(option);
		};
		OccurrenceValidationCollector.prototype.visitRepetitionWithSeparator = function(manySep) {
			this.allProductions.push(manySep);
		};
		OccurrenceValidationCollector.prototype.visitRepetitionMandatory = function(atLeastOne) {
			this.allProductions.push(atLeastOne);
		};
		OccurrenceValidationCollector.prototype.visitRepetitionMandatoryWithSeparator = function(atLeastOneSep) {
			this.allProductions.push(atLeastOneSep);
		};
		OccurrenceValidationCollector.prototype.visitRepetition = function(many) {
			this.allProductions.push(many);
		};
		OccurrenceValidationCollector.prototype.visitAlternation = function(or) {
			this.allProductions.push(or);
		};
		OccurrenceValidationCollector.prototype.visitTerminal = function(terminal) {
			this.allProductions.push(terminal);
		};
		return OccurrenceValidationCollector;
	}(GAstVisitor);
	OrCollector = function(_super) {
		__extends$2(OrCollector, _super);
		function OrCollector() {
			var _this = _super !== null && _super.apply(this, arguments) || this;
			_this.alternations = [];
			return _this;
		}
		OrCollector.prototype.visitAlternation = function(node) {
			this.alternations.push(node);
		};
		return OrCollector;
	}(GAstVisitor);
	RepetionCollector = function(_super) {
		__extends$2(RepetionCollector, _super);
		function RepetionCollector() {
			var _this = _super !== null && _super.apply(this, arguments) || this;
			_this.allProductions = [];
			return _this;
		}
		RepetionCollector.prototype.visitRepetitionWithSeparator = function(manySep) {
			this.allProductions.push(manySep);
		};
		RepetionCollector.prototype.visitRepetitionMandatory = function(atLeastOne) {
			this.allProductions.push(atLeastOne);
		};
		RepetionCollector.prototype.visitRepetitionMandatoryWithSeparator = function(atLeastOneSep) {
			this.allProductions.push(atLeastOneSep);
		};
		RepetionCollector.prototype.visitRepetition = function(many) {
			this.allProductions.push(many);
		};
		return RepetionCollector;
	}(GAstVisitor);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/gast/gast_resolver_public.js
function resolveGrammar(options) {
	options = defaults(options, { errMsgProvider: defaultGrammarResolverErrorProvider });
	var topRulesTable = {};
	forEach(options.rules, function(rule) {
		topRulesTable[rule.name] = rule;
	});
	return resolveGrammar$1(topRulesTable, options.errMsgProvider);
}
function validateGrammar(options) {
	options = defaults(options, { errMsgProvider: defaultGrammarValidatorErrorProvider });
	return validateGrammar$1(options.rules, options.maxLookahead, options.tokenTypes, options.errMsgProvider, options.grammarName);
}
function assignOccurrenceIndices(options) {
	forEach(options.rules, function(currRule) {
		var methodsCollector = new DslMethodsCollectorVisitor();
		currRule.accept(methodsCollector);
		forEach(methodsCollector.dslMethods, function(methods) {
			forEach(methods, function(currMethod, arrIdx) {
				currMethod.idx = arrIdx + 1;
			});
		});
	});
}
var init_gast_resolver_public = __esmMin((() => {
	init_utils();
	init_resolver();
	init_checks();
	init_errors_public();
	init_gast();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/exceptions_public.js
function isRecognitionException(error) {
	return contains(RECOGNITION_EXCEPTION_NAMES, error.name);
}
var __extends$1, MISMATCHED_TOKEN_EXCEPTION, NO_VIABLE_ALT_EXCEPTION, EARLY_EXIT_EXCEPTION, NOT_ALL_INPUT_PARSED_EXCEPTION, RECOGNITION_EXCEPTION_NAMES, RecognitionException, MismatchedTokenException, NoViableAltException, NotAllInputParsedException, EarlyExitException;
var init_exceptions_public = __esmMin((() => {
	init_utils();
	__extends$1 = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	MISMATCHED_TOKEN_EXCEPTION = "MismatchedTokenException";
	NO_VIABLE_ALT_EXCEPTION = "NoViableAltException";
	EARLY_EXIT_EXCEPTION = "EarlyExitException";
	NOT_ALL_INPUT_PARSED_EXCEPTION = "NotAllInputParsedException";
	RECOGNITION_EXCEPTION_NAMES = [
		MISMATCHED_TOKEN_EXCEPTION,
		NO_VIABLE_ALT_EXCEPTION,
		EARLY_EXIT_EXCEPTION,
		NOT_ALL_INPUT_PARSED_EXCEPTION
	];
	Object.freeze(RECOGNITION_EXCEPTION_NAMES);
	RecognitionException = function(_super) {
		__extends$1(RecognitionException, _super);
		function RecognitionException(message, token) {
			var _newTarget = this.constructor;
			var _this = _super.call(this, message) || this;
			_this.token = token;
			_this.resyncedTokens = [];
			Object.setPrototypeOf(_this, _newTarget.prototype);
			/* istanbul ignore next - V8 workaround to remove constructor from stacktrace when typescript target is ES5 */
			if (Error.captureStackTrace) Error.captureStackTrace(_this, _this.constructor);
			return _this;
		}
		return RecognitionException;
	}(Error);
	MismatchedTokenException = function(_super) {
		__extends$1(MismatchedTokenException, _super);
		function MismatchedTokenException(message, token, previousToken) {
			var _this = _super.call(this, message, token) || this;
			_this.previousToken = previousToken;
			_this.name = MISMATCHED_TOKEN_EXCEPTION;
			return _this;
		}
		return MismatchedTokenException;
	}(RecognitionException);
	NoViableAltException = function(_super) {
		__extends$1(NoViableAltException, _super);
		function NoViableAltException(message, token, previousToken) {
			var _this = _super.call(this, message, token) || this;
			_this.previousToken = previousToken;
			_this.name = NO_VIABLE_ALT_EXCEPTION;
			return _this;
		}
		return NoViableAltException;
	}(RecognitionException);
	NotAllInputParsedException = function(_super) {
		__extends$1(NotAllInputParsedException, _super);
		function NotAllInputParsedException(message, token) {
			var _this = _super.call(this, message, token) || this;
			_this.name = NOT_ALL_INPUT_PARSED_EXCEPTION;
			return _this;
		}
		return NotAllInputParsedException;
	}(RecognitionException);
	EarlyExitException = function(_super) {
		__extends$1(EarlyExitException, _super);
		function EarlyExitException(message, token, previousToken) {
			var _this = _super.call(this, message, token) || this;
			_this.previousToken = previousToken;
			_this.name = EARLY_EXIT_EXCEPTION;
			return _this;
		}
		return EarlyExitException;
	}(RecognitionException);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/recoverable.js
function InRuleRecoveryException(message) {
	this.name = IN_RULE_RECOVERY_EXCEPTION;
	this.message = message;
}
function attemptInRepetitionRecovery(prodFunc, args, lookaheadFunc, dslMethodIdx, prodOccurrence, nextToksWalker, notStuck) {
	var key = this.getKeyForAutomaticLookahead(dslMethodIdx, prodOccurrence);
	var firstAfterRepInfo = this.firstAfterRepMap[key];
	if (firstAfterRepInfo === void 0) {
		var currRuleName = this.getCurrRuleFullName();
		var ruleGrammar = this.getGAstProductions()[currRuleName];
		firstAfterRepInfo = new nextToksWalker(ruleGrammar, prodOccurrence).startWalking();
		this.firstAfterRepMap[key] = firstAfterRepInfo;
	}
	var expectTokAfterLastMatch = firstAfterRepInfo.token;
	var nextTokIdx = firstAfterRepInfo.occurrence;
	var isEndOfRule = firstAfterRepInfo.isEndOfRule;
	if (this.RULE_STACK.length === 1 && isEndOfRule && expectTokAfterLastMatch === void 0) {
		expectTokAfterLastMatch = EOF;
		nextTokIdx = 1;
	}
	if (this.shouldInRepetitionRecoveryBeTried(expectTokAfterLastMatch, nextTokIdx, notStuck)) this.tryInRepetitionRecovery(prodFunc, args, lookaheadFunc, expectTokAfterLastMatch);
}
var EOF_FOLLOW_KEY, IN_RULE_RECOVERY_EXCEPTION, Recoverable;
var init_recoverable = __esmMin((() => {
	init_tokens_public();
	init_utils();
	init_exceptions_public();
	init_constants();
	init_parser();
	EOF_FOLLOW_KEY = {};
	IN_RULE_RECOVERY_EXCEPTION = "InRuleRecoveryException";
	InRuleRecoveryException.prototype = Error.prototype;
	Recoverable = function() {
		function Recoverable() {}
		Recoverable.prototype.initRecoverable = function(config) {
			this.firstAfterRepMap = {};
			this.resyncFollows = {};
			this.recoveryEnabled = has(config, "recoveryEnabled") ? config.recoveryEnabled : DEFAULT_PARSER_CONFIG.recoveryEnabled;
			if (this.recoveryEnabled) this.attemptInRepetitionRecovery = attemptInRepetitionRecovery;
		};
		Recoverable.prototype.getTokenToInsert = function(tokType) {
			var tokToInsert = createTokenInstance(tokType, "", NaN, NaN, NaN, NaN, NaN, NaN);
			tokToInsert.isInsertedInRecovery = true;
			return tokToInsert;
		};
		Recoverable.prototype.canTokenTypeBeInsertedInRecovery = function(tokType) {
			return true;
		};
		Recoverable.prototype.tryInRepetitionRecovery = function(grammarRule, grammarRuleArgs, lookAheadFunc, expectedTokType) {
			var _this = this;
			var reSyncTokType = this.findReSyncTokenType();
			var savedLexerState = this.exportLexerState();
			var resyncedTokens = [];
			var passedResyncPoint = false;
			var nextTokenWithoutResync = this.LA(1);
			var currToken = this.LA(1);
			var generateErrorMessage = function() {
				var previousToken = _this.LA(0);
				var msg = _this.errorMessageProvider.buildMismatchTokenMessage({
					expected: expectedTokType,
					actual: nextTokenWithoutResync,
					previous: previousToken,
					ruleName: _this.getCurrRuleFullName()
				});
				var error = new MismatchedTokenException(msg, nextTokenWithoutResync, _this.LA(0));
				error.resyncedTokens = dropRight(resyncedTokens);
				_this.SAVE_ERROR(error);
			};
			while (!passedResyncPoint) if (this.tokenMatcher(currToken, expectedTokType)) {
				generateErrorMessage();
				return;
			} else if (lookAheadFunc.call(this)) {
				generateErrorMessage();
				grammarRule.apply(this, grammarRuleArgs);
				return;
			} else if (this.tokenMatcher(currToken, reSyncTokType)) passedResyncPoint = true;
			else {
				currToken = this.SKIP_TOKEN();
				this.addToResyncTokens(currToken, resyncedTokens);
			}
			this.importLexerState(savedLexerState);
		};
		Recoverable.prototype.shouldInRepetitionRecoveryBeTried = function(expectTokAfterLastMatch, nextTokIdx, notStuck) {
			if (notStuck === false) return false;
			if (expectTokAfterLastMatch === void 0 || nextTokIdx === void 0) return false;
			if (this.tokenMatcher(this.LA(1), expectTokAfterLastMatch)) return false;
			if (this.isBackTracking()) return false;
			if (this.canPerformInRuleRecovery(expectTokAfterLastMatch, this.getFollowsForInRuleRecovery(expectTokAfterLastMatch, nextTokIdx))) return false;
			return true;
		};
		Recoverable.prototype.getFollowsForInRuleRecovery = function(tokType, tokIdxInRule) {
			var grammarPath = this.getCurrentGrammarPath(tokType, tokIdxInRule);
			return this.getNextPossibleTokenTypes(grammarPath);
		};
		Recoverable.prototype.tryInRuleRecovery = function(expectedTokType, follows) {
			if (this.canRecoverWithSingleTokenInsertion(expectedTokType, follows)) return this.getTokenToInsert(expectedTokType);
			if (this.canRecoverWithSingleTokenDeletion(expectedTokType)) {
				var nextTok = this.SKIP_TOKEN();
				this.consumeToken();
				return nextTok;
			}
			throw new InRuleRecoveryException("sad sad panda");
		};
		Recoverable.prototype.canPerformInRuleRecovery = function(expectedToken, follows) {
			return this.canRecoverWithSingleTokenInsertion(expectedToken, follows) || this.canRecoverWithSingleTokenDeletion(expectedToken);
		};
		Recoverable.prototype.canRecoverWithSingleTokenInsertion = function(expectedTokType, follows) {
			var _this = this;
			if (!this.canTokenTypeBeInsertedInRecovery(expectedTokType)) return false;
			if (isEmpty(follows)) return false;
			var mismatchedTok = this.LA(1);
			return find(follows, function(possibleFollowsTokType) {
				return _this.tokenMatcher(mismatchedTok, possibleFollowsTokType);
			}) !== void 0;
		};
		Recoverable.prototype.canRecoverWithSingleTokenDeletion = function(expectedTokType) {
			return this.tokenMatcher(this.LA(2), expectedTokType);
		};
		Recoverable.prototype.isInCurrentRuleReSyncSet = function(tokenTypeIdx) {
			var followKey = this.getCurrFollowKey();
			return contains(this.getFollowSetFromFollowKey(followKey), tokenTypeIdx);
		};
		Recoverable.prototype.findReSyncTokenType = function() {
			var allPossibleReSyncTokTypes = this.flattenFollowSet();
			var nextToken = this.LA(1);
			var k = 2;
			while (true) {
				var nextTokenType = nextToken.tokenType;
				if (contains(allPossibleReSyncTokTypes, nextTokenType)) return nextTokenType;
				nextToken = this.LA(k);
				k++;
			}
		};
		Recoverable.prototype.getCurrFollowKey = function() {
			if (this.RULE_STACK.length === 1) return EOF_FOLLOW_KEY;
			var currRuleShortName = this.getLastExplicitRuleShortName();
			var currRuleIdx = this.getLastExplicitRuleOccurrenceIndex();
			var prevRuleShortName = this.getPreviousExplicitRuleShortName();
			return {
				ruleName: this.shortRuleNameToFullName(currRuleShortName),
				idxInCallingRule: currRuleIdx,
				inRule: this.shortRuleNameToFullName(prevRuleShortName)
			};
		};
		Recoverable.prototype.buildFullFollowKeyStack = function() {
			var _this = this;
			var explicitRuleStack = this.RULE_STACK;
			var explicitOccurrenceStack = this.RULE_OCCURRENCE_STACK;
			return map(explicitRuleStack, function(ruleName, idx) {
				if (idx === 0) return EOF_FOLLOW_KEY;
				return {
					ruleName: _this.shortRuleNameToFullName(ruleName),
					idxInCallingRule: explicitOccurrenceStack[idx],
					inRule: _this.shortRuleNameToFullName(explicitRuleStack[idx - 1])
				};
			});
		};
		Recoverable.prototype.flattenFollowSet = function() {
			var _this = this;
			return flatten(map(this.buildFullFollowKeyStack(), function(currKey) {
				return _this.getFollowSetFromFollowKey(currKey);
			}));
		};
		Recoverable.prototype.getFollowSetFromFollowKey = function(followKey) {
			if (followKey === EOF_FOLLOW_KEY) return [EOF];
			var followName = followKey.ruleName + followKey.idxInCallingRule + IN + followKey.inRule;
			return this.resyncFollows[followName];
		};
		Recoverable.prototype.addToResyncTokens = function(token, resyncTokens) {
			if (!this.tokenMatcher(token, EOF)) resyncTokens.push(token);
			return resyncTokens;
		};
		Recoverable.prototype.reSyncTo = function(tokType) {
			var resyncedTokens = [];
			var nextTok = this.LA(1);
			while (this.tokenMatcher(nextTok, tokType) === false) {
				nextTok = this.SKIP_TOKEN();
				this.addToResyncTokens(nextTok, resyncedTokens);
			}
			return dropRight(resyncedTokens);
		};
		Recoverable.prototype.attemptInRepetitionRecovery = function(prodFunc, args, lookaheadFunc, dslMethodIdx, prodOccurrence, nextToksWalker, notStuck) {};
		Recoverable.prototype.getCurrentGrammarPath = function(tokType, tokIdxInRule) {
			return {
				ruleStack: this.getHumanReadableRuleStack(),
				occurrenceStack: cloneArr(this.RULE_OCCURRENCE_STACK),
				lastTok: tokType,
				lastTokOccurrence: tokIdxInRule
			};
		};
		Recoverable.prototype.getHumanReadableRuleStack = function() {
			var _this = this;
			return map(this.RULE_STACK, function(currShortName) {
				return _this.shortRuleNameToFullName(currShortName);
			});
		};
		return Recoverable;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/grammar/keys.js
function getKeyForAutomaticLookahead(ruleIdx, dslMethodIdx, occurrence) {
	return occurrence | dslMethodIdx | ruleIdx;
}
var AT_LEAST_ONE_IDX, MANY_SEP_IDX, AT_LEAST_ONE_SEP_IDX;
var init_keys = __esmMin((() => {
	AT_LEAST_ONE_IDX = 1024;
	MANY_SEP_IDX = 1280;
	AT_LEAST_ONE_SEP_IDX = 1536;
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/looksahead.js
var LooksAhead;
var init_looksahead = __esmMin((() => {
	init_lookahead();
	init_utils();
	init_parser();
	init_keys();
	init_gast();
	LooksAhead = function() {
		function LooksAhead() {}
		LooksAhead.prototype.initLooksAhead = function(config) {
			this.dynamicTokensEnabled = has(config, "dynamicTokensEnabled") ? config.dynamicTokensEnabled : DEFAULT_PARSER_CONFIG.dynamicTokensEnabled;
			this.maxLookahead = has(config, "maxLookahead") ? config.maxLookahead : DEFAULT_PARSER_CONFIG.maxLookahead;
			/* istanbul ignore next - Using plain array as dictionary will be tested on older node.js versions and IE11 */
			this.lookAheadFuncsCache = isES2015MapSupported() ? /* @__PURE__ */ new Map() : [];
			/* istanbul ignore else - The else branch will be tested on older node.js versions and IE11 */
			if (isES2015MapSupported()) {
				this.getLaFuncFromCache = this.getLaFuncFromMap;
				this.setLaFuncCache = this.setLaFuncCacheUsingMap;
			} else {
				this.getLaFuncFromCache = this.getLaFuncFromObj;
				this.setLaFuncCache = this.setLaFuncUsingObj;
			}
		};
		LooksAhead.prototype.preComputeLookaheadFunctions = function(rules) {
			var _this = this;
			forEach(rules, function(currRule) {
				_this.TRACE_INIT(currRule.name + " Rule Lookahead", function() {
					var _a = collectMethods(currRule), alternation = _a.alternation, repetition = _a.repetition, option = _a.option, repetitionMandatory = _a.repetitionMandatory, repetitionMandatoryWithSeparator = _a.repetitionMandatoryWithSeparator, repetitionWithSeparator = _a.repetitionWithSeparator;
					forEach(alternation, function(currProd) {
						var prodIdx = currProd.idx === 0 ? "" : currProd.idx;
						_this.TRACE_INIT("" + getProductionDslName(currProd) + prodIdx, function() {
							var laFunc = buildLookaheadFuncForOr(currProd.idx, currRule, currProd.maxLookahead || _this.maxLookahead, currProd.hasPredicates, _this.dynamicTokensEnabled, _this.lookAheadBuilderForAlternatives);
							var key = getKeyForAutomaticLookahead(_this.fullRuleNameToShort[currRule.name], 256, currProd.idx);
							_this.setLaFuncCache(key, laFunc);
						});
					});
					forEach(repetition, function(currProd) {
						_this.computeLookaheadFunc(currRule, currProd.idx, 768, PROD_TYPE.REPETITION, currProd.maxLookahead, getProductionDslName(currProd));
					});
					forEach(option, function(currProd) {
						_this.computeLookaheadFunc(currRule, currProd.idx, 512, PROD_TYPE.OPTION, currProd.maxLookahead, getProductionDslName(currProd));
					});
					forEach(repetitionMandatory, function(currProd) {
						_this.computeLookaheadFunc(currRule, currProd.idx, AT_LEAST_ONE_IDX, PROD_TYPE.REPETITION_MANDATORY, currProd.maxLookahead, getProductionDslName(currProd));
					});
					forEach(repetitionMandatoryWithSeparator, function(currProd) {
						_this.computeLookaheadFunc(currRule, currProd.idx, AT_LEAST_ONE_SEP_IDX, PROD_TYPE.REPETITION_MANDATORY_WITH_SEPARATOR, currProd.maxLookahead, getProductionDslName(currProd));
					});
					forEach(repetitionWithSeparator, function(currProd) {
						_this.computeLookaheadFunc(currRule, currProd.idx, MANY_SEP_IDX, PROD_TYPE.REPETITION_WITH_SEPARATOR, currProd.maxLookahead, getProductionDslName(currProd));
					});
				});
			});
		};
		LooksAhead.prototype.computeLookaheadFunc = function(rule, prodOccurrence, prodKey, prodType, prodMaxLookahead, dslMethodName) {
			var _this = this;
			this.TRACE_INIT("" + dslMethodName + (prodOccurrence === 0 ? "" : prodOccurrence), function() {
				var laFunc = buildLookaheadFuncForOptionalProd(prodOccurrence, rule, prodMaxLookahead || _this.maxLookahead, _this.dynamicTokensEnabled, prodType, _this.lookAheadBuilderForOptional);
				var key = getKeyForAutomaticLookahead(_this.fullRuleNameToShort[rule.name], prodKey, prodOccurrence);
				_this.setLaFuncCache(key, laFunc);
			});
		};
		LooksAhead.prototype.lookAheadBuilderForOptional = function(alt, tokenMatcher, dynamicTokensEnabled) {
			return buildSingleAlternativeLookaheadFunction(alt, tokenMatcher, dynamicTokensEnabled);
		};
		LooksAhead.prototype.lookAheadBuilderForAlternatives = function(alts, hasPredicates, tokenMatcher, dynamicTokensEnabled) {
			return buildAlternativesLookAheadFunc(alts, hasPredicates, tokenMatcher, dynamicTokensEnabled);
		};
		LooksAhead.prototype.getKeyForAutomaticLookahead = function(dslMethodIdx, occurrence) {
			return getKeyForAutomaticLookahead(this.getLastExplicitRuleShortName(), dslMethodIdx, occurrence);
		};
		/* istanbul ignore next */
		LooksAhead.prototype.getLaFuncFromCache = function(key) {};
		LooksAhead.prototype.getLaFuncFromMap = function(key) {
			return this.lookAheadFuncsCache.get(key);
		};
		/* istanbul ignore next - Using plain array as dictionary will be tested on older node.js versions and IE11 */
		LooksAhead.prototype.getLaFuncFromObj = function(key) {
			return this.lookAheadFuncsCache[key];
		};
		/* istanbul ignore next */
		LooksAhead.prototype.setLaFuncCache = function(key, value) {};
		LooksAhead.prototype.setLaFuncCacheUsingMap = function(key, value) {
			this.lookAheadFuncsCache.set(key, value);
		};
		/* istanbul ignore next - Using plain array as dictionary will be tested on older node.js versions and IE11 */
		LooksAhead.prototype.setLaFuncUsingObj = function(key, value) {
			this.lookAheadFuncsCache[key] = value;
		};
		return LooksAhead;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/cst/cst.js
/**
* This nodeLocation tracking is not efficient and should only be used
* when error recovery is enabled or the Token Vector contains virtual Tokens
* (e.g, Python Indent/Outdent)
* As it executes the calculation for every single terminal/nonTerminal
* and does not rely on the fact the token vector is **sorted**
*/
function setNodeLocationOnlyOffset(currNodeLocation, newLocationInfo) {
	if (isNaN(currNodeLocation.startOffset) === true) {
		currNodeLocation.startOffset = newLocationInfo.startOffset;
		currNodeLocation.endOffset = newLocationInfo.endOffset;
	} else if (currNodeLocation.endOffset < newLocationInfo.endOffset === true) currNodeLocation.endOffset = newLocationInfo.endOffset;
}
/**
* This nodeLocation tracking is not efficient and should only be used
* when error recovery is enabled or the Token Vector contains virtual Tokens
* (e.g, Python Indent/Outdent)
* As it executes the calculation for every single terminal/nonTerminal
* and does not rely on the fact the token vector is **sorted**
*/
function setNodeLocationFull(currNodeLocation, newLocationInfo) {
	if (isNaN(currNodeLocation.startOffset) === true) {
		currNodeLocation.startOffset = newLocationInfo.startOffset;
		currNodeLocation.startColumn = newLocationInfo.startColumn;
		currNodeLocation.startLine = newLocationInfo.startLine;
		currNodeLocation.endOffset = newLocationInfo.endOffset;
		currNodeLocation.endColumn = newLocationInfo.endColumn;
		currNodeLocation.endLine = newLocationInfo.endLine;
	} else if (currNodeLocation.endOffset < newLocationInfo.endOffset === true) {
		currNodeLocation.endOffset = newLocationInfo.endOffset;
		currNodeLocation.endColumn = newLocationInfo.endColumn;
		currNodeLocation.endLine = newLocationInfo.endLine;
	}
}
function addTerminalToCst(node, token, tokenTypeName) {
	if (node.children[tokenTypeName] === void 0) node.children[tokenTypeName] = [token];
	else node.children[tokenTypeName].push(token);
}
function addNoneTerminalToCst(node, ruleName, ruleResult) {
	if (node.children[ruleName] === void 0) node.children[ruleName] = [ruleResult];
	else node.children[ruleName].push(ruleResult);
}
var init_cst = __esmMin((() => {}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/lang/lang_extensions.js
function classNameFromInstance(instance) {
	return functionName(instance.constructor);
}
/**
* Utility to obtain Function names.
* Note that there should not be an assumptions on the result of this function.
* E.g: When running from minified source code the result may be auto generated.
*/
function functionName(func) {
	var existingNameProp = func.name;
	/* istanbul ignore else - too many hacks for IE/old versions of node.js here*/
	if (existingNameProp) return existingNameProp;
	else return "anonymous";
}
/**
* @returns {boolean} - has the property been successfully defined
*/
function defineNameProp(obj, nameValue) {
	var namePropDescriptor = Object.getOwnPropertyDescriptor(obj, NAME);
	/* istanbul ignore else -> will only run in old versions of node.js */
	if (isUndefined(namePropDescriptor) || namePropDescriptor.configurable) {
		Object.defineProperty(obj, NAME, {
			enumerable: false,
			configurable: true,
			writable: false,
			value: nameValue
		});
		return true;
	}
	/* istanbul ignore next -> will only run in old versions of node.js */
	return false;
}
var NAME;
var init_lang_extensions = __esmMin((() => {
	init_utils();
	NAME = "name";
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/cst/cst_visitor.js
function defaultVisit(ctx, param) {
	var childrenNames = keys(ctx);
	var childrenNamesLength = childrenNames.length;
	for (var i = 0; i < childrenNamesLength; i++) {
		var currChildArray = ctx[childrenNames[i]];
		var currChildArrayLength = currChildArray.length;
		for (var j = 0; j < currChildArrayLength; j++) {
			var currChild = currChildArray[j];
			if (currChild.tokenTypeIdx === void 0) this[currChild.name](currChild.children, param);
		}
	}
}
function createBaseSemanticVisitorConstructor(grammarName, ruleNames) {
	var derivedConstructor = function() {};
	defineNameProp(derivedConstructor, grammarName + "BaseSemantics");
	derivedConstructor.prototype = {
		visit: function(cstNode, param) {
			if (isArray(cstNode)) cstNode = cstNode[0];
			if (isUndefined(cstNode)) return;
			return this[cstNode.name](cstNode.children, param);
		},
		validateVisitor: function() {
			var semanticDefinitionErrors = validateVisitor(this, ruleNames);
			if (!isEmpty(semanticDefinitionErrors)) {
				var errorMessages = map(semanticDefinitionErrors, function(currDefError) {
					return currDefError.msg;
				});
				throw Error("Errors Detected in CST Visitor <" + functionName(this.constructor) + ">:\n	" + ("" + errorMessages.join("\n\n").replace(/\n/g, "\n	")));
			}
		}
	};
	derivedConstructor.prototype.constructor = derivedConstructor;
	derivedConstructor._RULE_NAMES = ruleNames;
	return derivedConstructor;
}
function createBaseVisitorConstructorWithDefaults(grammarName, ruleNames, baseConstructor) {
	var derivedConstructor = function() {};
	defineNameProp(derivedConstructor, grammarName + "BaseSemanticsWithDefaults");
	var withDefaultsProto = Object.create(baseConstructor.prototype);
	forEach(ruleNames, function(ruleName) {
		withDefaultsProto[ruleName] = defaultVisit;
	});
	derivedConstructor.prototype = withDefaultsProto;
	derivedConstructor.prototype.constructor = derivedConstructor;
	return derivedConstructor;
}
function validateVisitor(visitorInstance, ruleNames) {
	var missingErrors = validateMissingCstMethods(visitorInstance, ruleNames);
	var redundantErrors = validateRedundantMethods(visitorInstance, ruleNames);
	return missingErrors.concat(redundantErrors);
}
function validateMissingCstMethods(visitorInstance, ruleNames) {
	return compact(map(ruleNames, function(currRuleName) {
		if (!isFunction(visitorInstance[currRuleName])) return {
			msg: "Missing visitor method: <" + currRuleName + "> on " + functionName(visitorInstance.constructor) + " CST Visitor.",
			type: CstVisitorDefinitionError.MISSING_METHOD,
			methodName: currRuleName
		};
	}));
}
function validateRedundantMethods(visitorInstance, ruleNames) {
	var errors = [];
	for (var prop in visitorInstance) if (isFunction(visitorInstance[prop]) && !contains(VALID_PROP_NAMES, prop) && !contains(ruleNames, prop)) errors.push({
		msg: "Redundant visitor method: <" + prop + "> on " + functionName(visitorInstance.constructor) + " CST Visitor\nThere is no Grammar Rule corresponding to this method's name.\n",
		type: CstVisitorDefinitionError.REDUNDANT_METHOD,
		methodName: prop
	});
	return errors;
}
var CstVisitorDefinitionError, VALID_PROP_NAMES;
var init_cst_visitor = __esmMin((() => {
	init_utils();
	init_lang_extensions();
	(function(CstVisitorDefinitionError) {
		CstVisitorDefinitionError[CstVisitorDefinitionError["REDUNDANT_METHOD"] = 0] = "REDUNDANT_METHOD";
		CstVisitorDefinitionError[CstVisitorDefinitionError["MISSING_METHOD"] = 1] = "MISSING_METHOD";
	})(CstVisitorDefinitionError || (CstVisitorDefinitionError = {}));
	VALID_PROP_NAMES = [
		"constructor",
		"visit",
		"validateVisitor"
	];
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/tree_builder.js
var TreeBuilder;
var init_tree_builder = __esmMin((() => {
	init_cst();
	init_utils();
	init_cst_visitor();
	init_parser();
	TreeBuilder = function() {
		function TreeBuilder() {}
		TreeBuilder.prototype.initTreeBuilder = function(config) {
			this.CST_STACK = [];
			this.outputCst = config.outputCst;
			this.nodeLocationTracking = has(config, "nodeLocationTracking") ? config.nodeLocationTracking : DEFAULT_PARSER_CONFIG.nodeLocationTracking;
			if (!this.outputCst) {
				this.cstInvocationStateUpdate = NOOP;
				this.cstFinallyStateUpdate = NOOP;
				this.cstPostTerminal = NOOP;
				this.cstPostNonTerminal = NOOP;
				this.cstPostRule = NOOP;
			} else if (/full/i.test(this.nodeLocationTracking)) {
				if (this.recoveryEnabled) {
					this.setNodeLocationFromToken = setNodeLocationFull;
					this.setNodeLocationFromNode = setNodeLocationFull;
					this.cstPostRule = NOOP;
					this.setInitialNodeLocation = this.setInitialNodeLocationFullRecovery;
				} else {
					this.setNodeLocationFromToken = NOOP;
					this.setNodeLocationFromNode = NOOP;
					this.cstPostRule = this.cstPostRuleFull;
					this.setInitialNodeLocation = this.setInitialNodeLocationFullRegular;
				}
			} else if (/onlyOffset/i.test(this.nodeLocationTracking)) {
				if (this.recoveryEnabled) {
					this.setNodeLocationFromToken = setNodeLocationOnlyOffset;
					this.setNodeLocationFromNode = setNodeLocationOnlyOffset;
					this.cstPostRule = NOOP;
					this.setInitialNodeLocation = this.setInitialNodeLocationOnlyOffsetRecovery;
				} else {
					this.setNodeLocationFromToken = NOOP;
					this.setNodeLocationFromNode = NOOP;
					this.cstPostRule = this.cstPostRuleOnlyOffset;
					this.setInitialNodeLocation = this.setInitialNodeLocationOnlyOffsetRegular;
				}
			} else if (/none/i.test(this.nodeLocationTracking)) {
				this.setNodeLocationFromToken = NOOP;
				this.setNodeLocationFromNode = NOOP;
				this.cstPostRule = NOOP;
				this.setInitialNodeLocation = NOOP;
			} else throw Error("Invalid <nodeLocationTracking> config option: \"" + config.nodeLocationTracking + "\"");
		};
		TreeBuilder.prototype.setInitialNodeLocationOnlyOffsetRecovery = function(cstNode) {
			cstNode.location = {
				startOffset: NaN,
				endOffset: NaN
			};
		};
		TreeBuilder.prototype.setInitialNodeLocationOnlyOffsetRegular = function(cstNode) {
			cstNode.location = {
				startOffset: this.LA(1).startOffset,
				endOffset: NaN
			};
		};
		TreeBuilder.prototype.setInitialNodeLocationFullRecovery = function(cstNode) {
			cstNode.location = {
				startOffset: NaN,
				startLine: NaN,
				startColumn: NaN,
				endOffset: NaN,
				endLine: NaN,
				endColumn: NaN
			};
		};
		/**
		*  @see setInitialNodeLocationOnlyOffsetRegular for explanation why this work
		
		* @param cstNode
		*/
		TreeBuilder.prototype.setInitialNodeLocationFullRegular = function(cstNode) {
			var nextToken = this.LA(1);
			cstNode.location = {
				startOffset: nextToken.startOffset,
				startLine: nextToken.startLine,
				startColumn: nextToken.startColumn,
				endOffset: NaN,
				endLine: NaN,
				endColumn: NaN
			};
		};
		TreeBuilder.prototype.cstInvocationStateUpdate = function(fullRuleName, shortName) {
			var cstNode = {
				name: fullRuleName,
				children: {}
			};
			this.setInitialNodeLocation(cstNode);
			this.CST_STACK.push(cstNode);
		};
		TreeBuilder.prototype.cstFinallyStateUpdate = function() {
			this.CST_STACK.pop();
		};
		TreeBuilder.prototype.cstPostRuleFull = function(ruleCstNode) {
			var prevToken = this.LA(0);
			var loc = ruleCstNode.location;
			if (loc.startOffset <= prevToken.startOffset === true) {
				loc.endOffset = prevToken.endOffset;
				loc.endLine = prevToken.endLine;
				loc.endColumn = prevToken.endColumn;
			} else {
				loc.startOffset = NaN;
				loc.startLine = NaN;
				loc.startColumn = NaN;
			}
		};
		TreeBuilder.prototype.cstPostRuleOnlyOffset = function(ruleCstNode) {
			var prevToken = this.LA(0);
			var loc = ruleCstNode.location;
			if (loc.startOffset <= prevToken.startOffset === true) loc.endOffset = prevToken.endOffset;
			else loc.startOffset = NaN;
		};
		TreeBuilder.prototype.cstPostTerminal = function(key, consumedToken) {
			var rootCst = this.CST_STACK[this.CST_STACK.length - 1];
			addTerminalToCst(rootCst, consumedToken, key);
			this.setNodeLocationFromToken(rootCst.location, consumedToken);
		};
		TreeBuilder.prototype.cstPostNonTerminal = function(ruleCstResult, ruleName) {
			var preCstNode = this.CST_STACK[this.CST_STACK.length - 1];
			addNoneTerminalToCst(preCstNode, ruleName, ruleCstResult);
			this.setNodeLocationFromNode(preCstNode.location, ruleCstResult.location);
		};
		TreeBuilder.prototype.getBaseCstVisitorConstructor = function() {
			if (isUndefined(this.baseCstVisitorConstructor)) {
				var newBaseCstVisitorConstructor = createBaseSemanticVisitorConstructor(this.className, keys(this.gastProductionsCache));
				this.baseCstVisitorConstructor = newBaseCstVisitorConstructor;
				return newBaseCstVisitorConstructor;
			}
			return this.baseCstVisitorConstructor;
		};
		TreeBuilder.prototype.getBaseCstVisitorConstructorWithDefaults = function() {
			if (isUndefined(this.baseCstVisitorWithDefaultsConstructor)) {
				var newConstructor = createBaseVisitorConstructorWithDefaults(this.className, keys(this.gastProductionsCache), this.getBaseCstVisitorConstructor());
				this.baseCstVisitorWithDefaultsConstructor = newConstructor;
				return newConstructor;
			}
			return this.baseCstVisitorWithDefaultsConstructor;
		};
		TreeBuilder.prototype.getLastExplicitRuleShortName = function() {
			var ruleStack = this.RULE_STACK;
			return ruleStack[ruleStack.length - 1];
		};
		TreeBuilder.prototype.getPreviousExplicitRuleShortName = function() {
			var ruleStack = this.RULE_STACK;
			return ruleStack[ruleStack.length - 2];
		};
		TreeBuilder.prototype.getLastExplicitRuleOccurrenceIndex = function() {
			var occurrenceStack = this.RULE_OCCURRENCE_STACK;
			return occurrenceStack[occurrenceStack.length - 1];
		};
		return TreeBuilder;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/lexer_adapter.js
var LexerAdapter;
var init_lexer_adapter = __esmMin((() => {
	init_parser();
	LexerAdapter = function() {
		function LexerAdapter() {}
		LexerAdapter.prototype.initLexerAdapter = function() {
			this.tokVector = [];
			this.tokVectorLength = 0;
			this.currIdx = -1;
		};
		Object.defineProperty(LexerAdapter.prototype, "input", {
			get: function() {
				return this.tokVector;
			},
			set: function(newInput) {
				if (this.selfAnalysisDone !== true) throw Error("Missing <performSelfAnalysis> invocation at the end of the Parser's constructor.");
				this.reset();
				this.tokVector = newInput;
				this.tokVectorLength = newInput.length;
			},
			enumerable: false,
			configurable: true
		});
		LexerAdapter.prototype.SKIP_TOKEN = function() {
			if (this.currIdx <= this.tokVector.length - 2) {
				this.consumeToken();
				return this.LA(1);
			} else return END_OF_FILE;
		};
		LexerAdapter.prototype.LA = function(howMuch) {
			var soughtIdx = this.currIdx + howMuch;
			if (soughtIdx < 0 || this.tokVectorLength <= soughtIdx) return END_OF_FILE;
			else return this.tokVector[soughtIdx];
		};
		LexerAdapter.prototype.consumeToken = function() {
			this.currIdx++;
		};
		LexerAdapter.prototype.exportLexerState = function() {
			return this.currIdx;
		};
		LexerAdapter.prototype.importLexerState = function(newState) {
			this.currIdx = newState;
		};
		LexerAdapter.prototype.resetLexerState = function() {
			this.currIdx = -1;
		};
		LexerAdapter.prototype.moveToTerminatedState = function() {
			this.currIdx = this.tokVector.length - 1;
		};
		LexerAdapter.prototype.getLexerPosition = function() {
			return this.exportLexerState();
		};
		return LexerAdapter;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/recognizer_api.js
var RecognizerApi;
var init_recognizer_api = __esmMin((() => {
	init_utils();
	init_exceptions_public();
	init_parser();
	init_errors_public();
	init_checks();
	init_gast_public();
	RecognizerApi = function() {
		function RecognizerApi() {}
		RecognizerApi.prototype.ACTION = function(impl) {
			return impl.call(this);
		};
		RecognizerApi.prototype.consume = function(idx, tokType, options) {
			return this.consumeInternal(tokType, idx, options);
		};
		RecognizerApi.prototype.subrule = function(idx, ruleToCall, options) {
			return this.subruleInternal(ruleToCall, idx, options);
		};
		RecognizerApi.prototype.option = function(idx, actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, idx);
		};
		RecognizerApi.prototype.or = function(idx, altsOrOpts) {
			return this.orInternal(altsOrOpts, idx);
		};
		RecognizerApi.prototype.many = function(idx, actionORMethodDef) {
			return this.manyInternal(idx, actionORMethodDef);
		};
		RecognizerApi.prototype.atLeastOne = function(idx, actionORMethodDef) {
			return this.atLeastOneInternal(idx, actionORMethodDef);
		};
		RecognizerApi.prototype.CONSUME = function(tokType, options) {
			return this.consumeInternal(tokType, 0, options);
		};
		RecognizerApi.prototype.CONSUME1 = function(tokType, options) {
			return this.consumeInternal(tokType, 1, options);
		};
		RecognizerApi.prototype.CONSUME2 = function(tokType, options) {
			return this.consumeInternal(tokType, 2, options);
		};
		RecognizerApi.prototype.CONSUME3 = function(tokType, options) {
			return this.consumeInternal(tokType, 3, options);
		};
		RecognizerApi.prototype.CONSUME4 = function(tokType, options) {
			return this.consumeInternal(tokType, 4, options);
		};
		RecognizerApi.prototype.CONSUME5 = function(tokType, options) {
			return this.consumeInternal(tokType, 5, options);
		};
		RecognizerApi.prototype.CONSUME6 = function(tokType, options) {
			return this.consumeInternal(tokType, 6, options);
		};
		RecognizerApi.prototype.CONSUME7 = function(tokType, options) {
			return this.consumeInternal(tokType, 7, options);
		};
		RecognizerApi.prototype.CONSUME8 = function(tokType, options) {
			return this.consumeInternal(tokType, 8, options);
		};
		RecognizerApi.prototype.CONSUME9 = function(tokType, options) {
			return this.consumeInternal(tokType, 9, options);
		};
		RecognizerApi.prototype.SUBRULE = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 0, options);
		};
		RecognizerApi.prototype.SUBRULE1 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 1, options);
		};
		RecognizerApi.prototype.SUBRULE2 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 2, options);
		};
		RecognizerApi.prototype.SUBRULE3 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 3, options);
		};
		RecognizerApi.prototype.SUBRULE4 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 4, options);
		};
		RecognizerApi.prototype.SUBRULE5 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 5, options);
		};
		RecognizerApi.prototype.SUBRULE6 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 6, options);
		};
		RecognizerApi.prototype.SUBRULE7 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 7, options);
		};
		RecognizerApi.prototype.SUBRULE8 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 8, options);
		};
		RecognizerApi.prototype.SUBRULE9 = function(ruleToCall, options) {
			return this.subruleInternal(ruleToCall, 9, options);
		};
		RecognizerApi.prototype.OPTION = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 0);
		};
		RecognizerApi.prototype.OPTION1 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 1);
		};
		RecognizerApi.prototype.OPTION2 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 2);
		};
		RecognizerApi.prototype.OPTION3 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 3);
		};
		RecognizerApi.prototype.OPTION4 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 4);
		};
		RecognizerApi.prototype.OPTION5 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 5);
		};
		RecognizerApi.prototype.OPTION6 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 6);
		};
		RecognizerApi.prototype.OPTION7 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 7);
		};
		RecognizerApi.prototype.OPTION8 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 8);
		};
		RecognizerApi.prototype.OPTION9 = function(actionORMethodDef) {
			return this.optionInternal(actionORMethodDef, 9);
		};
		RecognizerApi.prototype.OR = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 0);
		};
		RecognizerApi.prototype.OR1 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 1);
		};
		RecognizerApi.prototype.OR2 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 2);
		};
		RecognizerApi.prototype.OR3 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 3);
		};
		RecognizerApi.prototype.OR4 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 4);
		};
		RecognizerApi.prototype.OR5 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 5);
		};
		RecognizerApi.prototype.OR6 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 6);
		};
		RecognizerApi.prototype.OR7 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 7);
		};
		RecognizerApi.prototype.OR8 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 8);
		};
		RecognizerApi.prototype.OR9 = function(altsOrOpts) {
			return this.orInternal(altsOrOpts, 9);
		};
		RecognizerApi.prototype.MANY = function(actionORMethodDef) {
			this.manyInternal(0, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY1 = function(actionORMethodDef) {
			this.manyInternal(1, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY2 = function(actionORMethodDef) {
			this.manyInternal(2, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY3 = function(actionORMethodDef) {
			this.manyInternal(3, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY4 = function(actionORMethodDef) {
			this.manyInternal(4, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY5 = function(actionORMethodDef) {
			this.manyInternal(5, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY6 = function(actionORMethodDef) {
			this.manyInternal(6, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY7 = function(actionORMethodDef) {
			this.manyInternal(7, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY8 = function(actionORMethodDef) {
			this.manyInternal(8, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY9 = function(actionORMethodDef) {
			this.manyInternal(9, actionORMethodDef);
		};
		RecognizerApi.prototype.MANY_SEP = function(options) {
			this.manySepFirstInternal(0, options);
		};
		RecognizerApi.prototype.MANY_SEP1 = function(options) {
			this.manySepFirstInternal(1, options);
		};
		RecognizerApi.prototype.MANY_SEP2 = function(options) {
			this.manySepFirstInternal(2, options);
		};
		RecognizerApi.prototype.MANY_SEP3 = function(options) {
			this.manySepFirstInternal(3, options);
		};
		RecognizerApi.prototype.MANY_SEP4 = function(options) {
			this.manySepFirstInternal(4, options);
		};
		RecognizerApi.prototype.MANY_SEP5 = function(options) {
			this.manySepFirstInternal(5, options);
		};
		RecognizerApi.prototype.MANY_SEP6 = function(options) {
			this.manySepFirstInternal(6, options);
		};
		RecognizerApi.prototype.MANY_SEP7 = function(options) {
			this.manySepFirstInternal(7, options);
		};
		RecognizerApi.prototype.MANY_SEP8 = function(options) {
			this.manySepFirstInternal(8, options);
		};
		RecognizerApi.prototype.MANY_SEP9 = function(options) {
			this.manySepFirstInternal(9, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE = function(actionORMethodDef) {
			this.atLeastOneInternal(0, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE1 = function(actionORMethodDef) {
			return this.atLeastOneInternal(1, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE2 = function(actionORMethodDef) {
			this.atLeastOneInternal(2, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE3 = function(actionORMethodDef) {
			this.atLeastOneInternal(3, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE4 = function(actionORMethodDef) {
			this.atLeastOneInternal(4, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE5 = function(actionORMethodDef) {
			this.atLeastOneInternal(5, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE6 = function(actionORMethodDef) {
			this.atLeastOneInternal(6, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE7 = function(actionORMethodDef) {
			this.atLeastOneInternal(7, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE8 = function(actionORMethodDef) {
			this.atLeastOneInternal(8, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE9 = function(actionORMethodDef) {
			this.atLeastOneInternal(9, actionORMethodDef);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP = function(options) {
			this.atLeastOneSepFirstInternal(0, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP1 = function(options) {
			this.atLeastOneSepFirstInternal(1, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP2 = function(options) {
			this.atLeastOneSepFirstInternal(2, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP3 = function(options) {
			this.atLeastOneSepFirstInternal(3, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP4 = function(options) {
			this.atLeastOneSepFirstInternal(4, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP5 = function(options) {
			this.atLeastOneSepFirstInternal(5, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP6 = function(options) {
			this.atLeastOneSepFirstInternal(6, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP7 = function(options) {
			this.atLeastOneSepFirstInternal(7, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP8 = function(options) {
			this.atLeastOneSepFirstInternal(8, options);
		};
		RecognizerApi.prototype.AT_LEAST_ONE_SEP9 = function(options) {
			this.atLeastOneSepFirstInternal(9, options);
		};
		RecognizerApi.prototype.RULE = function(name, implementation, config) {
			if (config === void 0) config = DEFAULT_RULE_CONFIG;
			if (contains(this.definedRulesNames, name)) {
				var error = {
					message: defaultGrammarValidatorErrorProvider.buildDuplicateRuleNameError({
						topLevelRule: name,
						grammarName: this.className
					}),
					type: ParserDefinitionErrorType.DUPLICATE_RULE_NAME,
					ruleName: name
				};
				this.definitionErrors.push(error);
			}
			this.definedRulesNames.push(name);
			var ruleImplementation = this.defineRule(name, implementation, config);
			this[name] = ruleImplementation;
			return ruleImplementation;
		};
		RecognizerApi.prototype.OVERRIDE_RULE = function(name, impl, config) {
			if (config === void 0) config = DEFAULT_RULE_CONFIG;
			var ruleErrors = [];
			ruleErrors = ruleErrors.concat(validateRuleIsOverridden(name, this.definedRulesNames, this.className));
			this.definitionErrors.push.apply(this.definitionErrors, ruleErrors);
			var ruleImplementation = this.defineRule(name, impl, config);
			this[name] = ruleImplementation;
			return ruleImplementation;
		};
		RecognizerApi.prototype.BACKTRACK = function(grammarRule, args) {
			return function() {
				this.isBackTrackingStack.push(1);
				var orgState = this.saveRecogState();
				try {
					grammarRule.apply(this, args);
					return true;
				} catch (e) {
					if (isRecognitionException(e)) return false;
					else throw e;
				} finally {
					this.reloadRecogState(orgState);
					this.isBackTrackingStack.pop();
				}
			};
		};
		RecognizerApi.prototype.getGAstProductions = function() {
			return this.gastProductionsCache;
		};
		RecognizerApi.prototype.getSerializedGastProductions = function() {
			return serializeGrammar(values(this.gastProductionsCache));
		};
		return RecognizerApi;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/recognizer_engine.js
var RecognizerEngine;
var init_recognizer_engine = __esmMin((() => {
	init_utils();
	init_keys();
	init_exceptions_public();
	init_lookahead();
	init_interpreter();
	init_parser();
	init_recoverable();
	init_tokens_public();
	init_tokens();
	init_lang_extensions();
	RecognizerEngine = function() {
		function RecognizerEngine() {}
		RecognizerEngine.prototype.initRecognizerEngine = function(tokenVocabulary, config) {
			this.className = classNameFromInstance(this);
			this.shortRuleNameToFull = {};
			this.fullRuleNameToShort = {};
			this.ruleShortNameIdx = 256;
			this.tokenMatcher = tokenStructuredMatcherNoCategories;
			this.definedRulesNames = [];
			this.tokensMap = {};
			this.isBackTrackingStack = [];
			this.RULE_STACK = [];
			this.RULE_OCCURRENCE_STACK = [];
			this.gastProductionsCache = {};
			if (has(config, "serializedGrammar")) throw Error("The Parser's configuration can no longer contain a <serializedGrammar> property.\n	See: https://chevrotain.io/docs/changes/BREAKING_CHANGES.html#_6-0-0\n	For Further details.");
			if (isArray(tokenVocabulary)) {
				if (isEmpty(tokenVocabulary)) throw Error("A Token Vocabulary cannot be empty.\n	Note that the first argument for the parser constructor\n	is no longer a Token vector (since v4.0).");
				if (typeof tokenVocabulary[0].startOffset === "number") throw Error("The Parser constructor no longer accepts a token vector as the first argument.\n	See: https://chevrotain.io/docs/changes/BREAKING_CHANGES.html#_4-0-0\n	For Further details.");
			}
			if (isArray(tokenVocabulary)) this.tokensMap = reduce(tokenVocabulary, function(acc, tokType) {
				acc[tokType.name] = tokType;
				return acc;
			}, {});
			else if (has(tokenVocabulary, "modes") && every(flatten(values(tokenVocabulary.modes)), isTokenType)) {
				var uniqueTokens = uniq(flatten(values(tokenVocabulary.modes)));
				this.tokensMap = reduce(uniqueTokens, function(acc, tokType) {
					acc[tokType.name] = tokType;
					return acc;
				}, {});
			} else if (isObject(tokenVocabulary)) this.tokensMap = cloneObj(tokenVocabulary);
			else throw new Error("<tokensDictionary> argument must be An Array of Token constructors, A dictionary of Token constructors or an IMultiModeLexerDefinition");
			this.tokensMap["EOF"] = EOF;
			var noTokenCategoriesUsed = every(values(tokenVocabulary), function(tokenConstructor) {
				return isEmpty(tokenConstructor.categoryMatches);
			});
			this.tokenMatcher = noTokenCategoriesUsed ? tokenStructuredMatcherNoCategories : tokenStructuredMatcher;
			augmentTokenTypes(values(this.tokensMap));
		};
		RecognizerEngine.prototype.defineRule = function(ruleName, impl, config) {
			if (this.selfAnalysisDone) throw Error("Grammar rule <" + ruleName + "> may not be defined after the 'performSelfAnalysis' method has been called'\nMake sure that all grammar rule definitions are done before 'performSelfAnalysis' is called.");
			var resyncEnabled = has(config, "resyncEnabled") ? config.resyncEnabled : DEFAULT_RULE_CONFIG.resyncEnabled;
			var recoveryValueFunc = has(config, "recoveryValueFunc") ? config.recoveryValueFunc : DEFAULT_RULE_CONFIG.recoveryValueFunc;
			var shortName = this.ruleShortNameIdx << 12;
			this.ruleShortNameIdx++;
			this.shortRuleNameToFull[shortName] = ruleName;
			this.fullRuleNameToShort[ruleName] = shortName;
			function invokeRuleWithTry(args) {
				try {
					if (this.outputCst === true) {
						impl.apply(this, args);
						var cst = this.CST_STACK[this.CST_STACK.length - 1];
						this.cstPostRule(cst);
						return cst;
					} else return impl.apply(this, args);
				} catch (e) {
					return this.invokeRuleCatch(e, resyncEnabled, recoveryValueFunc);
				} finally {
					this.ruleFinallyStateUpdate();
				}
			}
			var wrappedGrammarRule = function(idxInCallingRule, args) {
				if (idxInCallingRule === void 0) idxInCallingRule = 0;
				this.ruleInvocationStateUpdate(shortName, ruleName, idxInCallingRule);
				return invokeRuleWithTry.call(this, args);
			};
			var ruleNamePropName = "ruleName";
			wrappedGrammarRule[ruleNamePropName] = ruleName;
			wrappedGrammarRule["originalGrammarAction"] = impl;
			return wrappedGrammarRule;
		};
		RecognizerEngine.prototype.invokeRuleCatch = function(e, resyncEnabledConfig, recoveryValueFunc) {
			var isFirstInvokedRule = this.RULE_STACK.length === 1;
			var reSyncEnabled = resyncEnabledConfig && !this.isBackTracking() && this.recoveryEnabled;
			if (isRecognitionException(e)) {
				var recogError = e;
				if (reSyncEnabled) {
					var reSyncTokType = this.findReSyncTokenType();
					if (this.isInCurrentRuleReSyncSet(reSyncTokType)) {
						recogError.resyncedTokens = this.reSyncTo(reSyncTokType);
						if (this.outputCst) {
							var partialCstResult = this.CST_STACK[this.CST_STACK.length - 1];
							partialCstResult.recoveredNode = true;
							return partialCstResult;
						} else return recoveryValueFunc();
					} else {
						if (this.outputCst) {
							var partialCstResult = this.CST_STACK[this.CST_STACK.length - 1];
							partialCstResult.recoveredNode = true;
							recogError.partialCstResult = partialCstResult;
						}
						throw recogError;
					}
				} else if (isFirstInvokedRule) {
					this.moveToTerminatedState();
					return recoveryValueFunc();
				} else throw recogError;
			} else throw e;
		};
		RecognizerEngine.prototype.optionInternal = function(actionORMethodDef, occurrence) {
			var key = this.getKeyForAutomaticLookahead(512, occurrence);
			return this.optionInternalLogic(actionORMethodDef, occurrence, key);
		};
		RecognizerEngine.prototype.optionInternalLogic = function(actionORMethodDef, occurrence, key) {
			var _this = this;
			var lookAheadFunc = this.getLaFuncFromCache(key);
			var action;
			var predicate;
			if (actionORMethodDef.DEF !== void 0) {
				action = actionORMethodDef.DEF;
				predicate = actionORMethodDef.GATE;
				if (predicate !== void 0) {
					var orgLookaheadFunction_1 = lookAheadFunc;
					lookAheadFunc = function() {
						return predicate.call(_this) && orgLookaheadFunction_1.call(_this);
					};
				}
			} else action = actionORMethodDef;
			if (lookAheadFunc.call(this) === true) return action.call(this);
		};
		RecognizerEngine.prototype.atLeastOneInternal = function(prodOccurrence, actionORMethodDef) {
			var laKey = this.getKeyForAutomaticLookahead(AT_LEAST_ONE_IDX, prodOccurrence);
			return this.atLeastOneInternalLogic(prodOccurrence, actionORMethodDef, laKey);
		};
		RecognizerEngine.prototype.atLeastOneInternalLogic = function(prodOccurrence, actionORMethodDef, key) {
			var _this = this;
			var lookAheadFunc = this.getLaFuncFromCache(key);
			var action;
			var predicate;
			if (actionORMethodDef.DEF !== void 0) {
				action = actionORMethodDef.DEF;
				predicate = actionORMethodDef.GATE;
				if (predicate !== void 0) {
					var orgLookaheadFunction_2 = lookAheadFunc;
					lookAheadFunc = function() {
						return predicate.call(_this) && orgLookaheadFunction_2.call(_this);
					};
				}
			} else action = actionORMethodDef;
			if (lookAheadFunc.call(this) === true) {
				var notStuck = this.doSingleRepetition(action);
				while (lookAheadFunc.call(this) === true && notStuck === true) notStuck = this.doSingleRepetition(action);
			} else throw this.raiseEarlyExitException(prodOccurrence, PROD_TYPE.REPETITION_MANDATORY, actionORMethodDef.ERR_MSG);
			this.attemptInRepetitionRecovery(this.atLeastOneInternal, [prodOccurrence, actionORMethodDef], lookAheadFunc, AT_LEAST_ONE_IDX, prodOccurrence, NextTerminalAfterAtLeastOneWalker);
		};
		RecognizerEngine.prototype.atLeastOneSepFirstInternal = function(prodOccurrence, options) {
			var laKey = this.getKeyForAutomaticLookahead(AT_LEAST_ONE_SEP_IDX, prodOccurrence);
			this.atLeastOneSepFirstInternalLogic(prodOccurrence, options, laKey);
		};
		RecognizerEngine.prototype.atLeastOneSepFirstInternalLogic = function(prodOccurrence, options, key) {
			var _this = this;
			var action = options.DEF;
			var separator = options.SEP;
			if (this.getLaFuncFromCache(key).call(this) === true) {
				action.call(this);
				var separatorLookAheadFunc = function() {
					return _this.tokenMatcher(_this.LA(1), separator);
				};
				while (this.tokenMatcher(this.LA(1), separator) === true) {
					this.CONSUME(separator);
					action.call(this);
				}
				this.attemptInRepetitionRecovery(this.repetitionSepSecondInternal, [
					prodOccurrence,
					separator,
					separatorLookAheadFunc,
					action,
					NextTerminalAfterAtLeastOneSepWalker
				], separatorLookAheadFunc, AT_LEAST_ONE_SEP_IDX, prodOccurrence, NextTerminalAfterAtLeastOneSepWalker);
			} else throw this.raiseEarlyExitException(prodOccurrence, PROD_TYPE.REPETITION_MANDATORY_WITH_SEPARATOR, options.ERR_MSG);
		};
		RecognizerEngine.prototype.manyInternal = function(prodOccurrence, actionORMethodDef) {
			var laKey = this.getKeyForAutomaticLookahead(768, prodOccurrence);
			return this.manyInternalLogic(prodOccurrence, actionORMethodDef, laKey);
		};
		RecognizerEngine.prototype.manyInternalLogic = function(prodOccurrence, actionORMethodDef, key) {
			var _this = this;
			var lookaheadFunction = this.getLaFuncFromCache(key);
			var action;
			var predicate;
			if (actionORMethodDef.DEF !== void 0) {
				action = actionORMethodDef.DEF;
				predicate = actionORMethodDef.GATE;
				if (predicate !== void 0) {
					var orgLookaheadFunction_3 = lookaheadFunction;
					lookaheadFunction = function() {
						return predicate.call(_this) && orgLookaheadFunction_3.call(_this);
					};
				}
			} else action = actionORMethodDef;
			var notStuck = true;
			while (lookaheadFunction.call(this) === true && notStuck === true) notStuck = this.doSingleRepetition(action);
			this.attemptInRepetitionRecovery(this.manyInternal, [prodOccurrence, actionORMethodDef], lookaheadFunction, 768, prodOccurrence, NextTerminalAfterManyWalker, notStuck);
		};
		RecognizerEngine.prototype.manySepFirstInternal = function(prodOccurrence, options) {
			var laKey = this.getKeyForAutomaticLookahead(MANY_SEP_IDX, prodOccurrence);
			this.manySepFirstInternalLogic(prodOccurrence, options, laKey);
		};
		RecognizerEngine.prototype.manySepFirstInternalLogic = function(prodOccurrence, options, key) {
			var _this = this;
			var action = options.DEF;
			var separator = options.SEP;
			if (this.getLaFuncFromCache(key).call(this) === true) {
				action.call(this);
				var separatorLookAheadFunc = function() {
					return _this.tokenMatcher(_this.LA(1), separator);
				};
				while (this.tokenMatcher(this.LA(1), separator) === true) {
					this.CONSUME(separator);
					action.call(this);
				}
				this.attemptInRepetitionRecovery(this.repetitionSepSecondInternal, [
					prodOccurrence,
					separator,
					separatorLookAheadFunc,
					action,
					NextTerminalAfterManySepWalker
				], separatorLookAheadFunc, MANY_SEP_IDX, prodOccurrence, NextTerminalAfterManySepWalker);
			}
		};
		RecognizerEngine.prototype.repetitionSepSecondInternal = function(prodOccurrence, separator, separatorLookAheadFunc, action, nextTerminalAfterWalker) {
			while (separatorLookAheadFunc()) {
				this.CONSUME(separator);
				action.call(this);
			}
			/* istanbul ignore else */
			this.attemptInRepetitionRecovery(this.repetitionSepSecondInternal, [
				prodOccurrence,
				separator,
				separatorLookAheadFunc,
				action,
				nextTerminalAfterWalker
			], separatorLookAheadFunc, AT_LEAST_ONE_SEP_IDX, prodOccurrence, nextTerminalAfterWalker);
		};
		RecognizerEngine.prototype.doSingleRepetition = function(action) {
			var beforeIteration = this.getLexerPosition();
			action.call(this);
			return this.getLexerPosition() > beforeIteration;
		};
		RecognizerEngine.prototype.orInternal = function(altsOrOpts, occurrence) {
			var laKey = this.getKeyForAutomaticLookahead(256, occurrence);
			var alts = isArray(altsOrOpts) ? altsOrOpts : altsOrOpts.DEF;
			var altIdxToTake = this.getLaFuncFromCache(laKey).call(this, alts);
			if (altIdxToTake !== void 0) return alts[altIdxToTake].ALT.call(this);
			this.raiseNoAltException(occurrence, altsOrOpts.ERR_MSG);
		};
		RecognizerEngine.prototype.ruleFinallyStateUpdate = function() {
			this.RULE_STACK.pop();
			this.RULE_OCCURRENCE_STACK.pop();
			this.cstFinallyStateUpdate();
			if (this.RULE_STACK.length === 0 && this.isAtEndOfInput() === false) {
				var firstRedundantTok = this.LA(1);
				var errMsg = this.errorMessageProvider.buildNotAllInputParsedMessage({
					firstRedundant: firstRedundantTok,
					ruleName: this.getCurrRuleFullName()
				});
				this.SAVE_ERROR(new NotAllInputParsedException(errMsg, firstRedundantTok));
			}
		};
		RecognizerEngine.prototype.subruleInternal = function(ruleToCall, idx, options) {
			var ruleResult;
			try {
				var args = options !== void 0 ? options.ARGS : void 0;
				ruleResult = ruleToCall.call(this, idx, args);
				this.cstPostNonTerminal(ruleResult, options !== void 0 && options.LABEL !== void 0 ? options.LABEL : ruleToCall.ruleName);
				return ruleResult;
			} catch (e) {
				this.subruleInternalError(e, options, ruleToCall.ruleName);
			}
		};
		RecognizerEngine.prototype.subruleInternalError = function(e, options, ruleName) {
			if (isRecognitionException(e) && e.partialCstResult !== void 0) {
				this.cstPostNonTerminal(e.partialCstResult, options !== void 0 && options.LABEL !== void 0 ? options.LABEL : ruleName);
				delete e.partialCstResult;
			}
			throw e;
		};
		RecognizerEngine.prototype.consumeInternal = function(tokType, idx, options) {
			var consumedToken;
			try {
				var nextToken = this.LA(1);
				if (this.tokenMatcher(nextToken, tokType) === true) {
					this.consumeToken();
					consumedToken = nextToken;
				} else this.consumeInternalError(tokType, nextToken, options);
			} catch (eFromConsumption) {
				consumedToken = this.consumeInternalRecovery(tokType, idx, eFromConsumption);
			}
			this.cstPostTerminal(options !== void 0 && options.LABEL !== void 0 ? options.LABEL : tokType.name, consumedToken);
			return consumedToken;
		};
		RecognizerEngine.prototype.consumeInternalError = function(tokType, nextToken, options) {
			var msg;
			var previousToken = this.LA(0);
			if (options !== void 0 && options.ERR_MSG) msg = options.ERR_MSG;
			else msg = this.errorMessageProvider.buildMismatchTokenMessage({
				expected: tokType,
				actual: nextToken,
				previous: previousToken,
				ruleName: this.getCurrRuleFullName()
			});
			throw this.SAVE_ERROR(new MismatchedTokenException(msg, nextToken, previousToken));
		};
		RecognizerEngine.prototype.consumeInternalRecovery = function(tokType, idx, eFromConsumption) {
			if (this.recoveryEnabled && eFromConsumption.name === "MismatchedTokenException" && !this.isBackTracking()) {
				var follows = this.getFollowsForInRuleRecovery(tokType, idx);
				try {
					return this.tryInRuleRecovery(tokType, follows);
				} catch (eFromInRuleRecovery) {
					if (eFromInRuleRecovery.name === "InRuleRecoveryException") throw eFromConsumption;
					else throw eFromInRuleRecovery;
				}
			} else throw eFromConsumption;
		};
		RecognizerEngine.prototype.saveRecogState = function() {
			var savedErrors = this.errors;
			var savedRuleStack = cloneArr(this.RULE_STACK);
			return {
				errors: savedErrors,
				lexerState: this.exportLexerState(),
				RULE_STACK: savedRuleStack,
				CST_STACK: this.CST_STACK
			};
		};
		RecognizerEngine.prototype.reloadRecogState = function(newState) {
			this.errors = newState.errors;
			this.importLexerState(newState.lexerState);
			this.RULE_STACK = newState.RULE_STACK;
		};
		RecognizerEngine.prototype.ruleInvocationStateUpdate = function(shortName, fullName, idxInCallingRule) {
			this.RULE_OCCURRENCE_STACK.push(idxInCallingRule);
			this.RULE_STACK.push(shortName);
			this.cstInvocationStateUpdate(fullName, shortName);
		};
		RecognizerEngine.prototype.isBackTracking = function() {
			return this.isBackTrackingStack.length !== 0;
		};
		RecognizerEngine.prototype.getCurrRuleFullName = function() {
			var shortName = this.getLastExplicitRuleShortName();
			return this.shortRuleNameToFull[shortName];
		};
		RecognizerEngine.prototype.shortRuleNameToFullName = function(shortName) {
			return this.shortRuleNameToFull[shortName];
		};
		RecognizerEngine.prototype.isAtEndOfInput = function() {
			return this.tokenMatcher(this.LA(1), EOF);
		};
		RecognizerEngine.prototype.reset = function() {
			this.resetLexerState();
			this.isBackTrackingStack = [];
			this.errors = [];
			this.RULE_STACK = [];
			this.CST_STACK = [];
			this.RULE_OCCURRENCE_STACK = [];
		};
		return RecognizerEngine;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/error_handler.js
var ErrorHandler;
var init_error_handler = __esmMin((() => {
	init_exceptions_public();
	init_utils();
	init_lookahead();
	init_parser();
	ErrorHandler = function() {
		function ErrorHandler() {}
		ErrorHandler.prototype.initErrorHandler = function(config) {
			this._errors = [];
			this.errorMessageProvider = has(config, "errorMessageProvider") ? config.errorMessageProvider : DEFAULT_PARSER_CONFIG.errorMessageProvider;
		};
		ErrorHandler.prototype.SAVE_ERROR = function(error) {
			if (isRecognitionException(error)) {
				error.context = {
					ruleStack: this.getHumanReadableRuleStack(),
					ruleOccurrenceStack: cloneArr(this.RULE_OCCURRENCE_STACK)
				};
				this._errors.push(error);
				return error;
			} else throw Error("Trying to save an Error which is not a RecognitionException");
		};
		Object.defineProperty(ErrorHandler.prototype, "errors", {
			get: function() {
				return cloneArr(this._errors);
			},
			set: function(newErrors) {
				this._errors = newErrors;
			},
			enumerable: false,
			configurable: true
		});
		ErrorHandler.prototype.raiseEarlyExitException = function(occurrence, prodType, userDefinedErrMsg) {
			var ruleName = this.getCurrRuleFullName();
			var ruleGrammar = this.getGAstProductions()[ruleName];
			var insideProdPaths = getLookaheadPathsForOptionalProd(occurrence, ruleGrammar, prodType, this.maxLookahead)[0];
			var actualTokens = [];
			for (var i = 1; i <= this.maxLookahead; i++) actualTokens.push(this.LA(i));
			var msg = this.errorMessageProvider.buildEarlyExitMessage({
				expectedIterationPaths: insideProdPaths,
				actual: actualTokens,
				previous: this.LA(0),
				customUserDescription: userDefinedErrMsg,
				ruleName
			});
			throw this.SAVE_ERROR(new EarlyExitException(msg, this.LA(1), this.LA(0)));
		};
		ErrorHandler.prototype.raiseNoAltException = function(occurrence, errMsgTypes) {
			var ruleName = this.getCurrRuleFullName();
			var ruleGrammar = this.getGAstProductions()[ruleName];
			var lookAheadPathsPerAlternative = getLookaheadPathsForOr(occurrence, ruleGrammar, this.maxLookahead);
			var actualTokens = [];
			for (var i = 1; i <= this.maxLookahead; i++) actualTokens.push(this.LA(i));
			var previousToken = this.LA(0);
			var errMsg = this.errorMessageProvider.buildNoViableAltMessage({
				expectedPathsPerAlt: lookAheadPathsPerAlternative,
				actual: actualTokens,
				previous: previousToken,
				customUserDescription: errMsgTypes,
				ruleName: this.getCurrRuleFullName()
			});
			throw this.SAVE_ERROR(new NoViableAltException(errMsg, this.LA(1), previousToken));
		};
		return ErrorHandler;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/context_assist.js
var ContentAssist;
var init_context_assist = __esmMin((() => {
	init_interpreter();
	init_utils();
	ContentAssist = function() {
		function ContentAssist() {}
		ContentAssist.prototype.initContentAssist = function() {};
		ContentAssist.prototype.computeContentAssist = function(startRuleName, precedingInput) {
			var startRuleGast = this.gastProductionsCache[startRuleName];
			if (isUndefined(startRuleGast)) throw Error("Rule ->" + startRuleName + "<- does not exist in this grammar.");
			return nextPossibleTokensAfter([startRuleGast], precedingInput, this.tokenMatcher, this.maxLookahead);
		};
		ContentAssist.prototype.getNextPossibleTokenTypes = function(grammarPath) {
			var topRuleName = first$1(grammarPath.ruleStack);
			var topProduction = this.getGAstProductions()[topRuleName];
			return new NextAfterTokenWalker(topProduction, grammarPath).startWalking();
		};
		return ContentAssist;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/gast_recorder.js
function recordProd(prodConstructor, mainProdArg, occurrence, handleSep) {
	if (handleSep === void 0) handleSep = false;
	assertMethodIdxIsValid(occurrence);
	var prevProd = peek(this.recordingProdStack);
	var grammarAction = isFunction(mainProdArg) ? mainProdArg : mainProdArg.DEF;
	var newProd = new prodConstructor({
		definition: [],
		idx: occurrence
	});
	if (handleSep) newProd.separator = mainProdArg.SEP;
	if (has(mainProdArg, "MAX_LOOKAHEAD")) newProd.maxLookahead = mainProdArg.MAX_LOOKAHEAD;
	this.recordingProdStack.push(newProd);
	grammarAction.call(this);
	prevProd.definition.push(newProd);
	this.recordingProdStack.pop();
	return RECORDING_NULL_OBJECT;
}
function recordOrProd(mainProdArg, occurrence) {
	var _this = this;
	assertMethodIdxIsValid(occurrence);
	var prevProd = peek(this.recordingProdStack);
	var hasOptions = isArray(mainProdArg) === false;
	var alts = hasOptions === false ? mainProdArg : mainProdArg.DEF;
	var newOrProd = new Alternation({
		definition: [],
		idx: occurrence,
		ignoreAmbiguities: hasOptions && mainProdArg.IGNORE_AMBIGUITIES === true
	});
	if (has(mainProdArg, "MAX_LOOKAHEAD")) newOrProd.maxLookahead = mainProdArg.MAX_LOOKAHEAD;
	newOrProd.hasPredicates = some(alts, function(currAlt) {
		return isFunction(currAlt.GATE);
	});
	prevProd.definition.push(newOrProd);
	forEach(alts, function(currAlt) {
		var currAltFlat = new Alternative({ definition: [] });
		newOrProd.definition.push(currAltFlat);
		if (has(currAlt, "IGNORE_AMBIGUITIES")) currAltFlat.ignoreAmbiguities = currAlt.IGNORE_AMBIGUITIES;
		else if (has(currAlt, "GATE")) currAltFlat.ignoreAmbiguities = true;
		_this.recordingProdStack.push(currAltFlat);
		currAlt.ALT.call(_this);
		_this.recordingProdStack.pop();
	});
	return RECORDING_NULL_OBJECT;
}
function getIdxSuffix(idx) {
	return idx === 0 ? "" : "" + idx;
}
function assertMethodIdxIsValid(idx) {
	if (idx < 0 || idx > MAX_METHOD_IDX) {
		var error = /* @__PURE__ */ new Error("Invalid DSL Method idx value: <" + idx + ">\n	" + ("Idx value must be a none negative value smaller than " + (MAX_METHOD_IDX + 1)));
		error.KNOWN_RECORDER_ERROR = true;
		throw error;
	}
}
var RECORDING_NULL_OBJECT, HANDLE_SEPARATOR, MAX_METHOD_IDX, RFT, RECORDING_PHASE_TOKEN, RECORDING_PHASE_CSTNODE, GastRecorder;
var init_gast_recorder = __esmMin((() => {
	init_utils();
	init_gast_public();
	init_lexer_public();
	init_tokens();
	init_tokens_public();
	init_parser();
	init_keys();
	RECORDING_NULL_OBJECT = { description: "This Object indicates the Parser is during Recording Phase" };
	Object.freeze(RECORDING_NULL_OBJECT);
	HANDLE_SEPARATOR = true;
	MAX_METHOD_IDX = Math.pow(2, 8) - 1;
	RFT = createToken({
		name: "RECORDING_PHASE_TOKEN",
		pattern: Lexer.NA
	});
	augmentTokenTypes([RFT]);
	RECORDING_PHASE_TOKEN = createTokenInstance(RFT, "This IToken indicates the Parser is in Recording Phase\n	See: https://chevrotain.io/docs/guide/internals.html#grammar-recording for details", -1, -1, -1, -1, -1, -1);
	Object.freeze(RECORDING_PHASE_TOKEN);
	RECORDING_PHASE_CSTNODE = {
		name: "This CSTNode indicates the Parser is in Recording Phase\n	See: https://chevrotain.io/docs/guide/internals.html#grammar-recording for details",
		children: {}
	};
	GastRecorder = function() {
		function GastRecorder() {}
		GastRecorder.prototype.initGastRecorder = function(config) {
			this.recordingProdStack = [];
			this.RECORDING_PHASE = false;
		};
		GastRecorder.prototype.enableRecording = function() {
			var _this = this;
			this.RECORDING_PHASE = true;
			this.TRACE_INIT("Enable Recording", function() {
				var _loop_1 = function(i) {
					var idx = i > 0 ? i : "";
					_this["CONSUME" + idx] = function(arg1, arg2) {
						return this.consumeInternalRecord(arg1, i, arg2);
					};
					_this["SUBRULE" + idx] = function(arg1, arg2) {
						return this.subruleInternalRecord(arg1, i, arg2);
					};
					_this["OPTION" + idx] = function(arg1) {
						return this.optionInternalRecord(arg1, i);
					};
					_this["OR" + idx] = function(arg1) {
						return this.orInternalRecord(arg1, i);
					};
					_this["MANY" + idx] = function(arg1) {
						this.manyInternalRecord(i, arg1);
					};
					_this["MANY_SEP" + idx] = function(arg1) {
						this.manySepFirstInternalRecord(i, arg1);
					};
					_this["AT_LEAST_ONE" + idx] = function(arg1) {
						this.atLeastOneInternalRecord(i, arg1);
					};
					_this["AT_LEAST_ONE_SEP" + idx] = function(arg1) {
						this.atLeastOneSepFirstInternalRecord(i, arg1);
					};
				};
				/**
				* Warning Dark Voodoo Magic upcoming!
				* We are "replacing" the public parsing DSL methods API
				* With **new** alternative implementations on the Parser **instance**
				*
				* So far this is the only way I've found to avoid performance regressions during parsing time.
				* - Approx 30% performance regression was measured on Chrome 75 Canary when attempting to replace the "internal"
				*   implementations directly instead.
				*/
				for (var i = 0; i < 10; i++) _loop_1(i);
				_this["consume"] = function(idx, arg1, arg2) {
					return this.consumeInternalRecord(arg1, idx, arg2);
				};
				_this["subrule"] = function(idx, arg1, arg2) {
					return this.subruleInternalRecord(arg1, idx, arg2);
				};
				_this["option"] = function(idx, arg1) {
					return this.optionInternalRecord(arg1, idx);
				};
				_this["or"] = function(idx, arg1) {
					return this.orInternalRecord(arg1, idx);
				};
				_this["many"] = function(idx, arg1) {
					this.manyInternalRecord(idx, arg1);
				};
				_this["atLeastOne"] = function(idx, arg1) {
					this.atLeastOneInternalRecord(idx, arg1);
				};
				_this.ACTION = _this.ACTION_RECORD;
				_this.BACKTRACK = _this.BACKTRACK_RECORD;
				_this.LA = _this.LA_RECORD;
			});
		};
		GastRecorder.prototype.disableRecording = function() {
			var _this = this;
			this.RECORDING_PHASE = false;
			this.TRACE_INIT("Deleting Recording methods", function() {
				for (var i = 0; i < 10; i++) {
					var idx = i > 0 ? i : "";
					delete _this["CONSUME" + idx];
					delete _this["SUBRULE" + idx];
					delete _this["OPTION" + idx];
					delete _this["OR" + idx];
					delete _this["MANY" + idx];
					delete _this["MANY_SEP" + idx];
					delete _this["AT_LEAST_ONE" + idx];
					delete _this["AT_LEAST_ONE_SEP" + idx];
				}
				delete _this["consume"];
				delete _this["subrule"];
				delete _this["option"];
				delete _this["or"];
				delete _this["many"];
				delete _this["atLeastOne"];
				delete _this.ACTION;
				delete _this.BACKTRACK;
				delete _this.LA;
			});
		};
		GastRecorder.prototype.ACTION_RECORD = function(impl) {};
		GastRecorder.prototype.BACKTRACK_RECORD = function(grammarRule, args) {
			return function() {
				return true;
			};
		};
		GastRecorder.prototype.LA_RECORD = function(howMuch) {
			return END_OF_FILE;
		};
		GastRecorder.prototype.topLevelRuleRecord = function(name, def) {
			try {
				var newTopLevelRule = new Rule({
					definition: [],
					name
				});
				newTopLevelRule.name = name;
				this.recordingProdStack.push(newTopLevelRule);
				def.call(this);
				this.recordingProdStack.pop();
				return newTopLevelRule;
			} catch (originalError) {
				if (originalError.KNOWN_RECORDER_ERROR !== true) try {
					originalError.message = originalError.message + "\n	 This error was thrown during the \"grammar recording phase\" For more info see:\n	https://chevrotain.io/docs/guide/internals.html#grammar-recording";
				} catch (mutabilityError) {
					throw originalError;
				}
				throw originalError;
			}
		};
		GastRecorder.prototype.optionInternalRecord = function(actionORMethodDef, occurrence) {
			return recordProd.call(this, Option, actionORMethodDef, occurrence);
		};
		GastRecorder.prototype.atLeastOneInternalRecord = function(occurrence, actionORMethodDef) {
			recordProd.call(this, RepetitionMandatory, actionORMethodDef, occurrence);
		};
		GastRecorder.prototype.atLeastOneSepFirstInternalRecord = function(occurrence, options) {
			recordProd.call(this, RepetitionMandatoryWithSeparator, options, occurrence, HANDLE_SEPARATOR);
		};
		GastRecorder.prototype.manyInternalRecord = function(occurrence, actionORMethodDef) {
			recordProd.call(this, Repetition, actionORMethodDef, occurrence);
		};
		GastRecorder.prototype.manySepFirstInternalRecord = function(occurrence, options) {
			recordProd.call(this, RepetitionWithSeparator, options, occurrence, HANDLE_SEPARATOR);
		};
		GastRecorder.prototype.orInternalRecord = function(altsOrOpts, occurrence) {
			return recordOrProd.call(this, altsOrOpts, occurrence);
		};
		GastRecorder.prototype.subruleInternalRecord = function(ruleToCall, occurrence, options) {
			assertMethodIdxIsValid(occurrence);
			if (!ruleToCall || has(ruleToCall, "ruleName") === false) {
				var error = /* @__PURE__ */ new Error("<SUBRULE" + getIdxSuffix(occurrence) + "> argument is invalid" + (" expecting a Parser method reference but got: <" + JSON.stringify(ruleToCall) + ">") + ("\n inside top level rule: <" + this.recordingProdStack[0].name + ">"));
				error.KNOWN_RECORDER_ERROR = true;
				throw error;
			}
			var prevProd = peek(this.recordingProdStack);
			var ruleName = ruleToCall["ruleName"];
			var newNoneTerminal = new NonTerminal({
				idx: occurrence,
				nonTerminalName: ruleName,
				referencedRule: void 0
			});
			prevProd.definition.push(newNoneTerminal);
			return this.outputCst ? RECORDING_PHASE_CSTNODE : RECORDING_NULL_OBJECT;
		};
		GastRecorder.prototype.consumeInternalRecord = function(tokType, occurrence, options) {
			assertMethodIdxIsValid(occurrence);
			if (!hasShortKeyProperty(tokType)) {
				var error = /* @__PURE__ */ new Error("<CONSUME" + getIdxSuffix(occurrence) + "> argument is invalid" + (" expecting a TokenType reference but got: <" + JSON.stringify(tokType) + ">") + ("\n inside top level rule: <" + this.recordingProdStack[0].name + ">"));
				error.KNOWN_RECORDER_ERROR = true;
				throw error;
			}
			var prevProd = peek(this.recordingProdStack);
			var newNoneTerminal = new Terminal({
				idx: occurrence,
				terminalType: tokType
			});
			prevProd.definition.push(newNoneTerminal);
			return RECORDING_PHASE_TOKEN;
		};
		return GastRecorder;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/traits/perf_tracer.js
var PerformanceTracer;
var init_perf_tracer = __esmMin((() => {
	init_utils();
	init_parser();
	PerformanceTracer = function() {
		function PerformanceTracer() {}
		PerformanceTracer.prototype.initPerformanceTracer = function(config) {
			if (has(config, "traceInitPerf")) {
				var userTraceInitPerf = config.traceInitPerf;
				var traceIsNumber = typeof userTraceInitPerf === "number";
				this.traceInitMaxIdent = traceIsNumber ? userTraceInitPerf : Infinity;
				this.traceInitPerf = traceIsNumber ? userTraceInitPerf > 0 : userTraceInitPerf;
			} else {
				this.traceInitMaxIdent = 0;
				this.traceInitPerf = DEFAULT_PARSER_CONFIG.traceInitPerf;
			}
			this.traceInitIndent = -1;
		};
		PerformanceTracer.prototype.TRACE_INIT = function(phaseDesc, phaseImpl) {
			if (this.traceInitPerf === true) {
				this.traceInitIndent++;
				var indent = new Array(this.traceInitIndent + 1).join("	");
				if (this.traceInitIndent < this.traceInitMaxIdent) console.log(indent + "--> <" + phaseDesc + ">");
				var _a = timer(phaseImpl), time = _a.time, value = _a.value;
				/* istanbul ignore next - Difficult to reproduce specific performance behavior (>10ms) in tests */
				var traceMethod = time > 10 ? console.warn : console.log;
				if (this.traceInitIndent < this.traceInitMaxIdent) traceMethod(indent + "<-- <" + phaseDesc + "> time: " + time + "ms");
				this.traceInitIndent--;
				return value;
			} else return phaseImpl();
		};
		return PerformanceTracer;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/parse/parser/parser.js
function EMPTY_ALT(value) {
	if (value === void 0) value = void 0;
	return function() {
		return value;
	};
}
var __extends, END_OF_FILE, DEFAULT_PARSER_CONFIG, DEFAULT_RULE_CONFIG, ParserDefinitionErrorType, Parser$1, CstParser, EmbeddedActionsParser;
var init_parser = __esmMin((() => {
	init_utils();
	init_follow();
	init_tokens_public();
	init_errors_public();
	init_gast_resolver_public();
	init_recoverable();
	init_looksahead();
	init_tree_builder();
	init_lexer_adapter();
	init_recognizer_api();
	init_recognizer_engine();
	init_error_handler();
	init_context_assist();
	init_gast_recorder();
	init_perf_tracer();
	__extends = (function() {
		var extendStatics = function(d, b) {
			extendStatics = Object.setPrototypeOf || { __proto__: [] } instanceof Array && function(d, b) {
				d.__proto__ = b;
			} || function(d, b) {
				for (var p in b) if (Object.prototype.hasOwnProperty.call(b, p)) d[p] = b[p];
			};
			return extendStatics(d, b);
		};
		return function(d, b) {
			extendStatics(d, b);
			function __() {
				this.constructor = d;
			}
			d.prototype = b === null ? Object.create(b) : (__.prototype = b.prototype, new __());
		};
	})();
	END_OF_FILE = createTokenInstance(EOF, "", NaN, NaN, NaN, NaN, NaN, NaN);
	Object.freeze(END_OF_FILE);
	DEFAULT_PARSER_CONFIG = Object.freeze({
		recoveryEnabled: false,
		maxLookahead: 3,
		dynamicTokensEnabled: false,
		outputCst: true,
		errorMessageProvider: defaultParserErrorProvider,
		nodeLocationTracking: "none",
		traceInitPerf: false,
		skipValidations: false
	});
	DEFAULT_RULE_CONFIG = Object.freeze({
		recoveryValueFunc: function() {},
		resyncEnabled: true
	});
	(function(ParserDefinitionErrorType) {
		ParserDefinitionErrorType[ParserDefinitionErrorType["INVALID_RULE_NAME"] = 0] = "INVALID_RULE_NAME";
		ParserDefinitionErrorType[ParserDefinitionErrorType["DUPLICATE_RULE_NAME"] = 1] = "DUPLICATE_RULE_NAME";
		ParserDefinitionErrorType[ParserDefinitionErrorType["INVALID_RULE_OVERRIDE"] = 2] = "INVALID_RULE_OVERRIDE";
		ParserDefinitionErrorType[ParserDefinitionErrorType["DUPLICATE_PRODUCTIONS"] = 3] = "DUPLICATE_PRODUCTIONS";
		ParserDefinitionErrorType[ParserDefinitionErrorType["UNRESOLVED_SUBRULE_REF"] = 4] = "UNRESOLVED_SUBRULE_REF";
		ParserDefinitionErrorType[ParserDefinitionErrorType["LEFT_RECURSION"] = 5] = "LEFT_RECURSION";
		ParserDefinitionErrorType[ParserDefinitionErrorType["NONE_LAST_EMPTY_ALT"] = 6] = "NONE_LAST_EMPTY_ALT";
		ParserDefinitionErrorType[ParserDefinitionErrorType["AMBIGUOUS_ALTS"] = 7] = "AMBIGUOUS_ALTS";
		ParserDefinitionErrorType[ParserDefinitionErrorType["CONFLICT_TOKENS_RULES_NAMESPACE"] = 8] = "CONFLICT_TOKENS_RULES_NAMESPACE";
		ParserDefinitionErrorType[ParserDefinitionErrorType["INVALID_TOKEN_NAME"] = 9] = "INVALID_TOKEN_NAME";
		ParserDefinitionErrorType[ParserDefinitionErrorType["NO_NON_EMPTY_LOOKAHEAD"] = 10] = "NO_NON_EMPTY_LOOKAHEAD";
		ParserDefinitionErrorType[ParserDefinitionErrorType["AMBIGUOUS_PREFIX_ALTS"] = 11] = "AMBIGUOUS_PREFIX_ALTS";
		ParserDefinitionErrorType[ParserDefinitionErrorType["TOO_MANY_ALTS"] = 12] = "TOO_MANY_ALTS";
	})(ParserDefinitionErrorType || (ParserDefinitionErrorType = {}));
	Parser$1 = function() {
		function Parser(tokenVocabulary, config) {
			this.definitionErrors = [];
			this.selfAnalysisDone = false;
			var that = this;
			that.initErrorHandler(config);
			that.initLexerAdapter();
			that.initLooksAhead(config);
			that.initRecognizerEngine(tokenVocabulary, config);
			that.initRecoverable(config);
			that.initTreeBuilder(config);
			that.initContentAssist();
			that.initGastRecorder(config);
			that.initPerformanceTracer(config);
			if (has(config, "ignoredIssues")) throw new Error("The <ignoredIssues> IParserConfig property has been deprecated.\n	Please use the <IGNORE_AMBIGUITIES> flag on the relevant DSL method instead.\n	See: https://chevrotain.io/docs/guide/resolving_grammar_errors.html#IGNORING_AMBIGUITIES\n	For further details.");
			this.skipValidations = has(config, "skipValidations") ? config.skipValidations : DEFAULT_PARSER_CONFIG.skipValidations;
		}
		/**
		*  @deprecated use the **instance** method with the same name instead
		*/
		Parser.performSelfAnalysis = function(parserInstance) {
			throw Error("The **static** `performSelfAnalysis` method has been deprecated.	\nUse the **instance** method with the same name instead.");
		};
		Parser.prototype.performSelfAnalysis = function() {
			var _this = this;
			this.TRACE_INIT("performSelfAnalysis", function() {
				var defErrorsMsgs;
				_this.selfAnalysisDone = true;
				var className = _this.className;
				_this.TRACE_INIT("toFastProps", function() {
					toFastProperties(_this);
				});
				_this.TRACE_INIT("Grammar Recording", function() {
					try {
						_this.enableRecording();
						forEach(_this.definedRulesNames, function(currRuleName) {
							var originalGrammarAction = _this[currRuleName]["originalGrammarAction"];
							var recordedRuleGast = void 0;
							_this.TRACE_INIT(currRuleName + " Rule", function() {
								recordedRuleGast = _this.topLevelRuleRecord(currRuleName, originalGrammarAction);
							});
							_this.gastProductionsCache[currRuleName] = recordedRuleGast;
						});
					} finally {
						_this.disableRecording();
					}
				});
				var resolverErrors = [];
				_this.TRACE_INIT("Grammar Resolving", function() {
					resolverErrors = resolveGrammar({ rules: values(_this.gastProductionsCache) });
					_this.definitionErrors.push.apply(_this.definitionErrors, resolverErrors);
				});
				_this.TRACE_INIT("Grammar Validations", function() {
					if (isEmpty(resolverErrors) && _this.skipValidations === false) {
						var validationErrors = validateGrammar({
							rules: values(_this.gastProductionsCache),
							maxLookahead: _this.maxLookahead,
							tokenTypes: values(_this.tokensMap),
							errMsgProvider: defaultGrammarValidatorErrorProvider,
							grammarName: className
						});
						_this.definitionErrors.push.apply(_this.definitionErrors, validationErrors);
					}
				});
				if (isEmpty(_this.definitionErrors)) {
					if (_this.recoveryEnabled) _this.TRACE_INIT("computeAllProdsFollows", function() {
						_this.resyncFollows = computeAllProdsFollows(values(_this.gastProductionsCache));
					});
					_this.TRACE_INIT("ComputeLookaheadFunctions", function() {
						_this.preComputeLookaheadFunctions(values(_this.gastProductionsCache));
					});
				}
				if (!Parser.DEFER_DEFINITION_ERRORS_HANDLING && !isEmpty(_this.definitionErrors)) {
					defErrorsMsgs = map(_this.definitionErrors, function(defError) {
						return defError.message;
					});
					throw new Error("Parser Definition Errors detected:\n " + defErrorsMsgs.join("\n-------------------------------\n"));
				}
			});
		};
		Parser.DEFER_DEFINITION_ERRORS_HANDLING = false;
		return Parser;
	}();
	applyMixins(Parser$1, [
		Recoverable,
		LooksAhead,
		TreeBuilder,
		LexerAdapter,
		RecognizerEngine,
		RecognizerApi,
		ErrorHandler,
		ContentAssist,
		GastRecorder,
		PerformanceTracer
	]);
	CstParser = function(_super) {
		__extends(CstParser, _super);
		function CstParser(tokenVocabulary, config) {
			if (config === void 0) config = DEFAULT_PARSER_CONFIG;
			var _this = this;
			var configClone = cloneObj(config);
			configClone.outputCst = true;
			_this = _super.call(this, tokenVocabulary, configClone) || this;
			return _this;
		}
		return CstParser;
	}(Parser$1);
	EmbeddedActionsParser = function(_super) {
		__extends(EmbeddedActionsParser, _super);
		function EmbeddedActionsParser(tokenVocabulary, config) {
			if (config === void 0) config = DEFAULT_PARSER_CONFIG;
			var _this = this;
			var configClone = cloneObj(config);
			configClone.outputCst = false;
			_this = _super.call(this, tokenVocabulary, configClone) || this;
			return _this;
		}
		return EmbeddedActionsParser;
	}(Parser$1);
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/diagrams/render_public.js
function createSyntaxDiagramsCode(grammar, _a) {
	var _b = _a === void 0 ? {} : _a, _c = _b.resourceBase, resourceBase = _c === void 0 ? "https://unpkg.com/chevrotain@" + VERSION$1 + "/diagrams/" : _c, _d = _b.css, css = _d === void 0 ? "https://unpkg.com/chevrotain@" + VERSION$1 + "/diagrams/diagrams.css" : _d;
	var header = "\n<!-- This is a generated file -->\n<!DOCTYPE html>\n<meta charset=\"utf-8\">\n<style>\n  body {\n    background-color: hsl(30, 20%, 95%)\n  }\n</style>\n\n";
	var cssHtml = "\n<link rel='stylesheet' href='" + css + "'>\n";
	var scripts = "\n<script src='" + resourceBase + "vendor/railroad-diagrams.js'><\/script>\n<script src='" + resourceBase + "src/diagrams_builder.js'><\/script>\n<script src='" + resourceBase + "src/diagrams_behavior.js'><\/script>\n<script src='" + resourceBase + "src/main.js'><\/script>\n";
	var diagramsDiv = "\n<div id=\"diagrams\" align=\"center\"></div>    \n";
	var serializedGrammar = "\n<script>\n    window.serializedGrammar = " + JSON.stringify(grammar, null, "  ") + ";\n<\/script>\n";
	return header + cssHtml + scripts + diagramsDiv + serializedGrammar + "\n<script>\n    var diagramsDiv = document.getElementById(\"diagrams\");\n    main.drawDiagramsFromSerializedGrammar(serializedGrammar, diagramsDiv);\n<\/script>\n";
}
var init_render_public = __esmMin((() => {
	init_version();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/generate/generate.js
function genUmdModule(options) {
	return "\n(function (root, factory) {\n    if (typeof define === 'function' && define.amd) {\n        // AMD. Register as an anonymous module.\n        define(['chevrotain'], factory);\n    } else if (typeof module === 'object' && module.exports) {\n        // Node. Does not work with strict CommonJS, but\n        // only CommonJS-like environments that support module.exports,\n        // like Node.\n        module.exports = factory(require('chevrotain'));\n    } else {\n        // Browser globals (root is window)\n        root.returnExports = factory(root.b);\n    }\n}(typeof self !== 'undefined' ? self : this, function (chevrotain) {\n\n" + genClass(options) + "\n    \nreturn {\n    " + options.name + ": " + options.name + " \n}\n}));\n";
}
function genWrapperFunction(options) {
	return "    \n" + genClass(options) + "\nreturn new " + options.name + "(tokenVocabulary, config)    \n";
}
function genClass(options) {
	return "\nfunction " + options.name + "(tokenVocabulary, config) {\n    // invoke super constructor\n    // No support for embedded actions currently, so we can 'hardcode'\n    // The use of CstParser.\n    chevrotain.CstParser.call(this, tokenVocabulary, config)\n\n    const $ = this\n\n    " + genAllRules(options.rules) + "\n\n    // very important to call this after all the rules have been defined.\n    // otherwise the parser may not work correctly as it will lack information\n    // derived during the self analysis phase.\n    this.performSelfAnalysis(this)\n}\n\n// inheritance as implemented in javascript in the previous decade... :(\n" + options.name + ".prototype = Object.create(chevrotain.CstParser.prototype)\n" + options.name + ".prototype.constructor = " + options.name + "    \n    ";
}
function genAllRules(rules) {
	return map(rules, function(currRule) {
		return genRule(currRule, 1);
	}).join("\n");
}
function genRule(prod, n) {
	var result = indent(n, "$.RULE(\"" + prod.name + "\", function() {") + NL;
	result += genDefinition(prod.definition, n + 1);
	result += indent(n + 1, "})") + NL;
	return result;
}
function genTerminal(prod, n) {
	var name = prod.terminalType.name;
	return indent(n, "$.CONSUME" + prod.idx + "(this.tokensMap." + name + ")" + NL);
}
function genNonTerminal(prod, n) {
	return indent(n, "$.SUBRULE" + prod.idx + "($." + prod.nonTerminalName + ")" + NL);
}
function genAlternation(prod, n) {
	var result = indent(n, "$.OR" + prod.idx + "([") + NL;
	var alts = map(prod.definition, function(altDef) {
		return genSingleAlt(altDef, n + 1);
	});
	result += alts.join("," + NL);
	result += NL + indent(n, "])" + NL);
	return result;
}
function genSingleAlt(prod, n) {
	var result = indent(n, "{") + NL;
	result += indent(n + 1, "ALT: function() {") + NL;
	result += genDefinition(prod.definition, n + 1);
	result += indent(n + 1, "}") + NL;
	result += indent(n, "}");
	return result;
}
function genProd(prod, n) {
	/* istanbul ignore else */
	if (prod instanceof NonTerminal) return genNonTerminal(prod, n);
	else if (prod instanceof Option) return genDSLRule("OPTION", prod, n);
	else if (prod instanceof RepetitionMandatory) return genDSLRule("AT_LEAST_ONE", prod, n);
	else if (prod instanceof RepetitionMandatoryWithSeparator) return genDSLRule("AT_LEAST_ONE_SEP", prod, n);
	else if (prod instanceof RepetitionWithSeparator) return genDSLRule("MANY_SEP", prod, n);
	else if (prod instanceof Repetition) return genDSLRule("MANY", prod, n);
	else if (prod instanceof Alternation) return genAlternation(prod, n);
	else if (prod instanceof Terminal) return genTerminal(prod, n);
	else if (prod instanceof Alternative) return genDefinition(prod.definition, n);
	else throw Error("non exhaustive match");
}
function genDSLRule(dslName, prod, n) {
	var result = indent(n, "$." + (dslName + prod.idx) + "(");
	if (prod.separator) {
		result += "{" + NL;
		result += indent(n + 1, "SEP: this.tokensMap." + prod.separator.name) + "," + NL;
		result += "DEF: " + genDefFunction(prod.definition, n + 2) + NL;
		result += indent(n, "}") + NL;
	} else result += genDefFunction(prod.definition, n + 1);
	result += indent(n, ")") + NL;
	return result;
}
function genDefFunction(definition, n) {
	var def = "function() {" + NL;
	def += genDefinition(definition, n);
	def += indent(n, "}") + NL;
	return def;
}
function genDefinition(def, n) {
	var result = "";
	forEach(def, function(prod) {
		result += genProd(prod, n + 1);
	});
	return result;
}
function indent(howMuch, text) {
	return Array(howMuch * 4 + 1).join(" ") + text;
}
var NL;
var init_generate = __esmMin((() => {
	init_utils();
	init_gast_public();
	NL = "\n";
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/generate/generate_public.js
function generateParserFactory(options) {
	var wrapperText = genWrapperFunction({
		name: options.name,
		rules: options.rules
	});
	var constructorWrapper = new Function("tokenVocabulary", "config", "chevrotain", wrapperText);
	return function(config) {
		return constructorWrapper(options.tokenVocabulary, config, (init_api(), __toCommonJS(api_exports)));
	};
}
function generateParserModule(options) {
	return genUmdModule({
		name: options.name,
		rules: options.rules
	});
}
var init_generate_public = __esmMin((() => {
	init_generate();
}));
//#endregion
//#region node_modules/fast-formula-parser/node_modules/chevrotain/lib_esm/src/api.js
var api_exports = /* @__PURE__ */ __exportAll({
	Alternation: () => Alternation,
	Alternative: () => Alternative,
	CstParser: () => CstParser,
	EMPTY_ALT: () => EMPTY_ALT,
	EOF: () => EOF,
	EarlyExitException: () => EarlyExitException,
	EmbeddedActionsParser: () => EmbeddedActionsParser,
	GAstVisitor: () => GAstVisitor,
	Lexer: () => Lexer,
	LexerDefinitionErrorType: () => LexerDefinitionErrorType,
	MismatchedTokenException: () => MismatchedTokenException,
	NoViableAltException: () => NoViableAltException,
	NonTerminal: () => NonTerminal,
	NotAllInputParsedException: () => NotAllInputParsedException,
	Option: () => Option,
	Parser: () => Parser,
	ParserDefinitionErrorType: () => ParserDefinitionErrorType,
	Repetition: () => Repetition,
	RepetitionMandatory: () => RepetitionMandatory,
	RepetitionMandatoryWithSeparator: () => RepetitionMandatoryWithSeparator,
	RepetitionWithSeparator: () => RepetitionWithSeparator,
	Rule: () => Rule,
	Terminal: () => Terminal,
	VERSION: () => VERSION$1,
	assignOccurrenceIndices: () => assignOccurrenceIndices,
	clearCache: () => clearCache,
	createSyntaxDiagramsCode: () => createSyntaxDiagramsCode,
	createToken: () => createToken,
	createTokenInstance: () => createTokenInstance,
	defaultGrammarResolverErrorProvider: () => defaultGrammarResolverErrorProvider,
	defaultGrammarValidatorErrorProvider: () => defaultGrammarValidatorErrorProvider,
	defaultLexerErrorProvider: () => defaultLexerErrorProvider,
	defaultParserErrorProvider: () => defaultParserErrorProvider,
	generateParserFactory: () => generateParserFactory,
	generateParserModule: () => generateParserModule,
	isRecognitionException: () => isRecognitionException,
	resolveGrammar: () => resolveGrammar,
	serializeGrammar: () => serializeGrammar,
	serializeProduction: () => serializeProduction,
	tokenLabel: () => tokenLabel,
	tokenMatcher: () => tokenMatcher,
	tokenName: () => tokenName,
	validateGrammar: () => validateGrammar
});
/* istanbul ignore file - tricky to import some things from this module during testing */
/* istanbul ignore next */
function clearCache() {
	console.warn("The clearCache function was 'soft' removed from the Chevrotain API.\n	 It performs no action other than printing this message.\n	 Please avoid using it as it will be completely removed in the future");
}
var Parser;
var init_api = __esmMin((() => {
	init_version();
	init_parser();
	init_lexer_public();
	init_tokens_public();
	init_errors_public();
	init_exceptions_public();
	init_lexer_errors_public();
	init_gast_public();
	init_gast_visitor_public();
	init_gast_resolver_public();
	init_render_public();
	init_generate_public();
	Parser = function() {
		function Parser() {
			throw new Error("The Parser class has been deprecated, use CstParser or EmbeddedActionsParser instead.	\nSee: https://chevrotain.io/docs/changes/BREAKING_CHANGES.html#_7-0-0");
		}
		return Parser;
	}();
}));
//#endregion
//#region node_modules/fast-formula-parser/grammar/lexing.js
var require_lexing = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var { createToken, Lexer } = (init_api(), __toCommonJS(api_exports));
	var FormulaError = require_error();
	var tokenVocabulary = {};
	var WhiteSpace = createToken({
		name: "WhiteSpace",
		pattern: /\s+/,
		group: Lexer.SKIPPED
	});
	var String = createToken({
		name: "String",
		pattern: /"(""|[^"])*"/
	});
	var SingleQuotedString = createToken({
		name: "SingleQuotedString",
		pattern: /'(''|[^'])*'/
	});
	var SheetQuoted = createToken({
		name: "SheetQuoted",
		pattern: /'((?![\\\/\[\]*?:]).)+?'!/
	});
	var Function = createToken({
		name: "Function",
		pattern: /[A-Za-z_]+[A-Za-z_0-9.]*\(/
	});
	var FormulaErrorT = createToken({
		name: "FormulaErrorT",
		pattern: /#NULL!|#DIV\/0!|#VALUE!|#NAME\?|#NUM!|#N\/A/
	});
	var RefError = createToken({
		name: "RefError",
		pattern: /#REF!/
	});
	var Name = createToken({
		name: "Name",
		pattern: /[a-zA-Z_][a-zA-Z0-9_.?]*/
	});
	var Sheet = createToken({
		name: "Sheet",
		pattern: /[A-Za-z_.\d\u007F-\uFFFF]+!/
	});
	var Cell = createToken({
		name: "Cell",
		pattern: /[$]?[A-Za-z]{1,3}[$]?[1-9][0-9]*/,
		longer_alt: Name
	});
	var Number = createToken({
		name: "Number",
		pattern: /[0-9]+[.]?[0-9]*([eE][+\-][0-9]+)?/
	});
	var Boolean = createToken({
		name: "Boolean",
		pattern: /TRUE|FALSE/i
	});
	var Column = createToken({
		name: "Column",
		pattern: /[$]?[A-Za-z]{1,3}/,
		longer_alt: Name
	});
	/**
	* Symbols and operators
	*/
	var At = createToken({
		name: "At",
		pattern: /@/
	});
	var Comma = createToken({
		name: "Comma",
		pattern: /,/
	});
	var Colon = createToken({
		name: "Colon",
		pattern: /:/
	});
	var Semicolon = createToken({
		name: "Semicolon",
		pattern: /;/
	});
	var OpenParen = createToken({
		name: "OpenParen",
		pattern: /\(/
	});
	var CloseParen = createToken({
		name: "CloseParen",
		pattern: /\)/
	});
	var OpenSquareParen = createToken({
		name: "OpenSquareParen",
		pattern: /\[/
	});
	var CloseSquareParen = createToken({
		name: "CloseSquareParen",
		pattern: /]/
	});
	createToken({
		name: "exclamationMark",
		pattern: /!/
	});
	var OpenCurlyParen = createToken({
		name: "OpenCurlyParen",
		pattern: /{/
	});
	var CloseCurlyParen = createToken({
		name: "CloseCurlyParen",
		pattern: /}/
	});
	var QuoteS = createToken({
		name: "QuoteS",
		pattern: /'/
	});
	var MulOp = createToken({
		name: "MulOp",
		pattern: /\*/
	});
	var PlusOp = createToken({
		name: "PlusOp",
		pattern: /\+/
	});
	var DivOp = createToken({
		name: "DivOp",
		pattern: /\//
	});
	var MinOp = createToken({
		name: "MinOp",
		pattern: /-/
	});
	var ConcatOp = createToken({
		name: "ConcatOp",
		pattern: /&/
	});
	var ExOp = createToken({
		name: "ExOp",
		pattern: /\^/
	});
	var PercentOp = createToken({
		name: "PercentOp",
		pattern: /%/
	});
	var GtOp = createToken({
		name: "GtOp",
		pattern: />/
	});
	var EqOp = createToken({
		name: "EqOp",
		pattern: /=/
	});
	var LtOp = createToken({
		name: "LtOp",
		pattern: /</
	});
	var allTokens = [
		WhiteSpace,
		String,
		SheetQuoted,
		SingleQuotedString,
		Function,
		FormulaErrorT,
		RefError,
		Sheet,
		Cell,
		Boolean,
		Column,
		Name,
		Number,
		At,
		Comma,
		Colon,
		Semicolon,
		OpenParen,
		CloseParen,
		OpenSquareParen,
		CloseSquareParen,
		OpenCurlyParen,
		CloseCurlyParen,
		QuoteS,
		MulOp,
		PlusOp,
		DivOp,
		MinOp,
		ConcatOp,
		ExOp,
		MulOp,
		PercentOp,
		createToken({
			name: "NeqOp",
			pattern: /<>/
		}),
		createToken({
			name: "GteOp",
			pattern: />=/
		}),
		createToken({
			name: "LteOp",
			pattern: /<=/
		}),
		GtOp,
		EqOp,
		LtOp
	];
	var SelectLexer = new Lexer(allTokens, { ensureOptimizations: true });
	allTokens.forEach((tokenType) => {
		tokenVocabulary[tokenType.name] = tokenType;
	});
	module.exports = {
		tokenVocabulary,
		lex: function(inputText) {
			const lexingResult = SelectLexer.tokenize(inputText);
			if (lexingResult.errors.length > 0) {
				const error = lexingResult.errors[0];
				const line = error.line, column = error.column;
				let msg = "\n" + inputText.split("\n")[line - 1] + "\n";
				msg += Array(column - 1).fill(" ").join("") + "^\n";
				error.message = msg + `Error at position ${line}:${column}\n` + error.message;
				error.errorLocation = {
					line,
					column
				};
				throw FormulaError.ERROR(error.message, error);
			}
			return lexingResult;
		}
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/grammar/parsing.js
var require_parsing = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var lexer = require_lexing();
	var { EmbeddedActionsParser } = (init_api(), __toCommonJS(api_exports));
	var tokenVocabulary = lexer.tokenVocabulary;
	var { String, SheetQuoted, ExcelRefFunction, ExcelConditionalRefFunction, Function, FormulaErrorT, RefError, Cell, Sheet, Name, Number, Boolean, Column, Comma, Colon, Semicolon, OpenParen, CloseParen, OpenCurlyParen, CloseCurlyParen, MulOp, PlusOp, DivOp, MinOp, ConcatOp, ExOp, PercentOp, NeqOp, GteOp, LteOp, GtOp, EqOp, LtOp } = lexer.tokenVocabulary;
	var Parsing = class extends EmbeddedActionsParser {
		/**
		*
		* @param {FormulaParser|DepParser} context
		* @param {Utils} utils
		*/
		constructor(context, utils) {
			super(tokenVocabulary, {
				outputCst: false,
				maxLookahead: 1,
				skipValidations: true
			});
			this.utils = utils;
			this.binaryOperatorsPrecedence = [
				["^"],
				["*", "/"],
				["+", "-"],
				["&"],
				[
					"<",
					">",
					"=",
					"<>",
					"<=",
					">="
				]
			];
			const $ = this;
			$.RULE("formulaWithBinaryOp", () => {
				const infixes = [];
				const values = [$.SUBRULE($.formulaWithPercentOp)];
				$.MANY(() => {
					infixes.push($.OR($.c1 || ($.c1 = [
						{ ALT: () => $.CONSUME(GtOp).image },
						{ ALT: () => $.CONSUME(EqOp).image },
						{ ALT: () => $.CONSUME(LtOp).image },
						{ ALT: () => $.CONSUME(NeqOp).image },
						{ ALT: () => $.CONSUME(GteOp).image },
						{ ALT: () => $.CONSUME(LteOp).image },
						{ ALT: () => $.CONSUME(ConcatOp).image },
						{ ALT: () => $.CONSUME(PlusOp).image },
						{ ALT: () => $.CONSUME(MinOp).image },
						{ ALT: () => $.CONSUME(MulOp).image },
						{ ALT: () => $.CONSUME(DivOp).image },
						{ ALT: () => $.CONSUME(ExOp).image }
					])));
					values.push($.SUBRULE2($.formulaWithPercentOp));
				});
				$.ACTION(() => {
					for (const ops of this.binaryOperatorsPrecedence) for (let index = 0, length = infixes.length; index < length; index++) {
						const infix = infixes[index];
						if (!ops.includes(infix)) continue;
						infixes.splice(index, 1);
						values.splice(index, 2, this.utils.applyInfix(values[index], infix, values[index + 1]));
						index--;
						length--;
					}
				});
				return values[0];
			});
			$.RULE("plusMinusOp", () => $.OR([{ ALT: () => $.CONSUME(PlusOp).image }, { ALT: () => $.CONSUME(MinOp).image }]));
			$.RULE("formulaWithPercentOp", () => {
				let value = $.SUBRULE($.formulaWithUnaryOp);
				$.OPTION(() => {
					const postfix = $.CONSUME(PercentOp).image;
					value = $.ACTION(() => this.utils.applyPostfix(value, postfix));
				});
				return value;
			});
			$.RULE("formulaWithUnaryOp", () => {
				const prefixes = [];
				$.MANY(() => {
					const op = $.OR([{ ALT: () => $.CONSUME(PlusOp).image }, { ALT: () => $.CONSUME(MinOp).image }]);
					prefixes.push(op);
				});
				const formula = $.SUBRULE($.formulaWithIntersect);
				if (prefixes.length > 0) return $.ACTION(() => this.utils.applyPrefix(prefixes, formula));
				return formula;
			});
			$.RULE("formulaWithIntersect", () => {
				let ref1 = $.SUBRULE($.formulaWithRange);
				const refs = [ref1];
				$.MANY({
					GATE: () => {
						const prevToken = $.LA(0);
						return $.LA(1).startOffset > prevToken.endOffset + 1;
					},
					DEF: () => {
						refs.push($.SUBRULE3($.formulaWithRange));
					}
				});
				if (refs.length > 1) return $.ACTION(() => $.ACTION(() => this.utils.applyIntersect(refs)));
				return ref1;
			});
			$.RULE("formulaWithRange", () => {
				const ref1 = $.SUBRULE($.formula);
				const refs = [ref1];
				$.MANY(() => {
					$.CONSUME(Colon);
					refs.push($.SUBRULE2($.formula));
				});
				if (refs.length > 1) return $.ACTION(() => $.ACTION(() => this.utils.applyRange(refs)));
				return ref1;
			});
			$.RULE("formula", () => $.OR9([
				{ ALT: () => $.SUBRULE($.referenceWithoutInfix) },
				{ ALT: () => $.SUBRULE($.paren) },
				{ ALT: () => $.SUBRULE($.constant) },
				{ ALT: () => $.SUBRULE($.functionCall) },
				{ ALT: () => $.SUBRULE($.constantArray) }
			]));
			$.RULE("paren", () => {
				$.CONSUME(OpenParen);
				let result;
				const refs = [];
				refs.push($.SUBRULE($.formulaWithBinaryOp));
				$.MANY(() => {
					$.CONSUME(Comma);
					refs.push($.SUBRULE2($.formulaWithBinaryOp));
				});
				if (refs.length > 1) result = $.ACTION(() => this.utils.applyUnion(refs));
				else result = refs[0];
				$.CONSUME(CloseParen);
				return result;
			});
			$.RULE("constantArray", () => {
				const arr = [[]];
				let currentRow = 0;
				$.CONSUME(OpenCurlyParen);
				arr[currentRow].push($.SUBRULE($.constantForArray));
				$.MANY(() => {
					const sep = $.OR([{ ALT: () => $.CONSUME(Comma).image }, { ALT: () => $.CONSUME(Semicolon).image }]);
					const constant = $.SUBRULE2($.constantForArray);
					if (sep === ",") arr[currentRow].push(constant);
					else {
						currentRow++;
						arr[currentRow] = [];
						arr[currentRow].push(constant);
					}
				});
				$.CONSUME(CloseCurlyParen);
				return $.ACTION(() => this.utils.toArray(arr));
			});
			/**
			* Used in array
			*/
			$.RULE("constantForArray", () => $.OR([
				{ ALT: () => {
					const prefix = $.OPTION(() => $.SUBRULE($.plusMinusOp));
					const image = $.CONSUME(Number).image;
					const number = $.ACTION(() => this.utils.toNumber(image));
					if (prefix) return $.ACTION(() => this.utils.applyPrefix([prefix], number));
					return number;
				} },
				{ ALT: () => {
					const str = $.CONSUME(String).image;
					return $.ACTION(() => this.utils.toString(str));
				} },
				{ ALT: () => {
					const bool = $.CONSUME(Boolean).image;
					return $.ACTION(() => this.utils.toBoolean(bool));
				} },
				{ ALT: () => {
					const err = $.CONSUME(FormulaErrorT).image;
					return $.ACTION(() => this.utils.toError(err));
				} },
				{ ALT: () => {
					const err = $.CONSUME(RefError).image;
					return $.ACTION(() => this.utils.toError(err));
				} }
			]));
			$.RULE("constant", () => $.OR([
				{ ALT: () => {
					const number = $.CONSUME(Number).image;
					return $.ACTION(() => this.utils.toNumber(number));
				} },
				{ ALT: () => {
					const str = $.CONSUME(String).image;
					return $.ACTION(() => this.utils.toString(str));
				} },
				{ ALT: () => {
					const bool = $.CONSUME(Boolean).image;
					return $.ACTION(() => this.utils.toBoolean(bool));
				} },
				{ ALT: () => {
					const err = $.CONSUME(FormulaErrorT).image;
					return $.ACTION(() => this.utils.toError(err));
				} }
			]));
			$.RULE("functionCall", () => {
				const functionName = $.CONSUME(Function).image.slice(0, -1);
				const args = $.SUBRULE($.arguments);
				$.CONSUME(CloseParen);
				return $.ACTION(() => context.callFunction(functionName, args));
			});
			$.RULE("arguments", () => {
				$.MANY2(() => {
					$.CONSUME2(Comma);
				});
				const args = [];
				$.OPTION(() => {
					args.push($.SUBRULE($.formulaWithBinaryOp));
					$.MANY(() => {
						$.CONSUME1(Comma);
						args.push(null);
						$.OPTION3(() => {
							args.pop();
							args.push($.SUBRULE2($.formulaWithBinaryOp));
						});
					});
				});
				return args;
			});
			$.RULE("referenceWithoutInfix", () => $.OR([{ ALT: () => $.SUBRULE($.referenceItem) }, { ALT: () => {
				const sheetName = $.SUBRULE($.prefixName);
				const referenceItem = $.SUBRULE2($.formulaWithRange);
				$.ACTION(() => {
					if (this.utils.isFormulaError(referenceItem)) return referenceItem;
					referenceItem.ref.sheet = sheetName;
				});
				return referenceItem;
			} }]));
			$.RULE("referenceItem", () => $.OR([
				{ ALT: () => {
					const address = $.CONSUME(Cell).image;
					return $.ACTION(() => this.utils.parseCellAddress(address));
				} },
				{ ALT: () => {
					const name = $.CONSUME(Name).image;
					return $.ACTION(() => context.getVariable(name));
				} },
				{ ALT: () => {
					const column = $.CONSUME(Column).image;
					return $.ACTION(() => this.utils.parseCol(column));
				} },
				{ ALT: () => {
					const err = $.CONSUME(RefError).image;
					return $.ACTION(() => this.utils.toError(err));
				} }
			]));
			$.RULE("prefixName", () => $.OR([{ ALT: () => $.CONSUME(Sheet).image.slice(0, -1) }, { ALT: () => $.CONSUME(SheetQuoted).image.slice(1, -2).replace(/''/g, "'") }]));
			this.performSelfAnalysis();
		}
	};
	module.exports = { Parser: Parsing };
}));
//#endregion
//#region node_modules/fast-formula-parser/grammar/utils.js
var require_utils$1 = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { Address } = require_helpers();
	var { Prefix, Postfix, Infix, Operators } = require_operators();
	var Collection = require_collection();
	var MAX_ROW = 1048576;
	var MAX_COLUMN = 16384;
	var { NotAllInputParsedException } = (init_api(), __toCommonJS(api_exports));
	var Utils = class {
		constructor(context) {
			this.context = context;
		}
		columnNameToNumber(columnName) {
			return Address.columnNameToNumber(columnName);
		}
		/**
		* Parse the cell address only.
		* @param {string} cellAddress
		* @return {{ref: {col: number, address: string, row: number}}}
		*/
		parseCellAddress(cellAddress) {
			const res = cellAddress.match(/([$]?)([A-Za-z]{1,3})([$]?)([1-9][0-9]*)/);
			return { ref: {
				address: res[0],
				col: this.columnNameToNumber(res[2]),
				row: +res[4]
			} };
		}
		parseRow(row) {
			const rowNum = +row;
			if (!Number.isInteger(rowNum)) throw Error("Row number must be integer.");
			return { ref: {
				col: void 0,
				row: +row
			} };
		}
		parseCol(col) {
			return { ref: {
				col: this.columnNameToNumber(col),
				row: void 0
			} };
		}
		parseColRange(col1, col2) {
			col1 = this.columnNameToNumber(col1);
			col2 = this.columnNameToNumber(col2);
			return { ref: {
				from: {
					col: Math.min(col1, col2),
					row: null
				},
				to: {
					col: Math.max(col1, col2),
					row: null
				}
			} };
		}
		parseRowRange(row1, row2) {
			return { ref: {
				from: {
					col: null,
					row: Math.min(row1, row2)
				},
				to: {
					col: null,
					row: Math.max(row1, row2)
				}
			} };
		}
		_applyPrefix(prefixes, val, isArray) {
			if (this.isFormulaError(val)) return val;
			return Prefix.unaryOp(prefixes, val, isArray);
		}
		async applyPrefixAsync(prefixes, value) {
			const { val, isArray } = this.extractRefValue(await value);
			return this._applyPrefix(prefixes, val, isArray);
		}
		/**
		* Apply + or - unary prefix.
		* @param {Array.<string>} prefixes
		* @param {*} value
		* @return {*}
		*/
		applyPrefix(prefixes, value) {
			if (this.context.async) return this.applyPrefixAsync(prefixes, value);
			else {
				const { val, isArray } = this.extractRefValue(value);
				return this._applyPrefix(prefixes, val, isArray);
			}
		}
		_applyPostfix(val, isArray, postfix) {
			if (this.isFormulaError(val)) return val;
			return Postfix.percentOp(val, postfix, isArray);
		}
		async applyPostfixAsync(value, postfix) {
			const { val, isArray } = this.extractRefValue(await value);
			return this._applyPostfix(val, isArray, postfix);
		}
		applyPostfix(value, postfix) {
			if (this.context.async) return this.applyPostfixAsync(value, postfix);
			else {
				const { val, isArray } = this.extractRefValue(value);
				return this._applyPostfix(val, isArray, postfix);
			}
		}
		_applyInfix(res1, infix, res2) {
			const val1 = res1.val, isArray1 = res1.isArray;
			const val2 = res2.val, isArray2 = res2.isArray;
			if (this.isFormulaError(val1)) return val1;
			if (this.isFormulaError(val2)) return val2;
			if (Operators.compareOp.includes(infix)) return Infix.compareOp(val1, infix, val2, isArray1, isArray2);
			else if (Operators.concatOp.includes(infix)) return Infix.concatOp(val1, infix, val2, isArray1, isArray2);
			else if (Operators.mathOp.includes(infix)) return Infix.mathOp(val1, infix, val2, isArray1, isArray2);
			else throw new Error(`Unrecognized infix: ${infix}`);
		}
		async applyInfixAsync(value1, infix, value2) {
			const res1 = this.extractRefValue(await value1);
			const res2 = this.extractRefValue(await value2);
			return this._applyInfix(res1, infix, res2);
		}
		applyInfix(value1, infix, value2) {
			if (this.context.async) return this.applyInfixAsync(value1, infix, value2);
			else {
				const res1 = this.extractRefValue(value1);
				const res2 = this.extractRefValue(value2);
				return this._applyInfix(res1, infix, res2);
			}
		}
		applyIntersect(refs) {
			if (this.isFormulaError(refs[0])) return refs[0];
			if (!refs[0].ref) throw Error(`Expecting a reference, but got ${refs[0]}.`);
			let maxRow, maxCol, minRow, minCol, sheet, res;
			const ref = refs.shift().ref;
			sheet = ref.sheet;
			if (!ref.from) {
				if (ref.row === void 0 || ref.col === void 0) throw Error("Cannot intersect the whole row or column.");
				maxRow = minRow = ref.row;
				maxCol = minCol = ref.col;
			} else {
				maxRow = Math.max(ref.from.row, ref.to.row);
				minRow = Math.min(ref.from.row, ref.to.row);
				maxCol = Math.max(ref.from.col, ref.to.col);
				minCol = Math.min(ref.from.col, ref.to.col);
			}
			let err;
			refs.forEach((ref) => {
				if (this.isFormulaError(ref)) return ref;
				ref = ref.ref;
				if (!ref) throw Error(`Expecting a reference, but got ${ref}.`);
				if (!ref.from) {
					if (ref.row === void 0 || ref.col === void 0) throw Error("Cannot intersect the whole row or column.");
					if (ref.row > maxRow || ref.row < minRow || ref.col > maxCol || ref.col < minCol || sheet !== ref.sheet) err = FormulaError.NULL;
					maxRow = minRow = ref.row;
					maxCol = minCol = ref.col;
				} else {
					const refMaxRow = Math.max(ref.from.row, ref.to.row);
					const refMinRow = Math.min(ref.from.row, ref.to.row);
					const refMaxCol = Math.max(ref.from.col, ref.to.col);
					const refMinCol = Math.min(ref.from.col, ref.to.col);
					if (refMinRow > maxRow || refMaxRow < minRow || refMinCol > maxCol || refMaxCol < minCol || sheet !== ref.sheet) err = FormulaError.NULL;
					maxRow = Math.min(maxRow, refMaxRow);
					minRow = Math.max(minRow, refMinRow);
					maxCol = Math.min(maxCol, refMaxCol);
					minCol = Math.max(minCol, refMinCol);
				}
			});
			if (err) return err;
			if (maxRow === minRow && maxCol === minCol) res = { ref: {
				sheet,
				row: maxRow,
				col: maxCol
			} };
			else res = { ref: {
				sheet,
				from: {
					row: minRow,
					col: minCol
				},
				to: {
					row: maxRow,
					col: maxCol
				}
			} };
			if (!res.ref.sheet) delete res.ref.sheet;
			return res;
		}
		applyUnion(refs) {
			const collection = new Collection();
			for (let i = 0; i < refs.length; i++) {
				if (this.isFormulaError(refs[i])) return refs[i];
				collection.add(this.extractRefValue(refs[i]).val, refs[i]);
			}
			return collection;
		}
		/**
		* Apply multiple references, e.g. A1:B3:C8:A:1:.....
		* @param refs
		// * @return {{ref: {from: {col: number, row: number}, to: {col: number, row: number}}}}
		*/
		applyRange(refs) {
			let res, maxRow = -1, maxCol = -1, minRow = 1048577, minCol = 16385;
			refs.forEach((ref) => {
				if (this.isFormulaError(ref)) return ref;
				if (typeof ref === "number") ref = this.parseRow(ref);
				ref = ref.ref;
				if (ref.row === void 0) {
					minRow = 1;
					maxRow = MAX_ROW;
				}
				if (ref.col === void 0) {
					minCol = 1;
					maxCol = MAX_COLUMN;
				}
				if (ref.row > maxRow) maxRow = ref.row;
				if (ref.row < minRow) minRow = ref.row;
				if (ref.col > maxCol) maxCol = ref.col;
				if (ref.col < minCol) minCol = ref.col;
			});
			if (maxRow === minRow && maxCol === minCol) res = { ref: {
				row: maxRow,
				col: maxCol
			} };
			else res = { ref: {
				from: {
					row: minRow,
					col: minCol
				},
				to: {
					row: maxRow,
					col: maxCol
				}
			} };
			return res;
		}
		/**
		* Throw away the refs, and retrieve the value.
		* @return {{val: *, isArray: boolean}}
		*/
		extractRefValue(obj) {
			let res = obj, isArray = false;
			if (Array.isArray(res)) isArray = true;
			if (obj.ref) return {
				val: this.context.retrieveRef(obj),
				isArray
			};
			return {
				val: res,
				isArray
			};
		}
		/**
		*
		* @param array
		* @return {Array}
		*/
		toArray(array) {
			return array;
		}
		/**
		* @param {string} number
		* @return {number}
		*/
		toNumber(number) {
			return Number(number);
		}
		/**
		* @param {string} string
		* @return {string}
		*/
		toString(string) {
			return string.substring(1, string.length - 1).replace(/""/g, "\"");
		}
		/**
		* @param {string} bool
		* @return {boolean}
		*/
		toBoolean(bool) {
			return bool === "TRUE";
		}
		/**
		* Parse an error.
		* @param {string} error
		* @return {string}
		*/
		toError(error) {
			return new FormulaError(error.toUpperCase());
		}
		isFormulaError(obj) {
			return obj instanceof FormulaError;
		}
		static formatChevrotainError(error, inputText) {
			let line, column, msg = "";
			if (error instanceof NotAllInputParsedException) {
				line = error.token.startLine;
				column = error.token.startColumn;
			} else {
				line = error.previousToken.startLine;
				column = error.previousToken.startColumn + 1;
			}
			msg += "\n" + inputText.split("\n")[line - 1] + "\n";
			msg += Array(column - 1).fill(" ").join("") + "^\n";
			msg += `Error at position ${line}:${column}\n` + error.message;
			error.errorLocation = {
				line,
				column
			};
			return FormulaError.ERROR(msg, error);
		}
	};
	module.exports = Utils;
}));
//#endregion
//#region node_modules/fast-formula-parser/grammar/hooks.js
var require_hooks$1 = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var TextFunctions = require_text();
	var MathFunctions = require_math();
	var TrigFunctions = require_trigonometry();
	var LogicalFunctions = require_logical();
	var EngFunctions = require_engineering();
	var ReferenceFunctions = require_reference();
	var InformationFunctions = require_information();
	var StatisticalFunctions = require_statistical();
	var DateFunctions = require_date();
	var WebFunctions = require_web();
	var FormulaError = require_error();
	var { FormulaHelpers } = require_helpers();
	var { Parser, allTokens } = require_parsing();
	var lexer = require_lexing();
	var Utils = require_utils$1();
	/**
	* A Excel Formula Parser & Evaluator
	*/
	var FormulaParser = class {
		/**
		* @param {{functions: {}, functionsNeedContext: {}, onVariable: function, onCell: function, onRange: function}} [config]
		* @param isTest - is in testing environment
		*/
		constructor(config, isTest = false) {
			this.logs = [];
			this.isTest = isTest;
			this.utils = new Utils(this);
			config = Object.assign({
				functions: {},
				functionsNeedContext: {},
				onVariable: () => null,
				onCell: () => 0,
				onRange: () => [[0]]
			}, config);
			this.onVariable = config.onVariable;
			this.functions = Object.assign({}, DateFunctions, StatisticalFunctions, InformationFunctions, ReferenceFunctions, EngFunctions, LogicalFunctions, TextFunctions, MathFunctions, TrigFunctions, WebFunctions, config.functions, config.functionsNeedContext);
			this.onRange = config.onRange;
			this.onCell = config.onCell;
			this.funsNullAs0 = Object.keys(MathFunctions).concat(Object.keys(TrigFunctions)).concat(Object.keys(LogicalFunctions)).concat(Object.keys(EngFunctions)).concat(Object.keys(ReferenceFunctions)).concat(Object.keys(StatisticalFunctions)).concat(Object.keys(DateFunctions));
			this.funsNeedContextAndNoDataRetrieve = [
				"ROW",
				"ROWS",
				"COLUMN",
				"COLUMNS",
				"SUMIF",
				"INDEX",
				"AVERAGEIF",
				"IF"
			];
			this.funsNeedContext = [
				...Object.keys(config.functionsNeedContext),
				...this.funsNeedContextAndNoDataRetrieve,
				"INDEX",
				"OFFSET",
				"INDIRECT",
				"IF",
				"CHOOSE",
				"WEBSERVICE"
			];
			this.funsPreserveRef = Object.keys(InformationFunctions);
			this.parser = new Parser(this, this.utils);
		}
		/**
		* Get all lexing token names. Webpack needs this.
		* @return {Array.<string>} - All token names that should not be minimized.
		*/
		static get allTokens() {
			return allTokens;
		}
		/**
		* Get value from the cell reference
		* @param ref
		* @return {*}
		*/
		getCell(ref) {
			if (ref.sheet == null) ref.sheet = this.position ? this.position.sheet : void 0;
			return this.onCell(ref);
		}
		/**
		* Get values from the range reference.
		* @param ref
		* @return {*}
		*/
		getRange(ref) {
			if (ref.sheet == null) ref.sheet = this.position ? this.position.sheet : void 0;
			return this.onRange(ref);
		}
		/**
		* TODO:
		* Get references or values from a user defined variable.
		* @param name
		* @return {*}
		*/
		getVariable(name) {
			const res = { ref: this.onVariable(name, this.position.sheet, this.position) };
			if (res.ref == null) return FormulaError.NAME;
			return res;
		}
		/**
		* Retrieve values from the given reference.
		* @param valueOrRef
		* @return {*}
		*/
		retrieveRef(valueOrRef) {
			if (FormulaHelpers.isRangeRef(valueOrRef)) return this.getRange(valueOrRef.ref);
			if (FormulaHelpers.isCellRef(valueOrRef)) return this.getCell(valueOrRef.ref);
			return valueOrRef;
		}
		/**
		* Call an excel function.
		* @param name - Function name.
		* @param args - Arguments that pass to the function.
		* @return {*}
		*/
		_callFunction(name, args) {
			if (name.indexOf("_xlfn.") === 0) name = name.slice(6);
			name = name.toUpperCase();
			const nullValue = this.funsNullAs0.includes(name) ? 0 : "";
			if (!this.funsNeedContextAndNoDataRetrieve.includes(name)) args = args.map((arg) => {
				if (arg === null) return {
					value: nullValue,
					isArray: false,
					omitted: true
				};
				const res = this.utils.extractRefValue(arg);
				if (this.funsPreserveRef.includes(name)) return {
					value: res.val,
					isArray: res.isArray,
					ref: arg.ref
				};
				return {
					value: res.val,
					isArray: res.isArray,
					isRangeRef: !!FormulaHelpers.isRangeRef(arg),
					isCellRef: !!FormulaHelpers.isCellRef(arg)
				};
			});
			if (this.functions[name]) {
				let res;
				try {
					if (!this.funsNeedContextAndNoDataRetrieve.includes(name) && !this.funsNeedContext.includes(name)) res = this.functions[name](...args);
					else res = this.functions[name](this, ...args);
				} catch (e) {
					if (e instanceof FormulaError) return e;
					else throw e;
				}
				if (res === void 0) {
					if (this.isTest) {
						if (!this.logs.includes(name)) this.logs.push(name);
						return {
							value: 0,
							ref: {}
						};
					}
					throw FormulaError.NOT_IMPLEMENTED(name);
				}
				return res;
			} else {
				if (this.isTest) {
					if (!this.logs.includes(name)) this.logs.push(name);
					return {
						value: 0,
						ref: {}
					};
				}
				throw FormulaError.NOT_IMPLEMENTED(name);
			}
		}
		async callFunctionAsync(name, args) {
			const awaitedArgs = [];
			for (const arg of args) awaitedArgs.push(await arg);
			const res = await this._callFunction(name, awaitedArgs);
			return FormulaHelpers.checkFunctionResult(res);
		}
		callFunction(name, args) {
			if (this.async) return this.callFunctionAsync(name, args);
			else {
				const res = this._callFunction(name, args);
				return FormulaHelpers.checkFunctionResult(res);
			}
		}
		/**
		* Return currently supported functions.
		* @return {this}
		*/
		supportedFunctions() {
			const supported = [];
			Object.keys(this.functions).forEach((fun) => {
				try {
					if (this.functions[fun](0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0) === void 0) return;
					supported.push(fun);
				} catch (e) {
					if (e instanceof Error) supported.push(fun);
				}
			});
			return supported.sort();
		}
		/**
		* Check and return the appropriate formula result.
		* @param result
		* @param {boolean} [allowReturnArray] - If the formula can return an array
		* @return {*}
		*/
		checkFormulaResult(result, allowReturnArray = false) {
			const type = typeof result;
			if (type === "number") {
				if (isNaN(result)) return FormulaError.VALUE;
				else if (!isFinite(result)) return FormulaError.NUM;
				result += 0;
			} else if (type === "object") {
				if (result instanceof FormulaError) return result;
				if (allowReturnArray) {
					if (result.ref) result = this.retrieveRef(result);
					if (typeof result === "object" && !Array.isArray(result) && result != null) return FormulaError.VALUE;
				} else if (result.ref && result.ref.row && !result.ref.from) result = this.retrieveRef(result);
				else if (result.ref && result.ref.from && result.ref.from.col === result.ref.to.col) result = this.retrieveRef({ ref: {
					row: result.ref.from.row,
					col: result.ref.from.col
				} });
				else if (Array.isArray(result)) result = result[0][0];
				else return FormulaError.VALUE;
			}
			return result;
		}
		/**
		* Parse an excel formula.
		* @param {string} inputText
		* @param {{row: number, col: number}} [position] - The position of the parsed formula
		*              e.g. {row: 1, col: 1}
		* @param {boolean} [allowReturnArray] - If the formula can return an array. Useful when parsing array formulas,
		*                                      or data validation formulas.
		* @returns {*}
		*/
		parse(inputText, position, allowReturnArray = false) {
			if (inputText.length === 0) throw Error("Input must not be empty.");
			this.position = position;
			this.async = false;
			const lexResult = lexer.lex(inputText);
			this.parser.input = lexResult.tokens;
			let res;
			try {
				res = this.parser.formulaWithBinaryOp();
				res = this.checkFormulaResult(res, allowReturnArray);
				if (res instanceof FormulaError) return res;
			} catch (e) {
				throw FormulaError.ERROR(e.message, e);
			}
			if (this.parser.errors.length > 0) {
				const error = this.parser.errors[0];
				throw Utils.formatChevrotainError(error, inputText);
			}
			return res;
		}
		/**
		* Parse an excel formula asynchronously.
		* Use when providing custom async functions.
		* @param {string} inputText
		* @param {{row: number, col: number}} [position] - The position of the parsed formula
		*              e.g. {row: 1, col: 1}
		* @param {boolean} [allowReturnArray] - If the formula can return an array. Useful when parsing array formulas,
		*                                      or data validation formulas.
		* @returns {*}
		*/
		async parseAsync(inputText, position, allowReturnArray = false) {
			if (inputText.length === 0) throw Error("Input must not be empty.");
			this.position = position;
			this.async = true;
			const lexResult = lexer.lex(inputText);
			this.parser.input = lexResult.tokens;
			let res;
			try {
				res = await this.parser.formulaWithBinaryOp();
				res = this.checkFormulaResult(res, allowReturnArray);
				if (res instanceof FormulaError) return res;
			} catch (e) {
				throw FormulaError.ERROR(e.message, e);
			}
			if (this.parser.errors.length > 0) {
				const error = this.parser.errors[0];
				throw Utils.formatChevrotainError(error, inputText);
			}
			return res;
		}
	};
	module.exports = {
		FormulaParser,
		FormulaHelpers
	};
}));
//#endregion
//#region node_modules/fast-formula-parser/grammar/dependency/utils.js
var require_utils = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers, Types, Address } = require_helpers();
	var { Prefix, Postfix, Infix, Operators } = require_operators();
	var Collection = require_collection();
	var MAX_ROW = 1048576;
	var MAX_COLUMN = 16384;
	var Utils = class {
		constructor(context) {
			this.context = context;
		}
		columnNameToNumber(columnName) {
			return Address.columnNameToNumber(columnName);
		}
		/**
		* Parse the cell address only.
		* @param {string} cellAddress
		* @return {{ref: {col: number, address: string, row: number}}}
		*/
		parseCellAddress(cellAddress) {
			const res = cellAddress.match(/([$]?)([A-Za-z]{1,3})([$]?)([1-9][0-9]*)/);
			return { ref: {
				col: this.columnNameToNumber(res[2]),
				row: +res[4]
			} };
		}
		parseRow(row) {
			const rowNum = +row;
			if (!Number.isInteger(rowNum)) throw Error("Row number must be integer.");
			return { ref: {
				col: void 0,
				row: +row
			} };
		}
		parseCol(col) {
			return { ref: {
				col: this.columnNameToNumber(col),
				row: void 0
			} };
		}
		/**
		* Apply + or - unary prefix.
		* @param {Array.<string>} prefixes
		* @param {*} value
		* @return {*}
		*/
		applyPrefix(prefixes, value) {
			this.extractRefValue(value);
			return 0;
		}
		applyPostfix(value, postfix) {
			this.extractRefValue(value);
			return 0;
		}
		applyInfix(value1, infix, value2) {
			this.extractRefValue(value1);
			this.extractRefValue(value2);
			return 0;
		}
		applyIntersect(refs) {
			if (this.isFormulaError(refs[0])) return refs[0];
			if (!refs[0].ref) throw Error(`Expecting a reference, but got ${refs[0]}.`);
			let maxRow, maxCol, minRow, minCol, sheet, res;
			const ref = refs.shift().ref;
			sheet = ref.sheet;
			if (!ref.from) {
				if (ref.row === void 0 || ref.col === void 0) throw Error("Cannot intersect the whole row or column.");
				maxRow = minRow = ref.row;
				maxCol = minCol = ref.col;
			} else {
				maxRow = Math.max(ref.from.row, ref.to.row);
				minRow = Math.min(ref.from.row, ref.to.row);
				maxCol = Math.max(ref.from.col, ref.to.col);
				minCol = Math.min(ref.from.col, ref.to.col);
			}
			let err;
			refs.forEach((ref) => {
				if (this.isFormulaError(ref)) return ref;
				ref = ref.ref;
				if (!ref) throw Error(`Expecting a reference, but got ${ref}.`);
				if (!ref.from) {
					if (ref.row === void 0 || ref.col === void 0) throw Error("Cannot intersect the whole row or column.");
					if (ref.row > maxRow || ref.row < minRow || ref.col > maxCol || ref.col < minCol || sheet !== ref.sheet) err = FormulaError.NULL;
					maxRow = minRow = ref.row;
					maxCol = minCol = ref.col;
				} else {
					const refMaxRow = Math.max(ref.from.row, ref.to.row);
					const refMinRow = Math.min(ref.from.row, ref.to.row);
					const refMaxCol = Math.max(ref.from.col, ref.to.col);
					const refMinCol = Math.min(ref.from.col, ref.to.col);
					if (refMinRow > maxRow || refMaxRow < minRow || refMinCol > maxCol || refMaxCol < minCol || sheet !== ref.sheet) err = FormulaError.NULL;
					maxRow = Math.min(maxRow, refMaxRow);
					minRow = Math.max(minRow, refMinRow);
					maxCol = Math.min(maxCol, refMaxCol);
					minCol = Math.max(minCol, refMinCol);
				}
			});
			if (err) return err;
			if (maxRow === minRow && maxCol === minCol) res = { ref: {
				sheet,
				row: maxRow,
				col: maxCol
			} };
			else res = { ref: {
				sheet,
				from: {
					row: minRow,
					col: minCol
				},
				to: {
					row: maxRow,
					col: maxCol
				}
			} };
			if (!res.ref.sheet) delete res.ref.sheet;
			return res;
		}
		applyUnion(refs) {
			const collection = new Collection();
			for (let i = 0; i < refs.length; i++) {
				if (this.isFormulaError(refs[i])) return refs[i];
				collection.add(this.extractRefValue(refs[i]).val, refs[i]);
			}
			return collection;
		}
		/**
		* Apply multiple references, e.g. A1:B3:C8:A:1:.....
		* @param refs
		// * @return {{ref: {from: {col: number, row: number}, to: {col: number, row: number}}}}
		*/
		applyRange(refs) {
			let res, maxRow = -1, maxCol = -1, minRow = 1048577, minCol = 16385;
			refs.forEach((ref) => {
				if (this.isFormulaError(ref)) return ref;
				if (typeof ref === "number") ref = this.parseRow(ref);
				ref = ref.ref;
				if (ref.row === void 0) {
					minRow = 1;
					maxRow = MAX_ROW;
				}
				if (ref.col === void 0) {
					minCol = 1;
					maxCol = MAX_COLUMN;
				}
				if (ref.row > maxRow) maxRow = ref.row;
				if (ref.row < minRow) minRow = ref.row;
				if (ref.col > maxCol) maxCol = ref.col;
				if (ref.col < minCol) minCol = ref.col;
			});
			if (maxRow === minRow && maxCol === minCol) res = { ref: {
				row: maxRow,
				col: maxCol
			} };
			else res = { ref: {
				from: {
					row: minRow,
					col: minCol
				},
				to: {
					row: maxRow,
					col: maxCol
				}
			} };
			return res;
		}
		/**
		* Throw away the refs, and retrieve the value.
		* @return {{val: *, isArray: boolean}}
		*/
		extractRefValue(obj) {
			const isArray = Array.isArray(obj);
			if (obj.ref) return {
				val: this.context.retrieveRef(obj),
				isArray
			};
			return {
				val: obj,
				isArray
			};
		}
		/**
		*
		* @param array
		* @return {Array}
		*/
		toArray(array) {
			return array;
		}
		/**
		* @param {string} number
		* @return {number}
		*/
		toNumber(number) {
			return Number(number);
		}
		/**
		* @param {string} string
		* @return {string}
		*/
		toString(string) {
			return string.substring(1, string.length - 1).replace(/""/g, "\"");
		}
		/**
		* @param {string} bool
		* @return {boolean}
		*/
		toBoolean(bool) {
			return bool === "TRUE";
		}
		/**
		* Parse an error.
		* @param {string} error
		* @return {FormulaError}
		*/
		toError(error) {
			return new FormulaError(error.toUpperCase());
		}
		isFormulaError(obj) {
			return obj instanceof FormulaError;
		}
	};
	module.exports = Utils;
}));
//#endregion
//#region node_modules/fast-formula-parser/grammar/dependency/hooks.js
var require_hooks = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var FormulaError = require_error();
	var { FormulaHelpers } = require_helpers();
	var { Parser } = require_parsing();
	var lexer = require_lexing();
	var Utils = require_utils();
	var { formatChevrotainError } = require_utils$1();
	var DepParser = class {
		/**
		*
		* @param {{onVariable: Function}} [config]
		*/
		constructor(config) {
			this.data = [];
			this.utils = new Utils(this);
			config = Object.assign({ onVariable: () => null }, config);
			this.utils = new Utils(this);
			this.onVariable = config.onVariable;
			this.functions = {};
			this.parser = new Parser(this, this.utils);
		}
		/**
		* Get value from the cell reference
		* @param ref
		* @return {*}
		*/
		getCell(ref) {
			if (ref.row != null) {
				if (ref.sheet == null) ref.sheet = this.position ? this.position.sheet : void 0;
				if (this.data.findIndex((element) => {
					return element.from && element.from.row <= ref.row && element.to.row >= ref.row && element.from.col <= ref.col && element.to.col >= ref.col || element.row === ref.row && element.col === ref.col && element.sheet === ref.sheet;
				}) === -1) this.data.push(ref);
			}
			return 0;
		}
		/**
		* Get values from the range reference.
		* @param ref
		* @return {*}
		*/
		getRange(ref) {
			if (ref.from.row != null) {
				if (ref.sheet == null) ref.sheet = this.position ? this.position.sheet : void 0;
				if (this.data.findIndex((element) => {
					return element.from && element.from.row === ref.from.row && element.from.col === ref.from.col && element.to.row === ref.to.row && element.to.col === ref.to.col;
				}) === -1) this.data.push(ref);
			}
			return [[0]];
		}
		/**
		* TODO:
		* Get references or values from a user defined variable.
		* @param name
		* @return {*}
		*/
		getVariable(name) {
			const res = { ref: this.onVariable(name, this.position.sheet) };
			if (res.ref == null) return FormulaError.NAME;
			if (FormulaHelpers.isCellRef(res)) this.getCell(res.ref);
			else this.getRange(res.ref);
			return 0;
		}
		/**
		* Retrieve values from the given reference.
		* @param valueOrRef
		* @return {*}
		*/
		retrieveRef(valueOrRef) {
			if (FormulaHelpers.isRangeRef(valueOrRef)) return this.getRange(valueOrRef.ref);
			if (FormulaHelpers.isCellRef(valueOrRef)) return this.getCell(valueOrRef.ref);
			return valueOrRef;
		}
		/**
		* Call an excel function.
		* @param name - Function name.
		* @param args - Arguments that pass to the function.
		* @return {*}
		*/
		callFunction(name, args) {
			args.forEach((arg) => {
				if (arg == null) return;
				this.retrieveRef(arg);
			});
			return {
				value: 0,
				ref: {}
			};
		}
		/**
		* Check and return the appropriate formula result.
		* @param result
		* @return {*}
		*/
		checkFormulaResult(result) {
			this.retrieveRef(result);
		}
		/**
		* Parse an excel formula and return the dependencies
		* @param {string} inputText
		* @param {{row: number, col: number, sheet: string}} position
		* @param {boolean} [ignoreError=false] if true, throw FormulaError when error occurred.
		*                                      if false, the parser will return partial dependencies.
		* @returns {Array.<{}>}
		*/
		parse(inputText, position, ignoreError = false) {
			if (inputText.length === 0) throw Error("Input must not be empty.");
			this.data = [];
			this.position = position;
			const lexResult = lexer.lex(inputText);
			this.parser.input = lexResult.tokens;
			try {
				const res = this.parser.formulaWithBinaryOp();
				this.checkFormulaResult(res);
			} catch (e) {
				if (!ignoreError) throw FormulaError.ERROR(e.message, e);
			}
			if (this.parser.errors.length > 0 && !ignoreError) {
				const error = this.parser.errors[0];
				throw formatChevrotainError(error, inputText);
			}
			return this.data;
		}
	};
	module.exports = { DepParser };
}));
//#endregion
//#region node_modules/fast-formula-parser/index.js
var require_fast_formula_parser = /* @__PURE__ */ __commonJSMin(((exports, module) => {
	var { FormulaParser } = require_hooks$1();
	var { DepParser } = require_hooks();
	var SSF = require_ssf();
	var FormulaError = require_error();
	Object.assign(FormulaParser, {
		MAX_ROW: 1048576,
		MAX_COLUMN: 16384,
		SSF,
		DepParser,
		FormulaError,
		...require_helpers()
	});
	module.exports = FormulaParser;
}));
//#endregion
export default require_fast_formula_parser();
