import {api} from '../api.js'
import {app, observe, packTypes, platform, publish, systems} from '../store.js'
import {$, html, icon} from '../ui/html.js'
import {busy, openFolder, pathField, report, toast, wirePickers} from '../ui/controls.js'
import {modal} from '../ui/modal.js'
import {gatewayNotice, launch, offerRestart, restartHint} from '../ui/orca.js'
import {personalExtras} from './extensions.js'
import {startTask} from './progress.js'

// Match bridge.GatewayURLs for route aliases. The server verifies the
// destination again before it ever reads a saved credential for a request.
function gatewayBase(address = '') {
  return address.trim().replace(/\/+$/, '').replace(/\/v1(?:\/(?:chat\/completions|responses|messages|models))?$/, '')
}

function componentList(manifest, state, registered) {
  const external = registered?.version || state?.reusedOrcaVersion
  const installed = new Map((state?.agents || []).map(agent => [agent.id, agent.version]))
  const version = (from, to) => from && from !== to ? `${from} → ${to}` : to
  const agents = manifest.agents || [], tools = manifest.mcps || [], skills = manifest.skills || []
  const names = agents.length > 2 ? `${agents[0].name} 等 ${agents.length} 个助手` : agents.map(a => a.name).join('、')
  const created = new Date(manifest.createdAt)
  return html`<details class="components" ${state && !registered?.upgradeAvailable ? 'open' : ''}>
    <summary>${packTypes[manifest.packType]} · ${names || `${skills.length} 个技能、${tools.length} 个 MCP`}</summary>
    <div class="line"><span>适用系统</span>${systems[platform(manifest)] || platform(manifest)}</div>
    ${created.getFullYear() > 2000 ? html`<div class="line"><span>打包时间</span>${created.toLocaleString('zh-CN')}</div>` : ''}
    ${manifest.orca ? html`<div class="line"><span>${external ? '随包 Orca' : 'Orca'}</span><code>${external ? manifest.orca.version : version(state?.orca?.version, manifest.orca.version)}</code></div>` : ''}
    ${agents.map(a => html`<div class="line"><span>${a.name}</span><code>${version(installed.get(a.id), a.version)}</code></div>`)}
    ${skills.length ? html`<p>技能 · ${skills.map(s => s.name).join('、')}</p>` : ''}
    ${tools.length ? html`<p>MCP · ${tools.map(s => s.name).join('、')}</p>` : ''}
  </details>`
}

