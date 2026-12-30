import { expectTypeOf, it } from 'vitest'
import type { LiveStatus, VisualState } from './browserLiveViewModel'

// BrowserStatusFrame defines the four server states; connection attempts and
// drops also need local status. Neither state set describes who is driving.
it('allows lifecycle and connection states without retired ownership states', () => {
  expectTypeOf<LiveStatus>().toEqualTypeOf<
    'attached' | 'idle' | 'detached' | 'error' | 'connecting' | 'disconnected'
  >()
})

it('keeps agent activity, annotation, error and idle without a driver visual state', () => {
  expectTypeOf<VisualState>().toEqualTypeOf<'agent-working' | 'annotating' | 'error' | 'idle'>()
})
