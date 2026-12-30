import assert from 'node:assert/strict'
import { once } from 'node:events'
import { mkdir, mkdtemp, symlink, utimes, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { after, before, test } from 'node:test'
import { createStaticServer } from './serve-static.mjs'

const html = '<!doctype html><title>storybook fixture</title>'
const nestedHtml = '<!doctype html><title>nested story</title>'
const script = 'export const fixture = 7;'
const assets = [
  ['theme.css', 'text/css', ':root { color: black; }'],
  ['index.json', 'application/json', '{"entries":{}}'],
  ['type.woff2', 'font/woff2', 'font fixture bytes'],
]
const modified = 'Wed, 01 Jan 2025 00:00:00 GMT'
let server, origin

before(async () => {
  const scratch = await mkdtemp(join(tmpdir(), 'storybook-static-test-'))
  const root = join(scratch, 'site')
  for (const dir of ['assets', 'nested', 'no-index']) await mkdir(join(root, dir), { recursive: true })
  await writeFile(join(root, 'index.html'), html)
  await writeFile(join(root, 'nested', 'index.html'), nestedHtml)
  await writeFile(join(root, 'assets', 'story.js'), script)
  for (const [file, , body] of assets) await writeFile(join(root, 'assets', file), body)
  await utimes(join(root, 'assets', 'story.js'), new Date(modified), new Date(modified))
  const outside = join(scratch, 'outside.txt')
  await writeFile(outside, 'outside the static root')
  await symlink(outside, join(root, 'outside.txt'))
  server = await createStaticServer(root)
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  origin = `http://127.0.0.1:${server.address().port}`
})

after(async () => {
  if (server?.listening) await new Promise((resolve, reject) => server.close(error => error ? reject(error) : resolve()))
})

const request = (path, options) => fetch(`${origin}${path}`, options)

test('serves the requested JavaScript unchanged with its content type and byte length', async () => {
  const response = await request('/assets/story.js?cache=1')
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('content-type'), 'text/javascript')
  assert.equal(response.headers.get('content-length'), String(Buffer.byteLength(script)))
  assert.equal(await response.text(), script)
})

test('serves CSS, Storybook JSON and font assets with their own content types', async () => {
  for (const [file, type, body] of assets) {
    const response = await request(`/assets/${file}`)
    assert.equal(response.status, 200, file)
    assert.equal(response.headers.get('content-type'), type, file)
    assert.equal(await response.text(), body, file)
  }
})

test('serves the root and nested index; nested redirect preserves the query', async () => {
  const redirect = await request('/nested?cache=1', { redirect: 'manual' })
  assert.equal(redirect.status, 301)
  assert.equal(redirect.headers.get('location'), '/nested/?cache=1')
  for (const [path, expected] of [['/', html], ['/nested/', nestedHtml]]) {
    const response = await request(path)
    assert.equal(response.status, 200, path)
    assert.match(response.headers.get('content-type'), /^text\/html\b/, path)
    assert.equal(await response.text(), expected, path)
  }
})

test('supports HEAD and Last-Modified validation without a new cache policy', async () => {
  const head = await request('/assets/story.js', { method: 'HEAD' })
  assert.equal(head.status, 200)
  assert.equal(head.headers.get('content-length'), String(Buffer.byteLength(script)))
  assert.equal(head.headers.get('last-modified'), modified)
  assert.equal(head.headers.get('cache-control'), null)
  assert.equal(await head.text(), '')
  const cached = await request('/assets/story.js', { headers: { 'If-Modified-Since': modified } })
  assert.equal(cached.status, 304)
  assert.equal(await cached.text(), '')
  const stale = await request('/assets/story.js', { headers: { 'If-Modified-Since': 'Tue, 31 Dec 2024 23:59:59 GMT' } })
  assert.equal(stale.status, 200)
  assert.equal(await stale.text(), script)
})

test('returns 404 for missing files and directories without an index', async () => {
  for (const path of ['/assets/missing.js', '/no-index/']) {
    const response = await request(path)
    assert.equal(response.status, 404, path)
    assert.equal(await response.text(), 'Not Found', path)
  }
})

test('does not serve a symlink outside the static root', async () => {
  const response = await request('/outside.txt')
  assert.equal(response.status, 404)
  assert.equal(await response.text(), 'Not Found')
})

test('refuses writes rather than treating them as static reads', async () => {
  const response = await request('/index.html', { method: 'POST', body: 'replacement' })
  assert.equal(response.status, 501)
  assert.equal(await response.text(), 'Not Implemented')
})
