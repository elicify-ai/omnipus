// A saved website login: the card keeps the site and the login's name and
// does not show the id under which the program stores it (#2306).
import { beforeEach, describe, expect, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import type { SecretRequestFrame } from '@/lib/api/generated/asyncapi-types'
import { useSecretRequestStore } from '@/store/secretRequests'
import { useSessionStore } from '@/store/session'
import { SecretRequestThreadTail } from './SecretRequestCard'

const SESSION = 'main-mia'

function savedCard(recipient: SecretRequestFrame['recipient'], reference: string) {
  act(() => {
    useSessionStore.setState({ activeSessionId: SESSION })
    useSecretRequestStore.getState().upsertFromFrame({
      type: 'secret_request', request_id: 'req-1', session_id: SESSION,
      acting_agent_id: 'mia', acting_agent_name: 'Mia', purpose: 'Sign in to the shop',
      owner: { workspace_id: 'ws-office', agent_id: 'mia' }, recipient,
      fields: [{ key: 'password', label: 'Password' }],
    })
    useSecretRequestStore.getState().applyState({
      request_id: 'req-1', state: 'submitted', reference_names: [reference], updated_at: '2026-12-26T06:00:00Z',
    })
  })
  render(<SecretRequestThreadTail />)
}

describe('SecretRequestCard — a saved website login', () => {
  beforeEach(() => act(() => useSecretRequestStore.getState().reset()))

  it('says Saved, keeps site and name, and shows no stored id', () => {
    savedCard(
      { kind: 'website_login', lines: ['Site: https://shop.example', 'Agent: Mia, workspace Office', 'Name: Main account'] },
      'website_login_3f9a1c2b7d10.v1',
    )
    expect(screen.getByTestId('secret-request-result').textContent).toBe('Saved')
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent('Site: https://shop.example')
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent('Name: Main account')
    expect(document.body.textContent).not.toContain('website_login_3f9a1c2b7d10')
  })

  it('still names the reference for the other kinds', () => {
    savedCard({ kind: 'agent_private', lines: ['Office · Mia · WEATHER_TOKEN'] }, 'priv_office_mia_WEATHER_TOKEN.v1')
    expect(screen.getByTestId('secret-request-result').textContent).toBe('Saved · stored as priv_office_mia_WEATHER_TOKEN.v1')
  })
})
