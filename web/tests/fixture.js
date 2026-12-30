// Served only by ui.test.mjs. No test fixtures are embedded in the apps.
const params = new URLSearchParams(location.search)
const isAdmin = params.get('role') === 'admin', online = params.get('view') === 'online-packer'
const platform = {targetOS: 'windows', targetArch: 'amd64'}
const admin = {activeId: 'default', presets: [{id: 'default', name: '默认方案', gateway: '', extraIds: []}], builtins: []}
const snapshot = {
  appKind: params.get('view'), role: params.get('role'), ...platform,
  defaultInstallDir: 'D:\\OrcaBox', defaultOutputDir: 'C:\\out', extras: [],
  zipPath: isAdmin ? '' : 'D:\\good.zip',
  admin: isAdmin ? admin : null, cacheBytes: 3500, gateway: ''
}
const agents = ['claude-code', 'codex', 'pi', 'opencode', 'antigravity', 'deepseek-harness'].map(id => ({
  name: id.replace('-', ' '), id, available: true, featured: true, chat: true
}))
const unsafe = '"><img class=unexpected src=bad>'
const catalog = {agents: [...agents, {id: 'extra', name: unsafe, available: false}], syncedAt: new Date().toISOString()}
const manifest = {...platform, packType: 'full', orca: {version: '1.2.3'}, agents: [{id: 'pi', name: unsafe, version: '2.0'}]}
const registered = {version: '1.4.324', upgradeAvailable: true, running: true}
let lastTask, lastAdded, lastFolder, listReads = 0
let holdPicker = false, aborted = false, pickerId, cancelledId
const requests = []
const launches = []
const windows = []
const heartbeats = []
let releaseGateway, releaseLaunch, saveSync, launchSync, holdLaunch = false, failRefresh = false
const scenario = params.get('scenario')
const pausedInstall = scenario === 'waiting' || scenario === 'waiting-replay'
const commands = [], streams = []
let installCount = 0, distributionPath
const original = {packType: 'full', targetOS: 'darwin', targetArch: 'arm64', agentIds: ['codex'], outputDir: 'D:\\saved'}
let rejectStart = scenario === 'resume', failTask = scenario === 'resume' || scenario === 'active'
if (pausedInstall) {
  snapshot.zipPath = 'D:\\good.zip'
  if (scenario === 'waiting-replay') snapshot.taskId = 'id'
} else if (scenario === 'autosave') {
  snapshot.zipPath = ''
} else if (scenario === 'gateway' || scenario === 'sync') {
  snapshot.zipPath = ''
  snapshot.gateway = 'https://saved.test/v1'
  snapshot.detectedState = {
    ...manifest, installDir: snapshot.defaultInstallDir, installedAt: '2026-01-01T00:00:00Z',
    hasApiKey: true, hasLauncher: true, gateway: snapshot.gateway
  }
  if (scenario === 'sync') snapshot.detectedState.gatewaySync = 'pending'
} else if (scenario === 'upgrade' || scenario === 'native') {
  snapshot.zipPath = ''
  snapshot.registeredOrca = registered
  if (scenario === 'upgrade') snapshot.detectedState = {
    ...manifest, installDir: snapshot.defaultInstallDir, installedAt: '2026-01-01T00:00:00Z',
    reusedOrcaVersion: registered.version, canRollback: true,
    orcaUpgradedFrom: '1.4.322', orcaBackupDir: 'D:\\backups\\Orca'
  }
} else if (scenario !== 'normal') {
  snapshot.pendingPack = {...original, agentNames: ['Codex'], downloadedBytes: scenario === 'forget' ? 0 : 48 * 1048576}
  if (scenario === 'active') {
    snapshot.taskId = 'id'
    lastTask = {route: '/api/pack', data: original}
  }
}

