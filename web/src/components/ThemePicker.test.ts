import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import ThemePicker from './ThemePicker.vue'
import { THEME_STORAGE_KEY, initTheme } from '@/composables/useTheme'
import { flush, mountPage, type AnyWrapper } from '@/test/ui'

/**
 * 外观切换：一排主题色点（role=radio）。useTheme 是模块级单例，先 initTheme
 * 把 watcher 装好，setTheme 的落盘 / 同步行为才会生效。
 */

let wrapper: AnyWrapper | null = null

/** 固定系统偏好为深色：测试环境（happy-dom）的 matchMedia 默认值不可依赖。 */
function stubDarkSystemPreference() {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia
}

beforeEach(() => {
  localStorage.clear()
  document.documentElement.removeAttribute('data-theme')
  stubDarkSystemPreference()
  initTheme()
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
})

async function mountPicker(): Promise<void> {
  wrapper = mountPage(ThemePicker)
  await flush()
}

function swatches(): HTMLButtonElement[] {
  return Array.from(document.querySelectorAll<HTMLButtonElement>('.sw'))
}

function swatchOf(name: string): HTMLButtonElement {
  const btn = swatches().find((b) => b.getAttribute('aria-label') === name)
  if (!btn) {
    const names = swatches().map((b) => b.getAttribute('aria-label')).join(' | ')
    throw new Error('未找到主题「' + name + '」，当前主题：' + names)
  }
  return btn
}

describe('ThemePicker', () => {
  it('五个主题色点，默认深色选中', async () => {
    await mountPicker()

    expect(swatches().map((b) => b.getAttribute('aria-label'))).toEqual([
      '深色',
      '浅色',
      '初号机',
      '明日香',
      '凌波丽',
    ])
    expect(swatchOf('深色').getAttribute('aria-checked')).toBe('true')
    expect(document.querySelector('.theme-name')?.textContent).toBe('深色')
  })

  it('选择初号机：落盘、同步 <html data-theme>、标记选中', async () => {
    await mountPicker()

    swatchOf('初号机').click()
    await flush()
    expect(document.documentElement.dataset.theme).toBe('eva-01')
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('eva-01')
    expect(swatchOf('初号机').getAttribute('aria-checked')).toBe('true')
    expect(swatchOf('深色').getAttribute('aria-checked')).toBe('false')
    expect(document.querySelector('.theme-name')?.textContent).toBe('初号机')

    // 再选浅色：同一个控件同时管明暗与机体色
    swatchOf('浅色').click()
    await flush()
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('light')
    expect(swatchOf('浅色').getAttribute('aria-checked')).toBe('true')
    expect(document.querySelector('.theme-name')?.textContent).toBe('浅色')
  })
})
