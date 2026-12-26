<script setup lang="ts">
import { ref, computed, onMounted, h } from 'vue'
import { NTag, NTooltip, useMessage } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { fetchSummary, fetchRecords, fetchDaily, fetchUsageModels, type UsageSummary, type UsageRecord, type UsageDayStat } from '@/api/usage'
import { formatCompact, formatDuration, formatInt, formatPercent, formatSpeed, formatTime, localISO } from '@/utils/format'
import { bucketLabel } from '@/utils/bill'
import { currentMonthRange } from '@/utils/range'
import StatCard from '@/components/StatCard.vue'
import AppIcon from '@/components/AppIcon.vue'
import BarChart from '@/components/BarChart.vue'
import DonutChart from '@/components/DonutChart.vue'
import EmptyState from '@/components/EmptyState.vue'
import PageHeader from '@/components/PageHeader.vue'
import { errText } from '@/utils/errText'

const groupBy = ref('model')
const message = useMessage()
const summaries = ref<UsageSummary[]>([])
const records = ref<UsageRecord[]>([])
const daily = ref<UsageDayStat[]>([])
const trendDays = ref(14)
const total = ref(0)
const page = ref(1)
const pageSize = 20
// 汇总时间范围（仅影响汇总统计，明细始终显示最新）：默认本月 1 号至今，
// 清空选择即回到全部用量。快捷档与 Bills 页共用（utils/range.ts）
const range = ref<[number, number] | null>(currentMonthRange())
// 清空范围 = 查看全部用量，给一个一键回到本月的入口
const rangeShortcuts: Record<string, () => [number, number]> = { '本月': currentMonthRange }
// 统计维度：分段控件（按模型 / 按上游 / 按密钥）
const groupOptions = [
  { value: 'model', label: '按模型' },
  { value: 'upstream', label: '按上游' },
  { value: 'key', label: '按密钥' },
]

// 任意请求在途 → 刷新按钮转圈与表格 loading 指示共用一个状态
const pending = ref(0)
const loading = computed(() => pending.value > 0)
function track<T>(p: Promise<T>): Promise<T> {
  pending.value++
  return p.finally(() => {
    pending.value--
  })
}

const totals = computed(() =>
  summaries.value.reduce(
    (acc, s) => ({
      requests: acc.requests + s.request_count,
      tokens: acc.tokens + s.total_tokens,
      prompt: acc.prompt + s.prompt_tokens,
      completion: acc.completion + s.completion_tokens,
      ok: acc.ok + s.ok_count,
      error: acc.error + s.error_count,
    }),
    { requests: 0, tokens: 0, prompt: 0, completion: 0, ok: 0, error: 0 },
  ),
)

function rangeParams(): { from?: string; to?: string } {
  if (!range.value) return {}
  const from = new Date(range.value[0])
  from.setHours(0, 0, 0, 0)
  const to = new Date(range.value[1])
  to.setHours(23, 59, 59, 0)
  return { from: localISO(from), to: localISO(to) }
}

// 请求明细的模型筛选：选项来自 usage_records 里实际出现过的模型（去重）。
// 只作用于明细表——汇总/趋势/构成图维持自己的时间范围口径，不受影响。
const modelFilter = ref<string | null>(null)
const modelOptions = ref<{ label: string; value: string }[]>([])

async function loadRecords() {
  try {
    const r = await track(fetchRecords(page.value, pageSize, modelFilter.value ?? undefined))
    records.value = r.data
    total.value = r.total
  } catch (e) {
    message.error('加载用量数据失败：' + errText(e))
  }
}

// 切换模型筛选：回到第 1 页再查（筛选后的结果集变小，旧页码可能越界）
function onModelFilterChange(v: string | null) {
  modelFilter.value = v
  page.value = 1
  loadRecords()
}

async function load() {
  try {
    const { from, to } = rangeParams()
    summaries.value = await track(fetchSummary(groupBy.value, from, to))
  } catch (e) {
    message.error('加载用量数据失败：' + errText(e))
  }
  await loadRecords()
}

// 切换统计维度：汇总表与「构成 / 分布」图跟着换口径
function setGroupBy(value: string) {
  if (groupBy.value === value) return
  groupBy.value = value
  load()
}

// 切换时间范围：汇总、构成图与趋势图各自按自己的口径重取
function onRangeChange() {
  load()
  loadRangeExtras()
  selectRangeAsTrend()
}