window.fetch = async (path, opts) => {
  if (path.startsWith('/api/app/heartbeat?')) {
    heartbeats.push(path)
    path = '/api/app/heartbeat'
  }
  const data = JSON.parse(opts.body || '{}')
  let body = {}, status = 200
  if (pausedInstall && (path === '/api/tasks/id/retry' || path === '/api/tasks/id/cancel')) {
    return new Promise(resolve => commands.push({
      path, data, method: opts.method,
      respond(status) {
        const error = status === 200 ? {} : {error: 'Ignored detail: secret-for-retry ' + data.retryId}
        resolve(new Response(JSON.stringify(error), {status}))
      }
    }))
  }
  switch (path) {
    case '/api/app/heartbeat': break
    case '/api/session':
      if (data.token !== 'test') status = 401
      break
    case '/api/bootstrap':
      if (failRefresh) return new Response('{"error":"暂时无法刷新"}', {status: 503})
      body = snapshot
      break
    case '/api/catalog':
      body = { ...catalog, syncedAt: '', warning: listReads++ ? '正在使用本地目录' : '' }
      break
    case '/api/catalog/sync': body = catalog; break
    case '/api/catalog/recipe':
      catalog.agents[6].available = true
      body = catalog
      break
    case '/api/system/pick-zip':
      pickerId = data.requestId
      if (holdPicker) return new Promise((_, reject) => {
        opts.signal.addEventListener('abort', () => {
          aborted = true
          reject(new DOMException('Aborted', 'AbortError'))
        }, {once: true})
      })
      body.path = 'D:\\good.zip'
      break
    case '/api/system/cancel-pick':
      if (opts.keepalive) cancelledId = data.requestId
      break
    case '/api/system/open-folder': lastFolder = data.path; break
    case '/api/launch':
      launches.push(data)
      if (scenario === 'sync') {
        if (snapshot.detectedState.orcaRunning && !data.restart) {
          body.restartRequired = true
          break
        }
        if (holdLaunch) await new Promise(resolve => { releaseLaunch = resolve })
        Object.assign(snapshot.detectedState, {gatewaySync: launchSync, orcaRunning: true})
        body.gatewaySync = launchSync
        break
      }
      if (scenario === 'gateway' || scenario === 'normal') {
        if (!data.restart) body.restartRequired = true
        else if (scenario === 'gateway' && launches.length === 2) {
          await new Promise(resolve => { releaseLaunch = resolve })
          return new Response(JSON.stringify({error: 'Orca 仍在运行，未强制关闭'}), {status: 400})
        }
        break
      }
      await new Promise(resolve => { releaseLaunch = resolve })
      return new Response(JSON.stringify({error: '迟到的启动错误'}), {status: 400})
    case '/api/gateway/test': case '/api/gateway': {
      if (opts.method !== 'POST' || Object.keys(data).sort().join() !== 'apiKey,gateway,installDir') {
        throw new Error('Invalid service request')
      }
      requests.push({path, data, signal: opts.signal})
      if (data.gateway === 'https://error.test') return new Response(JSON.stringify({error: 'Unexpected ' + data.apiKey}), {status: 400})
      if (path === '/api/gateway/test' && data.gateway === 'https://missing.test') return new Response(JSON.stringify({error: '网关未提供模型列表（HTTP 404），请检查服务地址和接口前缀'}), {status: 400})
      // A late network response must not overwrite credentials from a different path.
      if (data.gateway === 'https://slow.test') await new Promise(resolve => { releaseGateway = resolve })
      if (path === '/api/gateway/test') body.message = '模型列表可用'
      else if (!data.installDir) {
        if (snapshot.detectedState || !data.gateway || !data.apiKey) throw new Error('Invalid first-run service save')
        body = {hasPendingService: true, gateway: data.gateway}
        Object.assign(snapshot, body)
      } else {
        body.detectedState = {...snapshot.detectedState, hasApiKey: true, gateway: data.gateway || snapshot.gateway}
        if (scenario === 'sync') body.detectedState.gatewaySync = saveSync
        if (!opts.signal.aborted) {
          snapshot.detectedState = body.detectedState
          snapshot.gateway = body.detectedState.gateway
        }
      }
      break
    }
    case '/api/inspect':
      if (data.zipPath === 'bad') {
        body.error = '离线包无效'
        status = 400
      } else if (data.zipPath === 'wrong-platform') {
        body = {manifest: {...manifest, targetOS: 'linux'}}
      } else if ((scenario === 'gateway' || scenario === 'sync') && data.installDir !== snapshot.defaultInstallDir) {
        body = {detectedState: {...snapshot.detectedState, installDir: data.installDir, gateway: 'https://foreign.test'}}
      } else if (scenario === 'upgrade' || scenario === 'native') {
        const next = {...manifest, orca: {version: '1.4.326'}}
        body = {
          manifest: data.zipPath ? next : null, registeredOrca: {...registered},
          detectedState: data.installDir === snapshot.defaultInstallDir ? snapshot.detectedState : null
        }
        if (data.zipPath === 'same' || data.zipPath === 'older') {
          next.orca.version = data.zipPath === 'same' ? registered.version : '1.4.320'
          body.registeredOrca.upgradeAvailable = false
        }
        if (data.zipPath === 'agents-only') next.packType = 'update-agents'
        if (data.zipPath === 'extensions') {
          next.packType = 'update-ext'
          delete next.orca
        }
        if (data.zipPath === 'unregistered') delete body.registeredOrca
      } else if (data.zipPath === 'update') {
        body = {manifest: {...manifest, packType: 'update-agents'}, detectedState: snapshot.detectedState}
      } else {
        body = {manifest: data.zipPath ? manifest : null, detectedState: snapshot.detectedState}
      }
      break
    case '/api/pack': case '/api/install': case '/api/rollback':
      if (path === '/api/install') installCount++
      if (rejectStart) {
        rejectStart = false
        return new Response('{"error":"请选择有效的输出目录"}', {status: 400})
      }
      lastTask = {route: path, data}
      body.taskId = 'id'
      if (path === '/api/pack') snapshot.pendingPack = {...data, agentNames: ['Codex'], downloadedBytes: 0}
      break
    case '/api/pack/pending':
      if (opts.method !== 'DELETE' || opts.body !== undefined) throw new Error('Expected DELETE without body')
      delete snapshot.pendingPack
      break
    case '/api/cache':
      if (opts.method !== 'DELETE') throw new Error('Expected DELETE')
      body.cacheBytes = snapshot.cacheBytes = 0
      delete snapshot.pendingPack
      break
    case '/api/tasks/id/cancel': lastTask.cancelled = true; break
    case '/api/user-extras': case '/api/builtins': {
      const list = path === '/api/user-extras' ? snapshot.extras : admin.builtins
      if (opts.method === 'DELETE') list.splice(0, 1)
      else if (data.name === 'bad') return new Response('{"error":"请检查扩展名称"}', {status: 400})
      else {
        lastAdded = data
        list.push({...data, id: 'extension'})
        if (list === admin.builtins) admin.presets[0].extraIds.push('extension')
      }
      body = snapshot
      break
    }
    case '/api/presets':
      Object.assign(admin, data)
      body = admin
      break
    case '/api/distribute': body.outputPath = distributionPath; break
    default: throw new Error('Unexpected request ' + path)
  }
  return new Response(JSON.stringify(body), {status})
}
const longMCP = '@example/mcp-server-' + 'documents-'.repeat(16) + 'index'
window.EventSource = class {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 2
  constructor(path) {
    if (path.startsWith('/api/app/events?')) {
      this.url = path
      this.readyState = EventSource.OPEN
      windows.push(this)
      return
    }
    if (pausedInstall) {
      this.url = path
      this.readyState = EventSource.OPEN
      streams.push(this)
      return
    }
    const kind = lastTask.route.split('/').pop()
    setTimeout(() => {
      const message = failTask ? '正在继续下载 Orca' : '运行中'
      this.onmessage({data: JSON.stringify({kind, status: 'running', message, percent: 5, logLine: 'Orca · 已下载 25.1 MB / 713.8 MB'})})
    }, 10)
    if (kind === 'pack' && scenario === 'normal') {
      const steps = lastTask.data.packType === 'update-ext'
        ? [[lastAdded.target, '已就绪 107 / 301 个依赖，已校验并复用 103 个']]
        : [
            ['@example/assistant', '已处理 79 次查询，用时 15s'],
            ['@anthropic-ai/claude-code', '已就绪 53 / 120 个依赖'],
            ['@anthropic-ai/claude-code', '已校验并复用 47 个'],
            ['opencode-ai', '已就绪 2 / 8 个依赖，已校验并复用 1 个'],
            ['tool-package', '已用时 1m20s']
          ]
      steps.forEach(([pkg, status], index) => setTimeout(() => {
        const message = `正在准备 ${pkg} 的离线依赖`
        this.onmessage({data: JSON.stringify({kind, status: 'running', message, percent: 10 + index, logLine: `${pkg} · ${status}`})})
      }, 45 + index * 35))
    }
    setTimeout(() => {
      delete snapshot.taskId
      if (failTask) {
        failTask = false
        snapshot.pendingPack.downloadedBytes = 64 * 1048576
        this.onmessage({data: JSON.stringify({kind, status: 'error', message: '连接已中断', percent: 5})})
        return
      }
      if (lastTask.cancelled) {
        if (snapshot.pendingPack) snapshot.pendingPack.downloadedBytes = 26 * 1048576
        this.onmessage({data: JSON.stringify({kind, status: 'cancelled', message: '任务已取消', percent: 5})})
        return
      }
      if (kind === 'pack') delete snapshot.pendingPack
      this.onmessage({data: JSON.stringify({kind, status: 'running', message: '运行中', percent: 31, logLine: unsafe})})
      if (kind === 'install') {
        delete snapshot.hasPendingService
        snapshot.detectedState = {...manifest, installDir: lastTask.data.installDir || snapshot.defaultInstallDir, installedAt: new Date().toISOString(), canRollback: true, warnings: ['检查提示']}
        if (scenario === 'sync') Object.assign(snapshot.detectedState, {
          gatewaySync: 'pending', hasApiKey: true, gateway: snapshot.gateway
        })
        if (lastTask.data.zipPath === 'update') snapshot.detectedState.orcaRunning = true
        if (lastTask.data.useInstalledOrca) {
          snapshot.detectedState.reusedOrcaVersion = lastTask.data.upgradeOrca ? '1.4.326' : registered.version
          snapshot.registeredOrca = {...registered, version: snapshot.detectedState.reusedOrcaVersion}
        }
        if (lastTask.data.backupOrcaData) Object.assign(snapshot.detectedState, {
          reusedOrcaVersion: '1.4.326', orcaUpgradedFrom: registered.version, orcaBackupDir: 'D:\\backups\\Orca'
        })
      }
      this.onmessage({data: JSON.stringify({kind, status: 'done', message: '完成', percent: 100, outputPath: kind === 'pack' ? 'C:\\out\\app.zip' : 'D:\\OrcaBox'})})
    }, kind === 'pack' && scenario === 'normal' ? 250 : 150)
  }
  close() { this.readyState = EventSource.CLOSED }
}

