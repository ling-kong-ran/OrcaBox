// Served only by ui.test.mjs. No test fixtures are embedded in the apps.
const params = new URLSearchParams(location.search)
const isAdmin = params.get('role') === 'admin', online = params.get('view') === 'online-packer'
const platform = {targetOS: 'windows', targetArch: 'amd64'}
const admin = {activeId: 'default', presets: [{id: 'default', name: '默认方案', gateway: '', extraIds: []}], builtins: []}
const snapshot = {
  ruleFileNames: ['agents.md', 'claude.md', 'gemini.md', 'agents.override.md'],
  appKind: params.get('view'), role: params.get('role'), ...platform,
  defaultInstallDir: 'D:\\OrcaBox', defaultOutputDir: 'C:\\out', extras: [],
  zipPath: isAdmin ? '' : 'D:\\good.zip',
  admin: isAdmin ? admin : null, cacheBytes: 3500, gateway: '',
  guideDismissed: !['guide', 'guide-empty', 'guide-installed', 'active', 'resume'].includes(params.get('scenario'))
}
const agents = ['claude-code', 'codex', 'pi', 'opencode', 'antigravity', 'deepseek-harness'].map(id => ({
  name: id.replace('-', ' '), id, available: true, featured: true, chat: true, recommended: ['claude-code', 'pi'].includes(id)
}))
const unsafe = '"><img class=unexpected src=bad>'
const catalog = {agents: [...agents, {id: 'extra', name: unsafe, available: false}], syncedAt: new Date().toISOString()}
const manifest = {...platform, packType: 'full', orca: {version: '1.2.3'}, agents: [{id: 'pi', name: unsafe, version: '2.0'}]}
const registered = {version: '1.4.324', upgradeAvailable: true, running: true}
const nativeConfig = {applied: ['Claude Code'], needsModel: ['Pi'], skipped: ['Kiro'], failed: ['Codex'], backedUp: true}
let lastTask, lastAdded, lastFolder, listReads = 0
let holdPicker = false, aborted = false, pickerId, cancelledId
const requests = []
const launches = []
const windows = []
const heartbeats = []
let releaseGateway, releaseLaunch, saveSync, launchSync, holdLaunch = false, failRefresh = false
let onlyOneModel = false
const scenario = params.get('scenario')
let guideSaves = 0, desktopChecks = 0
const agentDefaults = scenario === 'agent-defaults'
const zipInventory = scenario === 'zip-inventory'
const bundled = [
  {id: 'alpha', name: 'Alpha 助手', version: '1.2'},
  {id: 'beta', name: 'Beta 助手', version: '2.0'},
  {id: 'custom-agent', name: '自定义 ' + unsafe, version: '3.4.5'}
]
const dialogModels = ['dialog-model', 'dialog-restart'].includes(scenario)
const missingModel = {applied: ['已配置助手'], needsModel: ['内网助手', '工作助手']}
const fullModel = 'Org/Team/部门 Model [ver=2.3] (Beta)+a @Group'
let holdModels = false, holdSave = false, releaseSave, denyModels = false, wrongDestination = false
const pausedInstall = ['waiting', 'waiting-replay', 'stop-orca', 'committing'].includes(scenario)
const commands = [], streams = []
let installCount = 0, distributionPath
const original = {packType: 'full', targetOS: 'darwin', targetArch: 'arm64', agentIds: ['codex'], outputDir: 'D:\\saved'}
let rejectStart = scenario === 'resume', failTask = scenario === 'resume' || scenario === 'active'
if (scenario === 'guide' || scenario === 'guide-skipped') {
  snapshot.guideDismissed = scenario === 'guide-skipped'
  if (!online) snapshot.zipPath = 'D:\\good.zip'
} else if (scenario === 'guide-empty') {
  snapshot.zipPath = ''
} else if (scenario === 'desktop-issue') {
  snapshot.desktopIssue = 'Orca 主程序未通过数字签名验证（0x80096010）'
  snapshot.zipPath = 'D:\\good.zip'
} else if (scenario === 'plugin-review') {
  snapshot.detectedState = {...manifest, installDir: snapshot.defaultInstallDir, installedAt: '2026-01-01T00:00:00Z',
    documentSync: {rule: {files: 15, backups: 2, failed: 1},
      role: {files: 24, backups: 3, failed: 0, fallbacks: 1, skillNames: {auditor: 'role-auditor'}}, command: {files: 20, backups: 0, failed: 0, fallbacks: 2}},
    extensions: [{kind: 'rule', name: '团队规范'}, {kind: 'role', name: unsafe, alias: 'auditor'}, {kind: 'command', name: '纪要', alias: 'minutes'}],
    plugins: [{id: 'plugin-team', key: 'local.team', name: unsafe, state: 'approval', access: [unsafe], contentHash: 'a'.repeat(64)}]}
} else if (agentDefaults) {
  catalog.agents.push(...bundled.map(a => ({...a, available: true, platforms: a.id === 'beta' ? ['linux'] : undefined})))
  if (isAdmin) admin.presets.push({id: 'old', name: '旧方案', defaultAgentIds: ['unknown-agent']})
  else snapshot.defaultAgentIds = ['alpha', 'beta', 'custom-agent', 'missing']
} else if (zipInventory) {
  snapshot.zipPath = 'single-agent'
  snapshot.gateway = 'https://saved.test/v1'
  snapshot.detectedState = {
    ...manifest, agents: [{...bundled[0], version: '1.1'}, bundled[1], {id: 'other', name: '历史助手'}],
    installDir: snapshot.defaultInstallDir, installedAt: '2026-01-01T00:00:00Z',
    gateway: snapshot.gateway, hasApiKey: true, orcaRunning: true, nativeConfig: {failed: ['历史助手']}
  }
} else if (pausedInstall) {
  snapshot.zipPath = 'D:\\good.zip'
  if (scenario !== 'waiting') snapshot.taskId = 'id'
} else if (scenario === 'catalog-cache' || scenario === 'catalog-search') {
  snapshot.zipPath = ''
  snapshot.gateway = 'https://cached.test'
  const saved = {gateway: snapshot.gateway, model: 'team/beta', models: ['team/alpha', 'team/beta']}
  if (scenario === 'catalog-search') {
    saved.catalogReady = true
    saved.models.push(...Array.from({length: 20}, (_, i) => 'group/area/' + i))
  }
  if (isAdmin) snapshot.detectedState = {...saved, ...manifest, installDir: snapshot.defaultInstallDir,
    installedAt: '2026-01-01T00:00:00Z', hasApiKey: true, orcaRunning: true}
  else Object.assign(snapshot, saved, {hasPendingService: true})
} else if (scenario === 'autosave') {
  snapshot.zipPath = ''
} else if (dialogModels || ['gateway', 'sync', 'model', 'agent-scope', 'guide-installed'].includes(scenario)) {
  snapshot.zipPath = ''
  snapshot.gateway = 'https://saved.test/v1'
  snapshot.detectedState = {
    ...manifest, installDir: snapshot.defaultInstallDir, installedAt: '2026-01-01T00:00:00Z',
    hasApiKey: true, hasLauncher: true, gateway: snapshot.gateway
  }
  if (scenario === 'sync') Object.assign(snapshot.detectedState, {gatewaySync: 'pending', nativeConfig})
  if (scenario === 'agent-scope') {
    Object.assign(snapshot.detectedState, {agents: agents.slice(0, 3), serviceAgentIds: ['claude-code', 'codex', 'pi'],
      orcaRunning: true, nativeConfig: {applied: ['Claude Code', 'Pi'], failed: ['Codex']}})
    if (!isAdmin) snapshot.zipPath = 'good'
  }
  if (scenario === 'dialog-restart') {
    if (isAdmin) snapshot.targetOS = 'linux'
    Object.assign(snapshot.detectedState, {gatewaySync: 'failed', nativeConfig: missingModel, orcaRunning: true})
  }
  if (scenario === 'model') {
    snapshot.model = snapshot.detectedState.model = 'team/original'
    snapshot.detectedState.nativeConfig = {applied: ['Claude Code', 'Pi']}
  }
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
  if (scenario === 'plugin-review') requests.push({path, data})
  if ('onlyAgentIds' in data) throw new Error('ZIP inventory leaked into shared gateway scope')
  const serviceKeys = Object.keys(data)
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
    case '/api/guide/dismiss':
      if (opts.method !== 'POST' || Object.keys(data).length) throw new Error('Guide sent private settings')
      snapshot.guideDismissed = true
      guideSaves++
      break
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
      if (dialogModels) {
        if (!data.restart) body.restartRequired = true
        else body.gatewaySync = 'synced'
        break
      }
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
      if (scenario === 'gateway' || scenario === 'normal' || scenario === 'agent-scope' || zipInventory) {
        if (!data.restart) body.restartRequired = true
        else if (scenario === 'gateway' && launches.length === 2) {
          await new Promise(resolve => { releaseLaunch = resolve })
          return new Response(JSON.stringify({error: 'Orca 仍在运行，未强制关闭'}), {status: 400})
        }
        break
      }
      await new Promise(resolve => { releaseLaunch = resolve })
      return new Response(JSON.stringify({error: '迟到的启动错误'}), {status: 400})
    case '/api/gateway/catalog': {
      const previous = snapshot.detectedState || snapshot
      if (opts.method !== 'POST' || serviceKeys.join() !== 'installDir' ||
        data.installDir !== (snapshot.detectedState?.installDir || '') || (!previous.hasApiKey && !snapshot.hasPendingService)) {
        throw new Error('Catalog called without a saved account, or request contained extra fields')
      }
      requests.push({path, data, signal: opts.signal})
      if (holdModels || previous.gateway === 'https://delayed.test') await new Promise(resolve => { releaseGateway = resolve })
      if (denyModels) return new Response('{"error":"密钥已失效，请重新填写"}', {status: 400})
      if (previous.gateway === 'https://missing.test') {
        return new Response('{"error":"网关未提供模型列表（HTTP 404），请检查服务地址和接口前缀"}', {status: 400})
      }
      let models = ['team/alpha', 'team/beta']
      if (scenario === 'catalog-search') models = []
      if (dialogModels) models = onlyOneModel ? [fullModel] : [fullModel, fullModel.toLowerCase(), '内网/模型-1']
      if (scenario === 'autosave' && !isAdmin) models = ['draft-model']
      if (scenario === 'model') models = onlyOneModel || previous.gateway === 'https://single.test'
        ? ['team/only'] : ['custom.01+test', '团队/中文模型:3@a_b-2', 'Org/Zone/Name [rev=2]', 'org/Zone/Name [rev=2]']
      const model = previous.model ? (models.includes(previous.model) ? previous.model : '') : models.length === 1 ? models[0] : ''
      if (scenario === 'model' || dialogModels) {
        models = [...models, models[0], unsafe, 'https://example.com', '-x', 'a'.repeat(505), 'test//foo', 'bad\u0000id', 'hidden\u202econtrol']
      }
      if (data.installDir) {
        const next = {...previous, models, model, catalogReady: true}
        if (zipInventory) Object.assign(next, {allAgentSettings: true,
          nativeConfig: {applied: bundled.map(a => a.name)}})
        if (scenario === 'agent-scope') Object.assign(next, {allAgentSettings: true,
          nativeConfig: {applied: ['Pi', 'Claude Code', 'OpenCode', 'Aider', 'Crush'], catalogApplied: ['Pi', 'Claude Code', 'OpenCode', 'Aider', 'Crush'],
            launchKey: ['Crush'], requiresAccount: ['额外助手'], catalogLimited: ['Aider', 'Crush'], protocolLimited: ['Antigravity']}})
        if (wrongDestination) next.installDir = 'D:\\different'
        if (scenario === 'model' || dialogModels) {
          next.nativeConfig = model ? {
            applied: ['内网助手', '工作助手'], backedUp: true, catalogApplied: ['内网助手'], catalogLimited: ['工作助手']
          } : missingModel
          next.gatewaySync = previous.orcaRunning ? 'synced' : 'pending'
        }
        body.detectedState = next
        if (!opts.signal.aborted && !wrongDestination) snapshot.detectedState = next
      } else {
        body = {hasPendingService: true, gateway: previous.gateway, model, models, catalogReady: true}
        if (!opts.signal.aborted) Object.assign(snapshot, body)
      }
      break
    }
    case '/api/gateway/test': case '/api/gateway': {
      if (opts.method !== 'POST' || serviceKeys.sort().join() !== ('model' in data ? 'apiKey,gateway,installDir,model' : 'apiKey,gateway,installDir')) {
        throw new Error('Invalid service request')
      }
      requests.push({path, data, signal: opts.signal})
      if (path === '/api/gateway/test') {
        if (data.installDir || !data.apiKey || !data.gateway) throw new Error('Unexpected test outside active installation')
        body.message = '模型列表可用'
        break
      }
      if (data.gateway === 'https://error.test') return new Response(JSON.stringify({error: 'Unexpected ' + data.apiKey}), {status: 400})
      if (data.gateway === 'https://slow.test') await new Promise(resolve => { releaseGateway = resolve })
      if (data.apiKey && data.model !== undefined) throw new Error('Old model sent with replacement credentials')
      const previous = snapshot.detectedState || snapshot
      const models = data.apiKey ? [] : previous.models || []
      const model = data.apiKey ? '' : data.model
      if (!data.installDir) {
        if (snapshot.detectedState || !data.gateway || (!data.apiKey && !(snapshot.hasPendingService && data.gateway === snapshot.gateway))) {
          throw new Error('Invalid first-run service save')
        }
        body = {hasPendingService: true, gateway: data.gateway, model, models}
        if (!opts.signal.aborted) Object.assign(snapshot, body)
      } else {
        body.detectedState = {...snapshot.detectedState, hasApiKey: true, gateway: data.gateway || snapshot.gateway, model, models}
        if (scenario === 'model') body.detectedState.nativeConfig = model
          ? {applied: ['内网助手', '工作助手'], backedUp: true, catalogApplied: ['内网助手'], catalogLimited: ['工作助手']} : missingModel
        if (scenario === 'sync') body.detectedState.gatewaySync = saveSync
        if (dialogModels) {
          if (holdSave) await new Promise(resolve => { releaseSave = resolve })
          body.detectedState.nativeConfig = {applied: ['内网助手', '工作助手'], backedUp: true}
          body.detectedState.gatewaySync = body.detectedState.orcaRunning ? 'synced' : 'pending'
        }
        if (!opts.signal.aborted) {
          snapshot.detectedState = body.detectedState
          snapshot.gateway = body.detectedState.gateway
          snapshot.model = body.detectedState.model
        }
      }
      break
    }
    case '/api/extension-document':
      if (data.kind !== 'rule' || data.filename !== 'AGENTS.md') throw new Error('Wrong import category')
      body = {name: '团队规范', content: data.content, alias: '', description: ''}
      break
    case '/api/plugin/review': {
      const p = snapshot.detectedState.plugins[0]
      if (data.id !== p.id || data.contentHash !== p.contentHash || data.approve !== true ||
        Object.keys(data).length !== 3 || opts.method !== 'POST') throw new Error('Wrong review payload')
      p.state = 'installed'
      body = {detectedState: snapshot.detectedState}
      break
    }
    case '/api/inspect':
      if (scenario === 'desktop-issue') {
        body = {manifest, desktopIssue: desktopChecks++ ? '' : snapshot.desktopIssue}
        if (!body.desktopIssue) body.registeredOrca = registered
      } else if (scenario === 'plugin-review') {
        body = {manifest, detectedState: structuredClone(snapshot.detectedState)}
      } else if (zipInventory) {
        const next = {...manifest, agents: data.zipPath === 'single-agent' ? [bundled[0]] : bundled}
        if (data.zipPath === 'extensions') Object.assign(next, {packType: 'update-ext', agents: [], skills: [{name: '指南'}]})
        if (data.zipPath === 'desktop') delete next.agents
        body = {manifest: data.zipPath ? next : null, detectedState: snapshot.detectedState}
      } else if (data.zipPath === 'bad') {
        body.error = '离线包无效'
        status = 400
      } else if (data.zipPath === 'wrong-platform') {
        body = {manifest: {...manifest, targetOS: 'linux'}}
      } else if (['gateway', 'sync', 'model'].includes(scenario) && data.installDir !== snapshot.defaultInstallDir) {
        body = {detectedState: {...snapshot.detectedState, installDir: data.installDir, gateway: 'https://foreign.test', model: 'other/private'}}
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
          gatewaySync: isAdmin ? 'pending' : 'failed', hasApiKey: true, gateway: snapshot.gateway, nativeConfig
        })
        if (scenario === 'agent-scope') Object.assign(snapshot.detectedState, {
          agents: agents.slice(0, 3), serviceAgentIds: ['pi'], reusedOrcaVersion: '1.4.327',
          nativeConfig: {applied: ['Pi'], catalogApplied: ['Pi']}
        })
        if (scenario === 'dialog-model') Object.assign(snapshot.detectedState, {
          gatewaySync: 'failed', hasApiKey: true, gateway: snapshot.gateway, nativeConfig: missingModel,
          reusedOrcaVersion: '1.4.333', orcaRunning: isAdmin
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
  if (!settings.closeOrca) check(!('stopOrcaBackground' in settings), 'Install included unconfirmed permission to stop Orca')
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

async function testCommit() {
  await wait(() => streams.length, 'Reconnected install stream')
  const source = streams[0], cancel = q('.cancel-task')
  const emit = (seq, percent, committing, status = 'running') => source.onmessage({
    lastEventId: String(seq), data: JSON.stringify({
      kind: isAdmin ? 'install' : 'rollback', status, percent, committing, message: status === 'error' ? '写入失败' : '写入文件'
    })
  })
  await emit(1, 68, false)
  check(!cancel.disabled && !cancel.hidden && q('.committing').hidden, 'Progress percentage disabled cancellation')
  click('.cancel-task')
  check(cancel.disabled && cancel.innerText.includes('正在取消') && commands.length === 1, 'Cancellation was not pending')
  if (!isAdmin) {
    commands[0].respond(409)
    await pause(10)
    check(cancel.disabled && !cancel.innerText.includes('正在取消'), 'Conflict left cancellation pending')
  }
  await emit(2, isAdmin ? 69 : 60, true)
  if (isAdmin) commands[0].respond(503)
  await pause(10)
  check(cancel.disabled && cancel.hidden && q('dialog .error').hidden && !q('dialog').innerText.includes('正在取消') &&
    q('.committing').innerText.includes('正在写入，请勿关闭安装器'), 'Commit raced cancellation')
  source.readyState = EventSource.CONNECTING
  source.onerror()
  source.readyState = EventSource.OPEN
  source.onopen()
  await emit(1, 45, false)
  await emit(3, 71)
  click('.cancel-task')
  check(commands.length === 1 && cancel.disabled && cancel.hidden && !q('.committing').hidden &&
    q('.meter progress').value === 71 && q('dialog .error').hidden, 'Reconnect rearmed cancellation during commit')
  await emit(4, 71, undefined, 'error')
  check(!q('.committing') && q('dialog .message').innerText.includes('写入失败') &&
    !q('dialog').innerText.includes('取消'), 'Actual commit failure was masked')
}

async function testStopBackground() {
  await wait(() => streams.length, 'Restored install stream')
  const source = streams[0]
  const stop = '.stop-orca', retry = '.retry-install', cancel = '.cancel-task'
  const emit = (seq, retryId, canStopOrca, status = 'waiting') => source.onmessage({
    lastEventId: String(seq),
    data: JSON.stringify({kind: 'install', status, percent: 65, message: 'Orca 后台仍占用文件。', logLine: '等待退出', retryId, canStopOrca})
  })
  const checkCommand = (index, expected) => {
    const command = commands[index]
    check(commands.length === index + 1 && command.path === '/api/tasks/id/retry' && command.method === 'POST' &&
      JSON.stringify(command.data) === JSON.stringify(expected), 'Stop consent was lost or reused')
  }
  await emit(1, 'running-token', true, 'running')
  check(!q(stop), 'Running task offered a process stop')
  await emit(2, '  ', true)
  check(!q(stop) && q(retry).disabled, 'Empty retry ID offered a stop')
  await emit(3, 'unknown', 'true')
  check(!q(stop) && q(retry).textContent === '已退出，继续安装', 'Non-boolean capability offered a stop')
  await emit(4, 'first', true)
  const stale = q(stop)
  check(stale.offsetHeight && !stale.disabled && stale.innerText === '结束 Orca 后台并继续安装' &&
    q(retry).innerText === '仅重新检查' && !q(cancel).disabled, 'Missing stop and recheck choices')
  check(q('#stop-risk').innerText.includes('本次更新涉及的 Orca 后台进程') &&
    q('#stop-risk').innerText.includes('未保存的工作可能丢失') && stale.getAttribute('aria-describedby').includes('stop-risk'),
    'Scope or data-loss warning missing')
  check(q('dialog').scrollWidth <= q('dialog').clientWidth && document.activeElement !== stale, 'Stop overflows or is focused by default')
  source.readyState = EventSource.CONNECTING
  stale.click()
  source.onerror()
  stale.click()
  check(!commands.length && stale.disabled && q(retry).disabled, 'Disconnected stream accepted authorization')
  source.readyState = EventSource.OPEN
  source.onopen()
  click(retry)
  stale.click()
  checkCommand(0, {retryId: 'first'})
  await emit(5, 'second', true)
  stale.click()
  await emit(4, 'first', true)
  commands[0].respond(409)
  await pause(10)
  check(commands.length === 1 && !q(stop).disabled && q('dialog .error').hidden, 'Old stop or reply affected the next prompt')
  click(stop)
  click(stop)
  click(retry)
  checkCommand(1, {retryId: 'second', stopOrcaBackground: true})
  commands[1].respond(503)
  await until('.retry-install:enabled')
  click(retry)
  checkCommand(2, {retryId: 'second'})
  commands[2].respond(409)
  await until('dialog .error:not([hidden])')
  click(stop)
  check(commands.length === 3 && !q(stop).offsetHeight && q(retry).disabled, 'Expired permission could be reused')
  await emit(6, 'third', true)
  const revoked = q(stop)
  await emit(7, 'third', false)
  revoked.click()
  check(!q(stop) && commands.length === 3, 'Retracted permission remained available')
  await emit(8, 'fourth', true)
  if (isAdmin) {
    click(stop)
    checkCommand(3, {retryId: 'fourth', stopOrcaBackground: true})
    commands[3].respond(200)
    await emit(9, '', false, 'running')
    check(!q(stop) && q(retry).hidden && q('.meter progress').value === 65, 'Stop did not resume the current task')
    await emit(10, 'fifth', false)
    check(!q(stop) && q(retry).textContent === '已退出，继续安装', 'Authorization outlived its wait')
    click(retry)
    checkCommand(4, {retryId: 'fifth'})
    commands[4].respond(200)
    delete snapshot.taskId
    await emit(11, '', false, 'done')
    check(q('dialog .success') && !q(stop), 'Continuation did not reach installation result')
  } else {
    click(cancel)
    click(stop)
    check(commands.length === 4 && commands[3].path === '/api/tasks/id/cancel' && !Object.keys(commands[3].data).length &&
      q(stop).disabled, 'Cancellation authorized a background stop')
    commands[3].respond(200)
    delete snapshot.taskId
    await emit(9, '', false, 'cancelled')
    check(!q(stop) && q('dialog .stopped'), 'Cancellation left a process stop action')
  }
  check(streams.length === 1 && !installCount, 'Stop or cancellation restarted installation')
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
  check(q(retry).innerText === '已退出，继续安装' && !q('.stop-orca') && !q(retry).disabled && q(cancel).innerText === '取消任务', 'Waiting actions missing')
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
  await until('.test-gateway:enabled')
  check(requests.length === 2 && requests[0].data.installDir === '' && requests[0].data.apiKey === 'fresh-secret' &&
    requests[0].path === '/api/gateway' && requests[1].path === '/api/gateway/catalog', 'Fresh query did not follow a saved account')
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
  check(!lastTask.data.apiKey && requests.at(-2).data.apiKey === 'test-secret' && requests.at(-1).path === '/api/gateway/catalog' &&
    !q('#apiKey').value, 'Failed to save the key and retrieve models before installation')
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
  check(launches.length === 1 && launches[0].restart === true && launches[0].stopOrcaBackground === true &&
    launches[0].installDir === snapshot.defaultInstallDir,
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
  check(!q('dialog[open]') && !lastTask && q('.gateway-feedback').textContent.includes('OrcaBox 已保存') &&
    q('.credentials summary').textContent.includes('OrcaBox 已保存'), 'Draft pretended to install or synchronize')
  check(!document.body.innerText.includes('draft-test-secret') && !JSON.stringify(sessionStorage).includes('draft-test-secret') &&
    !JSON.stringify(localStorage).includes('draft-test-secret'), 'Draft secret in browser output')
  change('#gateway', 'https://third.test')
  click('.test-gateway')
  check(requests.length === 1 && q('.gateway-feedback').textContent.includes('重新填写'), 'Stored draft key used on another server')
  change('#gateway', isAdmin ? 'https://second.test/v1' : '')
  click('.test-gateway')
  await until('.test-gateway:enabled')
  check(requests.length === 2 && requests[1].path === '/api/gateway/catalog' && !requests[1].data.installDir &&
    Object.keys(requests[1].data).length === 1, 'Draft query sent credentials or an install path')
  if (isAdmin) {
    click('nav button:last-child')
    await until('#admin:not([hidden])')
    change('#default-service', 'https://changed-team-default.test')
    click('nav button:first-child')
    await until('#home:not([hidden])')
    check(q('#gateway').value === 'https://second.test/v1', 'Team preset replaced a saved draft')
  } else {
    await wait(() => snapshot.model === 'draft-model' && !q('#apiKey').readOnly &&
      q('.credentials summary').innerText.includes('OrcaBox 已保存'), 'First-run model was not saved')
    check(requests.length === 2 && q('#model').value === 'draft-model', 'Catalog should save the only model in one request')
  }
  change('#zipPath', 'good')
  await until('.window .primary:enabled')
  if (isAdmin) change('#apiKey', 'replacement-before-install')
  click('.window .primary')
  await complete()
  check(!lastTask.data.apiKey && lastTask.data.gateway === 'https://second.test/v1' && requests.length === (isAdmin ? 4 : 2) &&
    lastTask.data.model === (isAdmin ? '' : 'draft-model'), 'Did not reuse saved service on first install')
  if (isAdmin) {
    check(requests[2].path === '/api/gateway' && requests[2].data.apiKey === 'replacement-before-install' &&
      requests[3].path === '/api/gateway/catalog', 'Install overtook a pending save or reused the wrong catalog')
  }
}

async function testCatalogSearch() {
  await until('#model')
  if (!q('.credentials').open) click('.credentials summary')
  const model = q('#model'), input = '.model-search input'
  const choices = () => [...model.options].map(item => item.value).join(',')
  check(model.value === 'team/beta' && model.options.length === 23 && q(input), 'Missing large catalog filter')
  change(input, 'AREA/17')
  check(model.value === 'team/beta' && choices() === ',team/beta,group/area/17', 'Filter changed the default or lost the match')
  change(input, 'not-a-real-model')
  check(!requests.length && choices() === ',team/beta' && q('.model-search').innerText.includes('没有匹配项'),
    'Search sent a request or allowed arbitrary model input')
  change(input, '')
  check(choices().includes('group/area/19') && model.value === 'team/beta', 'Clear search did not restore catalog')
  click('.test-gateway')
  await until('.test-gateway:enabled')
  check(!q(input) && !model.value && model.disabled && model.options.length === 1 &&
    q('.gateway-feedback').innerText.includes('暂无可用') && !q('.gateway-feedback').innerText.includes('已保留'),
    'A confirmed empty catalog kept stale choices')
}

async function testCatalogCache() {
  await until('#model')
  if (!q('.credentials').open) click('.credentials summary')
  const model = q('#model'), key = q('#apiKey'), test = '.test-gateway'
  const settled = () => until('.test-gateway:enabled')
  const options = () => [...model.options].map(o => o.value).join(',')
  await pause(1000)
  check(!requests.length && model.value === 'team/beta' && options() === ',team/alpha,team/beta',
    'Bootstrap did not restore the model and saved catalog offline')
  change('#model', 'team/alpha')
  await wait(() => requests.length === 1 && !key.readOnly, 'Selecting cached model')
  check(requests[0].path === '/api/gateway' && requests[0].data.model === 'team/alpha' &&
    !requests[0].data.apiKey && model.value === 'team/alpha' && options() === ',team/alpha,team/beta' &&
    !q('dialog[open]'), 'Model-only save queried the gateway, forgot the list, or forced restart')
  click(test)
  await settled()
  check(model.value === 'team/alpha' && q('.gateway-feedback').innerText.includes('保留默认模型'),
    'Refresh changed a model still offered by the current gateway')
  denyModels = true
  click(test)
  await settled()
  check(q('.gateway-feedback.failed')?.innerText.includes('已保留') && model.value === 'team/alpha' &&
    options() === ',team/alpha,team/beta', 'Failed refresh dropped the last known catalog')
  denyModels = false
  key.focus()
  change('#apiKey', 'half-a-key')
  await pause(1100)
  check(requests.length === 3 && !options() && !model.value && key.value === 'half-a-key',
    'Typing leaked a partial key or retained a different account list')
  change('#apiKey', 'replacement-key')
  if (isAdmin) enter('#apiKey')
  else key.blur()
  await wait(() => requests.length === 5 && !q(test).disabled, 'Credential submission did not save then fetch')
  check(requests[3].path === '/api/gateway' && !('model' in requests[3].data) && requests[4].path === '/api/gateway/catalog' &&
    Object.keys(requests[4].data).join() === 'installDir' && requests[4].data.installDir === (isAdmin ? snapshot.defaultInstallDir : '') &&
    !model.value && options() === ',team/alpha,team/beta', 'Catalog refresh submitted a key, chose the old model, or targeted another install')
  key.blur()
  await pause(1050)
  check(requests.length === 5 && !q('dialog[open]'), 'Duplicate catalog request or unsolicited restart after leaving a submitted field')
  change('#gateway', 'https://changed.test')
  check(!options() && !model.value, 'Address change exposed an old list')
  key.focus()
  change('#apiKey', 'changed-key')
  q('#gateway').focus()
  await pause(950)
  check(requests.length === 5, 'Moving between inputs submitted incomplete settings')
  change('#gateway', 'https://error.test')
  enter('#gateway')
  await settled()
  check(requests.length === 6 && requests[5].path === '/api/gateway' && q('.gateway-feedback.failed') &&
    !document.body.innerText.includes('changed-key'), 'Failed save still queried the catalog or exposed a key')
}

async function testModelSelection() {
  await until('.installed:not([hidden])')
  const test = '.test-gateway', model = q('#model')
  const values = () => [...model.options].map(option => option.value)
  const fetched = () => until('.test-gateway:enabled')
  const saved = async value => {
    await wait(() => !q('#apiKey').readOnly && snapshot.detectedState.model === value &&
      q('.credentials summary').innerText.includes('OrcaBox 已保存'), 'Model selection was not autosaved')
    check(model.value === value && requests.at(-1).path === '/api/gateway' && requests.at(-1).data.model === value,
      'Model selection lost after autosave')
  }
  check(q('.credentials').open && model.tagName === 'SELECT' && !q('datalist') && model.value === 'team/original' &&
    model.options[0].text === '使用默认模型' && q(test).innerText === '获取模型', 'Legacy saved model inaccessible offline')
  await pause(950)
  check(!requests.length, 'Queried an internal endpoint on startup')
  onlyOneModel = true
  click(test)
  await fetched()
  check(values().join(',') === ',team/only' && !model.value && q('.gateway-feedback.unavailable')?.innerText.includes('重新选择') &&
    requests.length === 1, 'Single replacement silently switched the previous default or exposed a stale model')
  onlyOneModel = false
  click(test)
  await fetched()
  check(!model.value && values().join(',') === ',custom.01+test,团队/中文模型:3@a_b-2,Org/Zone/Name [rev=2],org/Zone/Name [rev=2]' &&
    !q('.unexpected'), 'Returned options reintroduced old or unsafe IDs')
  change('#model', '团队/中文模型:3@a_b-2')
  await saved('团队/中文模型:3@a_b-2')
  check(!requests.at(-1).data.apiKey && !requests.at(-1).data.gateway, 'Model edit required a new key')
  change('#model', 'org/Zone/Name [rev=2]')
  await saved('org/Zone/Name [rev=2]')
  const native = q('.native-result').innerText
  check(native.includes('内网助手 已写入网关模型列表') && native.includes('工作助手 仅部分支持') && native.includes('内置模型'),
    'Did not distinguish complete and partial support for gateway model lists')
  change('#model', '')
  await saved('')
  check(q('.native-result .needs-model')?.innerText.includes('需要指定模型') &&
    q('.credentials summary').innerText.includes('请选择模型'), 'No instruction for assistants requiring a model')
  check(!model.value && values().length === 5 && requests.length === 5, 'Changing the default replaced or re-fetched the list')
  change('#gateway', 'https://delayed.test')
  change('#apiKey', 'model-test-secret')
  click(test)
  await wait(() => releaseGateway, 'Model request in flight')
  change('#gateway', 'https://single.test')
  check(requests.at(-1).signal.aborted && !model.value && values().length === 1, 'Retained model list across gateways')
  releaseGateway()
  await pause(30)
  check(values().length === 1 && q('.gateway-feedback').innerText.includes('重新填写'), 'Late response replaced choices')
  change('#apiKey', 'other-test-key')
  click(test)
  await fetched()
  check(model.value === 'team/only' && values().length === 2 && !document.body.innerText.includes('model-test-secret'),
    'Single valid model was not selected safely')
  check(!q('.native-result .needs-model') && q('.native-result').innerText.includes('已写入 内网助手、工作助手') &&
    !q('.credentials summary').innerText.includes('请选择模型'), 'Saved selection retained the stale native result')
  check(requests.at(-2).data.gateway === 'https://single.test' && !q('#apiKey').value, 'Saved at wrong gateway')
  change('#installDir', 'D:\\other')
  await fetched()
  check(!model.value && values().length === 1 && !model.innerHTML.includes('other/private'), 'Foreign directory exposed model settings')
  change('#installDir', snapshot.defaultInstallDir)
  await fetched()
  if (!q('.credentials').open) click('.credentials summary')
  check(model.value === 'team/only' && values().length === 2, 'Reinspection lost the saved model')
  change('#gateway', 'https://missing.test')
  check(!model.value && values().length === 1, 'Reused a model after a gateway change')
  change('#apiKey', 'alternate-secret')
  click(test)
  await until('.gateway-feedback.failed')
  check(!model.value && values().length === 1 && q('.gateway-feedback').innerText.includes('404') &&
    !q('.gateway-feedback').innerText.includes('已保留'), 'New-account failure showed an old list or hid the real cause')
  change('#zipPath', 'good')
  await until('.window .primary:enabled')
  if (isAdmin) {
    change('#gateway', 'https://single.test')
    change('#apiKey', 'replacement-secret')
    click(test)
    await fetched()
  }
  click('.window .primary')
  await complete()
  check(!lastTask.data.apiKey && lastTask.data.model === (isAdmin ? 'team/only' : ''), 'Install lost the selected or default model')
  check(document.documentElement.scrollWidth <= innerWidth, 'Model selector overflows the window')
}

async function testDialogModels() {
  const result = scenario === 'dialog-model', windows = snapshot.targetOS === 'windows'
  const primary = 'dialog .primary', close = 'dialog [data-close]', get = 'dialog .get-models'
  const model = 'dialog .dialog-model select', note = '#model-note'
  const openRestart = async () => {
    check(q('.launch').innerText === '重启 Orca', 'Missing running indicator')
    click('.launch')
    await until('dialog[open] .restart-message')
    check(Object.keys(launches.at(-1)).join() === 'installDir', 'A launch probe authorized restart')
  }
  const warning = () => {
    const text = q('dialog #restart-risk').innerText
    check(q(primary).innerText === '确认重启' && text.includes('正常退出') &&
      q(primary).getAttribute('aria-describedby') === 'restart-risk', 'Restart lacks explicit confirmation')
    if (windows) {
      check(['所有窗口已关闭', '本次 Orca 的后台进程', '未保存的工作可能丢失'].every(part => text.includes(part)), 'Restart consent incomplete')
    } else check(!text.includes('后台进程'), 'Non-Windows consent authorized process termination')
  }
  await until('.installed:not([hidden])')
  let log
  if (result) {
    change('#zipPath', 'good')
    await until('.window .primary:enabled')
    click('.window .primary')
    await until('dialog .success')
    check(q('dialog .output').innerText.includes('已安装 1 个助手') && !q('dialog .output').innerText.includes('已配置'),
      'Partial assistant installation presented as configured')
    click('dialog details summary')
    log = q('dialog pre')
    check(log.textContent.includes(unsafe), 'Missing technical log')
    if (isAdmin) warning()
  } else await openRestart()
  check(q('.credentials').open && q(get)?.innerText === '获取模型' && q(note).innerText.includes('不发送消息') &&
    q('dialog .needs-model').innerText.includes('内网助手、工作助手') && !requests.length && !q('dialog input'),
    'No inline model picker, unexpected credential field, or automatic network request')
  const initialLaunches = launches.length
  holdModels = true
  click(get)
  click(get)
  click(primary)
  await wait(() => releaseGateway, 'Waiting for model query')
  check(requests.length === 1 && requests[0].path === '/api/gateway/catalog' && q(primary).disabled &&
    !q(close).disabled && launches.length === initialLaunches, 'Model query raced a restart or a second query')
  holdModels = false
  onlyOneModel = !isAdmin || !result
  if (!result) {
    click(close)
    await closed()
    check(requests[0].signal.aborted, 'Dismissed model query was not aborted')
    await openRestart()
    releaseGateway()
    await pause(20)
    check(requests.length === 1 && !q(get).disabled && !q(model).value && q('dialog .needs-model'),
      'Old reply affected a new dialog')
    denyModels = true
    click(get)
    await until('#model-note.failed')
    check(q(note).innerText.includes('密钥已失效') && !q(primary).disabled, 'Failed query blocked recovery')
    denyModels = false
    wrongDestination = true
    click(get)
    await until('#model-note.failed')
    check(q(note).innerText.includes('安装目录') && !q('#model').value && q('dialog .needs-model'),
      'Save for another directory was applied to this installation')
    wrongDestination = false
  }
  holdSave = result && isAdmin
  if (result) releaseGateway()
  else click(get)
  if (holdSave) {
    await until('dialog select:enabled')
    check(!q(model).value && q(model).options.length === 4 && requests.length === 1 && !q('.unexpected'),
      'Multiple models selected automatically, duplicated, or unsafe')
    change(model, fullModel)
    await wait(() => releaseSave, 'Waiting for model save')
    const count = requests.length, launchCount = launches.length
    click(get)
    click(primary)
    click(close)
    const cancel = new Event('cancel', {cancelable: true})
    q('dialog').dispatchEvent(cancel)
    check(cancel.defaultPrevented && q('dialog').open && q(model).disabled && q(primary).disabled && q(close).disabled &&
      requests.length === count && launches.length === launchCount, 'Dialog allowed another operation while saving')
    check(requests.at(-1).path === '/api/gateway' && requests.at(-1).data.model === fullModel, 'Model ID changed')
    releaseSave()
  }
  await until('dialog .primary:enabled')
  check(requests.every(({path, data}) => data.installDir === snapshot.defaultInstallDir && !data.gateway && !data.apiKey &&
    (path === '/api/gateway' ? holdSave : Object.keys(data).length === 1)), 'Model action submitted credentials or a redundant save')
  check(q(model).value === fullModel && q('#model').value === fullModel && q(note).innerText.includes(holdSave ? '模型已保存' : '自动选择') &&
    q(note).textContent.includes(fullModel) &&
    !q('dialog .needs-model') && !q('.native-result .needs-model') && q('dialog .native-summary').innerText.includes('已写入 内网助手、工作助手') &&
    q('.native-result .native-summary').innerText.includes('已写入 内网助手、工作助手'), 'Saved model left a stale result')
  check(q('dialog').scrollWidth <= q('dialog').clientWidth && document.documentElement.scrollWidth <= innerWidth,
    'Long opaque model ID overflowed the dialog')
  if (result) check(q('dialog pre') === log && q('dialog details').open && q('dialog .error').innerText.includes('检查提示'),
    'Model save replaced the task log or installation warnings')
  if (result && !isAdmin) {
    check(q(primary).innerText === '打开 Orca 并同步配置' && q('dialog .message').innerText.includes('待同步'),
      'Stopped workbench did not show the updated sync action')
    click(primary)
    await until('#restart-risk:not([hidden])')
    q(primary).dispatchEvent(new MouseEvent('click', {detail: 2}))
    check(Object.keys(launches.at(-1)).join() === 'installDir' && q('dialog pre') === log,
      'Opening the workbench already restarted it or lost its logs')
  } else check(q('dialog').innerText.includes('已写入 Orca 启动设置') && !q('dialog').innerText.includes('同步失败'),
    'Restart kept an obsolete sync failure')
  warning()
  click(primary)
  await closed()
  const restart = launches.at(-1)
  check(restart.restart === true && restart.installDir === snapshot.defaultInstallDir &&
    (windows ? restart.stopOrcaBackground === true : !('stopOrcaBackground' in restart)) &&
    Object.keys(restart).length === (windows ? 3 : 2), 'Unexpected restart authority or request body')
}

const packChoices = () => [...document.querySelectorAll('.grid .agent[aria-pressed=true]')].map(card => card.dataset.id).join()

async function testDefaultPacker() {
  await until('.grid .agent')
  if (isAdmin) {
    await until('nav button:last-child')
    const open = async () => {
      click('#admin .choose-agents')
      await until('dialog[open] .agent-picker')
    }
    const adminPage = async () => {
      click('nav button:last-child')
      await until('#admin:not([hidden])')
    }
    const homePage = async () => {
      click('nav button:first-child')
      await until('#home:not([hidden])')
    }
    await adminPage()
    check(q('.preset-agents').innerText.includes('claude') && packChoices() === 'claude-code,pi', 'Missing recommendations')
    await open()
    check(q('dialog [value=pi]').checked && q('dialog [value=claude-code]').checked &&
      !q('dialog [value=extra]') && q('dialog [value=custom-agent]') && !q('.unexpected'), 'Wrong catalog in editor')
    click('dialog .select-none')
    check(q('dialog [type=submit]').disabled && !q('dialog input:checked'), 'Empty preset can be saved')
    click('dialog [value=alpha]')
    change('dialog [type=search]', 'CUSTOM-AGENT')
    const enterSearch = new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true})
    q('dialog [type=search]').dispatchEvent(enterSearch)
    check(enterSearch.defaultPrevented, 'Search Enter would save an incomplete selection')
    check(q('dialog [value=alpha]').closest('label').hidden && !q('dialog [value=custom-agent]').closest('label').hidden &&
      q('dialog [value=alpha]').checked, 'Filtering dropped the selection')
    click('dialog .select-all')
    change('dialog [type=search]', 'not found')
    check(!q('dialog .empty').hidden && q('dialog').scrollWidth <= q('dialog').clientWidth, 'Invalid search status or width')
    submit()
    await closed()
    check(admin.presets[0].defaultAgentIds.join() === 'alpha,custom-agent' && q('.preset-agents').innerText.includes('Alpha') &&
      q('#admin .summary strong').innerText.includes('2 个助手') && packChoices() === 'alpha,custom-agent', 'Selection not persisted or applied')
    await homePage()
    click('.grid [data-id=alpha]')
    await adminPage()
    await open()
    check(q('dialog [value=alpha]').checked, 'Temporary checkboxes modified saved selection')
    click('dialog .select-none')
    click('dialog [data-close]')
    await closed()
    check(packChoices() === 'custom-agent', 'Cancel affected manual selection')
    click('#admin .copy')
    await until('dialog[open]')
    change('dialog [name=name]', '新方案')
    submit()
    await closed()
    check(admin.presets.at(-1).defaultAgentIds.join() === 'alpha,custom-agent' && packChoices() === 'alpha,custom-agent',
      'Copy lost defaults or preset change retained manual selection')
    click('#admin .dock .primary')
    await until('dialog[open]')
    check(q('dialog .notice').innerText.includes('Alpha') && q('dialog .notice').innerText.includes('自定义') &&
      !q('.unexpected'), 'Distribution preview does not show escaped choices')
    click('dialog [data-close]')
    await closed()
    click('#admin .reset')
    await until('dialog[open]')
    submit()
    await closed()
    check(packChoices() === 'claude-code,pi' && !admin.presets.at(-1).defaultAgentIds?.length &&
      admin.presets[0].defaultAgentIds.length === 2, 'Reset did not restore recommendations or affected another preset')
    click('#admin .pills button:nth-child(2)')
    await wait(() => q('.preset-agents').innerText.includes('unknown-agent'), 'Old custom ID retained')
    check(!packChoices() && q('#home .dock .primary').disabled, 'Unmatched preset expanded selection')
    await open()
    check(q('dialog [value=unknown-agent]').checked, 'Unknown ID missing from preset editor')
    for (const a of bundled) click('dialog [value=' + a.id + ']')
    submit()
    await closed()
    check(admin.presets[1].defaultAgentIds.includes('unknown-agent'), 'Old ID lost on edit')
    await homePage()
  } else {
    check(!q('#admin,.choose-agents'), 'Admin controls visible in distribution')
  }
  check(packChoices() === 'alpha,custom-agent' && q('.catalog-info .notice').textContent.includes('2 个助手'),
    'Platform filter or missing ID handling failed')
  click('.grid [data-id=alpha]')
  click('.grid [data-id=codex]')
  click('.sync')
  await until('.sync:enabled')
  check(packChoices() === 'codex,custom-agent', 'Catalog synchronization overrode user choice')
  click('#home .dock .small')
  change('dialog [name=system]', 'linux/arm64')
  submit()
  await closed()
  check(packChoices() === 'codex,beta,custom-agent' && !q('.unexpected'), 'Platform switch lost valid IDs or manual change')
  click('#home .dock .primary')
  await complete()
  check(lastTask.data.agentIds.join() === 'codex,beta,custom-agent' && packChoices() === 'codex,beta,custom-agent',
    'Wrong task selection or bootstrap refresh lost manual overrides')
  if (isAdmin) {
    await until('nav button:last-child')
    click('nav button:last-child')
    await until('#admin:not([hidden])')
    click('#admin .choose-agents')
    await until('dialog[open] .agent-picker')
    click('dialog .recommended')
    submit()
    await closed()
    check(!admin.presets[1].defaultAgentIds?.length && packChoices() === 'claude-code,pi', 'Recommendations kept fixed IDs')
  }
  check(document.documentElement.scrollWidth <= innerWidth && !requests.length, 'Overflow or unexpected service request')
}

async function testZipInventory() {
  await until('.components .package-agent')
  check(!q('.all-agents,.choose-agents,.install-agent,.inspection input') && !q('.window .primary').disabled,
    'Installer must show a read-only inventory')
  check(q('.components').textContent.includes('1.1 → 1.2') && q('.native-result').textContent.includes('历史助手'),
    'Preview lost the installed gateway report or version comparison')
  click('.test-gateway')
  await until('.test-gateway:enabled')
  check(!('onlyAgentIds' in requests[0].data), 'Single ZIP narrowed service refresh')
  change('#zipPath', 'multi')
  await until('.window > .primary:enabled')
  check(document.querySelectorAll('.package-agent').length === 3 && !q('.inspection input,.unexpected') &&
    q('#gatewayScope').textContent.includes('所有助手') && document.documentElement.scrollWidth <= innerWidth,
    'ZIP preview is incomplete, unsafe or overflowing')
  click('.test-gateway')
  await until('.test-gateway:enabled')
  change('#model', 'team/beta')
  await wait(() => snapshot.detectedState.model === 'team/beta' && !q('.launch').disabled, 'Scoped autosave')
  check(q('.native-result').textContent.includes('Alpha'), 'Refresh hid scoped report')
  click('.launch')
  await until('dialog[open] .restart-message')
  click('dialog .primary')
  await closed()
  check(requests.length === 3 && launches.length === 2 &&
    [...requests.slice(1).map(request => request.data), ...launches].every(data => !('onlyAgentIds' in data)),
    'ZIP narrowed service or launch')
  click('.window .primary')
  await complete()
  check(!('agentIds' in lastTask.data) && !('onlyAgentIds' in lastTask.data), 'Installer sent a selection instead of the ZIP')
  for (const name of ['extensions', 'desktop']) {
    change('#zipPath', name)
    await until('.window .primary:enabled')
    check(!q('.install-agents,.package-agent'), 'Assistant selection shown for a package without assistants')
    click('.window .primary')
    await complete()
    check(!('agentIds' in lastTask.data), 'Sent agent IDs for a package without assistants')
  }
}

async function testAgentScope() {
  await until('#model')
  if (isAdmin) {
    check(q('.native-result').textContent.includes('Codex'), 'Initial report was unexpectedly discarded')
    change('#zipPath', 'good')
  }
  await until('.window .primary:enabled')
  check(q('.native-result').textContent.includes('Codex') && !q('.native-alert').hidden && !requests.length,
    'A ZIP preview must not hide the shared report or write settings')
  click('.launch')
  await until('dialog[open] .restart-message')
  check(q('dialog').innerText.includes('Codex'), 'A restart prompt lost the shared gateway report')
  click('dialog .get-models')
  await wait(() => q('dialog .dialog-native').innerText.includes('已写入 5 个助手'), 'Shared catalog')
  const details = q('dialog .dialog-native .native-list')
  check(!details.open && !q('dialog .dialog-native').innerText.includes('Antigravity'), 'Expanded optional gateway diagnostics by default')
  click('dialog .dialog-native .native-list summary')
  check(['Pi、Claude Code、OpenCode', 'Aider、Crush 仍可能显示内置模型', '请从 Orca 启动 Crush', '额外助手 部分模式仍需登录助手账号', '网关未声明支持 Antigravity'].every(part => details.innerText.includes(part)),
    'Gateway details omit reach or client constraints')
  change('dialog .dialog-model select', 'team/beta')
  await wait(() => snapshot.detectedState.model === 'team/beta' && !q('dialog .primary').disabled, 'Scoped model save')
  click('dialog .primary')
  await closed()
  click('.test-gateway')
  await until('.test-gateway:enabled')
  check(launches.length === 2 && requests.length === 3 &&
    [...requests, ...launches.map(data => ({data}))].every(({data}) => !('onlyAgentIds' in data)),
    'A service action or restart narrowed the shared scope')
  check(q('.native-result').textContent.includes('Pi、Claude Code、OpenCode') && !q('.native-result').textContent.includes('写入失败'),
    'Service refresh missed an agent outside the selected ZIP')
  click('.window .primary')
  await until('dialog .success')
  check(!('agentIds' in lastTask.data) && !('onlyAgentIds' in lastTask.data) && q('dialog .output').textContent.includes('已安装 1 个助手') &&
    q('.installed .tag').textContent.includes('共 3 个助手'), 'Confused current package with retained inventory')
}

async function gatewaySync() {
  const status = '.launcher span', feedback = '.gateway-feedback'
  await until('.launcher:not([hidden])')
  check(q(status).innerText.includes('待同步') && !launches.length, 'Pending sync was hidden or launched automatically')
  check(q('.credentials').open, 'Missing model on startup did not reveal service settings')
  const scope = q('#gatewayScope').innerText
  check(['图形聊天和终端', '自动保存到本机', '助手', '备份', '保留其他设置'].every(part => scope.includes(part)),
    'Missing scope or secret storage disclosure')
  const native = '.native-result .native-summary'
  check(['已写入 Claude Code', '暂未写入 Kiro', '写入失败 Codex', '已备份原配置', 'Pi 需要指定模型', '获取模型'].every(part => q(native).innerText.includes(part)) &&
    q('.credentials summary').innerText.includes('部分助手未配置'), 'Native CLI result not distinguished from Orca sync')
  change('#apiKey', 'sync-install-secret')
  check(!q(native) && !q(status).innerText.includes('待同步'), 'An unsaved pair showed the old sync status')
  change('#zipPath', 'good')
  await until('.window .primary:enabled')
  click('.window .primary')
  await until('dialog .success')
  check(q('dialog .message').innerText.includes(isAdmin ? '待同步' : '同步失败') && !q('dialog .message').innerText.includes('已写入 Orca 启动设置') &&
    q('dialog .primary').innerText === (isAdmin ? '打开 Orca 并同步配置' : '打开 Orca 并重试同步') &&
    q('dialog .native-summary').innerText.includes('写入失败 Codex') && q('dialog .native-summary').innerText.includes('Pi 需要指定模型'),
    'Installation claimed that a stopped Orca had applied the settings')
  check(!q('.launcher').hidden && q('.open-launcher').hidden, 'Sync instructions require a launcher')
  launchSync = 'synced'
  click('dialog .primary')
  await wait(() => q('dialog .message').innerText.includes('已写入 Orca 启动设置'), 'First launch did not update the result')
  check(q(feedback).textContent.includes('新建聊天或终端') && Object.keys(launches[0]).join() === 'installDir' && !q('#apiKey').value, 'Incorrect first launch')
  await complete()
  check(q('.credentials').open, 'Unexpected service panel state')

  const save = async sync => {
    saveSync = sync
    change('#apiKey', 'sync-save-secret')
    await wait(() => !q('#apiKey').value && !q('#apiKey').readOnly, 'Autosave did not complete')
    check(!q('dialog[open]'), 'Autosave covered model selection with a restart prompt')
    check(!q('#apiKey').value && !document.body.innerText.includes('sync-save-secret') &&
      !document.body.innerText.includes('sync-install-secret'), 'Sync displayed a secret')
    if (sync !== 'synced') {
      click('.launch')
      await until('dialog[open] .restart-message')
      check(document.activeElement === q('dialog [data-close]'), 'A sync result preselected restart')
      check(q('dialog').scrollWidth <= q('dialog').clientWidth, 'Sync instructions overflow the dialog')
    }
  }
  await save('failed')
  check(q('dialog').innerText.includes('同步失败') && q(feedback).classList.contains('failed') &&
    q(feedback).innerText.includes('重启 Orca 重试') && !q('dialog').innerText.includes('已写入 Orca 启动设置'), 'Failed save sync was not disclosed')
  launchSync = 'failed'
  click('dialog .primary')
  await closed()
  check(q('.toast').innerText.includes('已重新打开') && q('.toast').innerText.includes('同步失败') &&
    !q('.toast').innerText.includes('新建聊天') && !q('.toast').innerText.includes('请重启'),
    'Did not distinguish a completed restart from a failed settings sync')
  check(q('.launcher').hidden, 'Service panel duplicates the launch status')
  click('.credentials summary')
  await until('.launcher:not([hidden])')
  check(q(status).innerText.includes('重启 Orca 重试'), 'Collapsing service settings hid the retry hint')
  launchSync = 'synced'
  click('.launch')
  await until('dialog[open] .restart-message')
  check(!launches.at(-1).restart, 'Retried without restart confirmation')
  click('dialog .primary')
  await closed()
  check(launches.at(-1).restart && q(status).innerText.includes('已写入 Orca 启动设置') && q('.toast').innerText.includes('已写入 Orca 启动设置'),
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
  check(q('dialog .error').innerText.includes('暂时无法刷新') && !q('dialog .message').innerText.includes('已写入 Orca 启动设置') &&
    !q('.window').innerText.includes('已写入 Orca 启动设置') && !q('.native-summary'), 'Lost bootstrap reused an old sync success')
  click('dialog [data-close]')
  await closed()
  snapshot.detectedState.orcaRunning = false
  saveSync = 'pending'
  change('#apiKey', 'sync-save-secret')
  change('#zipPath', '')
  await until('.gateway-feedback.waiting')
  check(!q('dialog[open]') && q(feedback).innerText.includes('打开 Orca') && !q(feedback).innerText.includes('已写入 Orca 启动设置'), 'Pending save announced success')
  launchSync = 'failed'
  click('.launch')
  await until('.gateway-feedback.failed')
  check(q(feedback).innerText.includes('同步失败') && q('.toast').innerText.includes('同步失败'), 'Direct launch hid failed sync')
  check(document.documentElement.scrollWidth <= innerWidth, 'Sync options overflow the window')
  snapshot.detectedState.orcaRunning = false
  launchSync = 'synced'
  holdLaunch = true
  click('.launch')
  await wait(() => releaseLaunch, 'Delayed launch')
  change('#installDir', 'D:\\other')
  releaseLaunch()
  await until('.test-gateway:enabled')
  check(q('.launcher').hidden && q(feedback).hidden && !q('dialog[open]') && !q('.toast').innerText.includes('已写入 Orca 启动设置'),
    'A late launch changed sync state after switching directories')
}

async function gatewaySettings() {
  const test = '.test-gateway', feedback = '.gateway-feedback'
  const settled = () => until('.test-gateway:enabled')
  await until('.installed:not([hidden])')
  checkSimpleInstaller()
  check(!q('.launcher').hidden, 'Missing persistent launcher directory')
  click('.open-launcher')
  await wait(() => lastFolder === 'D:\\OrcaBox\\bin', 'Locate persistent launcher')
  check(!q('#zipPath').value && q('.window .primary').disabled, 'Expected installation without an update ZIP')
  check(q('.credentials summary').innerText.includes('OrcaBox 已保存') && !q('#apiKey').value, 'Secret presence not displayed safely')
  check(q('.credentials').open, 'Missing model access for older installations')
  check(!requests.length && q('#testHint').innerText.includes('不发送消息'), 'Unexpected automatic test or missing disclosure')
  click(test)
  await settled()
  check(q(feedback).textContent.includes('已获取 2 个模型'), 'Missing model list result')
  const first = requests[0]
  check(first.path === '/api/gateway/catalog' && first.data.installDir === snapshot.defaultInstallDir &&
    !first.data.apiKey && !first.data.gateway, 'Saved secret was not reused on the server')
  enter('#apiKey')
  check(requests.length === 1, 'Empty edit attempted a save')
  change('#gateway', 'https://saved.test/v1/messages/')
  click(test)
  await settled()
  check(requests.length === 2 && !requests[1].data.apiKey, 'Equivalent service route rejected')
  change('#gateway', 'https://new.test/v1')
  check(q(feedback).innerText.includes('重新填写') && !q('#apiKey').placeholder.includes('沿用') &&
    !q('.credentials summary').innerText.includes('已保存'), 'Address change offered the old key')
  click('.credentials summary')
  click('.launch')
  check(!launches.length && !q('dialog[open]') && q('.credentials').open && document.activeElement === q('#apiKey'),
    'Launch silently used a different service')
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
  check(requests.at(-2).path === '/api/gateway' && requests.at(-1).path === '/api/gateway/catalog' && q(feedback).innerText.includes('已保存') && q(feedback).innerText.includes('404'),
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
  q('#gateway').focus()
  q('#gateway').blur()
  await wait(() => !q('#apiKey').value, 'URL and key did not save automatically')
  await settled()
  const writes = requests.slice(beforeAutosave).filter(request => request.path === '/api/gateway')
  check(writes.length === 1 && writes[0].data.apiKey === 'do-not-echo' &&
    writes[0].data.gateway === 'https://new.test/v1', 'Incorrect service save request or duplicate writes')
  check(q('#gateway').placeholder === snapshot.gateway && !q('#apiKey').value && !q('#gateway').value, 'Saved fields were not cleared')
  check(q(feedback).innerText.includes('打开 Orca') && q(feedback).innerText.includes('新建聊天') &&
    !q('dialog[open]'), 'Missing restart instructions or unexpected dialog')
  check(document.documentElement.scrollWidth <= innerWidth, 'Service options overflow the window')
  snapshot.detectedState.orcaRunning = true
  change('#apiKey', 'replacement')
  enter('#apiKey')
  await settled()
  check(requests.at(-2).data.gateway === '' && requests.at(-2).data.apiKey === 'replacement' &&
    q('#gateway').placeholder === 'https://new.test/v1' && !q('#apiKey').value, 'Key rotation replaced stored gateway')
  check(!q('dialog[open]') && !launches.length && q(feedback).innerText.includes('已保存'), 'Model picker hidden by forced restart')
  check(q('.launch').innerText === '重启 Orca', 'Running workbench was labelled as an ordinary launch')
  click('.launch')
  await until('dialog[open] .restart-message')
  check(launches.length === 1 && Object.keys(launches[0]).join() === 'installDir', 'Launch bypassed consent')
  check(q('dialog .get-models') && q('dialog select').options.length === 3 && q('dialog .stop-warning').innerText.includes('未保存的工作可能丢失'), 'Missing persisted model choices or restart notice')
  click('dialog .primary')
  click('dialog .primary')
  const cancel = new Event('cancel', {cancelable: true})
  q('dialog').dispatchEvent(cancel)
  check(cancel.defaultPrevented && q('dialog [data-close]').disabled && q('dialog .primary').disabled &&
    q('dialog').innerText.includes('等待 Orca 退出') && !q('dialog').innerText.includes('托盘'), 'Unprotected restart or missing wait instructions')
  check(launches.length === 2 && launches[1].restart && launches[1].installDir === snapshot.defaultInstallDir &&
    launches[1].stopOrcaBackground === true && Object.keys(launches[1]).length === 3, 'Duplicate restart, incorrect directory or leaked settings')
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
  check(!q('.credentials').innerHTML.includes('foreign.test') && !q('.credentials summary').innerText.includes('已保存'),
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
  check(['先请求 Orca 正常退出', '所有窗口都已关闭', '本次更新涉及的 Orca 后台进程', '未保存的工作可能丢失']
    .every(part => q('dialog').innerText.includes(part)), 'Missing shutdown scope or risk disclosure')
  check(q('dialog').scrollWidth <= q('dialog').clientWidth, 'Upgrade confirmation overflows the dialog')
  const dismissed = q('dialog form')
  click('dialog [data-close]')
  await closed()
  dismissed.requestSubmit()
  await pause(10)
  check(!lastTask, 'Dismissed confirmation authorized an update')
  click('.window .primary')
  submit()
  await until('dialog .success')
  checkInstallDefaults()
  check(lastTask.data.closeOrca && lastTask.data.stopOrcaBackground === true && lastTask.data.upgradeOrca && lastTask.data.useInstalledOrca &&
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

async function testTeamExtensions() {
  await until('nav button:last-child')
  click('nav button:last-child')
  await until('#admin:not([hidden])')
  for (const kind of ['rule', 'role', 'command', 'plugin']) {
    click('#admin [data-kind=' + kind + ']')
    click('#admin .add')
    await until('dialog[open]')
    check(q('dialog [aria-pressed=true]').dataset.kind === kind, 'Wrong extension tab')
    check(q('dialog [name=target]').disabled === (kind !== 'plugin'), 'Unexpected target')
    check(q('dialog [name=alias]').disabled === ['rule', 'plugin'].includes(kind), 'Unexpected alias')
    check(q('dialog [name=content]').disabled === (kind === 'plugin'), 'Unexpected document editor')
    if (kind !== 'plugin') check(q('dialog').innerText.includes('先备份再覆盖') && q('dialog').innerText.includes('未随包安装'), 'Missing global rules notice')
    check(q('dialog').scrollWidth <= q('dialog').clientWidth, 'Extension dialog overflow')
    if (kind !== 'plugin') {
      change('dialog [name=content]', kind + ' draft')
      click('dialog [data-kind=plugin]')
      click('dialog [data-kind=' + kind + ']')
      check(q('dialog [name=content]').value === kind + ' draft', 'Lost draft')
    }
    click('dialog [data-close]')
    await closed()
  }
  click('#admin [data-kind=role]')
  click('#admin .add')
  await until('dialog[open]')
  const input = q('dialog .doc-file')
  const transfer = new DataTransfer()
  transfer.items.add(new File(['Personal project rules'], 'AGENTS.md', {type: 'text/plain'}))
  input.files = transfer.files
  input.dispatchEvent(new Event('change'))
  await wait(() => q('dialog [name=content]').value === 'Personal project rules', 'Import AGENTS.md')
  check(q('dialog [aria-pressed=true]').dataset.kind === 'rule', 'AGENTS.md classified as a role')
  submit()
  await closed()
  check(lastAdded.kind === 'rule' && !lastAdded.entry && !lastAdded.target && !lastAdded.alias &&
    lastAdded.content === 'Personal project rules', 'Wrong document payload')
  check(q('#admin [role=switch]')?.checked, 'Rule not selected')
  check(document.documentElement.scrollWidth <= innerWidth, 'Team extension overflow')
}

async function testPluginReview() {
  const panel = '.installed .extension-status '
  await until(panel + '.review-plugin')
  await until('.inspection summary')
  check(!q('.unexpected') && !requests.some(r => r.path === '/api/plugin/review'), 'Untrusted plugin ran')
  check(!q('.document-notice').hidden && q('.document-notice').innerText.includes('先备份再覆盖'), 'Missing pre-installation rule notice')
  click(panel + '.document-list summary')
  const status = q(panel + '.document-sync').innerText
  check(status.includes('15 个文件') && status.includes('备份 2 个') && status.includes('1 个文件未同步'), 'Missing global rules status')
  const usage = q(panel + '.document-list').innerText
  check(['自定义智能体已同步到 24 个文件', '快捷指令已同步到 20 个文件', '备份 3 个', '2 个通过技能提供', 'role-auditor', '/minutes'].every(x => usage.includes(x)), 'Missing command or role usage')
  click(panel + '.plugin-item summary')
  check(q(panel + '.plugin-item').innerText.includes('local.team') && !q('.unexpected'), 'Missing grants')
  click(panel + '.review-plugin')
  await until(panel + '.plugin-item .tag.ok')
  check(!q(panel + '.review-plugin') && requests.filter(r => r.path === '/api/plugin/review').length === 1,
    'Repeated approval')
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
  if (online) check(!q('#default-service') && q('.choose-agents'), 'Wrong packer defaults')
  else {
    check(!q('.choose-agents'), 'Packer defaults visible in installer')
    change('#default-service', 'https://example.org/v1')
  }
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

async function testGuide() {
  await until('.guide-open:not([hidden])')
  const installed = scenario === 'guide-installed'
  const picker = '[data-pick="zip"]'
  if (!online && snapshot.zipPath) await until('.components .package-agent')
  if (scenario === 'guide-skipped') {
    check(!q('.guide'), 'Dismissed guide appeared again')
    click('.guide-open')
  } else {
    await until('.guide .guide-card .guide-next')
    check(q('.guide-spot') && q('.guide-mask') && !guideSaves, 'First launch should start the spotlight automatically')
    if (isAdmin) {
      click('.guide-skip')
      check(!q('.guide') && guideSaves === 1, 'Cannot skip before starting')
      click('.guide-open')
    }
  }
  const walk = selectors => {
    selectors.forEach((selector, index) => {
      const active = q('.guide-target')
      check(active?.matches(selector), 'Wrong guide target: ' + selector)
      check(!q('dialog[open]') && q('.guide-next') && q('.guide-skip'), 'Guide blocked the form')
      check(document.documentElement.scrollWidth <= innerWidth, 'Guide overflows page')
      check(active.getAttribute('aria-describedby').includes('guide-help'), 'Missing explanation')
      const box = q('.guide-spot').getBoundingClientRect()
      const card = q('.guide-card').getBoundingClientRect()
      check(box.width > 0 && box.height > 0, 'No spotlight opening for ' + selector)
      check(card.left >= 0 && card.right <= innerWidth && card.top >= 0 && card.bottom <= innerHeight, 'Clipped guide card for ' + selector)
      check(box.right < card.left || box.left > card.right || box.bottom < card.top || box.top > card.bottom, 'Card covers ' + selector)
      check(document.elementFromPoint(1, 1) === q('.guide-mask'), 'Backdrop click would reach page')
      const hit = document.elementFromPoint((box.left + box.right) / 2, (box.top + box.bottom) / 2)
      check(hit && !hit.closest('.guide'), 'Spotlight intercepts ' + selector)
      if (selector === picker) {
        const expected = q('#zipPath').value ? '确认离线 ZIP' : '选择离线 ZIP'
        check(q('.guide-title').textContent.includes(expected) && q('#guide-help').textContent.includes('浏览'), 'Missing ZIP selection guidance')
      }
      if (selector === '#apiKey') {
        check(q('.credentials').open && !active.disabled && q('#guide-help').textContent.includes('密钥'), 'Key hint not visible')
        if (installed) check(q('#guide-help').textContent.includes('留空'), 'Missing saved key hint')
        active.value = 'local-do-not-copy'
        click('.guide-prev')
        check(q('#gateway.guide-target') && q('#apiKey').value === 'local-do-not-copy', 'Guide changed key')
        click('.guide-next')
        active.value = ''
      }
      if (selector === '.test-gateway') check(q('.guide-title').textContent.includes('获取模型'), 'Missing model button hint')
      if (selector === '.choose-agents') check(q('#guide-help').textContent.includes(active.textContent), 'Mismatched button name')
      if (index === selectors.length - 1) check(q('.guide-next').textContent === '完成引导', 'Last step unavailable')
      click('.guide-next')
    })
    check(!q('.guide') && !q('.guide-target') && !q('[aria-describedby*="guide-help"]'), 'Guide marks left over')
    check(!lastTask && !requests.length && !launches.length, 'Guide performed a real action')
  }
  const withZip = [picker, '.inspection', '#gateway', '#apiKey', '.test-gateway', '#model', '.window > .primary']
  if (installed || scenario === 'guide-empty') {
    check(q('.guide-target') === q(picker) && !pickerId, 'Guide must begin at Browse without launching the picker')
    if (installed) {
      check(q('#guide-help').textContent.includes('只改服务配置'), 'Missing service-only option')
      walk([picker, '#gateway', '#apiKey', '.test-gateway', '#model', '.launch'])
      check(!q('#zipPath').value && q('.window > .primary').disabled, 'Guide changed the ZIP')
      click('.guide-open')
    }
    const browse = q(picker)
    const box = browse.getBoundingClientRect()
    const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2)
    check(hit?.closest('button') === browse && q('.guide-target') === browse, 'Browse is not accessible in the spotlight')
    hit.click()
    await until('.components .package-agent')
    check(pickerId && q('#zipPath').value === 'D:\\good.zip' && !q('.window > .primary').disabled, 'Guide did not accept the selected ZIP')
    walk(withZip)
    if (!installed) return
    change('#zipPath', '')
    await until('.inspection[hidden]')
    click('.guide-open')
    click('.guide-next')
    click('.guide-next')
    q('#apiKey').focus()
    q('#apiKey').dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true}))
    check(!q('.guide') && guideSaves === 1, 'Escape must exit while editing a field')
    click('.guide-open')
    click('.guide-next')
    click('.guide-next')
    click('.guide-next')
    denyModels = true
    click('.test-gateway')
    await until('.test-gateway:enabled')
    check(q('.test-gateway.guide-target') && q('#guide-help').textContent.includes('未能获取'), 'Failed query advanced the guide')
    denyModels = false
    click('.test-gateway')
    await until('#model.guide-target:enabled')
    check(requests.length === 2 && !q('#model').value, 'Model guide changed the default or repeated a query')
    click('.guide-prev')
    holdModels = true
    click('.test-gateway')
    await wait(() => releaseGateway, 'Expected a pending model request')
    click('.guide-skip')
    releaseGateway()
    await until('.test-gateway:enabled')
    check(!q('.guide') && guideSaves === 1, 'Model response reopened a skipped tour')
    return
  }
  walk(online ? ['.grid', '.extras', '.dock .small', '.dock .primary'] : withZip)
  check(guideSaves === (scenario === 'guide-skipped' ? 0 : 1), 'Skipped or completed preference not recorded once')
  if (!online) {
    check(q('#apiKey').getAttribute('aria-describedby') === 'gatewayScope', 'Overwrote field help')
    check(q('.package-agent') && !q('.install-agent') && !q('.window .primary').disabled, 'Guide interfered with installation')
  }
  click('.guide-open')
  click('.guide-next')
  click('.guide-mask')
  check(!q('.guide-target'), 'Could not exit mid-guide')
  if (isAdmin) {
    click('.guide-open')
    click('nav button:last-child')
    await until('#admin:not([hidden])')
    check(!q('.guide'), 'Guide for another page still open')
    click('.guide-open')
    walk(online ? ['.presets', '.choose-agents', '.head .add', '.dock .primary'] :
      ['.presets', '.head .add', '#default-service', '.dock .primary'])
  }
}

async function testDesktopIssue() {
  await until('.components .package-agent')
  check(q('.window > .primary').disabled && !q('.desktop-issue').hidden && q('.desktop-issue p').textContent.includes('0x80096010'),
    'A blocked desktop must keep the ZIP preview with its own diagnostic')
  check(q('.window .error').hidden, 'Valid ZIP labeled as invalid')
  click('.guide-open')
  for (let i = 0; i < 6; ++i) click('.guide-next')
  check(q('.recheck-desktop.guide-target') && desktopChecks === 1, 'Blocked installation should explain how to retry')
  click('.guide-skip')
  click('.recheck-desktop')
  await until('.window > .primary:enabled')
  check(q('.desktop-issue').hidden && q('.package-agent') && !q('.install-agent') && desktopChecks === 2 && !lastTask, 'Recheck did not recover preview')
}

async function run() {
  await until('#home')
  check(document.documentElement.scrollWidth <= innerWidth, 'Horizontal overflow on initial screen')
  if (scenario === 'active' || scenario === 'resume') check(!q('.guide'), 'Tour interrupted a pending task')
  if (scenario?.startsWith('guide')) return testGuide()
  if (scenario === 'desktop-issue') return testDesktopIssue()
  if (scenario === 'stop-orca') return testStopBackground()
  if (scenario === 'committing') return testCommit()
  if (pausedInstall) return testWaiting()
  if (scenario === 'autosave') return firstRunAutosave()
  if (scenario === 'gateway') return gatewaySettings()
  if (scenario === 'agent-scope') return testAgentScope()
  if (scenario === 'team-extensions') return testTeamExtensions()
  if (scenario === 'plugin-review') return testPluginReview()
  if (agentDefaults) return testDefaultPacker()
  if (zipInventory) return testZipInventory()
  if (scenario === 'model') return testModelSelection()
  if (scenario === 'catalog-cache') return testCatalogCache()
  if (scenario === 'catalog-search') return testCatalogSearch()
  if (dialogModels) return testDialogModels()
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
