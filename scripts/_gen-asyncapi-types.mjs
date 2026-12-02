/**
 * _gen-asyncapi-types.mjs
 *
 * Generates four files from contracts/asyncapi.yaml:
 *
 *   1. src/lib/api/generated/asyncapi-types.ts
 *      TypeScript interfaces for every AsyncAPI component schema.
 *
 *   2. src/lib/api/generated/_asyncapi-zod-schemas.generated.ts
 *      Zod runtime schemas for every AsyncAPI component schema, as a FRAGMENT
 *      concatenated into schemas.ts by _gen-ts.sh (kept for the existing
 *      schemas.ts consumers/tests that already import WS names from there —
 *      not meant to be imported on its own, see its own header comment).
 *
 *   3. src/lib/api/generated/ws-schemas.ts
 *      The SAME Zod runtime schemas as #2, but as a genuinely self-contained,
 *      standalone module (its own `import { z } from "zod"`, no dependency on
 *      schemas.ts's REST-derived prefix). This is what SPA WS-frame code
 *      (src/lib/ws.ts, src/workers/ws-parser.worker.ts, src/lib/browserLiveWs.ts,
 *      and other runtime WS-frame validators) should import — importing the
 *      WS value schemas from schemas.ts instead pulls in that file's entire
 *      REST Zodios `makeApi([...])` call, which references every REST schema
 *      and defeats tree-shaking, bloating every chunk that imports it
 *      (bundle-budget incident, PR #860 / issue #823 follow-up).
 *
 *   4. src/lib/api/generated/llm-error-messages.ts
 *      The LLMError user-facing copy catalogue, from the x-user-messages
 *      extension on components.schemas.LLMError. src/lib/llm-error.ts consumes
 *      it instead of hand-maintaining `codeToDisplay`; the Go half of the same
 *      catalogue is emitted by scripts/gen-asyncapi-go from the same block, so
 *      the chat bubble and the persisted transcript cannot drift apart.
 *
 * Approach: parse the AsyncAPI YAML, extract components.schemas, convert each
 * JSON Schema to TypeScript + Zod using purpose-built converters.
 * This is intentionally minimal — AsyncAPI 3 codegen tooling is immature and
 * the schema set is small enough to convert deterministically.
 *
 * Run with: node scripts/_gen-asyncapi-types.mjs
 * (Node resolves node_modules from the project root.)
 */

import { readFileSync, writeFileSync, existsSync } from "fs";
import { resolve, dirname, join } from "path";
import { fileURLToPath } from "url";
import { createRequire } from "module";

const __dirname = dirname(fileURLToPath(import.meta.url));
const ROOT = resolve(__dirname, "..");

const require = createRequire(import.meta.url);

// Resolve js-yaml from the nearest node_modules (supports worktree layouts where
// node_modules live in the main repo root rather than the worktree root).
function resolveJsYaml() {
  // Try git to find the main repo root (works even from inside a worktree)
  try {
    const { execSync } = require("child_process");
    const gitCommonDir = execSync("git rev-parse --git-common-dir", {
      cwd: ROOT, encoding: "utf8"
    }).trim();
    // git-common-dir may be a relative path like ".git"; resolve against ROOT
    // so the returned candidate is always absolute (require() needs absolute
    // paths when invoked from a script directory other than node's cwd).
    const mainRepoRoot = resolve(ROOT, dirname(gitCommonDir));
    const candidate = join(mainRepoRoot, "node_modules", "js-yaml", "index.js");
    if (existsSync(candidate)) return candidate;
  } catch (_) {
    // fall through to manual search
  }
  // Fallback: walk up from the script dir
  const candidates = [
    join(ROOT, "node_modules", "js-yaml", "index.js"),
    join(ROOT, "..", "node_modules", "js-yaml", "index.js"),
    join(ROOT, "..", "..", "node_modules", "js-yaml", "index.js"),
    join(ROOT, "..", "..", "..", "node_modules", "js-yaml", "index.js"),
  ];
  for (const p of candidates) {
    if (existsSync(p)) return p;
  }
  throw new Error("js-yaml not found — install it in node_modules");
}

const yaml = require(resolveJsYaml());

// Resolve the contracts directory. Always prefer the worktree's own contracts/
// dir first (important when running from a git worktree with local changes).
// Falls back to the main repo root via --git-common-dir for cases where the
// contracts dir only lives in the main repo.
function resolveContractsDir() {
  // Primary: worktree-local contracts/ dir (handles local schema changes in worktrees)
  const localContracts = join(ROOT, "contracts");
  if (existsSync(localContracts)) return localContracts;

  // Secondary: main repo root via git
  const { execSync } = require("child_process");
  try {
    const gitCommonDir = execSync("git rev-parse --git-common-dir", {
      cwd: ROOT, encoding: "utf8"
    }).trim();
    // Resolve against ROOT so a relative ".git" becomes absolute.
    const mainRepoRoot = resolve(ROOT, dirname(gitCommonDir));
    const contractsPath = join(mainRepoRoot, "contracts");
    if (existsSync(contractsPath)) return contractsPath;
  } catch (_) {
    // fall through
  }
  // Fallback: try known relative locations
  for (const rel of ["../contracts", "../../contracts", "../../../contracts"]) {
    const p = resolve(ROOT, rel);
    if (existsSync(p)) return p;
  }
  throw new Error("contracts/ directory not found");
}

const CONTRACTS_DIR = resolveContractsDir();

const asyncapiPath = resolve(CONTRACTS_DIR, "asyncapi.yaml");
const outPath = resolve(ROOT, "src/lib/api/generated/asyncapi-types.ts");
const zodOutPath = resolve(ROOT, "src/lib/api/generated/_asyncapi-zod-schemas.generated.ts");
const wsSchemasOutPath = resolve(ROOT, "src/lib/api/generated/ws-schemas.ts");
const messagesOutPath = resolve(ROOT, "src/lib/api/generated/llm-error-messages.ts");

const doc = yaml.load(readFileSync(asyncapiPath, "utf8"));
const schemas = doc.components?.schemas ?? {};

