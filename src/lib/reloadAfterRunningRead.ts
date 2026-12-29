import type { QueryClient, QueryFilters } from '@tanstack/react-query'

const waiting = new WeakMap<QueryClient, Set<string>>()

/**
 * Reads the matching lists again after something changed on the server. A read
 * that is already running may have been answered before the change, and it
 * would mark the list as fresh when it ends. It is not cancelled, because with
 * changes in quick succession it would never finish: it ends, and then that
 * list is read exactly once more, however many changes came meanwhile.
 */
export function reloadAfterRunningRead(client: QueryClient, filters: QueryFilters): void {
  const cache = client.getQueryCache()
  const waitingHere = waiting.get(client) ?? new Set<string>()
  waiting.set(client, waitingHere)
  for (const query of cache.findAll(filters)) {
    const reload = () => {
      void client.invalidateQueries({ queryKey: query.queryKey, exact: true }, { cancelRefetch: false })
    }
    if (query.state.fetchStatus !== 'fetching') {
      reload()
      continue
    }
    if (waitingHere.has(query.queryHash)) continue
    waitingHere.add(query.queryHash)
    const stopWaiting = cache.subscribe(() => {
      const removed = cache.get(query.queryHash) !== query
      if (!removed && query.state.fetchStatus === 'fetching') return
      stopWaiting()
      waitingHere.delete(query.queryHash)
      // After the query has finished settling, not from inside its own update.
      if (!removed) queueMicrotask(reload)
    })
  }
}
