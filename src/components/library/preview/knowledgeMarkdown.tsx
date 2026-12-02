// knowledgeMarkdown.tsx — the KNOWLEDGE-BASE markdown composition.
//
// ADR-067 STAGE 2: FR-011, FR-013a/b/c/d, FR-060 (wikilinks, aliases, heading
// links, path links, embeds), FR-061 (callouts, highlights, frontmatter not
// rendered as body), FR-065 (unresolved links marked and not navigable),
// US-7 AS-1..AS-4, AS-7, AS-8, US-10 AS-1/AS-2.
//
// ── This is a THIRD COMPOSITION, not a second pipeline (FR-013a) ─────────────
// `LibraryMarkdownPreview.tsx`'s header records the standing decision: what is
// forbidden is duplicating the PARSER, the PLUGIN STACK and the ELEMENT
// RENDERERS — those were hand-copied once and drifted three times. What was
// never forbidden is another COMPOSITION over the same shared definitions.
//
// The inheritance chain here is literal, by object reference:
//
//   chat/markdown-shared.tsx  →  commonMarkdownComponents
//        ↓ (spread)
//   LibraryMarkdownPreview.tsx →  kbMarkdownComponents   (stage 1: %% + relative links)
//        ↓ (spread)
//   knowledgeMarkdown.tsx      →  knowledgeMarkdownComponents (stage 2: this file)
//
// Every entry except `a` and `code` is inherited by reference. `p`, `h1`–`h3`,
// `ul`, `ol`, `li`, `strong`, `em`, `blockquote`, `table`, `th`, `td`, `hr`,
// `pre`, `span` and `img` are chat's own objects — not re-declared, so they
// cannot drift.
//
// ── The three permitted divergences (FR-013b), and nothing else ─────────────
//   (1) the `a` slot — `KnowledgeMarkdownLink` below: wikilinks, in-document
//       heading links, collection-relative path links, an allow-listed video
//       destination (ADR-083 B11/EMB-075 — mounts VideoEmbed, never the graph),
//       and a visible unresolved state. Everything it does not recognise is
//       handed to the INHERITED renderer, so external and unsafe hrefs behave
//       exactly as in chat.
//   (2) the `code` slot — `KnowledgeMarkdownCode` below (ADR-083 Step 6,
//       added after this file's original two-divergence count): a
//       ```query fence runs a real search when the open note's workspace and
//       collection id are in context; everything else — inline code,
//       mermaid, every other language, a query fence with no such context —
//       is handed to the INHERITED renderer, so fence classification, mermaid
//       routing and Shiki highlighting still cannot drift from stage 1.
//   (3) appended remark plugins — private-comment stripping (inherited from
//       stage 1, not re-implemented), frontmatter suppression, callouts,
//       highlights, wikilinks/embeds, and rewriting a video-shaped `![]()`
//       image into a link (`remarkKbVideoImages`) so an IMAGE-form video
//       destination reaches divergence (1) instead of opening a second one.
// No rehype plugin is added (KB_REHYPE_PLUGINS is re-exported from stage 1
// unchanged), and no OTHER component slot is replaced — `img` still renders
// through chat's own, untouched renderer in every case, including a
// video-shaped image (arrives at the `a` slot as a link) and a sized picture
// embed standing alone (still `img`'s own DOM element, mounted through the
// `a` slot's block-promotion, never a fourth divergence on `img` itself).
//
// ── Chat is untouched (FR-013d) ──────────────────────────────────────────────
// Nothing in this file is imported by any chat module, and no chat array or map
// is mutated. `%%…%%` therefore still renders LITERALLY in chat, which is the
// point: chat carries untrusted model and tool output, where hiding the text
// between two markers hides content FROM the reader instead of protecting them.
// There is no compiler check for either property — both are asserted by test.
//
// ── Perf, non-negotiable (FR-013c) ───────────────────────────────────────────
// `knowledgeMarkdownComponents` is a MODULE-SCOPE CONSTANT. react-markdown keys
// each entry by object reference and treats it as that node type's component
// type, so a map rebuilt per render remounts every element on every keystroke.
// Per-note data reaches the link slot through React context instead — context
// changes re-render, it does not remount.

import { createContext, useContext, useMemo } from 'react'
import type { ComponentProps, ComponentPropsWithoutRef, ReactNode } from 'react'
import ReactMarkdown from 'react-markdown'
import { useQuery } from '@tanstack/react-query'
// From kbMarkdownBase, NOT from LibraryMarkdownPreview: that file now mounts
// the stage-2 reading view this module is part of, so importing it here would
// be a cycle — and `kbMarkdownComponents` is read at module scope below, which
// is where a cycle crashes instead of merely warning.
import { kbMarkdownComponents, KB_REHYPE_PLUGINS, KB_REMARK_PLUGINS } from './kbMarkdownBase'
import { libraryEntryExt, LIBRARY_PREVIEW_KINDS, type LibraryPreviewKind } from './libraryPreviewKind'
import { fetchKnowledgeBaseViews, fetchLibraryContent, fetchLibraryEntries, libraryQueryKeys } from '@/lib/api'
import { LazyEmbedMount } from './LazyEmbedMount'
import { KbMarkdownImage } from './KbMarkdownImage'
// The ONE definition of the shared loading/error chrome every inline embed
// mount shows (this file's `base`/`markdown`/`image` mounts and the Step 6
// `KbAudio`/`KbVideo`/`KbPdfPage` mounts alike). This file used to carry a
// byte-identical private copy — same test ids, same classes, same Retry
// button — which is two places for one visual contract to drift, with
// nothing but a human diffing both files to catch it.
import { EmbedMountPlaceholder, EmbedMountError } from './embedMountStates'
import { matchBaseView, matchUnloadableBaseView } from './baseViewMatch'
import { sliceTranscludedContent } from './noteTransclusion'
import { BasePreview, type BasePreviewEmbedOptions } from './BasePreview'
// The SAME image renderer the Library pane uses (EMB-027) — reused for a
// sized picture embed, never a second image-rendering implementation.
import { LibraryImagePreview } from './LibraryImagePreview'
// The external-video facade (ADR-083 US-9/B11/EMB-075) and its own destination
// parser — reused here, never re-implemented, so "what counts as a video
// destination" has exactly one definition on either side of the dispatch.
import { VideoEmbed, parseVideoEmbedUrl } from './VideoEmbed'
// codeText/classifyFence already extract plain text and {language, text} from
// react-markdown `code`/link children (markdown-shared.tsx); reused here
// rather than a second implementation of either walk.
import { codeText, classifyFence } from '@/components/chat/markdown-shared'
// The four Step 6 mounts (ADR-083 EMB-105) — built and proven standalone in
// their own files/tests; this module is what dispatches to them. Never a
// second renderer for any of these kinds (EMB-027).
import { KbAudioEmbedMount } from './KbAudioEmbedMount'
import { KbVideoEmbedMount } from './KbVideoEmbedMount'
import { KbPdfPageEmbedMount } from './KbPdfPageEmbedMount'
import { KbQueryFenceEmbed } from './KbQueryFenceEmbed'
import { Button } from '@/components/ui/button'

type RemarkPlugins = ComponentProps<typeof ReactMarkdown>['remarkPlugins']

// ─────────────────────────────────────────────────────────────────────────────
// Shared mdast shapes
// ─────────────────────────────────────────────────────────────────────────────

/** Minimal structural view of the mdast nodes these plugins touch. Declared
 *  locally rather than imported from `@types/mdast`, which is only a transitive
 *  dependency — nothing in package.json guarantees it stays resolvable. Same
 *  reasoning (and same shape) as `LibraryMarkdownPreview.tsx`. */
interface MdNode {
  type: string
  value?: string
  url?: string
  alt?: string | null
  depth?: number
  children?: MdNode[]
  data?: {
    hName?: string
    hProperties?: Record<string, string | string[] | undefined>
  }
  position?: { start: { line: number }; end: { line: number } }
}

interface MdRoot extends MdNode {
  children: MdNode[]
}

/** The vfile a unified transformer receives as its second argument. Only
 *  `value` is used, and only by the frontmatter plugin, which needs the SOURCE
 *  bytes — the parsed tree alone cannot tell frontmatter apart from a genuine
 *  horizontal rule followed by a setext heading. */
interface MdFile {
  value?: unknown
}