const q = s => document.querySelector(s)
const click = selector => q(selector).click()
const check = (ok, message) => { if (!ok) throw new Error(message) }
const wait = async (fn, msg) => {
  for (let i = 0; i < 400; i++) {
    if (fn()) return
    await new Promise(resolve => setTimeout(resolve, 10))
  }
  throw new Error(`Timed out: ${msg}. ${document.body.innerText.slice(-400)}`)
}
const until = selector => wait(() => q(selector), selector)
const closed = () => wait(() => !q('dialog[open]'), 'dialog closed')
function checkSimpleInstaller() {
  check(!q('.save-gateway,.install-options,.orca-option,#installOrcaTools,#preferChat,#backupOrcaData,#upgradeOrca'), 'Internal installer controls were rendered')
  check(!q('.window').innerText.includes('保存服务配置') && q('.test-gateway'), 'Unexpected service controls')
}
function checkInstallDefaults() {
  const settings = lastTask.data
  check(settings.installOrcaTools !== false && settings.preferChat !== false && !settings.backupOrcaData, 'Changed install defaults')
}
const enter = selector => q(selector).dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true}))
const pause = ms => new Promise(resolve => setTimeout(resolve, ms))
const change = (selector, value) => {
  const field = q(selector)
  field.value = value
  field.dispatchEvent(new Event('input', {bubbles: true}))
  field.dispatchEvent(new Event('change', {bubbles: true}))
}
const submit = () => click('dialog [type=submit]')
const complete = async () => {
  await until('dialog .success')
  if (lastTask?.route === '/api/install' && q('#dialog-title').textContent === '安装完成') {
    check(q('dialog .message').innerText.includes('新建聊天'), 'Install launch hint missing')
  }
  check(!q('dialog .resume'), 'A completed task offered to resume')
  check(!q('.unexpected'), 'Server data became markup')
  click('dialog [data-close]')
  await closed()
}

async function testWaiting() {
  const replay = scenario === 'waiting-replay'
  if (!replay) {
    await until('.window .primary:enabled')
    change('#gateway', 'https://install.test/v1')
    change('#apiKey', 'secret-for-retry')
    click('.window .primary')
  }
  await wait(() => streams.length, 'Original install stream')
  const source = streams[0]
  check(source.url === '/api/tasks/id/events', 'Wrong install stream')
  const emit = (seq, status, percent, message, logLine, retryId) => source.onmessage({
    lastEventId: String(seq), data: JSON.stringify({kind: 'install', status, percent, message, logLine, retryId})
  })
  const blocked = () => emit(2, 'waiting', 10, 'Orca 仍在运行', '等待退出 ' + unsafe, 'first-id')
  const verified = () => emit(4, 'waiting', 55, '请退出占用文件的助手', '已保留校验结果', 'second-id')
  const retry = '.retry-install', cancel = '.cancel-task'
  const checkRetry = (count, id) => {
    const command = commands.at(-1)
    check(commands.length === count && command.path === '/api/tasks/id/retry' && command.method === 'POST' &&
      JSON.stringify(command.data) === JSON.stringify({retryId: id}), 'Wrong retry route, credentials or token')
    check(q(retry).disabled && !q(cancel).disabled, 'Continuation was not locked or could not be cancelled')
  }
  await emit(1, 'running', 10, '检查 Orca', '开始检查')
  await blocked()
  check(q('.emblem.paused') && !q('.emblem[aria-busy=true]') && q('dialog').dataset.locked, 'Waiting became terminal or kept spinning')
  check(q(retry).innerText === '已退出，继续安装' && !q(retry).disabled && q(cancel).innerText === '取消任务', 'Waiting actions missing')
  check(q('.meter progress').value === 10 && q('dialog .message').textContent === 'Orca 仍在运行' &&
    !q('#wait-note').textContent.includes('已完成') && q('#wait-note').textContent.includes('30 分钟'), 'Wrong preflight details')
  click('dialog summary')
  check(q('dialog pre').innerText.includes('开始检查') && q('dialog pre').innerText.includes(unsafe) && !q('.unexpected'), 'Unsafe or lost wait log')
  check(q('dialog').scrollWidth <= q('dialog').clientWidth, 'Waiting screen overflows')
  if (!replay) {
    click(retry)
    click(retry)
    source.readyState = EventSource.CONNECTING
    source.onerror()
    source.readyState = EventSource.OPEN
    source.onopen()
    await blocked()
    click(retry)
    checkRetry(1, 'first-id')
    commands[0].respond(503)
    await until('.retry-install:enabled')
    check(!q('dialog .error').hidden && !q('dialog').innerText.includes('secret-for-retry'), 'Retry error leaked credentials')
    click(retry)
    checkRetry(2, 'first-id')
    commands[1].respond(200)
    await pause(10)
    check(q(retry).disabled && q('.emblem.paused'), 'HTTP alone advanced the install')
  }
  await emit(3, 'running', 55, '继续检查')
  check(q(retry).hidden && q('#wait-note').hidden && q('.emblem[aria-busy=true]'), 'Resumed task did not restore progress')
  await verified()
  await blocked()
  check(q('.meter progress').value === 55 && q('#wait-note').innerText.includes('已完成解压和校验') &&
    q('dialog .message').innerText.includes('占用文件') && !q(retry).disabled, 'Replayed an old waiting step')
  check(q('dialog details').open && q('dialog pre').innerText.split('等待退出').length === 2, 'Log collapsed or duplicated on replay')
  click(retry)
  checkRetry(replay ? 1 : 3, 'second-id')
  if (replay) {
    commands[0].respond(409)
    await until('dialog .error:not([hidden])')
    click(retry)
    check(q(retry).disabled && commands.length === 1 && q('dialog .error').innerText.includes('等待已结束'), 'Expired request enabled again')
    await emit(5, 'waiting', 65, '仍有文件占用', '等待关闭文件', 'third-id')
    check(!q(retry).disabled && q('dialog .error').hidden, 'New wait inherited an old error')
    click(cancel)
    click(cancel)
    click(retry)
    check(commands.length === 2 && commands[1].path === '/api/tasks/id/cancel' &&
      !Object.keys(commands[1].data).length && q(cancel).disabled && q(retry).disabled, 'Cancellation raced continuation')
    commands[1].respond(503)
    await until('.cancel-task:enabled')
    check(!q(retry).disabled && !q('dialog .error').hidden, 'Failed cancellation removed the continuation')
    click(retry)
    checkRetry(3, 'third-id')
    click(cancel)
    check(commands[3].path === '/api/tasks/id/cancel', 'Unable to cancel with a retry still in flight')
    commands[3].respond(200)
    delete snapshot.taskId
    await emit(6, 'cancelled', 65, '已取消')
    commands[2].respond(409)
    await pause(10)
    check(q('dialog .stopped') && !q('dialog .resume') && !q(retry) && q('dialog .error').hidden, 'Late retry overwrote cancellation')
  } else {
    await emit(5, 'running', 55, '正在检查运行状态')
    await emit(6, 'waiting', 65, '仍有文件占用', '等待关闭文件', 'third-id')
    commands[2].respond(409)
    await pause(10)
    check(!q(retry).disabled && q('dialog .error').hidden, 'A stale retry response locked the next wait')
    click(retry)
    checkRetry(4, 'third-id')
    await emit(7, 'done', 100, '完成')
    commands[3].respond(409)
    await pause(10)
    check(q('dialog .success') && q('dialog .error').hidden && !q(retry), 'Late retry response overwrote completion')
  }
  check(installCount === (replay ? 0 : 1) && streams.length === 1 && source.readyState === EventSource.CLOSED,
    'Continuation restarted the task or stream')
  check(!q('dialog').innerHTML.includes('secret-for-retry') && !q('dialog').innerHTML.includes('second-id'), 'Sensitive data appeared in task UI')
}