// ── JSON Schema → TypeScript converter ──────────────────────────────────────

/** Convert a single JSON Schema node to a TypeScript type string. */
function schemaToTs(schema, indent = 0, schemaName = "") {
  if (!schema) return "unknown";

  // nullable: true — JSON Schema (OpenAPI 3.0-style) nullable marker, not a
  // JSON Schema keyword this generator otherwise interprets. Handled once,
  // generically, for every type shape below (primitive/array/object/enum/
  // $ref) by stripping the marker and unioning the base type with `null`,
  // rather than threading nullable-awareness through every branch — every
  // pre-existing `nullable: true` field in contracts/asyncapi.yaml
  // (SubagentStateFrame.steering_receipt, TaskRunStatusFrame.occurrence_ms)
  // silently generated as non-nullable before this, which ADR-092's
  // auto_approve field (also nullable: true) surfaced.
  if (schema.nullable) {
    const { nullable, ...rest } = schema;
    return `${schemaToTs(rest, indent, schemaName)} | null`;
  }

  const pad = "  ".repeat(indent);
  const inner = "  ".repeat(indent + 1);

  // $ref to sibling schema — use the name directly
  if (schema.$ref) {
    const parts = schema.$ref.split("/");
    return parts[parts.length - 1];
  }

  // const literal
  if (schema.const !== undefined) {
    return JSON.stringify(schema.const);
  }

  // enum
  if (Array.isArray(schema.enum)) {
    return schema.enum.map((v) => JSON.stringify(v)).join(" | ");
  }

  // type-based
  const type = schema.type;

  if (type === "string") return "string";
  if (type === "number") return "number";
  if (type === "integer") return "number";
  if (type === "boolean") return "boolean";

  if (type === "array") {
    if (schema.items) {
      return `Array<${schemaToTs(schema.items, indent)}>`;
    }
    return "Array<unknown>";
  }

  if (type === "object" || schema.properties) {
    const required = new Set(schema.required ?? []);
    const props = schema.properties ?? {};
    const lines = [];
    for (const [key, propSchema] of Object.entries(props)) {
      const opt = required.has(key) ? "" : "?";
      const tsType = schemaToTs(propSchema, indent + 1);
      lines.push(`${inner}${key}${opt}: ${tsType};`);
    }
    if (schema.additionalProperties === true || (typeof schema.additionalProperties === "object" && schema.additionalProperties !== false)) {
      lines.push(`${inner}[key: string]: unknown;`);
    }
    if (lines.length === 0) {
      return "Record<string, unknown>";
    }
    return `{\n${lines.join("\n")}\n${pad}}`;
  }

  // empty schema (result: {}) — any JSON value
  if (!type && !schema.properties && !schema.items && !schema.$ref && !schema.enum && schema.const === undefined) {
    return "unknown";
  }

  return "unknown";
}

// ── JSON Schema → Zod expression converter ───────────────────────────────────

/**
 * Convert a single JSON Schema node to a Zod expression string.
 * Uses passthrough() for objects with additionalProperties, strict() otherwise.
 * All schemas are referenced by their const-names so forward/back references
 * resolve at expression-evaluation time (they're all `export const` in scope).
 *
 * @param schema  JSON Schema node
 * @param indent  number of leading spaces for the outermost expression line
 */
function schemaToZod(schema, indent = 0) {
  if (!schema) return "z.unknown()";

  // nullable: true — see the matching comment in schemaToTs; same generic
  // strip-and-wrap handling here, via Zod's own .nullable().
  if (schema.nullable) {
    const { nullable, ...rest } = schema;
    return `${schemaToZod(rest, indent)}.nullable()`;
  }

  const pad = " ".repeat(indent);
  const propPad = " ".repeat(indent + 4);

  // $ref to sibling schema — reference the generated const name directly
  if (schema.$ref) {
    const parts = schema.$ref.split("/");
    return parts[parts.length - 1];
  }

  // const literal → z.literal(...)
  if (schema.const !== undefined) {
    return `z.literal(${JSON.stringify(schema.const)})`;
  }

  // enum → z.enum([...]) or z.literal(...) for single-value
  if (Array.isArray(schema.enum)) {
    if (schema.enum.length === 1) {
      return `z.literal(${JSON.stringify(schema.enum[0])})`;
    }
    return `z.enum([${schema.enum.map((v) => JSON.stringify(v)).join(", ")}])`;
  }

  const type = schema.type;

  // Primitives
  if (type === "boolean") return "z.boolean()";

  if (type === "integer") {
    let expr = "z.number().int()";
    if (schema.minimum !== undefined) expr += `.min(${schema.minimum})`;
    if (schema.maximum !== undefined) expr += `.max(${schema.maximum})`;
    return expr;
  }

  if (type === "number") {
    let expr = "z.number()";
    if (schema.minimum !== undefined) expr += `.min(${schema.minimum})`;
    if (schema.maximum !== undefined) expr += `.max(${schema.maximum})`;
    return expr;
  }

  if (type === "string") {
    let expr = "z.string()";
    if (schema.minLength !== undefined) expr += `.min(${schema.minLength})`;
    if (schema.maxLength !== undefined) expr += `.max(${schema.maxLength})`;
    if (schema.pattern !== undefined) expr += `.regex(/${schema.pattern}/)`;
    return expr;
  }

  // Array
  if (type === "array") {
    const itemsExpr = schema.items ? schemaToZod(schema.items, indent) : "z.unknown()";
    let expr = `z.array(${itemsExpr})`;
    if (schema.minItems !== undefined) expr += `.min(${schema.minItems})`;
    if (schema.maxItems !== undefined) expr += `.max(${schema.maxItems})`;
    // uniqueItems: true — JSON Schema rejects a repeated item; Zod has no
    // built-in, so refine. Only primitive items compare correctly by Set
    // identity, so a non-primitive item schema is refused here rather than
    // silently emitting a check that never fires.
    if (schema.uniqueItems === true) {
      const itemType = schema.items?.type;
      if (!["string", "integer", "number", "boolean"].includes(itemType)) {
        throw new Error(`uniqueItems is only supported for primitive items (got items.type=${itemType})`);
      }
      expr += `.refine((items) => new Set(items).size === items.length, { message: "items must be unique" })`;
    }
    return expr;
  }

  // Object
  if (type === "object" || schema.properties) {
    const required = new Set(schema.required ?? []);
    const props = schema.properties ?? {};
    const hasAdditional =
      schema.additionalProperties === true ||
      (typeof schema.additionalProperties === "object" &&
        schema.additionalProperties !== false);

    if (Object.keys(props).length === 0) {
      // Empty object with no defined properties — treat as record
      if (schema.additionalProperties !== false) {
        return "z.record(z.unknown())";
      }
      return `z.object({})${hasAdditional ? ".passthrough()" : ".strict()"}`;
    }

    const propLines = [];
    for (const [key, propSchema] of Object.entries(props)) {
      let propExpr = schemaToZod(propSchema, indent + 2);
      if (!required.has(key)) {
        propExpr += ".optional()";
      }
      propLines.push(`${propPad}${key}: ${propExpr},`);
    }

    const closing = hasAdditional ? ".passthrough()" : ".strict()";
    // NOTE: a top-level `anyOf` sitting alongside `properties`/`type: object`
    // (e.g. MessageFrame's "content non-empty OR media non-empty") is
    // deliberately NOT folded in here — see emitSchemaConst below, which
    // splits such a schema into a plain `<Name>Base` object (used inside
    // z.discriminatedUnion, which requires plain ZodObject members) plus the
    // publicly-exported, .refine()-validated `<Name>`.
    return `z\n${pad}  .object({\n${propLines.join("\n")}\n${pad}  })\n${pad}  ${closing}`;
  }

  // Untyped — accept any value
  return "z.unknown()";
}

