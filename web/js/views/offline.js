import {api} from '../api.js'
import {app, observe, packTypes, platform, publish, systems} from '../store.js'
import {$, html, icon} from '../ui/html.js'
import {busy, openFolder, pathField, report, toast, wirePickers} from '../ui/controls.js'
import {modal} from '../ui/modal.js'
import {extensionStatus, gatewayNotice, launch, nativeSummary, restartHint} from '../ui/orca.js'
import {availableModels, catalogFailure, modelOptions, publishService, refreshModels, saveService, serviceReport, serviceText} from '../ui/service.js'
import {isDocument, kinds, personalExtras} from './extensions.js'
import {startTask} from './progress.js'

// Match bridge.GatewayURLs for route aliases. The server verifies the
// destination again before it ever reads a saved credential for a request.
function gatewayBase(address = '') {
  return address.trim().replace(/\/+$/, '').replace(/\/v1(?:\/(?:chat\/completions|responses|messages|models))?$/, '')
}

const reenterKey = '更改服务地址后，请重新填写 API 密钥。'

function bundledAgents(manifest) {
  return manifest?.packType === 'update-ext' ? [] : manifest?.agents || []
}

function componentList(manifest, state, registered) {
  const external = registered?.version || state?.reusedOrcaVersion
  const installed = new Map((state?.agents || []).map(agent => [agent.id, agent.version]))
  const version = (from, to) => from && from !== to ? `${from} → ${to}` : to
  const agents = bundledAgents(manifest), tools = manifest.mcps || [], skills = manifest.skills || []
  const extensions = manifest.extensions || []
  const contents = !agents.length ? `${skills.length + tools.length + extensions.length} 项扩展`
    : agents.length <= 2 ? agents.map(a => a.name || a.id).join('、') : `${agents.length} 个助手`
  const created = new Date(manifest.createdAt)
  return html`<details class="components" ${state && !registered?.upgradeAvailable && agents.length < 2 ? 'open' : ''}>
    <summary>${packTypes[manifest.packType]} · ${contents}</summary>
    <div class="line"><span>适用系统</span>${systems[platform(manifest)] || platform(manifest)}</div>
    ${created.getFullYear() > 2000 ? html`<div class="line"><span>打包时间</span>${created.toLocaleString('zh-CN')}</div>` : ''}
    ${manifest.orca ? html`<div class="line"><span>${external ? '随包 Orca' : 'Orca'}</span><code>${external ? manifest.orca.version : version(state?.orca?.version, manifest.orca.version)}</code></div>` : ''}
    ${agents.map(a => html`<div class="line package-agent"><span>${a.name || a.id}</span><code>${version(installed.get(a.id), a.version)}</code></div>`)}
    ${skills.length ? html`<p>技能 · ${skills.map(s => s.name).join('、')}</p>` : ''}
    ${tools.length ? html`<p>MCP · ${tools.map(s => s.name).join('、')}</p>` : ''}
    ${Object.entries(kinds).map(([kind, label]) => {
      const items = extensions.filter(e => e.kind === kind)
      return items.length ? html`<p>${label} · ${items.map(e => e.name).join('、')}</p>` : ''
    })}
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
      <div class="extension-status" hidden></div>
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
    <div hidden class="desktop-issue notice">
      <p role="alert"></p>
      <button type="button" class="small recheck-desktop">重新检查 Orca</button>
    </div>
    <details class="credentials">
      <summary>Orca 服务配置 <span class="muted"></span><span class="native-alert" hidden></span></summary>
      <p id="gatewayScope">服务地址、密钥和默认模型会自动保存到本机，供 Orca 所有助手的图形聊天和终端使用。改写配置前会备份原文件，尽量保留其他设置。</p>
      <div class="stack">
        <label class="field">模型服务地址
          <input type="url" id="gateway" aria-describedby="gatewayScope" autocomplete="off" spellcheck="false" placeholder="https://ai.example.com/v1">
        </label>
        <label class="field">API 密钥
          <input type="password" id="apiKey" aria-describedby="gatewayScope" autocomplete="off" spellcheck="false">
        </label>
        <div class="gateway-actions">
          <label class="field model-field">默认模型
            <select id="model" aria-describedby="testHint"><option value="">使用默认模型</option></select>
          </label>
          <button type="button" class="small test-gateway" aria-describedby="testHint">获取模型</button>
        </div>
      </div>
      <p id="testHint"></p>
      <p class="gateway-feedback" role="status" hidden></p>
      <div class="native-result" role="status"></div>
    </details>
    <div class="extras"></div>
    <details class="location">
      <summary>安装位置 <span></span></summary>
      ${pathField('installDir', '安装目录', app.detectedState?.installDir || app.defaultInstallDir)}
      <p class="muted">首次安装请选择独立的空文件夹，也可输入要新建的目录。</p>
    </details>
    <p class="trust" hidden>${icon('lock', 15)}<span>请仅安装可信离线包。安装会运行包内程序，按需更新 Orca 设置、用户 PATH 和本地工具授权。<span class="document-notice" hidden>团队规则、自定义智能体和快捷指令会同步到所有支持的助手，同名文件先备份再覆盖。</span></span></p>
    <button class="primary large" disabled>一键开始安装</button>
  </div>`
  const find = selector => $(selector, root)
  const zip = find('#zipPath'), dir = find('#installDir'), key = find('#apiKey'), gateway = find('#gateway')
  const model = find('#model')
  const primary = find('.primary'), inspection = find('.inspection')
  const credentials = find('.credentials')
  const test = find('.test-gateway'), feedback = find('.gateway-feedback')
  const backup = find('.open-backup')
  const paths = () => ({zipPath: zip.value.trim(), installDir: dir.value.trim()})
  const localDesktop = () => dir.value.trim() === (app.detectedState?.installDir || app.defaultInstallDir)
    ? (inspected ? registered : app.registeredOrca) : null
  let desktopIssue = app.desktopIssue
  let state = app.detectedState, stateDir = dir.value, manifest, registered, inspected
  let renderedManifest
  let timer, revision = 0, pending = false, error = ''
  let installedAt = state?.installedAt, context, edited = false
  let operation, canInstall = false, launching = false
  let saveTimer, blurTimer, unsaved = false
  let selection, modelNotice = '', modelMissing = false
  let needsSelection = false

  // A directory selected for inspection does not authorize using its credentials.
  function currentInstallation() {
    const path = app.detectedState?.installDir
    return path && path === dir.value.trim() && path === state?.installDir ? state : null
  }

  function updateInspection() {
    inspection.hidden = !pending && !manifest
    if (!manifest || renderedManifest !== manifest) {
      renderedManifest = manifest
      inspection.innerHTML = pending ? html`<p class="muted">正在读取安装信息…</p>` : manifest ? componentList(manifest, state, registered) : ''
    }
  }

  function currentService() {
    const installed = currentInstallation()
    if (installed) return installed
    if (!app.detectedState && !state && app.hasPendingService) {
      return {gateway: app.gateway, model: app.model, models: app.models, catalogReady: app.catalogReady, hasApiKey: true}
    }
  }

  function foreignDirectory() {
    return !currentInstallation() && !!(app.detectedState || state)
  }

  function changedAddress(saved = currentService()) {
    const address = gateway.value.trim()
    return !!address && gatewayBase(address) !== gatewayBase(saved?.gateway || (!app.detectedState && !state ? app.gateway : ''))
  }

  function modelChanged(saved = currentService()) {
    return selection !== undefined && selection !== (saved?.model || '')
  }

  function hasDraft(saved = currentService()) {
    return unsaved && (changedAddress(saved) || !!key.value.trim() || modelChanged(saved))
  }

  function updateModels(saved, changed) {
    const account = changed || key.value.trim() ? null : saved
    modelOptions(model, account, selection)
    model.disabled = !!operation || model.options.length < 2
  }

  function serviceLabels() {
    const saved = currentService()
    const changed = changedAddress(saved)
    updateModels(saved, changed)
    const needsKey = changed && saved?.hasApiKey && !key.value.trim()
    const draft = hasDraft(saved)
    key.placeholder = changed && saved?.hasApiKey ? '请重新填写密钥' : saved?.hasApiKey ? '留空沿用已保存的密钥' : '可稍后配置'
    gateway.placeholder = saved?.gateway || 'https://ai.example.com/v1'
    gateway.title = saved?.gateway || ''
    const summary = $('summary span', credentials)
    const config = draft || pending ? null : serviceReport(saved)
    const {failed, needsModel} = config || {}
    summary.classList.toggle('failed', !!needsKey)
    summary.textContent = needsKey ? '请重新填写密钥' : draft ? '尚未保存'
      : saved?.hasApiKey ? 'OrcaBox 已保存' : saved ? '尚未保存密钥' : '选填'
    if (!draft && !needsKey && saved?.hasApiKey && (saved.catalogReady || saved.models?.length)) {
      const count = availableModels(saved).length
      summary.textContent += count ? ' · ' + count + ' 个网关模型' : ' · 暂无可用模型'
    }
    const alert = find('.native-alert')
    alert.classList.toggle('failed', !!failed?.length)
    report(alert, failed?.length ? ' · 部分助手未配置' : needsModel?.length && (!saved.catalogReady || saved.models?.length) ? ' · 请选择模型' : '')
    find('.native-result').innerHTML = nativeSummary(config)
    if (needsKey && feedback.hidden) serviceStatus(reenterKey, true)
    else launcherStatus(currentInstallation())
  }

  function upgrading() {
    return !!(canInstall && manifest?.orca?.version && localDesktop()?.upgradeAvailable)
  }

  function serviceStatus(message, failed = false, sync = '') {
    feedback.classList.toggle('failed', failed)
    feedback.classList.toggle('waiting', sync === 'pending' && !failed)
    feedback.classList.toggle('unavailable', modelMissing && !failed)
    feedback.toggleAttribute('data-sync', !!gatewayNotice(sync))
    report(feedback, message)
    launcherStatus(currentInstallation())
  }

  function savedFeedback(message, sync = '') {
    serviceStatus([message, modelNotice].filter(Boolean).join(' '), sync === 'failed', sync)
  }

  function syncFeedback(saved) {
    const {gatewaySync, orcaRunning} = saved
    const message = gatewayNotice(gatewaySync, orcaRunning) ||
      'OrcaBox 已保存服务配置。' + (orcaRunning ? '重启 Orca 后请新建聊天或终端。' : restartHint)
    savedFeedback(message, gatewaySync)
  }

  function launcherStatus(saved) {
    const {orcaRunning, hasLauncher} = saved || {}
    // Keep the status next to the launch button when it isn't visible below.
    const sync = hasDraft() || (credentials.open && feedback.hasAttribute('data-sync')) ? '' : saved?.gatewaySync
    const label = find('.launcher span')
    find('.launcher').hidden = !hasLauncher && !gatewayNotice(sync)
    find('.open-launcher').hidden = !hasLauncher
    label.classList.toggle('failed', sync === 'failed')
    if (sync === 'synced') label.textContent = '已写入 Orca 启动设置，请新建聊天或终端'
    else if (sync === 'pending') label.textContent = orcaRunning ? '待同步，请重启 Orca' : '待同步，请从这里打开 Orca'
    else if (sync === 'failed') label.textContent = orcaRunning ? '同步失败，请重启 Orca 重试' : '同步失败，请从这里打开 Orca 重试'
    else label.textContent = '也可用 OrcaBox-Start 打开工作台'
  }

  function updateActions() {
    const saving = operation?.saving === true
    test.disabled = pending || !!operation || launching
    const foreign = foreignDirectory()
    test.textContent = operation && !saving ? '获取中…' : foreign ? '测试连接' : '获取模型'
    find('#testHint').textContent = foreign ? '此目录只能测试手填的服务地址和密钥，不发送消息。'
      : '填好后按回车或离开输入框会获取模型，不发送消息。'
    model.disabled = !!operation || launching || model.options.length < 2
    key.readOnly = gateway.readOnly = saving
    zip.readOnly = dir.readOnly = saving
    for (const picker of root.querySelectorAll('[data-pick]')) picker.disabled = saving
    primary.disabled = !!operation || launching || !canInstall
    find('.launch').disabled = !!operation || launching || pending || !!desktopIssue
    find('.recheck-desktop').disabled = !!operation || launching || pending
    find('.rollback').disabled = !!operation || launching
  }

  function resetOperation() {
    clearTimeout(saveTimer)
    clearTimeout(blurTimer)
    modelNotice = ''
    modelMissing = false
    operation?.controller.abort()
    operation = null
    serviceStatus('')
    updateActions()
  }

  // Keep credentials out of browser storage. Only an edited pair for this
  // installation (or a fresh installer profile) is eligible for autosave.
  function readyToSave() {
    if (!unsaved || pending) return false
    if (foreignDirectory()) return false
    const saved = currentService()
    const reuse = saved?.hasApiKey && !changedAddress(saved) && modelChanged(saved)
    return !!(gateway.value.trim() || saved?.gateway) && (!!key.value.trim() || reuse)
  }

  function scheduleSave() {
    clearTimeout(saveTimer)
    if (readyToSave() && !operation && !launching) {
      saveTimer = setTimeout(() => {
        if (selection !== undefined || ![gateway, key].includes(document.activeElement)) configure()
      }, selection === undefined ? 900 : 180)
    }
  }

  function serviceInputs(checkConnection, automatic = false) {
    const saved = currentService()
    // A fresh installation reuses a locally saved key only when the address
    // is explicit. An existing installation can preserve it via a blank URL.
    const address = gateway.value.trim() || (!saved?.installDir && saved?.gateway) || ''
    const apiKey = key.value.trim()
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
    if (!apiKey && saved?.hasApiKey && changedAddress(saved)) return reject(key, reenterKey)
    if (checkConnection && !apiKey && !saved?.hasApiKey) return reject(key, '请填写 API 密钥。')
    const result = {gateway: address, apiKey}
    if (!apiKey && !changedAddress(saved) && !foreignDirectory()) result.model = model.value
    return result
  }

  function applyService(next) {
    key.value = gateway.value = ''
    unsaved = edited = false
    selection = undefined
    if (next.installDir) {
      state = next
      installedAt = state.installedAt
    }
    publishService(next)
  }

  async function configure(catalog = false) {
    const installDir = currentInstallation()?.installDir || ''
    const saving = readyToSave()
    if (operation || pending || launching || (!catalog && !saving)) return
    clearTimeout(blurTimer)
    clearTimeout(saveTimer)
    modelNotice = ''
    modelMissing = false
    const inputs = serviceInputs(catalog, !catalog)
    if (!inputs) return
    const own = operation = {saving, controller: new AbortController()}
    const signal = own.controller.signal
    serviceStatus(saving ? '正在保存…' : '正在获取模型…')
    updateActions()
    try {
      if (foreignDirectory()) {
        // Only a fully typed connection can be tested outside this install.
        const result = await api('gateway/test', {installDir: '', ...inputs}, 'POST', signal)
        if (own === operation) serviceStatus(serviceText(result.message, inputs.apiKey, '已查询模型列表。'))
        return
      }
      if (saving) {
        const next = await saveService(installDir, inputs, signal)
        if (own !== operation || foreignDirectory()) return
        applyService(next)
      }
      if (catalog) {
        const saved = currentService()
        if (!saved?.hasApiKey || !saved.gateway) throw new Error('请先保存服务地址和密钥。')
        own.saving = false
        updateActions()
        serviceStatus('正在获取模型…')
        const {next, removed, notice} = await refreshModels(saved, signal)
        if (own !== operation) return
        if (foreignDirectory() || (installDir && saved !== currentInstallation())) {
          return serviceStatus('安装信息已变化，请重新获取模型。', true)
        }
        modelMissing = removed
        modelNotice = notice
        applyService(next)
      }
      if (installDir) syncFeedback(state)
      else savedFeedback('OrcaBox 已保存，安装时自动使用。')
      return true
    } catch (e) {
      if (own !== operation) return
      const reason = serviceText(e.message, inputs.apiKey, own.saving ? '自动保存失败，请检查后按回车重试。'
        : '获取失败，请检查服务地址、API 密钥和网络。')
      const failedRefresh = !own.saving && !foreignDirectory()
      serviceStatus([failedRefresh && saving ? 'OrcaBox 已保存。' : '', reason,
        failedRefresh ? catalogFailure(currentService()) : ''].filter(Boolean).join(' '), true)
    } finally {
      if (own === operation) {
        operation = null
        updateActions()
      }
    }
  }

  function render() {
    updateInspection()
    const saved = currentInstallation()
    const nextContext = dir.value.trim() + (saved ? ':installed' : ':new')
    if (context !== nextContext) {
      unsaved = false
      resetOperation()
      key.value = ''
      edited = false
      selection = undefined
      context = nextContext
      credentials.open = !saved
      needsSelection = false
    }
    const needsModel = !!serviceReport(saved)?.needsModel?.length ||
      (saved?.hasApiKey && saved.gateway && !availableModels(saved).length)
    if (needsModel && !needsSelection) credentials.open = true
    needsSelection = needsModel
    if (!edited) gateway.value = app.detectedState || state ? '' : app.gateway || ''
    serviceLabels()
    const local = localDesktop()
    find('.location').hidden = !!local
    find('h1').textContent = local ? '更新工作台和助手' : state ? '更新您的 AI 助手' : '安装您的 AI 助手'
    find('.intro p').textContent = local
      ? `已检测到本机 Orca ${local.version}。选择离线包即可在原位置更新。`
      : state ? '自动保留已有密钥、服务地址和个人扩展。' : '选择外网带入的离线包，即可安装 Orca 和 AI 助手。'
    find('.installed').hidden = !state
    const extensions = find('.installed .extension-status')
    extensionStatus(extensions, saved ? app.detectedState : null, async review => {
      const detectedState = await review()
      publish({...app, detectedState})
    })
    // A pending ZIP inspection can replace the displayed permission snapshot.
    if (pending) {
      for (const button of extensions.querySelectorAll('.review-plugin')) button.disabled = true
    }
    if (state) {
      find('.launch').textContent = saved?.orcaRunning ? '重启 Orca' : '打开 Orca'
      const desktop = state.reusedOrcaVersion ? `本机 Orca ${state.reusedOrcaVersion}` : `已安装 Orca ${state.orca?.version || ''}`
      find('.installed .tag span').textContent = `${desktop} · 共 ${state.agents?.length || 0} 个助手`
      find('.backup').hidden = !state.orcaBackupDir
      find('.backup span').textContent = (state.orcaUpgradedFrom ? `Orca ${state.orcaUpgradedFrom} 的` : '') + '用户数据已备份'
      backup.title = state.orcaBackupDir || ''
      report(find('.installed .notice'), state.warnings?.join('\n'))
      find('.rollback').hidden = !state.canRollback
    }

    find('.location summary span').textContent = dir.value
    find('.location summary span').title = dir.value
    let reason = error
    if (manifest && platform(manifest) !== platform(app)) {
      reason = '此离线包不适用于本机。请选择 ' + systems[platform(app)] + ' 的离线包。'
    } else if (manifest && !desktopIssue && !state && manifest.packType !== 'full' && !(local && manifest.packType === 'update-agents')) {
      reason = local ? '首次接入本机 Orca 需要完整离线包或助手更新包。' : '所选目录尚未安装 OrcaBox。请使用完整离线安装包，或更改安装位置。'
    }
    report(find('.error'), reason)
    find('.desktop-issue').hidden = !desktopIssue || pending
    find('.desktop-issue p').textContent = desktopIssue || ''
    canInstall = !!manifest && !!dir.value.trim() && !pending && !reason && !desktopIssue
    primary.textContent = upgrading()
      ? '更新本机 Orca 和助手 CLI'
      : local ? (manifest?.packType === 'update-ext' ? '更新扩展' : '更新助手 CLI')
        : state ? '一键更新' : '一键开始安装'
    find('.trust').hidden = !canInstall
    find('.document-notice').hidden = !(app.hasTeamDocuments || [manifest, state].some(item => item?.extensions?.some(isDocument)))
    updateActions()
    scheduleSave()
  }

  // The paths are editable even without a desktop picker. A slow inspect of
  // an earlier path must never authorize installation from the current path.
  function inspect(delay = 0) {
    clearTimeout(timer)
    resetOperation()
    const token = ++revision
    const previous = app.detectedState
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
        desktopIssue = data.desktopIssue
        state = app.detectedState !== previous && app.detectedState?.installDir === request.installDir
          ? app.detectedState : data.detectedState
        stateDir = request.installDir
      } catch (e) {
        if (token !== revision) return
        error = e.message
      }
      pending = false
      // Keep launch/restart tied to the currently inspected installation.
      // A directory chosen by the user never becomes a credential source.
      if (currentInstallation() && state !== app.detectedState && !error) {
        installedAt = state.installedAt
        return publishService(state)
      }
      render()
    }, delay)
  }

  wirePickers(root)
  find('.recheck-desktop').addEventListener('click', () => inspect())
  credentials.addEventListener('toggle', () => launcherStatus(currentInstallation()))
  for (const field of [zip, dir]) {
    field.addEventListener('input', () => inspect(400))
    field.addEventListener('change', () => {
      if (pending || field.value.trim() !== inspected?.[field.id]) inspect()
    })
  }
  for (const field of [gateway, key, model]) {
    field.addEventListener(field === model ? 'change' : 'input', () => {
      if (field === model) {
        selection = model.value
      } else {
        selection = undefined
        if (field === gateway) edited = true
      }
      unsaved = true
      resetOperation()
      serviceLabels()
      scheduleSave()
    })
    field.addEventListener('keydown', event => {
      if (event.key === 'Enter' && !event.isComposing && field !== model && readyToSave()) {
        event.preventDefault()
        configure(!!key.value.trim())
      }
    })
    if (field === model) continue
    field.addEventListener('blur', event => {
      if ([gateway, key, model, test, primary, find('.launch')].includes(event.relatedTarget)) return
      clearTimeout(blurTimer)
      // The next guide step explicitly points at the model query button.
      // Preserve autosave without sending two model requests for one action.
      if (event.relatedTarget?.closest('.guide-next')) return scheduleSave()
      blurTimer = setTimeout(() => {
        if (document.hidden || root.hidden || $('dialog[open]') || [key, gateway].includes(document.activeElement)) return
        if (readyToSave() && key.value.trim()) configure(true)
      }, 0)
    })
  }
  test.addEventListener('click', async () => {
    const loaded = await configure(true)
    if (!foreignDirectory() && !operation) {
      const detail = loaded ? (model.disabled ? 'empty' : 'ready') : 'failed'
      test.dispatchEvent(new CustomEvent('models-checked', {detail}))
    }
  })
  window.addEventListener('pagehide', () => {
    clearTimeout(saveTimer)
    if (!operation?.saving) {
      resetOperation()
      if (readyToSave()) configure()
    }
    key.value = ''
  })
  primary.addEventListener('click', async () => {
    const request = paths()
    if (request.zipPath !== inspected?.zipPath || request.installDir !== inspected?.installDir) return inspect()
    // A click immediately after pasting must not race the debounce timer.
    // Keep the saved pair even if installation is cancelled or fails.
    if (readyToSave()) {
      if (!await configure(!!key.value.trim())) return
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
      const install = {...options, closeOrca}
      if (closeOrca) install.stopOrcaBackground = true
      startTask('install', install)
      key.value = ''
    }
    if (upgradeOrca && registered?.running) {
      const confirmation = modal('退出 Orca 并更新？', html`
        <p>请先保存工作。安装器会先请求 Orca 正常退出，再开始更新。</p>
        <p class="stop-warning">如果所有窗口都已关闭但文件仍被占用，安装器会结束本次更新涉及的 Orca 后台进程。<strong>未保存的工作可能丢失。</strong></p>`, '确认退出并更新', () => {
        if (confirmation.closest('dialog[open]')) begin(true)
      })
    } else begin()
  })
  const open = find('.launch')
  open.addEventListener('click', async () => {
    if (pending || !state || !serviceInputs(hasDraft())) return
    if (readyToSave()) {
      if (!await configure(!!key.value.trim()) || $('dialog[open]')) return
    }
    const path = state.installDir, token = revision
    const current = () => revision === token && !hasDraft() && !root.hidden && !$('dialog[open]') && currentInstallation()?.installDir === path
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
      desktopIssue = app.desktopIssue
      pending = false
      error = ''
      ++revision
      clearTimeout(timer)
    } else if (currentInstallation() && state !== app.detectedState) {
      const newModel = state.model !== app.detectedState.model
      const changed = newModel || state.gatewaySync !== app.detectedState.gatewaySync || state.orcaRunning !== app.detectedState.orcaRunning
      state = app.detectedState
      if (changed && !edited && !key.value && !operation) {
        if (newModel) {
          selection = undefined
          unsaved = false
          resetOperation()
        }
        if (gatewayNotice(state.gatewaySync)) syncFeedback(state)
        else if (feedback.hasAttribute('data-sync')) serviceStatus('')
      }
    }
    render()
  })
  if (zip.value) inspect()
}
