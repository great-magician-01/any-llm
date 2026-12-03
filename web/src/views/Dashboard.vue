<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { useMessage } from 'naive-ui'
import { fetchUsageOverview, type UsageOverviewModel, type UsageOverviewTotals, type UsageDayStat } from '@/api/usage'
import { listUpstreams, type Upstream, type UsageTotals } from '@/api/upstreams'
import { listKeys } from '@/api/keys'
import { listLatestBalances, type BalanceSnapshot } from '@/api/balances'
import { errText } from '@/utils/errText'
import { formatCompact, formatInt, formatPercent } from '@/utils/format'
import { useClipboard } from '@/composables/useClipboard'
import PageHeader from '@/components/PageHeader.vue'
import StatCard from '@/components/StatCard.vue'
import AppIcon from '@/components/AppIcon.vue'
import EmptyState from '@/components/EmptyState.vue'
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
const upstreamCount = ref(0)
const modelCount = ref(0)
const keyCount = ref(0)
const enabledKeyCount = ref(0)

function cardTotals(t: UsageOverviewTotals) {
  return { requests: t.request_count, tokens: t.total_tokens, ok: t.ok_count, error: t.error_count }
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const [overview, ups, ks, snaps] = await Promise.all([
      fetchUsageOverview(),
      listUpstreams(),
      listKeys(),
      // 余额快照接口失败不阻塞概览其余数据（同上游管理页的做法）
      listLatestBalances().catch(() => [] as BalanceSnapshot[]),
    ])
    today.value = cardTotals(overview.today)
    month.value = cardTotals(overview.month)
    allTime.value = cardTotals(overview.all_time)
    topModels.value = overview.models
    daily.value = overview.daily
    upstreamRows.value = ups
    upstreamCount.value = ups.length
    modelCount.value = ups.reduce((n, u) => n + (u.model_count ?? 0), 0)
    keyCount.value = ks.length
    enabledKeyCount.value = ks.filter((k) => k.enabled).length
    // 聚合接口只返回有用量记录的上游；给其余上游补零，保持原逐上游接口的展示语义。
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
  } catch (e) {
    if (!silent) message.error('加载概览失败：' + errText(e))
  } finally {
    loading.value = false
  }
}

const todayRate = computed(() => formatPercent(today.value.ok, today.value.requests))
const maxModelTokens = computed(() => topModels.value[0]?.total_tokens || 1)

