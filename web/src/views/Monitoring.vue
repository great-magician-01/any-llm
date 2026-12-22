<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, ref } from 'vue'
import { NProgress, NTag, useMessage } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import {
  fetchMetrics,
  type CooldownMetric,
  type GatewayMetrics,
  type MetricsWindow,
  type UpstreamMetrics,
} from '@/api/metrics'
import AppIcon from '@/components/AppIcon.vue'
import BarChart from '@/components/BarChart.vue'
import EmptyState from '@/components/EmptyState.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatCard from '@/components/StatCard.vue'
import { errText } from '@/utils/errText'
import { formatCompact, formatInt, formatPercent, formatTime } from '@/utils/format'

const message = useMessage()
const windowSize = ref<MetricsWindow>('1h')
const loading = ref(false)
const metrics = ref<GatewayMetrics>({
  window: '1h', from: '', to: '', request_count: 0, ok_count: 0, error_count: 0,
  error_rate: 0, avg_duration_ms: 0, p50_duration_ms: 0, p95_duration_ms: 0,
  p99_duration_ms: 0, histogram: [], trend: [], upstreams: [], cooldowns: [],
})
// 统计窗口：分段控件
const windowOptions: { value: MetricsWindow; label: string }[] = [
  { value: '15m', label: '15 分钟' },
  { value: '1h', label: '1 小时' },
  { value: '6h', label: '6 小时' },
  { value: '24h', label: '24 小时' },
]
// 自动刷新开关：暂停后仍可手动刷新
const autoRefresh = ref(true)
// 最后一次成功取数的时间（HH:mm:ss）
const lastUpdated = ref('')
let sequence = 0
let timer: ReturnType<typeof setInterval> | undefined

function nowLabel(): string {
  const d = new Date()
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

async function load(silent = false) {
  const current = ++sequence
  // 只有手动 / 首次加载转圈：自动刷新不闪 loading
  if (!silent) loading.value = true
  try {
    const result = await fetchMetrics(windowSize.value)
    // 切换窗口或手动刷新时，较慢的旧响应不能覆盖较新的选择。
    if (current === sequence) {
      metrics.value = result
      lastUpdated.value = nowLabel()
    }
  } catch (e) {
    if (!silent) message.error('加载运行监控失败：' + errText(e))
  } finally {
    if (current === sequence) loading.value = false
  }
}

function changeWindow(value: MetricsWindow) {
  if (windowSize.value === value) return
  windowSize.value = value
  load()
}

onMounted(() => {
  load()
  timer = setInterval(() => {
    if (!autoRefresh.value) return
    if (!loading.value) load(true)
  }, 10000)
})
onUnmounted(() => {
  clearInterval(timer)
  sequence++
})

function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 10000) return `${(ms / 1000).toFixed(2)} s`
  if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`
  return `${(ms / 60000).toFixed(1)} min`
}

function trendLabel(iso: string): string {
  const d = new Date(iso)
  if (isNaN(d.getTime())) return iso
  const p = (n: number) => String(n).padStart(2, '0')
  const clock = `${p(d.getHours())}:${p(d.getMinutes())}`
  if (windowSize.value === '15m') return `${clock}:${p(d.getSeconds())}`
  if (windowSize.value === '24h') return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${clock}`
  return clock
}

const trendLabels = computed(() => metrics.value.trend.map((p) => trendLabel(p.start)))
// 请求量与错误率：成功/失败用语义色，错误率线用警告色
const requestSeries = computed(() => [
  {
    name: '成功', color: 'var(--ok)',
    values: metrics.value.trend.map((p) => p.request_count - p.error_count),
  },
  { name: '失败', color: 'var(--err)', values: metrics.value.trend.map((p) => p.error_count) },
])
const errorRateLine = computed(() => ({
  name: '错误率', color: 'var(--warn)',
  values: metrics.value.trend.map((p) => p.request_count > 0 ? (p.error_count / p.request_count) * 100 : null),
}))
// 错误率右轴自适应上限（5 的整数倍，最低 10%），避免 1~3% 在 0~100% 轴上贴地成平线
const errorLineDomain = computed<[number, number]>(() => {
  const vals = metrics.value.trend.map((p) => (p.request_count > 0 ? (p.error_count / p.request_count) * 100 : 0))
  const maxV = vals.length ? Math.max(...vals) : 0
  const hi = Math.max(10, Math.ceil((maxV * 1.35) / 5) * 5)
  return [0, hi]
})
const histogramSeries = computed(() => [{
  name: '调用次数', color: 'var(--chart-1)',
  values: metrics.value.histogram.map((b) => b.count),
}])
const histogramLabels = computed(() => metrics.value.histogram.map((b) => b.label))
const hasLatency = computed(() => metrics.value.histogram.some((b) => b.count > 0))

