import {api} from '../api.js'
import {app, publish} from '../store.js'
import {$, html} from './html.js'
import {report, toast} from './controls.js'
import {show} from './modal.js'
import {documents, isDocument, kinds} from './extension-types.js'
import {availableModels, catalogFailure, modelOptions, publishService, refreshModels, saveService, serviceReport, serviceText} from './service.js'

export const restartHint = '请从这里打开 Orca，再新建聊天或终端。'
const waiting = '正在等待 Orca 退出，随后将重新打开并检查设置。如有保存提示，请先处理。'

export function gatewayNotice(sync, running = false) {
  if (sync === 'synced') return '已写入 Orca 启动设置。请新建聊天或终端。'
  if (sync === 'failed') return 'OrcaBox 已保存，同步失败。' +
    (running ? '请重启 Orca 重试。' : '请从这里打开 Orca 重试。')
  if (sync === 'pending') return 'OrcaBox 已保存，待同步。' +
    (running ? '请重启 Orca 后新建聊天或终端。' : '请从这里打开 Orca，再新建聊天或终端。')
  return ''
}

export function launchLabel(sync) {
  if (sync === 'pending') return '打开 Orca 并同步配置'
  if (sync === 'failed') return '打开 Orca 并重试同步'
  return '打开 Orca 工作台'
}

// Native CLI files and Orca's launch settings are written independently.
export function nativeSummary(config, inline = false) {
  if (!config) return ''
  const {applied, skipped, failed, needsModel, backedUp, backupFailed, rebuilt, recovery, customLocation, catalogApplied, catalogLimited} = config
  const {launchKey = [], requiresAccount = [], incompatible = [], requiresHTTPS = [], protocolLimited = []} = config
  const described = new Set([...(backupFailed || []), ...(customLocation || []), ...(recovery || [])])
  const unresolved = failed?.filter(name => !described.has(name))
  const summarize = names => names.length > 4 ? names.length + ' 个助手' : names.join('、')
  const limited = catalogLimited || []
  const other = skipped?.filter(name => !limited.includes(name))
  const synced = applied?.length && applied.length === catalogApplied?.length &&
    applied.every(name => catalogApplied.includes(name))
  if (![applied, skipped, failed, needsModel, backupFailed, rebuilt, recovery, customLocation, catalogApplied, catalogLimited, incompatible, requiresHTTPS, protocolLimited].some(items => items?.length)) return ''
  const accountNote = requiresAccount.length ? html`<span>${summarize(requiresAccount)} 部分模式仍需登录助手账号。</span>` : ''
  const protocolNote = protocolLimited.length ? html`<span>网关未声明支持 ${summarize(protocolLimited)} 所需的接口，已跳过。</span>` : ''
  return html`<div class="native-summary">
    <span>助手配置${backedUp ? ' · 已备份原配置' : ''}</span>
    ${applied?.length ? html`<span>已写入 ${summarize(applied)}${synced ? ' 的网关模型列表' : ''}</span>` : ''}
    ${applied?.length > 4 ? html`<details class="native-list">
      <summary>查看已写入的助手</summary>
      <div>${applied.join('、')}</div>
      ${launchKey.length ? html`<div>请从 Orca 启动 ${launchKey.join('、')}，由 Orca 传入密钥。</div>` : ''}
      ${limited.length ? html`<div>${limited.join('、')} 仍可能显示内置模型。</div>` : ''}
      ${accountNote}
      ${protocolNote}
    </details>` : html`${accountNote}${protocolNote}`}
    ${launchKey.length && applied?.length <= 4 ? html`<span>请从 Orca 启动 ${launchKey.join('、')}，由 Orca 传入密钥。</span>` : ''}
    ${requiresHTTPS.length ? html`<span>${summarize(requiresHTTPS)} 连接其他电脑需要 HTTPS，已跳过。</span>` : ''}
    ${incompatible.length ? html`<span>${summarize(incompatible)} 不支持当前地址或模型名称格式，已保留原配置。</span>` : ''}
    ${other?.length ? html`<span>暂未写入 ${summarize(other)}</span>` : ''}
    ${unresolved?.length ? html`<span class="failed">写入失败 ${unresolved.join('、')}。请检查文件占用和写入权限，再点“获取模型”重试。</span>` : ''}
    ${backupFailed?.length ? html`<span class="failed">${backupFailed.join('、')} 的原配置未能备份，已保留原文件。请检查可用空间和写入权限。</span>` : ''}
    ${rebuilt?.length ? html`<span>${summarize(rebuilt)} 的原配置无法合并，已备份并重新生成。</span>` : ''}
    ${recovery?.length ? html`<span class="failed">${recovery.join('、')} 未能自动恢复，请先核对原配置和本机备份。</span>` : ''}
    ${customLocation?.length ? html`<span>${customLocation.join('、')} 使用了自定义配置目录，已保留原文件。</span>` : ''}
    ${catalogApplied?.length && !synced ? html`<span>${summarize(catalogApplied)} 已写入网关模型列表。</span>` : ''}
    ${limited.length && !(applied?.length > 4) ? html`<span>${summarize(limited)} 仅部分支持网关列表，仍可能显示内置模型。</span>` : ''}
    ${needsModel?.length ? html`<span class="needs-model">${summarize(needsModel)} 需要指定模型。${inline ? '' : '请在上方选择，或点“获取模型”刷新。'}</span>` : ''}
  </div>`
}

