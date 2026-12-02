// HTTP-edge inputs for Settings FR-070/075. Generated S1 contract, not UI output.
// Connected preset + disconnected preset + connected custom exercise every row action.
import type { ProgramList } from '../../src/lib/api/generated/openapi-types'

export const programsR63: ProgramList = {
  revision: '6'.repeat(64),
  web_chat_allowed: true, // S1 FR-009 fresh-install default
  entries: [
    { id: 'github', kind: 'preset', display_name: 'GitHub', program_words: ['gh', 'git'],
      token_variables: ['GH_TOKEN'], network_sites: ['api.github.com'], enabled_agent_ids: [], revision: 0,
      connection: { state: 'connected', generation: 1, account_label: 'octocat' } },
    { id: 'fly', kind: 'preset', display_name: 'Fly', program_words: ['fly', 'flyctl'],
      token_variables: ['FLY_API_TOKEN'], network_sites: ['api.machines.dev'], enabled_agent_ids: [], revision: 0,
      connection: { state: 'not_connected', generation: 0 } },
    { id: 'acme', kind: 'custom', display_name: 'Acme', program_words: ['acme'],
      token_variables: ['ACME_TOKEN'], network_sites: ['api.acme.example'], enabled_agent_ids: [], revision: 1,
      connection: { state: 'connected', generation: 1, account_label: 'Acme tester' } },
  ],
}