// 模型筛选项单独加载：失败时下拉框少一些选项，明细列表本身不受影响
async function loadModels() {
  try {
    modelOptions.value = (await track(fetchUsageModels())).map((m) => ({ label: m, value: m }))
  } catch (e) {
    message.error('加载用量数据失败：' + errText(e))
  }
}

async function loadDaily(from?: string, to?: string, days?: number) {
  try {
    daily.value = await track(fetchDaily(days ?? trendDays.value, from, to))
  } catch (e) {
    message.error('加载用量数据失败：' + errText(e))
  }
}

// 趋势图的窗口档位（独立于汇总的时间范围）
function setTrendDays(days: number) {
  if (trendDays.value === days) return
  trendDays.value = days
  loadDaily()
}

// 选中日期范围（不超过窗口上限）时，趋势图对齐该范围；清除则回到近 N 天
function selectRangeAsTrend() {
  const { from, to } = rangeParams()
  if (!from || !to) {
    loadDaily()
    return
  }
  const days = Math.round((range.value![1] - range.value![0]) / 86400000) + 1
  if (days <= 90) loadDaily(from, to, days)
}

/* ---- 趋势图 ---- */
// 横轴标签走共享的 bucketLabel：直接取 "YYYY-MM-DD" 字符串前缀（d.day 是
// 服务端本地日），不走 new Date() 的浏览器时区换算——跨时区浏览器会把日期看偏一天
const trendLabels = computed(() => daily.value.map((d) => bucketLabel(d.day)))
const showPrompt = ref(true)
const showCompletion = ref(true)
// 系列色走图表令牌：输入/输出取 --chart-1 / --chart-2
const tokenSeries = computed(() => {
  const out = []
  if (showPrompt.value) out.push({ name: '输入 Token', color: 'var(--chart-1)', values: daily.value.map((d) => d.prompt_tokens) })
  if (showCompletion.value) out.push({ name: '输出 Token', color: 'var(--chart-2)', values: daily.value.map((d) => d.completion_tokens) })
  return out
})
// 图例：与上面同源，点一下切换对应系列的显示
const trendLegend = computed(() => [
  { key: 'prompt', label: '输入', color: 'var(--chart-1)', on: showPrompt.value },
  { key: 'completion', label: '输出', color: 'var(--chart-2)', on: showCompletion.value },
])
function toggleTrend(key: string) {
  if (key === 'prompt') showPrompt.value = !showPrompt.value
  else showCompletion.value = !showCompletion.value
}
// 请求量与成功率：成功/失败用语义色，成功率线用警告色
const reqSeries = computed(() => [
  { name: '成功', color: 'var(--ok)', values: daily.value.map((d) => d.ok_count) },
  { name: '失败', color: 'var(--err)', values: daily.value.map((d) => d.error_count) },
])
const rateLine = computed(() => ({
  name: '成功率',
  color: 'var(--warn)',
  values: daily.value.map((d) => (d.request_count > 0 ? (d.ok_count / d.request_count) * 100 : null)),
}))

