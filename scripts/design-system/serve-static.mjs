import { readFile, realpath, stat } from 'node:fs/promises'
import { createServer, STATUS_CODES } from 'node:http'
import { extname, isAbsolute, join, relative, resolve, sep } from 'node:path'
import { pathToFileURL } from 'node:url'

const types = new Map(Object.entries({
  '.html': 'text/html', '.htm': 'text/html', '.css': 'text/css', '.js': 'text/javascript',
  '.mjs': 'text/javascript', '.json': 'application/json', '.map': 'application/json',
  '.svg': 'image/svg+xml', '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg',
  '.gif': 'image/gif', '.webp': 'image/webp', '.avif': 'image/avif', '.ico': 'image/vnd.microsoft.icon',
  '.woff': 'font/woff', '.woff2': 'font/woff2', '.ttf': 'font/ttf', '.otf': 'font/otf',
  '.wasm': 'application/wasm', '.txt': 'text/plain', '.pdf': 'application/pdf',
}))

function within(root, path) {
  const rel = relative(root, path)
  return !isAbsolute(rel) && rel !== '..' && !rel.startsWith(`..${sep}`)
}

// Only the immutable build tree is served, including when a path names a symlink.
async function lookup(root, path) {
  if (!within(root, path)) return null
  try {
    const resolved = await realpath(path)
    if (!within(root, resolved)) return null
    return { path: resolved, info: await stat(resolved) }
  } catch (error) {
    if (['ENOENT', 'ENOTDIR', 'ELOOP'].includes(error.code)) return null
    throw error
  }
}

function reject(req, res, status) {
  res.writeHead(status, { 'Content-Type': 'text/plain; charset=utf-8' })
  res.end(req.method === 'HEAD' ? undefined : STATUS_CODES[status])
}

async function serve(root, req, res) {
  if (req.method !== 'GET' && req.method !== 'HEAD') return reject(req, res, 501)
  const queryAt = req.url.indexOf('?')
  const encoded = queryAt < 0 ? req.url : req.url.slice(0, queryAt)
  const query = queryAt < 0 ? '' : req.url.slice(queryAt)
  let pathname
  try {
    pathname = decodeURIComponent(encoded)
  } catch {
    return reject(req, res, 400)
  }
  if (!pathname.startsWith('/') || pathname.startsWith('//') || /[\0\\]/.test(pathname)) return reject(req, res, 400)
  let entry = await lookup(root, resolve(root, `.${pathname}`))
  if (entry?.info.isDirectory()) {
    if (!encoded.endsWith('/')) {
      res.writeHead(301, { Location: `${encoded}/${query}`, 'Content-Length': 0 }).end()
      return
    }
    const directory = entry.path
    entry = await lookup(root, join(directory, 'index.html')) ?? await lookup(root, join(directory, 'index.htm'))
  }
  if (!entry?.info.isFile()) return reject(req, res, 404)

  const since = Date.parse(req.headers['if-modified-since'] ?? '')
  if (req.headers['if-none-match'] === undefined && Math.floor(entry.info.mtimeMs / 1000) * 1000 <= since) {
    res.writeHead(304).end()
    return
  }
  const body = req.method === 'HEAD' ? undefined : await readFile(entry.path)
  res.writeHead(200, {
    'Content-Type': types.get(extname(entry.path).toLowerCase()) ?? 'application/octet-stream',
    'Content-Length': entry.info.size,
    'Last-Modified': entry.info.mtime.toUTCString(),
  }).end(body)
}

export async function createStaticServer(directory) {
  const root = await realpath(directory)
  if (!(await stat(root)).isDirectory()) throw new Error('STORYBOOK_STATIC_DIR must be a directory')
  return createServer((req, res) => {
    serve(root, req, res).catch(error => {
      console.error('Storybook static server:', error)
      reject(req, res, 500)
    })
  })
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const directory = process.env.STORYBOOK_STATIC_DIR
  if (!directory) throw new Error('Set STORYBOOK_STATIC_DIR to the Storybook build directory')
  const server = await createStaticServer(directory)
  server.listen(Number(process.argv[2]), '127.0.0.1')
}