/**
 * Translate one JSON Schema `anyOf` branch (a partial object schema with
 * `required` and/or `properties` carrying minLength/minItems/maxLength/
 * maxItems, an `enum`, or a boolean `false` subschema meaning "absent") into
 * a JS boolean expression string testing a runtime value
 * `v`. This is intentionally narrow — it covers exactly the constraint
 * keywords schemaToZod itself understands for primitives, not general JSON
 * Schema — but is not tied to any specific schema's field names, so it
 * composes correctly for any object+anyOf schema this generator is handed.
 */
function anyOfBranchPredicate(branch) {
  const required = new Set(branch.required ?? []);
  const props = branch.properties ?? {};
  const conditions = [];

  for (const [key, propSchema] of Object.entries(props)) {
    const accessor = `v[${JSON.stringify(key)}]`;
    // Boolean `false` subschema: the property must be absent (JSON Schema
    // "no value is valid"). Used for a both-or-neither field pair (#1537).
    if (propSchema === false) {
      conditions.push(`(${accessor} === undefined)`);
      continue;
    }
    // enum: when present, the value must be one of the listed values (a
    // value-dependent rule, e.g. a state allowed only with other fields).
    if (Array.isArray(propSchema.enum)) {
      conditions.push(`(${accessor} === undefined || ${JSON.stringify(propSchema.enum)}.includes(${accessor}))`);
    }
    if (propSchema.minLength !== undefined) {
      conditions.push(`(typeof ${accessor} === "string" && ${accessor}.length >= ${propSchema.minLength})`);
    }
    if (propSchema.minItems !== undefined) {
      conditions.push(`(Array.isArray(${accessor}) && ${accessor}.length >= ${propSchema.minItems})`);
    }
    if (propSchema.maxLength !== undefined) {
      conditions.push(`(typeof ${accessor} !== "string" || ${accessor}.length <= ${propSchema.maxLength})`);
    }
    if (propSchema.maxItems !== undefined) {
      conditions.push(`(!Array.isArray(${accessor}) || ${accessor}.length <= ${propSchema.maxItems})`);
    }
  }
  // A required key with no other constraint listed above still needs an
  // existence check; a required key that DOES have a min constraint above
  // already implies existence (an undefined value fails typeof/Array.isArray).
  for (const key of required) {
    if (!(key in props)) {
      conditions.push(`v[${JSON.stringify(key)}] !== undefined`);
    }
  }

  return conditions.length > 0 ? conditions.join(" && ") : "true";
}

// ── Generate TypeScript output ───────────────────────────────────────────────

const lines = [
  "/**",
  " * This file was auto-generated from contracts/asyncapi.yaml.",
  " * Do not make direct changes to the file.",
  " * Re-run: node scripts/_gen-asyncapi-types.mjs",
  " */",
  "",
  "// ── WebSocket frame type discriminator ──────────────────────────────────────",
  "",
];

// Emit WsFrameType enum first
const wsFrameType = schemas["WsFrameType"];
if (wsFrameType?.enum) {
  lines.push("export type WsFrameType =");
  wsFrameType.enum.forEach((v, i) => {
    const sep = i === wsFrameType.enum.length - 1 ? ";" : " |";
    lines.push(`  | "${v}"`);
  });
  lines[lines.length - 1] = lines[lines.length - 1].replace(/^\s*\| /, "  | ") + ";";
  lines.push("");
}

lines.push("// ── Frame payload types ─────────────────────────────────────────────────────");
lines.push("");

// Emit all other schemas in definition order
const skipNames = new Set(["WsFrameType"]);
for (const [name, schema] of Object.entries(schemas)) {
  if (skipNames.has(name)) continue;

  const tsBody = schemaToTs(schema, 0, name);
  lines.push(`export interface ${name} ${tsBody}`);
  lines.push("");
}

// ── Union type of all frame types ────────────────────────────────────────────
// Collect names that are "frame" types (have a `type` discriminator property)
const frameNames = Object.keys(schemas).filter(
  (name) =>
    name !== "WsFrameType" &&
    schemas[name].properties?.type?.const !== undefined
);