async function testPending() {
  if (scenario === 'active') {
    await until('dialog .result')
    check(q('.pending').hidden, 'Active task also offered to resume')
  } else {
    await until('.pending .resume')
    const text = q('.pending').innerText
    check(text.includes('Codex') && text.includes('Mac') && text.includes('完整离线安装包'), 'Saved pack summary missing')
    check(document.documentElement.scrollWidth <= innerWidth, 'Saved pack causes overflow')
    if (scenario === 'forget') {
      check(text.includes('已保存打包选项') && !text.includes('已保留'), 'Claimed an incomplete file was retained at zero bytes')
      click('.forget')
      submit()
      await closed()
      check(!snapshot.pendingPack && q('.pending').hidden && snapshot.cacheBytes, 'Forgetting record cleared cache or left banner')
      await until('.dock .primary:enabled')
      click('.dock .primary')
      await until('.result-actions .link:enabled')
      click('.result-actions .link')
      await until('dialog .resume')
      click('dialog [data-close]')
      await closed()
      check(!q('.pending').hidden, 'Interrupted job was not restored')
      click('.dock .small')
      click('dialog .link')
      check(q('dialog').innerText.includes('未完成'), 'Clearing cache did not warn about unfinished pack')
      click('dialog .link')
      await until('dialog .link[hidden]')
      submit()
      await closed()
      check(!snapshot.pendingPack && !snapshot.cacheBytes && q('.pending').hidden, 'Clear failed to remove unfinished pack')
      return
    }
    check(text.includes('48.0 MB'), 'Retained size missing at startup')
    await until('.dock .primary:enabled')
    click('.dock .primary')
    await until('dialog .stopped')
    check(!q('dialog .resume'), 'Rejected start offered to retry the old pack')
    click('dialog [data-close]')
    await closed()
    click('.pending .resume')
  }
  await until('.transfer:not([hidden])')
  check(q('dialog .message').innerText.includes('正在继续下载'), 'Resume message not shown')
  await until('dialog .stopped')
  check(q('dialog .message').innerText.includes('64.0 MB') && q('dialog .resume'), 'Could not retry failed download')
  check(JSON.stringify(lastTask.data) === JSON.stringify(original), 'Wrong parameters on initial resume')
  click('dialog .resume')
  await complete()
  check(q('.pending').hidden && JSON.stringify(lastTask.data) === JSON.stringify(original), 'Wrong parameters or stale pending banner after retry')
}

async function checkDependencies(pkg, summary, count, total) {
  await wait(() => q('.transfer:not([hidden]) .downloaded')?.textContent === summary, pkg + ' dependency summary')
  const meter = q('.transfer progress')
  check(q('.message').textContent.includes(pkg) && q('.transfer-label').textContent === '离线依赖', 'Wrong dependency labels')
  if (total) {
    check(!meter.hidden && meter.value === count && meter.max === total, pkg + ' dependency progress missing')
    check(meter.getAttribute('aria-label') === '离线依赖准备进度', 'Wrong dependency meter label')
  } else check(meter.hidden, 'Cache-only event kept the previous progress bar')
  for (const selector of ['dialog', '.message', '.transfer']) {
    const el = q(selector)
    check(el.scrollWidth <= el.clientWidth, 'Dependency status overflow in ' + selector)
  }
}

async function pack() {
  await until('.grid .agent')
  const items = [...document.querySelectorAll('.agent')]
  check(items.length === 6, 'Wrong featured count')
  check((items[0].offsetTop === items[1].offsetTop) === (innerWidth > 670), 'Wrong column layout')
  if (innerWidth > 670) check(q('.card').getBoundingClientRect().bottom < q('.dock').getBoundingClientRect().top, 'Dock overlaps first card')
  check(q('.summary').textContent.includes('claude') && q('.summary').textContent.includes('pi'), 'Missing selected assistants')
  await until('.selector .notice:not([hidden])')
  if (innerWidth > 670) {
    const add = q('#home .extras button'), rect = add.getBoundingClientRect()
    check(add.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2)),
      'Catalog warning pushed the Add button behind the dock')
  }
  click('.sync')
  await until('.selector .notice[hidden]')
  click('.agent[data-id=pi]')
  click('.agent[data-id=opencode]')
  click('.catalog-info button')
  change('.search input', 'extra')
  check(q('.agent').innerText.includes('<img') && !q('.unexpected'), 'Assistant names not escaped')
  if (isAdmin) {
    click('.agent')
    change('[name=package]', 'example')
    change('[name=command]', 'tool')
    submit()
    await closed()
    check(q('.agent .round'), 'Recipe was not saved')
  } else check(q('.agent').disabled, 'User can edit recipe')
  click('.collapse')
  click('.dock .small')
  change('[name=system]', 'linux/arm64')
  change('[name=packType]', 'update-agents')
  submit()
  await closed()
  check(q('#home .extras').hidden, 'Extras visible for agent-only package')
  click('.dock .primary')
  await until('.transfer:not([hidden])')
  check(q('.downloaded').textContent.includes('25.1 MB / 713.8 MB') && q('.transfer progress').max === 713.8, 'Download bytes missing')
  await checkDependencies('@example/assistant', '已处理 79 次查询，用时 15s')
  await checkDependencies('@anthropic-ai/claude-code', '已就绪 53 / 120', 53, 120)
  await checkDependencies('@anthropic-ai/claude-code', '已校验并复用 47 个')
  await checkDependencies('opencode-ai', '已就绪 2 / 8，已校验并复用 1 个', 2, 8)
  await checkDependencies('tool-package', '已用时 1m20s')
  await complete()
  check(lastTask.data.targetOS === 'linux' && lastTask.data.targetArch === 'arm64' && lastTask.data.agentIds.join() === 'claude-code,opencode', 'Wrong pack request')
  click('.dock .small')
  change('[name=packType]', 'update-ext')
  submit()
  await closed()
  check(q('.selector').hidden, 'Selector visible for extension-only package')
  if (isAdmin) check(q('.dock .primary').disabled, 'Empty extension-only package enabled')
}

