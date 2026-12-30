import { s as __toESM } from "./rolldown-runtime-DjZvzdoc.js";
import { t as require_react } from "./react-CiS6_YJy.js";
import { t as require_jsx_runtime } from "./jsx-runtime-BnkEdZxu.js";
import { t as toJsxRuntime } from "./lib-DnTO1MKA.js";
import { t as visit } from "./unist-util-visit-DYgASyOp.js";
import { clsx } from "./clsx.js";
import { A as guessEmbeddedLanguages, d as getSingletonHighlighter, f as createOnigurumaEngine, g as bundledLanguages, q as isSpecialLang, r as JavaScriptScanner, t as createJavaScriptRegexEngine } from "./dist-BpwapE-3.js";
import "/workspace/wt/a-2305-page-1/node_modules/react-shiki/dist/style.css";
//#region node_modules/dequal/dist/index.mjs
var import_react = /* @__PURE__ */ __toESM(require_react(), 1);
var import_jsx_runtime = require_jsx_runtime();
var has = Object.prototype.hasOwnProperty;
function find(iter, tar, key) {
	for (key of iter.keys()) if (dequal(key, tar)) return key;
}
function dequal(foo, bar) {
	var ctor, len, tmp;
	if (foo === bar) return true;
	if (foo && bar && (ctor = foo.constructor) === bar.constructor) {
		if (ctor === Date) return foo.getTime() === bar.getTime();
		if (ctor === RegExp) return foo.toString() === bar.toString();
		if (ctor === Array) {
			if ((len = foo.length) === bar.length) while (len-- && dequal(foo[len], bar[len]));
			return len === -1;
		}
		if (ctor === Set) {
			if (foo.size !== bar.size) return false;
			for (len of foo) {
				tmp = len;
				if (tmp && typeof tmp === "object") {
					tmp = find(bar, tmp);
					if (!tmp) return false;
				}
				if (!bar.has(tmp)) return false;
			}
			return true;
		}
		if (ctor === Map) {
			if (foo.size !== bar.size) return false;
			for (len of foo) {
				tmp = len[0];
				if (tmp && typeof tmp === "object") {
					tmp = find(bar, tmp);
					if (!tmp) return false;
				}
				if (!dequal(len[1], bar.get(tmp))) return false;
			}
			return true;
		}
		if (ctor === ArrayBuffer) {
			foo = new Uint8Array(foo);
			bar = new Uint8Array(bar);
		} else if (ctor === DataView) {
			if ((len = foo.byteLength) === bar.byteLength) while (len-- && foo.getInt8(len) === bar.getInt8(len));
			return len === -1;
		}
		if (ArrayBuffer.isView(foo)) {
			if ((len = foo.byteLength) === bar.byteLength) while (len-- && foo[len] === bar[len]);
			return len === -1;
		}
		if (!ctor || typeof foo === "object") {
			len = 0;
			for (ctor in foo) {
				if (has.call(foo, ctor) && ++len && !has.call(bar, ctor)) return false;
				if (!(ctor in bar) || !dequal(foo[ctor], bar[ctor])) return false;
			}
			return Object.keys(bar).length === len;
		}
	}
	return foo !== foo && bar !== bar;
}
//#endregion
//#region node_modules/react-shiki/dist/component-DdW14SOw.mjs
/**
* Returns a referentially stable version of `value` that only updates when content changes.
* Uses reference equality as a fast path and deep comparison to prevent unnecessary updates.
*/
var useStableValue = (value) => {
	const ref = (0, import_react.useRef)(value);
	if (value !== ref.current && !dequal(value, ref.current)) ref.current = value;
	return ref.current;
};
/**
* Optionally throttles rapid sequential highlighting operations
*
* @example
* const timeoutControl = useRef<TimeoutState>({
*   nextAllowedTime: 0,
*   timeoutId: undefined
* });
*
* throttleHighlighting(highlightCode, timeoutControl, 1000);
*/
var throttleHighlighting = (performHighlight, timeoutControl, throttleMs) => {
	clearTimeout(timeoutControl.current.timeoutId);
	const delay = Math.max(0, timeoutControl.current.nextAllowedTime - Date.now());
	timeoutControl.current.timeoutId = setTimeout(() => {
		performHighlight();
		timeoutControl.current.nextAllowedTime = Date.now() + throttleMs;
	}, delay);
};
var FALLBACK_LANGUAGE = "plaintext";
var getEmbeddedLanguages = (code, languageId, highlighter) => {
	const bundled = highlighter.getBundledLanguages();
	return guessEmbeddedLanguages(code, languageId).flatMap((language) => bundled[language] ?? []);
};
var toArray = (value) => value == null ? [] : Array.isArray(value) ? value : [value];
var languageKey = (lang) => {
	if (lang == null) return null;
	if (typeof lang === "string") return `s:${lang}`;
	return `o:${lang.name}::${lang.scopeName}`;
};
var dedupeLanguages = (langs) => {
	const seen = /* @__PURE__ */ new Set();
	const deduped = [];
	for (const lang of langs) {
		const key = languageKey(lang);
		if (key == null || seen.has(key)) continue;
		seen.add(key);
		deduped.push(lang);
	}
	return deduped;
};
/**
* Used in factories to check if language is supported.
* Objects are validated as grammar registrations (name + scopeName).
*/
var isLoadableLanguage = (lang, bundledLanguages) => {
	if (lang == null) return false;
	if (typeof lang === "string") return lang in bundledLanguages;
	return typeof lang.name === "string" && typeof lang.scopeName === "string";
};
/**
* Used in hook to resolve loaded language for highlighting.
* Falls back to "plaintext" if not supported.
*/
var resolveLoadedLanguage = (languageId, loadedLanguages) => isSpecialLang(languageId) || loadedLanguages.includes(languageId) ? languageId : FALLBACK_LANGUAGE;
/**
* Resolves the language input to standardized IDs and objects for Shiki
* @param lang The language input from props
* @param customLanguages An array of custom textmate grammar objects or a single grammar object
* @returns A LanguageResult object containing:
*   - languageId: The resolved language ID
*   - langsToLoad: The language objects/string ids to load
*/
var resolveLanguage = (lang, customLanguages, langAliases, preloadLanguages) => {
	const customLangs = toArray(customLanguages);
	const preloadLangs = toArray(preloadLanguages);
	const customMatchPool = [...customLangs, ...preloadLangs];
	let languageId = FALLBACK_LANGUAGE;
	let primaryLang;
	if (lang == null || typeof lang === "string" && !lang.trim()) return {
		languageId,
		langsToLoad: dedupeLanguages([...preloadLangs, ...customLangs])
	};
	if (typeof lang === "object") {
		languageId = lang.name;
		primaryLang = lang;
	} else {
		const normalizedLang = lang.trim();
		const lowerLang = normalizedLang.toLowerCase();
		const matches = (str) => str?.toLowerCase() === lowerLang;
		const customMatch = customMatchPool.find((candidate) => typeof candidate === "object" && candidate != null && !!(matches(candidate.name) || matches(candidate.scopeName) || matches(candidate.scopeName?.split(".").pop()) || candidate.aliases?.some(matches) || candidate.fileTypes?.some(matches)));
		if (customMatch) {
			languageId = customMatch.name || normalizedLang;
			primaryLang = customMatch;
		} else if (langAliases?.[normalizedLang]) {
			languageId = langAliases[normalizedLang];
			primaryLang = langAliases[normalizedLang];
		} else {
			languageId = normalizedLang;
			primaryLang = normalizedLang;
		}
	}
	return {
		languageId,
		langsToLoad: dedupeLanguages([
			primaryLang,
			...preloadLangs,
			...customLangs
		])
	};
};
var DEFAULT_THEMES = {
	light: "github-light",
	dark: "github-dark"
};
var isTextmateTheme = (value) => {
	if (typeof value !== "object" || value === null) return false;
	const v = value;
	const hasTokens = Array.isArray(v.tokenColors) || Array.isArray(v.settings);
	const hasIdentity = typeof v.name === "string" || typeof v.type === "string";
	return hasTokens && hasIdentity;
};
function resolveTheme(themeInput) {
	if (typeof themeInput !== "object" || themeInput === null || isTextmateTheme(themeInput)) return {
		isMulti: false,
		theme: themeInput,
		themesToLoad: [themeInput]
	};
	const validEntries = Object.entries(themeInput).filter(([key, value]) => key.trim() !== "" && (typeof value === "string" && value.trim() !== "" || isTextmateTheme(value)));
	if (validEntries.length === 0) {
		console.warn("[react-shiki] invalid multi-theme config, falling back to defaults");
		return {
			isMulti: true,
			themes: DEFAULT_THEMES,
			themesToLoad: Object.values(DEFAULT_THEMES)
		};
	}
	if (validEntries.length !== Object.keys(themeInput).length) console.warn("[react-shiki] multi-theme config contained invalid entries; they were dropped");
	return {
		isMulti: true,
		themes: Object.fromEntries(validEntries),
		themesToLoad: validEntries.map(([, value]) => value)
	};
}
var toLineNumberSet = (lineNumbers) => new Set(lineNumbers.filter(Number.isInteger));
/**
* Creates a transformer that enables line numbers display
* @param startLine - The starting line number (defaults to 1)
*/
function lineNumbersTransformer(startLine = 1) {
	return {
		name: "react-shiki:line-numbers",
		code(node) {
			this.addClassToHast(node, "rs-has-line-numbers");
			if (startLine !== 1) {
				const existingStyle = node.properties?.style || "";
				const newStyle = existingStyle ? `${existingStyle}; --line-start: ${startLine}` : `--line-start: ${startLine}`;
				node.properties = {
					...node.properties,
					style: newStyle
				};
			}
		},
		line(node) {
			this.addClassToHast(node, "rs-line-number");
			return node;
		}
	};
}
/**
* Creates a transformer that marks selected displayed line numbers.
* @param lineNumbers - Displayed line numbers to highlight
* @param startLine - The starting line number (defaults to 1)
*/
function highlightedLinesTransformer(lineNumbers, startLine = 1) {
	const highlightedLines = toLineNumberSet(lineNumbers);
	return {
		name: "react-shiki:highlight-lines",
		code(node) {
			this.addClassToHast(node, "rs-has-highlighted-lines");
		},
		line(node, line) {
			const displayedLine = startLine + line - 1;
			if (highlightedLines.has(displayedLine)) this.addClassToHast(node, "rs-highlighted-line");
			return node;
		}
	};
}
var buildThemeOptions = (resolvedTheme, defaultColor, cssVariablePrefix) => {
	if (resolvedTheme.isMulti) return {
		themes: resolvedTheme.themes,
		defaultColor,
		cssVariablePrefix
	};
	return { theme: resolvedTheme.theme };
};
var buildShikiOptions = (languageId, resolvedTheme, options) => {
	const { delay, customLanguages, preloadLanguages, outputFormat, highlighter, langAlias, engine, defaultColor, cssVariablePrefix, showLineNumbers, startingLineNumber, highlightLineNumbers, transformers: userTransformers, ...shikiPassthrough } = options;
	const transformers = [...userTransformers || []];
	if (showLineNumbers) transformers.push(lineNumbersTransformer(startingLineNumber));
	if (highlightLineNumbers?.length) transformers.push(highlightedLinesTransformer(highlightLineNumbers, startingLineNumber));
	return {
		lang: languageId,
		...buildThemeOptions(resolvedTheme, defaultColor, cssVariablePrefix),
		...shikiPassthrough,
		transformers
	};
};
async function highlight(code, resolved, opts, factory) {
	const { languageId, langsToLoad, themesToLoad, shikiOptions } = resolved;
	const format = opts.outputFormat ?? "react";
	const highlighter = opts.highlighter ?? await (async () => {
		const hl = await factory(langsToLoad, themesToLoad, opts.engine);
		await hl.loadLanguage(...getEmbeddedLanguages(code, languageId, hl));
		return hl;
	})();
	const language = resolveLoadedLanguage(languageId, highlighter.getLoadedLanguages());
	const options = {
		...shikiOptions,
		lang: language
	};
	const outputs = {
		react: () => toJsxRuntime(highlighter.codeToHast(code, options), {
			jsx: import_jsx_runtime.jsx,
			jsxs: import_jsx_runtime.jsxs,
			Fragment: import_jsx_runtime.Fragment
		}),
		html: () => highlighter.codeToHtml(code, options),
		tokens: () => highlighter.codeToTokens(code, options)
	};
	return (outputs[format] ?? outputs.react)();
}
var useHighlight = (code, lang, themeInput, options = {}, highlighterFactory) => {
	const [highlightedCode, setHighlightedCode] = (0, import_react.useState)(null);
	const stableLang = useStableValue(lang);
	const stableTheme = useStableValue(themeInput);
	const stableOpts = useStableValue(options);
	const resolved = (0, import_react.useMemo)(() => {
		const { languageId, langsToLoad } = resolveLanguage(stableLang, stableOpts.customLanguages, stableOpts.langAlias, stableOpts.preloadLanguages);
		const theme = resolveTheme(stableTheme);
		const shikiOptions = buildShikiOptions(languageId, theme, stableOpts);
		return {
			languageId,
			langsToLoad,
			themesToLoad: theme.themesToLoad,
			shikiOptions
		};
	}, [
		stableLang,
		stableTheme,
		stableOpts
	]);
	const requestIdRef = (0, import_react.useRef)(0);
	const timeoutControl = (0, import_react.useRef)({
		nextAllowedTime: 0,
		timeoutId: void 0
	});
	const highlighterFactoryRef = (0, import_react.useRef)(highlighterFactory);
	highlighterFactoryRef.current = highlighterFactory;
	(0, import_react.useEffect)(() => {
		const requestId = ++requestIdRef.current;
		if (!resolved.languageId) return;
		const run = async () => {
			try {
				const result = await highlight(code, resolved, stableOpts, highlighterFactoryRef.current);
				if (requestId === requestIdRef.current) setHighlightedCode(result);
			} catch (error) {
				console.error("[react-shiki] highlight failed", error);
			}
		};
		if (stableOpts.delay) throttleHighlighting(run, timeoutControl, stableOpts.delay);
		else run();
		return () => {
			clearTimeout(timeoutControl.current.timeoutId);
		};
	}, [
		code,
		resolved,
		stableOpts
	]);
	return highlightedCode;
};
/**
* Rehype plugin to add an 'inline' property to <code> elements
* Sets 'inline' property to true if the <code> is not within a <pre> tag
*
* Pass this plugin to the `rehypePlugins` prop of react-markdown
* You can then access `inline` as a prop in components passed to react-markdown
*
* @example
* <ReactMarkdown rehypePlugins={[rehypeInlineCodeProperty]} />
*/
function rehypeInlineCodeProperty() {
	return (tree) => {
		visit(tree, "element", (node, _index, parent) => {
			if (node.tagName === "code" && parent?.type === "element" && parent.tagName !== "pre") node.properties.inline = true;
		});
	};
}
/**
* Function to determine if code is inline based on the presence of line breaks
*
* @example
* const isInline = node && isInlineCode(node: Element)
*/
var isInlineCode = (node) => {
	return !(node.children || []).filter((child) => child.type === "text").map((child) => child.value).join("").includes("\n");
};
var warnedTokensOutputFormat = false;
/**
* The component's props exclude `outputFormat: 'tokens'`, but plain-JS
* callers can still pass it. Tokens are not renderable React children,
* so fall back to 'react' instead of crashing the render.
*/
var resolveOutputFormat = (outputFormat) => {
	if (outputFormat !== "tokens") return outputFormat;
	if (!warnedTokensOutputFormat) {
		warnedTokensOutputFormat = true;
		console.warn("[react-shiki] outputFormat 'tokens' is only supported by the useShikiHighlighter hook, falling back to 'react'");
	}
	return "react";
};
/**
* Base ShikiHighlighter component factory.
* This creates a component that uses the provided hook implementation.
*/
var createShikiHighlighterComponent = (useShikiHighlighterImpl) => {
	return (0, import_react.forwardRef)(({ language, theme, delay, transformers, defaultColor, cssVariablePrefix, addDefaultStyles = true, style, langStyle, className, langClassName, showLanguage = true, showLineNumbers = false, startingLineNumber = 1, highlightLineNumbers, children: code, as: Element = "div", customLanguages, preloadLanguages, outputFormat, ...shikiOptions }, ref) => {
		const options = {
			delay,
			transformers,
			customLanguages,
			preloadLanguages,
			showLineNumbers,
			defaultColor,
			cssVariablePrefix,
			startingLineNumber,
			highlightLineNumbers,
			outputFormat: resolveOutputFormat(outputFormat),
			...shikiOptions
		};
		const displayLanguageId = typeof language === "object" ? language.name || null : language?.trim() || null;
		const highlightedCode = useShikiHighlighterImpl(code, language, theme, options);
		return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)(Element, {
			ref,
			"data-testid": "shiki-container",
			"data-slot": "container",
			className: clsx("rs-root", "not-prose", addDefaultStyles && "rs-default-styles", className),
			style,
			children: [showLanguage && displayLanguageId ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("span", {
				id: "language-label",
				"data-slot": "language-label",
				className: clsx("rs-language-label", langClassName),
				style: langStyle,
				children: displayLanguageId
			}) : null, typeof highlightedCode === "string" ? /* @__PURE__ */ (0, import_jsx_runtime.jsx)("div", {
				"data-slot": "content",
				dangerouslySetInnerHTML: { __html: highlightedCode }
			}) : highlightedCode]
		});
	});
};
//#endregion
//#region node_modules/@shikijs/engine-javascript/dist/engine-raw.mjs
/**
* Raw JavaScript regex engine that only supports precompiled grammars.
*
* This further simplifies the engine by excluding the regex compilation step.
*
* Zero dependencies.
*/
function createJavaScriptRawEngine() {
	const options = {
		cache: /* @__PURE__ */ new Map(),
		regexConstructor: () => {
			throw new Error("JavaScriptRawEngine: only support precompiled grammar");
		}
	};
	return {
		createScanner(patterns) {
			return new JavaScriptScanner(patterns, options);
		},
		createString(s) {
			return { content: s };
		}
	};
}
//#endregion
//#region node_modules/react-shiki/dist/index.mjs
/**
* Creates a highlighter using the full Shiki bundle with all languages and themes.
* This is the largest bundle but provides maximum compatibility.
*/
async function createFullHighlighter(langsToLoad, themesToLoad, engine) {
	return await getSingletonHighlighter({
		langs: langsToLoad.filter((lang) => isLoadableLanguage(lang, bundledLanguages)),
		themes: themesToLoad,
		engine: engine ?? createOnigurumaEngine(import("./wasm-CztxNQi7.js"))
	});
}
/**
* Highlight code with shiki (full bundle)
*
* @param code - Code to highlight
* @param lang - Language (bundled or custom)
* @param theme - Theme (bundled, multi-theme, or custom)
* @param options - react-shiki options + shiki options
* @returns Highlighted code as React elements (default), HTML string, or Shiki tokens, based on `outputFormat`
*
* @example
* ```tsx
* const highlighted = useShikiHighlighter(
*   'const x = 1;',
*   'typescript',
*   {
*     light: 'github-light',
*     dark: 'github-dark'
*   }
* );
* ```
*
* Full bundle (~6.4MB minified, 1.2MB gzipped). For smaller bundles: `react-shiki/web` or `react-shiki/core`
*/
var useShikiHighlighter = (code, lang, themeInput, options = {}) => useHighlight(code, lang, themeInput, options, createFullHighlighter);
/**
* ShikiHighlighter component using the full bundle.
* Includes all languages and themes for maximum compatibility.
*/
var ShikiHighlighter = createShikiHighlighterComponent(useShikiHighlighter);
//#endregion
export { ShikiHighlighter, ShikiHighlighter as default, createJavaScriptRawEngine, createJavaScriptRegexEngine, isInlineCode, rehypeInlineCodeProperty, useShikiHighlighter };