lines.push(
  "// ── Union of all WS frames (discriminated by the `type` field) ──────────────"
);
lines.push("");
lines.push("export type WsFrame =");
frameNames.forEach((name, i) => {
  const sep = i === frameNames.length - 1 ? ";" : "";
  lines.push(`  | ${name}${sep}`);
});
lines.push("");

// ── Client→server frame union — DERIVED from contracts/asyncapi.yaml's own
// operations (action: send/receive), not hand-maintained ───────────────────
// This used to be a hand-written array sitting next to the authoritative
// source, and it silently drifted: at the point this derivation replaced it,
// THREE real client→server frames were missing from the array and therefore
// misclassified as ServerFrame-only — SessionModeUpdateFrame (ADR-092, the
// bug that forced this fix — L6 correctly refused to cast around
// connection.send() taking a ClientFrame it wasn't in) and two independent,
// pre-existing misses, BrowserTabActionFrame and BrowserViewportFrame (both
// `action: send` on the `browser` channel — ADR-041/live-view tab switching
// and viewport reporting were exposed to the exact same bug shape, unnoticed
// until this derivation was written). A hand-maintained list next to an
// authoritative source is exactly how bugs like this happen and recur; this
// derivation is the fix for the class, not just the one instance.
//
// SPA_CLIENT_CHANNELS is an ALLOWLIST, not a denylist, deliberately: the SPA
// (ws.ts / browserLiveWs.ts) connects to exactly the `chat` and `browser`
// channels today. `browserCaptureIngest` is a loopback-only channel between
// the gateway and the capture extension's encoder page that the SPA never
// touches — its `action: send` operations (sendBrowserCaptureHello/Offer/
// Control) must NOT make those frames constructable via ws.ts's
// ClientFrame/CLIENT_FRAME_TYPES. An allowlist fails CLOSED for a future
// loopback-only channel (its send-frames stay out of ClientFrame until
// someone deliberately adds the channel here); a denylist would fail OPEN —
// silently leaking a new loopback channel's frames into ClientFrame, the
// same class of bug this replaces the array to prevent. A schema-registered
// frame with no `action: send` operation on either channel simply never
// enters `sendFrameNames` and falls through to `serverFrames` below, exactly
// as the BrowserCapture*Frame schemas do today.
const SPA_CLIENT_CHANNELS = new Set(["chat", "browser"]);

function channelNameFromRef(ref) {
  const m = /^#\/channels\/([^/]+)$/.exec(ref ?? "");
  if (!m) {
    throw new Error(
      `operation channel ref "${ref}" is not in the expected "#/channels/<name>" form`
    );
  }
  return m[1];
}

function frameNameFromMessageRef(ref) {
  const parts = (ref ?? "").split("/");
  const name = parts[parts.length - 1];
  if (!name) {
    throw new Error(`operation message ref "${ref}" has no trailing frame name`);
  }
  return name;
}

const sendFrameNames = new Set();
for (const [opName, op] of Object.entries(doc.operations ?? {})) {
  if (op.action !== "send") continue;
  const channelName = channelNameFromRef(op.channel?.$ref);
  if (!SPA_CLIENT_CHANNELS.has(channelName)) continue;
  for (const msg of op.messages ?? []) {
    const frameName = frameNameFromMessageRef(msg.$ref);
    if (!(frameName in schemas)) {
      throw new Error(
        `operation "${opName}" (action: send, channel: ${channelName}) references message ` +
          `"${frameName}" which has no matching entry under components.schemas`
      );
    }
    sendFrameNames.add(frameName);
  }
}

// Preserve components.schemas declaration order (frameNames' own order),
// filtered to the send-derived set, so the emitted union is deterministic
// and stable across regenerations of the same spec.
const clientFrames = frameNames.filter((name) => sendFrameNames.has(name));

lines.push("// ── Client → server frames ──────────────────────────────────────────────────");
lines.push("");
lines.push("export type ClientFrame =");
clientFrames.forEach((name, i) => {
  const sep = i === clientFrames.length - 1 ? ";" : "";
  lines.push(`  | ${name}${sep}`);
});
lines.push("");

// ── ClientFrameTypes constant — derived from clientFrames, not hand-written ───
// This constant is the single source of truth for the set of type-discriminator
// strings that identify client→server frames. ws.ts must import this constant
// and construct CLIENT_FRAME_TYPES from it rather than maintaining a hand-written
// literal set. Emitted as `as const` so TypeScript narrows to a tuple of literals.
const clientFrameTypeValues = clientFrames.map((name) => {
  const schema = schemas[name];
  const typeConst = schema?.properties?.type?.const;
  if (typeConst === undefined) {
    throw new Error(`clientFrames entry "${name}" has no properties.type.const in asyncapi.yaml`);
  }
  return typeConst;
});

lines.push("// ── ClientFrameTypes constant — generated from spec, not hand-written ─────────");
lines.push("// Import this in ws.ts to build CLIENT_FRAME_TYPES set. Never edit directly.");
lines.push("");
lines.push(`export const ClientFrameTypes = [${clientFrameTypeValues.map((v) => JSON.stringify(v)).join(", ")}] as const`);
lines.push("");

// ── Server→client frame union ─────────────────────────────────────────────────
const serverFrames = frameNames.filter((n) => !clientFrames.includes(n));
lines.push("// ── Server → client frames ──────────────────────────────────────────────────");
lines.push("");
lines.push("export type ServerFrame =");
serverFrames.forEach((name, i) => {
  const sep = i === serverFrames.length - 1 ? ";" : "";
  lines.push(`  | ${name}${sep}`);
});
lines.push("");

const output = lines.join("\n");
writeFileSync(outPath, output, "utf8");
console.log(`Generated ${outPath} (${output.split("\n").length} lines)`);

// ── Generate Zod schemas output ───────────────────────────────────────────────
//
// Emits src/lib/api/generated/_asyncapi-zod-schemas.generated.ts
// The generated file is concatenated into schemas.ts by _gen-ts.sh.

