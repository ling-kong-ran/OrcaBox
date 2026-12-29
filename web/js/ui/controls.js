import {api, requestID} from '../api.js'
import {$, html, icon} from './html.js'

let timer
export function toast(message) {
  const el = $('.toast')
  el.textContent = message
  el.classList.add('show')
  clearTimeout(timer)
  timer = setTimeout(() => el.classList.remove('show'), 3800)
}

export function report(node, text) {
  node.hidden = !text
  node.textContent = text || ''
}

export async function busy(button, run, onError = toast) {
  if (button.disabled) return
  button.disabled = true
  try { await run() }
  catch (error) { onError(error.message) }
  finally { button.disabled = false }
}

export function pathField(name, title, value = '', placeholder = '选择文件夹，或输入完整路径', type = 'folder') {
  return html`<div class="field">
    <label for="${name}">${title}</label>
    <div class="path">
      <input id="${name}" name="${name}" value="${value}" placeholder="${placeholder}"
        autocomplete="off" spellcheck="false" required>
      <button type="button" class="small" data-pick="${type}">${icon('folder')}浏览</button>
    </div>
    <small class="picker-status" role="status" hidden></small>
  </div>`
}

let activePicker

export function wirePickers(root) {
  for (const button of root.querySelectorAll('[data-pick]')) {
    const input = button.previousElementSibling
    const status = button.parentElement.nextElementSibling
    const kind = button.dataset.pick
    const label = kind === 'zip' ? '离线包' : '文件夹'
    let request
    const stop = () => request?.abort()
    input.addEventListener('input', () => {
      stop()
      status.hidden = true
      // Windows Explorer's "Copy as path" includes a pair of quotes.
      const quoted = input.value.trim().match(/^"(.+)"$/)
      if (!button.hidden && quoted) input.value = quoted[1]
    })
    button.addEventListener('click', async () => {
      if (request) return stop()
      activePicker?.abort()
      const current = new AbortController()
      activePicker = request = current
      const dialog = button.closest('dialog')
      const {signal} = current
      const requestId = requestID()
      let settled = false
      signal.addEventListener('abort', () => {
        if (!settled) api('system/cancel-pick', {requestId}).catch(() => {})
      }, {once: true})
      dialog?.addEventListener('close', stop, {once: true, signal})
      window.addEventListener('pagehide', stop, {once: true, signal})
      button.innerHTML = html`${icon('close')}取消`
      button.setAttribute('aria-label', '取消选择' + label)
      status.classList.remove('failed')
      report(status, '请在系统窗口中选择' + label + '。')
      const hint = setTimeout(() => {
        report(status, '未看到选择窗口？可点“取消”，再粘贴' + label + '的完整路径。')
      }, 3000)
      let error = ''
      try {
        const {path} = await api('system/pick-' + kind, {requestId}, 'POST', signal)
        settled = true
        if (!path || signal.aborted || !button.isConnected || button.hidden) return
        input.value = path
        input.dispatchEvent(new Event('input', {bubbles: true}))
        input.dispatchEvent(new Event('change', {bubbles: true}))
      } catch (e) {
        if (!signal.aborted) error = e.message
      } finally {
        clearTimeout(hint)
        current.abort()
        if (activePicker === current) activePicker = undefined
        request = undefined
        button.innerHTML = html`${icon('folder')}浏览`
        button.removeAttribute('aria-label')
        status.classList.toggle('failed', !!error)
        report(status, error)
      }
    })
  }
}

export function openFolder(path) {
  return api('system/open-folder', {path})
}
