<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { useMessage } from 'naive-ui'
import { fetchUsageOverview, type UsageOverviewModel, type UsageOverviewTotals, type UsageDayStat } from '@/api/usage'
import { listUpstreams, type Upstream, type UsageTotals } from '@/api/upstreams'
import { listKeys } from '@/api/keys'
import { listLatestBalances, type BalanceSnapshot } from '@/api/balances'
import { fetchMetrics, type GatewayMetrics } from '@/api/metrics'
import { errText } from '@/utils/errText'
import { formatCompact, formatInt, formatPercent } from '@/utils/format'
import { bucketLabel } from '@/utils/bill'
import { isExpired } from '@/utils/upstreamStatus'
import { useClipboard } from '@/composables/useClipboard'
import PageHeader from '@/components/PageHeader.vue'
import StatCard from '@/components/StatCard.vue'
import AppIcon from '@/components/AppIcon.vue'
import EmptyState from '@/components/EmptyState.vue'
import BarChart from '@/components/BarChart.vue'
import UsageCalendar from '@/components/UsageCalendar.vue'
import UpstreamUsagePanel from '@/components/UpstreamUsagePanel.vue'
import BalanceBoard from '@/components/BalanceBoard.vue'

const router = useRouter()
const message = useMessage()
const { copyText } = useClipboard()

const loading = ref(false)
const today = ref({ requests: 0, tokens: 0, ok: 0, error: 0 })
const month = ref({ requests: 0, tokens: 0 })
const allTime = ref({ requests: 0, tokens: 0 })
const topModels = ref<UsageOverviewModel[]>([])
const daily = ref<UsageDayStat[]>([])
const upstreamRows = ref<Upstream[]>([])
const usageByUpstream = ref<Record<number, UsageTotals>>({})
const balancesByUpstream = ref<Record<number, BalanceSnapshot>>({})
const modelCount = ref(0)
const enabledKeyCount = ref(0)
const keyCount = ref(0)
const upstreamCount = ref(0)
const metrics = ref<GatewayMetrics | null>(null)

// 趋势窗口在已拉取的 daily 里切片，不额外请求 /usage/daily
const trendDays = ref<7 | 14>(14)
const trendSlice = computed(() => daily.value.slice(-trendDays.value))
const trendLabels = computed(() => trendSlice.value.map((d) => bucketLabel(d.day)))
const tokenSeries = computed(() => [
  { name: '输入 Token', color: 'var(--chart-1)', values: trendSlice.value.map((d) => d.prompt_tokens || 0) },
  { name: '输出 Token', color: 'var(--chart-2)', values: trendSlice.value.map((d) => d.completion_tokens || 0) },
])

const tokenSpark = computed(() => daily.value.slice(-14).map((d) => d.total_tokens))
// 本月 Token 的迷你趋势只看当前自然月的日桶（overview.daily 是近 370 天零填充窗口，
// 不能直接复用「近 14 天」素材）
const monthSpark = computed(() => {
  const now = new Date()
  return daily.value
    .filter((d) => {
      const day = new Date(d.day)
      return !Number.isNaN(day.getTime()) && day.getFullYear() === now.getFullYear() && day.getMonth() === now.getMonth()
    })
    .map((d) => d.total_tokens)
})
const inFlightTotal = computed(() =>
  metrics.value ? metrics.value.upstreams.reduce((sum, u) => sum + u.in_flight, 0) : 0,
)
// 实时并发上限：只统计网关实际会调度的上游（启用且未过期，与「可用上游」同口径）；
// max_concurrent === 0 表示不限，任一这样的上游存在时整体即不限。
const concurrencyLimit = computed(() => {
  const active = upstreamRows.value.filter((u) => u.enabled && !isExpired(u))
  if (active.length === 0) return '0'
  if (active.some((u) => !(u.max_concurrent > 0))) return '不限'
  return formatInt(active.reduce((sum, u) => sum + u.max_concurrent, 0))
})
// overview.daily 是固定 370 天的零填充窗口，长度恒 > 0；趋势图空态必须看是否真有调用
const hasDailyUsage = computed(() => daily.value.some((d) => d.total_tokens > 0 || d.request_count > 0))
function formatDurationMs(ms: number): string {
  if (ms < 1000) return Math.round(ms) + ' ms'
  return (ms / 1000).toFixed(2) + ' s'
}