/* ---- 分布图（跟随上方筛选维度与时间范围） ---- */
// 分布色板按系列顺序取图表令牌，超过 8 个循环
const PALETTE = [
  'var(--chart-1)', 'var(--chart-2)', 'var(--chart-3)', 'var(--chart-4)',
  'var(--chart-5)', 'var(--chart-6)', 'var(--chart-7)', 'var(--chart-8)',
]
const distTitle = computed(() => (groupBy.value === 'key' ? '密钥 Token 占比' : groupBy.value === 'upstream' ? '上游 Token 占比' : '模型 Token 占比'))
const distSlices = computed(() => {
  const sorted = [...summaries.value].sort((a, b) => b.total_tokens - a.total_tokens)
  const top = sorted.slice(0, 6)
  const rest = sorted.slice(6)
  // 同名 key（软删后重建）会产生相同 name，图例 key 用 ext_key_id 兜底唯一
  const slices = top.map((s, i) => ({
    id: s.ext_key_id != null ? `key-${s.ext_key_id}` : `grp-${s.group_key}`,
    name: s.group_key,
    value: s.total_tokens,
    color: PALETTE[i % PALETTE.length],
  }))
  if (rest.length) {
    slices.push({ id: '__rest__', name: `其他 ${rest.length} 项`, value: rest.reduce((a, s) => a + s.total_tokens, 0), color: 'var(--chart-8)' })
  }
  return slices
})
const compSlices = computed(() => {
  const uncached = Math.max(0, totals.value.prompt - cacheTokens.value.read)
  // 互斥口径：非缓存输入 + 输出 + 缓存读取；推理是输出的子集，不重复相加。
  // 中心合计保持 DonutChart 默认的分片之和，保证中心数值与图例、弧长占比一致。
  return [
    { name: '输入（非缓存）', value: uncached, color: 'var(--chart-1)' },
    { name: '输出', value: totals.value.completion, color: 'var(--chart-2)' },
    { name: '缓存读取', value: cacheTokens.value.read, color: 'var(--ok)' },
  ].filter((s) => s.value > 0)
})
const rateDomain = computed<[number, number]>(() => {
  const vals = daily.value.filter((d) => d.request_count > 0).map((d) => (d.ok_count / d.request_count) * 100)
  if (!vals.length) return [90, 100]
  const minV = Math.min(...vals)
  const lo = Math.max(0, Math.min(96, Math.floor(minV) - 1))
  return [lo, 100]
})
const cacheTokens = computed(() => {
  // 汇总接口不含缓存/推理字段，按当前范围从汇总无法得出 —— 见下方 loadRangeExtras
  return rangeExtras.value.cache
})
const reasoningTokens = computed(() => rangeExtras.value.reasoning)
const statusSlices = computed(() => [
  { name: '成功', value: totals.value.ok, color: 'var(--ok)' },
  { name: '失败', value: totals.value.error, color: 'var(--err)' },
].filter((s) => s.value > 0))

// 汇总接口不含缓存/推理 token，按当前范围从日聚合叠加得到
const rangeExtras = ref({ cache: { read: 0 }, reasoning: 0 })
async function loadRangeExtras() {
  try {
    const { from, to } = rangeParams()
    const all = await track(fetchDaily(90, from, to))
    rangeExtras.value = {
      cache: { read: all.reduce((a, d) => a + d.cache_read_tokens, 0) },
      reasoning: all.reduce((a, d) => a + d.reasoning_tokens, 0),
    }
  } catch (e) {
    message.error('加载用量数据失败：' + errText(e))
  }
}

function loadAll() {
  load()
  loadDaily()
  loadRangeExtras()
  loadModels()
}

const summaryColumns = computed<DataTableColumns<UsageSummary>>(() => [
  {
    title: groupBy.value === 'key' ? '密钥' : groupBy.value === 'upstream' ? '上游' : '模型',
    key: 'group_key',
    minWidth: 170,
    ellipsis: { tooltip: true },
    render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); font-weight: 600; color: var(--text-1)' }, [
      row.group_key,
      row.ext_key_id != null ? h('span', { style: 'color: var(--text-4); font-weight: 400' }, ' #' + row.ext_key_id) : null,
    ]),
  },
  { title: '请求数', key: 'request_count', width: 96, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, formatInt(row.request_count)) },
  { title: '总 Token', key: 'total_tokens', width: 126, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'color: var(--accent-text); font-weight: 600' }, formatInt(row.total_tokens)) },
  { title: '输入 Token', key: 'prompt_tokens', width: 122, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, formatInt(row.prompt_tokens)) },
  { title: '输出 Token', key: 'completion_tokens', width: 122, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, formatInt(row.completion_tokens)) },
  {
    title: '成功 / 失败',
    key: 'ok_count',
    width: 156,
    align: 'right',
    render: (row) => h('span', { class: 'mono num-nw' }, [
      h('span', { style: 'color: var(--ok)' }, formatInt(row.ok_count)),
      h('span', { style: 'color: var(--text-4); margin: 0 4px' }, '/'),
      h('span', { style: row.error_count > 0 ? 'color: var(--err)' : 'color: var(--text-4)' }, formatInt(row.error_count)),
    ]),
  },
  { title: '成功率', key: 'rate', width: 92, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, formatPercent(row.ok_count, row.request_count)) },
  { title: '平均 Token/s', key: 'avg_tokens_per_sec', width: 118, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: row.avg_tokens_per_sec > 0 ? 'color: var(--accent-text)' : 'color: var(--text-4)' }, row.avg_tokens_per_sec > 0 ? row.avg_tokens_per_sec.toFixed(1) : '—') },
])

