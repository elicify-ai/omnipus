// The Replace overwrite warning (FE1, epic #1094 landing 1).
//
// Oracles (expected values come from these, never from the code):
// - Founder Q3 B on #2091, "overwrite, but warn" (decisions/2026-12-03-ca-1094-b3-b5-rulings.md,
//   07:12Z entry): Replace overwrites work files at the same path, after a warning in the
//   review step that names the files.
// - Wireframe v2.6 "Review step: overwrite warning", approved by the founder 4 Dec 09:49Z:
//   title "14 work files will be overwritten"; text "Replace puts the file's copies in place
//   of these files in Research's work files: notes/plan.md, data/leads.csv,
//   reports/q3-summary.pdf and 11 more. Undo this import brings your old copies back for
//   7 days."; "Show all 14 files" opens the full list.
// - CA ruling 68 (2) and v2.6: the server lists at most 50 names plus the full number; with
//   more, the button says "Show the first 50 files" and the list ends "and 180 more"; the
//   title always gives the full number ("230 work files will be overwritten").
// - CA ruling 66: PackageItemRow.overwrites (at most 50, sorted) and overwrite_count (the
//   full number, set whenever overwrites is set).
// Singular forms (1 file) and the 2- and 3-name joins are FE1's reading of the same
// sentence for those counts; they are pinned so a change is a visible decision.
import { describe, expect, it } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import type { components } from '@/lib/api/generated/openapi-types'
import { OverwriteWarnings } from '../OverwriteWarnings'
import { moreFilesText, overwriteCount, overwriteText, overwriteTitle, showFilesLabel } from '../overwriteWarningText'

type PackageItemRow = components['schemas']['PackageItemRow']

const FOURTEEN = [
  'notes/plan.md',
  'data/leads.csv',
  'reports/q3-summary.pdf',
  ...Array.from({ length: 11 }, (_, i) => `notes/n${String(i + 1).padStart(2, '0')}.md`),
]
const FIFTY = Array.from({ length: 50 }, (_, i) => `f/${String(i + 1).padStart(3, '0')}.txt`)

function row(name: string, action: PackageItemRow['action'], extra: Partial<PackageItemRow> = {}): PackageItemRow {
  return { ref: `workspace:${name}`, kind: 'workspace', kind_label: 'Workspaces', source_id: name, name, action, ...extra }
}

describe('overwrite warning texts (wireframe v2.6, CA ruling 68)', () => {
  it.each([
    [14, '14 work files will be overwritten'],
    [230, '230 work files will be overwritten'],
    [2, '2 work files will be overwritten'],
    [1, '1 work file will be overwritten'],
  ])('title for %i', (count, title) => {
    expect(overwriteTitle(count)).toBe(title)
  })

  it('the approved v2.6 text: three names, "and 11 more", the way back', () => {
    expect(overwriteText('Research', FOURTEEN, 14)).toBe(
      "Replace puts the file's copies in place of these files in Research's work files: notes/plan.md, data/leads.csv, reports/q3-summary.pdf and 11 more. Undo this import brings your old copies back for 7 days.",
    )
  })

  it('above 50: the first three names and the rest counted from the full number (230 - 3)', () => {
    expect(overwriteText('Research', FIFTY, 230)).toBe(
      "Replace puts the file's copies in place of these files in Research's work files: f/001.txt, f/002.txt, f/003.txt and 227 more. Undo this import brings your old copies back for 7 days.",
    )
  })

  it.each([
    [['a.md', 'b.md', 'c.md'], 3, 'a.md, b.md and c.md'],
    [['a.md', 'b.md'], 2, 'a.md and b.md'],
  ])('%j names, no "more"', (names, count, list) => {
    expect(overwriteText('Research', names, count)).toBe(
      `Replace puts the file's copies in place of these files in Research's work files: ${list}. Undo this import brings your old copies back for 7 days.`,
    )
  })

  it('one file: singular', () => {
    expect(overwriteText('Research', ['notes/plan.md'], 1)).toBe(
      "Replace puts the file's copy in place of this file in Research's work files: notes/plan.md. Undo this import brings your old copy back for 7 days.",
    )
  })

  it.each([
    [14, 14, 'Show all 14 files'],
    [50, 50, 'Show all 50 files'],
    [230, 50, 'Show the first 50 files'],
    [51, 50, 'Show the first 50 files'],
  ])('button for %i files with %i listed', (count, listed, label) => {
    expect(showFilesLabel(count, listed)).toBe(label)
  })

  it.each([
    [180, 'and 180 more'],
    [1, 'and 1 more'],
  ])('list end for %i more', (more, text) => {
    expect(moreFilesText(more)).toBe(text)
  })

  it('the full number never reads below the names listed (a missing or short count)', () => {
    expect(overwriteCount(FOURTEEN, 14)).toBe(14)
    expect(overwriteCount(FIFTY, 230)).toBe(230)
    expect(overwriteCount(FOURTEEN, undefined)).toBe(14)
    expect(overwriteCount(FOURTEEN, 2)).toBe(14)
    expect(overwriteCount([], undefined)).toBe(0)
  })
})