/** Depth-first walk over every node, parent-first. */
function walk(node: MdNode, visit: (node: MdNode) => void): void {
  visit(node)
  for (const child of node.children ?? []) walk(child, visit)
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 2a — frontmatter suppression (FR-061, US-7 AS-4)
// ─────────────────────────────────────────────────────────────────────────────

/**
 * remark plugin: drop a leading YAML frontmatter block.
 *
 * Measured, not assumed: with the plugin set this app actually ships (no
 * remark-frontmatter), remark parses
 *
 *     ---
 *     title: My note
 *     ---
 *
 * as a `thematicBreak` followed by a **setext heading** whose text is the YAML
 * body. That is precisely the "renders as a heading or a horizontal rule"
 * failure US-7 AS-4 forbids.
 *
 * Detection reads the SOURCE, not the tree, because a horizontal rule followed
 * by a setext heading is indistinguishable from frontmatter once parsed — and
 * a tree-shape heuristic would eat a legitimate document that opens with a rule.
 *
 * An UNCLOSED opening `---` strips nothing. That is the honest direction to
 * fail: the reader sees the raw text and can tell something is wrong, rather
 * than the renderer silently swallowing the rest of the document. (The backend
 * reports the same condition as `frontmatter_malformed` on the outline.)
 */
export function remarkKbFrontmatter() {
  return (tree: unknown, file?: unknown) => {
    const root = tree as MdRoot
    if (!root?.children?.length) return
    const source = String((file as MdFile | undefined)?.value ?? '')
    if (!/^---[ \t]*\r?\n/.test(source)) return

    const lines = source.split(/\r?\n/)
    let closeLine = -1
    for (let i = 1; i < lines.length; i++) {
      if (/^---[ \t]*$/.test(lines[i])) {
        closeLine = i + 1 // 1-based, matching mdast positions
        break
      }
    }
    if (closeLine === -1) return // malformed: leave it visible

    root.children = root.children.filter((child) => {
      const end = child.position?.end.line
      // A node with no position cannot be proven to be frontmatter — keep it.
      return end === undefined || end > closeLine
    })
  }
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 2b — callouts (FR-061, US-7 AS-3)
// ─────────────────────────────────────────────────────────────────────────────

const CALLOUT_HEAD = /^\[!([A-Za-z0-9_-]+)\]([+-]?)[ \t]*(.*)$/

/**
 * remark plugin: render `> [!note] Title` as a styled callout with no raw
 * `[!note]` marker left in the text.
 *
 * The blockquote is RENAMED to a `div` (`data.hName`) rather than given extra
 * props, because chat's `blockquote` renderer takes `{ children }` only and
 * drops everything else — a `data-callout` attribute hung on the mdast node
 * would never reach the DOM. A `div` has no override in the components map, so
 * react-markdown renders it with the class names below and the callout's body
 * still renders through chat's own paragraph/list/code renderers.
 */
export function remarkKbCallouts() {
  return (tree: unknown) => {
    walk(tree as MdNode, (node) => {
      if (node.type !== 'blockquote') return
      const firstBlock = node.children?.[0]
      if (!firstBlock || firstBlock.type !== 'paragraph') return
      const firstInline = firstBlock.children?.[0]
      if (!firstInline || firstInline.type !== 'text') return

      const value = firstInline.value ?? ''
      const newlineAt = value.indexOf('\n')
      const headLine = newlineAt === -1 ? value : value.slice(0, newlineAt)
      const match = CALLOUT_HEAD.exec(headLine)
      if (!match) return

      const [, rawType, fold, title] = match
      const kind = rawType.toLowerCase()

      // Strip the marker line from the body text.
      firstInline.value = newlineAt === -1 ? '' : value.slice(newlineAt + 1)
      if (firstInline.value === '' && firstBlock.children?.length === 1) {
        node.children = (node.children ?? []).slice(1)
      }

      node.data = {
        hName: 'div',
        hProperties: {
          className: ['kb-callout', `kb-callout-${kind}`],
          'data-kb-callout': kind,
          ...(fold ? { 'data-kb-callout-fold': fold } : {}),
        },
      }
      node.children = [
        {
          type: 'paragraph',
          data: {
            hName: 'div',
            hProperties: { className: ['kb-callout-title'], 'data-kb-callout-title': '' },
          },
          children: [{ type: 'text', value: title.trim() !== '' ? title.trim() : rawType }],
        },
        ...(node.children ?? []),
      ]
    })
  }
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 2c — highlights (FR-061, US-7 AS-3)
// ─────────────────────────────────────────────────────────────────────────────

const HIGHLIGHT_RE = /==([^=\n]+)==/g

/** Splits a text node on a regex, replacing each match with a node the caller
 *  builds. Returns null when nothing matched, so callers can leave the node
 *  untouched (and keep its position, which the frontmatter plugin relies on). */
function splitTextNode(
  node: MdNode,
  pattern: RegExp,
  build: (match: RegExpExecArray) => MdNode | null,
): MdNode[] | null {
  const value = node.value ?? ''
  const re = new RegExp(pattern.source, pattern.flags.includes('g') ? pattern.flags : `${pattern.flags}g`)
  let last = 0
  let match: RegExpExecArray | null
  const out: MdNode[] = []
  let matched = false

  while ((match = re.exec(value)) !== null) {
    const replacement = build(match)
    if (!replacement) continue
    matched = true
    if (match.index > last) out.push({ type: 'text', value: value.slice(last, match.index) })
    out.push(replacement)
    last = match.index + match[0].length
  }
  if (!matched) return null
  if (last < value.length) out.push({ type: 'text', value: value.slice(last) })
  return out
}

/** Applies a text-node splitter across the whole tree, in place. */
function mapTextNodes(root: MdNode, split: (node: MdNode) => MdNode[] | null): void {
  walk(root, (node) => {
    if (!node.children?.length) return
    // `code` and `inlineCode` carry their text in `value`, not in children, so
    // fenced and inline code are never rewritten — a `==` or `[[` inside a code
    // span is literal source and must stay literal.
    const next: MdNode[] = []
    let changed = false
    for (const child of node.children) {
      if (child.type !== 'text') {
        next.push(child)
        continue
      }
      const replacement = split(child)
      if (!replacement) {
        next.push(child)
        continue
      }
      changed = true
      next.push(...replacement)
    }
    if (changed) node.children = next
  })
}

/**
 * remark plugin: `==text==` renders as a highlight with no `==` markers left.
 *
 * The node is an `emphasis` renamed to `mark`, so it goes through
 * mdast-util-to-hast's ordinary inline path and lands on a tag with no override
 * in the components map — i.e. it adds a highlight without taking a slot.
 */
export function remarkKbHighlights() {
  return (tree: unknown) => {
    mapTextNodes(tree as MdNode, (node) =>
      splitTextNode(node, HIGHLIGHT_RE, (match) => ({
        type: 'emphasis',
        data: { hName: 'mark', hProperties: { className: ['kb-highlight'] } },
        children: [{ type: 'text', value: match[1] }],
      })),
    )
  }
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 2d — wikilinks and embeds (FR-060, US-7 AS-1, AS-2)
// ─────────────────────────────────────────────────────────────────────────────

// The wikilink NOTATION parser lives in its own module so the inline embed
// mounts this file dispatches to can use it without importing this file back
// (see wikilinkNotation.ts's header). Re-exported here because every existing
// importer — the outline and backlink rails, the Library search bar, this
// module's own remark plugin — has always found these names at this address.
export {
  WIKILINK_RE,
  parseWikilink,
  stripWikilinkNotation,
  type ParsedWikilink,
} from './wikilinkNotation'
import { WIKILINK_RE, parseWikilink } from './wikilinkNotation'

const IMAGE_EXTENSIONS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'bmp', 'avif', 'ico'])

// ── Inline kind classification (ADR-083 EMB-034) ─────────────────────────────
//
// A DELIBERATE, EXTENSION-ONLY sibling of `libraryPreviewKind.ts`'s
// `classifyLibraryEntry` — not a call to it. That function's parameter type
// requires `mime` and `is_text_editable`; a link-graph edge carries neither
// (there is no single-entry GET an embed could use to fetch them), so
// fabricating them to satisfy the type would be exactly the invented evidence
// this feature refuses everywhere else. The two are therefore SEPARATE
// implementations sharing the same extension tables, and their answers are
// allowed to diverge for a file whose extension does not name its kind — an
// image, a video or a text file served with no recognisable extension all
// classify as `other` here, where the pane's classifier would have used the
// server's mime hint or its `is_text_editable` flag to do better.
const EMBED_VIDEO_EXTENSIONS = new Set(['mp4', 'webm', 'mov', 'mkv', 'avi', 'm4v', 'ogv'])
const EMBED_HTML_EXTENSIONS = new Set(['html', 'htm'])
const EMBED_AUDIO_EXTENSIONS = new Set(['mp3', 'm4a', 'aac', 'ogg', 'opus', 'wav', 'flac'])

/** Classifies an embed's WRITTEN target by extension alone. See the header
 *  note above — this is not `classifyLibraryEntry` and must not become a call
 *  to it. `'text'` is never returned: distinguishing an editable text file
 *  from an opaque one needs the server's `is_text_editable` hint, which an
 *  embed target does not carry, so an extensionless or unrecognised target is
 *  honestly `'other'` rather than a guessed `'text'`. */
export function classifyEmbedKind(target: string): LibraryPreviewKind {
  const e = libraryEntryExt(target)
  if (IMAGE_EXTENSIONS.has(e)) return 'image'
  if (EMBED_VIDEO_EXTENSIONS.has(e)) return 'video'
  if (EMBED_HTML_EXTENSIONS.has(e)) return 'html'
  if (e === 'pdf') return 'pdf'
  if (EMBED_AUDIO_EXTENSIONS.has(e)) return 'audio'
  if (e === 'base') return 'base'
  if (e === 'md' || e === 'markdown') return 'markdown'
  // A `.mmd` target is classified HONESTLY as what it is, even though an
  // embedded diagram file is refused: the refusal is founder ruling N8
  // (ADR-083 §15) and it lives at the RENDERING decision
  // (`inlineEmbedTreatment` below), not here. Answering `other` instead
  // would state something false about the file, drop it into the same
  // bucket as `archive.zip`, and silently diverge from
  // `classifyLibraryEntry` — which must keep answering `mermaid`, because
  // the standalone Library preview of a `.mmd` file is a different surface
  // and is not in scope of that ruling. Do not "simplify" this line away.
  if (e === 'mmd' || e === 'mermaid') return 'mermaid'
  return 'other'
}

/** What the reader knows about an embed's target — the resolver's answer.
 *
 *  Five states, none collapsible into another (ADR-083 EMB-012):
 *   - `loading`    — the link graph request is in flight. No evidence either
 *                    way; render a reserved placeholder, no marker.
 *   - `graph_unavailable` — the request failed, OR it succeeded with no edges
 *                    and no skips for a note that plainly has links to check.
 *                    Handled ONE page-level statement, never per embed.
 *   - `resolved`   — a matching edge exists, its resolution succeeded, and
 *                    the graph's node list does not contradict it.
 *   - `unresolved` — a matching edge exists and confirms the target does not
 *                    exist (and the walk did not merely skip it — see
 *                    `indeterminate`).
 *   - `indeterminate` — the graph loaded and answered, but the evidence does
 *                    not support either verdict: no matching edge at all, a
 *                    skipped target, a truncated answer, or the edge and node
 *                    lists disagreeing with each other. MUST NOT be rendered
 *                    as "nothing in this knowledge base is named X". */
export const EMBED_RESOLUTION_STATES = [
  'resolved',
  'unresolved',
  'loading',
  'graph_unavailable',
  'indeterminate',
] as const

/** Derived from the runtime array, the same way `LibraryPreviewKind` is, so
 *  a new state cannot be added to the type without also appearing in a list
 *  `asEmbedResolutionState` below can actually check against. */
export type EmbedResolutionState = (typeof EMBED_RESOLUTION_STATES)[number]

/** A `data-kb-embed-state` attribute back as a real state, or `undefined`
 *  for a string that is not one. The one place this union re-enters the
 *  typed world after the remark pipeline flattens it into a DOM attribute —
 *  an unrecognised value is reported as unrecognised here rather than
 *  carried onward as an unchecked `string` for a downstream `if`-chain to
 *  quietly fail to match. */
function asEmbedResolutionState(raw: string | undefined): EmbedResolutionState | undefined {
  return EMBED_RESOLUTION_STATES.find((s) => s === raw)
}

/** The `resolved` arm — and the reason this whole type is a DISCRIMINATED
 *  UNION rather than one interface with eight optionals.
 *
 *  `url`/`path`/`workspaceId`/`workspacePath` are REQUIRED here, not
 *  documented-as-present. As a bag of optionals, `{ state: 'resolved' }`
 *  with no URL type-checked, every consumer re-derived the invariant by
 *  hand (`embedState === 'resolved' && embedWorkspaceId && embedWorkspacePath`),
 *  and the one case a reader must never see — a confident verdict with no
 *  evidence behind it — was the one the compiler permitted. EMB-012/EMB-013
 *  exist to make "I have no verdict" impossible to render as "confirmed";
 *  the type has to carry that, not the prose. */
export interface EmbedResolutionResolved {
  state: 'resolved'
  /** Workspace-relative URL the browser can load. */
  url: string
  /** Collection-relative path of the resolved target. */
  path: string
  /** The workspace the resolved target lives in. A `.base`/markdown inline
   *  renderer needs this to query the Library and knowledge endpoints
   *  itself; it is not derivable from `url`, which is already an absolute
   *  download link, not a query key. */
  workspaceId: string
  /** WORKSPACE-relative path of the resolved target (ADR-083 dashboards/
   *  transclusion note: a graph edge's own `path` is COLLECTION-relative —
   *  see KnowledgeNoteView's `toWorkspacePath`). */
  workspacePath: string
  /** True when more than one graph edge matched this embed's key (EMB-018). */
  ambiguous?: boolean
  /** The alternative targets not chosen. Present only when ambiguous. */
  candidates?: string[]
}

export interface EmbedResolutionUnresolved {
  state: 'unresolved'
  /** Human-readable explanation — ALWAYS set (EMB-013): "no reason
   *  available" when nothing more specific is known, never omitted. */
  reason: string
  /** True when the unresolved target lay outside the collection root rather
   *  than simply not matching anything (ADR-083 EMB-017, EMB-023). The
   *  reason text for this case MUST NOT contain the escaping path. */
  outsideRoot?: boolean
}

export interface EmbedResolutionIndeterminate {
  state: 'indeterminate'
  /** Always set, same EMB-013 rule as `unresolved` above. */
  reason: string
}

export type EmbedResolution =
  | EmbedResolutionResolved
  | EmbedResolutionUnresolved
  | EmbedResolutionIndeterminate
  /** In flight. No evidence either way, and nothing to explain yet. */
  | { state: 'loading' }
  /** The request itself failed. Rendered as ONE page-level statement, never
   *  per embed — the reason is what that statement says. */
  | { state: 'graph_unavailable'; reason: string }

export interface KbWikilinkOptions {
  /**
   * Resolves an embedded target (`![[diagram.png]]`, `![[report.pdf]]`, …) to
   * a URL and a state honestly reflecting what the link graph currently
   * knows. Omitting this altogether (as opposed to it returning a definite
   * state) is itself honest — it means the caller has no resolution to offer
   * at all, e.g. outside a knowledge base — and every embed then renders the
   * visibly-marked reference treatment.
   */
  resolveEmbedUrl?: (target: string, heading?: string, block?: string, page?: number) => EmbedResolution
}

/** Default resolution when the caller offers no resolver at all (e.g. outside
 *  a knowledge base) — genuinely unknown, never a confident verdict. */
const NO_RESOLVER_EMBED_RESOLUTION: EmbedResolution = {
  state: 'indeterminate',
  reason: 'no reason available',
}

/**
 * remark plugin: `[[Note]]`, `[[Note|alias]]`, `[[Note#Heading]]`,
 * `[[folder/Note]]` and `![[image.png]]`.
 *
 * A plain wikilink becomes an ordinary `link` node carrying its parts as data
 * attributes, so it lands on the `a` slot — the one slot this composition is
 * permitted to replace. Resolution (does that note exist?) happens THERE, from
 * React context, because it is per-note data and a remark plugin cannot read
 * context.
 *
 * An EMBED is different: its resolution is looked up HERE, eagerly, because
 * the answer decides which kind of node to emit, not just how to style one —
 * `classifyEmbedKind` (extension-only, EMB-034) plus the resolver's state
 * decide between an `image` node (rendered through CHAT's inherited `img`
 * slot, untouched) and a link-fallback node carrying the full resolution
 * serialised as data attributes, read back by `KnowledgeMarkdownLink`'s embed
 * branch below. The plugin itself makes no claim beyond what the resolver
 * told it — an embed whose kind has no inline renderer yet (pdf, base,
 * markdown — EMB-025) always falls back, even when `resolved`.
 */
export function remarkKbWikilinks(options: KbWikilinkOptions = {}) {
  return (tree: unknown) => {
    mapTextNodes(tree as MdNode, (node) =>
      splitTextNode(node, WIKILINK_RE, (match) => {
        const parsed = parseWikilink(match[2], match[1] === '!')
        if (!parsed) return null

        if (!parsed.embed) {
          return {
            type: 'link',
            url: '',
            data: {
              hProperties: {
                'data-kb-wikilink': '',
                'data-kb-target': parsed.target,
                ...(parsed.heading ? { 'data-kb-heading': parsed.heading } : {}),
              },
            },
            children: [{ type: 'text', value: parsed.text }],
          }
        }

        const kind = classifyEmbedKind(parsed.target)
        const resolution =
          options.resolveEmbedUrl?.(parsed.target, parsed.heading, parsed.block, parsed.page) ??
          NO_RESOLVER_EMBED_RESOLUTION

        // `image` is the ONE kind decided right here, because it is the one
        // kind that maps onto a literal `image` mdast node. Every other kind
        // with an inline renderer — `base`, `markdown`, `audio`, `video`,
        // and a `#page=N` pdf — is a `<div>`-rooted mount with no mdast node
        // to become, so it falls through to the "reported, never faked"
        // embed-link section below and is promoted later by
        // `isPromotableBlockEmbedNode`, which is the SINGLE gate for all of
        // them. There is deliberately no second per-kind set to keep in sync
        // with that one: a set naming `audio`/`video` here was provably
        // inert (nothing inside this branch ever treated them differently
        // from not matching at all) and is exactly the "two gates" hazard
        // the promotion gate exists to avoid.
        if (kind === 'image' && resolution.state === 'resolved') {
          // Still a plain `image` node in every case (EMB-030 does not
          // change WHERE this renders, only whether a width reaches it) —
          // an unsized picture is byte-for-byte what this returned before.
          // A SIZED one additionally carries the width and workspace
          // coordinates as `data.hProperties`: inert here (this composition
          // never touches the `img` slot — FR-013d — so `MarkdownImage`
          // reads only `src`/`alt` and drops the rest), but read back by
          // `promoteStandaloneEmbeds` below, which is the ONLY place that
          // knows whether this embed stood alone in its own paragraph —
          // `LibraryImagePreview`'s width prop needs that block-safe
          // placement (its own root is a `<div>`), the same reason a `.base`
          // or markdown embed needs it. An embed mixed inline with other
          // words is not decidable yet at this point in the pipeline, so it
          // is deferred, not guessed.
          return {
            type: 'image',
            url: resolution.url,
            alt: parsed.text,
            children: [],
            ...(parsed.width !== undefined
              ? {
                  data: {
                    hProperties: {
                      'data-kb-embed-width': String(parsed.width),
                      'data-kb-embed-workspace-id': resolution.workspaceId,
                      'data-kb-embed-workspace-path': resolution.workspacePath,
                    },
                  },
                }
              : {}),
          }
        }
        // Every other combination is reported, never faked: a resolved
        // embed of a kind whose renderer is a block mount reached through
        // `isPromotableBlockEmbedNode` (base, markdown, audio, video, a
        // `#page=N` pdf), a resolved embed of a kind with no renderer at all
        // (a whole-document pdf, html, other), or an
        // unresolved/indeterminate/loading/graph_unavailable target.
        //
        // Each `data-kb-embed-*` attribute is emitted from the ARM that owns
        // it, so the serialisation cannot claim a field the state does not
        // have (a `path`/workspace id on a `loading` embed, say) — that is
        // the same guarantee EmbedResolution's union shape gives upstream,
        // carried across the one place it has to become flat strings.
        const candidates = resolution.state === 'resolved' ? (resolution.candidates ?? []) : []
        return {
          type: 'link',
          url: '',
          data: {
            hProperties: {
              'data-kb-wikilink': '',
              'data-kb-target': parsed.target,
              ...(parsed.heading ? { 'data-kb-heading': parsed.heading } : {}),
              ...(parsed.block ? { 'data-kb-block': parsed.block } : {}),
              // ADR-083 Step 6 — a pdf's `#page=N` fragment (EMB-105): read
              // back by isPromotableBlockEmbedNode/KnowledgeMarkdownLink to
              // decide whether THIS embed has a page to mount, distinct from
              // a whole-document pdf embed which never carries this.
              ...(parsed.page !== undefined ? { 'data-kb-embed-page': String(parsed.page) } : {}),
              // UAT D-39: a pdf fragment spelled `page=` but not a number
              // (`#page=abc`) used to be silently read as a heading and
              // drawn as an ordinary link. It stays a link, but says why.
              ...(kind === 'pdf' && parsed.heading !== undefined && /^page=/i.test(parsed.heading)
                ? {
                    'data-kb-embed-link-reason': `"#${parsed.heading}" is not a page number — write #page=N with N starting at 1`,
                  }
                : {}),
              'data-kb-embed': '',
              'data-kb-embed-kind': kind,
              'data-kb-embed-state': resolution.state,
              ...(resolution.state === 'resolved'
                ? {
                    'data-kb-embed-path': resolution.path,
                    ...(resolution.ambiguous ? { 'data-kb-embed-ambiguous': '' } : {}),
                    ...(candidates.length > 0
                      ? { 'data-kb-embed-candidates': candidates.join(', ') }
                      : {}),
                    // ADR-083 Step 2/3 — a `.base` (dashboard) or markdown
                    // (transclusion) embed needs its own workspace query key
                    // to mount a real renderer; see EmbedResolution's own doc.
                    'data-kb-embed-workspace-id': resolution.workspaceId,
                    'data-kb-embed-workspace-path': resolution.workspacePath,
                  }
                : {}),
              // `loading` and `resolved` are the two arms that carry no
              // reason — naming them explicitly is what makes the union do
              // the work: adding a sixth state without a reason field fails
              // to compile here rather than emitting `undefined`.
              ...(resolution.state === 'unresolved' ||
              resolution.state === 'indeterminate' ||
              resolution.state === 'graph_unavailable'
                ? { 'data-kb-embed-reason': resolution.reason }
                : {}),
              ...(resolution.state === 'unresolved' && resolution.outsideRoot
                ? { 'data-kb-embed-outside-root': '' }
                : {}),
            },
          },
          children: [{ type: 'text', value: parsed.text }],
        }
      }),
    )
  }
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 2e — block promotion for dashboards and transclusion
// (ADR-083 Step 2/Step 3)
// ─────────────────────────────────────────────────────────────────────────────

/** True for a resolved embed node whose kind mounts BLOCK content — a table,
 *  another note's own headings and paragraphs, an audio/video player, or a
 *  single pdf page (ADR-083 Step 2/3/6) — rather than an inline picture or a
 *  styled span. A sized image embed is a SEPARATE case
 *  (`isSizableImageEmbedNode` below) — it is still a plain `image` mdast
 *  node at this point, not yet converted to a link, so it would not match
 *  this check even if `image` were added to the kind list here. A `pdf`
 *  embed is promotable ONLY when it carries a page fragment
 *  (`data-kb-embed-page`, EMB-105) — a whole-document pdf embed has no
 *  renderer yet and MUST keep the ordinary link-fallback treatment
 *  (EMB-025). Everything else (an unresolved/indeterminate/loading state, a
 *  resolved embed of a kind with genuinely no inline renderer) is
 *  unaffected and keeps rendering wherever `remarkKbWikilinks` put it. */
/** How an embed of each kind is rendered inline. Written as an EXHAUSTIVE
 *  switch over `LibraryPreviewKind` — which is itself derived from the
 *  runtime `LIBRARY_PREVIEW_KINDS` array — so adding an eleventh kind fails
 *  `npm run typecheck` here rather than silently degrading every embed of
 *  that kind to the link fallback with nothing to notice.
 *
 *   - `image-node`          — the one kind that maps onto a literal `image`
 *                             mdast node, built in `remarkKbWikilinks`.
 *   - `block-mount`         — a `<div>`-rooted renderer, promoted by
 *                             `isPromotableBlockEmbedNode` below and
 *                             dispatched in `KnowledgeMarkdownLink`.
 *   - `block-mount-if-page` — pdf only: a `#page=N` fragment mounts one page
 *                             (`KbPdfPageEmbedMount`); a whole-document pdf
 *                             embed has no renderer and stays link-only
 *                             (EMB-025).
 *   - `link-only`           — no inline renderer, and for `mermaid`/`html`/
 *                             `text`/`other` that is permanent, not a "not
 *                             yet". `html`/`text`/`other` are EMB-025;
 *                             `mermaid` is founder ruling N8 (ADR-083 §15),
 *                             enforced in its own case below. */
type InlineEmbedTreatment = 'image-node' | 'block-mount' | 'block-mount-if-page' | 'link-only'

// Exported ONLY as a test seam, for the same reason `classifyEmbedKind` is:
// this switch is where founder ruling N8 (ADR-083 §15) is enforced, and a
// change from `link-only` to `block-mount` for `mermaid` produces IDENTICAL
// rendered output today (the promotion gate would let it through, but
// `KnowledgeMarkdownLink` has no mermaid branch to dispatch to, so it still
// falls back to a link). That makes the decision invisible to any
// render-level assertion — so the decision is asserted here, directly.
// Nothing outside tests should call this.
export function inlineEmbedTreatment(kind: LibraryPreviewKind): InlineEmbedTreatment {
  switch (kind) {
    case 'image':
      return 'image-node'
    case 'base':
    case 'markdown':
    case 'audio':
    case 'video':
      return 'block-mount'
    case 'pdf':
      return 'block-mount-if-page'
    // `mermaid` is REFUSED, permanently — a founder ruling (2026-09-11,
    // recorded as N8 in ADR-083 §15): "diagrams / obsydian diagrams are out
    // of scope and will not be a feature of omnipus KBs". An embedded
    // diagram FILE (`![[chart.mmd]]`) renders as a link and nothing more.
    //
    // DO NOT "FINISH" THIS. An earlier version of this comment called the
    // gap a DEFERRAL and told the next reader how to complete it ("adds
    // `'block-mount'` here and a dispatch branch in `KnowledgeMarkdownLink`").
    // That instruction is the opposite of the ruling and has been removed.
    // Adding a renderer here is a regression, not a missing feature.
    //
    // SCOPE — the narrow reading, and it matters. This refuses the embedded
    // FILE only. A ```mermaid FENCED CODE BLOCK inside a note is a
    // DIFFERENT MECHANISM, reaching `kbMarkdownBase.tsx`'s
    // `language === 'mermaid'` branch through the markdown `code` slot,
    // never through this switch. ADR-083 §2.1 measures 163 fenced diagrams
    // in the founder's own vault and records them as already working; they
    // are untouched and must stay that way. `knowledgeMarkdown.diagramEmbed.
    // test.tsx` renders a refused `.mmd` embed and a working fence in the
    // SAME note so neither half can be satisfied by breaking the other.
    case 'mermaid':
      return 'link-only'
    case 'html':
    case 'text':
    case 'other':
      return 'link-only'
    // Epic #2034: `office` is a Library-pane kind only. `classifyEmbedKind`
    // never answers it (a `.docx` embed target stays `other`), and an inline
    // Office render is out of that epic's scope — link-only, like `other`.
    case 'office':
      return 'link-only'
    default: {
      const unhandled: never = kind
      return unhandled
    }
  }
}

/** The `data-kb-embed-kind` attribute back as a real `LibraryPreviewKind`,
 *  or undefined for anything that is not one — the one place a flat mdast/DOM
 *  attribute re-enters the typed world. */
function asPreviewKind(raw: string | string[] | undefined): LibraryPreviewKind | undefined {
  return LIBRARY_PREVIEW_KINDS.find((k) => k === raw)
}

function isPromotableBlockEmbedNode(node: MdNode): boolean {
  const props = node.data?.hProperties
  if (!props || props['data-kb-embed'] === undefined) return false
  const kind = asPreviewKind(props['data-kb-embed-kind'])
  const state = props['data-kb-embed-state']
  if (state !== 'resolved' || kind === undefined) return false
  const treatment = inlineEmbedTreatment(kind)
  if (treatment === 'block-mount') return true
  return treatment === 'block-mount-if-page' && props['data-kb-embed-page'] !== undefined
}

/** True for a resolved, WIDTH-bearing image embed (EMB-030) —
 *  `remarkKbWikilinks` tags one with `data-kb-embed-width` (see its own
 *  doc), but leaves its `type` as plain `image` because the pipeline does
 *  not yet know whether it stands alone in its paragraph. THIS is where
 *  that becomes knowable, which is why the conversion to a link node
 *  happens HERE and not in `remarkKbWikilinks`. */
function isSizableImageEmbedNode(node: MdNode): boolean {
  return node.type === 'image' && node.data?.hProperties?.['data-kb-embed-width'] !== undefined
}

function isBlankTextNode(node: MdNode): boolean {
  return node.type === 'text' && (node.value ?? '').trim() === ''
}

/** A soft line break (`text` "\n") or a hard one (`break`) — the whitespace
 *  between two embeds written on consecutive lines. Neither is content. */
function isLineSeparatorNode(node: MdNode): boolean {
  return node.type === 'break' || isBlankTextNode(node)
}

/** Any node `remarkKbWikilinks` produced for a `![[…]]` — the link-shaped
 *  fallback (tagged `data-kb-embed`) or the bare `image` node a resolved
 *  picture becomes. A plain markdown `![alt](url)` picture also matches the
 *  second clause; splitting a run of consecutive pictures into one block
 *  each is harmless and is what Obsidian draws for the same lines. */
function isEmbedNode(node: MdNode): boolean {
  return node.type === 'image' || node.data?.hProperties?.['data-kb-embed'] !== undefined
}

/** Tags a promotable embed as standing on a line of its own — the only
 *  shape a block-level renderer is safe to mount in (nesting a table inside
 *  a <p> the note wrote around inline text would be invalid HTML). */
function markStandalone(node: MdNode): MdNode {
  node.data = {
    ...node.data,
    hProperties: {
      ...(node.data?.hProperties ?? {}),
      'data-kb-embed-standalone': '',
    },
  }
  return node
}

/** A sized picture that stood on its own line: converted to the SAME
 *  link-node shape a base/markdown embed uses, so it reaches `a` (the one
 *  slot this composition is permitted to replace) and mounts
 *  `KbImageEmbedMount` — `LibraryImagePreview`'s width prop, applied through
 *  a `<div>`-rooted component, needs exactly this block-safe placement. */
function sizedImageAsStandaloneLink(only: MdNode): MdNode {
  const props = only.data?.hProperties ?? {}
  return {
    type: 'link',
    url: '',
    data: {
      hProperties: {
        'data-kb-wikilink': '',
        'data-kb-embed': '',
        'data-kb-embed-kind': 'image',
        'data-kb-embed-state': 'resolved',
        'data-kb-embed-standalone': '',
        'data-kb-embed-width': props['data-kb-embed-width'],
        'data-kb-embed-workspace-id': props['data-kb-embed-workspace-id'],
        'data-kb-embed-workspace-path': props['data-kb-embed-workspace-path'],
      },
    },
    children: [{ type: 'text', value: only.alt ?? '' }],
  }
}

/** The one block each embed of an all-embed paragraph becomes: a promoted
 *  block mount, a sized picture's block-safe link node, or — for an embed
 *  with no block renderer (an unresolved target, a `.csv`, an unsized
 *  picture) — its own one-node paragraph, exactly what the author would
 *  have got by putting a blank line around it. */
function embedAsOwnBlock(node: MdNode): MdNode {
  if (isPromotableBlockEmbedNode(node)) return markStandalone(node)
  if (isSizableImageEmbedNode(node)) return sizedImageAsStandaloneLink(node)
  return { type: 'paragraph', children: [node] }
}

/** UAT D-12 (web half) — the reason a resolved, block-capable embed is
 *  nevertheless drawn as a link, stated on the badge instead of withheld.
 *  Read back by `EmbedFallback`'s `resolved` arm. */
export const EMBED_INLINE_WITH_TEXT_REASON =
  'it shares a line with other text — put the embed on a line of its own to show it here'

function markInlineWithText(node: MdNode): void {
  if (!isPromotableBlockEmbedNode(node)) return
  node.data = {
    ...node.data,
    hProperties: {
      ...(node.data?.hProperties ?? {}),
      'data-kb-embed-link-reason': EMBED_INLINE_WITH_TEXT_REASON,
    },
  }
}

/**
 * UAT D-12 / D-131 / D-13 (web halves): consecutive embed LINES are one
 * markdown paragraph (`![[a]]\n![[b]]`), and the old rule promoted a
 * paragraph only when it held exactly ONE embed — so a dashboard written
 * the way Obsidian users, and `knowledge_edit op: embed`, actually write
 * one (one embed per line, no blank lines) mounted nothing at all and
 * badged every module "embed shown as a link" with no reason. A paragraph
 * whose only content is embeds — any number of them, separated by nothing
 * but line breaks — is now split into one block per embed, which is exactly
 * what the author would have got by separating them with blank lines. A
 * paragraph that mixes an embed with other words keeps the link treatment
 * (a block renderer cannot sit inside a sentence), but the badge now says
 * so (`markInlineWithText`).
 */
function promoteStandaloneEmbeds(parent: MdNode): void {
  if (!parent.children) return
  parent.children = parent.children.flatMap((child): MdNode[] => {
    if (child.type === 'paragraph' && child.children) {
      const meaningful = child.children.filter((c) => !isLineSeparatorNode(c))
      if (meaningful.length > 0 && meaningful.every(isEmbedNode)) {
        return meaningful.map(embedAsOwnBlock)
      }
      for (const c of meaningful) markInlineWithText(c)
    }
    promoteStandaloneEmbeds(child)
    return [child]
  })
}

/**
 * remark plugin: a `![[Tasks.base#View]]` or `![[Note]]` that is the ONLY
 * thing in its paragraph is hoisted to replace that paragraph, so its
 * rendered content sits at block level — a sibling of other paragraphs and
 * headings — instead of nested inside a `<p>`, which the browser cannot
 * validly contain block content in and would silently reflow around.
 *
 * Runs AFTER `remarkKbWikilinks` (it reads the `data-kb-embed-*` attributes
 * that plugin already wrote) and is therefore appended per-render alongside
 * it in `KnowledgeBaseMarkdown`, not in the module-scope base list.
 */
export function remarkKbPromoteBlockEmbeds() {
  return (tree: unknown) => {
    promoteStandaloneEmbeds(tree as MdNode)
  }
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 1 — the `a` slot
// ─────────────────────────────────────────────────────────────────────────────

/** What the reader knows about a wikilink's target.
 *
 *  `unknown` is a first-class state and is NOT the same as `unresolved`: before
 *  the link graph has loaded, the reader has no evidence either way, and
 *  marking a link "unresolved" on no evidence is the same class of confidently
 *  wrong answer this feature refuses everywhere else. */
export type KbLinkState = 'resolved' | 'unresolved' | 'unknown'

export interface KbLinkResolution {
  state: KbLinkState
  /** Collection-relative path of the resolved target, when known. */
  path?: string
}

export interface KnowledgeLinkContextValue {
  /** Collection-relative path of the note being read; relative links resolve
   *  against its directory. */
  notePath?: string
  /** Answers "does this wikilink target exist, and where?". Absent means the
   *  graph is not loaded — every wikilink is then `unknown`, never unresolved. */
  resolveWikilink?: (target: string, heading?: string) => KbLinkResolution
  /** Opens another note in the reader. Absent means links render but do not
   *  navigate (they never fall through to a full page load). */
  onNavigate?: (path: string, heading?: string) => void
  /** Scrolls to a heading inside the open note. */
  onHeadingLink?: (heading: string) => void
  /**
   * The REAL address of an in-collection note, so a resolved link is a link:
   * copyable, middle-clickable, openable in a new tab, and reachable with the
   * back button (FR-012). Given a collection-relative path, return the app
   * address for it — `KnowledgeBacklinks.libraryNoteHref` already builds one.
   *
   * Returning undefined (or omitting this) is honest rather than convenient:
   * the link then renders as a BUTTON, not as an `<a href>`. An anchor whose
   * href is a bare collection path (`notes/plan.md`) with navigation suppressed
   * by `event.preventDefault()` looks like a link and behaves like one for a
   * plain click, but middle-click, ctrl/cmd-click and "Open link in new tab"
   * never fire onClick — they navigate the browser to a relative URL that
   * resolves to nothing and take the reader out of the SPA. That is the exact
   * hazard the unresolved case documents and avoids by not being an anchor.
   */
  linkHref?: (collectionPath: string, heading?: string) => string | undefined
  /**
   * The open note's own workspace and knowledge-base collection id (ADR-083
   * Step 6, US-12) — needed by a ```query fence (`KbQueryFenceEmbed`) to run
   * a real search, which no remark plugin can see and no other field here
   * carries. Absent outside a knowledge base, or inside a transcluded note's
   * nested pass (`KbTransclusionContent` deliberately does not forward
   * these) — nesting a live query is OUT (EMB-060/N1), so a query fence
   * there falls back to the inherited, non-searching code renderer WITH a
   * stated reason (see `nestedTransclusion` below and
   * `KnowledgeMarkdownCode`).
   */
  workspaceId?: string
  collectionId?: string
  /**
   * True only inside a transcluded note's nested markdown pass. It exists to
   * keep two very different causes of "this query fence did not run" apart on
   * screen: a DELIBERATE exclusion (EMB-060/N1 — nesting a live query is out
   * of scope) and a CONTEXT-PLUMBING FAULT (a host that forgot to pass
   * `workspaceId`/`collectionId`). Without it both render identically, and a
   * regression that silently turns every query fence in every note back into
   * a static code block is indistinguishable from an author who wrote a code
   * block on purpose — invisible for as long as nobody happens to look.
   */
  nestedTransclusion?: boolean
}

const KnowledgeLinkContext = createContext<KnowledgeLinkContextValue>({})

export const KnowledgeLinkProvider = KnowledgeLinkContext.Provider

/** The inherited link renderer — stage 1's `a` slot, which itself delegates
 *  external and unsafe hrefs to CHAT's renderer. Taken by reference so the
 *  scheme allow-list and the struck-through unsafe treatment cannot drift. */
const InheritedLink = kbMarkdownComponents.a as (props: ComponentPropsWithoutRef<'a'>) => ReactNode

/** The inherited code renderer — stage 1's `code` slot (fence classification,
 *  mermaid routing, Shiki). Taken by reference for the same reason as
 *  `InheritedLink`: every case this file does not itself recognise (inline
 *  code, mermaid, any language but `query`, or a `query` fence with no
 *  workspace/collection context to search) must render EXACTLY as stage 1
 *  would, never a second copy that can drift. */
const InheritedCode = kbMarkdownComponents.code as (props: {
  children?: ReactNode
  className?: string
}) => ReactNode

/** A link whose target the reader has verified. Exported so any OTHER surface
 *  that resolves a wikilink against its own data (e.g. a base view's cells,
 *  KB-8b) draws the identical treatment instead of a second color choice that
 *  can drift from this one. */
export const LINK_CLASS =
  'text-[var(--color-accent)] underline underline-offset-2 hover:opacity-80 transition-opacity'

/**
 * A link whose target has NOT been verified — the `unknown` state, i.e. the
 * link graph has not loaded yet.
 *
 * It must not be drawn as a verified link. `unknown` had exactly the same
 * rendering as `resolved` — same accent colour, same solid underline, same
 * href, same live click handler — and differed only by a `data-kb-state`
 * attribute, which is invisible. The file already argues that marking a link
 * unresolved on no evidence is confidently wrong; drawing it as VERIFIED on no
 * evidence is the same error pointed the other way, and it is the more
 * expensive one, because the reader clicks it.
 *
 * A dashed rule and the note's own text colour say "this is a link, and nobody
 * has checked it yet" without claiming either verdict. The sr-only sentence
 * says it in words for anyone not reading the border.
 */
export const UNVERIFIED_LINK_CLASS =
  'text-[var(--color-secondary)] border-b border-dashed border-[var(--color-muted)] hover:opacity-80 transition-opacity'

/** Resolves a collection-relative href against the open note's directory.
 *
 *  Returns null when the link cannot address something inside the collection —
 *  an absolute path, or a traversal that climbs above the collection root
 *  (US-10 AS-1/AS-2). A null here is rendered as UNRESOLVED and is not
 *  navigable: the reading surface never asks for a path it was told not to
 *  reach. */
export function resolveCollectionPath(notePath: string | undefined, href: string): string | null {
  if (href === '' || href.startsWith('/')) return null
  const baseParts = (notePath ?? '').split('/').slice(0, -1)
  const out: string[] = [...baseParts]
  for (const segment of href.split('/')) {
    if (segment === '' || segment === '.') continue
    if (segment === '..') {
      if (out.length === 0) return null // climbs out of the collection
      out.pop()
      continue
    }
    out.push(segment)
  }
  return out.length === 0 ? null : out.join('/')
}

/** True for an href with its own scheme (`https:`, `javascript:`, `mailto:`) or
 *  a protocol-relative `//host/path` — i.e. NOT a collection path. Those are
 *  handed to the inherited renderer untouched. */
function hasOwnScheme(href: string): boolean {
  if (href.startsWith('//')) return true
  try {
    new URL(href)
    return true
  } catch {
    return false
  }
}

/**
 * True for a destination — a markdown LINK's href, or (via
 * `remarkKbVideoImages` below) a markdown IMAGE's src — that names a video by
 * ADR-083's own rules (B11, EMB-075): it carries a scheme of its own, so it
 * can never be a collection path or a wikilink target (a wikilink is
 * addressed by file, never by URL), and VideoEmbed's own parser can read a
 * valid, exactly-eleven-character identifier from it. Recognised HERE, before
 * `resolveCollectionPath` and before the graph are ever consulted, by
 * REUSING VideoEmbed's parser rather than a second implementation of "what
 * counts as a video destination".
 *
 * Whether the destination's HOST is currently PERMITTED is a different
 * question this function does not answer — that is decided reactively INSIDE
 * VideoEmbed itself (A-14), from the live allow-list, not at dispatch time.
 * This function only recognises the SHAPE, so an operator emptying the
 * allow-list mid-session still reaches VideoEmbed (which then says so
 * honestly) rather than silently falling back to a plain link.
 */
function isVideoEmbedDestination(raw: string): boolean {
  return raw !== '' && hasOwnScheme(raw) && parseVideoEmbedUrl(raw).id !== null
}

/**
 * remark plugin: an ordinary `![alt](url)` — NEVER a wikilink embed, whose own
 * `image` nodes are produced later (at render time, by `remarkKbWikilinks`,
 * from literal `![[...]]` text) and always carry the graph resolver's own
 * same-origin download URL, never a scheme'd destination — whose `url` names a
 * video is rewritten to a LINK at parse time. That routes it to the ONE slot
 * this composition is permitted to replace (`a`) instead of adding a second,
 * competing divergence on `img`: `KnowledgeMarkdownLink` then makes the
 * IDENTICAL dispatch decision for it that it makes for a markdown LINK naming
 * the same destination (EMB-075: "recognised only from a markdown-link
 * form" — this plugin is what makes an image destination reach that same
 * form, not a second recognition rule).
 *
 * Runs in the MODULE-SCOPE base list (`KB_BASE_REMARK_PLUGINS`), before the
 * per-render `remarkKbWikilinks`/`remarkKbPromoteBlockEmbeds` are appended —
 * so it only ever sees the note's OWN written `![]()` syntax, never a node a
 * later plugin produced.
 */
/** UAT D-41: the attribute `remarkKbVideoImages` stamps on a link it made
 *  out of `![](video-url)` EMBED notation. The `a` slot mounts VideoEmbed
 *  only for a link carrying it; a plain `[text](video-url)` link the author
 *  wrote as a link stays a link — never a refused-video box. */
export const VIDEO_EMBED_ATTR = 'data-kb-video-embed'

function rewriteVideoImageNodes(parent: MdNode): void {
  if (!parent.children) return
  parent.children = parent.children.map((child) => {
    if (child.type === 'image' && child.url && isVideoEmbedDestination(child.url)) {
      // UAT D-41: the rewritten node is TAGGED as the embed it was
      // authored as (`![](url)`), so the `a` slot can tell it from a plain
      // `[text](url)` link to the same host — which stays a link.
      return {
        type: 'link',
        url: child.url,
        children: [{ type: 'text', value: child.alt ?? '' }],
        data: { hProperties: { [VIDEO_EMBED_ATTR]: 'true' } },
      }
    }
    rewriteVideoImageNodes(child)
    return child
  })
}

export function remarkKbVideoImages() {
  return (tree: unknown) => {
    rewriteVideoImageNodes(tree as MdNode)
  }
}

/** The inert "not verified as existing" treatment — no href, no click handler,
 *  same reasoning as the file header's UNVERIFIED_LINK_CLASS note. Exported for
 *  the same reason: reused as-is by any other surface honestly rendering the
 *  `unresolved` KbLinkState, rather than redrawn from a second copy. */
export function UnresolvedLink({
  children,
  detail,
  label = 'unresolved link',
}: {
  children?: ReactNode
  detail: string
  /** UAT D-111: the prefix before the reason. "unresolved link" means the
   *  target could not be found; a deliberately downgraded embed (one level
   *  inside a transclusion) is NOT that and says "embed shown as a link"
   *  instead, so a reader skimming can tell "fine, just one level down"
   *  from "this file is missing" without reading to the end. */
  label?: string
}) {
  return (
    <span
      data-testid="markdown-link"
      data-kb-unresolved="true"
      data-kb-unresolved-label={label}
      title={`${label}: ${detail}`}
      className="text-[var(--color-muted)] border-b border-dotted border-[var(--color-muted)] cursor-not-allowed"
    >
      {children}
      <span className="sr-only">
        {' '}
        ({label}: {detail})
      </span>
    </span>
  )
}

/**
 * One in-collection link, in the two renderings a click can safely have.
 *
 * WITH a real address (`linkHref` supplied) it is an anchor, and a modified
 * click is left entirely to the browser — that is the whole point of having a
 * URL. WITHOUT one it is a BUTTON: there is no href, so there is nothing to
 * middle-click, ctrl-click or "open in new tab" into a relative URL that
 * resolves to nothing. It never renders an anchor whose only defence against
 * leaving the SPA is `event.preventDefault()` in onClick, because three of the
 * four ways to follow a link never call onClick at all.
 */
function CollectionLink({
  path,
  heading,
  kind,
  target,
  verified,
  isEmbed,
  embedReason,
  ambiguousDetail,
  children,
}: {
  /** Collection-relative path this link points at. */
  path: string
  heading?: string
  kind: 'wikilink' | 'path'
  /** What `data-kb-target` reports: the written target for a wikilink, the
   *  resolved path for a path link. */
  target: string
  /** True when the target's EXISTENCE has been confirmed. False renders the
   *  unverified treatment — see UNVERIFIED_LINK_CLASS. */
  verified: boolean
  isEmbed?: boolean
  /** Why a resolved embed is drawn as a link (UAT D-12, web half). Shown on
   *  the badge; never set on a non-embed link. */
  embedReason?: string
  /** Set when more than one graph edge matched (ADR-083 EMB-018): the first
   *  in response order is shown, and this names the alternatives instead of
   *  staying quiet about the tie-break. */
  ambiguousDetail?: string
  children?: ReactNode
}) {
  const ctx = useContext(KnowledgeLinkContext)
  const href = ctx.linkHref?.(path, heading)

  const shared = {
    'data-testid': 'markdown-link',
    'data-kb-link': kind,
    'data-kb-target': target,
    'data-kb-path': path,
    'data-kb-state': verified ? 'resolved' : 'unknown',
    ...(isEmbed ? { 'data-kb-embed': '' } : {}),
    ...(ambiguousDetail ? { 'data-kb-embed-ambiguous': '' } : {}),
  } as const

  const body = (
    <>
      {children}
      {!verified ? (
        <span className="sr-only">
          {' '}
          (link target not verified: this collection&rsquo;s link graph has not loaded, so Omnipus
          cannot say whether this note exists)
        </span>
      ) : null}
      {ambiguousDetail ? <span className="sr-only"> ({ambiguousDetail})</span> : null}
      {isEmbed ? <EmbedBadge {...(embedReason ? { reason: embedReason } : {})} /> : null}
    </>
  )

  const className = verified ? LINK_CLASS : UNVERIFIED_LINK_CLASS

  if (href !== undefined) {
    return (
      <a
        tabIndex={0}
        href={href}
        {...shared}
        className={className}
        onClick={(event) => {
          // A modified click means "open this somewhere else" and the href is
          // there precisely so the browser can honour it. Do not intercept.
          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) {
            return
          }
          if (!ctx.onNavigate) return
          event.preventDefault()
          ctx.onNavigate(path, heading)
        }}
      >
        {body}
      </a>
    )
  }

  return (
    <Button
      variant="link"
      {...shared}
      className={`inline h-auto rounded-none p-0 align-baseline text-[length:inherit] font-[var(--font-weight-regular)] text-left ${verified ? '' : 'hover:no-underline'} ${className}`}
      onClick={() => ctx.onNavigate?.(path, heading)}
    >
      {body}
    </Button>
  )
}

/** The badge marking a fallback rendering as standing in for an embed —
 *  shared by every embed treatment that still is, in some sense, a link
 *  (resolved-but-no-renderer-kind, indeterminate, confirmed missing). */
function EmbedBadge({ reason }: { reason?: string }) {
  return (
    <>
      <span className="ml-[var(--space-1)] text-[length:var(--type-caption-size)] uppercase tracking-wide text-[var(--color-muted)]">
        embed shown as a link
      </span>
      {reason ? (
        // UAT D-12 (web half): the badge states WHY, not only the outcome.
        // Its own element, so the fixed badge text stays matchable on its
        // own; the reason also rides on `title` for the hover reader.
        <span
          data-testid="kb-embed-link-reason"
          title={reason}
          className="ml-[var(--space-1)] text-[length:var(--type-caption-size)] tracking-wide text-[var(--color-muted)]"
        >
          ({reason})
        </span>
      ) : null}
    </>
  )
}

/** Sized reserved space for an embed while the link graph request is still in
 *  flight (ADR-083 EMB-015). No text, no link, no marker of any kind — a
 *  placeholder claims nothing about whether the target exists. */
function LoadingEmbedPlaceholder() {
  return (
    <span
      data-testid="markdown-link"
      data-kb-embed=""
      data-kb-embed-state="loading"
      aria-hidden="true"
      className="inline-block h-5 w-24 align-middle rounded bg-[var(--color-muted)]/20 animate-pulse"
    />
  )
}

/** An embed the reader cannot say anything about because the note's WHOLE
 *  link graph is unavailable — the request failed, or it answered with
 *  nothing for a note that plainly has links to check (ADR-083 EMB-014). That
 *  condition gets exactly ONE page-level statement, rendered once by the
 *  caller (`KnowledgeNoteView`) — this per-embed spot renders neither a
 *  marker nor a persistent placeholder, only the note's own written text,
 *  inert. */
function GraphUnavailableEmbed({ children }: { children?: ReactNode }) {
  return (
    <span
      data-testid="markdown-link"
      data-kb-embed=""
      data-kb-embed-state="graph_unavailable"
      className="text-[var(--color-secondary)]"
    >
      {children}
      <span className="sr-only">
        {' '}
        (this note&rsquo;s link graph is unavailable right now — see the notice above)
      </span>
    </span>
  )
}

/** The "could not be checked" marker (ADR-083 EMB-013) — visually and
 *  textually DISTINCT from `UnresolvedLink`'s missing-file marker.
 *  Rendering the missing-file marker for this state would assert absence
 *  from evidence the graph has already said is incomplete — a skipped
 *  directory, a truncated answer, or simply no matching edge — which is the
 *  exact false statement this state exists to prevent. */
function IndeterminateEmbedLink({ children, reason }: { children?: ReactNode; reason: string }) {
  return (
    <span
      data-testid="markdown-link"
      data-kb-embed=""
      data-kb-embed-state="indeterminate"
      title={reason}
      className="text-[var(--color-muted)] border-b border-dotted border-[var(--color-warning)] cursor-not-allowed"
    >
      {children}
      <span className="sr-only"> (could not be checked: {reason})</span>
      <EmbedBadge />
    </span>
  )
}

/** A refusal distinguished from "this file does not exist" (ADR-083 EMB-017,
 *  EMB-023, EMB-024): the written target tried to leave the collection root.
 *  The escaping path is deliberately NOT shown here — EMB-017 requires the
 *  reader's marker to contain no path segment (unlike the agent surface,
 *  EMB-024, which does show it). */
function ContainmentRefusedEmbed({ children }: { children?: ReactNode }) {
  return (
    <span
      data-testid="markdown-link"
      data-kb-embed=""
      data-kb-embed-state="unresolved"
      data-kb-embed-outside-root="true"
      title="this embed points outside the knowledge base and was refused"
      className="text-[var(--color-muted)] border-b border-dotted border-[var(--color-error)] cursor-not-allowed"
    >
      {children}
      <span className="sr-only"> (embed refused: it points outside this knowledge base)</span>
      <EmbedBadge />
    </span>
  )
}

/**
 * Dispatches an embed's FALLBACK rendering (the mdast `image` short-circuit
 * in `remarkKbWikilinks` already handled the one case that renders inline)
 * on the resolver's own state — never on `ctx.resolveWikilink`, which is a
 * different resolver with a different match key (ADR-083 EMB-011's `embed`
 * flag). This is what keeps an embed's verdict from being read off the
 * wrong edge when a plain `[[Note]]` and an embed `![[Note]]` of the same
 * target coexist in one document.
 */
/** UAT D-12 (web half): why a RESOLVED embed is nevertheless drawn as a
 *  link — one sentence per cause, never "no reason". `inlineReason` is what
 *  `promoteStandaloneEmbeds` wrote for an embed sharing a line with text;
 *  everything else is decided by the kind (and, for a pdf, whether a page
 *  was asked for). Exported as a test seam only. */
export function resolvedEmbedLinkReason(
  kind: LibraryPreviewKind | undefined,
  hasPage: boolean,
  inlineReason: string | undefined,
): string {
  if (inlineReason) return inlineReason
  if (kind === undefined) return 'this kind of file has no inline view'
  switch (inlineEmbedTreatment(kind)) {
    case 'block-mount-if-page':
      return hasPage
        ? 'it does not stand on a line of its own'
        : 'a whole PDF is shown as a link — add #page=N to show one page here'
    case 'link-only':
      return kind === 'mermaid'
        ? 'diagram files are shown as links, not drawn inline'
        : 'this kind of file has no inline view'
    case 'image-node':
    case 'block-mount':
      return 'it does not stand on a line of its own'
    default: {
      const unhandled: never = kind as never
      return unhandled
    }
  }
}

function EmbedFallback({
  target,
  state,
  path,
  reason,
  outsideRoot,
  ambiguous,
  candidates,
  kind,
  hasPage,
  inlineReason,
  block,
  children,
}: {
  target: string
  /** The resolver's own five-state verdict, NOT a bare `string`. This type
   *  is the whole point of the `switch` below: the confident render — a link
   *  badged `verified` — must be reachable ONLY from a state that was proved
   *  `resolved`. When this parameter was `string`, adding a sixth state
   *  matched none of the branches, fell through to the confident tail, and
   *  badged an unconfirmed target "verified" with `npm run typecheck` silent
   *  throughout — the exact inversion EMB-012/EMB-013 exist to prevent. */
  state: EmbedResolutionState
  path?: string
  reason?: string
  outsideRoot: boolean
  ambiguous: boolean
  candidates?: string
  /** The embed's classified kind — drives the stated reason on the
   *  `resolved` arm (UAT D-12, web half). */
  kind?: LibraryPreviewKind
  /** True when the notation carried a `#page=N` fragment. */
  hasPage?: boolean
  /** Reason written by `promoteStandaloneEmbeds` for an embed that shares
   *  its line with other text. */
  inlineReason?: string
  /** UAT D-42: the `#^block` anchor of the notation, when any. The link
   *  graph verifies files and headings, never block anchors (there is no
   *  `block_found` beside `heading_found`), so a resolved embed drawn as a
   *  link says the anchor is unverified instead of looking healthy. A
   *  MOUNTED transclusion checks the anchor itself (`sliceBlock`). */
  block?: string
  children?: ReactNode
}) {
  switch (state) {
    case 'loading':
      return <LoadingEmbedPlaceholder />
    case 'graph_unavailable':
      return <GraphUnavailableEmbed>{children}</GraphUnavailableEmbed>
    case 'indeterminate':
      return (
        <IndeterminateEmbedLink reason={reason ?? 'no reason available'}>{children}</IndeterminateEmbedLink>
      )
    case 'unresolved':
      if (outsideRoot) return <ContainmentRefusedEmbed>{children}</ContainmentRefusedEmbed>
      return (
        <UnresolvedLink
          detail={reason ?? `no file in this collection matches "${target}"`}
          // UAT D-111: a deliberately downgraded nested embed is not a
          // missing target and must not read as one.
          label={reason === NESTED_TRANSCLUSION_EMBED_REASON ? 'embed shown as a link' : 'unresolved link'}
        >
          {children}
        </UnresolvedLink>
      )
    case 'resolved':
      // The target exists, but this embed's kind has no inline renderer (a
      // whole-document pdf, html, other) or its block mount was not reached
      // because the embed did not stand alone in its paragraph: a real,
      // working link to the file, styled and badged exactly like any other
      // confirmed embed shown as a link.
      return (
        <CollectionLink
          path={path ?? target}
          kind="wikilink"
          target={target}
          verified
          isEmbed
          embedReason={
            block !== undefined && block !== ''
              ? `${resolvedEmbedLinkReason(kind, hasPage === true, inlineReason)}; the block anchor "^${block}" is not verified — the link graph checks files and headings only, so open the note to confirm it exists`
              : resolvedEmbedLinkReason(kind, hasPage === true, inlineReason)
          }
          ambiguousDetail={
            ambiguous
              ? `more than one file matched this embed's target; showing the first — also matches: ${candidates ?? 'no other candidates were reported'}`
              : undefined
          }
        >
          {children}
        </CollectionLink>
      )
    default: {
      // Unreachable today, and it must STAY unreachable by compiler proof,
      // not by review: a new `EmbedResolutionState` fails to compile here.
      // If one ever does slip through at runtime (a hand-written DOM
      // attribute, say), it renders as the honest "no verdict" treatment —
      // never the `verified` badge above.
      const unhandled: never = state
      void unhandled
      return (
        <IndeterminateEmbedLink reason={reason ?? 'no reason available'}>{children}</IndeterminateEmbedLink>
      )
    }
  }
}

// ─────────────────────────────────────────────────────────────────────────────
// The two rich inline mounts — a saved data view (ADR-083 Step 2, dashboards)
// and a transcluded note (Step 3). Both are reached ONLY for a STANDALONE,
// RESOLVED embed (see remarkKbPromoteBlockEmbeds above); an embed mixed
// inline with other text, or not yet resolved, keeps EmbedFallback's
// existing treatment. `KbBaseEmbedMount`/`KbTransclusionMount` are thin
// LazyEmbedMount wrappers ONLY — no query, not even the "which view does
// this resolve to" lookup, is issued until the embed is near the viewport
// (EMB-065). The real work (`KbBaseEmbedContent`/`KbTransclusionContent`)
// lives entirely inside LazyEmbedMount's children, so a forty-embed
// dashboard issues zero network requests for anything below the fold on
// first paint — the mount budget is proven once, generically, in
// LazyEmbedMount's own tests, not re-implemented per kind here.
// ─────────────────────────────────────────────────────────────────────────────

// Matches the `h-[28rem]` BasePreview.tsx's own inline box settles to, so
// mounting causes no reflow at all, not merely "one accepted reflow"
// (EMB-066).
const BASE_EMBED_RESERVED_HEIGHT_PX = 448
// EMB-066's own words: "a transclusion's reserved height is a fixed three
// lines" — three lines at this reader's body line-height.
const TRANSCLUSION_RESERVED_HEIGHT_PX = 72

/** EMB-060/N1: every embed inside a transcluded note — whatever kind it is —
 *  falls back to a link with a stated reason, NEVER `indeterminate` (the
 *  could-not-be-checked marker EMB-060 explicitly forbids here) and NEVER
 *  `resolved`. A resolver that never resolves is what makes a second level
 *  of transclusion structurally UNREACHABLE rather than merely undetected:
 *  remarkKbWikilinks only ever emits a promotable, rich-renderable node when
 *  `resolution.state === 'resolved'`, so a nested note's own embeds can
 *  never produce one — there is nothing for a loop detector or a depth cap
 *  to catch, because there is no second level for either to reach. */
/** UAT D-111: the one reason that means "downgraded on purpose", compared
 *  by identity in `EmbedFallback` so the badge can say "embed shown as a
 *  link" instead of "unresolved link". Exported as a test seam. */
export const NESTED_TRANSCLUSION_EMBED_REASON =
  'embeds inside a transcluded note are shown as links — open the note itself to see them'

function nestedTranscludedEmbedResolver(): EmbedResolution {
  return {
    state: 'unresolved',
    reason: NESTED_TRANSCLUSION_EMBED_REASON,
  }
}

function dirnameOf(path: string): string {
  const i = path.lastIndexOf('/')
  return i <= 0 ? '' : path.slice(0, i)
}

/** ADR-083 Step 2 — a `![[Data.base#View]]` standing alone in its paragraph.
 *  Resolves the VIEW inside the already-resolved FILE: fetches this file's
 *  own directory listing to get a full `LibraryEntry` (a graph edge carries
 *  neither `size`, `modified_at` nor `is_text_editable`, all required by
 *  `BasePreview`'s prop — there is no single-entry GET, so the parent
 *  directory's listing is the one endpoint that already returns them) and
 *  this file's views, matches the written fragment against the server's
 *  display labels (EMB-040/EMB-041), and mounts the SAME `BasePreview` the
 *  full pane uses (EMB-027) — never a second renderer. */
function KbBaseEmbedMount({
  workspaceId,
  workspacePath,
  viewFragment,
}: {
  workspaceId: string
  workspacePath: string
  viewFragment?: string
}) {
  // EMB-065: no fetch of any kind — not even the "which view does this
  // resolve to" lookup — starts until the embed is near the viewport. The
  // actual work lives in KbBaseEmbedContent, mounted only as LazyEmbedMount's
  // children; this outer component's only job is deciding WHEN.
  return (
    <LazyEmbedMount reservedHeight={BASE_EMBED_RESERVED_HEIGHT_PX} className="my-[var(--space-2-5)] block">
      <KbBaseEmbedContent workspaceId={workspaceId} workspacePath={workspacePath} viewFragment={viewFragment} />
    </LazyEmbedMount>
  )
}

function KbBaseEmbedContent({
  workspaceId,
  workspacePath,
  viewFragment,
}: {
  workspaceId: string
  workspacePath: string
  viewFragment?: string
}) {
  const ctx = useContext(KnowledgeLinkContext)
  const parentDir = useMemo(() => dirnameOf(workspacePath), [workspacePath])

  const entriesQuery = useQuery({
    queryKey: libraryQueryKeys.entries(workspaceId, parentDir, false),
    queryFn: () => fetchLibraryEntries(workspaceId, parentDir, false),
    staleTime: 30_000,
  })
  // EMB-045: the SAME query key BasePreview's own internal fetch uses once
  // mounted below, so N embeds of one file — and this resolving lookup
  // alongside them — share ONE network request via the query cache, not one
  // fetch each.
  const viewsQuery = useQuery({
    queryKey: ['library', workspaceId, 'knowledge', 'base-views', workspacePath],
    queryFn: () => fetchKnowledgeBaseViews(workspaceId, workspacePath),
    staleTime: 10_000,
    refetchOnWindowFocus: false,
  })

  if (entriesQuery.isLoading || viewsQuery.isLoading) return <EmbedMountPlaceholder />

  const entry = entriesQuery.data?.find((e) => e.path === workspacePath)
  if (entriesQuery.isError || !entry) {
    return (
      <EmbedMountError message="Could not read this file's details." onRetry={() => void entriesQuery.refetch()} />
    )
  }
  if (viewsQuery.isError || !viewsQuery.data) {
    return (
      <EmbedMountError
        message="Could not read this base file's views."
        onRetry={() => void viewsQuery.refetch()}
      />
    )
  }

  const match = matchBaseView(viewsQuery.data.views, viewFragment)

  if (match.kind === 'not_found') {
    // EMB-028 — the SAME distinction BasePreview.tsx's own "zero views"
    // state already draws for the full pane: zero views WITH rejections is
    // not the same fact as zero views WITHOUT them. `matchBaseView` answers
    // `not_found` for both "no view exists" AND "every view file failed to
    // load" (it only ever sees the empty `views` array either way) — so
    // without reading `unloadable_count`, a broken `.base` file tells the
    // reader "No view named X" — this notation is wrong — when the truth is
    // "this file could not be read". That is the same class of falsehood
    // ADR-083 exists to eliminate, just pointed at a base file instead of a
    // missing note. Scoped to the exact shape the server reports for this
    // (`views: []` PLUS `unloadable_count > 0`): a PARTIAL failure — some
    // views loaded, the fragment just does not match any of them — keeps
    // today's "no view named X" answer, which is still true of the views
    // that DID load.
    if (viewsQuery.data.views.length === 0 && viewsQuery.data.unloadable_count > 0) {
      const count = viewsQuery.data.unloadable_count
      return (
        <div
          data-testid="kb-base-embed-unloadable-views"
          className="rounded-md border border-dashed border-[var(--color-warning)]/50 px-[var(--space-2-5)] py-[var(--space-2-5)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]"
        >
          {count === 1
            ? `The one view imported from ${entry.name} could not be loaded, so this embed cannot be checked against it.`
            : `All ${count} views imported from ${entry.name} could not be loaded, so this embed cannot be checked against them.`}
          {/* UAT D-70: the reason, not only the count. */}
          {(viewsQuery.data.unloadable ?? []).map((u, i) => (
            <span key={`${u.code}-${i}`} className="block pl-[var(--space-2)]" data-testid="kb-base-embed-unloadable-entry">
              {u.name ?? u.paths.join(', ')} — {u.reason}
            </span>
          ))}
        </div>
      )
    }
    // UAT U-32 (S3, retest validation): "No view named X" is only true of
    // the views that DID load — a fragment naming a view that exists but
    // failed to load (e.g. a property rename left it unloadable) is a
    // DIFFERENT fact, and the reader deserves the real reason, not "does
    // not exist". See matchUnloadableBaseView's own doc for the exact
    // (name-only) matching this can and cannot resolve.
    const unloadableMatch = matchUnloadableBaseView(viewsQuery.data.unloadable, viewFragment)
    if (unloadableMatch) {
      return (
        <div
          data-testid="kb-base-embed-view-load-failed"
          className="rounded-md border border-dashed border-[var(--color-warning)]/50 px-[var(--space-2-5)] py-[var(--space-2-5)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]"
        >
          "{unloadableMatch.name ?? viewFragment}" is declared in {entry.name} but could not be loaded:{' '}
          {unloadableMatch.reason}
        </div>
      )
    }

    const labels = viewsQuery.data.views.map((v) => v.label)
    return (
      <div
        data-testid="kb-base-embed-missing-view"
        className="rounded-md border border-dashed border-[var(--color-warning)]/50 px-[var(--space-2-5)] py-[var(--space-2-5)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]"
      >
        {viewFragment ? `No view named "${viewFragment}" in ${entry.name}.` : `${entry.name} declares no views.`}
        {labels.length > 0 && <> Views that do exist: {labels.join(', ')}.</>}
      </div>
    )
  }

  if (match.kind === 'ambiguous') {
    return (
      <div
        data-testid="kb-base-embed-ambiguous-view"
        className="rounded-md border border-dashed border-[var(--color-warning)]/50 px-[var(--space-2-5)] py-[var(--space-2-5)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]"
      >
        The view label "{match.label}" matches more than one view in {entry.name} — rename one to make this
        embed unambiguous. Matches: {match.matches.map((v) => v.name).join(', ')}.
      </div>
    )
  }

  const embed: BasePreviewEmbedOptions = {
    viewName: match.view.name,
    showViewSwitcher: !match.chosenByDefault,
    ...(match.chosenByDefault
      ? { caption: `Showing "${match.view.label}" — the first available view; this embed did not choose one.` }
      : {}),
    ...(ctx.resolveWikilink ? { resolveWikilink: ctx.resolveWikilink } : {}),
    ...(ctx.linkHref ? { linkHref: ctx.linkHref } : {}),
  }

  return (
    <BasePreview
      workspaceId={workspaceId}
      entry={entry}
      variant="inline"
      embed={embed}
      {...(ctx.onNavigate ? { onOpenNote: (p: string) => ctx.onNavigate?.(p) } : {})}
    />
  )
}

/** Reserved height for a sized picture embed while its directory listing is
 *  in flight (EMB-066) — a modest, PICTURE-shaped default, not the written
 *  width itself: the note author's `width` is a rendered PIXEL WIDTH, not a
 *  reliable predictor of aspect ratio, and guessing a height from it would
 *  invite a bigger reflow than reserving nothing kind-specific at all. */
const IMAGE_EMBED_RESERVED_HEIGHT_PX = 240

/** ADR-083 EMB-030 — a `![[photo.png|400]]` standing alone in its
 *  paragraph. `LibraryImagePreview` needs a REAL `LibraryEntry` (`size`,
 *  `modified_at`, `is_text_editable` — none of which a graph edge carries,
 *  same reasoning as `KbBaseEmbedContent` above), so this fetches the SAME
 *  parent-directory listing that component already uses, for the identical
 *  reason, rather than fabricating one — and mounts the SAME
 *  `LibraryImagePreview` the Library pane itself uses (EMB-027), never a
 *  second image renderer. */
function KbImageEmbedMount({
  workspaceId,
  workspacePath,
  width,
}: {
  workspaceId: string
  workspacePath: string
  width: number
}) {
  // EMB-065: as with every other embed, no fetch starts until this is near
  // the viewport.
  return (
    <LazyEmbedMount reservedHeight={IMAGE_EMBED_RESERVED_HEIGHT_PX} className="my-[var(--space-2-5)] block">
      <KbImageEmbedContent workspaceId={workspaceId} workspacePath={workspacePath} width={width} />
    </LazyEmbedMount>
  )
}

function KbImageEmbedContent({
  workspaceId,
  workspacePath,
  width,
}: {
  workspaceId: string
  workspacePath: string
  width: number
}) {
  const parentDir = useMemo(() => dirnameOf(workspacePath), [workspacePath])
  const entriesQuery = useQuery({
    queryKey: libraryQueryKeys.entries(workspaceId, parentDir, false),
    queryFn: () => fetchLibraryEntries(workspaceId, parentDir, false),
    staleTime: 30_000,
  })

  if (entriesQuery.isLoading) return <EmbedMountPlaceholder />

  const entry = entriesQuery.data?.find((e) => e.path === workspacePath)
  if (entriesQuery.isError || !entry) {
    return (
      <EmbedMountError message="Could not read this file's details." onRetry={() => void entriesQuery.refetch()} />
    )
  }

  return <LibraryImagePreview workspaceId={workspaceId} entry={entry} variant="inline" width={width} />
}

/** ADR-083 Step 3 — a `![[Note]]` / `![[Note#Heading]]` / `![[Note#^block]]`
 *  standing alone in its paragraph. Fetches the SAME content request the
 *  full-screen preview uses (so a note already open costs nothing extra,
 *  EMB-059), slices it CLIENT-SIDE, and renders the slice through the SAME
 *  composition — with `resolveEmbedUrl` replaced by a resolver that NEVER
 *  resolves (EMB-060/N1). `resolveWikilink` is deliberately OMITTED for the
 *  nested pass: the outer note's link-graph answer only covers the OUTER
 *  note's own outbound edges, so reusing it here would read absence-from-a-
 *  different-note's-edges as "this note does not exist" — a confidently
 *  wrong answer of exactly the kind this whole feature refuses. Plain links
 *  inside the transcluded note render `unknown` (honestly unverified)
 *  instead, and stay navigable via the same `linkHref`/`onNavigate`. */
function KbTransclusionMount({
  workspaceId,
  workspacePath,
  collectionPath,
  heading,
  block,
}: {
  workspaceId: string
  workspacePath: string
  /** Collection-relative — the transcluded note's OWN relative-link base,
   *  distinct from `workspacePath` (the fetch address). */
  collectionPath: string
  heading?: string
  block?: string
}) {
  // EMB-065: the content fetch itself does not start until the embed is near
  // the viewport — see KbBaseEmbedMount's identical note above.
  return (
    <LazyEmbedMount reservedHeight={TRANSCLUSION_RESERVED_HEIGHT_PX} className="my-[var(--space-2-5)] block">
      <KbTransclusionContent
        workspaceId={workspaceId}
        workspacePath={workspacePath}
        collectionPath={collectionPath}
        heading={heading}
        block={block}
      />
    </LazyEmbedMount>
  )
}

function KbTransclusionContent({
  workspaceId,
  workspacePath,
  collectionPath,
  heading,
  block,
}: {
  workspaceId: string
  workspacePath: string
  collectionPath: string
  heading?: string
  block?: string
}) {
  const ctx = useContext(KnowledgeLinkContext)
  const contentQuery = useQuery({
    queryKey: libraryQueryKeys.content(workspaceId, workspacePath),
    queryFn: () => fetchLibraryContent(workspaceId, workspacePath),
  })

  if (contentQuery.isLoading) return <EmbedMountPlaceholder />
  if (contentQuery.isError || !contentQuery.data) {
    return <EmbedMountError message="Could not read this note." onRetry={() => void contentQuery.refetch()} />
  }

  const raw = contentQuery.data
  if (raw.is_text !== true || raw.too_large === true || raw.content === undefined) {
    return <EmbedMountError message="This note is too large to show inline." />
  }

  const sliced = sliceTranscludedContent(raw.content, heading, block)

  // EMB-062: a stated empty region — never blank space, never a failure
  // marker. Checked before "not found" so a genuinely empty note (no
  // fragment asked for) never falls through to the wrong message.
  if (sliced.found && sliced.text.trim() === '') {
    return (
      <div
        data-testid="kb-transclusion-empty"
        className="rounded-md border border-dashed border-[var(--color-border)] px-[var(--space-2-5)] py-[var(--space-3)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]"
      >
        This note is empty.
      </div>
    )
  }

  if (!sliced.found) {
    return (
      <div
        data-testid="kb-transclusion-not-found"
        className="rounded-md border border-dashed border-[var(--color-warning)]/50 px-[var(--space-2-5)] py-[var(--space-3)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]"
      >
        {block
          ? `No block anchored "${block}" was found in this note.`
          : `No heading "${heading}" was found in this note.`}
      </div>
    )
  }

  return (
    <div
      data-testid="kb-transclusion"
      className="rounded-md border border-[var(--color-border)] bg-[var(--color-surface-1)]/40 px-[var(--space-3)] py-[var(--space-2-5)]"
    >
      <KnowledgeBaseMarkdown
        content={sliced.text}
        notePath={collectionPath}
        {...(ctx.onNavigate ? { onNavigate: ctx.onNavigate } : {})}
        {...(ctx.onHeadingLink ? { onHeadingLink: ctx.onHeadingLink } : {})}
        {...(ctx.linkHref ? { linkHref: ctx.linkHref } : {})}
        // Deliberately NOT forwarding workspaceId/collectionId — a live query
        // inside a transcluded note is out of scope (EMB-060/N1). This flag
        // is what lets `KnowledgeMarkdownCode` say so in those words rather
        // than rendering the same thing a missing-context bug would.
        nestedTransclusion
        resolveEmbedUrl={nestedTranscludedEmbedResolver}
      />
    </div>
  )
}

/**
 * The KB `a` slot — the only replaced entry in the components map.
 *
 * Four recognised shapes, then delegation:
 *   1. a wikilink node from `remarkKbWikilinks`;
 *   2. an in-document heading link (`#slug`);
 *   3. a collection-relative path link (`notes/plan.md`, `./a.md`);
 *   4. anything else → the INHERITED renderer, unchanged.
 *
 * Unresolved targets render as a non-anchor (FR-065): there is no `href` to
 * follow and no click handler, so clicking cannot navigate — a disabled-looking
 * `<a href>` would still navigate on middle-click or Enter.
 */
function KnowledgeMarkdownLink(
  props: ComponentPropsWithoutRef<'a'> & {
    'data-kb-wikilink'?: string
    'data-kb-target'?: string
    'data-kb-heading'?: string
    'data-kb-block'?: string
    'data-kb-video-embed'?: string
    'data-kb-embed'?: string
    'data-kb-embed-kind'?: string
    'data-kb-embed-state'?: string
    'data-kb-embed-path'?: string
    'data-kb-embed-reason'?: string
    'data-kb-embed-outside-root'?: string
    'data-kb-embed-ambiguous'?: string
    'data-kb-embed-candidates'?: string
    'data-kb-embed-standalone'?: string
    'data-kb-embed-workspace-id'?: string
    'data-kb-embed-workspace-path'?: string
    'data-kb-embed-width'?: string
    'data-kb-embed-page'?: string
    'data-kb-embed-link-reason'?: string
  },
) {
  const { href, children } = props
  const ctx = useContext(KnowledgeLinkContext)
  const isWikilink = props['data-kb-wikilink'] !== undefined

  if (isWikilink) {
    const target = props['data-kb-target'] ?? ''
    const heading = props['data-kb-heading']
    const isEmbed = props['data-kb-embed'] !== undefined

    // `[[#Heading]]` — same note. An embed of the same form (`![[#Heading]]`)
    // is self-referential transclusion, out of scope (ADR-083 US-7) — it
    // shares this branch harmlessly, since there is nothing more useful to
    // do with an empty target than scroll to the heading.
    if (target === '' && heading) {
      return (
        <a
          tabIndex={0}
          href={`#${heading}`}
          data-testid="markdown-link"
          data-kb-heading-link="true"
          className={LINK_CLASS}
          onClick={(event) => {
            event.preventDefault()
            ctx.onHeadingLink?.(heading)
          }}
        >
          {children}
        </a>
      )
    }

    if (isEmbed) {
      // ADR-083 Step 2/Step 3 — a `.base` or markdown embed that stood ALONE
      // in its own paragraph (remarkKbPromoteBlockEmbeds marked it
      // `data-kb-embed-standalone`) and resolved to a real file mounts the
      // rich block renderer instead of the link fallback below. Everything
      // else — mixed inline with other text, unresolved, indeterminate,
      // loading, graph_unavailable — keeps the existing treatment untouched.
      const standalone = props['data-kb-embed-standalone'] !== undefined
      const embedKind = props['data-kb-embed-kind']
      const embedState = props['data-kb-embed-state']
      const embedWorkspaceId = props['data-kb-embed-workspace-id']
      const embedWorkspacePath = props['data-kb-embed-workspace-path']
      if (standalone && embedState === 'resolved' && embedWorkspaceId && embedWorkspacePath) {
        if (embedKind === 'base') {
          return (
            <KbBaseEmbedMount
              workspaceId={embedWorkspaceId}
              workspacePath={embedWorkspacePath}
              viewFragment={heading}
            />
          )
        }
        if (embedKind === 'markdown') {
          return (
            <KbTransclusionMount
              workspaceId={embedWorkspaceId}
              workspacePath={embedWorkspacePath}
              collectionPath={props['data-kb-embed-path'] ?? target}
              heading={heading}
              block={props['data-kb-block']}
            />
          )
        }
        // ADR-083 Step 6 (EMB-105) — a `![[song.mp3]]`/`![[clip.mp4]]` that
        // stood alone in its own paragraph mounts the SAME player the
        // Library preview pane uses (EMB-027), via the shared
        // useResolvedEmbedEntry lookup those mounts already own.
        if (embedKind === 'audio') {
          return <KbAudioEmbedMount workspaceId={embedWorkspaceId} workspacePath={embedWorkspacePath} />
        }
        if (embedKind === 'video') {
          return <KbVideoEmbedMount workspaceId={embedWorkspaceId} workspacePath={embedWorkspacePath} />
        }
        // ADR-083 Step 6 (EMB-105) — a `![[doc.pdf#page=3]]` that stood
        // alone. `isPromotableBlockEmbedNode` only marks this standalone at
        // all when a page fragment is present, so `page` is always defined
        // here in practice; the check stays explicit rather than asserted,
        // matching every other field this dispatch reads defensively.
        if (embedKind === 'pdf') {
          const pageRaw = props['data-kb-embed-page']
          const page = pageRaw ? Number.parseInt(pageRaw, 10) : undefined
          if (page !== undefined) {
            return (
              <KbPdfPageEmbedMount workspaceId={embedWorkspaceId} workspacePath={embedWorkspacePath} page={page} />
            )
          }
        }
        // EMB-030 — a sized picture that stood alone in its own paragraph
        // (see `isSizableImageEmbedNode`/`promoteStandaloneEmbeds`'s own
        // doc for why an inline-mixed one never reaches this branch at all).
        if (embedKind === 'image') {
          const widthRaw = props['data-kb-embed-width']
          const width = widthRaw ? Number.parseInt(widthRaw, 10) : undefined
          if (width !== undefined) {
            return (
              <KbImageEmbedMount workspaceId={embedWorkspaceId} workspacePath={embedWorkspacePath} width={width} />
            )
          }
        }
      }

      return (
        <EmbedFallback
          target={target}
          // An absent OR unrecognised attribute becomes `indeterminate` —
          // "no verdict", the only honest reading of a state this build does
          // not know about. It is never allowed to reach the `resolved`
          // branch's `verified` badge by default.
          state={asEmbedResolutionState(props['data-kb-embed-state']) ?? 'indeterminate'}
          {...(props['data-kb-embed-path'] !== undefined ? { path: props['data-kb-embed-path'] } : {})}
          {...(props['data-kb-embed-reason'] !== undefined ? { reason: props['data-kb-embed-reason'] } : {})}
          outsideRoot={props['data-kb-embed-outside-root'] !== undefined}
          ambiguous={props['data-kb-embed-ambiguous'] !== undefined}
          {...(props['data-kb-embed-candidates'] !== undefined
            ? { candidates: props['data-kb-embed-candidates'] }
            : {})}
          {...(asPreviewKind(embedKind) !== undefined ? { kind: asPreviewKind(embedKind) } : {})}
          hasPage={props['data-kb-embed-page'] !== undefined}
          {...(props['data-kb-embed-link-reason'] !== undefined
            ? { inlineReason: props['data-kb-embed-link-reason'] }
            : {})}
          {...(props['data-kb-block'] !== undefined ? { block: props['data-kb-block'] } : {})}
        >
          {children}
        </EmbedFallback>
      )
    }

    const resolution: KbLinkResolution = ctx.resolveWikilink
      ? ctx.resolveWikilink(target, heading)
      : { state: 'unknown' }

    if (resolution.state === 'unresolved') {
      return (
        <UnresolvedLink detail={`no note in this collection matches "${target}"`}>{children}</UnresolvedLink>
      )
    }

    const path = resolution.path ?? target
    return (
      <CollectionLink
        path={path}
        heading={heading}
        kind="wikilink"
        target={target}
        // `unknown` is drawn differently from `resolved` — the graph has not
        // loaded, so nobody has checked this target either way.
        verified={resolution.state === 'resolved'}
      >
        {children}
      </CollectionLink>
    )
  }

  const raw = href ?? ''

  // In-document heading link.
  if (raw.startsWith('#')) {
    const heading = raw.slice(1)
    return (
      <a
        tabIndex={0}
        href={raw}
        data-testid="markdown-link"
        data-kb-heading-link="true"
        className={LINK_CLASS}
        onClick={(event) => {
          event.preventDefault()
          ctx.onHeadingLink?.(heading)
        }}
      >
        {children}
      </a>
    )
  }

  // Anything carrying its own scheme is not a collection path. A destination
  // naming a video (ADR-083 B11, EMB-075) is recognised right here — before
  // resolveCollectionPath below, and before any graph consultation — and
  // mounts the click-to-play facade; whether its host is currently permitted
  // is decided reactively INSIDE VideoEmbed (A-14), never at this dispatch
  // point. Everything else with its own scheme is handed to the inherited
  // renderer, exactly as before.
  if (raw === '' || hasOwnScheme(raw)) {
    // UAT D-41: a link the author wrote as a LINK (not `![](url)` embed
    // notation, which remarkKbVideoImages tags) still mounts the facade
    // (B11) — but when its host is refused, VideoEmbed degrades it back to
    // the plain link the author wrote instead of a refused-video box.
    if (isVideoEmbedDestination(raw)) {
      return (
        <LazyEmbedMount reservedHeight={360} className="my-[var(--space-2-5)] block">
          <VideoEmbed
            url={raw}
            title={codeText(children) || undefined}
            authoredAsLink={props['data-kb-video-embed'] !== 'true'}
          />
        </LazyEmbedMount>
      )
    }
    return <InheritedLink {...props} />
  }

  const [pathPart, hashPart] = raw.split('#')
  const resolved = resolveCollectionPath(ctx.notePath, pathPart)
  if (resolved === null) {
    return (
      <UnresolvedLink detail={`"${raw}" points outside this collection`}>{children}</UnresolvedLink>
    )
  }

  // A path link's CONTAINMENT is proven — resolveCollectionPath above returned
  // a path inside the collection or refused — so it is drawn as a real link.
  // That is a different claim from "this file exists", which nothing here
  // checks; existence is the link graph's answer and the graph is not consulted
  // for path links.
  return (
    <CollectionLink
      path={resolved}
      {...(hashPart ? { heading: hashPart } : {})}
      kind="path"
      target={resolved}
      verified
    >
      {children}
    </CollectionLink>
  )
}

// ─────────────────────────────────────────────────────────────────────────────
// Divergence 2 — the `code` slot, ADR-083 Step 6 (US-12, EMB-105)
// ─────────────────────────────────────────────────────────────────────────────

/**
 * The KB `code` slot: a fenced ```query block runs a real search
 * (`KbQueryFenceEmbed`) when the open note carries a workspace and
 * collection id in context. Inline code, mermaid and every other language go
 * to the INHERITED `code` renderer unchanged, so mermaid routing and Shiki
 * highlighting cannot drift from stage 1.
 *
 * A `query` fence that CANNOT run still renders its own text through that
 * inherited renderer — but never silently. It carries a one-line statement
 * naming which of the two reasons applies:
 *
 *   - inside a transcluded note (`nestedTransclusion`), nesting a live query
 *     is a deliberate scope exclusion (EMB-060/N1); and
 *   - anywhere else, the host did not supply `workspaceId`/`collectionId`,
 *     which outside a knowledge base is expected and inside one is a bug.
 *
 * Rendering both as a plain code block — which is what this did — makes a
 * context-plumbing regression indistinguishable from an author's deliberate
 * code block: `KnowledgeNoteView` is the only host that supplies those two
 * ids, so a refactor that dropped them would quietly turn every query fence
 * in every note back into static text with nothing on screen to notice.
 *
 * This is divergence (2) of the file header's three — unlike the `a` slot's
 * wikilink/embed vocabulary, this one recognises nothing about NOTATION; it
 * only decides, from context a remark plugin cannot see, whether one
 * specific fence LANGUAGE has a live renderer.
 */
function KnowledgeMarkdownCode(props: { children?: ReactNode; className?: string }) {
  const ctx = useContext(KnowledgeLinkContext)
  const { isBlock, language, text } = classifyFence(props.children, props.className)
  if (isBlock && language === 'query') {
    if (ctx.workspaceId && ctx.collectionId) {
      return <KbQueryFenceEmbed workspaceId={ctx.workspaceId} collectionId={ctx.collectionId} query={text} />
    }
    return (
      <div data-testid="kb-query-fence-inert">
        <InheritedCode {...props} />
        <p
          data-testid="kb-query-fence-inert-reason"
          className="mt-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]"
        >
          {ctx.nestedTransclusion === true
            ? 'This query is shown as text — a query inside a transcluded note is not run. Open the note itself to see its results.'
            : 'This query is shown as text — it can only run inside a knowledge base.'}
        </p>
      </div>
    )
  }
  return <InheritedCode {...props} />
}

// ─────────────────────────────────────────────────────────────────────────────
// The composition
// ─────────────────────────────────────────────────────────────────────────────

// MODULE SCOPE — see the perf note in this file's header (FR-013c). Every entry
// except `a`, `code` and `img` is inherited by reference from stage 1, which
// inherits chat's.
export const knowledgeMarkdownComponents = {
  ...kbMarkdownComponents,
  a: KnowledgeMarkdownLink,
  code: KnowledgeMarkdownCode,
  // UAT D-40 / D-134 / D-101 (fan-out round): the knowledge composition's
  // OWN image slot — chat's MarkdownImage→ChatImage took no width (an inline
  // `![[x|400]]` rendered at container width), laid an intrinsically-sizeless
  // SVG out at 0×0, and downloaded every picture on the page at once.
  // KbMarkdownImage honours the |N hint, bounds the sizeless SVG, and mounts
  // through LazyEmbedMount. Stage 1 (kbMarkdownBase) and chat keep
  // MarkdownImage — the KB divergence is this composition alone.
  img: KbMarkdownImage,
}

/** The parameterless half of the appended remark plugins, module scope.
 *
 *  Stage 1's list (`remarkGfm`, `remarkMath`, `remarkStripPrivateComments`) is
 *  SPREAD IN, not restated — `%%…%%` stripping has one implementation, because
 *  a transform that HIDES text is the last thing that should exist twice.
 *
 *  Order is deliberate:
 *   • frontmatter first, while node positions still describe the original
 *     source — it is the only plugin here that reads them;
 *   • comment stripping next, so a wikilink or highlight inside `%%…%%` never
 *     becomes a rendered element;
 *   • highlights before wikilinks (appended at render time), so `==[[Note]]==`
 *     yields a highlighted, working link rather than stray `==` text;
 *   • the video-image rewrite last, so it runs on the note's OWN `![]()`
 *     syntax only, well before wikilinks (appended at render time, after this
 *     whole list) ever expand `![[...]]` into an `image`/`link` node of its
 *     own — see `remarkKbVideoImages`'s own doc for why that ordering matters. */
export const KB_BASE_REMARK_PLUGINS = [
  remarkKbFrontmatter,
  ...KB_REMARK_PLUGINS,
  remarkKbCallouts,
  remarkKbHighlights,
  remarkKbVideoImages,
]

export { KB_REHYPE_PLUGINS }

export interface KnowledgeBaseMarkdownProps extends KnowledgeLinkContextValue, KbWikilinkOptions {
  content: string
}

/**
 * The knowledge-base reading view: chat's markdown pipeline, composed once more
 * with a KB link slot and the appended KB remark plugins.
 *
 * The plugin ARRAY is memoized on `resolveEmbedUrl` rather than being a module
 * constant, because the wikilink plugin needs per-collection data. That is a
 * different constraint from FR-013c, which is about the COMPONENTS map:
 * react-markdown keys components by object reference (a fresh map remounts
 * every element), while plugins are re-run on every render regardless. Callers
 * should still pass a stable `resolveEmbedUrl`.
 */
export function KnowledgeBaseMarkdown({
  content,
  resolveEmbedUrl,
  ...link
}: KnowledgeBaseMarkdownProps) {
  const remarkPlugins = useMemo(
    () =>
      [
        ...KB_BASE_REMARK_PLUGINS,
        [remarkKbWikilinks, { resolveEmbedUrl }],
        // Runs AFTER remarkKbWikilinks — it reads the data-kb-embed-* shape
        // that plugin just wrote (ADR-083 Step 2/3 block promotion).
        remarkKbPromoteBlockEmbeds,
      ] as RemarkPlugins,
    [resolveEmbedUrl],
  )
  const linkValue = useMemo<KnowledgeLinkContextValue>(
    () => ({
      notePath: link.notePath,
      resolveWikilink: link.resolveWikilink,
      onNavigate: link.onNavigate,
      onHeadingLink: link.onHeadingLink,
      linkHref: link.linkHref,
      workspaceId: link.workspaceId,
      collectionId: link.collectionId,
      nestedTransclusion: link.nestedTransclusion,
    }),
    [
      link.notePath,
      link.resolveWikilink,
      link.onNavigate,
      link.onHeadingLink,
      link.linkHref,
      link.workspaceId,
      link.collectionId,
      link.nestedTransclusion,
    ],
  )

  return (
    <KnowledgeLinkProvider value={linkValue}>
      <ReactMarkdown
        remarkPlugins={remarkPlugins}
        rehypePlugins={KB_REHYPE_PLUGINS}
        components={knowledgeMarkdownComponents}
      >
        {content}
      </ReactMarkdown>
    </KnowledgeLinkProvider>
  )
}
