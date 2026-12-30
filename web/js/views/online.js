import {api} from '../api.js'
import {app, current, observe, packTypes, platform, publish, systems} from '../store.js'
import {$, html, icon, options} from '../ui/html.js'
import {busy, pathField, report, toast} from '../ui/controls.js'
import {modal} from '../ui/modal.js'
import {cacheSize, packRequest, pendingInfo, pendingPack, resumeLabel} from '../ui/pending.js'
import {personalExtras} from './extensions.js'
import {startTask} from './progress.js'

// Only the presentation of the featured cards is local. Availability and
// download rules always come from the application's current catalog.
const marks = new Map([
  ['claude-code', ['CL', 'amber', '分析长文档、梳理代码，分步完成复杂任务']],
  ['codex', ['CX', 'slate', 'OpenAI 编程助手，编写代码、审查改动并修复问题']],
  ['pi', ['PI', 'purple', '轻量开源助手，可按工作习惯自由组合工具与技能']],
  ['opencode', ['OC', 'mint', '支持多种模型，适合接入团队自建的模型服务']],
  ['antigravity', ['AG', 'blue', 'Google 编程助手，协助规划、编写与检查代码']],
  ['deepseek-harness', ['DS', 'sky', 'DeepSeek 官方助手，用自然语言处理开发任务']]
])

