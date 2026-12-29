import {api} from '../api.js'
import {app, current, observe, online, publish} from '../store.js'
import {$, html, icon} from '../ui/html.js'
import {busy, pathField, report, toast} from '../ui/controls.js'
import {modal} from '../ui/modal.js'
import {addExtra, kinds, removeExtra, sources} from './extensions.js'
import {distributed} from './progress.js'

function exportPreset() {
  const preset = current()
  const builtins = (app.admin.builtins || []).filter(item => preset.extraIds?.includes(item.id))
  const data = JSON.stringify({preset, builtins}, null, 2)
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob([data], {type: 'application/json'}))
  link.download = 'OrcaBox-' + preset.id + '.json'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 30000)
}

export function settings(root) {
  root.className = 'canvas admin'
  root.innerHTML = html`
    <div class="hero">
      <h1>内置包配置与分发</h1>
      <p>${online() ? '为团队配置技能与 MCP，生成可直接使用的外网打包应用。' : '为团队配置技能、MCP 和默认服务地址，生成可直接使用的内网安装应用。'}</p>
    </div>
    <div class="presets line">
      <div class="actions pills"></div>
      <div class="actions">
        <span class="save-state" role="status"></span>
        <button class="link copy">${icon('plus', 13)}存为新方案</button>
        <button class="link export" title="仅导出方案配置，不含本地扩展文件">导出配置</button>
        <button class="icon danger delete" aria-label="删除当前方案" title="删除当前方案">${icon('trash')}</button>
      </div>
    </div>
    <section class="card">
      <div class="line head">
        <div><h2>内置技能包与 MCP</h2><p class="muted">打开开关即可将扩展加入当前方案</p></div>
        <div class="actions">
          <div class="seg"><button data-kind="skill"></button><button data-kind="mcp"></button></div>
          <button class="small add">${icon('plus', 13)}添加内置</button>
        </div>
      </div>
      <div class="builtins"></div>
    </section>
    ${online() ? html`<p class="notice">团队默认模型服务地址可在内网安装端的「管理员配置」中设置。</p>` : html`<section class="card">
      <div class="head">
        <h2>默认服务配置</h2>
        <p class="muted">该地址会随当前方案分发，请勿填写个人密钥或登录凭据。</p>
      </div>
      <label class="field">默认模型服务地址（选填）
        <input type="url" id="default-service" placeholder="https://ai.example.com/v1" autocomplete="off" spellcheck="false">
      </label>
    </section>`}
    <div hidden class="error" role="alert"></div>
    <div class="dock">
      <div class="summary">
        <strong></strong>
        <p class="muted">分发版隐藏管理入口，使用者仍可添加个人扩展</p>
      </div>
      <div class="actions">
        <button class="link reset">重置方案</button>
        <button class="primary">${icon('download', 16)}生成分发版应用</button>
      </div>
    </div>`
  const find = selector => $(selector, root)
  const gateway = find('#default-service'), pills = find('.pills'), builtins = find('.builtins')
  let tab = 'skill', timer, draft, queue = Promise.resolve()
  let previous = app.admin.builtins || []

  function status(text, saved = false) {
    find('.save-state').textContent = text
    find('.save-state').classList.toggle('saved', saved)
  }

  // Serialize rapid edits. Each write starts from the last server response,
  // so a slow autosave cannot erase a newly selected item or preset.
  function update(change) {
    clearTimeout(timer)
    const write = queue.then(async () => {
      const {activeId, presets} = app.admin
      const next = {activeId, presets: structuredClone(presets)}
      const preset = current(next)
      const value = draft
      if (value !== undefined) preset.gateway = value.trim()
      change?.(next, preset)
      status('正在保存…')
      const admin = await api('presets', next, 'PUT')
      if (draft === value) draft = undefined
      report(find('.error'), '')
      publish({...app, admin, gateway: current(admin).gateway})
    })
    queue = write.catch(error => {
      status('尚未保存')
      report(find('.error'), error.message)
      renderList()
    })
    return write
  }

  async function flush() {
    clearTimeout(timer)
    await queue
    if (draft !== undefined) await update()
  }

  function act(button, action) {
    button.addEventListener('click', () => busy(button, async () => {
      await flush()
      await action()
    }))
  }

  function renderList() {
    const preset = current()
    const items = (app.admin.builtins || []).filter(item => item.kind === tab)
    for (const button of root.querySelectorAll('[data-kind]')) {
      const kind = button.dataset.kind
      button.setAttribute('aria-pressed', kind === tab)
      button.textContent = `内置${kinds[kind]} (${(app.admin.builtins || []).filter(x => x.kind === kind).length})`
    }
    builtins.innerHTML = items.length ? items.map(item => html`
      <div class="builtin">
        <div>
          <strong>${item.name}</strong> <span class="tag">${sources[item.source]}</span>
          <p class="muted">${[item.description, item.source === 'local' ? item.entry : item.target].filter(Boolean).join(' · ')}</p>
        </div>
        <div class="actions">
          <button class="icon danger" aria-label="移除${item.name}" title="从所有方案移除">${icon('trash')}</button>
          <input type="checkbox" role="switch" aria-label="启用${item.name}" ${preset.extraIds?.includes(item.id) ? 'checked' : ''}>
        </div>
      </div>`).join('') : html`<p class="empty">还没有内置${kinds[tab]}，点击「添加内置」开始配置。</p>`
    builtins.querySelectorAll('.builtin').forEach((row, index) => {
      const item = items[index]
      act($('button', row), () => removeExtra(item, true))
      const toggle = $('input', row)
      toggle.addEventListener('change', () => {
        const enabled = toggle.checked
        update((_, p) => {
          const ids = new Set(p.extraIds)
          if (enabled) ids.add(item.id)
          else ids.delete(item.id)
          p.extraIds = [...ids]
        }).catch(error => toast(error.message))
      })
    })
  }

  function copy() {
    modal('存为新方案', html`
      <label class="field">方案名称
        <input name="name" required autofocus maxlength="60" placeholder="例如 研发团队">
      </label>
      <p class="muted">将复制「${current().name}」中已启用的扩展${online() ? '' : '和默认服务地址'}。</p>`, '保存方案', async data => {
        const name = data.name.trim()
        if (!name || app.admin.presets.some(p => p.name === name)) throw new Error('请输入未使用的方案名称。')
        await update((next, preset) => {
          next.activeId = 'p-' + Date.now().toString(36)
          next.presets.push({...preset, name, id: next.activeId})
        })
        toast('已切换到新方案')
      })
  }

  function distribute() {
    modal('生成分发版应用', html`
      <p>将「${current().name}」写入${online() ? '外网打包' : '内网安装'}应用。个人扩展不会随应用分发。</p>
      ${pathField('distPath', '输出目录', app.defaultOutputDir)}`, '生成应用', async data => {
        if (!data.distPath.trim()) throw new Error('请选择输出目录。')
        const {outputPath} = await api('distribute', {outputDir: data.distPath.trim()})
        distributed(outputPath)
      })
  }

  for (const button of root.querySelectorAll('[data-kind]')) {
    button.addEventListener('click', () => { tab = button.dataset.kind; renderList() })
  }
  gateway?.addEventListener('input', () => {
    draft = gateway.value
    status('尚未保存')
    clearTimeout(timer)
    timer = setTimeout(() => flush().catch(() => {}), 650)
  })
  gateway?.addEventListener('keydown', event => {
    if (event.key === 'Enter') flush().catch(() => {})
  })
  act(find('.add'), () => addExtra(true, tab))
  act(find('.copy'), copy)
  act(find('.export'), exportPreset)
  act(find('.delete'), () => modal(`删除「${current().name}」？`,
    html`<p>仅删除当前方案，已添加的扩展与其他方案会保留。</p>`, '删除方案',
    () => update(next => {
      next.presets = next.presets.filter(p => p.id !== next.activeId)
      next.activeId = next.presets[0].id
    }), true))
  find('.reset').addEventListener('click', () => modal(`重置「${current().name}」？`,
    html`<p>将关闭当前方案中的所有扩展开关并清空服务地址。已添加的扩展仍会保留。</p>`,
    '重置方案', () => update((_, preset) => { preset.extraIds = []; preset.gateway = '' }), true))
  act(find('.dock .primary'), distribute)

  observe(() => {
    const preset = current()
    const items = app.admin.builtins || []
    const added = items.find(item => !previous.some(old => old.id === item.id))
    if (added) tab = added.kind
    previous = items
    pills.innerHTML = app.admin.presets.map(p => html`<button aria-pressed="${preset.id === p.id}">${p.name}</button>`).join('')
    pills.querySelectorAll('button').forEach((button, i) => {
      const {id} = app.admin.presets[i]
      act(button, () => update(next => { next.activeId = id }))
    })
    find('.delete').hidden = preset.id === 'default' || app.admin.presets.length < 2
    const count = kind => items.filter(item => item.kind === kind && preset.extraIds?.includes(item.id)).length
    find('.summary strong').textContent = `${preset.name} · ${count('skill')} 项技能 · ${count('mcp')} 项 MCP`
    if (draft === undefined) {
      if (gateway) gateway.value = preset.gateway || ''
      status('已保存', true)
    }
    renderList()
  })
  return flush
}