function cardTotals(t: UsageOverviewTotals) {
  return { requests: t.request_count, tokens: t.total_tokens, ok: t.ok_count, error: t.error_count }
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const [overview, ups, ks, snaps, m] = await Promise.all([
      fetchUsageOverview(),
      listUpstreams(),
      listKeys(),
      // 余额快照接口失败不阻塞概览其余数据
      listLatestBalances().catch(() => [] as BalanceSnapshot[]),
      // 实时指标（并发 / P95）失败时降级为占位，不影响主数据
      fetchMetrics('1h').catch(() => null),
    ])
    today.value = cardTotals(overview.today)
    month.value = cardTotals(overview.month)
    allTime.value = cardTotals(overview.all_time)
    topModels.value = overview.models
    daily.value = overview.daily
    upstreamRows.value = ups
    upstreamCount.value = ups.filter((u) => u.enabled && !isExpired(u)).length
    modelCount.value = ups.reduce((n, u) => n + (u.model_count ?? 0), 0)
    keyCount.value = ks.length
    enabledKeyCount.value = ks.filter((k) => k.enabled).length
    const uMap: Record<number, UsageTotals> = {}
    ups.forEach((u) => {
      if (u.id != null) uMap[u.id] = { daily_tokens: 0, monthly_tokens: 0 }
    })
    overview.upstream_totals.forEach((u) => {
      uMap[u.upstream_id] = { daily_tokens: u.daily_tokens, monthly_tokens: u.monthly_tokens }
    })
    usageByUpstream.value = uMap
    const bMap: Record<number, BalanceSnapshot> = {}
    for (const s of snaps) bMap[s.upstream_id] = s
    balancesByUpstream.value = bMap
    metrics.value = m
  } catch (e) {
    if (!silent) message.error('加载概览失败：' + errText(e))
  } finally {
    loading.value = false
  }
}

const todayRate = computed(() => formatPercent(today.value.ok, today.value.requests))
const maxModelTokens = computed(() => topModels.value[0]?.total_tokens || 1)
const sumTopTokens = computed(() => topModels.value.reduce((s, m) => s + m.total_tokens, 0))

