/**
 * 界面主题注册表的把关测试：
 *
 *   1. CSS 同步——themes.ts 的 css 段取值必须原样出现在 style.css 的对应主题块里
 *      （CSS 变量段是手写的镜像，没有这道断言两边必然改歪一边；与 index.html 内联
 *      脚本 ↔ useTheme.ts 的同步约定同款）；
 *   2. 结构——五个主题、只有浅色是 light、每个主题都有完整基础色与 8 色图表色板；
 *   3. 新视觉语言的硬约束——装饰件（蜂窝纹理 / 警示条纹 / 渐变文字 / 背景光晕）不再
 *      出现，派生层次只写公式；
 *   4. 对比度——主色配白字（≥3:1）、强调文字与正文对底色、悬停色对底色、次要文字对
 *      次级表面（≥4.5:1）：调色时先看这里的红灯，别靠眼睛。
 */
/// <reference types="node" />
// 上面仅为本文件引入 node 类型（读盘做 CSS 同步断言用）；app 侧 tsconfig 不全局带 node types
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { runInNewContext } from 'node:vm'
import { describe, expect, it } from 'vitest'
import { colorFamily, rgba, THEMES, THEME_IDS, themeById, type ThemeId } from './themes'

// vitest 默认把 CSS 模块替换成空串（?raw 也被拦截），这里直接读盘拿源码做同步断言。
// npm script（含 CI）固定在 web/ 目录下执行，相对 process.cwd() 取路径即可。
const styleSrc = readFileSync(resolve(process.cwd(), 'src/style.css'), 'utf-8')
const indexSrc = readFileSync(resolve(process.cwd(), 'index.html'), 'utf-8')

/** 去掉全部空白再比对：CSS 里值可以随意换行，语义由非空白序列决定 */
function squash(s: string): string {
  return s.replace(/\s+/g, '')
}

/** 真正执行 index.html 的首帧脚本，避免只检查存储键字符串而漏掉解析顺序漂移。 */
function runInlineTheme(storage: Record<string, string>, prefersLight = false): string {
  const script = indexSrc.match(/<script>([\s\S]*?)<\/script>/)
  if (!script) throw new Error('index.html 缺少首帧内联脚本')
  const documentElement: { dataset: { theme?: string } } = { dataset: {} }
  runInNewContext(script[1], {
    localStorage: { getItem: (key: string) => storage[key] ?? null },
    window: { matchMedia: () => ({ matches: prefersLight }) },
    document: { documentElement },
  })
  return documentElement.dataset.theme ?? ''
}

function luminance(hex: string): number {
  const m = hex.replace('#', '')
  if (!/^[0-9a-fA-F]{6}$/.test(m)) throw new Error('断言辅助只收 6 位 hex，收到 ' + hex)
  const lin = (c: number) => (c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4))
  const [r, g, b] = [0, 2, 4].map((i) => lin(parseInt(m.slice(i, i + 2), 16) / 255))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrast(a: string, b: string): number {
  const [l1, l2] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (l1 + 0.05) / (l2 + 0.05)
}

