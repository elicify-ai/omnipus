import { fetchSessions } from '@/lib/api'

/**
 * The ONE query definition for the chat list every screen shares (sidebar,
 * Omnipus chat, unsent messages, restart notice). The list is read page by
 * page and the server lists and sorts every chat again for each page, so the
 * pages are large, and a replaced or abandoned read stops asking for more.
 */
export const sessionsQueryOptions = {
  queryKey: ['sessions'],
  queryFn: ({ signal }: { signal: AbortSignal }) => fetchSessions(undefined, undefined, { signal, limit: 200 }),
  staleTime: 15_000,
}