// A successful launch can still leave settings unsynced. Only a response for
// the same installation and saved credentials may update the visible state.
function opened(previous, sync, restarted, result) {
  if (previous && previous !== app.detectedState) return
  const hint = gatewayNotice(sync, true)
  if (hint && previous) {
    publish({...app, detectedState: {...previous, gatewaySync: sync, orcaRunning: true}})
  }
  const retry = ['failed', 'pending'].includes(hint ? sync : previous?.gatewaySync)
  let message = hint || (retry ? '已打开 Orca，尚未确认服务配置是否同步。' : '已打开 Orca。')
  if (restarted) {
    message = sync === 'failed' ? 'Orca 已重新打开，服务配置同步失败。已保留本机配置。'
      : retry ? 'Orca 已重新打开，尚未确认服务配置是否同步。'
      : 'Orca 已重新打开。' + (hint || '请新建聊天或终端。')
  }
  if (result) {
    $('.message p', result).textContent = message
    $('.primary', result).textContent = retry ? '重试同步' : launchLabel(sync)
  } else toast(message)
}

function offerRestart(installDir) {
  const root = show(html`<div class="dialog-title">
    <h2 id="dialog-title">重启 Orca？</h2>
  </div>
  <div class="dialog-body stack">
    <p class="restart-message" role="status"></p>
    <div class="desktop-config"></div>
    <div hidden class="error" role="alert"></div>
  </div>
  <div class="dialog-foot">
    <button type="button" data-close>稍后</button>
    <button type="button" class="primary">确认重启</button>
  </div>`)
  desktopActions(root, installDir, {restart: true})
}