export function packer(root) {
  let target = Object.hasOwn(systems, platform(app)) ? platform(app) : 'windows/amd64'
  let packType = 'full', outputDir = app.defaultOutputDir
  let catalog, request = 0, expanded = false, chatOnly = false
  const selected = new Set(['claude-code', 'pi'])
  const supported = a => !a.platforms?.length || a.platforms.includes(target.split('/')[0])
  const available = a => a.available && supported(a)

  root.className = 'canvas'
  root.innerHTML = html`
    <div class="hero"><h1></h1><p></p></div>
    <section class="pending" aria-label="上次未完成的打包" hidden></section>
    <section class="card">
      <div class="selector">
        <div class="line head">
          <div><h2>选择 AI 助手</h2><p class="muted">可选择多个助手，默认包含 Orca 图形工作台</p></div>
          <button class="sync small">${icon('sync', 14)}<span>同步 Orca 官网</span></button>
        </div>
        <div hidden class="toolbar">
          <div class="search">
            ${icon('search', 15)}
            <input type="search" aria-label="搜索助手" placeholder="搜索助手名称" autocomplete="off">
          </div>
          <div class="seg">
            <button aria-pressed="true">全部</button>
            <button aria-pressed="false">图形对话</button>
          </div>
          <button class="link collapse" aria-label="收起助手列表">收起${icon('up', 13)}</button>
        </div>
        <div class="grid"><p class="empty">正在读取助手列表…</p></div>
        <div class="line catalog-info">
          <span class="muted"></span>
          <p hidden class="notice" role="status"></p>
          <button class="link" aria-expanded="false">查看全部助手${icon('down', 13)}</button>
        </div>
        <div class="orca">
          <span class="app-icon">${icon('app', 16)}</span>
          <span>内置 <strong>Orca 图形工作台</strong>，可直接打开所选助手</span>
          <span class="tag gui">默认包含</span>
        </div>
      </div>
      <div class="ext-only" hidden><h2>选择扩展</h2><p class="muted"></p></div>
      <div class="extras"></div>
    </section>
    <div class="dock">
      <div class="summary" aria-live="polite"><strong></strong><p class="muted"></p></div>
      <div class="actions">
        <button class="small">打包选项</button>
        <button class="primary">${icon('download', 16)}<span>生成离线安装包</span></button>
      </div>
    </div>`
  const find = selector => $(selector, root)
  const grid = find('.grid'), search = find('.search input'), toggle = find('.catalog-info button')
  const pack = find('.dock .primary'), sync = find('.sync')

  function renderPending() {
    const panel = find('.pending')
    const saved = pendingPack()
    panel.hidden = !saved
    if (!saved) return panel.replaceChildren()
    panel.innerHTML = html`
      ${pendingInfo(saved)}
      <div class="actions">
        <button class="small resume">${icon('download')}${resumeLabel(saved)}</button>
        <button class="link forget">放弃记录</button>
      </div>`
    $('.resume', panel).addEventListener('click', () => startTask('pack', packRequest(saved)))
    $('.forget', panel).addEventListener('click', () => modal('放弃上次打包记录？', html`
      <p>首页将移除这条记录。已下载的内容仍会保存在缓存中。</p>`,
      '放弃记录', async () => {
        await api('pack/pending', undefined, 'DELETE')
        publish({...app, pendingPack: null})
        toast('已放弃记录，下载缓存已保留')
      }, true))
  }

  function renderSummary() {
    const extOnly = packType === 'update-ext'
    const agentsOnly = packType === 'update-agents'
    const extras = app.extras?.length || 0
    const names = (catalog?.agents || []).filter(a => selected.has(a.id)).map(a => a.name)
    const count = app.admin ? current().extraIds?.length || 0 : 0
    const empty = !!app.admin && !count && !extras
    const text = names.length > 2 ? names.slice(0, 2).join('、') + ` 等 ${names.length} 个助手` : names.join('、')
    const summary = find('.summary strong')

    find('h1').textContent = extOnly ? '生成扩展更新包' : '选择 AI 助手并下载离线包'
    find('.hero p').textContent = extOnly ? '仅更新技能与 MCP，保留已安装的 Orca 和 AI 助手。'
      : agentsOnly ? '仅更新 Orca 和 AI 助手，保留已有的技能和 MCP。'
      : '选择需要的助手，生成离线安装包或更新包，带入内网即可安装。'
    find('.selector').hidden = extOnly
    find('.ext-only').hidden = !extOnly
    find('.ext-only p').textContent = app.admin ? `当前方案已启用 ${count} 项内置扩展，也可以添加个人扩展。` : '可在此添加个人技能或 MCP。'
    find('.extras').hidden = agentsOnly
    if (extOnly) summary.textContent = empty ? '请先添加技能或 MCP' : `技能与 MCP · ${extras} 项个人扩展`
    else summary.textContent = (text ? `已选 ${text}` : '请至少选择一个助手') + (extras && !agentsOnly ? ` · ${extras} 项个人扩展` : '')
    summary.title = extOnly ? '' : names.join('、')
    find('.summary p').textContent = systems[target] + ' · ' + packTypes[packType]
    $('span', pack).textContent = packType === 'full' ? '生成离线安装包' : '生成更新包'
    pack.disabled = extOnly ? empty : !names.length
  }

  function card(a) {
    const active = selected.has(a.id)
    const ready = available(a)
    const edit = !a.available && app.admin && !a.carrier
    const [code, tone, desc] = marks.get(a.id) || [
      a.name.replace(/[^a-z0-9]/ig, '').slice(0, 2).toUpperCase() || 'AI', 'slate',
      a.chat ? '可在 Orca 中直接进行图形对话' : '可从 Orca 打开终端使用'
    ]
    const unavailable = a.reason === '暂缺离线配方' ? '暂不支持离线打包' : a.reason
    const reason = !supported(a) ? '暂不支持所选电脑系统' : unavailable || '暂不支持离线打包'
    return html`<button class="agent" data-id="${a.id}" aria-pressed="${active}"
        ${ready || edit ? '' : 'disabled'}>
      <span class="mark ${tone}">${code}</span>
      <span class="agent-info">
        <span class="agent-name">${a.name}
          <span class="tag ${a.chat && ready ? 'gui' : ''}">${ready ? a.chat ? '图形对话' : '终端适配' : edit ? '补充包名' : '待适配'}</span>
        </span>
        <span class="agent-desc">${ready ? desc : reason}</span>
      </span>
      ${ready ? html`<span class="round">${icon('check', 14)}</span>` : edit ? icon('plus') : ''}
    </button>`
  }

  function renderGrid() {
    if (!catalog) return
    const query = search.value.trim().toLowerCase()
    const list = catalog.agents.filter(a => expanded
      ? (!chatOnly || a.chat) && (a.name + ' ' + a.id).toLowerCase().includes(query)
      : a.featured || selected.has(a.id))
    grid.innerHTML = list.length ? list.map(card).join('') : html`<p class="empty">没有匹配的助手，请更换名称或筛选条件。</p>`
    find('.toolbar').hidden = !expanded
    toggle.setAttribute('aria-expanded', expanded)
    toggle.innerHTML = expanded ? html`收起，仅看热门${icon('up', 13)}` : html`查看全部 ${catalog.agents.length} 个助手${icon('down', 13)}`
    const time = new Date(catalog.syncedAt)
    const source = time.getFullYear() > 2000 ? `上次同步 ${time.toLocaleString('zh-CN', {month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit'})}` : '内置目录'
    find('.catalog-info span').textContent = expanded ? `共 ${list.length} 个匹配结果`
      : `${source} · ${catalog.agents.filter(available).length} 个可打包`
    report(find('.notice'), catalog.warning)
  }

  function reconcile() {
    if (!catalog) return renderSummary()
    const valid = new Set(catalog.agents.filter(available).map(a => a.id))
    for (const id of selected) if (!valid.has(id)) selected.delete(id)
    renderGrid()
    renderSummary()
  }

  async function load(manual = false, attempt = 0) {
    const id = ++request
    const data = await api(manual ? 'catalog/sync' : 'catalog', manual ? {} : undefined)
    if (id !== request) return
    if (!catalog || manual || data.syncedAt !== catalog.syncedAt || data.warning !== catalog.warning) {
      catalog = data
      reconcile()
    }
    if (manual) {
      toast(data.warning || `已同步 ${data.agents.length} 个助手`)
      return
    }
    // A cached snapshot can arrive before the server's background sync ends.
    // Re-read locally until it finishes, including the network timeout case.
    const retry = [2000, 5000, 13000][attempt]
    if (retry && !data.warning && (!data.syncedAt || Date.now() - Date.parse(data.syncedAt) > 86400000)) {
      setTimeout(() => {
        if (request === id) load(false, attempt + 1).catch(error => report(find('.notice'), error.message))
      }, retry)
    }
  }

  function editRecipe(agent) {
    modal('为 ' + agent.name + ' 补充打包信息', html`
      <p class="muted">请从助手官方文档确认包名和启动命令。该配置保存在本机。</p>
      <label class="field">npm 包名<input name="package" required placeholder="@scope/tool" spellcheck="false"></label>
      <label class="field">启动命令<input name="command" required value="${agent.command || ''}" placeholder="tool" spellcheck="false"></label>`,
      '保存', async data => {
        catalog = await api('catalog/recipe', {id: agent.id, package: data.package.trim(), command: data.command.trim()})
        ++request
        reconcile()
        toast('已保存打包信息')
      })
  }

  function packOptions() {
    const form = modal('打包选项', html`
      <label class="field">打包类型
        <select name="packType">${options({
          full: '完整离线安装包（首次部署或整体更新）',
          'update-agents': '助手更新包（仅 Orca 与 AI 助手）',
          'update-ext': '扩展更新包（仅技能与 MCP）'
        }, packType)}</select>
      </label>
      <label class="field">目标电脑系统
        <select name="system">${options(systems, target)}</select>
      </label>
      ${pathField('outputDir', '输出目录', outputDir)}
      <div class="line muted">
        <span>下载缓存 · ${cacheSize(app.cacheBytes || 0)}</span>
        <button type="button" class="link" ${app.cacheBytes || app.pendingPack ? '' : 'disabled'}>清理缓存</button>
      </div>`, '完成', async data => {
        if (!data.outputDir.trim()) throw new Error('请选择输出目录。')
        packType = data.packType
        target = data.system
        outputDir = data.outputDir.trim()
        const before = selected.size
        reconcile()
        if (before > selected.size) toast('已取消选择不支持此系统的助手')
      })
    const clear = $('.link', form)
    clear.addEventListener('click', () => {
      if (!clear.dataset.confirm) {
        clear.dataset.confirm = 'yes'
        clear.textContent = '确认清理'
        clear.previousElementSibling.textContent = app.pendingPack
          ? '将同时删除未完成的打包记录和已下载的内容，下次需重新下载。'
          : '清理后，下次打包时需重新下载。'
        return
      }
      busy(clear, async () => {
        const data = await api('cache', {}, 'DELETE')
        publish({...app, cacheBytes: data.cacheBytes, pendingPack: null})
        clear.previousElementSibling.textContent = '下载缓存 · ' + cacheSize(app.cacheBytes)
        clear.textContent = '已清理'
        clear.hidden = true
      }, error => report($('.error', form), error))
    })
  }

  function expand() {
    expanded = !expanded
    search.value = ''
    renderGrid()
    if (expanded) search.focus()
    else {
      find('.head').scrollIntoView({block: 'nearest'})
      toggle.focus({preventScroll: true})
    }
  }
  toggle.addEventListener('click', expand)
  find('.collapse').addEventListener('click', expand)
  search.addEventListener('input', renderGrid)
  const filters = root.querySelectorAll('.toolbar .seg button')
  filters.forEach((button, index) => button.addEventListener('click', () => {
    chatOnly = index === 1
    for (const filter of filters) filter.setAttribute('aria-pressed', button === filter)
    renderGrid()
  }))
  grid.addEventListener('click', event => {
    const button = event.target.closest('button')
    if (!button) return
    const agent = catalog.agents.find(a => a.id === button.dataset.id)
    if (!available(agent)) return editRecipe(agent)
    if (selected.has(agent.id)) selected.delete(agent.id)
    else selected.add(agent.id)
    button.setAttribute('aria-pressed', selected.has(agent.id))
    if (!expanded && !agent.featured && !selected.has(agent.id)) {
      renderGrid()
      toggle.focus({preventScroll: true})
    }
    renderSummary()
  })

  sync.addEventListener('click', () => busy(sync, async () => {
    sync.setAttribute('aria-busy', 'true')
    $('span', sync).textContent = '同步中…'
    try { await load(true) }
    finally {
      sync.removeAttribute('aria-busy')
      $('span', sync).textContent = '同步 Orca 官网'
    }
  }))
  find('.dock .small').addEventListener('click', packOptions)
  pack.addEventListener('click', () => {
    if (!outputDir) return packOptions()
    const [targetOS, targetArch] = target.split('/')
    startTask('pack', {packType, targetOS, targetArch, outputDir, agentIds: packType === 'update-ext' ? [] : [...selected]})
  })

  personalExtras(find('.extras'))
  observe(renderPending)
  observe(renderSummary)
  load().catch(error => {
    grid.innerHTML = html`<p class="empty">${error.message}</p>`
  })
}