function renderFailureDetails(row: UsageRecord) {
  // 旧记录没有这两个字段；0 / 空串分别表示无 HTTP 状态码、无报文。
  const errorCode = row.error_code ?? 0
  const errorBody = row.error_body ?? ''
  const hasCode = errorCode > 0
  const hasBody = errorBody.trim().length > 0
  return h('div', {
    class: 'usage-error-details',
    // 浮层 teleport 到 body，样式直接挂在内容上，避免 scoped 样式失效。
    style: 'max-width: min(520px, calc(100vw - 32px)); max-height: min(360px, calc(100vh - 32px)); overflow-y: auto; overflow-x: hidden; overscroll-behavior: contain; color: var(--text-2); line-height: 1.6',
  }, [
    hasCode ? h('div', { class: 'usage-error-code', style: 'margin-bottom: 6px; font-weight: 600; color: var(--text-1)' }, `状态码：${errorCode}`) : null,
    hasBody ? h('div', { class: 'usage-error-body', style: 'white-space: pre-wrap; overflow-wrap: anywhere; word-break: break-word' }, errorBody) : null,
    !hasCode && !hasBody ? h('span', { style: 'color: var(--text-3)' }, '暂无失败详情') : null,
  ])
}

const recordColumns: DataTableColumns<UsageRecord> = [
  { title: '时间', key: 'created_at', width: 156, render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); color: var(--text-3)' }, formatTime(row.created_at)) },
  { title: '上游', key: 'upstream_name', width: 118, ellipsis: { tooltip: true }, render: (row) => h('span', { class: 'num-nw', style: 'font-size: var(--t-sm)' }, row.upstream_name) },
  { title: '模型', key: 'model', minWidth: 136, ellipsis: { tooltip: true }, render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); color: var(--text-1)' }, row.model) },
  { title: '格式转换', key: 'in_format', width: 154, render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: 12px; color: var(--text-3)', title: row.in_format + ' → ' + row.up_format }, row.in_format + ' → ' + row.up_format) },
  { title: '输入', key: 'prompt_tokens', width: 86, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm)' }, formatInt(row.prompt_tokens)) },
  { title: '输出', key: 'completion_tokens', width: 82, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm)' }, formatInt(row.completion_tokens)) },
  { title: 'Token/s', key: 'speed', width: 80, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: row.duration_ms > 0 && row.completion_tokens > 0 ? 'color: var(--accent-text); font-weight: 600; font-size: var(--t-sm)' : 'color: var(--text-4)' }, formatSpeed(row.completion_tokens, row.duration_ms)) },
  {
    title: () => h(NTooltip, null, {
      trigger: () => h('span', '首字时间'),
      default: () => h('div', { style: 'max-width: 260px; white-space: normal; line-height: 1.5' }, '发起上游请求到模型开始输出的耗时：流式取首个输出 token 到达，非流式与整次请求耗时一致；未记录时显示 —'),
    }),
    key: 'first_token_ms',
    width: 96,
    align: 'right',
    render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); color: ' + ((row.first_token_ms ?? 0) > 0 ? 'var(--text-2)' : 'var(--text-4)') }, formatDuration(row.first_token_ms ?? 0)),
  },
  { title: '缓存命中', key: 'cache_read_tokens', width: 92, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); color: ' + (row.cache_read_tokens > 0 ? 'var(--ok)' : 'var(--text-4)') }, row.cache_read_tokens > 0 ? formatInt(row.cache_read_tokens) : '—') },
  {
    title: '状态',
    key: 'status',
    width: 136,
    render: (row) => {
      const ok = row.status === 'ok'
      const tag = h(NTag, { size: 'small', bordered: false, type: ok ? 'success' : 'error' }, { default: () => (ok ? '成功' : '失败') })
      return h('div', { style: 'display: flex; gap: 4px; align-items: center; white-space: nowrap' }, [
        ok ? tag : h(NTooltip, { trigger: 'hover' }, { trigger: () => tag, default: () => renderFailureDetails(row) }),
        row.stream ? h(NTag, { size: 'tiny', bordered: false, quaternary: true, type: 'info' }, { default: () => '流式' }) : null,
      ])
    },
  },
]

onMounted(loadAll)
</script>

