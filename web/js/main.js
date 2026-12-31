import {startSession} from './api.js'
import {app, observe, online, refresh} from './store.js'
import {$, html} from './ui/html.js'
import {busy, report} from './ui/controls.js'
import {setupGuide} from './ui/guide.js'
import {follow} from './views/progress.js'

const nav = $('nav'), main = $('main')

async function start() {
  await startSession()
  await refresh()
  const title = online() ? '外网打包' : '内网安装'
  document.title = 'OrcaBox · ' + title
  $('.brand').title = 'OrcaBox ' + app.version
  const hasAdmin = app.role === 'admin' && !!app.admin
  main.innerHTML = html`
    <div hidden class="notice warning" role="status"></div>
    <div id="home"></div>
    ${hasAdmin ? html`<div hidden id="admin"></div>` : ''}`
  observe(() => report($('.warning'), app.warning))

  const home = $('#home')
  if (online()) (await import('./views/online.js')).packer(home)
  else (await import('./views/offline.js')).installer(home)
  if (hasAdmin) {
    const admin = $('#admin')
    const flush = (await import('./views/admin.js')).settings(admin)
    nav.innerHTML = html`<div class="seg">
      <button aria-pressed="true">${title}</button>
      <button aria-pressed="false">管理员配置</button>
    </div>`
    const buttons = nav.querySelectorAll('button')
    buttons.forEach((button, i) => {
      button.addEventListener('click', () => {
        if (button.getAttribute('aria-pressed') === 'true') return
        busy(button, async () => {
          if (i === 0) await flush()
          home.hidden = i === 1
          admin.hidden = i === 0
          for (const item of buttons) item.setAttribute('aria-pressed', item === button)
          window.scrollTo(0, 0)
        })
      })
    })
  } else {
    nav.innerHTML = html`<span class="muted">${title}</span>`
  }
  setupGuide()
  if (app.taskId) follow(app.taskId)
}

start().catch(error => {
  main.innerHTML = html`<div class="canvas"><div class="card stack">
    <h1>OrcaBox 启动失败</h1>
    <p class="error" role="alert">${error.message}</p>
    <button class="primary">重新尝试</button>
  </div></div>`
  $('button', main).addEventListener('click', () => location.reload())
})