async function install() {
  await until('#zipPath')
  if (!isAdmin) await until('.components')
  checkSimpleInstaller()
  check(q('.credentials').open, 'Missing first-run service panel')
  change('#gateway', 'https://fresh.test/v1')
  click('.test-gateway')
  check(!requests.length && q('.gateway-feedback.failed'), 'Sent a request without a key')
  change('#apiKey', 'fresh-secret')
  click('.test-gateway')
  await until('.gateway-feedback:not([hidden]):not(.failed)')
  check(requests.length === 1 && requests[0].data.installDir === '' && requests[0].data.apiKey === 'fresh-secret', 'Incorrect fresh connection test')
  change('#gateway', '')
  change('#apiKey', '')
  change('#zipPath', 'bad')
  await until('.window .error:not([hidden])')
  check(q('.window .primary').disabled, 'Enabled install for invalid package')
  change('#zipPath', 'wrong-platform')
  await until('.window .error:not([hidden])')
  check(q('.window .primary').disabled, 'Enabled wrong platform')
  change('#zipPath', 'update')
  await until('.window .error:not([hidden])')
  check(q('.window .primary').disabled, 'Enabled fresh install from update-only package')
  holdPicker = true
  const browse = q('[data-pick=zip]')
  browse.click()
  check(browse.textContent.trim() === '取消' && q('.picker-status:not([hidden])')?.offsetHeight, 'No feedback during file selection')
  browse.click()
  await wait(() => aborted && browse.textContent.trim() === '浏览', 'Native picker aborted')
  check(pickerId?.length === 32 && cancelledId === pickerId, 'Did not explicitly close the matching native picker')
  check(q('.picker-status').hidden && q('#zipPath').value === 'update', 'Aborted selection changed the field')
  holdPicker = false
  change('#zipPath', '"D:\\pasted.zip"')
  await until('.window .primary:enabled')
  check(q('#zipPath').value === 'D:\\pasted.zip', 'Windows path kept surrounding quotes')
  click('[data-pick=zip]')
  await wait(() => q('#zipPath').value === 'D:\\good.zip' && q('.window .primary:enabled'), 'Accepted file selection')
  check(cancelledId !== pickerId, 'Completed selection must not send a cancellation')
  check(!q('.trust').hidden && !q('.unexpected'), 'Unsafe package details')
  checkSimpleInstaller()
  click('.window .primary')
  await until('.result-actions .link:enabled')
  checkInstallDefaults()
  check(!lastTask.data.upgradeOrca, 'First installation unexpectedly upgraded Orca')
  click('.result-actions .link')
  await until('dialog .stopped')
  check(!q('dialog .resume') && !q('dialog').innerText.includes('保留已下载'), 'Cancelled installer offered a download retry')
  click('dialog [data-close]')
  await closed()
  change('#apiKey', 'test-secret')
  click('.window .primary')
  await complete()
  checkInstallDefaults()
  check(lastTask.data.apiKey === 'test-secret' && !q('#apiKey').value, 'Failed to consume key')
  check(!JSON.stringify(sessionStorage).includes('test-secret') && !JSON.stringify(localStorage).includes('test-secret'), 'Key persisted')
  check(q('.intro').innerText.includes('更新') && q('.installed').innerText.includes('检查提示'), 'Update mode or warning missing')
  change('#zipPath', 'update')
  await until('.components')
  click('.window .primary')
  await until('dialog .success')
  check(q('dialog .primary').innerText === '确认重启' && q('dialog [data-close]').innerText === '稍后' &&
    q('dialog .error').innerText.includes('检查提示') && !launches.length, 'Update skipped restart confirmation or hid warnings')
  check(document.activeElement === q('dialog [data-close]'), 'Update implicitly selected restart')
  click('dialog .primary')
  await closed()
  check(launches.length === 1 && launches[0].restart === true && launches[0].installDir === snapshot.defaultInstallDir,
    'Update did not restart the selected desktop exactly once')
  check(lastTask.data.gateway === '' && lastTask.data.apiKey === '', 'Update overwrote credentials')
  snapshot.detectedState.orcaRunning = false
  click('.rollback')
  submit()
  await complete()
  check(lastTask.route === '/api/rollback' && Object.keys(lastTask.data).join() === 'installDir', 'Install options affected rollback')
}

async function firstRunAutosave() {
  await until('#gateway')
  checkSimpleInstaller()
  check(q('.installed').hidden && !q('#zipPath').value && q('.window .primary').disabled, 'Expected no prior installation')
  change('#apiKey', 'draft-test-secret')
  await pause(1000)
  check(!requests.length, 'Incomplete service settings were saved')
  change('#gateway', 'not-a-url')
  await until('.gateway-feedback.failed')
  check(!requests.length && q('#apiKey').value, 'Invalid endpoint was saved or lost its input')
  change('#gateway', 'https://first.test')
  change('#gateway', 'https://second.test/v1')
  await wait(() => !q('#apiKey').value, 'No autosave without ZIP')
  check(requests.length === 1 && requests[0].path === '/api/gateway' && requests[0].data.gateway === 'https://second.test/v1' &&
    !requests[0].data.installDir && requests[0].data.apiKey === 'draft-test-secret', 'Wrong first-run autosave')
  check(!q('dialog[open]') && !lastTask && q('.gateway-feedback').textContent.includes('已保存到本机') &&
    q('.credentials summary').textContent.includes('密钥已保存'), 'Draft pretended to install or synchronize')
  check(!document.body.innerText.includes('draft-test-secret') && !JSON.stringify(sessionStorage).includes('draft-test-secret') &&
    !JSON.stringify(localStorage).includes('draft-test-secret'), 'Draft secret in browser output')
  change('#gateway', 'https://third.test')
  click('.test-gateway')
  check(requests.length === 1 && q('.gateway-feedback').textContent.includes('重新填写'), 'Stored draft key used on another server')
  change('#gateway', 'https://second.test/v1')
  click('.test-gateway')
  await until('.gateway-feedback:not([hidden])')
  check(requests.length === 2 && requests[1].path === '/api/gateway/test' && !requests[1].data.apiKey, 'Draft test requires plaintext key')
  change('#zipPath', 'good')
  await until('.window .primary:enabled')
  if (isAdmin) change('#apiKey', 'replacement-before-install')
  click('.window .primary')
  await complete()
  check(!lastTask.data.apiKey && lastTask.data.gateway === 'https://second.test/v1' && requests.length === (isAdmin ? 3 : 2), 'Did not reuse saved service on first install')
  if (isAdmin) {
    check(requests[2].path === '/api/gateway' && requests[2].data.apiKey === 'replacement-before-install', 'Install overtook a pending save')
  }
}

