<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, ref } from 'vue'
import { NTag, useMessage } from 'naive-ui'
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
let sequence = 0
let timer: ReturnType<typeof setInterval> | undefined

async function load(silent = false) {
  const current = ++sequence
  if (!silent) loading.value = true
  try {
    const result = await fetchMetrics(windowSize.value)
    // 切换窗口或手动刷新时，较慢的旧响应不能覆盖较新的选择。
    if (current === sequence) metrics.value = result
  } catch (e) {
    if (!silent) message.error('加载运行监控失败：' + errText(e))
  } finally {
    if (current === sequence) loading.value = false
  }
}

function changeWindow(value: MetricsWindow) {
  windowSize.value = value
  load()
}

onMounted(() => {
  load()
  timer = setInterval(() => {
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
const requestSeries = computed(() => [
  {
    name: '成功', color: '#34d399',
    values: metrics.value.trend.map((p) => p.request_count - p.error_count),
  },
  { name: '失败', color: '#fb7185', values: metrics.value.trend.map((p) => p.error_count) },
])
const errorRateLine = computed(() => ({
  name: '错误率', color: '#fbbf24',
  values: metrics.value.trend.map((p) => p.request_count > 0 ? (p.error_count / p.request_count) * 100 : null),
}))
const histogramSeries = computed(() => [{
  name: '调用次数', color: 'var(--brand)',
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
    render: (row) => h('span', { style: 'font-weight: 600' }, row.upstream_name || `#${row.upstream_id}`),
  },
  { title: '调用量', key: 'request_count', width: 100, render: (row) => h('span', { class: 'mono' }, formatInt(row.request_count)) },
  {
    title: '错误率', key: 'error_rate', width: 110,
    render: (row) => h('span', {
      class: 'mono', style: row.error_count > 0 ? 'color: #fb7185; font-weight: 600' : '',
    }, [formatPercent(row.error_count, row.request_count), row.request_count ? ` (${row.error_count})` : '']),
  },
  { title: '平均耗时', key: 'avg_duration_ms', width: 110, render: (row) => h('span', { class: 'mono' }, row.request_count ? formatDuration(row.avg_duration_ms) : '—') },
  {
    title: 'P95', key: 'p95_duration_ms', width: 100,
    render: (row) => h('span', { class: 'mono', style: 'color: var(--brand-hover)' }, row.request_count ? formatDuration(row.p95_duration_ms) : '—'),
  },
  {
    title: '当前并发', key: 'in_flight', width: 180,
    render: (row) => h('div', { class: 'concurrency-cell' }, [
      h('div', { class: 'concurrency-label' }, [
        h('span', { class: 'mono', style: 'font-weight: 600' }, String(row.in_flight)),
        h('span', { class: 'concurrency-limit' }, row.max_concurrent > 0 ? ` / ${row.max_concurrent}` : ' / 不限'),
        row.max_concurrent > 0 ? h('span', { class: 'concurrency-percent' }, `${Math.round((row.in_flight / row.max_concurrent) * 100)}%`) : null,
      ]),
      row.max_concurrent > 0 ? h('div', { class: 'concurrency-track' }, [
        h('div', {
          class: 'concurrency-fill',
          style: `width: ${concurrencyPercent(row)}%; background: ${row.in_flight >= row.max_concurrent ? '#fb7185' : 'var(--brand)'}`,
        }),
      ]) : null,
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
    render: (row) => h('span', { class: 'mono', style: 'color: #fbbf24; font-weight: 600' },
      row.remaining_ms < 1000 ? '< 1 秒' : `约 ${Math.ceil(row.remaining_ms / 1000)} 秒`),
  },
  { title: '冷却截止', key: 'until', width: 190, render: (row) => h('span', { class: 'mono' }, formatTime(row.until)) },
]
</script>

<template>
  <div>
    <header class="page-header">
      <div>
        <h1>运行监控</h1>
        <p>请求、延迟与上游调度状态，每 10 秒自动刷新</p>
      </div>
      <div class="page-header-side monitoring-actions">
        <n-radio-group :value="windowSize" size="small" @update:value="changeWindow">
          <n-radio-button value="15m">15 分钟</n-radio-button>
          <n-radio-button value="1h">1 小时</n-radio-button>
          <n-radio-button value="6h">6 小时</n-radio-button>
          <n-radio-button value="24h">24 小时</n-radio-button>
        </n-radio-group>
        <n-button quaternary circle :loading="loading" aria-label="刷新监控" @click="load()">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
      </div>
    </header>

    <div class="stat-grid">
      <StatCard label="调用量" :value="formatCompact(metrics.request_count)" :sub="`成功 ${formatInt(metrics.ok_count)} 次`" icon="chart" accent="blue" />
      <StatCard label="错误率" :value="formatPercent(metrics.error_count, metrics.request_count)" :sub="`失败 ${formatInt(metrics.error_count)} 次`" icon="alert" :accent="metrics.error_count > 0 ? 'amber' : 'green'" />
      <StatCard label="平均延迟" :value="metrics.request_count ? formatDuration(metrics.avg_duration_ms) : '—'" sub="按全部上游调用计算" icon="pulse" accent="cyan" />
      <StatCard label="P95 延迟" :value="metrics.request_count ? formatDuration(metrics.p95_duration_ms) : '—'" :sub="metrics.request_count ? `P50 ${formatDuration(metrics.p50_duration_ms)} · P99 ${formatDuration(metrics.p99_duration_ms)}` : '当前窗口暂无样本'" icon="bolt" accent="violet" />
    </div>

    <div class="chart-grid">
      <n-card title="请求量与错误率" class="panel chart-card">
        <BarChart
          :labels="trendLabels"
          :series="requestSeries"
          mode="grouped"
          :format-value="formatInt"
          :line="errorRateLine"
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
        <div v-else class="empty-hint">当前窗口暂无延迟样本</div>
      </n-card>
    </div>

    <n-card title="上游运行状态" class="panel">
      <template #header-extra>
        <span class="panel-note">并发为实时占用；请求与延迟按当前窗口统计</span>
      </template>
      <n-data-table :bordered="false" :columns="upstreamColumns" :data="metrics.upstreams" :scroll-x="1010" />
    </n-card>

    <n-card title="故障冷却候选" class="panel cooldown-panel">
      <template #header-extra>
        <n-tag size="small" :bordered="false" :type="metrics.cooldowns.length ? 'warning' : 'success'">
          {{ metrics.cooldowns.length ? `${metrics.cooldowns.length} 个冷却中` : '全部正常' }}
        </n-tag>
      </template>
      <n-data-table
        v-if="metrics.cooldowns.length"
        :bordered="false"
        :columns="cooldownColumns"
        :data="metrics.cooldowns"
        :scroll-x="760"
      />
      <div v-else class="empty-hint">当前没有处于冷却状态的上游候选</div>
    </n-card>

    <n-alert type="info" :bordered="false" class="metrics-note">
      历史指标按实际的上游调用尝试统计，别名故障转移的各次调用分别计入；流式耗时包含整个流。鉴权失败、无可用路由、并发全满和冷却跳过未发起上游调用，不计入历史请求量。并发与冷却是当前进程的内存状态，重启后清零。
    </n-alert>
  </div>
</template>

<style scoped>
.monitoring-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}
.chart-grid {
  margin-top: 20px;
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
  gap: 20px;
}
.chart-grid > .panel {
  margin-top: 0;
}
.chart-grid + .panel,
.cooldown-panel {
  margin-top: 20px;
}
.panel-note {
  color: var(--text-4);
  font-size: 12px;
}
.empty-hint {
  min-height: 240px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--text-4);
  font-size: 13px;
}
.concurrency-cell {
  min-width: 130px;
}
.concurrency-label {
  display: flex;
  align-items: baseline;
  gap: 2px;
  font-size: 12px;
}
.concurrency-limit {
  color: var(--text-3);
}
.concurrency-percent {
  margin-left: auto;
  color: var(--text-4);
  font-size: 11px;
}
.concurrency-track {
  height: 5px;
  margin-top: 7px;
  border-radius: 999px;
  background: var(--overlay-1);
  overflow: hidden;
}
.concurrency-fill {
  height: 100%;
  min-width: 0;
  border-radius: inherit;
  transition: width 0.25s ease;
}
.cooldown-panel .empty-hint {
  min-height: 100px;
}
.metrics-note {
  margin-top: 20px;
  line-height: 1.7;
}
@media (max-width: 1100px) {
  .chart-grid {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 760px) {
  .monitoring-actions {
    align-items: flex-end;
    flex-direction: column;
  }
  .panel-note {
    display: none;
  }
}
</style>