const origin = computed(() => window.location.origin)
async function copyBaseUrl(evt?: MouseEvent) {
  const text = origin.value + '/v1'
  // 走共享的 useClipboard：HTTP 非 localhost 部署下必须退回 execCommand
  await copyText(text, evt, {
    success: '已复制：' + text,
    fail: '复制失败，请手动复制：' + text,
  })
}
async function copyRoot(evt?: MouseEvent) {
  const text = origin.value
  await copyText(text, evt, { success: '已复制：' + text, fail: '复制失败，请手动复制：' + text })
}

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  load()
  timer = setInterval(() => load(true), 30000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <div>
    <PageHeader crumb="网关 / 概览" title="概览" description="网关运行与配额状态一览，每 30 秒自动刷新">
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="load()">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
        <n-button secondary @click="copyBaseUrl($event)">
          <template #icon><AppIcon name="copy" :size="14" /></template>
          复制 Base URL
        </n-button>
        <n-button type="primary" @click="router.push('/keys')">
          <template #icon><AppIcon name="key" :size="14" /></template>
          签发密钥
        </n-button>
      </template>
    </PageHeader>

    <div class="stat-grid">
      <StatCard
        label="今日 Token"
        :value="formatCompact(today.tokens)"
        :sub="'今日请求 ' + formatInt(today.requests) + ' 次'"
        icon="bolt"
        :spark="tokenSpark"
      />
      <StatCard
        label="本月 Token"
        :value="formatCompact(month.tokens)"
        :sub="'本月请求 ' + formatInt(month.requests) + ' 次'"
        icon="chart"
        :spark="monthSpark"
        spark-color="var(--chart-5)"
      />
      <StatCard
        label="今日成功率"
        :value="todayRate"
        :sub="today.requests ? '成功 ' + formatInt(today.ok) + ' · 失败 ' + formatInt(today.error) : '今日暂无请求'"
        icon="pulse"
      />
      <StatCard
        label="实时并发"
        :value="metrics ? formatInt(inFlightTotal) : '—'"
        :sub="metrics ? '上限 ' + concurrencyLimit + ' · P95 ' + formatDurationMs(metrics.p95_duration_ms) : '实时指标暂不可用 · 今日请求 ' + formatInt(today.requests)"
        icon="server"
        spark-color="var(--chart-6)"
      />
    </div>

    <div class="ep-strip">
      <div class="ep-item">
        <span class="chip">OpenAI</span>
        <code class="ep-url mono">{{ origin }}/v1</code>
        <n-button quaternary circle size="tiny" aria-label="复制 OpenAI 地址" title="复制 OpenAI base_url" @click="copyBaseUrl($event)">
          <template #icon><AppIcon name="copy" :size="13" /></template>
        </n-button>
      </div>
      <div class="ep-item">
        <span class="chip">Anthropic</span>
        <code class="ep-url mono">{{ origin }}</code>
        <n-button quaternary circle size="tiny" aria-label="复制 Anthropic 地址" title="复制 Anthropic base_url" @click="copyRoot($event)">
          <template #icon><AppIcon name="copy" :size="13" /></template>
        </n-button>
      </div>
      <div class="ep-summary">
        <span>可用上游 <b class="mono">{{ upstreamCount }}</b> / {{ upstreamRows.length }}</span>
        <span>模型 <b class="mono">{{ modelCount }}</b></span>
        <span>启用密钥 <b class="mono">{{ enabledKeyCount }}</b> / {{ keyCount }}</span>
        <span>累计 Token <b class="mono">{{ formatCompact(allTime.tokens) }}</b></span>
      </div>
    </div>

    <div class="dash-top-grid">
      <n-card title="Token 用量趋势" class="panel">
        <template #header-extra>
          <div class="trend-extra">
            <div class="legend-inline" aria-label="图例">
              <span class="legend-item"><i class="legend-swatch" style="background: var(--chart-1)"></i>输入</span>
              <span class="legend-item"><i class="legend-swatch" style="background: var(--chart-2)"></i>输出</span>
            </div>
            <div class="seg">
              <button :class="{ on: trendDays === 7 }" @click="trendDays = 7">7 天</button>
              <button :class="{ on: trendDays === 14 }" @click="trendDays = 14">14 天</button>
            </div>
          </div>
        </template>
        <BarChart
          v-if="hasDailyUsage"
          :labels="trendLabels"
          :series="tokenSeries"
          mode="stacked"
          :height="268"
          :format-value="formatCompact"
        />
        <EmptyState v-else title="暂无每日趋势数据" hint="产生调用后会在这里展示 Token 趋势" />
      </n-card>

      <BalanceBoard :upstreams="upstreamRows" :snapshots="balancesByUpstream" to="/upstreams" />
    </div>

    <div class="dash-mid-grid">
      <n-card title="本月模型用量 Top" class="panel">
        <template #header-extra>
          <n-button text type="primary" size="small" @click="router.push('/usage')">
            完整统计 →
          </n-button>
        </template>
        <EmptyState v-if="topModels.length === 0" title="本月暂无用量数据" />
        <div v-else class="rank-list">
          <div v-for="(m, i) in topModels" :key="m.group_key" class="rank-item">
            <span class="rank-no mono" :class="{ top: i < 3 }">{{ i + 1 }}</span>
            <span class="rank-name mono" :title="m.group_key">{{ m.group_key }}</span>
            <span class="rank-bar">
              <i
                class="rank-bar-fill"
                :style="{ width: Math.max(2, (m.total_tokens / maxModelTokens) * 100) + '%' }"
              ></i>
            </span>
            <span class="rank-share mono">{{ formatPercent(m.total_tokens, sumTopTokens) }}</span>
            <span class="rank-val mono">{{ formatCompact(m.total_tokens) }}</span>
            <span class="rank-meta">请求 {{ formatInt(m.request_count) }} · 成功率 {{ formatPercent(m.ok_count, m.request_count) }}</span>
          </div>
        </div>
      </n-card>

      <UpstreamUsagePanel :upstreams="upstreamRows" :usage="usageByUpstream" />
    </div>

    <UsageCalendar :stats="daily" />
  </div>
</template>

<style scoped>
.stat-grid {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
@media (max-width: 1180px) {
  .stat-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 560px) {
  .stat-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--s2);
  }
}

