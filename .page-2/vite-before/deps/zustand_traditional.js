import { s as __toESM } from "./rolldown-runtime-DjZvzdoc.js";
import { t as require_react } from "./react-CiS6_YJy.js";
import { t as createStore } from "./vanilla-DCS0UZ51.js";
import { t as require_with_selector } from "./with-selector-WezLUWhr.js";
//#region node_modules/zustand/esm/traditional.mjs
var import_react = /* @__PURE__ */ __toESM(require_react(), 1);
var { useSyncExternalStoreWithSelector } = (/* @__PURE__ */ __toESM(require_with_selector(), 1)).default;
var identity = (arg) => arg;
function useStoreWithEqualityFn(api, selector = identity, equalityFn) {
	const slice = useSyncExternalStoreWithSelector(api.subscribe, api.getState, api.getInitialState, selector, equalityFn);
	import_react.useDebugValue(slice);
	return slice;
}
var createWithEqualityFnImpl = (createState, defaultEqualityFn) => {
	const api = createStore(createState);
	const useBoundStoreWithEqualityFn = (selector, equalityFn = defaultEqualityFn) => useStoreWithEqualityFn(api, selector, equalityFn);
	Object.assign(useBoundStoreWithEqualityFn, api);
	return useBoundStoreWithEqualityFn;
};
var createWithEqualityFn = ((createState, defaultEqualityFn) => createState ? createWithEqualityFnImpl(createState, defaultEqualityFn) : createWithEqualityFnImpl);
//#endregion
export { createWithEqualityFn, useStoreWithEqualityFn };
