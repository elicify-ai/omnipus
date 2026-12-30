import { i as __reExport, r as __exportAll, s as __toESM } from "./rolldown-runtime-DjZvzdoc.js";
import { t as require_react } from "./react-CiS6_YJy.js";
//#region node_modules/@assistant-ui/tap/dist/core/helpers/execution-context.js
var currentResourceFiber = null;
function withResourceFiber(fiber, fn) {
	fiber.currentIndex = 0;
	fiber.wipContextDeps = null;
	fiber.wipCommitCallbacks = [];
	const previousContext = currentResourceFiber;
	currentResourceFiber = fiber;
	try {
		fn();
		fiber.isFirstRender = false;
		if (fiber.cells.length !== fiber.currentIndex) throw new Error(`Rendered ${fiber.currentIndex} hooks but expected ${fiber.cells.length}. Hooks must be called in the exact same order in every render.`);
	} finally {
		currentResourceFiber = previousContext;
	}
}
function getCurrentResourceFiber() {
	if (!currentResourceFiber) throw new Error("No resource fiber available");
	return currentResourceFiber;
}
function peekResourceFiber() {
	return currentResourceFiber;
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/context.js
var defaultContextValue = Symbol("tap.Context.defaultValue");
var asTap = (context) => context;
var currentContext = /* @__PURE__ */ new Map();
var changedContexts = /* @__PURE__ */ new Set();
var cloneCurrentTapContext = () => new Map(currentContext);
var withTapContextRoot = (context, fn) => {
	const previousContext = currentContext;
	currentContext = context;
	try {
		return fn();
	} finally {
		currentContext = previousContext;
	}
};
var attachDefaultValueToContext = (context, defaultValue) => {
	context[defaultContextValue] = defaultValue;
};
var isTapContext = (context) => typeof context === "object" && context !== null && defaultContextValue in context;
var isReactContext = (context) => typeof context === "object" && context !== null && "$$typeof" in context && context.$$typeof === Symbol.for("react.context");
var isReadableTapContext = (context) => isTapContext(context) || isReactContext(context);
var assertTapContext = (context) => {
	if (isTapContext(context)) return;
	if (isReactContext(context)) {
		attachDefaultValueToContext(context, context._currentValue ?? context._currentValue2);
		return;
	}
	throw new Error("A tap resource's `use()` only accepts a tap context.");
};
var useContextProvider = (context, value, fn) => {
	if (typeof context !== "object" || context === null) throw new Error("useContextProvider only accepts a React context.");
	assertTapContext(context);
	const key = context;
	const currentFiber = getCurrentResourceFiber();
	const committedValueRef = useRef(void 0);
	const didChange = committedValueRef.current === void 0 || !Object.is(committedValueRef.current.value, value);
	useEffect(() => {
		committedValueRef.current = { value };
	}, [value]);
	const previousValue = currentContext.get(key);
	const hadPreviousValue = previousValue !== void 0 || currentContext.has(key);
	currentContext.set(key, {
		value,
		source: currentFiber
	});
	try {
		return withChangedContext(key, didChange, fn);
	} finally {
		if (hadPreviousValue) currentContext.set(key, previousValue);
		else currentContext.delete(key);
	}
};
var withChangedContext = (context, didChange, fn) => {
	const restoreChangedContext = changedContexts.has(context);
	if (didChange) changedContexts.add(context);
	else changedContexts.delete(context);
	try {
		return fn();
	} finally {
		if (restoreChangedContext) changedContexts.add(context);
		else changedContexts.delete(context);
	}
};
var useTapContext = (context) => {
	assertTapContext(context);
	const key = context;
	const contextValue = getCurrentContextValue(key, context);
	const currentFiber = getCurrentResourceFiber();
	(currentFiber.wipContextDeps ??= /* @__PURE__ */ new Map()).set(key, contextValue.source);
	return contextValue.value;
};
var getCurrentContextValue = (key, context) => currentContext.get(key) ?? {
	value: asTap(context)[defaultContextValue],
	source: null
};
var mergeContextDeps = (targetFiber, sourceFiber, target, source) => {
	if (!source) return target;
	let next = target;
	for (const [context, providerFiber] of source) {
		if (providerFiber === sourceFiber || providerFiber === targetFiber) continue;
		(next ??= /* @__PURE__ */ new Map()).set(context, providerFiber);
	}
	return next;
};
var bubbleContextDeps = (fiber, contextDeps = fiber.wipContextDeps) => {
	const currentFiber = peekResourceFiber();
	if (!currentFiber || !contextDeps) return;
	currentFiber.wipContextDeps = mergeContextDeps(currentFiber, fiber, currentFiber.wipContextDeps, contextDeps);
};
var hasChangedContexts = () => changedContexts.size > 0;
var hasContextDepsChanged = (fiber) => {
	if (!fiber.contextDeps || !hasChangedContexts()) return false;
	for (const context of changedContexts.keys()) if (fiber.contextDeps.has(context)) return true;
	return false;
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/helpers/commit.js
var COMMIT_PRIORITIES = [
	0,
	1,
	2,
	3
];
function commitAllCallbacks(callbacks) {
	const errors = [];
	for (const priority of COMMIT_PRIORITIES) {
		const lane = callbacks[priority];
		if (lane === void 0) continue;
		for (let i = 0; i < lane.length; i++) try {
			lane[i]();
		} catch (error) {
			errors.push(error);
		}
	}
	if (errors.length > 0) if (errors.length === 1) throw errors[0];
	else {
		for (const error of errors) console.error(error);
		throw new AggregateError(errors, "Errors during commit");
	}
}
function cleanupAllEffects(executionContext) {
	const errors = [];
	for (const cell of executionContext.cells) if (cell?.type === "effect") {
		cell.deps = null;
		if (cell.cleanup) try {
			cell.cleanup?.();
		} catch (e) {
			errors.push(e);
		} finally {
			cell.cleanup = void 0;
		}
	}
	if (errors.length > 0) if (errors.length === 1) throw errors[0];
	else {
		for (const error of errors) console.error(error);
		throw new AggregateError(errors, "Errors during cleanup");
	}
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/helpers/env.js
var isDevelopment = typeof process !== "undefined" && true;
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/helpers/root.js
var createResourceFiberRoot = (dispatchUpdate) => {
	return {
		version: 0,
		committedVersion: 0,
		context: cloneCurrentTapContext(),
		dispatchUpdate,
		changelog: [],
		rollbackCallbacks: []
	};
};
var commitRoot = (root) => {
	root.committedVersion = root.version;
	root.changelog.length = 0;
	root.rollbackCallbacks.length = 0;
};
var setRootVersion = (root, version) => {
	const rollback = root.version > version;
	root.version = version;
	if (rollback) {
		for (let i = 0; i < root.rollbackCallbacks.length; i++) root.rollbackCallbacks[i]();
		root.rollbackCallbacks.length = 0;
		if (version === root.committedVersion) root.changelog.length = 0;
		else {
			if (root.committedVersion > version) throw new Error("Version is less than committed version");
			while (root.committedVersion + root.changelog.length > version) root.changelog.pop();
			for (let i = 0; i < root.changelog.length; i++) applyChangelogRecord(root.changelog[i]);
			commitRoot(root);
		}
	}
};
var applyChangelogRecord = (record) => {
	markReducerDirty(record.fiber, record.cell);
	if (!record.queued) {
		record.queued = true;
		(record.cell.queue ??= []).push(record);
	}
};
var addCommit = (fiber, priority, callback) => {
	const callbacks = fiber.wipCommitCallbacks;
	(callbacks[priority] ??= []).push(callback);
};
var addRollback = (root, callback) => {
	root.rollbackCallbacks.push(callback);
};
var markReducerDirty = (fiber, cell) => {
	if (cell.isDirty) return;
	cell.isDirty = true;
	fiber.markDirty?.();
	addRollback(fiber.root, () => {
		if (cell.queue !== null) {
			for (const record of cell.queue) record.queued = false;
			cell.queue = null;
		}
		cell.workInProgress = cell.current;
		cell.isDirty = false;
	});
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/utils/hookErrors.js
var throwRenderedMoreHooks = () => {
	throw new Error("Rendered more hooks than during the previous render. Hooks must be called in the exact same order in every render.");
};
var throwHookOrderChanged = () => {
	throw new Error("Hook order changed between renders");
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useReducer.js
var dispatchOnFiber = (fiber, record, eagerReducer) => {
	if (fiber.isNeverMounted) throw new Error("Resource updated before mount");
	let evaluated = false;
	let hasWork = true;
	fiber.root.dispatchUpdate(() => {
		if (evaluated) return hasWork;
		evaluated = true;
		if (eagerReducer && fiber.root.changelog.length === 0 && !record.cell.isDirty && !record.hasEagerState) {
			record.eagerState = eagerReducer(record.cell.workInProgress, record.action);
			record.hasEagerState = true;
			hasWork = !Object.is(record.cell.current, record.eagerState);
		}
		return hasWork;
	}, () => {
		evaluated = true;
		hasWork = true;
		applyChangelogRecord(record);
		fiber.root.changelog.push(record);
		return true;
	});
};
var createReducerCell = (fiber, reducer, initialArg, initFn, eagerBailout) => {
	const initialState = initFn ? initFn(initialArg) : initialArg;
	if (isDevelopment && fiber.devStrictMode && initFn) initFn(initialArg);
	const cell = {
		type: "reducer",
		workInProgress: initialState,
		current: initialState,
		isDirty: false,
		queue: null,
		renderQueue: null,
		reducer,
		dispatch: (action) => {
			const currentFiber = peekResourceFiber();
			if (currentFiber !== null) {
				if (currentFiber !== fiber) throw new Error("Cannot update a resource while rendering a different resource.");
				(fiber.renderPendingCells ??= /* @__PURE__ */ new Set()).add(cell);
				(cell.renderQueue ??= []).push(action);
			} else dispatchOnFiber(fiber, {
				fiber,
				cell,
				action,
				hasEagerState: false,
				eagerState: void 0,
				queued: false
			}, eagerBailout ? reducer : void 0);
		}
	};
	return cell;
};
function useReducerImpl(reducer, initialArg, initFn, eagerBailout) {
	const fiber = getCurrentResourceFiber();
	const index = fiber.currentIndex++;
	const existing = fiber.cells[index];
	const cell = (() => {
		if (existing !== void 0) return existing.type === "reducer" ? existing : throwHookOrderChanged();
		if (!fiber.isFirstRender && index >= fiber.cells.length) throwRenderedMoreHooks();
		const cell = createReducerCell(fiber, reducer, initialArg, initFn, eagerBailout);
		fiber.cells[index] = cell;
		return cell;
	})();
	const queue = cell.queue;
	if (queue !== null) {
		const sameReducer = reducer === cell.reducer;
		for (let i = 0; i < queue.length; i++) {
			const item = queue[i];
			if (!item.hasEagerState || !sameReducer) {
				item.eagerState = reducer(cell.workInProgress, item.action);
				item.hasEagerState = true;
				if (isDevelopment && fiber.devStrictMode) item.eagerState = reducer(cell.workInProgress, item.action);
			} else if (isDevelopment && fiber.devStrictMode) reducer(cell.workInProgress, item.action);
			item.queued = false;
			cell.workInProgress = item.eagerState;
		}
		cell.queue = null;
	}
	cell.reducer = reducer;
	if (cell.renderQueue !== null) {
		let derived = cell.workInProgress;
		for (const action of cell.renderQueue) derived = reducer(derived, action);
		cell.renderQueue = null;
		fiber.renderPendingCells?.delete(cell);
		if (!Object.is(derived, cell.workInProgress)) {
			markReducerDirty(fiber, cell);
			cell.workInProgress = derived;
		}
	}
	if (cell.isDirty) addCommit(fiber, 0, () => {
		cell.current = cell.workInProgress;
		cell.isDirty = false;
	});
	return [cell.workInProgress, cell.dispatch];
}
function useReducer$1(reducer, initialArg, init) {
	return useReducerImpl(reducer, initialArg, init, false);
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useState.js
var stateReducer = (state, action) => typeof action === "function" ? action(state) : action;
var stateInit = (initial) => initial === void 0 ? void 0 : typeof initial === "function" ? initial() : initial;
function useState$1(initial) {
	return useReducerImpl(stateReducer, initial, stateInit, true);
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/utils/depsShallowEqual.js
var depsShallowEqual = (a, b) => {
	if (isDevelopment && a.length !== b.length) console.error(`The final argument passed to a hook changed size between renders. The order and size of this array must remain constant.

Previous: [${a.join(", ")}]\nIncoming: [${b.join(", ")}]`);
	for (let i = 0; i < a.length && i < b.length; i++) if (!Object.is(a[i], b[i])) return false;
	return true;
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useMemo.js
var addMemoCommit = (fiber, cell) => {
	addCommit(fiber, 0, () => {
		cell.current = cell.wip;
		cell.currentDeps = cell.wipDeps;
		cell.isDirty = false;
	});
};
var useMemo$1 = (fn, deps) => {
	const fiber = getCurrentResourceFiber();
	const index = fiber.currentIndex++;
	let cell = fiber.cells[index];
	if (cell === void 0) {
		if (!fiber.isFirstRender && index >= fiber.cells.length) throwRenderedMoreHooks();
		const value = fn();
		if (isDevelopment && fiber.devStrictMode) fn();
		cell = {
			type: "memo",
			current: value,
			currentDeps: deps,
			wip: value,
			wipDeps: deps,
			isDirty: false
		};
		fiber.cells[index] = cell;
		return value;
	}
	if (cell.type !== "memo") throwHookOrderChanged();
	const memoCell = cell;
	if (depsShallowEqual(memoCell.wipDeps, deps)) {
		if (memoCell.isDirty) addMemoCommit(fiber, memoCell);
		return memoCell.wip;
	}
	const value = fn();
	if (isDevelopment && fiber.devStrictMode) fn();
	memoCell.wip = value;
	memoCell.wipDeps = deps;
	if (!memoCell.isDirty) {
		memoCell.isDirty = true;
		addRollback(fiber.root, () => {
			memoCell.wip = memoCell.current;
			memoCell.wipDeps = memoCell.currentDeps;
			memoCell.isDirty = false;
		});
	}
	addMemoCommit(fiber, memoCell);
	return value;
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useRef.js
function useRef$2(initialValue) {
	return useMemo$1(() => ({ current: initialValue }), []);
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useCallback.js
var useCallback$2 = (fn, deps) => {
	return useMemo$1(() => fn, deps);
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useEffect.js
var newEffect = () => ({
	type: "effect",
	cleanup: void 0,
	deps: null
});
function useEffect$1(effect, deps) {
	const fiber = getCurrentResourceFiber();
	const index = fiber.currentIndex++;
	const existing = fiber.cells[index];
	const cell = existing === void 0 ? newEffect() : existing.type === "effect" ? existing : throwHookOrderChanged();
	if (existing === void 0) {
		if (!fiber.isFirstRender && index >= fiber.cells.length) throwRenderedMoreHooks();
		fiber.cells[index] = cell;
	}
	if (deps && cell.deps && depsShallowEqual(cell.deps, deps)) return;
	if (cell.deps !== null && !!deps !== !!cell.deps) throw new Error("useEffect called with and without dependencies across re-renders");
	addCommit(fiber, 2, () => {
		try {
			cell.cleanup?.();
		} finally {
			cell.cleanup = void 0;
		}
	});
	addCommit(fiber, 3, () => {
		try {
			const cleanup = effect();
			if (cleanup !== void 0 && typeof cleanup !== "function") throw new Error(`An effect function must either return a cleanup function or nothing. Received: ${typeof cleanup}`);
			cell.cleanup = cleanup;
		} finally {
			cell.deps = deps;
		}
	});
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useEffectEvent.js
/**
* Creates a stable function reference that always calls the most recent version of the callback.
* Similar to React's useEffectEvent hook.
*
* @param callback - The callback function to wrap
* @returns A stable function reference that always calls the latest callback
*
* @example
* ```typescript
* const handleClick = useEffectEvent((value: string) => {
*   console.log(value);
* });
* // handleClick reference is stable, but always calls the latest version
* ```
*/
function useEffectEvent$1(callback) {
	const fiber = getCurrentResourceFiber();
	const callbackRef = useRef$2(callback);
	if (callbackRef.current !== callback) addCommit(fiber, 1, () => {
		callbackRef.current = callback;
	});
	return useCallback$2(((...args) => {
		if (isDevelopment && peekResourceFiber()) throw new Error("useEffectEvent cannot be called during render");
		return callbackRef.current(...args);
	}), []);
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/use.js
/**
* Reads a context from inside a resource render, the tap equivalent of React's
* `use(Context)` / `useContext(Context)`. Accepts React contexts.
*/
var use$1 = (usable) => {
	if (!isReadableTapContext(usable)) throw new Error("A tap resource's `use()` only accepts a tap context.");
	return useTapContext(usable);
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useSyncExternalStore.js
var useSyncExternalStore$1 = (subscribe, getSnapshot, getServerSnapshot = getSnapshot) => {
	const isFirstRender = useRef$2(true);
	const value = isFirstRender.current ? getServerSnapshot() : getSnapshot();
	isFirstRender.current = false;
	const [, forceUpdate] = useState$1(0);
	const onStoreChange = useEffectEvent$1(() => {
		if (!Object.is(value, getSnapshot())) forceUpdate((c) => c + 1);
	});
	useEffect$1(() => {
		onStoreChange();
		return subscribe(onStoreChange);
	}, [subscribe]);
	return value;
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-hooks/useDebugValue.js
var useDebugValue$1 = (_value, _format) => {};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-shim/useReactEffectEvent.js
var import_react = /* @__PURE__ */ __toESM(require_react(), 1);
var ReactRuntime$2 = import_react.default;
function useReactEffectEventShim(callback) {
	const callbackRef = (0, import_react.useRef)(callback);
	(0, import_react.useInsertionEffect)(() => {
		callbackRef.current = callback;
	});
	return (0, import_react.useCallback)(((...args) => callbackRef.current(...args)), []);
}
var useReactEffectEvent = ReactRuntime$2.useEffectEvent ?? useReactEffectEventShim;
//#endregion
//#region node_modules/@assistant-ui/tap/dist/react-shim/index.js
var react_shim_exports = /* @__PURE__ */ __exportAll({
	createContext: () => createContext,
	default: () => import_react.default,
	use: () => use,
	useCallback: () => useCallback,
	useContext: () => useContext,
	useDebugValue: () => useDebugValue,
	useEffect: () => useEffect,
	useEffectEvent: () => useEffectEvent,
	useLayoutEffect: () => useLayoutEffect,
	useMemo: () => useMemo,
	useReducer: () => useReducer,
	useRef: () => useRef,
	useState: () => useState,
	useSyncExternalStore: () => useSyncExternalStore
});
__reExport(react_shim_exports, /* @__PURE__ */ __toESM(require_react()));
var inTap = () => peekResourceFiber() !== null;
var ReactRuntime$1 = import_react.default;
var useState = (initialState) => inTap() ? useState$1(initialState) : ReactRuntime$1.useState(initialState);
var useReducer = (reducer, initialArg, init) => inTap() ? useReducer$1(reducer, initialArg, init) : ReactRuntime$1.useReducer(reducer, initialArg, init);
var useRef = (initialValue) => inTap() ? useRef$2(initialValue) : ReactRuntime$1.useRef(initialValue);
var useMemo = (factory, deps) => inTap() ? useMemo$1(factory, deps) : ReactRuntime$1.useMemo(factory, deps);
var useCallback = (callback, deps) => inTap() ? useCallback$2(callback, deps) : ReactRuntime$1.useCallback(callback, deps);
var useEffect = (effect, deps) => inTap() ? useEffect$1(effect, deps) : ReactRuntime$1.useEffect(effect, deps);
var useLayoutEffect = (effect, deps) => inTap() ? useEffect$1(effect, deps) : ReactRuntime$1.useLayoutEffect(effect, deps);
var useEffectEvent = (callback) => inTap() ? useEffectEvent$1(callback) : useReactEffectEvent(callback);
var useSyncExternalStore = (subscribe, getSnapshot, getServerSnapshot) => inTap() ? useSyncExternalStore$1(subscribe, getSnapshot, getServerSnapshot) : ReactRuntime$1.useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
var useDebugValue = (value, format) => inTap() ? void 0 : ReactRuntime$1.useDebugValue(value, format);
var createContext = (defaultValue) => {
	const context = ReactRuntime$1.createContext(defaultValue);
	attachDefaultValueToContext(context, defaultValue);
	return context;
};
var use = (usable) => inTap() && isReadableTapContext(usable) ? use$1(usable) : ReactRuntime$1.use(usable);
var useContext = (context) => inTap() && isReadableTapContext(context) ? use$1(context) : ReactRuntime$1.useContext(context);
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/resource.js
function resource(hook) {
	return (...args) => ({
		hook,
		args
	});
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/withKey.js
function withKey(key, element, deps) {
	return deps ? {
		...element,
		key,
		deps
	} : {
		...element,
		key
	};
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/scheduler.js
var MAX_FLUSH_LIMIT = 50;
var flushState = {
	schedulers: /* @__PURE__ */ new Set([]),
	isScheduled: false
};
var UpdateScheduler = class {
	_task;
	_isDirty = false;
	constructor(_task) {
		this._task = _task;
	}
	get isDirty() {
		return this._isDirty;
	}
	markDirty() {
		this._isDirty = true;
		flushState.schedulers.add(this);
		scheduleFlush();
	}
	runTask() {
		this._isDirty = false;
		this._task();
	}
};
var scheduleFlush = () => {
	if (flushState.isScheduled) return;
	flushState.isScheduled = true;
	scheduleMacrotask();
};
var flushScheduled = () => {
	try {
		const errors = [];
		let flushDepth = 0;
		for (const scheduler of flushState.schedulers) {
			flushState.schedulers.delete(scheduler);
			if (!scheduler.isDirty) continue;
			flushDepth++;
			if (flushDepth > MAX_FLUSH_LIMIT) throw new Error("Maximum update depth exceeded. This can happen when a resource repeatedly calls setState inside useEffect.");
			try {
				scheduler.runTask();
			} catch (error) {
				errors.push(error);
			}
		}
		if (errors.length > 0) if (errors.length === 1) throw errors[0];
		else {
			for (const error of errors) console.error(error);
			throw new AggregateError(errors, "Errors occurred during flushSync");
		}
	} finally {
		flushState.schedulers.clear();
		flushState.isScheduled = false;
	}
};
var scheduleMacrotask = (() => {
	if (typeof MessageChannel !== "undefined") {
		const channel = new MessageChannel();
		channel.port1.onmessage = flushScheduled;
		return () => channel.port2.postMessage(null);
	}
	return () => setTimeout(flushScheduled, 0);
})();
var flushTapSync = (callback) => {
	const prev = flushState;
	flushState = {
		schedulers: /* @__PURE__ */ new Set([]),
		isScheduled: true
	};
	try {
		const value = callback();
		flushScheduled();
		return value;
	} finally {
		flushState = prev;
	}
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/react-dispatcher.js
var tapDispatcher = {
	useState: useState$1,
	useReducer: useReducer$1,
	useRef: useRef$2,
	useMemo: useMemo$1,
	useCallback: useCallback$2,
	useEffect: useEffect$1,
	useLayoutEffect: useEffect$1,
	useInsertionEffect: useEffect$1,
	useEffectEvent: useEffectEvent$1,
	useContext: use$1,
	use: use$1,
	useSyncExternalStore: useSyncExternalStore$1,
	useDebugValue: useDebugValue$1
};
var ReactRuntime = import_react.default;
var internals = ReactRuntime.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE ?? ReactRuntime.__SECRET_INTERNALS_DO_NOT_USE_OR_YOU_WILL_BE_FIRED;
var slot = internals == null ? null : "H" in internals ? {
	get current() {
		return internals.H;
	},
	set current(d) {
		internals.H = d;
	}
} : "ReactCurrentDispatcher" in internals ? {
	get current() {
		return internals.ReactCurrentDispatcher.current;
	},
	set current(d) {
		internals.ReactCurrentDispatcher.current = d;
	}
} : null;
/**
* Runs a resource body with tap's React dispatcher installed, so real React
* hooks called inside it (`import { useState } from "react"`) route to tap, then
* restores the previous dispatcher. If React's internal dispatcher slot can't be
* found (an unsupported React version), the body runs unchanged and `react`
* hooks inside it keep throwing React's "invalid hook call".
*/
function withReactDispatcher(render) {
	if (!slot) return render();
	const previous = slot.current;
	slot.current = tapDispatcher;
	try {
		return render();
	} finally {
		slot.current = previous;
	}
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/ResourceFiber.js
function createResourceFiber(hook, root, markDirty = void 0, strictMode) {
	return {
		hook,
		root,
		markDirty,
		devStrictMode: strictMode,
		cells: [],
		contextDeps: null,
		wipContextDeps: null,
		commitCallbacks: null,
		wipCommitCallbacks: null,
		memoCache: {
			current: null,
			workInProgress: null,
			index: 0
		},
		renderPendingCells: null,
		currentIndex: 0,
		isFirstRender: true,
		isMounted: false,
		isNeverMounted: true
	};
}
function unmountResourceFiber(fiber) {
	if (!fiber.isMounted) throw new Error("Tried to unmount a fiber that is already unmounted");
	fiber.isMounted = false;
	cleanupAllEffects(fiber);
}
function renderResourceFiber(fiber, args) {
	fiber.memoCache.workInProgress = null;
	if (fiber.renderPendingCells !== null) {
		for (const cell of fiber.renderPendingCells) cell.renderQueue = null;
		fiber.renderPendingCells.clear();
	}
	let passes = 0;
	let value;
	do {
		if (++passes > 25) throw new Error("Too many re-renders. tap limits the number of renders to prevent an infinite loop.");
		fiber.memoCache.index = 0;
		withResourceFiber(fiber, () => {
			value = withReactDispatcher(() => fiber.hook(...args));
		});
	} while ((fiber.renderPendingCells?.size ?? 0) > 0);
	bubbleContextDeps(fiber);
	return value;
}
function commitResourceFiber(fiber) {
	const commitCallbacks = fiber.wipCommitCallbacks ?? fiber.commitCallbacks ?? [];
	fiber.wipCommitCallbacks = null;
	fiber.commitCallbacks = commitCallbacks;
	fiber.isMounted = true;
	fiber.contextDeps = fiber.wipContextDeps;
	commitRoot(fiber.root);
	if (fiber.memoCache.workInProgress !== null) {
		fiber.memoCache.current = fiber.memoCache.workInProgress;
		fiber.memoCache.workInProgress = null;
	}
	if (isDevelopment && fiber.isNeverMounted && fiber.devStrictMode === "root") {
		fiber.isNeverMounted = false;
		commitAllCallbacks(commitCallbacks);
		cleanupAllEffects(fiber);
	}
	fiber.isNeverMounted = false;
	commitAllCallbacks(commitCallbacks);
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/utils/useDevStrictMode.js
var getTapDevMode = () => {
	const currentResourceFiber = getCurrentResourceFiber();
	if (currentResourceFiber.devStrictMode) return currentResourceFiber.isFirstRender ? "child" : "root";
	return null;
};
var child = () => "child";
var notDevMode = () => null;
var useDevStrictModeReact = () => {
	if (!isDevelopment) return notDevMode;
	const count = useRef(0);
	useState(() => count.current++);
	if (count.current !== 2) return notDevMode;
	return child;
};
var useDevStrictMode = () => {
	return peekResourceFiber() ? getTapDevMode : useDevStrictModeReact();
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/useTapRoot.js
var useHostRoot = (render) => render();
var useTapRoot = (render) => {
	const [scheduler] = useState(() => new UpdateScheduler(() => handleUpdate()));
	const [queue] = useState(() => []);
	const getDevStrictMode = useDevStrictMode();
	const [fiber] = useState(() => {
		const root = createResourceFiberRoot((evaluate, apply) => {
			if (!scheduler.isDirty) {
				if (!evaluate()) return;
				apply();
			}
			setRootVersion(root, root.committedVersion + root.changelog.length);
			queue.push(apply);
			scheduler.markDirty();
		});
		return createResourceFiber(useHostRoot, root, void 0, getDevStrictMode());
	});
	const context = cloneCurrentTapContext();
	const drainedCount = fiber.root.version - fiber.root.committedVersion;
	const render2 = withTapContextRoot(context, () => {
		return renderResourceFiber(fiber, [render]);
	});
	const isMountedRef = useRef(false);
	const committedArgsRef = useRef([render]);
	const valueRef = useRef(render2);
	const [subscribers] = useState(() => /* @__PURE__ */ new Set());
	const publish = (output) => {
		if (scheduler.isDirty || valueRef.current === output) return;
		valueRef.current = output;
		subscribers.forEach((listener) => listener());
	};
	const handleUpdate = useEffectEvent(() => {
		setRootVersion(fiber.root, fiber.root.committedVersion);
		queue.forEach((callback) => {
			if (isDevelopment && fiber.devStrictMode) callback();
			callback();
		});
		setRootVersion(fiber.root, fiber.root.committedVersion + fiber.root.changelog.length);
		if (isDevelopment && fiber.devStrictMode) withTapContextRoot(fiber.root.context, () => {
			return renderResourceFiber(fiber, committedArgsRef.current);
		});
		const render = withTapContextRoot(fiber.root.context, () => {
			return renderResourceFiber(fiber, committedArgsRef.current);
		});
		if (scheduler.isDirty) throw new Error("Scheduler is dirty, this should never happen");
		commitRoot(fiber.root);
		queue.length = 0;
		if (isMountedRef.current) commitResourceFiber(fiber);
		publish(render);
	});
	useEffect(() => {
		isMountedRef.current = true;
		return () => {
			isMountedRef.current = false;
			unmountResourceFiber(fiber);
		};
	}, [fiber]);
	useEffect(() => {
		committedArgsRef.current = [render];
		commitRoot(fiber.root);
		queue.splice(0, drainedCount);
		fiber.root.context = context;
		commitResourceFiber(fiber);
		publish(render2);
	});
	return useMemo(() => ({
		getValue: () => valueRef.current,
		subscribe: (listener) => {
			subscribers.add(listener);
			return () => subscribers.delete(listener);
		}
	}), [subscribers]);
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/core/createTapRoot.js
var createTapRoot = (render) => {
	const fiber = createResourceFiber(useTapRoot, createResourceFiberRoot((evaluate, apply) => {
		new UpdateScheduler(() => {
			if (evaluate()) {
				apply();
				throw new Error("Unexpected rerender of createTapRoot outer fiber");
			}
			return false;
		}).markDirty();
	}), void 0, isDevelopment ? "root" : null);
	if (isDevelopment && fiber.devStrictMode === "root") renderResourceFiber(fiber, [render]);
	const rendered = renderResourceFiber(fiber, [render]);
	flushTapSync(() => commitResourceFiber(fiber));
	return {
		...rendered,
		unmount: () => {
			unmountResourceFiber(fiber);
		}
	};
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/utils/useResourceFiberHostUtils.js
var useResourceFiberHostUtilsTap = () => {
	const versionRef = useRef(0);
	const version = versionRef.current;
	const parent = getCurrentResourceFiber();
	return {
		version,
		markDirty: useMemo(() => () => {
			versionRef.current++;
			parent?.markDirty?.();
		}, [parent]),
		root: parent.root
	};
};
var useResourceFiberHostUtilsReact = () => {
	const [root] = useState(() => {
		return createResourceFiberRoot((evaluateUpdate, applyUpdate) => {
			let eagerBail = false;
			evaluate((version) => {
				eagerBail = !evaluateUpdate();
				return eagerBail ? version : version + 1;
			});
			if (!eagerBail) apply(applyUpdate);
		});
	});
	const [version, apply] = useReducer((v, applyUpdate) => {
		setRootVersion(root, v);
		return v + (applyUpdate() ? 1 : 0);
	}, 0);
	const [, evaluate] = useState(0);
	setRootVersion(root, version);
	return {
		root,
		version,
		markDirty: void 0
	};
};
var useResourceFiberHost = () => {
	const getDevMode = useDevStrictMode();
	const { root, version, markDirty } = peekResourceFiber() ? useResourceFiberHostUtilsTap() : useResourceFiberHostUtilsReact();
	return {
		version,
		createFiber: useCallback((hook, _key, onDirty) => {
			return createResourceFiber(hook, root, onDirty ? () => {
				onDirty();
				markDirty?.();
			} : markDirty, getDevMode());
		}, [])
	};
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/utils/useRenderMemo.js
var useRenderMemo = (callback, deps, disableMemo) => {
	const stateRef = useRef(null);
	const state = stateRef.current ?? (stateRef.current = {
		wipDeps: null,
		wip: null,
		currentDeps: null,
		current: null
	});
	state.wipDeps = state.currentDeps;
	state.wip = state.current;
	useEffect(() => {
		state.currentDeps = state.wipDeps;
		state.current = state.wip;
	});
	if (!disableMemo && state.currentDeps && depsShallowEqual(state.currentDeps, deps)) return state.current;
	state.wipDeps = deps;
	state.wip = callback();
	return state.wip;
};
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/useResource.js
function useResource(element) {
	const { version, createFiber } = useResourceFiberHost();
	const fiber = useMemo(() => {
		return createFiber(element.hook, element.key);
	}, [
		element.hook,
		element.key,
		createFiber
	]);
	const result = useRenderMemo(() => ({ value: renderResourceFiber(fiber, element.args) }), [
		fiber,
		version,
		element.args
	], hasContextDepsChanged(fiber));
	useEffect(() => () => unmountResourceFiber(fiber), [fiber]);
	useEffect(() => {
		commitResourceFiber(fiber);
	}, [fiber, result]);
	return result.value;
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/useResources.js
var markChildDirty = (fibers, key) => {
	const state = fibers.get(key);
	if (state) state.isDirty = true;
};
var canReuse = (state, deps) => !state.isDirty && !hasContextDepsChanged(state.fiber) && deps !== void 0 && state.committedDeps !== void 0 && depsShallowEqual(state.committedDeps, deps);
var hasAnyChildContextDepsChanged = (fibers) => {
	if (!hasChangedContexts()) return false;
	for (const { fiber } of fibers.values()) if (hasContextDepsChanged(fiber)) return true;
	return false;
};
function useResources(elements) {
	const [fibers] = useState(() => /* @__PURE__ */ new Map());
	const { version, createFiber } = useResourceFiberHost();
	const hasAnyContextDepsChanged = hasAnyChildContextDepsChanged(fibers);
	const val = useRenderMemo(() => {
		const seenKeys = /* @__PURE__ */ new Set();
		const values = [];
		let newCount = 0;
		for (let i = 0; i < elements.length; i++) {
			const element = elements[i];
			const elementKey = element.key;
			if (elementKey === void 0) throw new Error(`useResources did not provide a key for array at index ${i}`);
			if (seenKeys.has(elementKey)) throw new Error(`Duplicate key ${elementKey} in useResources`);
			seenKeys.add(elementKey);
			let state = fibers.get(elementKey);
			if (!state) {
				const fiber = createFiber(element.hook, element.key, () => markChildDirty(fibers, elementKey));
				state = {
					fiber,
					next: {
						value: renderResourceFiber(fiber, element.args),
						deps: element.deps
					},
					isDirty: false,
					committedDeps: void 0,
					committedValue: void 0
				};
				newCount++;
				fibers.set(elementKey, state);
			} else if (state.fiber.hook !== element.hook) {
				const fiber = createFiber(element.hook, element.key, () => markChildDirty(fibers, elementKey));
				const value = renderResourceFiber(fiber, element.args);
				state.next = {
					value,
					deps: element.deps,
					remount: fiber
				};
			} else if (canReuse(state, element.deps)) {
				if (state.fiber.contextDeps) bubbleContextDeps(state.fiber, state.fiber.contextDeps);
				state.next = "skip";
			} else {
				const value = renderResourceFiber(state.fiber, element.args);
				state.next = {
					value,
					deps: element.deps
				};
			}
			values.push(typeof state.next === "object" ? state.next.value : state.committedValue);
		}
		if (fibers.size > values.length - newCount) {
			for (const key of fibers.keys()) if (!seenKeys.has(key)) fibers.get(key).next = "delete";
		}
		return values;
	}, [
		elements,
		fibers,
		createFiber,
		version
	], hasAnyContextDepsChanged);
	useEffect(() => {
		return () => {
			for (const key of fibers.keys()) {
				const fiber = fibers.get(key).fiber;
				unmountResourceFiber(fiber);
			}
		};
	}, [fibers]);
	useEffect(() => {
		for (const [key, state] of fibers.entries()) {
			const next = state.next;
			if (next === "delete") {
				if (state.fiber.isMounted) unmountResourceFiber(state.fiber);
				fibers.delete(key);
			} else if (next === "skip") {} else {
				if (next.remount) {
					unmountResourceFiber(state.fiber);
					state.fiber = next.remount;
				}
				commitResourceFiber(state.fiber);
				state.committedDeps = next.deps;
				state.committedValue = next.value;
				state.isDirty = false;
			}
		}
	}, [val, fibers]);
	return val;
}
//#endregion
//#region node_modules/@assistant-ui/tap/dist/hooks/useTapHost.js
var useHostRender = (render) => render();
var useTapHost = (callback) => {
	const { createFiber } = useResourceFiberHost();
	const fiber = useMemo(() => createFiber(useHostRender, void 0), [createFiber]);
	const render = renderResourceFiber(fiber, [callback]);
	useEffect(() => {
		return () => {
			unmountResourceFiber(fiber);
		};
	}, [fiber]);
	let renderCommitted = false;
	const effects = () => {
		if (renderCommitted && fiber.isMounted) return;
		renderCommitted = true;
		commitResourceFiber(fiber);
	};
	useEffect(effects);
	return {
		value: render,
		effects
	};
};
//#endregion
export { useContextProvider as C, isDevelopment as S, useLayoutEffect as _, useTapRoot as a, useState as b, resource as c, use as d, useCallback as f, useEffectEvent as g, useEffect as h, createTapRoot as i, createContext as l, useDebugValue as m, useResources as n, flushTapSync as o, useContext as p, useResource as r, withKey as s, useTapHost as t, react_shim_exports as u, useMemo as v, peekResourceFiber as w, useSyncExternalStore as x, useRef as y };
