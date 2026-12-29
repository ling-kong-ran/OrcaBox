import {api} from '../api.js'
import {app, publish} from '../store.js'
import {$, html} from './html.js'
import {report, toast} from './controls.js'
import {show} from './modal.js'

export const restartHint = '请从这里打开 Orca，再新建聊天或终端。'
const explanation = 'Orca 正在运行。如需刷新工作台环境，请先保存工作。确认后将关闭 Orca 窗口，等工作台完全退出再重新打开。'
const waiting = '正在等待 Orca 退出。请处理保存提示。如果 Orca 仍在系统托盘中，请从菜单退出。'

export function gatewayNotice(sync, running = false) {
  if (sync === 'synced') return '服务配置已同步到 Orca。请新建聊天或终端。'
  if (sync === 'failed') return '服务配置已保存到 OrcaBox，未完全写入 Orca。请重启 Orca 重试。'
  if (sync === 'pending') return '服务配置已保存到 OrcaBox。' +
    (running ? '请重启 Orca 完成同步。' : '请从这里打开 Orca 完成同步。')
  return ''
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
  const message = hint || (retry ? '已打开 Orca，尚未确认服务配置是否同步。'
    : restarted ? '已重新打开 Orca，请新建聊天或终端。' : '已打开 Orca。')
  if (result) {
    $('.message p', result).textContent = message
    $('.primary', result).textContent = retry ? '重试同步' : '打开 Orca 工作台'
  } else toast(message)
}

// Reuse the installation result when available, keeping its warnings and log
// visible. A normal launch request never implicitly approves a restart.
export function offerRestart(installDir, {result, saved} = {}) {
  const previous = app.detectedState?.installDir === installDir ? app.detectedState : null
  const root = result || show(html`<div class="dialog-title">
    <h2 id="dialog-title">重启 Orca？</h2>
  </div>
  <div class="dialog-body stack">
    <p class="restart-message" role="status"></p>
    <div hidden class="error" role="alert"></div>
  </div>
  <div class="dialog-foot">
    <button type="button" data-close>稍后</button>
    <button type="button" class="primary">确认重启</button>
  </div>`)
  const message = $(result ? '.message p' : '.restart-message', root)
  const error = $('.error', root)
  const warning = error.textContent
  const initial = previous?.gatewaySync === 'synced'
    ? '服务配置已同步，新建聊天或终端即可使用。若要一并刷新工作台环境，可选择重启。请先保存工作，确认后将关闭 Orca 窗口并重新打开。'
    : (gatewayNotice(previous?.gatewaySync, true) || (saved ? '服务配置已保存。' : '')) + explanation
  const button = $('.primary', root), later = $('[data-close]', root)
  message.textContent = initial
  button.textContent = '确认重启'
  later.textContent = '稍后'
  later.onclick = () => root.close()
  later.focus({preventScroll: true})
  button.onclick = async () => {
    if (root.dataset.locked || !root.open || !button.isConnected) return
    root.dataset.locked = 'yes'
    button.disabled = later.disabled = true
    button.textContent = '正在重启…'
    message.textContent = waiting
    report(error, warning)
    let response
    try {
      response = await api('launch', {installDir, restart: true})
    } catch (e) {
      if (!button.isConnected) return
      root.dataset.locked = ''
      button.disabled = later.disabled = false
      button.textContent = '确认重启'
      message.textContent = initial
      report(error, [warning, e.message].filter(Boolean).join('\n'))
      later.focus({preventScroll: true})
      return
    }
    if (!button.isConnected) return
    root.dataset.locked = ''
    root.close()
    opened(previous, response.gatewaySync, true)
  }
}

export async function launch(installDir, current, result) {
  const previous = app.detectedState?.installDir === installDir ? app.detectedState : null
  const {restartRequired, gatewaySync} = await api('launch', {installDir})
  if (!current() || (previous && previous !== app.detectedState)) return
  if (restartRequired) offerRestart(installDir, {result})
  else opened(previous, gatewaySync, false, result)
}
