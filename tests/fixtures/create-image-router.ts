import type { createHashHistory } from '@tanstack/react-router'

// Keep real hash-link generation while letting chat tests observe navigation.
export function createImageRouterFixture<T>(makeHistory: typeof createHashHistory, navigate: T) {
  return { history: makeHistory(), navigate }
}
