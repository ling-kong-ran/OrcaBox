import {api} from '../api.js'
import {app, online} from '../store.js'
import {$, html, icon} from './html.js'
import {spotlight, spotlightArea} from './spotlight.js'
import {toast} from './controls.js'

const zipPicker = '[data-pick="zip"]'

// The guide only describes existing controls. It never reads credentials,
// clicks controls, submits forms, or changes the user's selection.
function steps(root) {
  if (root.id === 'admin') return [
    ['.presets', '选择团队方案', '可先点「存为新方案」复制当前设置，给不同团队分别配置。'],
    ['.choose-agents', '设置默认勾选的助手', '点「选择助手」，勾选团队常用的助手后点「保存选择」。使用者在打包前仍可调整。'],
    ['.head .add', '添加团队扩展', '选一个分类，添加技能、MCP、团队规则、Orca 插件、自定义智能体或快捷指令。打开开关后随方案分发。'],
    ['#default-service', '预填模型服务地址', '填团队提供的地址即可。每位使用者在自己的电脑上填写 API 密钥。'],
    ['.dock .primary', '生成分发版应用', '选择输出目录，将生成的应用交给使用者。内网安装还需要外网打包生成的 ZIP。']
  ]
  if (online()) return [
    ['.selector:not([hidden]) .grid', '选择要带入内网的助手', '点击卡片勾选或取消。向下滚动，点「查看全部」可搜索更多助手。'],
    ['.extras:not([hidden])', '按需添加扩展', '需要一起带入的个人扩展可以在这里添加。没有扩展就继续下一步。'],
    ['.dock .small', '检查打包选项', '请选择内网电脑使用的系统。首次安装选「完整离线安装包」，再确认文件保存位置。'],
    ['.dock .primary', '生成离线包', '点下方的生成按钮。完成后将 ZIP 和内网安装器一起带到目标电脑，ZIP 无需解压。']
  ]
  const installed = app.detectedState?.installDir === $('#installDir', root).value.trim() && !$('.installed', root).hidden
  const zip = $('#zipPath', root).value.trim()
  const serviceOnly = installed && !zip
  const saved = (installed && app.detectedState.hasApiKey) || app.hasPendingService
  const service = [
    ['#gateway', '确认模型服务地址', serviceOnly
      ? '只改服务配置无需选择离线包。沿用已有地址，或填写管理员提供的新地址。'
      : '填写管理员提供的服务地址。已有地址可以沿用，暂时没有也可以先安装。'],
    ['#apiKey', '输入 API 密钥', saved
      ? '已保存密钥。沿用原地址时可留空，换地址或账号时再填新密钥。'
      : '粘贴管理员提供的 API 密钥，填好后会自动保存。请勿把密钥发给他人。'],
    ['.test-gateway', '点击「获取模型」', '点击高亮按钮查询可用模型，不会发送聊天消息。已获取过可直接下一步。'],
    ['#model', '选择默认模型', '展开列表，选择常用模型后会自动保存。如果没有可选模型，请返回上一步获取。']
  ]
  // An existing installation can still receive a new bundle. Offer the
  // picker before deciding whether to end at Install or Launch.
  const result = [[zipPicker, zip ? '确认离线 ZIP 包' : '选择离线 ZIP 包', zip
    ? '请核对文件名。要换一个离线包，点「浏览」重新选择，无需解压。'
    : installed
      ? '更新助手或团队扩展，请点「浏览」选择离线 ZIP 包。只改服务配置可直接点「下一步」。'
      : '点「浏览」选择外网打包器生成的完整离线 ZIP 包，无需解压。选好后点「下一步」。']]
  if (zip && $('.inspection:not([hidden])', root)) {
    result.push(['.inspection', '查看离线包内容', '点开清单可查看包内助手、版本和扩展。确认后继续。'])
  }
  result.push(...service)
  if ($('.desktop-issue:not([hidden])', root)) {
    result.push(['.recheck-desktop', '重新检查 Orca', '请按页面提示处理核验问题，再点「重新检查 Orca」。如果仍未通过，请把文件名和错误码交给管理员。'])
  } else if (serviceOnly) {
    result.push(['.launch', '使用新设置', '确认配置已保存，再从这里打开 Orca。如果提示重启，请先保存工作。进入 Orca 后新建聊天或终端。'])
  } else {
    result.push(['.window > .primary', '开始安装或更新', zip
      ? '确认离线包和助手后，点高亮按钮开始安装。如果提示退出 Orca，请先保存工作。'
      : '首次安装需要离线 ZIP 包。完成引导后，点「离线包」旁的「浏览」选择文件，再点此处开始安装。'])
  }
  return result
}