// NOTE: This fragment file is concatenated into schemas.ts by _gen-ts.sh.
// It intentionally references `z` without importing it — the import lives in
// the OpenAPI-generated prefix of schemas.ts. `// @ts-nocheck` suppresses
// the standalone TypeScript "cannot find name 'z'" errors for this file.
const zodLines = [
  "// @ts-nocheck",
  "// Fragment — concatenated into schemas.ts by _gen-ts.sh. Do not import directly.",
  "",
  "// ── AsyncAPI WebSocket frame schemas ─────────────────────────────────────────",
  "// Auto-generated from contracts/asyncapi.yaml components.schemas.",
  "// Do not edit directly — re-run: node scripts/_gen-asyncapi-types.mjs",
  "// These extend the REST schemas above with all WS frame types.",
  "",
];

// Emit WsFrameType enum schema first
const wsFrameTypeSchema = schemas["WsFrameType"];
if (wsFrameTypeSchema?.enum) {
  const enumVals = wsFrameTypeSchema.enum.map((v) => JSON.stringify(v)).join(", ");
  zodLines.push(`export const WsFrameType = z.enum([${enumVals}]);`);
  zodLines.push("");
}

// discriminatedUnionBaseNames maps a schema name to the plain-ZodObject
// const name that must stand in for it inside z.discriminatedUnion (which
// requires every member to be a ZodObject, not a ZodEffects) — populated
// below for any schema that has a top-level `anyOf` alongside its object
// properties (e.g. MessageFrame). Every other frame name maps to itself.
const discriminatedUnionBaseNames = new Map();

// Schemas that need passthrough (contain additionalProperties or are free-form)
// Emitted in definition order; forward refs resolved by hoisting the const.
for (const [name, schema] of Object.entries(schemas)) {
  if (name === "WsFrameType") continue;
  const baseExpr = schemaToZod(schema, 0);
  const hasObjectAnyOf =
    Array.isArray(schema.anyOf) &&
    schema.anyOf.length > 0 &&
    (schema.type === "object" || schema.properties);

  if (!hasObjectAnyOf) {
    zodLines.push(`export const ${name} = ${baseExpr};`);
    zodLines.push("");
    continue;
  }

  // Split into a plain `<Name>Base` object (the z.discriminatedUnion member)
  // plus the publicly-exported `<Name>` — the SAME name every existing
  // consumer already imports — now additionally enforcing the anyOf
  // cross-field invariant via .refine(). This is a transparent upgrade: no
  // consumer needs to change which name it imports.
  const baseName = `${name}Base`;
  discriminatedUnionBaseNames.set(name, baseName);
  const branchExprs = schema.anyOf.map((branch) => anyOfBranchPredicate(branch));
  const predicate = branchExprs.map((b) => `(${b})`).join(" || ");
  zodLines.push(`export const ${baseName} = ${baseExpr};`);
  zodLines.push("");
  zodLines.push(`export const ${name} = ${baseName}.refine((v) => ${predicate}, {`);
  zodLines.push(`  message: "does not satisfy the schema's anyOf constraint",`);
  zodLines.push(`});`);
  zodLines.push("");
}

// ── WS frame discriminated union ─────────────────────────────────────────────

zodLines.push("// ── WS frame discriminated union ─────────────────────────────────────────────");
zodLines.push("");
zodLines.push("export const WsFrame = z.discriminatedUnion(\"type\", [");
frameNames.forEach((name) => {
  const memberName = discriminatedUnionBaseNames.get(name) ?? name;
  zodLines.push(`  ${memberName},`);
});
// z.discriminatedUnion needs plain ZodObject members, so a member's anyOf
// cross-field refinement (its exported `<Name>`) is not applied by the union
// itself. Re-apply it per discriminator value, so the runtime frame parser
// enforces exactly what the member's own exported schema enforces (#1537:
// a provider frame's both-or-neither identity pair and `ended` rule).
const refinedFrames = frameNames
  .filter((name) => discriminatedUnionBaseNames.has(name))
  .map((name) => [schemas[name].properties.type.const, name]);
if (refinedFrames.length === 0) {
  zodLines.push("]);");
} else {
  zodLines.push("]).superRefine((v, ctx) => {");
  zodLines.push("  const refined = ({");
  refinedFrames.forEach(([type, name]) => {
    zodLines.push(`    ${JSON.stringify(type)}: ${name},`);
  });
  zodLines.push("  } as Record<string, z.ZodTypeAny>)[v.type];");
  zodLines.push("  if (!refined) return;");
  zodLines.push("  const result = refined.safeParse(v);");
  zodLines.push("  if (!result.success) for (const issue of result.error.issues) ctx.addIssue(issue);");
  zodLines.push("});");
}
zodLines.push("");
zodLines.push("export type WsFrameType = z.infer<typeof WsFrameType>;");
zodLines.push("export type WsFrame = z.infer<typeof WsFrame>;");

const zodOutput = zodLines.join("\n");
writeFileSync(zodOutPath, zodOutput, "utf8");
console.log(`Generated ${zodOutPath} (${zodOutput.split("\n").length} lines)`);

// ── Generate the self-contained ws-schemas.ts ─────────────────────────────────
//
// Same schema body as the fragment above (everything after its banner — the
// banner is the 8 lines seeded into `zodLines` before the loop), but with its
// own `import { z } from "zod"` so it can be imported directly without pulling
// in schemas.ts's REST Zodios `makeApi([...])` call. See the file-header note
// above (item 3) for why this module exists.
const WS_ZOD_BANNER_LINE_COUNT = 8;
const zodBodyLines = zodLines.slice(WS_ZOD_BANNER_LINE_COUNT);
const wsSchemasOutput = [
  "/**",
  " * This file was auto-generated from contracts/asyncapi.yaml.",
  " * Do not make direct changes to the file.",
  " * Re-run: node scripts/_gen-asyncapi-types.mjs",
  " *",
  " * Self-contained AsyncAPI (WebSocket frame) Zod runtime schemas — safe to",
  " * import directly. Unlike src/lib/api/generated/schemas.ts (REST + WS,",
  " * concatenated), importing from here does NOT pull in the REST Zodios",
  " * `makeApi([...])` call, which references every REST schema and defeats",
  " * tree-shaking. WS-frame runtime validation (src/lib/ws.ts,",
  " * src/workers/ws-parser.worker.ts, src/lib/browserLiveWs.ts, and any other",
  " * SPA code that validates a live WS frame at runtime) MUST import from",
  " * here, not from schemas.ts.",
  " */",
  "",
  'import { z } from "zod";',
  "",
  ...zodBodyLines,
].join("\n");
writeFileSync(wsSchemasOutPath, wsSchemasOutput, "utf8");
console.log(`Generated ${wsSchemasOutPath} (${wsSchemasOutput.split("\n").length} lines)`);

