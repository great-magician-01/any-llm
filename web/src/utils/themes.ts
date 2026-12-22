/**
 * 界面主题注册表：一个主题 = 明暗 + 一整套基础色（表面 / 描边 / 文字 / 强调 / 语义 / 图表）。
 *
 * 只有一个维度——用户选中的主题（<html data-theme="…">）同时决定：
 *   - mode：naive-ui 走 darkTheme 还是 lightTheme（App.vue）；
 *   - CSS 基础色：style.css 对应主题块里的 --bg / --text-1 / --accent / --chart-N 等；
 *   - naive-ui 覆盖：src/themes/theme.ts 用同一份基础色派生 primary / success / warning /
 *     error / info 色族与各组件颜色——注册表是唯一来源，theme.ts 里不再有第二套色值。
 *
 * 视觉语言（Precision Console · 中性克制下的清晰层次）：
 *   - 画布与卡片拉开明确表面明度差（暗色 bg 更深、elevated 提亮并配 1px 内高光）；
 *   - 弱文字色阶（text-4）在卡片表面也满足 WCAG AA 4.5:1，不再出现 2.6:1 的灰字；
 *   - 语义色 ok / warn / err 与机体个性解耦：EVA 的特色色放在 accent / brand-2 / 图表色板，
 *     成功/进度条的「正常」含义在所有主题下都保持稳定的绿。
 *
 * 同步约定（themes.test.ts 把关）：
 *   - 每个主题的 css 段必须原样出现在 style.css 的对应主题块里；
 *   - index.html 的内联脚本在首帧前打 data-theme，合法值清单与 THEME_IDS 同步；
 *   - 页面与样式里不再出现旧的强调色维度属性。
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
  /** 最弱文字：辅助说明、提示（--text-4），在卡片底上同样 >= 4.5:1 */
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
    rgb: '95, 132, 245',
    css: {
      bg: '#0a0b0f',
      elevated: '#13151c',
      subtle: '#1b1e28',
      border: 'rgba(255, 255, 255, 0.08)',
      borderStrong: 'rgba(255, 255, 255, 0.15)',
      text1: '#f3f4f8',
      text2: '#b8bcc8',
      text3: '#989daa',
      text4: '#838896',
      accent: '#5f84f5',
      accentHover: '#7395f7',
      accentFg: '#ffffff',
      accentText: '#93b0ff',
      brand2: '#22d3ee',
      ok: '#3ecf8e',
      warn: '#f5b544',
      err: '#f0616d',
      info: '#58a6ff',
      chart: ['#5f84f5', '#3ecf8e', '#f5b544', '#f0616d', '#a78bfa', '#38bdf8', '#f472b6', '#8b90a0'],
    },
  },
  {
    id: 'light',
    name: '浅色',
    hint: '默认蓝 · 浅色',
    mode: 'light',
    rgb: '53, 101, 224',
    css: {
      bg: '#f3f4f7',
      elevated: '#ffffff',
      subtle: '#eceef4',
      border: 'rgba(15, 23, 42, 0.09)',
      borderStrong: 'rgba(15, 23, 42, 0.16)',
      text1: '#15171e',
      text2: '#434754',
      text3: '#5b606e',
      text4: '#666b78',
      accent: '#3565e0',
      accentHover: '#2b58cb',
      accentFg: '#ffffff',
      accentText: '#2f5fd0',
      brand2: '#0ea5c4',
      ok: '#17936b',
      warn: '#b7791f',
      err: '#d64550',
      info: '#2f6fde',
      chart: ['#3565e0', '#17936b', '#c98a1c', '#d64550', '#7c5cf0', '#2f8fd8', '#d6508f', '#8b8b96'],
    },
  },
  {
    // 初号机：紫甲强调 + 荧光绿进品牌副色与图表色板；ok 保持语义绿，避免紫绿进度条撞色
    id: 'eva-01',
    name: '初号机',
    hint: 'EVA-01 · 紫绿',
    mode: 'dark',
    rgb: '155, 109, 255',
    css: {
      bg: '#0b0912',
      elevated: '#151121',
      subtle: '#1e182e',
      border: 'rgba(210, 195, 255, 0.09)',
      borderStrong: 'rgba(210, 195, 255, 0.17)',
      text1: '#f2effc',
      text2: '#bdb6d2',
      text3: '#9e97b8',
      text4: '#87819e',
      accent: '#9b6dff',
      accentHover: '#ae88ff',
      accentFg: '#ffffff',
      accentText: '#bc9eff',
      brand2: '#a3e635',
      ok: '#3ecf8e',
      warn: '#f5b544',
      err: '#f0616d',
      info: '#9b8cff',
      chart: ['#9b6dff', '#a3e635', '#38bdf8', '#f5b544', '#6ee7b7', '#c084fc', '#f472b6', '#8b84a3'],
    },
  },
  {
    // 明日香（二号机）：红甲 + 橙。主色红与 error 区分，error 保持品红并配图标/文案
    id: 'eva-02',
    name: '明日香',
    hint: 'EVA-02 · 红橙',
    mode: 'dark',
    rgb: '239, 68, 68',
    css: {
      bg: '#0f0a0b',
      elevated: '#191113',
      subtle: '#231719',
      border: 'rgba(255, 200, 190, 0.09)',
      borderStrong: 'rgba(255, 200, 190, 0.17)',
      text1: '#f8f0f0',
      text2: '#ccb7b5',
      text3: '#af9795',
      text4: '#947d7b',
      accent: '#ef4444',
      accentHover: '#f65a5a',
      accentFg: '#ffffff',
      accentText: '#ff8585',
      brand2: '#fb923c',
      ok: '#3ecf8e',
      warn: '#fb923c',
      err: '#ec4899',
      info: '#58a6ff',
      chart: ['#ef4444', '#fb923c', '#3ecf8e', '#f5b544', '#38bdf8', '#a78bfa', '#f472b6', '#9c8583'],
    },
  },
  {
    // 凌波丽（零号机）：冰蓝 + 苍黄
    id: 'eva-00',
    name: '凌波丽',
    hint: 'EVA-00 · 蓝黄',
    mode: 'dark',
    rgb: '47, 155, 220',
    css: {
      bg: '#090c11',
      elevated: '#111821',
      subtle: '#19222d',
      border: 'rgba(175, 220, 255, 0.09)',
      borderStrong: 'rgba(175, 220, 255, 0.17)',
      text1: '#edf4fb',
      text2: '#b8c8d6',
      text3: '#96aab9',
      text4: '#8095a5',
      accent: '#2f9bdc',
      accentHover: '#4aade8',
      accentFg: '#ffffff',
      accentText: '#7cc6f5',
      brand2: '#fcd34d',
      ok: '#3ecf8e',
      warn: '#fcd34d',
      err: '#f0616d',
      info: '#58a6ff',
      chart: ['#2f9bdc', '#fcd34d', '#3ecf8e', '#f0616d', '#a78bfa', '#38bdf8', '#f472b6', '#7f95a6'],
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
