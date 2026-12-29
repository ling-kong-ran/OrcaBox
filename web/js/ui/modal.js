import {$, html, icon} from './html.js'
import {report, wirePickers} from './controls.js'

const dialog = $('dialog')
dialog.addEventListener('cancel', event => {
  if (dialog.dataset.locked) event.preventDefault()
})

export function show(content, locked = false) {
  dialog.dataset.locked = locked ? 'yes' : ''
  dialog.innerHTML = content
  if (dialog.open) dialog.close()
  dialog.showModal()
  return dialog
}

export function modal(title, body, action, submit, danger = false) {
  show(html`<form autocomplete="off">
    <div class="dialog-title">
      <h2 id="dialog-title">${title}</h2>
      <button class="icon" type="button" data-close aria-label="关闭">${icon('close', 18)}</button>
    </div>
    <div class="dialog-body stack">
      ${body}
      <div hidden class="error" role="alert"></div>
    </div>
    <div class="dialog-foot">
      <button type="button" data-close>取消</button>
      <button type="submit" class="primary ${danger ? 'danger' : ''}">${action}</button>
    </div>
  </form>`)
  const form = $('form', dialog)
  const error = text => {
    const el = $('.error', form)
    report(el, text)
    el.scrollIntoView({block: 'nearest'})
  }
  for (const button of form.querySelectorAll('[data-close]')) {
    button.addEventListener('click', () => dialog.close())
  }
  wirePickers(form)
  form.addEventListener('submit', async event => {
    event.preventDefault()
    if (dialog.dataset.locked) return
    const data = Object.fromEntries(new FormData(form))
    const button = $('[type=submit]', form)
    dialog.dataset.locked = 'yes'
    form.inert = true
    button.disabled = true
    try {
      await submit(data)
      if (form.isConnected) dialog.close()
    } catch (e) {
      if (form.isConnected) error(e.message)
    } finally {
      if (form.isConnected) {
        dialog.dataset.locked = ''
        form.inert = false
        button.disabled = false
      }
    }
  })
  return form
}