function concurrencyPercent(row: UpstreamMetrics): number {
  if (row.max_concurrent <= 0) return 0
  return Math.min(100, (row.in_flight / row.max_concurrent) * 100)
}

const upstreamColumns: DataTableColumns<UpstreamMetrics> = [
  {
    title: '上游', key: 'upstream_name', minWidth: 150,
    render: (row) => h('span', { style: 'font-weight: 600; color: var(--text-1)' }, row.upstream_name || `#${row.upstream_id}`),
  },
  { title: '调用量', key: 'request_count', width: 100, render: (row) => h('span', { class: 'mono' }, formatInt(row.request_count)) },
  {
    title: '错误率', key: 'error_rate', width: 118, align: 'right',
    render: (row) => {
      const rate = row.request_count > 0 ? row.error_count / row.request_count : 0
      const style = rate >= 0.05 ? 'color: var(--err); font-weight: 600' : rate >= 0.03 ? 'color: var(--warn); font-weight: 600' : row.error_count > 0 ? 'color: var(--text-2)' : 'color: var(--text-4)'
      return h('span', { class: 'mono num-nw', style }, [formatPercent(row.error_count, row.request_count), row.request_count ? ' (' + row.error_count + ')' : ''])
    },
  },
  { title: '平均耗时', key: 'avg_duration_ms', width: 110, render: (row) => h('span', { class: 'mono' }, row.request_count ? formatDuration(row.avg_duration_ms) : '—') },
  {
    title: 'P95', key: 'p95_duration_ms', width: 100,
    render: (row) => h('span', { class: 'mono', style: 'color: var(--accent-text)' }, row.request_count ? formatDuration(row.p95_duration_ms) : '—'),
  },
  {
    title: '当前并发', key: 'in_flight', width: 180,
    render: (row) => h('div', { style: 'min-width: 130px' }, [
      h('div', { style: 'display: flex; align-items: baseline; gap: 2px; font-size: var(--t-sm)' }, [
        h('span', { class: 'mono', style: 'font-weight: 600; color: var(--text-1)' }, String(row.in_flight)),
        h('span', { style: 'color: var(--text-3)' }, row.max_concurrent > 0 ? ` / ${row.max_concurrent}` : ' / 不限'),
        row.max_concurrent > 0 ? h('span', { style: 'margin-left: auto; color: var(--text-4); font-size: var(--t-xs)' }, `${Math.round((row.in_flight / row.max_concurrent) * 100)}%`) : null,
      ]),
      row.max_concurrent > 0 ? h(NProgress, {
        type: 'line',
        percentage: concurrencyPercent(row),
        status: row.in_flight >= row.max_concurrent ? 'error' : 'default',
        height: 4,
        showIndicator: false,
        borderRadius: '2px',
      }) : null,
    ]),
  },
  {
    title: '冷却状态', key: 'cooling_count', width: 115,
    render: (row) => h(NTag, {
      size: 'small', bordered: false, type: row.cooling_count > 0 ? 'warning' : 'success',
    }, { default: () => row.cooling_count > 0 ? `${row.cooling_count} 个候选` : '正常' }),
  },
]

const cooldownColumns: DataTableColumns<CooldownMetric> = [
  { title: '上游', key: 'upstream_name', minWidth: 150 },
  { title: '模型', key: 'model', minWidth: 220, render: (row) => h('span', { class: 'mono' }, row.model) },
  {
    title: '剩余时间', key: 'remaining_ms', width: 140,
    render: (row) => h('span', { class: 'mono', style: 'color: var(--warn); font-weight: 600' },
      row.remaining_ms < 1000 ? '< 1 秒' : `约 ${Math.ceil(row.remaining_ms / 1000)} 秒`),
  },
  { title: '冷却截止', key: 'until', width: 190, render: (row) => h('span', { class: 'mono' }, formatTime(row.until)) },
]
</script>