async function gatewaySync() {
  const status = '.launcher span', feedback = '.gateway-feedback'
  await until('.launcher:not([hidden])')
  check(q(status).innerText.includes('打开 Orca 同步') && !launches.length, 'Pending sync was hidden or launched automatically')
  click('.credentials summary')
  const scope = q('#gatewayScope').innerText
  check(['图形聊天和终端', '自动保存', '本机 Orca 设置'].every(part => scope.includes(part)),
    'Missing scope or secret storage disclosure')
  change('#apiKey', 'sync-install-secret')
  change('#zipPath', 'good')
  await until('.window .primary:enabled')
  click('.window .primary')
  await until('dialog .success')
  check(q('dialog .message').innerText.includes('打开 Orca 完成同步') && !q('dialog .message').innerText.includes('已同步'),
    'Installation claimed that a stopped Orca had applied the settings')
  check(!q('.launcher').hidden && q('.open-launcher').hidden, 'Sync instructions require a launcher')
  launchSync = 'synced'
  click('dialog .primary')
  await wait(() => q('dialog .message').innerText.includes('已同步'), 'First launch did not update the result')
  check(q(status).innerText.includes('新建聊天或终端') && !launches[0].restart && !q('#apiKey').value, 'Incorrect first launch')
  await complete()
  click('.credentials summary')
  check(q('.credentials').open, 'Unexpected service panel state')

  const save = async sync => {
    saveSync = sync
    change('#apiKey', 'sync-save-secret')
    await wait(() => !q('#apiKey').value && !q('#apiKey').readOnly, 'Autosave did not complete')
    if (sync !== 'synced') await until('dialog[open] .restart-message')
    check(!q('#apiKey').value && !document.body.innerText.includes('sync-save-secret') &&
      !document.body.innerText.includes('sync-install-secret'), 'Sync displayed a secret')
    if (sync !== 'synced') {
      check(document.activeElement === q('dialog [data-close]'), 'A sync result preselected restart')
      check(q('dialog').scrollWidth <= q('dialog').clientWidth, 'Sync instructions overflow the dialog')
    }
  }
  await save('failed')
  check(q('dialog').innerText.includes('未完全写入') && q(feedback).classList.contains('failed') &&
    q(feedback).innerText.includes('重启 Orca 重试') && !q('dialog').innerText.includes('已同步'), 'Failed save sync was not disclosed')
  launchSync = 'failed'
  click('dialog .primary')
  await closed()
  check(q('.toast').innerText.includes('未完全写入') && !q('.toast').innerText.includes('新建聊天'),
    'Restart with failed sync announced success')
  check(q('.launcher').hidden, 'Service panel duplicates the launch status')
  click('.credentials summary')
  await until('.launcher:not([hidden])')
  check(q(status).innerText.includes('重启重试'), 'Collapsing service settings hid the retry hint')
  launchSync = 'synced'
  click('.launch')
  await until('dialog[open] .restart-message')
  check(!launches.at(-1).restart, 'Retried without restart confirmation')
  click('dialog .primary')
  await closed()
  check(launches.at(-1).restart && q(status).innerText.includes('已同步') && q('.toast').innerText.includes('已同步'),
    'Retry left an old failure visible')
  click('.credentials summary')
  check(q(feedback).innerText.includes('新建聊天或终端') && !q(feedback).classList.contains('failed'), 'Service panel retained old failure')
  const count = launches.length
  await save('synced')
  check(!q('dialog[open]') && q(feedback).innerText.includes('新建聊天或终端'), 'Synced save interrupted the user')
  check(launches.length === count, 'Saving a synced setting restarted Orca on its own')
  change('#zipPath', 'another')
  await until('.window .primary:enabled')
  failRefresh = true
  click('.window .primary')
  await until('dialog .success')
  failRefresh = false
  check(q('dialog .error').innerText.includes('暂时无法刷新') && !q('dialog .message').innerText.includes('已同步') &&
    !q('.window').innerText.includes('已同步'), 'Lost bootstrap reused an old sync success')
  click('dialog [data-close]')
  await closed()
  snapshot.detectedState.orcaRunning = false
  saveSync = 'pending'
  change('#apiKey', 'sync-save-secret')
  change('#zipPath', '')
  await until('.gateway-feedback.waiting')
  check(!q('dialog[open]') && q(feedback).innerText.includes('打开 Orca') && !q(feedback).innerText.includes('已同步'), 'Pending save announced success')
  launchSync = 'failed'
  click('.launch')
  await until('.gateway-feedback.failed')
  check(q(feedback).innerText.includes('未完全写入') && q('.toast').innerText.includes('未完全写入'), 'Direct launch hid failed sync')
  check(document.documentElement.scrollWidth <= innerWidth, 'Sync options overflow the window')
  snapshot.detectedState.orcaRunning = false
  launchSync = 'synced'
  holdLaunch = true
  click('.launch')
  await wait(() => releaseLaunch, 'Delayed launch')
  change('#installDir', 'D:\\other')
  releaseLaunch()
  await until('.test-gateway:enabled')
  check(q('.launcher').hidden && q(feedback).hidden && !q('dialog[open]') && !q('.toast').innerText.includes('已同步'),
    'A late launch changed sync state after switching directories')
}

