// node --test web/tests/ui.test.mjs
// Set CHROME to a Chromium executable to also exercise the local desktop UI.
import assert from 'node:assert/strict'
import test from 'node:test'
import {execFile} from 'node:child_process'
import {promisify} from 'node:util'
import {createServer} from 'node:http'
import {readFile, mkdtemp, rm} from 'node:fs/promises'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {html} from '../js/ui/html.js'
import {packRequest, pendingPack} from '../js/ui/pending.js'
import {publish} from '../js/store.js'

test('only trusted nested templates can add markup', () => {
  const value = `"><b>'&</b>`
  const safe = '&quot;&gt;&lt;b&gt;&#39;&amp;&lt;/b&gt;'
  const markup = html`<i title="${value}">${[html`<b>${value}</b>`, null, ' & ']}</i>`
  assert.equal(String(markup), `<i title="${safe}"><b>${safe}</b> &amp; </i>`)
})

test('resumption only replays matching pack parameters', () => {
  const request = {packType: 'full', targetOS: 'linux', targetArch: 'arm64', agentIds: ['pi'], outputDir: '/tmp/out'}
  const saved = {...request, agentNames: ['Pi'], downloadedBytes: 125000000, apiKey: 'not a pack setting', extras: ['old']}
  const online = {appKind: 'online-packer', pendingPack: saved}
  publish(online)
  assert.deepEqual(packRequest(pendingPack(request)), request)
  for (const key of Object.keys(request)) assert.equal(pendingPack({...request, [key]: 'changed'}), undefined)
  publish({...online, taskId: 'active'})
  assert.equal(pendingPack(), undefined)
  publish({...online, appKind: 'offline-installer'})
  assert.equal(pendingPack(), undefined)
  publish({...online, pendingPack: null})
  assert.equal(pendingPack(), undefined)
})

const chrome = process.env.CHROME
test('desktop views and controls', {skip: !chrome && 'CHROME not set'}, async t => {
  const server = createServer(async (req, res) => {
    const name = new URL(req.url, 'http://localhost').pathname
    if (!/^\/(js|styles|tests)\/[a-z./-]+$/.test(name) && name !== '/' && name !== '/icon.svg') {
      res.writeHead(404).end()
      return
    }
    try {
      let source = await readFile(new URL('..' + (name === '/' ? '/index.html' : name), import.meta.url), 'utf8')
      if (name === '/') source = source.replace('<script type="module"', '<script src="/tests/fixture.js"></script><script type="module"')
      const contentType = name.endsWith('.js') ? 'text/javascript' : name.endsWith('.css') ? 'text/css' :
        name.endsWith('.svg') ? 'image/svg+xml' : 'text/html'
      res.writeHead(200, {'Content-Type': contentType + '; charset=utf-8', 'Content-Security-Policy': "default-src 'self'; form-action 'none'"})
      res.end(source)
    } catch { res.writeHead(404).end() }
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => server.close())
  for (const [view, role, width, height, scenario = 'normal'] of [
    ['online-packer', 'admin', 1024, 900],
    ['online-packer', 'user', 900, 768],
    ['online-packer', 'admin', 320, 640],
    ['online-packer', 'user', 375, 758],
    ['online-packer', 'admin', 960, 820, 'resume'],
    ['online-packer', 'user', 320, 640, 'resume'],
    ['online-packer', 'user', 900, 768, 'forget'],
    ['online-packer', 'admin', 375, 758, 'active'],
    ['offline-installer', 'admin', 900, 768],
    ['offline-installer', 'admin', 375, 758],
    ['offline-installer', 'user', 320, 640],
    ['offline-installer', 'admin', 900, 768, 'waiting'],
    ['offline-installer', 'user', 320, 640, 'waiting-replay'],
    ['offline-installer', 'admin', 960, 840, 'native'],
    ['offline-installer', 'user', 320, 640, 'native'],
    ['offline-installer', 'admin', 960, 840, 'upgrade'],
    ['offline-installer', 'user', 320, 640, 'upgrade'],
    ['offline-installer', 'admin', 900, 768, 'autosave'],
    ['offline-installer', 'user', 320, 640, 'autosave'],
    ['offline-installer', 'admin', 900, 768, 'gateway'],
    ['offline-installer', 'user', 320, 640, 'gateway'],
    ['offline-installer', 'admin', 900, 768, 'sync'],
    ['offline-installer', 'user', 320, 640, 'sync']
  ]) await t.test(`${view} ${role} ${width}×${height} ${scenario}`, async t => {
    const profile = await mkdtemp(join(tmpdir(), 'orcabox-browser-'))
    t.after(() => rm(profile, {recursive: true, force: true, maxRetries: 3}))
    const url = `http://127.0.0.1:${server.address().port}/?view=${view}&role=${role}&scenario=${scenario}#token=test`
    const {stdout} = await promisify(execFile)(chrome, [
      '--headless', '--disable-gpu', '--disable-background-networking', '--no-first-run',
      '--dump-dom', '--virtual-time-budget=12000', '--user-data-dir=' + profile,
      `--window-size=${width},${height}`, url
    ], {windowsHide: true, timeout: 30000})
    assert.ok(stdout.includes('<body>PASS</body>'), stdout.slice(0, 1800))
  })
})
