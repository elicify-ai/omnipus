// FR-040: when an environment variable sets the shell workspace limit, the
// two options are locked and one line under them names the variable, as Log
// level does in Gateway. Real section; HTTP edge only.
import { afterEach, expect, it, vi } from 'vitest'
import { cleanup, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

const VARIABLE = 'OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE'
const LINE = `Set by the ${VARIABLE} environment variable, which outranks this setting. To change it, change or remove ${VARIABLE} and restart Omnipus.`
const LIMIT_ON = 'Shell workspace limit: Confined to the working folder'
const LIMIT_OFF = 'Shell workspace limit: Any path on this machine'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

async function openSandbox(setByEnvironment: boolean, inForce = true) {
  const t = transportG1()
  t.defaults['/security/sandbox-config'] = {
    ...(t.defaults['/security/sandbox-config'] as object),
    workspace_path_guard: inForce, workspace_path_guard_env_override: setByEnvironment,
  }
  sectionG1('sandbox')
  await screen.findByRole('radio', { name: LIMIT_ON })
  return t
}

it('set by the environment variable: both options are locked, the one in force stays chosen, and a line under them says why', async () => {
  const t = await openSandbox(true)
  const on = screen.getByRole('radio', { name: LIMIT_ON })
  const off = screen.getByRole('radio', { name: LIMIT_OFF })
  expect(on).toBeChecked()
  expect.soft(on).toBeDisabled()
  expect.soft(off).toBeDisabled()
  const line = screen.queryByText((_text, node) => node?.tagName === 'P' && node.textContent === LINE)
  expect.soft(line, 'the line names the variable and the way to change it').not.toBeNull()
  if (line) {
    expect(off.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING, 'the line is under the options').toBeTruthy()
    expect(screen.getByRole('radiogroup', { name: 'Shell workspace limit' }), 'a screen reader hears the reason with the group').toHaveAccessibleDescription(LINE)
  }
  // Only this setting is locked.
  expect(screen.getByRole('radio', { name: 'Sandbox mode: Permissive' })).toBeEnabled()

  await userEvent.click(off)
  expect(on).toBeChecked()
  expect(screen.queryByTestId('settings-save-bar')).toBeNull()
  expect(t.writes()).toEqual([])
})

it('not set by the environment variable: the options can be chosen and the line is not there', async () => {
  await openSandbox(false)
  const off = screen.getByRole('radio', { name: LIMIT_OFF })
  expect(off).toBeEnabled()
  expect(within(screen.getByTestId('workspace-limit-section')).queryByText(new RegExp(VARIABLE))).toBeNull()
  await userEvent.click(off)
  expect(off).toBeChecked()
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
})

it('set to off by the environment variable: "Any path on this machine" is the locked choice', async () => {
  const t = await openSandbox(true, false)
  const on = screen.getByRole('radio', { name: LIMIT_ON })
  const off = screen.getByRole('radio', { name: LIMIT_OFF })
  expect(off).toBeChecked()
  expect(on).not.toBeChecked()
  expect(on).toBeDisabled()
  expect(off).toBeDisabled()
  await userEvent.click(on)
  expect(off).toBeChecked()
  expect(screen.queryByTestId('settings-save-bar')).toBeNull()
  expect(t.writes()).toEqual([])
})