async function gatewaySettings() {
  const test = '.test-gateway', feedback = '.gateway-feedback'
  const settled = () => until('.gateway-feedback:not([hidden])')
  await until('.installed:not([hidden])')
  checkSimpleInstaller()
  check(!q('.launcher').hidden, 'Missing persistent launcher directory')
  click('.open-launcher')
  await wait(() => lastFolder === 'D:\\OrcaBox\\bin', 'Locate persistent launcher')
  check(!q('#zipPath').value && q('.window .primary').disabled, 'Expected installation without an update ZIP')
  check(q('.credentials summary').innerText.includes('密钥已保存') && !q('#apiKey').value, 'Secret presence not displayed safely')
  click('.credentials summary')
  check(!requests.length && q('#testHint').innerText.includes('不发送消息'), 'Unexpected automatic test or missing disclosure')
  click(test)
  await settled()
  check(q(feedback).textContent === '模型列表可用', 'Missing model list result')
  const first = requests[0]
  check(first.path === '/api/gateway/test' && first.data.installDir === snapshot.defaultInstallDir &&
    !first.data.apiKey && !first.data.gateway, 'Saved secret was not reused on the server')
  enter('#apiKey')
  check(requests.length === 1, 'Empty edit attempted a save')
  change('#gateway', 'https://saved.test/v1/messages/')
  click(test)
  await settled()
  check(requests.length === 2 && !requests[1].data.apiKey, 'Equivalent service route rejected')
  change('#gateway', 'https://new.test/v1')
  click(test)
  await pause(1000)
  check(requests.length === 2 && q(feedback).innerText.includes('重新填写'), 'Reused a stored key at a new endpoint')
  change('#zipPath', 'D:\\good.zip')
  await until('.window .primary:enabled')
  click('.window .primary')
  check(!lastTask && !q('dialog[open]'), 'Update sent a stored key to a new endpoint')
  change('#zipPath', '')
  await until('.test-gateway:enabled')
  change('#apiKey', 'do-not-echo')
  change('#gateway', 'https://bad.test/?key=forbidden')
  click(test)
  check(requests.length === 2 && q(feedback).innerText.includes('查询参数'), 'Embedded credentials passed validation')
  change('#gateway', 'https://error.test')
  click(test)
  await settled()
  check(q(feedback).classList.contains('failed') && !document.body.innerText.includes('do-not-echo'), 'Error echoed credentials')
  change('#gateway', 'https://missing.test')
  click(test)
  await settled()
  check(q(feedback).innerText.includes('404'), 'Lost safe model endpoint diagnostic')
  await wait(() => !q('#apiKey').value, 'Failed probe prevented local save')
  check(requests.at(-1).path === '/api/gateway' && q(feedback).innerText.includes('已保存') && q(feedback).innerText.includes('404'),
    'Save hid the failed probe or failed probe hid save confirmation')
  change('#apiKey', 'do-not-echo')
  change('#gateway', 'https://slow.test')
  click(test)
  check(q(test).disabled, 'Test can run concurrently with save')
  change('#gateway', 'https://new.test/v1')
  check(requests.at(-1).signal.aborted, 'Input did not cancel a stale test')
  releaseGateway()
  await new Promise(resolve => setTimeout(resolve, 25))
  check(q(feedback).hidden && !q(test).disabled, 'Stale test replaced newer credentials')
  const beforeAutosave = requests.length
  await wait(() => !q('#apiKey').value, 'URL and key did not save automatically')
  check(requests.length === beforeAutosave + 1, 'Intermediate inputs triggered extra writes')
  check(requests.at(-1).path === '/api/gateway' && requests.at(-1).data.apiKey === 'do-not-echo' &&
    requests.at(-1).data.gateway === 'https://new.test/v1', 'Incorrect service save request')
  check(q('#gateway').placeholder === snapshot.gateway && !q('#apiKey').value && !q('#gateway').value, 'Saved fields were not cleared')
  check(q(feedback).innerText.includes('打开 Orca') && q(feedback).innerText.includes('新建聊天') &&
    !q('dialog[open]'), 'Missing restart instructions or unexpected dialog')
  check(document.documentElement.scrollWidth <= innerWidth, 'Service options overflow the window')
  snapshot.detectedState.orcaRunning = true
  change('#apiKey', 'replacement')
  enter('#apiKey')
  await until('dialog[open] .restart-message')
  check(requests.at(-1).data.gateway === '' && requests.at(-1).data.apiKey === 'replacement' &&
    q('#gateway').placeholder === 'https://new.test/v1' && !q('#apiKey').value, 'Key rotation replaced stored gateway')
  await until('dialog[open] .restart-message')
  check(q('dialog').innerText.includes('服务配置已保存') && !q('dialog').innerText.includes('replacement') &&
    document.activeElement === q('dialog [data-close]') && !launches.length, 'Unsafe restart prompt after saving')
  check(q('dialog').scrollWidth <= q('dialog').clientWidth, 'Restart dialog overflows')
  click('dialog [data-close]')
  await closed()
  check(!launches.length && q(feedback).innerText.includes('已保存'), 'Deferring restart affected save or closed Orca')
  click('.launch')
  await until('dialog[open] .restart-message')
  check(launches.length === 1 && Object.keys(launches[0]).join() === 'installDir', 'Launch bypassed consent')
  click('dialog .primary')
  click('dialog .primary')
  const cancel = new Event('cancel', {cancelable: true})
  q('dialog').dispatchEvent(cancel)
  check(cancel.defaultPrevented && q('dialog [data-close]').disabled && q('dialog .primary').disabled &&
    q('dialog').innerText.includes('等待 Orca 退出'), 'Unprotected restart or missing wait instructions')
  check(launches.length === 2 && launches[1].restart && launches[1].installDir === snapshot.defaultInstallDir &&
    Object.keys(launches[1]).length === 2, 'Duplicate restart, incorrect directory or leaked settings')
  releaseLaunch()
  await until('dialog[open] .error:not([hidden])')
  check(q('dialog .error').innerText.includes('未强制关闭') && !q('dialog [data-close]').disabled, 'Cannot recover from failed restart')
  click('dialog .primary')
  await closed()
  check(launches.length === 3 && launches[2].restart && q('.toast').innerText.includes('新建聊天'), 'Restart retry failed')
  change('#gateway', 'https://slow.test')
  change('#apiKey', 'pending-secret')
  enter('#apiKey')
  check(q('#apiKey').readOnly && q(test).disabled, 'Concurrent saves possible')
  change('#installDir', 'D:\\other')
  releaseGateway()
  await until('.test-gateway:enabled')
  check(q(feedback).hidden && !q('#apiKey').value && !q('#gateway').value, 'Directory change retained state')
  check(!q('.credentials').innerHTML.includes('foreign.test') && !q('.credentials summary').innerText.includes('密钥已保存'),
    'Untrusted installation exposed cached credentials')
  const count = requests.length
  click(test)
  check(requests.length === count, 'Selected directory authorized reuse of another installation key')
  change('#gateway', 'https://manual.test')
  change('#apiKey', 'manual-key')
  click(test)
  await settled()
  check(requests.at(-1).data.installDir === '' && requests.at(-1).data.apiKey === 'manual-key', 'Manual key did not work outside active directory')
  change('#installDir', snapshot.defaultInstallDir)
  await until('.test-gateway:enabled')
  check(!q('#apiKey').value && q('#gateway').placeholder === 'https://new.test/v1', 'Wrong credentials after returning to saved installation')
}

async function nativeUpgrade() {
  await until('#zipPath')
  check(q('.location').hidden && q('h1').textContent.includes('更新'), 'New local desktop requires a separate install directory')
  change('#zipPath', 'agents-only')
  await until('.window .primary:enabled')
  checkSimpleInstaller()
  click('.window .primary')
  await until('dialog[open] form')
  check(!lastTask && q('dialog').innerText.includes('确认退出并更新'), 'Active desktop closed without consent')
  click('dialog [data-close]')
  await closed()
  check(!lastTask, 'Cancel still started an update')
  click('.window .primary')
  submit()
  await until('dialog .success')
  checkInstallDefaults()
  check(lastTask.data.closeOrca && lastTask.data.upgradeOrca && lastTask.data.useInstalledOrca &&
    !lastTask.data.backupOrcaData && !('installDir' in lastTask.data), 'Incorrect native update options')
  check(!q('dialog .output').textContent.includes(snapshot.defaultInstallDir) && q('dialog .output').textContent.includes('1.4.326'),
    'Native update showed a separate desktop directory')
  await complete()
  check(q('.backup').hidden && q('.location').hidden, 'Unrequested backup or extra directory after native update')
}

async function upgrade() {
  await until('#zipPath')
  checkSimpleInstaller()
  check(q('.location').hidden, 'Extra installation directory exposed')
  check(q('.backup').innerText.includes('1.4.322') && q('.backup').innerText.includes('已备份'), 'Existing backup hidden')
  click('.open-backup')
  await wait(() => lastFolder === snapshot.detectedState.orcaBackupDir, 'Open backup directory')
  change('#zipPath', 'new')
  await until('.window .primary:enabled')
  checkSimpleInstaller()
  check(q('.window .primary').innerText.includes('更新本机 Orca'), 'Upgrade was omitted from the action label')
  check(document.documentElement.scrollWidth <= innerWidth, 'Upgrade overflows the window')
  if (innerWidth > 670) check(q('.window .primary').getBoundingClientRect().bottom < innerHeight, 'Upgrade pushed action below the fold')
  for (const zip of ['same', 'older', 'extensions', 'unregistered']) {
    change('#zipPath', zip)
    await until('.window .primary:enabled')
    checkSimpleInstaller()
    check(!q('.window .primary').innerText.includes('更新本机 Orca'), 'Upgrade offered for ' + zip)
    click('.window .primary')
    await until('.result-actions .link:enabled')
    checkInstallDefaults()
    check(!lastTask.data.upgradeOrca && !lastTask.data.closeOrca, 'Unexpected upgrade request for ' + zip)
    check(lastTask.data.useInstalledOrca === (zip !== 'unregistered'), 'Incorrect desktop reuse for ' + zip)
    click('.result-actions .link')
    await until('dialog .stopped')
    click('dialog [data-close]')
    await closed()
  }
  registered.running = false
  change('#zipPath', 'newer')
  await until('.window .primary:enabled')
  click('.window .primary')
  await until('dialog .success')
  click('dialog .result-actions .primary')
  await complete()
  checkInstallDefaults()
  check(lastTask.data.upgradeOrca && !lastTask.data.closeOrca && lastTask.data.useInstalledOrca, 'Upgrade choices missing')
  check(q('.installed .tag').innerText.includes('本机 Orca 1.4.326'), 'Incorrect upgraded version')
  check(!q('#zipPath').value, 'Upgrade choice persisted after install')
  checkSimpleInstaller()
  click('.rollback')
  releaseLaunch()
  await new Promise(resolve => setTimeout(resolve, 25))
  check(q('dialog .error').hidden, 'Late launch error leaked into the rollback dialog')
  check(q('dialog').innerText.includes('本机 Orca 不会降级'), 'Rollback scope not disclosed')
  submit()
  await complete()
  check(lastTask.route === '/api/rollback' && Object.keys(lastTask.data).join() === 'installDir', 'Rollback included upgrade options')
}