<template>
  <div>
    <PageHeader crumb="观测 / 用量统计" title="用量统计" description="按模型、上游或密钥拆解请求量与 Token 消耗">
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="loadAll">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
      </template>
    </PageHeader>

    <div class="stat-grid">
      <StatCard label="总请求数" :value="formatCompact(totals.requests)" icon="chart" />
      <StatCard label="总 Token" :value="formatCompact(totals.tokens)" :sub="`输入 ${formatCompact(totals.prompt)} · 输出 ${formatCompact(totals.completion)}`" icon="bolt" />
      <StatCard label="成功率" :value="formatPercent(totals.ok, totals.requests)" :sub="`成功 ${formatInt(totals.ok)} 次`" icon="check" />
      <StatCard label="失败请求" :value="formatInt(totals.error)" sub="按当前筛选范围统计" icon="alert" />
    </div>

    <div class="chart-grid">
      <n-card class="panel chart-card">
        <template #header>Token 趋势</template>
        <template #header-extra>
          <div class="seg">
            <button
              v-for="d in [7, 14, 30]"
              :key="d"
              type="button"
              :class="{ on: trendDays === d }"
              @click="setTrendDays(d)"
            >
              {{ d }} 天
            </button>
          </div>
        </template>
        <div class="legend-inline trend-legend">
          <button
            v-for="t in trendLegend"
            :key="t.key"
            type="button"
            class="legend-item"
            :class="{ off: !t.on }"
            :aria-pressed="t.on"
            @click="toggleTrend(t.key)"
          >
            <span class="legend-swatch" :style="{ background: t.color }"></span>{{ t.label }}
          </button>
        </div>
        <BarChart
          v-if="tokenSeries.length"
          :labels="trendLabels"
          :series="tokenSeries"
          mode="stacked"
          :format-value="formatCompact"
        />
        <EmptyState v-else-if="daily.length" title="已隐藏全部系列" hint="点击上方图例恢复" />
        <EmptyState v-else title="当前范围暂无数据" hint="换个时间范围再看看" />
      </n-card>

      <n-card title="请求量与成功率" class="panel chart-card">
        <BarChart
          :labels="trendLabels"
          :series="reqSeries"
          mode="grouped"
          :format-value="formatInt"
          :line="rateLine"
          :line-domain="rateDomain"
          :format-line="(n: number) => n.toFixed(0) + '%'"
        />
      </n-card>
    </div>

    <div class="chart-grid chart-grid-3">
      <n-card :title="distTitle" class="panel chart-card">
        <div v-if="distSlices.length" class="donut-row">
          <DonutChart :slices="distSlices" :size="168" center-label="总 Token" :format-value="formatCompact" />
          <ul class="donut-legend">
            <li v-for="s in distSlices" :key="s.id">
              <span class="legend-dot" :style="{ background: s.color }"></span>
              <span class="legend-name mono">{{ s.name }}</span>
              <span class="legend-val mono">{{ formatPercent(s.value, totals.tokens) }}</span>
            </li>
          </ul>
        </div>
        <EmptyState v-else title="当前范围暂无数据" hint="换个时间范围或统计维度再看看" />
      </n-card>

      <n-card title="Token 构成" class="panel chart-card">
        <div v-if="compSlices.length" class="donut-row">
          <DonutChart :slices="compSlices" :size="164" center-label="合计" :format-value="formatCompact" />
          <div class="comp-right">
            <ul class="donut-legend">
              <li v-for="s in compSlices" :key="s.name">
                <span class="legend-dot" :style="{ background: s.color }"></span>
                <span class="legend-name">{{ s.name }}</span>
                <span class="legend-val mono">{{ formatCompact(s.value) }}</span>
              </li>
            </ul>
            <p v-if="reasoningTokens > 0" class="comp-note">推理 {{ formatCompact(reasoningTokens) }} 已含在输出内，不重复相加</p>
          </div>
        </div>
        <EmptyState v-else title="当前范围暂无数据" hint="换个时间范围再看看" />
      </n-card>

      <n-card title="请求结果" class="panel chart-card">
        <div v-if="statusSlices.length" class="donut-row">
          <DonutChart
            :slices="statusSlices"
            :size="168"
            :center-value="formatPercent(totals.ok, totals.requests)"
            center-label="成功率"
            :format-value="formatInt"
          />
          <ul class="donut-legend">
            <li v-for="s in statusSlices" :key="s.name">
              <span class="legend-dot" :style="{ background: s.color }"></span>
              <span class="legend-name">{{ s.name }}</span>
              <span class="legend-val mono">{{ formatInt(s.value) }} 次</span>
            </li>
          </ul>
        </div>
        <EmptyState v-else title="当前范围暂无请求" hint="换个时间范围再看看" />
      </n-card>
    </div>

    <div class="card-stack">
      <n-card title="用量汇总" class="panel">
        <template #header-extra>
          <div class="toolbar card-toolbar">
            <div class="seg">
              <button
                v-for="opt in groupOptions"
                :key="opt.value"
                type="button"
                :class="{ on: groupBy === opt.value }"
                @click="setGroupBy(opt.value)"
              >
                {{ opt.label }}
              </button>
            </div>
            <n-date-picker
              v-model:value="range"
              class="range-picker"
              type="daterange"
              size="small"
              clearable
              :is-date-disabled="(ts: number) => ts > Date.now()"
              :shortcuts="rangeShortcuts"
              @update:value="onRangeChange"
            />
          </div>
        </template>
        <n-data-table
          :bordered="false"
          :columns="summaryColumns"
          :data="summaries"
          :loading="loading"
          :scroll-x="990"
        >
          <template #empty>
            <EmptyState title="当前范围暂无汇总数据" hint="换个时间范围或统计维度再看看" />
          </template>
        </n-data-table>
      </n-card>

      <n-card title="请求明细" class="panel">
        <template #header-extra>
          <div class="toolbar card-toolbar">
            <n-select
              class="model-filter"
              :value="modelFilter"
              size="small"
              clearable
              filterable
              placeholder="按模型筛选"
              :options="modelOptions"
              :consistent-menu-width="false"
              @update:value="(v: string | null) => onModelFilterChange(v)"
            />
            <span class="toolbar-label">共 {{ formatInt(total) }} 条</span>
          </div>
        </template>
        <n-data-table
          :bordered="false"
          :columns="recordColumns"
          :data="records"
          :loading="loading"
          :scroll-x="1200"
          remote
          :pagination="{ page: page, pageSize, itemCount: total, onChange: (p: number) => { page = p; loadRecords() } }"
        >
          <template #empty>
            <EmptyState title="暂无请求记录" hint="换个模型筛选条件再看看" />
          </template>
        </n-data-table>
      </n-card>
    </div>
  </div>
