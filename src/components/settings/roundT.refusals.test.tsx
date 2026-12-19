// T-05 / V-3 / U10-F5/F6: one live owner, gone when its entry is corrected.
// Real editor, section Save/outcomes, password prompt and HTTP adapters.
import { expect, it } from 'vitest'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ErrorResponse, ThirdPartyAgentSettings } from '@/lib/api/generated/openapi-types'
import { jsonG1, thirdPartyG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const MISSING = '/srv/r52/does-not-exist/codex'
// Declared HTTP cause: contract ErrorResponse (not_found); V-3 requires
// verbatim preservation exactly once, not a client-invented replacement.
const PATH_ERROR = 'The program path for Codex was not saved: nothing exists at that path.'
const FOLDER = '/srv/r52/refused-folder'
const FOLDER_ERROR = 'The selected folder is reserved for document preview programs.'

it('T-05 Third-party: one alert owns the nonexistent Codex path refusal and correction removes it', async () => {
  const t = transportG1()
  const path = '/settings/third-party-agents'
  const refusal: ErrorResponse = {
    error: PATH_ERROR, code: 'cli_path_invalid', field: 'clis.codex.path',
    details: { cli: 'codex', check: 'not_found' },
  }
  t.on('PUT', path, () => jsonG1(refusal, 400))
  open('third-party-agents')
  const input = await screen.findByRole('textbox', { name: 'Codex program path' })
  expect(input).toHaveValue(thirdPartyG1.clis.codex.path)
  fireEvent.change(input, { target: { value: MISSING } })
  expect(t.writes(path), 'T-05: invalid program is only a draft before Save').toEqual([])
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => {
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 change could not be saved')
  })
  const expected: ThirdPartyAgentSettings = { clis: {
    'claude-code': { path: thirdPartyG1.clis['claude-code'].path, preset_args: thirdPartyG1.clis['claude-code'].preset_args },
    codex: { path: MISSING, preset_args: thirdPartyG1.clis.codex.preset_args },
    opencode: { path: thirdPartyG1.clis.opencode.path, preset_args: thirdPartyG1.clis.opencode.preset_args },
  } }
  expect(t.writes(path).map(call => call.body), 'FR-022: actual PUT contains all three rows exactly once').toEqual([expected])
  expect(input).toHaveValue(MISSING)
  expect(input).toHaveFocus()
  expect.soft(screen.getAllByRole('alert'), 'T-05/U10-F5: field and section must not both announce one refusal').toHaveLength(1)
  expect.soft(screen.getAllByText(PATH_ERROR, { exact: true }), 'T-05: preserve the exact server sentence once').toHaveLength(1)
  fireEvent.change(input, { target: { value: thirdPartyG1.clis.codex.path } })
  await waitFor(() => expect(screen.queryByTestId('settings-save-bar')).toBeNull())
  expect(input).not.toHaveAttribute('aria-invalid', 'true')
  expect.soft(screen.queryAllByRole('alert'), 'T-05/U10-F6: correction clears the refusal everywhere, without another Save').toEqual([])
  expect.soft(screen.queryAllByText(PATH_ERROR, { exact: true }), 'T-05: no stale section-level copy after correction').toEqual([])
  expect(t.writes(path).map(call => call.body)).toEqual([expected])
  expect(t.writes('/system/cli-validate'), 'no external program is checked or run').toEqual([])
})

it('T-05 Sandbox twin: refused Allowed folder has one alert and correcting its recovered Add box clears it', async () => {
  const t = transportG1()
  const path = '/security/sandbox-config'
  t.on('PUT', path, () => jsonG1({ error: `allowed_paths[0]: ${FOLDER_ERROR}` } satisfies ErrorResponse, 400))
  open('sandbox')
  const input = await screen.findByRole('textbox', { name: 'New allowed path' })
  fireEvent.change(input, { target: { value: FOLDER } })
  await userEvent.click(screen.getByRole('button', { name: 'Add path' }))
  expect(screen.getByRole('button', { name: `Delete path ${FOLDER}` })).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await waitFor(() => {
    expect(input).toHaveValue(FOLDER)
    expect(screen.queryByRole('button', { name: `Delete path ${FOLDER}` })).toBeNull()
    expect(screen.queryByTestId('settings-save-bar')).toBeNull()
  })
  const alerts = screen.getAllByRole('alert')
  expect(alerts, 'T-05 positive twin: actual list refusal owns one live region').toHaveLength(1)
  expect(alerts[0]).toHaveTextContent(FOLDER_ERROR)
  fireEvent.change(input, { target: { value: '' } })
  expect(screen.queryAllByRole('alert'), 'T-05 positive twin: cleared recovered entry clears the live error').toEqual([])
  expect(screen.queryAllByText(FOLDER_ERROR, { exact: false })).toEqual([])
  expect(t.writes(path).map(call => call.body)).toEqual([{ allowed_paths: [FOLDER] }])
  expect(t.writes('/auth/reauth')).toHaveLength(1)
})
