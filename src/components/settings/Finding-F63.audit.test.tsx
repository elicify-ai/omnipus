/**
 * Finding-F63.audit.test.tsx — visual audit part 2, F63 (custom program
 * dialog height and input hints).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F63 (Verified): the custom program dialog is as tall as the
 *     window; Save and Cancel are below the fold, so the form scrolls; the
 *     inputs have no placeholder or hint.
 *   - Observable outcome under test: the dialog stays inside the window with
 *     Save and Cancel visible, and inputs carry a placeholder or a hint.
 *   - omnipus-voice rule 8 (plain, specific — an example is the hint form the
 *     product already uses in Field descriptions) and the spec's control
 *     rules (every control is named by its visible label; number fields state
 *     range and unit).
 *
 * jsdom cannot measure the fold, so the actions contract is the shipped class
 * contract: the scrolling region must not contain the actions, or the actions
 * must carry a sticky-bottom contract — needs visual check in a browser.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ProgramCustomDialog } from './ProgramCustomDialog'

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderDialog() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <ProgramCustomDialog open entry={null} onOpenChange={vi.fn()} />
    </QueryClientProvider>,
  )
}

function hasToken(el: Element, token: string) {
  return Array.from(el.classList).includes(token)
}

/** True when every ancestor between the element and the dialog content that
 *  scrolls also hosts the actions in a sticky-bottom (always-visible) way. */
function actionsEscapeScroll(actions: HTMLElement, dialog: HTMLElement) {
  let el: HTMLElement | null = actions
  const scrollAncestors: HTMLElement[] = []
  while (el && el !== dialog.parentElement) {
    if (hasToken(el, 'overflow-y-auto') || hasToken(el, 'overflow-auto')) scrollAncestors.push(el)
    el = el.parentElement
  }
  if (scrollAncestors.length === 0) return true
  // audit2.txt F63, line 117: neither an inner nor an outer scroller may
  // hide the actions. Each needs its own sticky-bottom actions/wrapper child.
  const sticky = (node: Element | null) =>
    node !== null && hasToken(node, 'sticky') && Array.from(node.classList).some((c) => /^bottom-/.test(c))
  return scrollAncestors.every((scroller) =>
    [actions, actions.parentElement].some((node) =>
      node !== null && node.parentElement === scroller && sticky(node),
    ),
  )
}

afterEach(() => { cleanup(); vi.restoreAllMocks() })

describe('F63 — Save and Cancel stay visible without scrolling the whole dialog', () => {
  it('the actions are not trapped inside the scrolling region (or are pinned sticky-bottom)', async () => {
    renderDialog()
    const dialog = await screen.findByTestId('program-custom-dialog')
    const save = await screen.findByRole('button', { name: 'Create' })
    expect(
      actionsEscapeScroll(save, dialog),
      'F63: audit — the dialog grew to window height and Save/Cancel fell below the fold; the actions must live outside the scrolling region (or be pinned sticky-bottom), never scroll away with the form',
    ).toBe(true)
  })

  it('the dialog keeps a bounded height contract so it can never grow to window height unbounded', () => {
    renderDialog()
    const dialog = screen.getByTestId('program-custom-dialog')
    expect(
      Array.from(dialog.classList).some((c) => /^max-h-/.test(c)),
      'F63: the dialog content must keep a max-height bound',
    ).toBe(true)
  })
})

describe('F63 — every input carries a placeholder or a rendered hint', () => {
  it('each field in the dialog has a non-empty placeholder or a linked, rendered description', async () => {
    renderDialog()
    const dialog = await screen.findByTestId('program-custom-dialog')
    const controls = Array.from(dialog.querySelectorAll('input, textarea')).filter(
      (el) => el.getAttribute('type') !== 'hidden',
    )
    expect(controls.length, 'instrument: the dialog must render its form fields').toBeGreaterThanOrEqual(6)
    const withoutHint = controls.filter((control) => {
      const placeholder = control.getAttribute('placeholder')
      if (placeholder !== null && placeholder.trim() !== '') return false
      const describedBy = control.getAttribute('aria-describedby')
      if (describedBy === null || describedBy.trim() === '') return true
      return describedBy
        .split(/\s+/)
        .every((id) => {
          const node = document.getElementById(id)
          return node === null || (node.textContent ?? '').trim() === ''
        })
    })
    expect(
      withoutHint.map((el) => el.getAttribute('data-testid') ?? el.id),
      'F63: audit — the inputs have no placeholder or hint; every field must carry a placeholder or a rendered, linked hint in plain words',
    ).toEqual([])
  })
})
