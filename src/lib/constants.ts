// Shared constants and utilities used across multiple components

function randomIdBytes(): Uint8Array | undefined {
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    return crypto.getRandomValues(new Uint8Array(16))
  }
  return undefined
}

function hexBytes(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

/** Generate an unguessable ID from a CSPRNG: crypto.randomUUID() where
 *  available, else crypto.getRandomValues() (128-bit — it is not gated to
 *  secure contexts, so it covers plain HTTP). These ids serve as unguessable
 *  storage/URL keys for uploads, so there is deliberately no predictable
 *  fallback: with no secure source, generateId() throws. */
export function generateId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  const bytes = randomIdBytes()
  if (bytes) return `${Date.now().toString(36)}-${hexBytes(bytes)}`
  throw new Error('generateId: no secure random source available (crypto.randomUUID / crypto.getRandomValues)')
}

/** A version 4 UUID from the source that also works on plain HTTP. */
export function generateUuidV4(): string {
  const bytes = randomIdBytes()
  if (!bytes) throw new Error('generateUuidV4: no secure random source available (crypto.getRandomValues)')
  bytes[6] = (bytes[6] & 0x0f) | 0x40 // Version 4.
  bytes[8] = (bytes[8] & 0x3f) | 0x80 // RFC UUID variant (binary 10).
  const hex = hexBytes(bytes)
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

/** Hint text for API key input fields, keyed by canonical CatalogProvider id
 *  (the `id` of GET /providers/catalog entries, ADR-067 schema 2.0.0). */
export const PROVIDER_HINTS: Record<string, string> = {
  anthropic: 'Starts with sk-ant-...',
  openai: 'Starts with sk-...',
  groq: 'Starts with gsk_...',
  openrouter: 'Starts with sk-or-v1-...',
}
