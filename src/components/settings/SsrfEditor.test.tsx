import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { SsrfEditor } from './SsrfEditor'

describe('SsrfEditor', () => {
  it('says what allowing this computer opens, before the buttons that allow it', () => {
    render(
      <SsrfEditor
        list={[]}
        activePreset={0}
        advancedOpen={false}
        onAdvancedToggle={() => {}}
        onPresetClick={() => {}}
        advancedErrors={{}}
        onDeleteAdvanced={() => {}}
        newSsrfEntry=""
        onNewSsrfEntryChange={() => {}}
        onAddSsrfEntry={() => {}}
        ssrfAddError={null}
      />,
    )

    const text = screen.getByText(
      'Allowing 127.0.0.1, ::1 or localhost, also with one of the two loopback buttons below, lets agents open every port on this computer, including Omnipus itself.',
    )
    const buttons = screen.getAllByRole('button', { name: /loopback/i })
    expect(buttons).toHaveLength(2)
    for (const button of buttons) {
      expect(text.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    }
  })
})