describe('主题注册表', () => {
  it('五个主题：默认蓝的深/浅两档 + 三个机体主题', () => {
    expect(THEME_IDS).toEqual(['dark', 'light', 'eva-01', 'eva-02', 'eva-00'])
    expect(THEMES.map((t) => t.id)).toEqual(THEME_IDS)
    expect(new Set(THEME_IDS).size).toBe(THEME_IDS.length)
    for (const id of THEME_IDS) expect(themeById(id).id).toBe(id)
  })

  it('只有浅色是 light，其余都是暗色', () => {
    expect(THEMES.filter((t) => t.mode === 'light').map((t) => t.id)).toEqual(['light'])
  })

  it('每个主题都有完整的基础色与 8 色图表色板', () => {
    for (const t of THEMES) {
      for (const [key, value] of Object.entries(t.css)) {
        if (key === 'chart') continue
        expect(value, t.id + '.' + key).toMatch(/^(#[0-9a-f]{6}|rgba\()/)
      }
      expect(t.css.chart, t.id).toHaveLength(8)
      for (const v of t.css.chart) expect(v).toMatch(/^#[0-9a-f]{6}$/)
      expect(t.rgb).toMatch(/^\d{1,3}, \d{1,3}, \d{1,3}$/)
    }
  })

  it('色族由基础色派生：悬停提亮、按下压暗', () => {
    const f = colorFamily('#6a8dff')
    expect(f.color).toBe('#6a8dff')
    expect(luminance(f.hover)).toBeGreaterThan(luminance(f.color))
    expect(luminance(f.pressed)).toBeLessThan(luminance(f.color))
    expect(f.suppl).toBe(f.hover)
  })

  it('rgba 助手与 CSS 书写格式一致', () => {
    expect(rgba('106, 141, 255', 0.24)).toBe('rgba(106, 141, 255, 0.24)')
  })
})

describe('主题与 CSS 变量块同步', () => {
  it.each(THEME_IDS)('%s：style.css 的整套基础色与注册表一致', (id) => {
    const c = themeById(id).css
    const css = squash(styleSrc)
    expect(css).toContain(squash(":root[data-theme='" + id + "']"))
    const pairs: [string, string][] = [
      ['--bg', c.bg],
      ['--bg-elevated', c.elevated],
      ['--bg-subtle', c.subtle],
      ['--border', c.border],
      ['--border-strong', c.borderStrong],
      ['--text-1', c.text1],
      ['--text-2', c.text2],
      ['--text-3', c.text3],
      ['--text-4', c.text4],
      ['--accent', c.accent],
      ['--accent-hover', c.accentHover],
      ['--accent-fg', c.accentFg],
      ['--accent-text', c.accentText],
      ['--brand-2', c.brand2],
      ['--ok', c.ok],
      ['--warn', c.warn],
      ['--err', c.err],
      ['--info', c.info],
    ]
    for (const [name, value] of pairs) {
      expect(css, id + ' ' + name).toContain(squash(name + ': ' + value + ';'))
    }
    c.chart.forEach((v, i) => {
      expect(css, id + ' --chart-' + (i + 1)).toContain(squash('--chart-' + (i + 1) + ': ' + v + ';'))
    })
  })

  it('派生层次只写公式，主题块里不写死', () => {
    const css = squash(styleSrc)
    expect(css).toContain(squash('--accent-soft: color-mix(in srgb, var(--accent) 14%, transparent);'))
    expect(css).toContain(squash('--ring: 0 0 0 3px color-mix(in srgb, var(--accent) 24%, transparent);'))
  })

  it('新视觉语言：装饰件已全部移除', () => {
    expect(styleSrc).not.toContain('--bg-pattern')
    expect(styleSrc).not.toContain('page-header h1::after')
    expect(styleSrc).not.toContain('.text-grad')
    expect(styleSrc).not.toContain('radial-gradient')
  })

  it('旧的 data-accent 维度已移除（只剩 data-theme）', () => {
    for (const src of [styleSrc, indexSrc]) expect(src).not.toContain('data-accent')
  })

  it('index.html 内联脚本认识主题存储键、旧配色键与全部合法值', () => {
    const src = squash(indexSrc)
    expect(src).toContain('any-llm-theme')
    expect(src).toContain('any-llm-accent')
    for (const id of THEME_IDS) expect(src).toContain("'" + id + "'")
  })

  it('index.html 首帧脚本与 initTheme 一样优先迁移旧 EVA 配色', () => {
    // 两个存储键同时存在是旧版升级的自然状态；首帧不能先画旧明暗再跳到 EVA。
    expect(runInlineTheme({ 'any-llm-theme': 'light', 'any-llm-accent': 'eva-02' })).toBe('eva-02')
    expect(runInlineTheme({ 'any-llm-theme': 'dark', 'any-llm-accent': 'eva-01' })).toBe('eva-01')
    // 非 EVA 的旧 default 不占主题维度，仍使用已保存的明暗。
    expect(runInlineTheme({ 'any-llm-theme': 'light', 'any-llm-accent': 'default' })).toBe('light')
  })
})

describe('调色板对比度底线', () => {
  it.each(THEME_IDS)('%s：强调色 / 文字色阶都可读', (id: ThemeId) => {
    const c = themeById(id).css
    // 主色直接做按钮底色配白字
    expect(contrast(c.accent, '#ffffff')).toBeGreaterThanOrEqual(3)
    // 强调文字 / 图标落在底色上
    expect(contrast(c.accentText, c.bg)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(c.accentHover, c.bg)).toBeGreaterThanOrEqual(3)
    // 正文对底色、次要文字对次级表面（输入框、表头）
    expect(contrast(c.text2, c.bg)).toBeGreaterThanOrEqual(7)
    expect(contrast(c.text3, c.subtle)).toBeGreaterThanOrEqual(4.5)
    // 弱文字在卡片表面也必须满足 AA 4.5:1（旧版 text4 只有约 2.6:1）
    expect(contrast(c.text4, c.elevated)).toBeGreaterThanOrEqual(4.5)
  })
})