// Installation results and standalone restart prompts share the same
// controls. Only replace the configuration area, leaving the task log intact.
export function desktopActions(root, installDir, {restart}) {
  let state = app.detectedState?.installDir === installDir ? app.detectedState : null
  const windows = app.targetOS === 'windows'
  const result = $('.result', root)
  const message = $(result ? '.message p' : '.restart-message', root)
  const error = $('.error', root)
  const warning = error.textContent
  const button = $('.primary', root), later = $('[data-close]', root)
  const panel = $('.desktop-config', root)
  panel.innerHTML = html`<div class="dialog-native"></div><div class="extension-status"></div>
    ${state?.hasApiKey && state.gateway ? html`<div class="dialog-model">
      <div class="gateway-actions">
        <label class="field model-field">默认模型<select aria-describedby="model-note" disabled></select></label>
        <button type="button" class="small get-models" aria-describedby="model-note">获取模型</button>
      </div>
      <p id="model-note" role="status">获取模型会刷新网关列表，不发送消息。</p>
    </div>` : ''}
    <p id="restart-risk" class="stop-warning" hidden>请先保存工作。确认后会先请求 Orca 正常退出。${windows
      ? html`仅当所有窗口已关闭仍有残留时，才会结束本次 Orca 的后台进程。<strong>未保存的工作可能丢失。</strong>` : ''}</p>`
  const selector = $('select', panel), fetchButton = $('.get-models', panel)
  const note = $('#model-note', panel), risk = $('#restart-risk', panel)
  const active = () => button.isConnected && root.open
  const current = () => active() && (!state || state === app.detectedState)
  let phase = '', controller, saved = false

  function refresh() {
    const hint = gatewayNotice(state?.gatewaySync, restart)
    const status = hint || (saved ? 'OrcaBox 已保存服务配置。' : '')
    if (restart) {
      message.textContent = state?.gatewaySync === 'synced' ? '已写入 Orca 启动设置。重启后请新建聊天或终端。'
        : status || 'Orca 正在运行，重启可刷新工作台环境。'
    } else if (saved) message.textContent = status || restartHint
    if (!result) $('#dialog-title', root).textContent = restart ? '重启 Orca？' : '打开 Orca'
    $('.dialog-native', panel).innerHTML = nativeSummary(serviceReport(state), true)
    extensionStatus($('.extension-status', panel), state, async review => {
      if (phase || !current()) return
      controls('plugin')
      try {
        state = await review()
        publish({...app, detectedState: state})
        refresh()
      } finally { controls('') }
    })
    if (selector) modelOptions(selector, state)
    risk.hidden = !restart
    if (restart) button.setAttribute('aria-describedby', 'restart-risk')
    else button.removeAttribute('aria-describedby')
    button.textContent = restart ? '确认重启' : launchLabel(state?.gatewaySync)
    later.textContent = restart ? '稍后' : '关闭'
  }

  function controls(action) {
    phase = action
    const locked = phase === 'save' || phase === 'restart' || phase === 'plugin'
    root.dataset.locked = locked ? 'yes' : ''
    button.disabled = !!phase || !current()
    later.disabled = locked
    if (selector) {
      fetchButton.disabled = button.disabled
      fetchButton.textContent = phase === 'fetch' ? '获取中…' : '获取模型'
      selector.disabled = button.disabled || selector.options.length < 2
    }
    if (!current()) report(error, '安装状态已变化，请关闭后重新查看。')
  }

  async function configure(model) {
    if (phase || !state || !current()) return
    const catalog = model === undefined
    if (!catalog && (model === (state.model || '') || (model && !availableModels(state).includes(model)))) return
    controller = new AbortController()
    note.classList.remove('failed', 'unavailable')
    report(note, catalog ? '正在获取模型列表…' : '正在保存模型…')
    controls(catalog ? 'fetch' : 'save')
    try {
      const {signal} = controller
      const update = catalog ? await refreshModels(state, signal) : {
        next: await saveService(installDir, {gateway: '', apiKey: '', model}, signal),
        notice: model ? '模型已保存' : '已恢复默认设置。'
      }
      if (!current() || signal.aborted) return
      state = update.next
      publishService(state)
      saved = true
      restart = !!state.orcaRunning
      refresh()
      report(error, warning)
      note.classList.toggle('unavailable', !!update.removed)
      report(note, state.model ? update.notice.replace(/。$/, '') + ' · ' + state.model : update.notice)
    } catch (e) {
      if (!current() || controller.signal.aborted) return
      modelOptions(selector, state)
      note.classList.add('failed')
      report(note, serviceText(e.message, '', '未能更新模型，请重试。') + (catalog ? catalogFailure(state) : ''))
    } finally {
      controller = null
      if (active()) controls('')
    }
  }

  if (selector) {
    fetchButton.onclick = () => configure()
    selector.onchange = () => {
      if (!phase && !selector.disabled) configure(selector.value)
    }
    root.addEventListener('close', function dismissed() {
      if (active()) return
      root.removeEventListener('close', dismissed)
      if (phase === 'fetch') controller?.abort()
    })
  }
  refresh()
  controls('')
  later.onclick = () => {
    if (!active() || root.dataset.locked) return
    if (phase === 'fetch') controller.abort()
    root.close()
  }
  later.focus({preventScroll: true})
  button.onclick = async event => {
    // A double click on “打开” cannot also confirm a newly issued restart.
    if (phase || !current() || event.detail > 1) return
    const request = {installDir}
    if (restart) {
      request.restart = true
      if (windows) request.stopOrcaBackground = true
      message.textContent = waiting
      button.textContent = '正在重启…'
    }
    controls(restart ? 'restart' : 'launch')
    report(error, warning)
    try {
      const response = await api('launch', request)
      if (!current()) return
      if (response.restartRequired) {
        restart = true
        refresh()
      } else if (restart) {
        root.dataset.locked = ''
        root.close()
        opened(state, response.gatewaySync, true)
      } else {
        if (!result) root.close()
        opened(state, response.gatewaySync, false, result)
        state = app.detectedState
      }
    } catch (e) {
      if (!current()) return
      refresh()
      report(error, [warning, e.message].filter(Boolean).join('\n'))
    } finally {
      if (active()) {
        controls('')
        later.focus({preventScroll: true})
      }
    }
  }
}

