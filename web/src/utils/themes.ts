/**
 * 界面主题注册表：一个主题 = 明暗 + 一整套基础色（表面 / 描边 / 文字 / 强调 / 语义 / 图表）。
 *
 * 只有一个维度——用户选中的主题（<html data-theme="…">）同时决定：
 *   - mode：naive-ui 走 darkTheme 还是 lightTheme（App.vue）；
 *   - CSS 基础色：style.css 对应主题块里的 --bg / --text-1 / --accent / --chart-N 等；
 *   - naive-ui 覆盖：src/themes/theme.ts 用同一份基础色派生 primary / success / warning /
 *     error / info 色族与各组件颜色——注册表是唯一来源，theme.ts 里不再有第二套色值。
 *
 * 五个主题：深色 / 浅色是默认蓝的两档明暗；初号机 / 明日香 / 凌波丽是三套暗色皮肤，
 * 与默认深色同一套中性结构，只把表面与文字向机体色偏一点（装饰件已全部去掉）。
 *
 * 同步约定（themes.test.ts 把关）：
 *   - 每个主题的 css 段必须原样出现在 style.css 的对应主题块里；
 *   - index.html 的内联脚本在首帧前打 data-theme，合法值清单与 THEME_IDS 同步；
 *   - 页面与样式里不再出现旧的 data-accent 维度。
 */

export type ThemeId = 'dark' | 'light' | 'eva-01' | 'eva-02' | 'eva-00'

export type ThemeMode = 'dark' | 'light'

export const THEME_IDS: ThemeId[] = ['dark', 'light', 'eva-01', 'eva-02', 'eva-00']

/** naive-ui 的一个语义色族（common 里的 *Color / *ColorHover / *ColorPressed / *ColorSuppl） */
export interface ColorFamily {
  color: string
  hover: string
  pressed: string
  suppl: string
}

/** 一个主题的整套基础色：与 style.css 对应主题块逐值同步 */
export interface ThemeCss {
  /** body 底色（--bg） */
  bg: string
  /** 卡片 / 浮层表面（--bg-elevated） */
  elevated: string
  /** 次级表面：输入框、悬停、内嵌块（--bg-subtle） */
  subtle: string
  /** 常规描边（--border） */
  border: string
  /** 强调描边：按钮、选中态（--border-strong） */
  borderStrong: string
  /** 标题 / 强调文字（--text-1） */
  text1: string
  /** 正文（--text-2） */
  text2: string
  /** 次要文字、表头（--text-3） */
  text3: string
  /** 最弱文字：占位符、提示、禁用（--text-4） */
  text4: string
  /** 强调色：主按钮、激活态、焦点环（--accent） */
  accent: string
  /** 强调色悬停（--accent-hover） */
  accentHover: string
  /** 强调色上的文字（--accent-fg） */
  accentFg: string
  /** 文字 / 图标上的强调色，保证在底色上可读（--accent-text） */
  accentText: string
  /** 品牌副色：只出现在品牌标与图表里（--brand-2） */
  brand2: string
  /** 语义色（--ok / --warn / --err / --info） */
  ok: string
  warn: string
  err: string
  info: string
  /** 图表色板（--chart-1 … --chart-8） */
  chart: [string, string, string, string, string, string, string, string]
}

export interface ThemeDef {
  id: ThemeId
  /** 选择器里的显示名 */
  name: string
  /** 一句话说明，选择器里做副标题 */
  hint: string
  /** naive-ui 明暗主题与 CSS 的明暗分支都由它决定 */
  mode: ThemeMode
  /** 强调色 rgb 三元组，派生 rgba 用 */
  rgb: string
  /** CSS 变量取值（style.css 的对应主题块与此同步） */
  css: ThemeCss
}

