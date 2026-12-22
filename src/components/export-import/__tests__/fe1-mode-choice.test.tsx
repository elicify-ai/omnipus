// The import mode choice (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - spec-b8 screen text: "Add as new" · "Keep what you have and add the
//   bundle's items next to it, with new names." · "Replace" · "Update your
//   items with the bundle's settings and instructions. Notes, files, team
//   members and lists are added to. A skill's files and an MCP server's
//   settings are replaced as a whole." · "Merge" · "Only add what is missing.
//   Nothing you have is changed or removed." · Confirm warning "This
//   overwrites the settings and instructions of {n} items. You can undo the
//   whole import afterwards; items you change after the import are kept."
// - Lead decision (3 Dec): the mode cards are built on the kit's RadioGroup
//   (keyboard and screen readers), Replace pre-chosen for Restore (Q126 B).
import { describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { ModeChoice, MODE_TEXT, overwriteWarningText } from '../ModeChoice'

describe('ModeChoice — three modes on the RadioGroup', () => {
  it('names the group and shows each mode with its spec text; the value is the checked radio', () => {
    render(<ModeChoice value="replace" onChange={vi.fn()} />)
    expect(screen.getByRole('radiogroup', { name: MODE_TEXT.groupLabel })).toBeInTheDocument()
    const radios = screen.getAllByRole('radio')
    expect(radios).toHaveLength(3)
    expect(screen.getByRole('radio', { name: /Add as new/ })).toHaveAttribute('aria-checked', 'false')
    expect(screen.getByRole('radio', { name: /Replace/ })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByRole('radio', { name: /Merge/ })).toHaveAttribute('aria-checked', 'false')
    expect(screen.getByText("Keep what you have and add the bundle's items next to it, with new names.")).toBeInTheDocument()
    expect(
      screen.getByText(
        "Update your items with the bundle's settings and instructions. Notes, team members and lists are added to. Work files are added; one at the same place as yours is overwritten, after a warning. A skill's files and an MCP server's settings are replaced as a whole.",
      ),
    ).toBeInTheDocument()
    expect(screen.getByText('Only add what is missing. Nothing you have is changed or removed.')).toBeInTheDocument()
  })

  it('choosing a mode answers once with its value', () => {
    const onChange = vi.fn()
    render(<ModeChoice value="new" onChange={onChange} />)
    fireEvent.click(screen.getByRole('radio', { name: /Merge/ }))
    expect(onChange).toHaveBeenCalledTimes(1)
    expect(onChange).toHaveBeenCalledWith('merge')
  })

  it('the arrow key moves to the next mode (RadioGroup keyboard model)', () => {
    const onChange = vi.fn()
    render(<ModeChoice value="new" onChange={onChange} />)
    fireEvent.keyDown(screen.getByRole('radio', { name: /Add as new/ }), { key: 'ArrowDown' })
    expect(onChange).toHaveBeenCalledWith('replace')
  })

  it('disabled: every mode is disabled', () => {
    render(<ModeChoice value="new" onChange={vi.fn()} disabled />)
    for (const radio of screen.getAllByRole('radio')) expect(radio).toBeDisabled()
  })
})

describe('The overwrite warning (spec-b8 Confirm warning)', () => {
  it.each([
    [11, 'This overwrites the settings and instructions of 11 items. You can undo the whole import afterwards; items you change after the import are kept.'],
    [1, 'This overwrites the settings and instructions of 1 item. You can undo the whole import afterwards; items you change after the import are kept.'],
  ])('%i items', (n, text) => {
    expect(overwriteWarningText(n)).toBe(text)
  })
})
