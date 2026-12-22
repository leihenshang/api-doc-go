// 左侧集合栏：宽度拖拽的边界、本地记忆与收起状态。
import { beforeEach, describe, expect, it } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { clampSidebarWidth, SIDEBAR_DEFAULT, SIDEBAR_MAX, SIDEBAR_MIN, useSplitSidebar } from './sidebar'

function setup() {
  const host = defineComponent({
    setup() {
      const splitEl = ref<HTMLElement | null>(null)
      const sidebar = useSplitSidebar()
      return () => h('div', { ref: splitEl, class: 'split' }, [
        h('div', {
          class: 'split-resizer',
          onMousedown: (e: MouseEvent) => sidebar.startResize(e, splitEl.value),
          onDblclick: () => sidebar.resetWidth(),
        }),
        h('span', { class: 'width' }, String(sidebar.width.value)),
        h('span', { class: 'collapsed' }, String(sidebar.collapsed.value)),
        h('button', { class: 'collapse', onClick: () => sidebar.setCollapsed(true) }),
        h('button', { class: 'expand', onClick: () => sidebar.setCollapsed(false) }),
      ])
    },
  })
  return mount(host, { attachTo: document.body })
}

describe('左栏宽度拖拽与收起', () => {
  beforeEach(() => {
    localStorage.clear()
    document.body.classList.remove('is-resizing')
    Object.defineProperty(window, 'innerWidth', { value: 1280, configurable: true })
  })

  it('宽度限制在最小/最大与视口可用区间内', () => {
    expect(clampSidebarWidth(100, 0, 1280)).toBe(SIDEBAR_MIN)
    expect(clampSidebarWidth(600, 0, 1280)).toBe(SIDEBAR_MAX)
    expect(clampSidebarWidth(340, 40, 1280)).toBe(300)
    expect(clampSidebarWidth(1000, 0, 600)).toBe(280)
  })

  it('拖动改宽度并记忆，松开后清理拖动态', async () => {
    const w = setup()
    const split = w.find('.split').element as HTMLElement
    split.getBoundingClientRect = () => ({ left: 0 }) as DOMRect
    const resizer = w.find('.split-resizer')

    await resizer.trigger('mousedown')
    expect(document.body.classList.contains('is-resizing')).toBe(true)
    window.dispatchEvent(new MouseEvent('mousemove', { clientX: 340 }))
    await nextTick()
    expect(w.find('.width').text()).toBe('340')
    window.dispatchEvent(new MouseEvent('mouseup'))
    expect(document.body.classList.contains('is-resizing')).toBe(false)
    expect(localStorage.getItem('apidoc.sidebarWidth')).toBe('340')

    w.unmount()
    const w2 = setup()
    expect(w2.find('.width').text()).toBe('340')
    w2.unmount()
  })

  it('双击恢复默认宽度，收起状态可记忆并切换', async () => {
    localStorage.setItem('apidoc.sidebarWidth', '360')
    localStorage.setItem('apidoc.sidebarCollapsed', '1')
    const w = setup()
    expect(w.find('.width').text()).toBe('360')
    expect(w.find('.collapsed').text()).toBe('true')

    await w.find('.split-resizer').trigger('dblclick')
    expect(w.find('.width').text()).toBe(String(SIDEBAR_DEFAULT))
    expect(localStorage.getItem('apidoc.sidebarWidth')).toBe(String(SIDEBAR_DEFAULT))

    await w.find('.expand').trigger('click')
    expect(w.find('.collapsed').text()).toBe('false')
    expect(localStorage.getItem('apidoc.sidebarCollapsed')).toBe('0')
    await w.find('.collapse').trigger('click')
    expect(localStorage.getItem('apidoc.sidebarCollapsed')).toBe('1')
    w.unmount()
  })
})
