import { s as __toESM, t as __commonJSMin } from "./rolldown-runtime-DjZvzdoc.js";
import { t as require_react } from "./react-CiS6_YJy.js";
import { t as require_jsx_runtime } from "./jsx-runtime-BnkEdZxu.js";
import { F as useMessagePartText, u as internal_exports } from "./dist-BPaZn-G8.js";
import { t as useCallbackRef } from "./dist-ChPq0gE_.js";
import { t as Markdown } from "./react-markdown-B12GGgEc.js";
//#region node_modules/@assistant-ui/react-markdown/dist/memoization.js
var import_react = /* @__PURE__ */ __toESM(require_react(), 1);
var import_jsx_runtime = require_jsx_runtime();
var areChildrenEqual = (prev, next) => {
	if (typeof prev === "string") return prev === next;
	return JSON.stringify(prev) === JSON.stringify(next);
};
var areNodesEqual = (prev, next) => {
	if (!prev || !next) return false;
	const excludeMetadata = (props) => {
		const { position, data, ...rest } = props || {};
		return rest;
	};
	return JSON.stringify(excludeMetadata(prev.properties)) === JSON.stringify(excludeMetadata(next.properties)) && areChildrenEqual(prev.children, next.children);
};
var memoCompareNodes = (prev, next) => {
	return areNodesEqual(prev.node, next.node);
};
var memoizeMarkdownComponents = (components = {}) => {
	return Object.fromEntries(Object.entries(components ?? {}).map(([key, value]) => {
		if (!value) return [key, value];
		const Component = value;
		const WithoutNode = ({ node, ...props }) => {
			return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Component, { ...props });
		};
		return [key, (0, import_react.memo)(WithoutNode, memoCompareNodes)];
	}));
};
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/overrides/PreOverride.js
var PreContext = (0, import_react.createContext)(null);
var useIsMarkdownCodeBlock = () => {
	return (0, import_react.useContext)(PreContext) !== null;
};
var PreOverrideImpl = ({ children, ...rest }) => {
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(PreContext.Provider, {
		value: rest,
		children
	});
};
var PreOverride = (0, import_react.memo)(PreOverrideImpl, memoCompareNodes);
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/overrides/defaultComponents.js
var DefaultPre = ({ node, ...rest }) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)("pre", { ...rest });
var DefaultCode = ({ node, ...rest }) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)("code", { ...rest });
var DefaultCodeBlockContent = ({ node, components: { Pre, Code }, code }) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Pre, { children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Code, {
	node,
	children: code
}) });
var DefaultCodeHeader = () => null;
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/overrides/CodeBlock.js
var DefaultCodeBlock = ({ node, components: { Pre, Code, SyntaxHighlighter, CodeHeader }, language, code }) => {
	const components = (0, import_react.useMemo)(() => ({
		Pre,
		Code
	}), [Pre, Code]);
	return /* @__PURE__ */ (0, import_jsx_runtime.jsxs)(import_jsx_runtime.Fragment, { children: [/* @__PURE__ */ (0, import_jsx_runtime.jsx)(CodeHeader, {
		node,
		language,
		code
	}), /* @__PURE__ */ (0, import_jsx_runtime.jsx)(language ? SyntaxHighlighter : DefaultCodeBlockContent, {
		node,
		components,
		language: language ?? "unknown",
		code
	})] });
};
/*!
Copyright (c) 2018 Jed Watson.
Licensed under the MIT License (MIT), see
http://jedwatson.github.io/classnames
*/
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/overrides/withDefaults.js
var import_classnames = /* @__PURE__ */ __toESM((/* @__PURE__ */ __commonJSMin(((exports, module) => {
	(function() {
		"use strict";
		var hasOwn = {}.hasOwnProperty;
		function classNames() {
			var classes = "";
			for (var i = 0; i < arguments.length; i++) {
				var arg = arguments[i];
				if (arg) classes = appendClass(classes, parseValue(arg));
			}
			return classes;
		}
		function parseValue(arg) {
			if (typeof arg === "string" || typeof arg === "number") return arg;
			if (typeof arg !== "object") return "";
			if (Array.isArray(arg)) return classNames.apply(null, arg);
			if (arg.toString !== Object.prototype.toString && !arg.toString.toString().includes("[native code]")) return arg.toString();
			var classes = "";
			for (var key in arg) if (hasOwn.call(arg, key) && arg[key]) classes = appendClass(classes, key);
			return classes;
		}
		function appendClass(value, newClass) {
			if (!newClass) return value;
			if (value) return value + " " + newClass;
			return value + newClass;
		}
		if (typeof module !== "undefined" && module.exports) {
			classNames.default = classNames;
			module.exports = classNames;
		} else if (typeof define === "function" && typeof define.amd === "object" && define.amd) define("classnames", [], function() {
			return classNames;
		});
		else window.classNames = classNames;
	})();
})))(), 1);
var withDefaultProps = ({ className, ...defaultProps }) => ({ className: classNameProp, ...props }) => {
	return {
		className: (0, import_classnames.default)(className, classNameProp),
		...defaultProps,
		...props
	};
};
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/overrides/CodeOverride.js
var CodeBlockOverride = ({ node, components: { Pre, Code, SyntaxHighlighter: FallbackSyntaxHighlighter, CodeHeader: FallbackCodeHeader }, componentsByLanguage = {}, children, ...codeProps }) => {
	const getPreProps = withDefaultProps((0, import_react.useContext)(PreContext));
	const WrappedPre = useCallbackRef((props) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Pre, { ...getPreProps(props) }));
	const getCodeProps = withDefaultProps(codeProps);
	const WrappedCode = useCallbackRef((props) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Code, { ...getCodeProps(props) }));
	const language = /language-(\w+)/.exec(codeProps.className || "")?.[1] ?? "";
	if (typeof children !== "string") return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(DefaultCodeBlockContent, {
		node,
		components: {
			Pre: WrappedPre,
			Code: WrappedCode
		},
		code: children
	});
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(DefaultCodeBlock, {
		node,
		components: {
			Pre: WrappedPre,
			Code: WrappedCode,
			SyntaxHighlighter: componentsByLanguage[language]?.SyntaxHighlighter ?? FallbackSyntaxHighlighter,
			CodeHeader: componentsByLanguage[language]?.CodeHeader ?? FallbackCodeHeader
		},
		language: language || "unknown",
		code: children
	});
};
var CodeOverrideImpl = ({ node, components, componentsByLanguage, ...props }) => {
	if (!useIsMarkdownCodeBlock()) return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(components.Code, { ...props });
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(CodeBlockOverride, {
		node,
		components,
		componentsByLanguage,
		...props
	});
};
var CodeOverride = (0, import_react.memo)(CodeOverrideImpl, (prev, next) => {
	return prev.components === next.components && prev.componentsByLanguage === next.componentsByLanguage && memoCompareNodes(prev, next);
});
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/primitives/MarkdownText.js
var { useSmooth, useSmoothStatus, withSmoothContextProvider } = internal_exports;
var MarkdownTextInner = ({ components: userComponents, componentsByLanguage, smooth = true, defer = false, preprocess, ...rest }) => {
	const messagePartText = useMessagePartText();
	const { text } = useSmooth((0, import_react.useMemo)(() => {
		if (!preprocess) return messagePartText;
		return {
			...messagePartText,
			text: preprocess(messagePartText.text)
		};
	}, [messagePartText, preprocess]), smooth);
	const deferredText = (0, import_react.useDeferredValue)(text);
	const resolvedText = defer ? deferredText : text;
	const { pre = DefaultPre, code = DefaultCode, SyntaxHighlighter = DefaultCodeBlockContent, CodeHeader = DefaultCodeHeader } = userComponents ?? {};
	const useCodeOverrideComponents = (0, import_react.useMemo)(() => {
		return {
			Pre: pre,
			Code: code,
			SyntaxHighlighter,
			CodeHeader
		};
	}, [
		pre,
		code,
		SyntaxHighlighter,
		CodeHeader
	]);
	const CodeComponent = useCallbackRef((props) => /* @__PURE__ */ (0, import_jsx_runtime.jsx)(CodeOverride, {
		components: useCodeOverrideComponents,
		componentsByLanguage,
		...props
	}));
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Markdown, {
		components: (0, import_react.useMemo)(() => {
			const { pre, code, SyntaxHighlighter, CodeHeader, ...componentsRest } = userComponents ?? {};
			return {
				...componentsRest,
				pre: PreOverride,
				code: CodeComponent
			};
		}, [CodeComponent, userComponents]),
		...rest,
		children: resolvedText
	});
};
var MarkdownTextPrimitiveImpl = (0, import_react.forwardRef)(({ className, containerProps, containerComponent: Container = "div", ...rest }, forwardedRef) => {
	return /* @__PURE__ */ (0, import_jsx_runtime.jsx)(Container, {
		"data-status": useSmoothStatus().type,
		...containerProps,
		className: (0, import_classnames.default)(className, containerProps?.className),
		ref: forwardedRef,
		children: /* @__PURE__ */ (0, import_jsx_runtime.jsx)(MarkdownTextInner, { ...rest })
	});
});
MarkdownTextPrimitiveImpl.displayName = "MarkdownTextPrimitive";
var MarkdownTextPrimitive = withSmoothContextProvider(MarkdownTextPrimitiveImpl);
//#endregion
//#region node_modules/@assistant-ui/react-markdown/dist/preprocess.js
/**
* Text transforms for the `preprocess` prop of `MarkdownTextPrimitive`.
*
* Language models routinely emit math in delimiters that remark-math does not
* recognize (LaTeX `\(...\)` / `\[...\]` brackets, `[/math]` / `[/inline]` tags),
* and they write currency amounts (`$5`) that single-dollar math otherwise eats.
* These helpers normalize that output to the `$...$` / `$$...$$` form remark-math
* parses, and are streaming safe (each runs on the full accumulated text before
* the parser sees it). Compose them in `preprocess`.
*/
var LATEX_INLINE_DELIMITER = /\\{1,2}\(([^\n]+?)\\{1,2}\)/g;
var LATEX_DISPLAY_DELIMITER = /\\{1,2}\[([\s\S]+?)\\{1,2}\]/g;
/**
* Rewrites LaTeX bracket delimiters to dollar delimiters: `\(...\)` becomes
* `$...$` (inline) and `\[...\]` becomes `$$...$$` (display). A single or double
* leading backslash is accepted, since models emit both depending on escaping.
* remark-math only recognizes the dollar form, so without this rewrite bracket
* math renders as plain text.
*/
function rewriteLatexBracketDelimiters(text) {
	return text.replace(LATEX_INLINE_DELIMITER, (_, body) => `$${body.trim()}$`).replace(LATEX_DISPLAY_DELIMITER, (_, body) => `$$${body.trim()}$$`);
}
var MATH_TAG = /\[\/math\]([\s\S]*?)\[\/math\]/g;
var INLINE_TAG = /\[\/inline\]([\s\S]*?)\[\/inline\]/g;
/**
* Rewrites the custom math tags some models emit to dollar delimiters:
* `[/math]...[/math]` becomes `$$...$$` and `[/inline]...[/inline]` becomes `$...$`.
*/
function rewriteCustomMathTags(text) {
	return text.replace(MATH_TAG, (_, body) => `$$${body.trim()}$$`).replace(INLINE_TAG, (_, body) => `$${body.trim()}$`);
}
/**
* Normalizes the alternative math delimiters language models commonly emit (LaTeX
* `\(...\)` / `\[...\]` brackets and `[/math]` / `[/inline]` tags) to the `$...$` /
* `$$...$$` delimiters remark-math parses. Pass it to the `preprocess` prop of
* `MarkdownTextPrimitive`.
*
* It does not touch currency. Compose it with {@link escapeCurrencyDollars} when
* single-dollar math is enabled and your content includes prices.
*/
function normalizeMathDelimiters(text) {
	return rewriteLatexBracketDelimiters(rewriteCustomMathTags(text));
}
var CURRENCY_DOLLAR = /(^|[^\\$])((?:\\\\)*)\$(?=\d)/g;
/**
* Escapes a `$` immediately followed by a digit (`$5`, `$19.99`, `$1,299`) so that
* remark-math with single-dollar math enabled does not consume currency amounts in
* prose as math delimiters. A math expression almost always opens with a letter or a
* `\command`, so a digit after `$` is treated as currency. The `$$` of display math
* is left intact, and an already-escaped `\$` is not escaped twice (the even run of
* backslashes before the `$` is preserved).
*
* Trade-off: an expression that genuinely opens with a digit (`$5x = 10$`) has its
* leading `$` escaped as well. This is rare in practice.
*/
function escapeCurrencyDollars(text) {
	return text.replace(CURRENCY_DOLLAR, "$1$2\\$");
}
//#endregion
export { MarkdownTextPrimitive, escapeCurrencyDollars, normalizeMathDelimiters, rewriteCustomMathTags, rewriteLatexBracketDelimiters, memoizeMarkdownComponents as unstable_memoizeMarkdownComponents, useIsMarkdownCodeBlock };
