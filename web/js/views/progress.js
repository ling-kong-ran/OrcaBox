import {api} from '../api.js'
import {app, online, publish, refresh} from '../store.js'
import {$, html, icon} from '../ui/html.js'
import {busy, openFolder, report} from '../ui/controls.js'
import {show} from '../ui/modal.js'
import {gatewayNotice, launch, offerRestart, restartHint} from '../ui/orca.js'
import {packRequest, pendingInfo, pendingPack, resumeLabel} from '../ui/pending.js'

const running = {pack: '正在生成离线包', install: '正在部署 AI 助手', rollback: '正在回滚'}
const done = {pack: '离线包已生成', install: '安装完成', rollback: '已回滚到上一版本', distribute: '分发版应用已生成'}
const tips = {
  pack: '将此文件带入内网，用 OrcaBox 内网安装端打开。',
  install: restartHint,
  distribute: '将生成的应用发给使用者，当前方案会随应用一起分发。',
  archive: '请分发整个 ZIP。完整解压至独立目录，保持文件名不变。程序与 builtin.orcabox 必须放在同一目录。仅使用可信来源提供的自定义内容。'
}

function progressPanel() {
  return show(html`<div class="result stack">
    <div class="emblem" aria-busy="true">${icon('sync', 26)}</div>
    <h2 id="dialog-title">正在准备</h2>
    <div class="message" role="status"></div>
    <div class="meter">
      <progress aria-label="任务进度" max="100" value="0"></progress>
      <span>总进度 0%</span>
    </div>
    <div class="transfer" hidden>
      <div class="line"><span class="transfer-label">当前文件</span><span class="downloaded"></span></div>
      <progress aria-label="当前文件下载进度"></progress>
    </div>
    <div hidden class="error" role="alert"></div>
    <details hidden>
      <summary>查看技术日志</summary>
      <pre tabindex="0"></pre>
    </details>
    <div class="result-actions stack">
      <p id="wait-note" class="muted" hidden></p>
      <button type="button" class="primary large retry-install" aria-describedby="wait-note" hidden disabled>已退出，继续安装</button>
      <button type="button" class="link cancel-task" disabled>取消任务</button>
      ${online() ? html`<p class="muted">取消后会保留已下载的内容，可稍后继续。</p>` : ''}
    </div>
  </div>`, true)
}

function finish(root, {kind, status, message, outputPath}, warning = '', saved) {
  const ok = status === 'done'
  const cancelled = status === 'cancelled'
  const openApp = kind === 'install' || kind === 'rollback'
  const path = outputPath || (openApp && app.detectedState?.installDir)
  const desktop = openApp && app.detectedState?.installDir === path ? app.detectedState : null
  const hint = kind === 'distribute' && /\.zip$/i.test(outputPath)
    ? tips.archive : gatewayNotice(desktop?.gatewaySync, desktop?.orcaRunning)
  root.dataset.locked = ''
  const emblem = $('.emblem', root)
  emblem.removeAttribute('aria-busy')
  emblem.classList.remove('paused')
  emblem.classList.add(ok ? 'success' : 'stopped')
  emblem.innerHTML = icon(ok ? 'check' : cancelled ? 'close' : 'alert', 29)
  const failed = {pack: '打包失败', install: '安装失败', rollback: '回滚失败'}
  $('#dialog-title', root).textContent = ok ? done[kind] : cancelled ? '任务已取消' : failed[kind] || '未能完成任务'
  $('.meter', root).hidden = true
  $('.transfer', root).hidden = true
  $('.message', root).innerHTML = html`
    <p>${(ok && (hint || tips[kind])) || message}</p>
    ${saved ? pendingInfo(saved) : ''}
    ${ok && outputPath ? html`<p class="output">${kind === 'install' && desktop?.reusedOrcaVersion
      ? '本机 Orca ' + desktop.reusedOrcaVersion + ' · 已配置 ' + (desktop.agents?.length || 0) + ' 个助手'
      : outputPath}</p>` : ''}`
  // Dialog contents are replaced on reuse. A late launcher error belongs
  // to this result, never to the next form shown in the same dialog.
  const error = $('.error', root)
  const showError = msg => report(error, msg)
  showError(warning)
  const actions = $('.result-actions', root)
  const canOpen = ok && path
  actions.innerHTML = html`
    ${canOpen ? html`<button class="primary large">${openApp ? '打开 Orca 工作台' : '打开输出目录'}</button>` : ''}
    ${saved ? html`<button class="primary large resume">${icon('download', 16)}${resumeLabel(saved)}</button>` : ''}
    <button data-close class="${canOpen || saved ? 'link' : 'primary large'}">${ok ? '关闭' : saved ? '稍后继续' : '返回'}</button>`
  if (saved) {
    $('.resume', actions).addEventListener('click', () => startTask('pack', packRequest(saved)))
  }
  if (canOpen) {
    const btn = $('.primary', actions)
    if (desktop?.orcaRunning) {
      offerRestart(path, {result: root})
      return
    }
    btn.onclick = () => busy(btn, () => openApp
      ? launch(path, () => root.open && btn.isConnected, root)
      : openFolder(path), showError)
  }
  const close = $('[data-close]', actions)
  close.onclick = () => root.close()
  close.focus({preventScroll: true})
}

