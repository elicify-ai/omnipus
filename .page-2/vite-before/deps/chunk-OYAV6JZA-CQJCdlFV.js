import { w as select_default } from "./src-Cr4FVvBv.js";
import { n as __name } from "./chunk-Y2CYZVJY-CrOJDJJy.js";
import "./src-FUxGLq0i.js";
import { b as getConfig2 } from "./chunk-DSNLSHJZ-BPraXu9X.js";
//#region node_modules/mermaid/dist/chunks/mermaid.core/chunk-OYAV6JZA.mjs
var selectSvgElement = /* @__PURE__ */ __name((id) => {
	const { securityLevel } = getConfig2();
	let root = select_default("body");
	if (securityLevel === "sandbox") {
		const doc = select_default(`#i${id}`).node()?.contentDocument ?? document;
		root = select_default(doc.body);
	}
	return root.select(`#${id}`);
}, "selectSvgElement");
//#endregion
export { selectSvgElement as t };
