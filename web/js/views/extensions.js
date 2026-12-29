import {api} from '../api.js'
import {app, observe, online, publish} from '../store.js'
import {$, html, icon, options} from '../ui/html.js'
import {pathField, toast} from '../ui/controls.js'
import {modal} from '../ui/modal.js'

export const kinds = {skill: '技能', mcp: 'MCP'}
export const sources = {local: '本地目录', http: '服务地址', npm: '在线 npm 包', uvx: '在线 Python 包'}

export function removeExtra(item, builtin) {
  const text = builtin
    ? '所有方案都会移除这项内置扩展。已生成的分发版应用不受影响。'
    : '本次及以后的操作将不再附带这项个人扩展。原始文件不受影响。'
  modal(`移除「${item.name}」？`, html`<p>${text}</p>`, '确认移除', async () => {
    publish(await api(builtin ? 'builtins' : 'user-extras', {id: item.id}, 'DELETE'))
    toast('已移除扩展')
  }, true)
}

export function addExtra(builtin, kind = 'skill') {
  const choices = online() ? sources : {local: sources.local, http: sources.http}
  const form = modal(builtin ? '添加内置扩展' : '添加我的自定义扩展', html`
    <div class="seg" aria-label="扩展类型">
      <button type="button" data-kind="skill">技能包 (Skill)</button>
      <button type="button" data-kind="mcp">连接工具 (MCP)</button>
    </div>
    <label class="field">名称
      <input name="name" placeholder="为这项扩展取个名字" required autofocus>
    </label>
    <label class="field" id="source-field">来源方式
      <select name="source">${options(choices, 'local')}</select>
    </label>
    <div>
      ${pathField('target', '目录路径')}
      <p id="target-help" class="muted"></p>
    </div>
    <label class="field" id="entry-field">目录中的启动文件
      <input name="entry" placeholder="例如 dist/index.js 或 server.exe" spellcheck="false" required>
      <small>填写相对路径。请连同所需文件一起放入目录。</small>
    </label>
    <label class="field" id="args-field">启动参数（选填）
      <textarea name="args" rows="2" placeholder="每行一个参数，不用加引号" spellcheck="false"></textarea>
    </label>
    <label class="field">简短说明（选填）
      <input name="description" placeholder="一句话说明用途">
    </label>`, '保存', async data => {
      const extra = {
        name: data.name.trim(), kind, source: data.source || 'local',
        target: data.target.trim(), description: data.description.trim()
      }
      if (!extra.name || !extra.target) throw new Error('请填写名称和来源。')
      if (data.entry) extra.entry = data.entry.trim()
      if (data.args) extra.args = data.args.split('\n').map(arg => arg.trim()).filter(Boolean)
      publish(await api(builtin ? 'builtins' : 'user-extras', extra))
      toast(builtin ? '已添加并启用于当前方案' : '已添加个人扩展')
    })

  const {source, target, args, entry} = form.elements
  const hints = {
    local: ['目录路径', '选择文件夹，或输入完整路径', '会复制整个目录，请勿包含密钥等敏感文件。'],
    skill: ['技能包目录', '选择包含 SKILL.md 的文件夹', '会复制整个目录，请勿包含密钥等敏感文件。'],
    http: ['服务地址', 'https://wiki.example.com/mcp', '填写目标电脑能访问的地址，请勿包含密钥。'],
    npm: ['npm 包名', '@modelcontextprotocol/server-filesystem', '打包时下载，请仅使用可信来源的工具。'],
    uvx: ['Python 包名', 'mcp-server-time', '打包时下载，请仅使用可信来源的工具。']
  }
  const values = new Map()
  let previous
  function render() {
    const mcp = kind === 'mcp'
    const mode = mcp ? source.value : kind
    if (previous) values.set(previous, target.value)
    previous = mode
    for (const button of form.querySelectorAll('[data-kind]')) {
      button.setAttribute('aria-pressed', button.dataset.kind === kind)
    }
    $('#source-field', form).hidden = source.disabled = !mcp
    $('#entry-field', form).hidden = entry.disabled = mode !== 'local'
    $('#args-field', form).hidden = args.disabled = !mcp || mode === 'http'
    $('[data-pick]', form).hidden = mode !== 'local' && mode !== 'skill'
    const [label, placeholder, help] = hints[mode]
    $('[for=target]', form).textContent = label
    target.type = mode === 'http' ? 'url' : 'text'
    target.placeholder = placeholder
    target.value = values.get(mode) || ''
    $('#target-help', form).textContent = help
  }
  for (const button of form.querySelectorAll('[data-kind]')) {
    button.addEventListener('click', () => { kind = button.dataset.kind; render() })
  }
  source.addEventListener('change', render)
  render()
}

export function personalExtras(root) {
  observe(() => {
    const extras = app.extras || []
    root.innerHTML = html`
      <div class="line">
        <span>我的自定义技能 / MCP${extras.length ? `（${extras.length}）` : '（选填）'}</span>
        <button class="small" type="button">${icon('plus', 13)}添加</button>
      </div>
      ${extras.length ? html`<div class="chips">${extras.map(item => html`
        <span class="chip"><b>${kinds[item.kind]}</b>${item.name}
          <button type="button" class="icon danger" aria-label="移除${item.name}">${icon('close', 13)}</button>
        </span>`)}</div>` : ''}`
    $('.small', root).addEventListener('click', () => addExtra(false))
    root.querySelectorAll('.chip button').forEach((button, index) => {
      button.addEventListener('click', () => removeExtra(extras[index], false))
    })
  })
}