export function distributed(outputPath) {
  finish(progressPanel(), {kind: 'distribute', status: 'done', outputPath})
}

export async function startTask(kind, data) {
  const root = progressPanel()
  try {
    const {taskId} = await api(kind, data)
    follow(taskId, root, kind === 'pack' ? data : undefined)
  } catch (error) {
    const message = data.apiKey && error.message.includes(data.apiKey) ? '安装未能启动，请检查服务配置。' : error.message
    finish(root, {kind, status: 'error', message})
  }
}

export function follow(taskId, root = progressPanel(), submittedPack) {
  const route = 'tasks/' + encodeURIComponent(taskId)
  const stream = new EventSource('/api/' + route + '/events')
  const log = $('pre', root)
  const transfer = $('.transfer', root)
  const fileMeter = $('progress', transfer)
  const logs = $('details', root)
  logs.addEventListener('toggle', () => { log.scrollTop = log.scrollHeight })
  const cancel = $('.cancel-task', root)
  const retry = $('.retry-install', root)
  const note = $('#wait-note', root)
  const emblem = $('.emblem', root)
  const error = $('.error', root)
  let ended = false, cancelling = false, reconnecting = false
  let waiting, issue = '', lastSeq = 0

  function controls() {
    cancel.disabled = ended || cancelling
    cancel.textContent = cancelling ? '正在取消…' : '取消任务'
    retry.hidden = !waiting
    note.hidden = !waiting || waiting.expired
    retry.disabled = ended || cancelling || reconnecting || !waiting?.id || waiting.sent || waiting.expired
    retry.textContent = waiting?.expired ? '等待已结束' : waiting?.sent ? '正在继续…' : '已退出，继续安装'
    report(error, reconnecting ? '连接暂时中断，正在重新连接…' : issue)
  }

  // The server owns both the staged files and the one-use continuation.
  // Never retain or resubmit installation options when resuming a task.
  retry.addEventListener('click', async () => {
    if (retry.disabled || !waiting) return
    const attempt = waiting
    attempt.sent = true
    issue = ''
    controls()
    try {
      await api(route + '/retry', {retryId: attempt.id})
      // The original event stream reports the next task state.
    } catch (e) {
      if (ended || waiting !== attempt) return
      attempt.sent = false
      attempt.expired = e.status === 409
      issue = attempt.expired ? '此次等待已结束，请刷新查看最新进度。' : '未能确认继续安装，请重试或刷新查看进度。'
      controls()
    }
  })

  controls()
  cancel.addEventListener('click', async () => {
    if (cancel.disabled || ended) return
    cancelling = true
    controls()
    try {
      await api(route + '/cancel', {})
    } catch {
      if (ended) return
      cancelling = false
      issue = '未能确认取消，请重试或刷新查看进度。'
      controls()
    }
  })

  stream.onopen = () => {
    if (ended) return
    reconnecting = false
    controls()
  }
  stream.onerror = () => {
    if (ended) return
    if (stream.readyState === EventSource.CLOSED) {
      ended = true
      finish(root, {status: 'error', message: '无法读取任务状态，请刷新窗口查看结果。'})
    } else {
      reconnecting = true
      controls()
    }
  }

  stream.onmessage = async event => {
    if (ended) return
    // A reconnect can replay data from before a click. Ignore old task
    // sequence numbers without truncating the log or rearming a used button.
    const seq = Number(event.lastEventId)
    if (seq > 0 && seq <= lastSeq) return
    if (seq > 0) lastSeq = seq
    const data = JSON.parse(event.data)
    const percent = Math.min(100, Math.max(0, Math.round(data.percent || 0)))
    const paused = data.status === 'waiting' && data.kind === 'install'
    if (paused || waiting) {
      if (paused && waiting && waiting.id === data.retryId) return
      waiting = paused ? {id: typeof data.retryId === 'string' ? data.retryId : '', sent: false, expired: false} : null
      issue = paused && !waiting.id ? '暂时无法继续，请刷新查看最新进度。' : ''
      if (paused) {
        emblem.removeAttribute('aria-busy')
        note.textContent = (percent >= 55 ? '已完成解压和校验，可从当前步骤继续。' : '离线包尚未解压。') + '本次最多等待 30 分钟。'
      } else emblem.setAttribute('aria-busy', 'true')
      emblem.classList.toggle('paused', paused)
      emblem.innerHTML = icon(paused ? 'alert' : 'sync', 26)
      controls()
    }
    $('#dialog-title', root).textContent = paused ? '安装已暂停' : running[data.kind] || '正在处理'
    $('.message', root).textContent = data.message || ''
    $('.meter progress', root).value = percent
    $('.meter span', root).textContent = '总进度 ' + percent + '%'
    // Only parse the status suffix. Package names can be scoped or contain hyphens.
    const file = data.logLine?.match(/ · (已下载 (\d+(?:\.\d+)?) MB(?: \/ (\d+(?:\.\d+)?) MB)?)$/)
    const deps = data.logLine?.match(/ · (已就绪 (\d+) \/ (\d+) 个依赖(?:，已校验并复用 \d+ 个)?|已校验并复用 \d+ 个|已(?:处理 \d+ 次查询，)?用时 [\dhms]+)$/)
    transfer.hidden = !file && !deps
    if (file || deps) {
      const [, summary, received, total] = file || deps
      $('.transfer-label', transfer).textContent = deps ? '离线依赖' : '当前文件'
      fileMeter.setAttribute('aria-label', deps ? '离线依赖准备进度' : '当前文件下载进度')
      $('.downloaded', transfer).textContent = summary.replace(' 个依赖', '')
      fileMeter.hidden = !(Number(total) > 0)
      if (!fileMeter.hidden) {
        fileMeter.max = Number(total)
        fileMeter.value = Number(received)
      }
    }
    if (data.logLine) {
      logs.hidden = false
      const followEnd = log.scrollTop + log.clientHeight + 24 >= log.scrollHeight
      log.append(document.createTextNode(data.logLine + '\n'))
      if (log.childNodes.length > 500) log.firstChild.remove()
      if (followEnd) log.scrollTop = log.scrollHeight
    }
    if (data.status === 'running' || paused) return

    ended = true
    stream.close()
    controls()
    let warning = '', saved
    try {
      await refresh()
      if (data.kind === 'pack' && (data.status === 'error' || data.status === 'cancelled')) {
        saved = pendingPack(submittedPack)
      }
      if (data.kind !== 'pack' && data.status === 'done') {
        warning = app.detectedState?.warnings?.join('\n')
      }
    } catch (error) {
      warning = error.message
      // The previous sync result cannot describe a new deployment.
      const previous = app.detectedState
      if (data.status === 'done' && data.kind !== 'pack' && previous?.gatewaySync && previous.installDir === data.outputPath) {
        publish({...app, detectedState: {...previous, gatewaySync: undefined}})
      }
    }
    finish(root, data, warning, saved)
  }
}