export function installer(root) {
  root.className = 'stage'
  root.innerHTML = html`<div class="window stack">
    <div class="intro">
      <img width="54" height="54" src="/icon.svg" alt="">
      <h1></h1><p></p>
    </div>
    <div class="installed" hidden>
      <div class="line">
        <span class="tag ok">${icon('check', 14)}<span></span></span>
        <div class="actions">
          <button class="link launch">打开 Orca</button>
          <button class="link rollback">${icon('rewind', 14)}回滚</button>
        </div>
      </div>
      <div class="backup line" hidden>
        <span></span>
        <button class="link open-backup">${icon('folder', 14)}打开备份目录</button>
      </div>
      <div class="launcher line" hidden>
        <span class="muted" role="status"></span>
        <button class="link open-launcher">${icon('folder', 14)}查看启动器</button>
      </div>
      <div hidden class="notice"></div>
    </div>
    ${pathField('zipPath', '离线包', app.zipPath || '', '选择离线包或输入 .zip 文件路径', 'zip')}
    <div class="inspection" role="status" hidden></div>
    <div hidden class="error" role="alert"></div>
    <details class="credentials">
      <summary>Orca 服务配置 <span class="muted"></span></summary>
      <p id="gatewayScope">填写地址和密钥后自动保存。同步后，密钥保存在本机 Orca 设置中，用于图形聊天和终端。</p>
      <div class="stack">
        <label class="field">模型服务地址
          <input type="url" id="gateway" aria-describedby="gatewayScope" autocomplete="off" spellcheck="false" placeholder="https://ai.example.com/v1">
        </label>
        <label class="field">API 密钥
          <input type="password" id="apiKey" aria-describedby="gatewayScope" autocomplete="off" spellcheck="false">
        </label>
      </div>
      <div class="line gateway-actions">
        <span id="testHint">仅查询模型列表，不发送消息。</span>
        <button type="button" class="small test-gateway" aria-describedby="testHint">测试连接</button>
      </div>
      <p class="gateway-feedback" role="status" hidden></p>
    </details>
    <div class="extras"></div>
    <details class="location">
      <summary>安装位置 <span></span></summary>
      ${pathField('installDir', '安装目录', app.detectedState?.installDir || app.defaultInstallDir)}
      <p class="muted">首次安装请选择独立的空文件夹，也可输入要新建的目录。</p>
    </details>
    <p class="trust" hidden>${icon('lock', 15)}<span>请仅安装可信离线包。安装会运行包内程序，按需更新 Orca 设置、用户 PATH 和本地工具授权。</span></p>
    <button class="primary large" disabled>一键开始安装</button>
  </div>`
  const find = selector => $(selector, root)
  const zip = find('#zipPath'), dir = find('#installDir'), key = find('#apiKey'), gateway = find('#gateway')
  const primary = find('.primary'), inspection = find('.inspection')
  const credentials = find('.credentials')
  const test = find('.test-gateway'), feedback = find('.gateway-feedback')
  const backup = find('.open-backup')
  const paths = () => ({zipPath: zip.value.trim(), installDir: dir.value.trim()})
  const localDesktop = () => dir.value.trim() === (app.detectedState?.installDir || app.defaultInstallDir)
    ? (manifest ? registered : app.registeredOrca) : null
  let state = app.detectedState, stateDir = dir.value, manifest, registered, inspected
  let timer, revision = 0, pending = false, error = ''
  let installedAt = state?.installedAt, context, edited = false
  let operation, canInstall = false, launching = false
  let saveTimer, unsaved = false, probeFailure = ''

  // A directory selected for inspection does not authorize using its credentials.
  function currentInstallation() {
    const path = app.detectedState?.installDir
    return path && path === dir.value.trim() && path === state?.installDir ? state : null
  }

  function currentService() {
    const installed = currentInstallation()
    if (installed) return installed
    if (!app.detectedState && !state && app.hasPendingService) return {gateway: app.gateway, hasApiKey: true}
  }

  function upgrading() {
    return !!(canInstall && manifest?.orca?.version && localDesktop()?.upgradeAvailable)
  }

  function serviceStatus(message, failed = false, sync = '') {
    feedback.classList.toggle('failed', failed)
    feedback.classList.toggle('waiting', sync === 'pending' && !failed)
    feedback.toggleAttribute('data-sync', !!gatewayNotice(sync))
    report(feedback, message)
    launcherStatus(currentInstallation())
  }

  function savedFeedback(message, sync = '') {
    // A successful local write says nothing about a failed connection test.
    serviceStatus(probeFailure ? message + ' ' + probeFailure : message, sync === 'failed' || !!probeFailure, sync)
  }

  function syncFeedback(saved) {
    const {gatewaySync, orcaRunning} = saved
    const message = gatewayNotice(gatewaySync, orcaRunning) ||
      '服务配置已保存。' + (orcaRunning ? '重启 Orca 后请新建聊天或终端。' : restartHint)
    savedFeedback(message, gatewaySync)
  }

  function launcherStatus(saved) {
    const {orcaRunning, hasLauncher} = saved || {}
    // Keep the status next to the launch button when it isn't visible below.
    const sync = credentials.open && feedback.hasAttribute('data-sync') ? '' : saved?.gatewaySync
    const label = find('.launcher span')
    find('.launcher').hidden = !hasLauncher && !gatewayNotice(sync)
    find('.open-launcher').hidden = !hasLauncher
    label.classList.toggle('failed', sync === 'failed')
    if (sync === 'synced') label.textContent = '已同步到 Orca，请新建聊天或终端'
    else if (sync === 'pending') label.textContent = orcaRunning ? '请重启 Orca 同步服务配置' : '请从这里打开 Orca 同步服务配置'
    else if (sync === 'failed') label.textContent = '已存入 OrcaBox，未完全写入 Orca，请重启重试'
    else label.textContent = '也可用 OrcaBox-Start 打开工作台'
  }

  function updateActions() {
    const saving = operation?.saving === true
    test.disabled = pending || !!operation || launching
    test.textContent = operation && !saving ? '测试中…' : '测试连接'
    key.readOnly = gateway.readOnly = saving
    zip.readOnly = dir.readOnly = saving
    for (const picker of root.querySelectorAll('[data-pick]')) picker.disabled = saving
    primary.disabled = saving || launching || !canInstall
    find('.launch').disabled = saving || launching
    find('.rollback').disabled = saving || launching
  }

  function resetOperation() {
    clearTimeout(saveTimer)
    probeFailure = ''
    operation?.controller.abort()
    operation = null
    serviceStatus('')
    updateActions()
  }

  // Keep credentials out of browser storage. Only an edited pair for this
  // installation (or a fresh installer profile) is eligible for autosave.
  function readyToSave() {
    if (!unsaved || pending || !key.value.trim()) return false
    if (!currentInstallation() && (app.detectedState || state)) return false
    return !!(gateway.value.trim() || currentInstallation()?.gateway)
  }

  function scheduleSave() {
    clearTimeout(saveTimer)
    if (readyToSave() && !operation && !launching) {
      saveTimer = setTimeout(() => configure(true), 900)
    }
  }

  function serviceInputs(checkConnection, automatic = false) {
    const saved = currentService()
    const address = gateway.value.trim(), apiKey = key.value.trim()
    const reject = (field, message) => {
      serviceStatus(message, true)
      if (!automatic) {
        credentials.open = true
        field.focus()
      }
    }
    if (address) {
      let url
      try { url = new URL(address) } catch {}
      if (!url || !/^https?:\/\//i.test(address) || url.username || url.password || /[?#\s]/.test(address)) {
        return reject(gateway, '请填写完整的 HTTP 或 HTTPS 地址，不要包含账号、密钥或查询参数。')
      }
    }
    if (checkConnection && !address && !saved?.gateway) return reject(gateway, '请填写模型服务地址。')
    if (!apiKey && saved?.hasApiKey && address && gatewayBase(address) !== gatewayBase(saved.gateway)) {
      return reject(key, '更改服务地址后，请重新填写 API 密钥。')
    }
    if (checkConnection && !apiKey && !saved?.hasApiKey) return reject(key, '请填写 API 密钥。')
    return {gateway: address, apiKey}
  }

  async function configure(saving) {
    const installDir = currentInstallation()?.installDir || ''
    if (operation || pending || launching || (saving && !readyToSave())) return
    clearTimeout(saveTimer)
    if (!saving) probeFailure = ''
    const inputs = serviceInputs(!saving, saving)
    if (!inputs) return
    const safeText = (value, fallback) => typeof value === 'string' && value &&
      !(inputs.apiKey && value.includes(inputs.apiKey)) && !value.includes('://') ? value : fallback
    serviceStatus(saving ? '正在保存…' : '')
    const own = operation = {saving, controller: new AbortController()}
    updateActions()
    try {
      const route = saving ? 'gateway' : 'gateway/test'
      const result = await api(route, {installDir, ...inputs}, 'POST', own.controller.signal)
      if (own !== operation) return
      if (saving && !installDir) {
        if (!result.hasPendingService || result.gateway !== inputs.gateway || state || app.detectedState) {
          return serviceStatus('无法确认保存结果，请重新检查服务配置。', true)
        }
        key.value = ''
        unsaved = false
        edited = false
        publish({...app, hasPendingService: true, gateway: result.gateway})
        savedFeedback('已保存到本机，安装时自动使用。')
      } else if (saving) {
        const next = result.detectedState
        if (next?.installDir !== installDir || currentInstallation()?.installDir !== installDir) {
          return serviceStatus('无法确认保存结果，请重新检查安装目录。', true)
        }
        key.value = gateway.value = ''
        unsaved = false
        edited = false
        state = next
        installedAt = state.installedAt
        publish({...app, detectedState: state, gateway: state.gateway || ''})
        syncFeedback(state)
        if (state.orcaRunning && state.gatewaySync !== 'synced' && !canInstall && !root.hidden && !$('dialog[open]')) {
          offerRestart(installDir, {saved: true})
        }
      } else {
        serviceStatus(safeText(result.message, '已连接到模型服务。'))
      }
      return true
    } catch (e) {
      if (own !== operation) return
      const reason = safeText(e.message, saving ? '自动保存失败，请检查后按回车重试。'
        : '连接失败，请检查服务地址、API 密钥和网络。')
      if (!saving) probeFailure = reason
      serviceStatus(reason, true)
    } finally {
      if (own === operation) {
        operation = null
        updateActions()
        if (!saving) scheduleSave()
      }
    }
  }

  function render() {
    const saved = currentInstallation()
    const nextContext = dir.value.trim() + (saved ? ':installed' : ':new')
    if (context !== nextContext) {
      unsaved = false
      resetOperation()
      key.value = ''
      edited = false
      context = nextContext
      credentials.open = !saved
    }
    if (!edited) gateway.value = app.detectedState ? '' : app.gateway || ''
    gateway.placeholder = saved?.gateway || 'https://ai.example.com/v1'
    gateway.title = saved?.gateway || ''
    const hasKey = currentService()?.hasApiKey
    key.placeholder = hasKey ? '留空沿用已保存的密钥' : '可稍后配置'
    $('summary span', credentials).textContent = hasKey ? '密钥已保存' : saved ? '尚未保存密钥' : '选填'
    const local = localDesktop()
    find('.location').hidden = !!local
    find('h1').textContent = local ? '更新工作台和助手' : state ? '更新您的 AI 助手' : '安装您的 AI 助手'
    find('.intro p').textContent = local
      ? `已检测到本机 Orca ${local.version}。选择离线包即可在原位置更新。`
      : state ? '自动保留已有密钥、服务地址和个人扩展。' : '选择外网带入的离线包，即可安装 Orca 和 AI 助手。'
    find('.installed').hidden = !state
    if (state) {
      const desktop = state.reusedOrcaVersion ? `本机 Orca ${state.reusedOrcaVersion}` : `已安装 Orca ${state.orca?.version || ''}`
      find('.installed .tag span').textContent = `${desktop} · ${state.agents?.length || 0} 个助手`
      find('.backup').hidden = !state.orcaBackupDir
      launcherStatus(saved)
      find('.backup span').textContent = (state.orcaUpgradedFrom ? `Orca ${state.orcaUpgradedFrom} 的` : '') + '用户数据已备份'
      backup.title = state.orcaBackupDir || ''
      report(find('.installed .notice'), state.warnings?.join('\n'))
      find('.rollback').hidden = !state.canRollback
    }

    find('.location summary span').textContent = dir.value
    find('.location summary span').title = dir.value
    inspection.hidden = !pending && !manifest
    inspection.innerHTML = pending ? html`<p class="muted">正在读取安装信息…</p>` : manifest ? componentList(manifest, state, registered) : ''
    let reason = error
    if (manifest && platform(manifest) !== platform(app)) {
      reason = '此离线包不适用于本机。请选择 ' + systems[platform(app)] + ' 的离线包。'
    } else if (manifest && !state && manifest.packType !== 'full' && !(local && manifest.packType === 'update-agents')) {
      reason = local ? '首次接入本机 Orca 需要完整离线包或助手更新包。' : '所选目录尚未安装 OrcaBox。请使用完整离线安装包，或更改安装位置。'
    }
    report(find('.error'), reason)
    canInstall = !!manifest && !!dir.value.trim() && !pending && !reason
    primary.textContent = upgrading()
      ? '更新本机 Orca 和助手 CLI'
      : local ? (manifest?.packType === 'update-ext' ? '更新扩展' : '更新助手 CLI')
        : state ? '一键更新' : '一键开始安装'
    find('.trust').hidden = !canInstall
    updateActions()
    scheduleSave()
  }

  // The paths are editable even without a desktop picker. A slow inspect of
  // an earlier path must never authorize installation from the current path.
  function inspect(delay = 0) {
    clearTimeout(timer)
    resetOperation()
    const token = ++revision
    const request = paths()
    if (stateDir !== request.installDir) state = null
    // Only the latest inspection can authorize an in-place update.
    manifest = registered = inspected = null
    error = ''
    pending = !!request.installDir
    if (!pending) error = '请填写安装目录。'
    render()
    if (!pending) return
    timer = setTimeout(async () => {
      try {
        const data = await api('inspect', request)
        if (token !== revision) return
        inspected = request
        manifest = data.manifest
        registered = data.registeredOrca
        state = data.detectedState
        stateDir = request.installDir
      } catch (e) {
        if (token !== revision) return
        error = e.message
      }
      pending = false
      render()
    }, delay)
  }

  wirePickers(root)
  credentials.addEventListener('toggle', () => launcherStatus(currentInstallation()))
  for (const field of [zip, dir]) {
    field.addEventListener('input', () => inspect(400))
    field.addEventListener('change', () => {
      if (pending || field.value.trim() !== inspected?.[field.id]) inspect()
    })
  }
  for (const field of [gateway, key]) {
    field.addEventListener('input', () => {
      if (field === gateway) edited = true
      unsaved = true
      resetOperation()
      scheduleSave()
    })
    field.addEventListener('keydown', event => {
      if (event.key === 'Enter' && !event.isComposing) configure(true)
    })
  }
  test.addEventListener('click', () => configure(false))
  window.addEventListener('pagehide', () => {
    clearTimeout(saveTimer)
    if (!operation?.saving) {
      resetOperation()
      if (readyToSave()) configure(true)
    }
    key.value = ''
  })
  primary.addEventListener('click', async () => {
    const request = paths()
    if (request.zipPath !== inspected?.zipPath || request.installDir !== inspected?.installDir) return inspect()
    // A click immediately after pasting must not race the debounce timer.
    // Keep the saved pair even if installation is cancelled or fails.
    if (readyToSave()) {
      if (operation && !operation.saving) resetOperation()
      if (!await configure(true)) return
      if (request.zipPath !== inspected?.zipPath || request.installDir !== inspected?.installDir || !canInstall) return
    }
    const inputs = serviceInputs(false)
    if (!inputs) return
    const upgradeOrca = upgrading()
    const useInstalledOrca = !!localDesktop()
    const options = {...request, ...inputs, upgradeOrca, useInstalledOrca}
    if (useInstalledOrca) delete options.installDir
    const token = revision
    const begin = (closeOrca = false) => {
      if (revision !== token || !canInstall) throw new Error('离线包或安装位置已变化，请重新检查。')
      unsaved = false
      resetOperation()
      startTask('install', {...options, closeOrca})
      key.value = ''
    }
    if (upgradeOrca && registered?.running) {
      modal('退出 Orca 并更新？', html`<p>请先保存工作。确认后会请求 Orca 正常退出，再原位更新工作台和助手 CLI。</p>
        <p class="muted">如果 Orca 提示保存，请先处理提示。不会强制关闭。</p>`, '确认退出并更新', () => begin(true))
    } else begin()
  })
  const open = find('.launch')
  open.addEventListener('click', async () => {
    if (readyToSave()) {
      if (operation && !operation.saving) resetOperation()
      if (!await configure(true) || $('dialog[open]')) return
    }
    const path = state.installDir, token = revision
    const current = () => revision === token && !root.hidden && !$('dialog[open]') && currentInstallation()?.installDir === path
    await busy(open, () => {
      launching = true
      updateActions()
      return launch(path, current)
    }, message => { if (current()) toast(message) })
    launching = false
    updateActions()
    scheduleSave()
  })
  backup.addEventListener('click', () => busy(backup, () => openFolder(state.orcaBackupDir)))
  const locate = find('.open-launcher')
  locate.addEventListener('click', () => busy(locate, () => openFolder(state.installDir + (app.targetOS === 'windows' ? '\\bin' : '/bin'))))
  find('.rollback').addEventListener('click', () => {
    const installDir = state.installDir
    modal('回滚 OrcaBox 组件？', html`<p>请先退出 Orca。仅恢复上次更新前的 OrcaBox 组件，单独安装的本机 Orca 不会降级。</p>
      <p class="notice">${installDir}</p>`, '确认回滚', () => startTask('rollback', {installDir}), true)
  })

  personalExtras(find('.extras'))
  observe(() => {
    if (installedAt !== app.detectedState?.installedAt) {
      installedAt = app.detectedState?.installedAt
      state = app.detectedState
      stateDir = dir.value = state?.installDir || app.defaultInstallDir
      zip.value = ''
      context = undefined
      manifest = registered = inspected = null
      pending = false
      error = ''
      ++revision
      clearTimeout(timer)
    } else if (currentInstallation() && state !== app.detectedState) {
      const changed = state.gatewaySync !== app.detectedState.gatewaySync || state.orcaRunning !== app.detectedState.orcaRunning
      state = app.detectedState
      if (changed && !edited && !key.value && !operation) {
        if (gatewayNotice(state.gatewaySync)) syncFeedback(state)
        else if (feedback.hasAttribute('data-sync')) serviceStatus('')
      }
    }
    render()
  })
  if (zip.value) inspect()
}
