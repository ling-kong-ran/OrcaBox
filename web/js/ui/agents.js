import {$, html, icon} from './html.js'
import {modal} from './modal.js'

// The same recipe metadata drives the home page, editor and export preview.
// Never replace an explicit but currently unavailable preset with other IDs.
export function defaultSelection(agents, defaults = []) {
  return defaults.length ? defaults : agents.filter(a => a.recommended && a.available).map(a => a.id)
}

export function agentNames(agents, defaults = []) {
  const names = new Map(agents.map(a => [a.id, a.name]))
  const ids = defaultSelection(agents, defaults)
  return ids.map(id => names.get(id) || id).join('、') || '暂无可用助手'
}

function choicesFor(agents, defaults) {
  const systems = {windows: 'Windows', darwin: 'Mac', linux: 'Linux'}
  const choices = agents.filter(a => a.available).map(a => ({
    id: a.id, name: a.name || a.id, label: a.platforms?.map(os => systems[os] || os).join(' / ')
  }))
  // Preserve unavailable IDs from older catalogs until explicitly unchecked.
  for (const id of defaults) {
    if (!choices.some(a => a.id === id)) choices.push({id, name: id, label: '当前不可用', missing: true})
  }
  return choices
}

export function chooseDefaults(agents, defaults = [], save) {
  const recommended = defaultSelection(agents)
  let useRecommendations = !defaults.length
  const initial = defaultSelection(agents, defaults)
  const choices = choicesFor(agents, defaults)
  const form = modal('默认勾选的助手', html`
    <p class="muted">分发版会自动勾选目标系统支持的助手，打包前可调整。</p>
    <div class="agent-picker stack">
      <label class="search">${icon('search', 16)}
        <input type="search" aria-label="搜索助手" placeholder="搜索助手名称或 ID" spellcheck="false">
      </label>
      <div class="line">
        <span class="agent-count muted" role="status"></span>
        <div class="actions">
          <button type="button" class="link select-all">全选</button>
          <button type="button" class="link select-none">清空</button>
          <button type="button" class="link recommended">恢复推荐</button>
        </div>
      </div>
      <div class="agent-options">
        ${choices.map(({id, name, label}) => html`
          <label class="check">
            <input type="checkbox" value="${id}" ${initial.includes(id) ? 'checked' : ''}>
            <span title="${id}">${name}</span>
            ${label ? html`<span class="tag">${label}</span>` : ''}
          </label>`)}
        <p class="empty" hidden>没有匹配的助手</p>
      </div>
    </div>`, '保存选择', async () => {
    const ids = selected()
    if (!ids.length) throw new Error('请至少选择一个助手。')
    await save(useRecommendations ? [] : ids)
  })
  const picker = $('.agent-picker', form)
  const rows = [...picker.querySelectorAll('label.check')]
  const search = $('input[type=search]', picker)
  const selected = () => [...picker.querySelectorAll('input:checked')].map(input => input.value)
  function update() {
    const count = selected().length
    $('.agent-count', picker).textContent = `已选 ${count} 个助手`
    $('[type=submit]', form).disabled = !count
  }
  function filter() {
    const term = search.value.trim().toLowerCase()
    rows.forEach((row, i) => {
      const {name, id} = choices[i]
      row.hidden = !(name + ' ' + id).toLowerCase().includes(term)
    })
    $('.empty', picker).hidden = rows.some(row => !row.hidden)
    $('.select-all', picker).textContent = term ? '全选结果' : '全选'
    $('.select-none', picker).textContent = term ? '清空结果' : '清空'
  }
  function selectVisible(checked) {
    useRecommendations = false
    rows.forEach((row, i) => {
      if (!row.hidden && (!checked || !choices[i].missing)) $('input', row).checked = checked
    })
    update()
  }
  $('.select-all', picker).onclick = () => selectVisible(true)
  $('.select-none', picker).onclick = () => selectVisible(false)
  $('.recommended', picker).onclick = () => {
    useRecommendations = true
    search.value = ''
    filter()
    for (const box of picker.querySelectorAll('input[type=checkbox]')) box.checked = recommended.includes(box.value)
    update()
  }
  search.addEventListener('input', filter)
  search.addEventListener('keydown', event => {
    if (event.key === 'Enter' && !event.isComposing) event.preventDefault()
  })
  picker.addEventListener('change', event => {
    if (event.target.type === 'checkbox') {
      useRecommendations = false
      update()
    }
  })
  update()
}
