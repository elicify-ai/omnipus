// The new #1094 screen strings, checked against the omnipus-voice skill by the
// frontend lead (ruling 39, Q4; lead 4 Dec). Each row pins the exact text, so a
// later edit is a deliberate change with its own voice check.
//
// Voice check (omnipus-voice SKILL.md "Hard rules" and "Self-check"):
// - neutral voice outside a chat (rule 1), sentence case, no please/sorry,
//   no exclamation mark, no emoji (rules 9, 11);
// - what happened plus one way forward (rules 2, 7);
// - nothing claimed beyond the evidence (rules 2, 4): the plan only shows that
//   the chosen item is no longer one of the matches, not that it is gone.
import { describe, expect, it } from 'vitest'
import { APPLY_READBACK_TEXT } from '../ImportApplyReadback'
import { TARGET_PICKER_TEXT } from '../TargetPicker'
import { EXPORT_PICK_TEXT, EXPORT_STALE_NOTICE, showMoreText } from '../ExportPickScreen'
import { EXPORT_TREE_TEXT } from '../exportSelection'
import { ITEM_ROWS_TEXT, undoButtonText } from '../itemRowsText'

describe('#1094 new screen strings (omnipus-voice check, 4 Dec)', () => {
  it('the read-back of a lost Import answer', () => {
    expect(APPLY_READBACK_TEXT).toEqual({
      checking: 'Checking whether the import finished…',
      running: 'The import is still running. Check again in a moment.',
      undone: 'This import was undone.',
      checkAgain: 'Check again',
    })
  })

  it('the target picker', () => {
    expect(TARGET_PICKER_TEXT.placeholder).toBe('Choose an item')
    expect(TARGET_PICKER_TEXT.groupLabel('pdf')).toBe('Which pdf to update')
    expect(TARGET_PICKER_TEXT.addAsNew).toBe('Add as new')
    expect(TARGET_PICKER_TEXT.manyMatches(2, 'pdf')).toBe(
      '2 items are called pdf. Choose which one to update, or add this one as new.',
    )
  })

  it('a chosen item the new plan no longer offers: states only what the plan shows (rules 2, 4)', () => {
    expect(TARGET_PICKER_TEXT.reset('pdf')).toBe('The item you chose for pdf no longer matches. Choose again.')
  })
})

// One-screen export and the import without password (steps 3 to 6, 4 Dec).
// The stale notice: the wireframe's proposal "Your items changed. Pick again."
// fails rule 2 (its way forward is wrong: the ticks are kept, so there is
// nothing to pick again; the person checks the choice and presses Export).
describe('#1094 one-screen export and Undo strings (omnipus-voice check, 4 Dec)', () => {
  it('the export pick screen', () => {
    expect(EXPORT_PICK_TEXT).toEqual({
      heading: 'Export',
      intro: 'Pick what goes into one file.',
      loading: 'Loading your items…',
      loadFailed: 'The item list could not be loaded.',
      nothingOwn: 'You have nothing of your own to export yet.',
      preselectGone: 'That item is no longer on this install.',
      searchLabel: 'Search',
      searchPlaceholder: 'Agents, skills, MCP servers, workspaces',
      selectAll: 'Select all',
      selectAllMatches: 'Select all matches',
      expandAll: 'Expand all',
      collapseAll: 'Collapse all',
      sharedNote: 'Skills and MCP servers are also listed under each agent that uses them. Ticking one ticks both.',
      keysNote: 'Stored keys and passwords never go into the file. Text you wrote is copied as written, so a key pasted into it goes too.',
      noMatchHint: 'Check the spelling, or search for part of a name. Skills and MCP servers are listed by name.',
      clearSearch: 'Clear search',
      pickOne: 'Pick at least one item.',
      preparing: 'Preparing the file…',
    })
    expect(EXPORT_TREE_TEXT.noWorkspace).toBe('Not in a workspace')
    // The long-list button says what it does and how much (rule: buttons name
    // their outcome).
    expect(showMoreText(25)).toBe('Show 25 more')
  })

  it('back from Download on plan_stale: what happened and the way forward (rule 2)', () => {
    expect(EXPORT_STALE_NOTICE).toBe('Your items changed since you pressed Export. Check your choice and press Export again.')
  })

  it('the Undo confirm says what happens', () => {
    expect(ITEM_ROWS_TEXT.undoConfirmTitle).toBe('Undo this import?')
    expect(undoButtonText(14)).toBe('Undo 14 items')
    expect(undoButtonText(1)).toBe('Undo 1 item')
  })
})