export const THEMES: ThemeDef[] = [
  {
    id: 'dark',
    name: '深色',
    hint: '默认蓝 · 深色',
    mode: 'dark',
    rgb: '106, 141, 255',
    css: {
      bg: '#0a0a0c',
      elevated: '#101013',
      subtle: '#17171b',
      border: 'rgba(255, 255, 255, 0.08)',
      borderStrong: 'rgba(255, 255, 255, 0.14)',
      text1: '#ededf0',
      text2: '#a8a8b3',
      text3: '#86868f',
      text4: '#565661',
      accent: '#6a8dff',
      accentHover: '#7f9dff',
      accentFg: '#ffffff',
      accentText: '#9db2ff',
      brand2: '#22d3ee',
      ok: '#3ecf8e',
      warn: '#f5b544',
      err: '#f0616d',
      info: '#58a6ff',
      chart: ['#6a8dff', '#3ecf8e', '#f5b544', '#f0616d', '#a78bfa', '#58a6ff', '#f472b6', '#8b8b96'],
    },
  },
  {
    id: 'light',
    name: '浅色',
    hint: '默认蓝 · 浅色',
    mode: 'light',
    rgb: '61, 111, 230',
    css: {
      bg: '#f7f7f8',
      elevated: '#ffffff',
      subtle: '#f0f0f2',
      border: 'rgba(0, 0, 0, 0.08)',
      borderStrong: 'rgba(0, 0, 0, 0.14)',
      text1: '#18181b',
      text2: '#4a4a52',
      text3: '#6b6b75',
      text4: '#a1a1aa',
      accent: '#3d6fe6',
      accentHover: '#3462d0',
      accentFg: '#ffffff',
      accentText: '#2f5fd0',
      brand2: '#0ea5c4',
      ok: '#17936b',
      warn: '#b7791f',
      err: '#d64550',
      info: '#2f6fde',
      chart: ['#3d6fe6', '#17936b', '#c98a1c', '#d64550', '#7c5cf0', '#2f8fd8', '#d6508f', '#8b8b96'],
    },
  },
  {
    // 初号机：紫甲 + 荧光绿。success 让位给机体的荧光绿
    id: 'eva-01',
    name: '初号机',
    hint: 'EVA-01 · 紫绿',
    mode: 'dark',
    rgb: '155, 109, 255',
    css: {
      bg: '#0a0910',
      elevated: '#110f19',
      subtle: '#181624',
      border: 'rgba(255, 255, 255, 0.08)',
      borderStrong: 'rgba(190, 175, 255, 0.16)',
      text1: '#eeecf6',
      text2: '#aaa5c0',
      text3: '#87819e',
      text4: '#58546b',
      accent: '#9b6dff',
      accentHover: '#ac84ff',
      accentFg: '#ffffff',
      accentText: '#b99cff',
      brand2: '#a3e635',
      ok: '#84cc16',
      warn: '#f5b544',
      err: '#f0616d',
      info: '#8b7cf8',
      chart: ['#9b6dff', '#a3e635', '#f5b544', '#f0616d', '#6ee7b7', '#58a6ff', '#f472b6', '#8b8b96'],
    },
  },
  {
    // 明日香（二号机）：红甲 + 橙。主色红与语义 error 撞车，error 让位到品红
    id: 'eva-02',
    name: '明日香',
    hint: 'EVA-02 · 红橙',
    mode: 'dark',
    rgb: '239, 68, 68',
    css: {
      bg: '#0e0a0b',
      elevated: '#161012',
      subtle: '#1e1618',
      border: 'rgba(255, 255, 255, 0.08)',
      borderStrong: 'rgba(255, 190, 180, 0.16)',
      text1: '#f4ecea',
      text2: '#c0aaa6',
      text3: '#967e79',
      text4: '#63514e',
      accent: '#ef4444',
      accentHover: '#f25c5c',
      accentFg: '#ffffff',
      accentText: '#f98080',
      brand2: '#fb923c',
      ok: '#3ecf8e',
      warn: '#fb923c',
      err: '#ec4899',
      info: '#58a6ff',
      chart: ['#ef4444', '#fb923c', '#f5b544', '#ec4899', '#a78bfa', '#58a6ff', '#3ecf8e', '#8b8b96'],
    },
  },
  {
    // 凌波丽（零号机）：淡蓝 + 苍黄
    id: 'eva-00',
    name: '凌波丽',
    hint: 'EVA-00 · 蓝黄',
    mode: 'dark',
    rgb: '47, 155, 220',
    css: {
      bg: '#080b0f',
      elevated: '#0e141a',
      subtle: '#151d25',
      border: 'rgba(255, 255, 255, 0.08)',
      borderStrong: 'rgba(170, 215, 245, 0.16)',
      text1: '#eaf1f7',
      text2: '#a5b7c5',
      text3: '#7a8f9e',
      text4: '#4f6270',
      accent: '#2f9bdc',
      accentHover: '#47a9e4',
      accentFg: '#ffffff',
      accentText: '#6cc0ee',
      brand2: '#fcd34d',
      ok: '#3ecf8e',
      warn: '#fcd34d',
      err: '#f0616d',
      info: '#2f9bdc',
      chart: ['#2f9bdc', '#fcd34d', '#3ecf8e', '#f0616d', '#a78bfa', '#58a6ff', '#f472b6', '#8b8b96'],
    },
  },
]

export function themeById(id: ThemeId): ThemeDef {
  const t = THEMES.find((x) => x.id === id)
  if (!t) throw new Error('未知主题：' + id)
  return t
}

/** 把一个 hex 与白/黑按比例混合（amount 0–1），返回 6 位 hex */
function mix(hex: string, target: 0 | 255, amount: number): string {
  const n = parseInt(hex.slice(1), 16)
  const ch = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((c) =>
    Math.round(c + (target - c) * amount)
      .toString(16)
      .padStart(2, '0'),
  )
  return '#' + ch.join('')
}

/**
 * 由一个基础色派生 naive-ui 的色族：悬停提亮、按下压暗。
 * 主题只登记基础色，色族全部由这里算——注册表因此是唯一来源。
 */
export function colorFamily(hex: string): ColorFamily {
  return {
    color: hex,
    hover: mix(hex, 255, 0.12),
    pressed: mix(hex, 0, 0.12),
    suppl: mix(hex, 255, 0.12),
  }
}

/** 半透明层次的统一格式（与手写 CSS 的书写保持一致） */
export function rgba(rgb: string, alpha: number): string {
  return 'rgba(' + rgb + ', ' + alpha + ')'
}
