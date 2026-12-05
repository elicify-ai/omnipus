// #1492 — the model picker's screen-reader description promises a feature a
// constrained picker does not offer. The description always reads "…or type a
// custom model slug and choose "Use your-slug" to save the exact value.",
// but the free-text row that sentence describes is suppressed whenever
// `constrainToCatalog` is set (the agent editor, the default-model card, the
// memory section, the remove-provider dialog all set it). Screen-reader users
// are told about an option that does not exist there.
//
// Oracle: issue #1492 "Expected: Drop the 'type a custom model slug …'
// sentence from the description when the picker is constrained to the
// catalog." The sentence fragments below are quoted from the issue. The
// unconstrained case guards the overcorrection: there the sentence must stay,
// because the "Use …" row really exists (model-selector.tsx renders it when
// !constrainToCatalog — read only to know the feature is real, never to
// derive the expectation).
// Real: ModelSelector with the same inline-popover stub the existing
// model-selector.test.tsx uses (cmdk needs ResizeObserver/scrollIntoView in
// jsdom; the Radix portal is stubbed so content renders on mount).
import { describe, expect, it, vi, beforeAll } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import * as React from 'react'
import { ModelSelector } from './model-selector'

beforeAll(() => {
  if (typeof window !== 'undefined' && !window.ResizeObserver) {
    window.ResizeObserver = class ResizeObserver {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {}
  }
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.hasAttribute('cmdk-list') ? 300 : 0
    },
  })
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
    configurable: true,
    get(this: HTMLElement) {
      return this.hasAttribute('cmdk-list') ? 320 : 0
    },
  })
})

vi.mock('@/components/ui/popover', () => {
  return {
    Popover: ({ children }: { children: React.ReactNode }) => React.createElement(React.Fragment, null, children),
    PopoverTrigger: ({ children, asChild }: { children: React.ReactNode; asChild?: boolean }) => {
      if (asChild && React.isValidElement(children)) return children
      return React.createElement('div', null, children)
    },
    PopoverContent: ({ children, ...props }: React.HTMLAttributes<HTMLDivElement>) =>
      React.createElement('div', { ...props, 'data-testid': 'popover-content' }, children),
  }
})

// Same trigger finder as model-selector.test.tsx::triggerButton (lines 47–48).
const triggerButton = () =>
  screen.getAllByRole('combobox').find((el) => el.tagName === 'BUTTON') as HTMLElement

const FLAT_MODELS = ['claude-3-haiku', 'claude-3-sonnet']

/** The sr-only description paragraph, reached the way the component wires it:
 * the picker container inside the popover (aria-label "Select model") carries
 * aria-describedby → the sr-only <p> (model-selector.tsx: "the sr-only <p>
 * below provides the longer description via aria-describedby so the combobox
 * has an accessible name and description"). */
function description(): string {
  const host = document.querySelector<HTMLElement>('[aria-label="Select model"]')
  expect(host, 'the picker renders its labelled container so the description wiring exists').toBeTruthy()
  const describedBy = host?.getAttribute('aria-describedby')
  expect(describedBy, 'the picker container must carry the description association').toBeTruthy()
  const el = document.getElementById(describedBy as string)
  expect(el, 'aria-describedby must point at a rendered element').toBeTruthy()
  return el?.textContent ?? ''
}

describe('#1492: screen-reader description vs constrainToCatalog', () => {
  it('a constrained picker does not promise the custom-slug option', () => {
    render(<ModelSelector models={FLAT_MODELS} value="" onChange={vi.fn()} constrainToCatalog />)
    fireEvent.click(triggerButton())

    const text = description()
    expect(text, 'the description must still describe search and Enter selection').toMatch(/Search or scroll to pick a model from the list/)
    expect(text, '#1492: the custom-slug sentence must be dropped when constrained to the catalog').not.toMatch(/custom model slug/)
    expect(text, '#1492: no "Use your-slug" promise where the row does not exist').not.toMatch(/Use your-slug/)
  })

  it('an unconstrained picker keeps the custom-slug sentence (the row exists there)', () => {
    render(<ModelSelector models={FLAT_MODELS} value="" onChange={vi.fn()} />)
    fireEvent.click(triggerButton())

    expect(description(), 'the escape hatch sentence stays where the "Use …" row is rendered').toMatch(/custom model slug/)
  })
})
