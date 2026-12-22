// 方法标签底色与描边必须用不透明色，避免透出容器背景。
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import MethodTag from './MethodTag.vue'

describe('MethodTag 不透明色板', () => {
  it('各方法均使用 6 位十六进制不透明色', () => {
    for (const method of ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS', 'CUSTOM']) {
      const w = mount(MethodTag, { props: { method } })
      const style = (w.find('.mt').element as HTMLElement).style
      for (const value of [style.color, style.backgroundColor, style.borderColor]) {
        expect(value).toMatch(/^#[0-9a-f]{6}$/i)
      }
      w.unmount()
    }
  })
})