<template>
  <div>
    <PageHeader crumb="观测 / 运行监控" title="运行监控" description="请求、延迟与上游调度状态，每 10 秒自动刷新">
      <template #actions>
        <div class="monitoring-actions">
          <span class="muted">最后更新 <span class="mono">{{ lastUpdated || '—' }}</span></span>
          <div class="seg">
            <button
              v-for="w in windowOptions"
              :key="w.value"
              type="button"
              :class="{ on: windowSize === w.value }"
              @click="changeWindow(w.value)"
            >
              {{ w.label }}
            </button>
          </div>
          <div class="auto-refresh">
            <n-switch v-model:value="autoRefresh" size="small" aria-label="自动刷新" />
            <span class="muted">{{ autoRefresh ? '自动刷新' : '已暂停' }}</span>
          </div>
          <n-button quaternary circle :loading="loading" aria-label="刷新监控" title="刷新监控" @click="load()">
            <template #icon><AppIcon name="refresh" :size="16" /></template>
          </n-button>
        </div>
      </template>
    </PageHeader>

    <div class="stat-grid">
      <StatCard label="调用量" :value="formatCompact(metrics.request_count)" :sub="`成功 ${formatInt(metrics.ok_count)} 次`" icon="chart" />
      <StatCard label="错误率" :value="formatPercent(metrics.error_count, metrics.request_count)" :sub="`失败 ${formatInt(metrics.error_count)} 次`" icon="alert" />
      <StatCard label="平均延迟" :value="metrics.request_count ? formatDuration(metrics.avg_duration_ms) : '—'" sub="按全部上游调用计算" icon="pulse" />
      <StatCard label="P95 延迟" :value="metrics.request_count ? formatDuration(metrics.p95_duration_ms) : '—'" :sub="metrics.request_count ? `P50 ${formatDuration(metrics.p50_duration_ms)} · P99 ${formatDuration(metrics.p99_duration_ms)}` : '当前窗口暂无样本'" icon="bolt" />
    </div>

    <div class="chart-grid">
      <n-card title="请求量与错误率" class="panel chart-card">
        <BarChart
          :labels="trendLabels"
          :series="requestSeries"
          mode="stacked"
          :format-value="formatInt"
          :line="errorRateLine"
          :line-domain="errorLineDomain"
          :format-line="(n: number) => n.toFixed(0) + '%'"
        />
      </n-card>
      <n-card title="延迟分布" class="panel chart-card">
        <BarChart
          v-if="hasLatency"
          :labels="histogramLabels"
          :series="histogramSeries"
          mode="grouped"
          :format-value="formatInt"
        />
        <EmptyState v-else title="当前窗口暂无延迟样本" hint="换个统计窗口再看看" />
      </n-card>
    </div>

    <div class="card-stack">
      <n-card title="上游运行状态" class="panel">
        <template #header-extra>
          <span class="muted">并发为实时占用；请求与延迟按当前窗口统计</span>
        </template>
        <n-data-table
          :bordered="false"
          :columns="upstreamColumns"
          :data="metrics.upstreams"
          :loading="loading"
          :scroll-x="880"
        >
          <template #empty>
            <EmptyState title="当前窗口暂无上游调用" hint="换个统计窗口再看看" />
          </template>
        </n-data-table>
      </n-card>

      <n-card title="故障冷却候选" class="panel">
        <template #header-extra>
          <n-tag size="small" :bordered="false" :type="metrics.cooldowns.length ? 'warning' : 'success'">
            {{ metrics.cooldowns.length ? `${metrics.cooldowns.length} 个冷却中` : '全部正常' }}
          </n-tag>
        </template>
        <n-data-table
          :bordered="false"
          :columns="cooldownColumns"
          :data="metrics.cooldowns"
          :loading="loading"
          :scroll-x="700"
        >
          <template #empty>
            <EmptyState title="当前没有处于冷却状态的上游候选" />
          </template>
        </n-data-table>
      </n-card>
    </div>

    <details class="note-fold metrics-note">
      <summary class="note-summary">
        <AppIcon name="info" :size="14" />
        <span>统计口径说明（点击展开）</span>
      </summary>
      <p class="note-body">
        历史指标按实际的上游调用尝试统计，别名故障转移的各次调用分别计入；流式耗时包含整个流。鉴权失败、无可用路由、并发全满和冷却跳过未发起上游调用，不计入历史请求量。并发与冷却是当前进程的内存状态，重启后清零。
      </p>
    </details>
  </div>
</template>

<style scoped>
/* 页头与操作区在窄屏换行 */
.page-header {
  flex-wrap: wrap;
}
:deep(.n-card-header) {
  flex-wrap: wrap;
  row-gap: var(--s2);
}
.monitoring-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--s3);
}
.auto-refresh {
  display: inline-flex;
  align-items: center;
  gap: var(--s2);
}
.chart-grid {
  margin-top: var(--s5);
  display: grid;
  grid-template-columns: minmax(0, 1.7fr) minmax(0, 1fr);
  gap: var(--s3);
  align-items: stretch;
}
/* 全局 .panel + .panel 堆叠间距会命中栅格内的兄弟卡片，导致同行卡片错位；栅格内由 gap 统一控制 */
.chart-grid > .panel {
  margin-top: 0;
}
/* 两张表跟在栅格后面：间距由这一层统一给 */
.card-stack {
  margin-top: var(--s5);
}
/* 底部说明：压低密度，别抢图表的注意力 */
.metrics-note {
  margin-top: var(--s5);
}
@media (max-width: 1100px) {
  .chart-grid {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 760px) {
  .monitoring-actions {
    gap: var(--s2);
  }
}
</style>