export async function launch(installDir, current) {
  const previous = app.detectedState?.installDir === installDir ? app.detectedState : null
  const {restartRequired, gatewaySync} = await api('launch', {installDir})
  if (!current() || (previous && previous !== app.detectedState)) return
  if (restartRequired) offerRestart(installDir)
  else opened(previous, gatewaySync, false)
}


// The installer never receives a shell command or an approval
// fingerprint from the page. The host checks the reviewed bytes again.
export function extensionStatus(panel, state, action) {
  const docs = state?.extensions?.filter(isDocument) || []
  const plugins = state?.plugins || []
  const reports = Object.entries(state?.documentSync || {}).filter(([kind]) => Object.hasOwn(documents, kind))
  panel.hidden = docs.length + plugins.length === 0
  if (panel.hidden) {
    panel.replaceChildren()
    return
  }
  const usage = e => {
    if (e.kind === 'rule') return '通用规则'
    if (e.kind === 'command') return '/' + e.alias
    const names = state.documentSync?.[e.kind]?.skillNames
    const skill = names && Object.hasOwn(names, e.alias) && names[e.alias]
    return '智能体 · ' + e.alias + (skill ? '（技能 ' + skill + '）' : '')
  }
  const labels = {installed: '已安装', approval: '待确认', failed: '待检查', kept: '保留原设置'}
  panel.innerHTML = html`
    ${docs.length ? html`<details class="document-list">
      <summary>已部署 ${docs.length} 项扩展 · 查看用法</summary>
      ${reports.map(([kind, r]) => html`<p class="document-sync">${kinds[kind]}已同步到 ${r.files} 个文件${r.fallbacks ? '，其中 ' + r.fallbacks + ' 个通过技能提供' : ''}${r.backups ? '，已备份 ' + r.backups + ' 个原文件' : ''}。${r.failed ? '另有 ' + r.failed + ' 个文件未同步，请查看安装提示。' : ''}</p>`)}
      ${docs.map(e => html`<div class="line">
        <b>${e.name}</b><span>${usage(e)}</span>
      </div>`)}
      <p>新建对话后使用。若助手没有角色或指令入口，可在技能列表中查找。</p>
    </details>` : ''}
    ${plugins.map((p, i) => html`<div class="plugin-item">
      <div class="line"><b>${p.name} ${p.version}</b>
        <span class="tag ${p.state === 'installed' ? 'ok' : ''}">${labels[p.state]}</span>
      </div>
      ${p.note ? html`<p>${p.note}</p>` : ''}
      ${p.state === 'approval' ? html`<details>
        <summary>查看 Orca 插件权限</summary>
        <p>${p.key} · 本地分发</p>
        <ul>${p.access?.map(line => html`<li>${line}</li>`)}</ul>
        <button type="button" class="small review-plugin" data-plugin="${i}">允许上述权限并安装</button>
      </details>` : p.state === 'failed' ? html`<button type="button" class="small review-plugin" data-plugin="${i}">重新检查插件</button>` : ''}
    </div>`)}
    <p class="plugin-error" role="alert" hidden></p>`
  for (const button of panel.querySelectorAll('[data-plugin]')) {
    const plugin = plugins[Number(button.dataset.plugin)]
    button.onclick = async () => {
      if (state !== app.detectedState) return
      const error = $('.plugin-error', panel)
      const label = button.textContent
      button.disabled = true
      button.textContent = '正在核对…'
      try {
        await action(async () => {
          const result = await api('plugin/review', {
            id: plugin.id, contentHash: plugin.contentHash || '', approve: plugin.state === 'approval'
          })
          if (!result.detectedState || state !== app.detectedState) throw new Error('安装状态已变化，请重新打开安装器。')
          return result.detectedState
        })
      } catch (e) { report(error, e.message) }
      finally {
        button.disabled = false
        button.textContent = label
      }
    }
  }
}