// ── Generate the LLMError user-facing copy catalogue ─────────────────────────
//
// Emits src/lib/api/generated/llm-error-messages.ts from the x-user-messages /
// x-user-message-attributions extensions on components.schemas.LLMError.
//
// Every check below THROWS. A code with no message, a catalogue entry for a
// code that is not in the enum, an empty message, an attribution outside the
// declared vocabulary, or a provider_message template using a slot outside the
// closed vocabulary aborts codegen instead of shipping a catalogue with a hole
// in it. The Go emitter (scripts/gen-asyncapi-go/usermessages.go) applies the
// identical validation to the identical block, so the two halves of the
// catalogue are exhaustive and consistent by construction rather than by review.

/**
 * The ONE closed slot vocabulary for every catalogue sentence — message,
 * provider_message, provider_message_quoted, variants and the neutral twins
 * (notifications spec §13.2 bullet 2): the omnipus-voice skill's "Naming
 * things" list, plus {host} and {fix} (VS-3), plus {cli} (#1857). Mirrored in
 * scripts/gen-asyncapi-go/usermessages.go (slotVocabulary) — keep the two
 * sets identical. Codegen aborts on any other slot.
 */
const SLOT_VOCABULARY = new Set([
  "{provider}", "{model}", "{provider_says}", "{reason}", "{status}", "{n}",
  "{seconds}", "{minutes}", "{tool}", "{agent}", "{path}", "{model_requested}",
  "{model_used}", "{limit_name}", "{value}", "{task}", "{attempt}", "{max}",
  "{countdown}", "{answered_model}", "{unavailable_model}", "{host}", "{fix}",
  "{cli}",
])
const PROVIDER_MESSAGE_SLOTS = SLOT_VOCABULARY
const MESSAGE_SLOTS = SLOT_VOCABULARY

/**
 * The closed list of values the `{fix}` slot may take (notifications spec
 * §13.2). An x-user-message-fixes value outside it aborts codegen. Mirrored in
 * scripts/gen-asyncapi-go/usermessages.go (closedFixSentences).
 */
const CLOSED_FIX_SENTENCES = new Set([
  "check your network or the provider's address in Settings → Providers.",
  "check your proxy or certificate settings.",
  "check your network or proxy.",
  "retry in a moment; if it repeats, switch model.",
  "retry; if it happens again, switch model.",
])

/** Throw unless `text` has balanced braces and only MESSAGE_SLOTS slots. */
function validateMessageSlots(where, text) {
  const opens = (text.match(/\{/g) ?? []).length
  const closes = (text.match(/\}/g) ?? []).length
  if (opens !== closes) {
    throw new Error(`${where} has unbalanced braces (${opens} open, ${closes} close)`)
  }
  for (const slot of text.match(/\{[^}]*\}/g) ?? []) {
    if (!MESSAGE_SLOTS.has(slot)) {
      throw new Error(
        `${where} uses slot "${slot}" — not in the closed slot vocabulary (${[...MESSAGE_SLOTS].sort().join(" ")})`,
      )
    }
  }
}

/**
 * First-person tokens of a chat-voice sentence (#1857 design note D-B B1):
 * "I" as a word (covering the I' and I’ contractions) and "me" / "my" in any
 * case. Mirrored in scripts/gen-asyncapi-go/usermessages.go
 * (firstPersonPattern) — keep the two identical.
 */
const FIRST_PERSON = /\bI\b|\b[Mm][EeYy]\b/

/** Throw unless `text` is a valid neutral twin: non-empty, no first person, MESSAGE_SLOTS only. */
function validateNeutralSentence(where, text) {
  if (typeof text !== "string" || text.trim() === "") {
    throw new Error(`${where} must be a non-empty string when present`)
  }
  if (FIRST_PERSON.test(text)) {
    throw new Error(`${where} is itself first person: a neutral twin must not use I, me or my`)
  }
  validateMessageSlots(where, text)
}

/**
 * Validate an entry's optional neutral twins (#1857 D-B B1). The TS generator
 * validates only and emits nothing: no SPA surface renders the neutral form.
 * Fatal: a first-person chat message or variant without its twin,
 * neutral_variants keys that differ from the variants keys, or a twin that is
 * empty, first person, or uses a slot outside MESSAGE_SLOTS.
 */
function validateNeutralForms(where, entry, variants) {
  const hasNeutral = entry.neutral !== undefined && entry.neutral !== null
  if (hasNeutral) validateNeutralSentence(`${where}.neutral`, entry.neutral)
  if (!hasNeutral && FIRST_PERSON.test(entry.message)) {
    throw new Error(`${where}: message is first person but has no "neutral" twin`)
  }
  const neutralVariants = {}
  if (entry.neutral_variants !== undefined && entry.neutral_variants !== null) {
    const raw = entry.neutral_variants
    if (typeof raw !== "object" || Array.isArray(raw)) {
      throw new Error(`${where}.neutral_variants: must be a mapping of variant key → sentence`)
    }
    const got = Object.keys(raw).sort()
    const want = Object.keys(variants).sort()
    if (got.length === 0 || got.length !== want.length || got.some((k, i) => k !== want[i])) {
      throw new Error(`${where}.neutral_variants: keys [${got.join(", ")}] must equal the variants keys [${want.join(", ")}]`)
    }
    for (const key of got) {
      validateNeutralSentence(`${where}.neutral_variants: variant ${key}`, raw[key])
      neutralVariants[key] = raw[key]
    }
  }
  for (const [key, sentence] of Object.entries(variants)) {
    if (!(key in neutralVariants) && FIRST_PERSON.test(sentence)) {
      throw new Error(`${where}.variants: variant ${key} is first person but has no neutral_variants twin`)
    }
  }
}

