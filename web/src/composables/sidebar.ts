// 工作台左侧集合栏：拖分隔条改宽度、收起为窄条，宽度与收起状态记在本地。
import { onBeforeUnmount, ref } from 'vue'

const WIDTH_KEY = 'apidoc.sidebarWidth'
const COLLAPSE_KEY = 'apidoc.sidebarCollapsed'
export const SIDEBAR_DEFAULT = 264
export const SIDEBAR_MIN = 200
export const SIDEBAR_MAX = 480
/** 右侧详情区至少保留的宽度。 */
const MAIN_MIN = 320

/** 把指针的视口横坐标换算成左栏宽度，并限制在可用区间内。 */
export function clampSidebarWidth(clientX: number, containerLeft: number, viewportWidth: number): number {
  const max = Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, viewportWidth - MAIN_MIN))
  return Math.round(Math.min(max, Math.max(SIDEBAR_MIN, clientX - containerLeft)))
}

function savedWidth(): number {
  const n = Number(localStorage.getItem(WIDTH_KEY))
  return Number.isFinite(n) && n > 0 ? n : SIDEBAR_DEFAULT
}

export function useSplitSidebar() {
  const width = ref(clampSidebarWidth(savedWidth(), 0, window.innerWidth))
  const collapsed = ref(localStorage.getItem(COLLAPSE_KEY) === '1')
  const dragging = ref(false)

  let onMove: ((e: MouseEvent) => void) | null = null
  let onUp: (() => void) | null = null

  function stop(): void {
    if (!dragging.value) return
    dragging.value = false
    document.body.classList.remove('is-resizing')
    if (onMove) window.removeEventListener('mousemove', onMove)
    if (onUp) window.removeEventListener('mouseup', onUp)
    onMove = null
    onUp = null
    localStorage.setItem(WIDTH_KEY, String(width.value))
  }

  /** 分隔条按下后跟随鼠标改宽度；container 为 .split 容器，用于算相对左边界。 */
  function startResize(e: MouseEvent, container: HTMLElement | null): void {
    if (!container) return
    dragging.value = true
    document.body.classList.add('is-resizing')
    const left = container.getBoundingClientRect().left
    onMove = (ev) => {
      width.value = clampSidebarWidth(ev.clientX, left, window.innerWidth)
    }
    onUp = () => stop()
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
  }

  function resetWidth(): void {
    width.value = SIDEBAR_DEFAULT
    localStorage.setItem(WIDTH_KEY, String(width.value))
  }

  function setCollapsed(value: boolean): void {
    collapsed.value = value
    localStorage.setItem(COLLAPSE_KEY, value ? '1' : '0')
  }

  onBeforeUnmount(stop)
  return { width, collapsed, dragging, startResize, resetWidth, setCollapsed }
}
