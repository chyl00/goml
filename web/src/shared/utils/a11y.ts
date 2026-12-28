// 全局无障碍修补：Ant Design Vue 4 的 a-select 会为内部 combobox 输入框生成
// aria-controls / aria-owns / aria-activedescendant，但下拉列表在未展开时并不挂载，
// 且缺少 aria-expanded 与可访问名称，导致 axe-core WCAG 4.1.2 / 3.3.2 违规。
// 这里用轻量 MutationObserver 在 DOM 更新后修正这些属性，不侵入业务组件用法。

const SELECT_INPUT = '.ant-select-selection-search-input'

function labelFor(el: HTMLElement): string {
  const formItem = el.closest('.ant-form-item')
  const label = formItem?.querySelector('.ant-form-item-label label')?.textContent?.trim()
  if (label) return label
  const select = el.closest('.ant-select')
  const selected = select?.querySelector('.ant-select-selection-item')?.textContent?.trim()
  const placeholder = select?.querySelector('.ant-select-selection-placeholder')?.textContent?.trim()
  return selected || placeholder || '下拉选择'
}

function fixSelectInput(el: HTMLElement) {
  const select = el.closest('.ant-select')
  const expanded = Boolean(select?.classList.contains('ant-select-open'))
  if (el.getAttribute('aria-expanded') !== String(expanded)) {
    el.setAttribute('aria-expanded', String(expanded))
  }
  if (!el.getAttribute('aria-label')) {
    el.setAttribute('aria-label', labelFor(el))
  }
  // 仅保留指向真实存在节点的 ARIA 引用（展开后列表挂载即可恢复关联）
  for (const attr of ['aria-controls', 'aria-owns', 'aria-activedescendant']) {
    const id = el.getAttribute(attr)
    if (id && !document.getElementById(id)) el.removeAttribute(attr)
  }
}

function fixTableSelectionCheckbox(el: HTMLInputElement) {
  if (el.getAttribute('aria-label')) return
  const header = el.closest('th')
  if (header) {
    el.setAttribute('aria-label', '全选当前页')
    return
  }
  const row = el.closest('tr')
  const text = row?.querySelector('td')?.textContent?.trim().slice(0, 24)
  el.setAttribute('aria-label', text ? `选择 ${text}` : '选择当前行')
}

function scan(root: ParentNode = document) {
  root.querySelectorAll<HTMLElement>(SELECT_INPUT).forEach(fixSelectInput)
  if (root instanceof HTMLElement && root.matches(SELECT_INPUT)) fixSelectInput(root)
  root.querySelectorAll<HTMLInputElement>('.ant-table-selection-column .ant-checkbox-input').forEach(fixTableSelectionCheckbox)
}

let installed = false

export function setupA11yPatches() {
  if (installed || typeof window === 'undefined') return
  installed = true
  const run = () => scan()
  run()
  const observer = new MutationObserver((mutations) => {
    let dirty = false
    for (const m of mutations) {
      if (m.type === 'attributes' && (m.target as HTMLElement).matches?.(SELECT_INPUT)) {
        fixSelectInput(m.target as HTMLElement)
        continue
      }
      if (m.type === 'attributes' && (m.target as HTMLElement).classList?.contains('ant-select')) {
        const select = m.target as HTMLElement
        select.querySelectorAll<HTMLElement>(SELECT_INPUT).forEach(fixSelectInput)
        continue
      }
      if (m.type === 'childList' && m.addedNodes.length) dirty = true
    }
    if (dirty) run()
  })
  observer.observe(document.body, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ['class', 'aria-controls', 'aria-expanded'],
  })
}