/**
 * Read and validate the LLMError copy catalogue out of the parsed contract.
 * Returns { attributions, entries } with entries in contract (enum) order.
 */
function extractUserMessageCatalogue(allSchemas, schemaName) {
  const schema = allSchemas[schemaName];
  if (!schema) throw new Error(`missing components.schemas.${schemaName}`);

  const codes = schema.properties?.code?.enum;
  if (!Array.isArray(codes) || codes.length === 0) {
    throw new Error(`${schemaName}.properties.code.enum: must be a non-empty list`);
  }

  const attributions = schema["x-user-message-attributions"];
  if (!Array.isArray(attributions) || attributions.length === 0) {
    throw new Error(`${schemaName}.x-user-message-attributions: must declare at least one attribution`);
  }
  const allowed = new Set();
  for (const a of attributions) {
    if (typeof a !== "string") {
      throw new Error(`${schemaName}.x-user-message-attributions: expected strings, got ${typeof a}`);
    }
    if (allowed.has(a)) {
      throw new Error(`${schemaName}.x-user-message-attributions: duplicate attribution "${a}"`);
    }
    allowed.add(a);
  }

  const rawMessages = schema["x-user-messages"];
  if (!rawMessages || typeof rawMessages !== "object" || Array.isArray(rawMessages)) {
    throw new Error(
      `${schemaName}: missing or malformed x-user-messages (want a mapping of code → {message, attribution})`,
    );
  }

  const entries = [];
  const seen = new Set();
  for (const code of codes) {
    const entry = rawMessages[code];
    if (!entry || typeof entry !== "object") {
      throw new Error(
        `${schemaName}.x-user-messages: no entry for code "${code}" — every value of the code enum needs a message and an attribution`,
      );
    }
    if (typeof entry.message !== "string" || entry.message.trim() === "") {
      throw new Error(`${schemaName}.x-user-messages.${code}: message must be a non-empty string`);
    }
    if (!allowed.has(entry.attribution)) {
      throw new Error(
        `${schemaName}.x-user-messages.${code}: attribution "${entry.attribution}" is not in x-user-message-attributions (${attributions.join(", ")})`,
      );
    }
    let providerMessage = "";
    if (entry.provider_message !== undefined && entry.provider_message !== null) {
      if (typeof entry.provider_message !== "string" || entry.provider_message.trim() === "") {
        throw new Error(`${schemaName}.x-user-messages.${code}: provider_message must be a non-empty string when present`);
      }
      providerMessage = entry.provider_message;
      const opens = (providerMessage.match(/\{/g) ?? []).length;
      const closes = (providerMessage.match(/\}/g) ?? []).length;
      if (opens !== closes) {
        throw new Error(
          `${schemaName}.x-user-messages.${code}: provider_message has unbalanced braces (${opens} open, ${closes} close)`,
        );
      }
      for (const slot of providerMessage.match(/\{[^}]*\}/g) ?? []) {
        if (!PROVIDER_MESSAGE_SLOTS.has(slot)) {
          throw new Error(
            `${schemaName}.x-user-messages.${code}: provider_message uses slot "${slot}" — not in the closed slot vocabulary (${[...PROVIDER_MESSAGE_SLOTS].join(" ")})`,
          );
        }
      }
    }
    validateMessageSlots(`${schemaName}.x-user-messages.${code}: message`, entry.message);
    let providerMessageQuoted = "";
    if (entry.provider_message_quoted !== undefined && entry.provider_message_quoted !== null) {
      const q = entry.provider_message_quoted;
      if (typeof q !== "string" || q.trim() === "") {
        throw new Error(`${schemaName}.x-user-messages.${code}: provider_message_quoted must be a non-empty string when present`);
      }
      validateMessageSlots(`${schemaName}.x-user-messages.${code}: provider_message_quoted`, q);
      if (!q.includes("{provider_says}")) {
        throw new Error(`${schemaName}.x-user-messages.${code}: provider_message_quoted must carry the {provider_says} slot`);
      }
      providerMessageQuoted = q;
    }
    const variants = {};
    if (entry.variants !== undefined && entry.variants !== null) {
      if (typeof entry.variants !== "object" || Array.isArray(entry.variants) || Object.keys(entry.variants).length === 0) {
        throw new Error(`${schemaName}.x-user-messages.${code}.variants: must be a non-empty mapping of variant key → sentence`);
      }
      for (const key of Object.keys(entry.variants).sort()) {
        const sentence = entry.variants[key];
        if (key.trim() === "" || typeof sentence !== "string" || sentence.trim() === "") {
          throw new Error(`${schemaName}.x-user-messages.${code}.variants: variant "${key}" must be a non-empty string`);
        }
        validateMessageSlots(`${schemaName}.x-user-messages.${code}.variants: variant ${key}`, sentence);
        variants[key] = sentence;
      }
    }
    validateNeutralForms(`${schemaName}.x-user-messages.${code}`, entry, variants);
    entries.push({ code, message: entry.message, attribution: entry.attribution, providerMessage, providerMessageQuoted, variants });
    seen.add(code);
  }

  const orphans = Object.keys(rawMessages).filter((c) => !seen.has(c)).sort();
  if (orphans.length > 0) {
    throw new Error(`${schemaName}.x-user-messages: entries for codes not in the enum: ${orphans.join(", ")}`);
  }

  const fixes = {};
  const rawFixes = schema["x-user-message-fixes"];
  if (rawFixes !== undefined && rawFixes !== null) {
    if (typeof rawFixes !== "object" || Array.isArray(rawFixes) || Object.keys(rawFixes).length === 0) {
      throw new Error(`${schemaName}.x-user-message-fixes: must be a non-empty mapping of fix key → Fix sentence`);
    }
    for (const key of Object.keys(rawFixes).sort()) {
      if (key.trim() === "") throw new Error(`${schemaName}.x-user-message-fixes: fix keys must be non-empty`);
      if (!CLOSED_FIX_SENTENCES.has(rawFixes[key])) {
        throw new Error(
          `${schemaName}.x-user-message-fixes: fix "${key}" value ${JSON.stringify(rawFixes[key])} is not in the closed {fix} list (notifications spec §13.2)`,
        );
      }
      fixes[key] = rawFixes[key];
    }
  }

  return { attributions, entries, fixes };
}