.ep-strip {
  margin-top: var(--s4);
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--s3) var(--s5);
  padding: 10px 16px;
  border: 1px solid var(--border);
  border-radius: var(--r-lg);
  background: var(--bg-elevated);
  box-shadow: var(--card-shadow);
}
.ep-item {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.ep-url {
  font-size: var(--t-sm);
  color: var(--text-1);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 320px;
}
.ep-summary {
  margin-left: auto;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 16px;
  font-size: var(--t-sm);
  color: var(--text-3);
}
.ep-summary b {
  color: var(--text-1);
  font-weight: 600;
}

.dash-top-grid {
  margin-top: var(--s4);
  display: grid;
  grid-template-columns: minmax(0, 1.75fr) minmax(0, 1fr);
  gap: var(--s4);
  align-items: stretch;
}
.dash-mid-grid {
  margin-top: var(--s4);
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--s4);
  align-items: stretch;
}
/* 全局 .panel + .panel 的纵向间距只适用于直接堆叠的卡片；网格里第二列同为 .panel，
   不清掉会把右列整体压下去 20px（两列顶部不再对齐） */
.dash-top-grid > .panel + .panel,
.dash-mid-grid > .panel + .panel {
  margin-top: 0;
}
/* 单列用 minmax(0, 1fr)：裸 1fr 会被网格项的最小内容宽度（图表 svg 初始 560px）撑破，窄屏出横向滚动 */
@media (max-width: 1200px) {
  .dash-top-grid,
  .dash-mid-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
.trend-extra {
  display: flex;
  align-items: center;
  gap: var(--s4);
  flex-wrap: wrap;
}

.rank-list {
  /* 容器查询的锚点：按卡片实际可用宽度隐藏次要列，而不是按视口猜 */
  container-type: inline-size;
}
.rank-item {
  display: grid;
  grid-template-columns: 22px minmax(140px, 1.2fr) minmax(48px, 1fr) 44px 56px auto;
  column-gap: 8px;
  align-items: center;
  padding: 8px 0;
}
.rank-item + .rank-item {
  border-top: 1px solid var(--border);
}
.rank-no {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: var(--bg-subtle);
  font-size: var(--t-xs);
  color: var(--text-3);
}
.rank-no.top {
  background: var(--accent-soft);
  color: var(--accent-text);
  font-weight: 600;
}
.rank-name {
  min-width: 0;
  font-size: var(--t-sm);
  color: var(--text-1);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rank-bar {
  display: block;
  height: 4px;
  border-radius: 3px;
  background: var(--bg-subtle);
  overflow: hidden;
}
.rank-bar-fill {
  display: block;
  height: 100%;
  border-radius: 3px;
  background: var(--accent);
  transition: width 0.4s var(--ease);
}
.rank-share {
  font-size: var(--t-xs);
  color: var(--text-3);
  text-align: right;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.rank-val {
  text-align: right;
  font-size: var(--t-sm);
  font-weight: 600;
  color: var(--text-1);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.rank-meta {
  font-size: var(--t-xs);
  color: var(--text-4);
  text-align: right;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
/* 列宽不足时整列隐藏次要信息，而不是把模型名挤成省略号 */
@container (max-width: 500px) {
  .rank-item {
    grid-template-columns: 22px minmax(0, 1.2fr) minmax(40px, 1fr) 44px 56px;
  }
  .rank-meta {
    display: none;
  }
}
@container (max-width: 420px) {
  .rank-item {
    grid-template-columns: 22px minmax(0, 1fr) 36px 56px;
    column-gap: 6px;
  }
  .rank-share {
    display: none;
  }
}
</style>
