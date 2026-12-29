const MAX_CHARS = 64
const MAX_BYTES = 255

// mountNameFromPath derives the name a mounted folder takes inside work/ from
// the real folder's own name.
//
// It exists so the operator is not asked to invent a second name for a folder
// they just pointed at. The SERVER owns uniqueness and validity and rejects
// anything it will not accept; deriving a suggestion here does not move that
// rule to the client.
//
// The name stays the folder's real one: accents are joined into one character
// (NFC), invisible characters go, and only what cannot be in a name, or would
// hide it, is changed. The server derives the same name in
// pkg/tools/request_mount.go; both follow the examples in
// testdata/mount-names.json.
export function mountNameFromPath(hostPath: string): string {
  // A path that does not start with a slash is a Windows one.
  const segments = hostPath.startsWith('/')
    ? hostPath.split('/')
    : hostPath.replace(/^[A-Za-z]:/, '').split(/[\\/]/)
  const base = segments.filter(Boolean).at(-1) ?? ''
  const name = base
    .replace(/[\p{Cf}\p{Zl}\p{Zp}]/gu, '')
    .normalize('NFC')
    .replace(/[/\\\p{Cc}]/gu, '-')
    .replace(/\.{2,}/g, '.')
    .replace(/^[\p{Zs}.-]+|\p{Zs}+$/gu, '')
  const chars = [...name].slice(0, MAX_CHARS)
  while (new TextEncoder().encode(chars.join('')).length > MAX_BYTES) chars.pop()
  return chars.join('').replace(/\p{Zs}+$/u, '')
}