async function removePersonalExtension() {
  click('#home .chip button')
  submit()
  await closed()
  check(!q('#home .chip'), 'Personal extension not removed')
}

async function extensions() {
  click('#home .extras button')
  click('dialog [data-kind=mcp]')
  check(!!q('[value=npm]') === online, 'Wrong online sources')
  change('dialog [name=source]', 'http')
  change('dialog [name=target]', 'https://example.com/mcp')
  change('dialog [name=name]', 'bad')
  submit()
  await until('dialog .error:not([hidden])')
  check(!q('dialog form').inert && q('dialog [name=target]').value === 'https://example.com/mcp', 'Lost form after API rejection')
  change('dialog [name=name]', unsafe)
  submit()
  await closed()
  check(!q('.unexpected') && q('#home .chip').innerText.includes('<img'), 'Extension name not escaped')
  check(lastAdded.source === 'http' && !lastAdded.args && !lastAdded.entry, 'Hidden controls submitted')
  await removePersonalExtension()
  if (online) {
    click('#home .extras button')
    click('dialog [data-kind=mcp]')
    change('dialog [name=source]', 'npm')
    change('dialog [name=name]', 'Documents')
    change('dialog [name=target]', longMCP)
    submit()
    await closed()
    check(lastAdded.kind === 'mcp' && lastAdded.source === 'npm' && lastAdded.target === longMCP, 'Wrong npm MCP saved')
    click('.dock .primary')
    await until('.result-actions .link:enabled')
    check(q('dialog').innerText.includes('保留已下载'), 'Missing download retention notice')
    click('.result-actions .link')
    await until('.stopped')
    check(lastTask.cancelled && !lastTask.data.agentIds.length, 'Cancel or extension-only request failed')
    check(q('dialog .resume') && q('dialog .message').innerText.includes('26.0 MB'), 'Cancelled pack cannot be resumed')
    click('dialog .resume')
    await checkDependencies(longMCP, '已就绪 107 / 301，已校验并复用 103 个', 107, 301)
    await complete()
    check(lastTask.data.packType === 'update-ext' && !lastTask.data.agentIds.length, 'Resumed extension package changed selection')
    await removePersonalExtension()
  }
}

async function edit() {
  click('nav button:last-child')
  await until('#admin:not([hidden])')
  click('#admin .add')
  await until('dialog[open]')
  change('dialog [name=name]', 'Documentation')
  change('dialog [name=target]', 'C:\\test')
  submit()
  await closed()
  check(q('[role=switch]').checked, 'Builtin not enabled')
  click('[role=switch]')
  await wait(() => !admin.presets[0].extraIds.length, 'disable builtin')
  if (online) check(!q('#default-service'), 'Default gateway editable outside intranet')
  else change('#default-service', 'https://example.org/v1')
  click('.copy')
  await until('dialog[open]')
  change('dialog [name=name]', 'Team')
  submit()
  await closed()
  check(admin.presets[1].gateway === (online ? '' : 'https://example.org/v1'), 'Gateway edit lost')
  for (const output of ['C:\\out\\app.exe', 'C:\\out\\app.zip', '/tmp/OrcaBox.ZIP']) {
    distributionPath = output
    click('#admin .dock .primary')
    await until('dialog[open]')
    submit()
    await until('dialog .success')
    const info = q('dialog .message').innerText
    check(q('dialog .output').textContent === output, 'Distribution output missing')
    if (output.endsWith('.exe')) check(info.includes('当前方案') && !info.includes('builtin.orcabox'), 'Single file shown as an archive')
    else check(['完整解压至独立目录', '保持文件名不变', 'builtin.orcabox', '同一目录', '可信来源', '自定义内容'].every(part => info.includes(part)), 'Distribution archive instructions missing')
    await complete()
  }
}

function testBackgroundWindow() {
  const beacons = []
  navigator.sendBeacon = path => { beacons.push(path); return true }
  const id = stream => new URL(stream.url, location.href).searchParams.get('window')
  const original = windows[0]
  check(windows.length === 1 && /^[a-f0-9]{32}$/.test(id(original)), 'Missing dedicated window connection')
  document.dispatchEvent(new Event('freeze'))
  check(beacons.at(-1) === '/api/app/heartbeat?window=' + id(original) + '&background=1',
    'Background transition did not request reconnection grace')
  original.readyState = EventSource.CONNECTING
  document.dispatchEvent(new Event('resume'))
  check(windows.length === 1, 'Resume duplicated a reconnecting stream')
  if (!document.hidden) check(heartbeats.at(-1) === '/api/app/heartbeat?window=' + id(original),
    'Foreground resume did not refresh the window lease')
  original.close()
  document.dispatchEvent(new Event('visibilitychange'))
  check(windows.length === 2 && id(original) === id(windows[1]), 'Failed to reopen a disconnected stream')
  window.dispatchEvent(new PageTransitionEvent('pagehide'))
  check(windows[1].readyState === EventSource.CLOSED && beacons.at(-1) === '/api/app/bye?window=' + id(original),
    'Closing did not release this window')
  window.dispatchEvent(new PageTransitionEvent('pageshow', {persisted: true}))
  check(windows.length === 3 && id(windows[2]) !== id(original), 'Restored page reused a closed window ID')
  check(!beacons.some(url => url.includes('#') || url.includes('token=')), 'Lifecycle request exposed the token')
}

async function run() {
  await until('#home')
  check(document.documentElement.scrollWidth <= innerWidth, 'Horizontal overflow on initial screen')
  if (pausedInstall) return testWaiting()
  if (scenario === 'autosave') return firstRunAutosave()
  if (scenario === 'gateway') return gatewaySettings()
  if (scenario === 'sync') return gatewaySync()
  if (scenario === 'upgrade') return upgrade()
  if (scenario === 'native') return nativeUpgrade()
  if (scenario !== 'normal') return testPending()
  if (online) await pack()
  else await install()
  check(!location.hash && sessionStorage.getItem('orcabox.token') === 'test', 'Session handling failed')
  check(document.documentElement.scrollWidth <= innerWidth, 'Horizontal overflow on home')
  await extensions()
  if (isAdmin) await edit()
  else check(!q('#admin') && !q('nav button'), 'Admin view exposed')
  check(document.documentElement.scrollWidth <= innerWidth, 'Horizontal overflow')
  testBackgroundWindow()
}

addEventListener('load', () => run().then(
  () => { document.body.textContent = 'PASS' },
  error => { document.body.textContent = error.stack }
))