describe('<OverwriteWarnings> (one warning per Replace row that overwrites)', () => {
  it('14 files: the title, the v2.6 text, and "Show all 14 files" opening exactly the 14 names', () => {
    render(<OverwriteWarnings rows={[row('Research', 'replace', { target_name: 'Research', overwrites: FOURTEEN, overwrite_count: 14 })]} />)
    const alerts = screen.getAllByRole('alert')
    expect(alerts).toHaveLength(1)
    const box = alerts[0] as HTMLElement
    expect(within(box).getByText('14 work files will be overwritten')).toBeInTheDocument()
    expect(within(box).getByText(overwriteTextOracle14)).toBeInTheDocument()
    const show = within(box).getByRole('button', { name: 'Show all 14 files' })
    expect(show).toHaveAttribute('aria-expanded', 'false')
    expect(within(box).queryByRole('list')).toBeNull()
    fireEvent.click(show)
    expect(show).toHaveAttribute('aria-expanded', 'true')
    const items = within(within(box).getByRole('list')).getAllByRole('listitem').map((li) => li.textContent)
    expect(items).toEqual(FOURTEEN)
  })

  it('230 files, 50 listed: the full number in the title, "Show the first 50 files", the list ends "and 180 more"', () => {
    render(<OverwriteWarnings rows={[row('Research', 'replace', { target_name: 'Research', overwrites: FIFTY, overwrite_count: 230 })]} />)
    expect(screen.getByText('230 work files will be overwritten')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Show the first 50 files' }))
    const items = within(screen.getByRole('list')).getAllByRole('listitem').map((li) => li.textContent)
    expect(items).toEqual([...FIFTY, 'and 180 more'])
  })

  it('three files or fewer: every name is already in the text, so there is no button', () => {
    render(<OverwriteWarnings rows={[row('Research', 'replace', { overwrites: ['a.md', 'b.md', 'c.md'], overwrite_count: 3 })]} />)
    expect(screen.getByText('3 work files will be overwritten')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('names the person\'s own item (target_name) when the bundle\'s name differs', () => {
    render(<OverwriteWarnings rows={[row('Research', 'replace', { target_name: 'Research team', overwrites: ['a.md'], overwrite_count: 1 })]} />)
    expect(
      screen.getByText("Replace puts the file's copy in place of this file in Research team's work files: a.md. Undo this import brings your old copy back for 7 days."),
    ).toBeInTheDocument()
  })

  it('two Replace rows with overwrites: two warnings, each naming its own item', () => {
    render(
      <OverwriteWarnings
        rows={[
          row('Research', 'replace', { overwrites: ['a.md', 'b.md'], overwrite_count: 2 }),
          row('Sales', 'replace', { overwrites: ['x.md'], overwrite_count: 1 }),
        ]}
      />,
    )
    const alerts = screen.getAllByRole('alert')
    expect(alerts).toHaveLength(2)
    expect(within(alerts[0] as HTMLElement).getByText(/in Research's work files: a\.md and b\.md\./)).toBeInTheDocument()
    expect(within(alerts[1] as HTMLElement).getByText(/in Sales's work files: x\.md\./)).toBeInTheDocument()
  })

  it('nothing for rows that overwrite nothing, or that are not Replace (founder: only Replace overwrites)', () => {
    const { container } = render(
      <OverwriteWarnings
        rows={[
          row('A', 'replace'),
          row('B', 'replace', { overwrites: [], overwrite_count: 0 }),
          row('C', 'merge', { overwrites: ['a.md'], overwrite_count: 1 }),
          row('D', 'add', { overwrites: ['a.md'], overwrite_count: 1 }),
        ]}
      />,
    )
    expect(screen.queryByRole('alert')).toBeNull()
    expect(container).toBeEmptyDOMElement()
  })
})

const overwriteTextOracle14 =
  "Replace puts the file's copies in place of these files in Research's work files: notes/plan.md, data/leads.csv, reports/q3-summary.pdf and 11 more. Undo this import brings your old copies back for 7 days."