const origin = computed(() => window.location.origin)
async function copyBaseUrl(evt?: MouseEvent) {
  const text = origin.value + '/v1'
  // 走共享的 useClipboard：HTTP 非 localhost 部署（常见的内网/局域网访问）下
  // 浏览器剪贴板 API 不可用，必须退回 execCommand 才能真正复制成功
  await copyText(text, evt, {
    success: '已复制：' + text,
    fail: '复制失败，请手动复制：' + text,
  })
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
    <PageHeader title="概览" description="网关运行状态一览，每 30 秒自动刷新">
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="load()">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
      </template>
    </PageHeader>

    <div class="stat-grid">
      <StatCard
        label="今日 Token"
        :value="formatCompact(today.tokens)"
        :sub="'今日请求 ' + formatInt(today.requests) + ' 次'"
        icon="bolt"
      />
      <StatCard
        label="本月 Token"
        :value="formatCompact(month.tokens)"
        :sub="'本月请求 ' + formatInt(month.requests) + ' 次'"
        icon="chart"
      />
      <StatCard
        label="今日成功率"
        :value="todayRate"
        :sub="today.requests ? '成功 ' + formatInt(today.ok) + ' · 失败 ' + formatInt(today.error) : '今日暂无请求'"
        icon="pulse"
      />
      <StatCard
        label="累计 Token"
        :value="formatCompact(allTime.tokens)"
        :sub="'累计请求 ' + formatInt(allTime.requests) + ' 次'"
        icon="check"
      />
    </div>

    <UsageCalendar :stats="daily" />

    <div class="dash-grid">
      <div class="dash-col">
        <n-card title="本月模型用量 Top" class="panel">
          <EmptyState v-if="topModels.length === 0" title="本月暂无用量数据" />
          <div v-else class="rank-list">
            <div v-for="m in topModels" :key="m.group_key" class="rank-item">
              <div class="rank-head">
                <span class="rank-name mono">{{ m.group_key }}</span>
                <span class="rank-val mono">{{ formatCompact(m.total_tokens) }}</span>
              </div>
              <div class="rank-bar">
                <div
                  class="rank-bar-fill"
                  :style="{ width: Math.max(2, (m.total_tokens / maxModelTokens) * 100) + '%' }"
                ></div>
              </div>
              <div class="rank-sub">请求 {{ formatInt(m.request_count) }} · 成功率 {{ formatPercent(m.ok_count, m.request_count) }}</div>
            </div>
          </div>
        </n-card>

        <UpstreamUsagePanel :upstreams="upstreamRows" :usage="usageByUpstream" />
      </div>

      <div class="dash-col">
        <n-card title="资源" class="panel">
          <div class="res-row">
            <span class="res-label"><AppIcon name="layers" :size="14" /> 上游</span>
            <span class="res-val mono">{{ upstreamCount }}</span>
          </div>
          <div class="res-row">
            <span class="res-label"><AppIcon name="server" :size="14" /> 模型</span>
            <span class="res-val mono">{{ modelCount }}</span>
          </div>
          <div class="res-row">
            <span class="res-label"><AppIcon name="key" :size="14" /> API 密钥</span>
            <span class="res-val mono">{{ enabledKeyCount }}<span class="res-dim"> / {{ keyCount }} 启用</span></span>
          </div>
        </n-card>

        <n-card title="快捷操作" class="panel">
          <div class="quick-list">
            <n-button block secondary class="quick-btn" @click="router.push('/upstreams')">
              <template #icon><AppIcon name="plus" :size="15" /></template>
              配置上游
            </n-button>
            <n-button block secondary class="quick-btn" @click="router.push('/keys')">
              <template #icon><AppIcon name="key" :size="15" /></template>
              签发密钥
            </n-button>
            <n-button block secondary class="quick-btn" @click="copyBaseUrl($event)">
              <template #icon><AppIcon name="copy" :size="15" /></template>
              复制 Base URL
            </n-button>
          </div>
          <p class="quick-hint">
            客户端 base_url 填 <code class="mono">{{ origin }}/v1</code>，模型名格式
            <code class="mono">upstream-name/model-name</code>
          </p>
        </n-card>

        <BalanceBoard :upstreams="upstreamRows" :snapshots="balancesByUpstream" to="/upstreams" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.dash-grid {
  margin-top: var(--s5);
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr);
  gap: var(--s3);
  align-items: start;
}
@media (max-width: 900px) {
  .dash-grid {
    grid-template-columns: 1fr;
  }
}
.dash-col {
  display: flex;
  flex-direction: column;
  gap: var(--s3);
  min-width: 0;
}
/* 栅格里的卡片间距由 gap 负责，不要再叠加全局的 .panel + .panel 外边距 */
.dash-col > .panel + .panel {
  margin-top: 0;
}
.rank-list {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.rank-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
.rank-name {
  font-size: var(--t-sm);
  color: var(--text-2);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rank-val {
  flex: none;
  font-size: var(--t-sm);
  font-weight: 600;
  color: var(--text-1);
}
.rank-bar {
  margin-top: 6px;
  height: 4px;
  border-radius: 2px;
  background: var(--bg-subtle);
  overflow: hidden;
}
.rank-bar-fill {
  height: 100%;
  border-radius: 2px;
  background: var(--accent);
  transition: width 0.5s var(--ease);
}
.rank-sub {
  margin-top: 5px;
  font-size: var(--t-xs);
  color: var(--text-4);
}
.res-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 0;
}
.res-row + .res-row {
  border-top: 1px solid var(--border);
}
.res-label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: var(--t-sm);
  color: var(--text-3);
}
.res-val {
  font-size: var(--t-md);
  font-weight: 600;
  color: var(--text-1);
}
.res-dim {
  font-size: var(--t-xs);
  font-weight: 400;
  color: var(--text-4);
}
.quick-list {
  display: flex;
  flex-direction: column;
  gap: var(--s2);
}
.quick-btn {
  justify-content: flex-start;
}
.quick-hint {
  margin: 14px 0 0;
  font-size: var(--t-sm);
  line-height: 1.7;
  color: var(--text-4);
}
.quick-hint code {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--bg-subtle);
  color: var(--text-2);
  font-size: var(--t-xs);
}
</style>
