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
import {placement} from '../js/ui/spotlight.js'
import {publish} from '../js/store.js'

test('spotlight keeps the callout and highlighted area separate', () => {
  for (const [width, height] of [[320, 640], [420, 520], [700, 600], [900, 700], [1280, 720]]) {
    const card = {width: Math.min(width - 24, 342), height: 204}
    for (const left of [20, width / 2 - 45, width - 110]) {
      for (const top of [80, height / 2 - 20, height - 64]) {
        const box = {left, top, right: left + 90, bottom: top + 40}
        const p = placement(box, card, width, height, 64, height - 4)
        assert.ok(p.x >= 0 && p.x + card.width <= width && p.y >= 0 && p.y + card.height <= height)
        assert.ok(p.left <= left && p.right >= box.right && p.top <= top && p.bottom >= box.bottom)
        assert.ok(p.right < p.x || p.left > p.x + card.width || p.bottom < p.y || p.top > p.y + card.height)
      }
    }
    const grid = placement({left: 12, top: 74, right: width - 12, bottom: 2000}, card, width, height, 64, height - 100)
    assert.ok(grid.bottom > grid.top && grid.bottom < grid.y && grid.y + card.height <= height)
  }
})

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
    ['offline-installer', 'admin', 900, 700, 'stop-orca'],
    ['offline-installer', 'user', 320, 640, 'stop-orca'],
    ['offline-installer', 'admin', 900, 700, 'committing'],
    ['offline-installer', 'user', 320, 640, 'committing'],
    ['offline-installer', 'admin', 960, 840, 'native'],
    ['offline-installer', 'user', 320, 640, 'native'],
    ['offline-installer', 'admin', 960, 840, 'upgrade'],
    ['offline-installer', 'user', 320, 640, 'upgrade'],
    ['offline-installer', 'admin', 900, 768, 'autosave'],
    ['offline-installer', 'user', 320, 640, 'autosave'],
    ['offline-installer', 'admin', 900, 768, 'gateway'],
    ['offline-installer', 'admin', 900, 768, 'agent-scope'],
    ['offline-installer', 'user', 320, 640, 'agent-scope'],
    ['online-packer', 'admin', 900, 768, 'team-extensions'],
    ['offline-installer', 'admin', 320, 640, 'team-extensions'],
    ['offline-installer', 'user', 320, 640, 'plugin-review'],
    ['online-packer', 'admin', 900, 768, 'agent-defaults'],
    ['online-packer', 'admin', 320, 640, 'agent-defaults'],
    ['online-packer', 'user', 320, 640, 'agent-defaults'],
    ['offline-installer', 'admin', 900, 768, 'zip-inventory'],
    ['offline-installer', 'admin', 320, 640, 'zip-inventory'],
    ['offline-installer', 'user', 320, 640, 'zip-inventory'],
    ['offline-installer', 'admin', 900, 768, 'guide'],
    ['offline-installer', 'user', 320, 640, 'guide'],
    ['offline-installer', 'user', 600, 710, 'guide-skipped'],
    ['offline-installer', 'user', 320, 640, 'guide-empty'],
    ['offline-installer', 'admin', 900, 768, 'guide-installed'],
    ['offline-installer', 'user', 320, 640, 'guide-installed'],
    ['online-packer', 'admin', 320, 640, 'guide'],
    ['online-packer', 'user', 960, 800, 'guide'],
    ['offline-installer', 'user', 320, 640, 'desktop-issue'],
    ['offline-installer', 'user', 320, 640, 'gateway'],
    ['offline-installer', 'admin', 900, 768, 'model'],
    ['offline-installer', 'user', 320, 640, 'model'],
    ['offline-installer', 'admin', 900, 768, 'catalog-cache'],
    ['offline-installer', 'user', 320, 640, 'catalog-cache'],
    ['offline-installer', 'admin', 900, 768, 'catalog-search'],
    ['offline-installer', 'user', 320, 640, 'catalog-search'],
    ['offline-installer', 'admin', 900, 700, 'dialog-model'],
    ['offline-installer', 'user', 320, 640, 'dialog-model'],
    ['offline-installer', 'admin', 900, 768, 'dialog-restart'],
    ['offline-installer', 'user', 320, 640, 'dialog-restart'],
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
