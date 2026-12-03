/**
 * #2068 (visual audit F79): Calendar Week view header.
 *
 *  1. At 1280 "MON 11/30" broke onto two lines while the six other day headers
 *     stayed on one: each header wrapped on its own, depending only on how long
 *     its own label happened to be. The fix makes every header pick its layout
 *     from its COLUMN width (a CSS container query on the header cell's inner
 *     box). All Week columns are equally wide, so all seven always pick the
 *     same layout: one line when the column is wide enough for the widest
 *     label, otherwise weekday-over-date for every column.
 *  2. "all-day" was set larger than the hour labels: FullCalendar's axis
 *     cushion inherited the calendar's base size while the hour labels used
 *     the caption token. Both now come from one rule.
 *
 * jsdom applies no stylesheet layout, so these tests read the theme file's
 * rules (parsed by PostCSS, not by regex). The pixel result — seven one-line
 * headers at 1280, seven two-line headers in a narrow panel — is a hands-on
 * UAT row.
 */

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'fs'
import { resolve } from 'path'
import postcss, { type Rule, type AtRule, type Root } from 'postcss'

const cssPath = resolve(process.cwd(), 'src/styles/fullcalendar-theme.css')
const root: Root = postcss.parse(readFileSync(cssPath, 'utf-8'))

const AXIS = '.fc .fc-timegrid-axis-cushion'
const SLOT_LABEL = '.fc .fc-timegrid-slot-label-cushion'
const HEADER_CUSHION = '.fc .fc-col-header-cell-cushion'
const HEADER_INNER = '.fc .fc-col-header-cell .fc-scrollgrid-sync-inner'

/** The parent at-rule of a rule, or null when the rule is top level. */
function parentAtRule(rule: Rule): AtRule | null {
  return rule.parent && rule.parent.type === 'atrule' ? (rule.parent as AtRule) : null
}

/** Last top-level (no media/container) value of `prop` for a selector. */
function topLevelDecl(selector: string, prop: string): string | undefined {
  let value: string | undefined
  root.walkRules((rule) => {
    if (parentAtRule(rule)) return
    if (!rule.selectors.includes(selector)) return
    rule.walkDecls(prop, (decl) => {
      value = decl.value
    })
  })
  return value
}

describe('fullcalendar-theme.css — "all-day" matches the hour labels (#2068 / F79)', () => {
  it('gives the all-day axis label the same type size as the hour labels', () => {
    const slotSize = topLevelDecl(SLOT_LABEL, 'font-size')
    const axisSize = topLevelDecl(AXIS, 'font-size')
    expect(slotSize).toBe('var(--type-caption-size)')
    expect(axisSize).toBe(slotSize)
  })

  it('gives the all-day axis label the same colour and weight as the hour labels', () => {
    expect(topLevelDecl(AXIS, 'color')).toBe(topLevelDecl(SLOT_LABEL, 'color'))
    expect(topLevelDecl(AXIS, 'font-weight')).toBe(topLevelDecl(SLOT_LABEL, 'font-weight'))
  })
})

describe('fullcalendar-theme.css — day headers lay out the same way (#2068 / F79)', () => {
  it('makes each header cell\'s inner box a named inline-size container', () => {
    expect(topLevelDecl(HEADER_INNER, 'container-type')).toBe('inline-size')
    expect(topLevelDecl(HEADER_INNER, 'container-name')).toBe('fc-day-header')
  })

  it('stacks weekday over date by default (narrow columns), for every header alike', () => {
    // min-content breaks at every space, so ALL labels wrap the same way
    // ("MON" / "11/30") instead of only the longest one.
    expect(topLevelDecl(HEADER_CUSHION, 'width')).toBe('min-content')
  })

  it('switches to one unbroken line when the column is wide enough', () => {
    const queries: AtRule[] = []
    root.walkAtRules('container', (at) => {
      if (at.params.startsWith('fc-day-header')) queries.push(at)
    })
    expect(queries).toHaveLength(1)
    const query = queries[0]
    expect(query.params).toMatch(/^fc-day-header \(min-width: [0-9.]+em\)$/)

    let width: string | undefined
    let whiteSpace: string | undefined
    query.walkRules((rule) => {
      if (!rule.selectors.includes(HEADER_CUSHION)) return
      rule.walkDecls('width', (d) => {
        width = d.value
      })
      rule.walkDecls('white-space', (d) => {
        whiteSpace = d.value
      })
    })
    expect(whiteSpace).toBe('nowrap')
    expect(width).toBe('auto')
  })
})