export function setupGuide() {
  const home = $('#home'), open = $('.guide-open')
  const guide = document.createElement('aside')
  guide.className = 'guide'
  guide.setAttribute('aria-label', '新手引导')
  guide.innerHTML = html`
    <div class="guide-mask" aria-hidden="true"></div>
    <div class="guide-spot" aria-hidden="true"></div>
    <div class="guide-card" aria-live="polite"></div>`
  const card = $('.guide-card', guide)
  let target, page, release, last, dismissed = app.guideDismissed
  open.hidden = false

  function unmark() {
    if (!target) return
    release()
    target.classList.remove('guide-target')
    const ids = (target.getAttribute('aria-describedby') || '').split(' ').filter(id => id && id !== 'guide-help')
    if (ids.length) target.setAttribute('aria-describedby', ids.join(' '))
    else target.removeAttribute('aria-describedby')
    target = null
  }

  function close() {
    if (!guide.isConnected) return
    unmark()
    const focused = guide.contains(document.activeElement)
    guide.remove()
    if (focused) open.focus({preventScroll: true})
    if (dismissed) return
    dismissed = true
    api('guide/dismiss', {}).catch(() => {
      dismissed = false
      toast('已关闭引导，暂时无法记住这次选择。')
    })
  }

  function showStep(previous, direction = 0, keepFocus = false) {
    unmark()
    const list = steps(page).filter(([selector]) => $(selector, page))
    // A ZIP can finish loading between steps. Follow the control rather
    // than a stale step number when the assistant list appears or goes away.
    const from = list.findIndex(([selector]) => selector === previous)
    const index = Math.max(0, Math.min(from + direction, list.length - 1))
    const [selector, title, text] = list[index]
    last = index === list.length - 1
    target = $(selector, page)
    const details = target.closest('details')
    if (details) details.open = true
    target.classList.add('guide-target')
    target.setAttribute('aria-describedby', [target.getAttribute('aria-describedby'), 'guide-help'].filter(Boolean).join(' '))
    card.innerHTML = html`
      <div class="guide-top">
        <span class="guide-counter">新手引导 <b>${index + 1} / ${list.length}</b></span>
        <button type="button" class="link guide-skip" title="跳过引导 (Esc)">跳过引导 ${icon('close', 14)}</button>
      </div>
      <h2 class="guide-title">${title}</h2>
      <p id="guide-help">${text}</p>
      <div class="guide-actions">
        <span class="guide-dots" aria-hidden="true">${list.map((_, i) => html`<i class="${i === index ? 'current' : i < index ? 'done' : ''}"></i>`)}</span>
        <button type="button" class="link guide-prev" ${index === 0 ? 'hidden' : ''}>上一步</button>
        <button type="button" class="guide-next">${last ? '完成引导' : '下一步'}</button>
      </div>`
    $('.guide-skip', guide).onclick = close
    $('.guide-prev', guide).onclick = () => showStep(selector, -1)
    $('.guide-next', guide).onclick = () => last ? close() : showStep(selector, 1)
    if (!guide.isConnected) document.body.append(guide)
    release = spotlight(guide, card, target, page)
    if (!keepFocus) $('.guide-next', guide).focus({preventScroll: true})
  }

  function start() {
    page = home.hidden ? $('#admin') : home
    showStep()
  }
  open.onclick = start
  $('.guide-mask', guide).onclick = close
  // This is emitted only by a real click on the model query button. No
  // request is made by viewing the step, and a late reply can't reopen it.
  $('.test-gateway', home)?.addEventListener('models-checked', event => {
    if (target !== event.currentTarget) return
    if (event.detail === 'ready') return showStep('#model')
    $('#guide-help', guide).textContent = event.detail === 'empty'
      ? '当前账号没有可用模型，请让管理员检查模型权限。也可以先跳过引导。'
      : '未能获取模型。请返回上一步核对密钥和服务地址，或退出引导查看详细提示。'
  })
  const inspection = $('.inspection', home)
  if (inspection) new MutationObserver(() => {
    if (target !== inspection && !target?.matches(zipPicker)) return
    if (steps(home).length !== $('.guide-dots', guide).childElementCount || target === inspection) {
      showStep(target === inspection ? '.inspection' : zipPicker, 0, !guide.contains(document.activeElement))
    }
  }).observe(inspection, {childList: true})
  new MutationObserver(close).observe(home, {attributes: true, attributeFilter: ['hidden']})
  window.addEventListener('pagehide', close)
  // Only the user can start a real task. Take the tour down when they
  // choose the last action, before a confirmation or progress dialog opens.
  document.addEventListener('click', event => {
    if (target && last && target.contains(event.target)) close()
  }, true)
  document.addEventListener('focusin', event => {
    // "Get models" can send focus back to an invalid address or empty key.
    if (target?.matches('.test-gateway') && event.target.matches('#gateway, #apiKey')) {
      showStep('#' + event.target.id, 0, true)
    }
  })
  document.addEventListener('keydown', event => {
    if (!target || $('dialog[open]') || event.defaultPrevented || event.isComposing) return
    if (event.key === 'Escape') {
      event.preventDefault()
      close()
    } else if (event.key === 'Tab') {
      const focusable = 'button, input, select, summary, textarea'
      const controls = spotlightArea(target).flatMap(area => [area, ...area.querySelectorAll(focusable)])
      const fields = [...controls, ...card.querySelectorAll('button')]
        .filter(el => el && el.matches(focusable) && !el.disabled && el.getClientRects().length)
      const current = fields.indexOf(document.activeElement)
      event.preventDefault()
      fields[(current + (event.shiftKey ? -1 : 1) + fields.length) % fields.length].focus()
    }
  })
  if (!dismissed && !app.taskId && !app.pendingPack) start()
}