const catalogue = extractUserMessageCatalogue(schemas, "LLMError");

const messageLines = [
  "/**",
  " * This file was auto-generated from contracts/asyncapi.yaml",
  " * (components.schemas.LLMError → x-user-messages).",
  " * Do not make direct changes to the file.",
  " * Re-run: node scripts/_gen-asyncapi-types.mjs",
  " *",
  " * The user-facing copy and the fault attribution for every LLMError code are",
  " * contract data, not code. Edit the x-user-messages block in",
  " * contracts/components/schemas/LLMError.yaml (and its three sibling copies)",
  " * and re-run `make gen-contracts`. The Go half of this catalogue,",
  " * pkg/api/generated/llm_error_messages.gen.go, is emitted from the same block.",
  " */",
  "",
  'import type { LLMError } from "./asyncapi-types"',
  "",
  "/** Every wire-stable LLMError code, as a union. */",
  "export type LLMErrorCode = LLMError[\"code\"]",
  "",
  "/**",
  " * Who owns the fault behind a code, so the UI (and a copy test) can tell an",
  " * upstream failure from one Omnipus caused.",
  " */",
  "export type LLMErrorAttribution =",
  ...catalogue.attributions.map((a) => `  | ${JSON.stringify(a)}`),
  "",
  "/** The closed attribution vocabulary, in contract order. */",
  `export const llmErrorAttributionValues = [${catalogue.attributions.map((a) => JSON.stringify(a)).join(", ")}] as const`,
  "",
  "/** Every LLMError code, in contract (enum) order. */",
  `export const llmErrorCodes = [${catalogue.entries.map((e) => JSON.stringify(e.code)).join(", ")}] as const`,
  "",
  "/**",
  " * The sentence a user sees for each code. Exhaustive by construction: codegen",
  " * aborts if any code lacks an entry, and the `Record<LLMErrorCode, string>`",
  " * annotation makes a stale catalogue a `tsc -b --noEmit` failure.",
  " */",
  "export const llmErrorUserMessages: Record<LLMErrorCode, string> = {",
  ...catalogue.entries.map((e) => `  ${e.code}: ${JSON.stringify(e.message)},`),
  "}",
  "",
  "/** The fault attribution for each code. Exhaustive by construction. */",
  "export const llmErrorUserAttributions: Record<LLMErrorCode, LLMErrorAttribution> = {",
  ...catalogue.entries.map((e) => `  ${e.code}: ${JSON.stringify(e.attribution)},`),
  "}",
  "",
  "/**",
  " * The templated variant of the sentence for codes that carry one (the optional",
  " * `provider_message` sibling in x-user-messages, provider-messages spec §6).",
  " * A code absent from this map has no template — the catalogue message is the",
  " * only copy. Slots come from the closed vocabulary enforced by codegen. The",
  " * Go half is LLMErrorProviderMessages in llm_error_messages.gen.go.",
  " */",
  "export const llmErrorProviderMessages: Partial<Record<LLMErrorCode, string>> = {",
  ...catalogue.entries.filter((e) => e.providerMessage !== "").map((e) => `  ${e.code}: ${JSON.stringify(e.providerMessage)},`),
  "}",
  "",
  "/**",
  " * The quoted form for codes that carry one: the sentence used when the",
  " * provider's own message (provider_says) was received (notifications spec",
  " * §13.2). Always carries {provider_says}. The Go half is",
  " * LLMErrorProviderMessagesQuoted in llm_error_messages.gen.go.",
  " */",
  "export const llmErrorProviderMessagesQuoted: Partial<Record<LLMErrorCode, string>> = {",
  ...catalogue.entries.filter((e) => e.providerMessageQuoted !== "").map((e) => `  ${e.code}: ${JSON.stringify(e.providerMessageQuoted)},`),
  "}",
  "",
  "/**",
  " * Fix key → the Fix sentence that fills the closed {fix} slot (notifications",
  " * spec §13.2). Codegen rejects any value outside the spec's closed list. The",
  " * Go half is LLMErrorFixes in llm_error_messages.gen.go.",
  " */",
  "export const llmErrorFixes: Record<string, string> = {",
  ...Object.keys(catalogue.fixes).sort().map((k) => `  ${k}: ${JSON.stringify(catalogue.fixes[k])},`),
  "}",
  "",
  "/**",
  " * Catalogue variants (#1857, notifications spec §13.8): variant key → sentence",
  " * for the codes whose instance classes need different sentences. A code absent",
  " * from this map has only its catalogue message. Sentences may carry slots",
  " * from the one closed vocabulary (§13.2). The Go half is",
  " * LLMErrorMessageVariants in llm_error_messages.gen.go.",
  " */",
  "export const llmErrorMessageVariants: Partial<Record<LLMErrorCode, Record<string, string>>> = {",
  ...catalogue.entries
    .filter((e) => Object.keys(e.variants).length > 0)
    .flatMap((e) => [
      `  ${e.code}: {`,
      ...Object.keys(e.variants).map((k) => `    ${k}: ${JSON.stringify(e.variants[k])},`),
      "  },",
    ]),
  "}",
  "",
];

const messagesOutput = messageLines.join("\n");
writeFileSync(messagesOutPath, messagesOutput, "utf8");
console.log(`Generated ${messagesOutPath} (${messagesOutput.split("\n").length} lines)`);