</template>

<style scoped>
/* 页头与栅格在窄屏换行 */
.page-header {
  flex-wrap: wrap;
}
:deep(.n-card-header) {
  flex-wrap: wrap;
  row-gap: var(--s2);
}
/* 卡片头部里的筛选条用共享 .toolbar，卡片内不需要它的下边距 */
.card-toolbar {
  margin-bottom: 0;
  flex-wrap: nowrap;
  align-items: center;
  gap: var(--s2);
  white-space: nowrap;
}
.card-toolbar .toolbar-label {
  white-space: nowrap;
}
.chart-grid {
  margin-top: var(--s5);
  display: grid;
  grid-template-columns: minmax(0, 1.7fr) minmax(0, 1fr);
  gap: var(--s3);
  align-items: stretch;
}
.chart-grid-3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
/* 全局 .panel + .panel 堆叠间距会命中栅格内的兄弟卡片，导致同行卡片错位；栅格内由 gap 统一控制 */
.chart-grid > .panel {
  margin-top: 0;
}
/* 汇总 / 明细两卡跟在栅格后面：间距由这一层统一给 */
.card-stack {
  margin-top: var(--s5);
}
/* 图例：复用共享的 .seg 分段控件 */
.trend-legend {
  margin-bottom: var(--s3);
}
.comp-right {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.comp-note {
  margin: 0;
  font-size: 11px;
  line-height: 1.5;
  color: var(--text-4);
}
.legend-dot {
  width: 8px;
  height: 8px;
  flex: none;
  border-radius: 2px;
}
.donut-row {
  display: flex;
  align-items: center;
  gap: var(--s4);
  min-height: 180px;
}
.donut-legend {
  list-style: none;
  margin: 0;
  padding: 0;
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--s2);
}
.donut-legend li {
  display: flex;
  align-items: center;
  gap: var(--s2);
  font-size: var(--t-sm);
}
.legend-name {
  color: var(--text-3);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
  min-width: 0;
}
.legend-val {
  color: var(--text-2);
  font-weight: 600;
  flex: none;
}
/* 筛选控件：容器换行，控件给最小宽度，窄屏时整行落到下一行 */
.range-picker {
  min-width: 240px;
  max-width: 100%;
}
.model-filter {
  min-width: 160px;
  max-width: 100%;
}
@media (max-width: 1100px) {
  .chart-grid,
  .chart-grid-3 {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 760px) {
  .donut-row {
    flex-direction: column;
    align-items: flex-start;
    gap: var(--s3);
  }
}
</style>
