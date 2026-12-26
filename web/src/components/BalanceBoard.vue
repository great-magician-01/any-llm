<script setup lang="ts">
/** 概览页的余额/额度看板：每个上游一行，quota 厂商（Kimi/MiniMax）展示各额度窗口的
 * 已用百分比进度条（Kimi 新套餐为 5h/月，并附加油包余额与本月用量），balance 厂商
 * （DeepSeek/阶跃）展示余额。数据来自后端定期抓取的快照（listLatestBalances）。 */
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import type { Upstream } from '@/api/upstreams'
import type { BalanceSnapshot } from '@/api/balances'
import { quotaPercentFromString, quotaStatusFromString, type QuotaStatus } from '@/utils/quota'
import { balanceView, balanceTooltip, extraUsageText, formatFetchedAt, type BalanceView, type QuotaWindowView } from '@/utils/balance'
import { isExpired } from '@/utils/upstreamStatus'
import EmptyState from './EmptyState.vue'

const props = defineProps<{
  upstreams: Upstream[]
  /** upstream id -> 最新余额/额度快照；无快照的上游不进看板 */
  snapshots: Record<number, BalanceSnapshot>
  /** 点击行跳转的上游管理页路径 */
  to: string
}>()

const router = useRouter()

interface BoardRow {
  id: number
  name: string
  expired: boolean
  view: BalanceView
  fetchedAt: string
  tooltip: string
}

const rows = computed<BoardRow[]>(() =>
  props.upstreams.flatMap((u) => {
    if (!u.enabled) return [] // 已禁用的上游不进看板（过期仍显示，续期即恢复）
    const s = u.id != null ? props.snapshots[u.id] : undefined
    const view = s ? balanceView(s) : null
    if (!s || !view) return []
    return [
      {
        id: u.id as number,
        name: u.name,
        expired: isExpired(u),
        view,
        fetchedAt: formatFetchedAt(s.created_at),
        tooltip: balanceTooltip(s, '点击查看上游'),
      },
    ]
  }),
)

// 进度条状态阈值与上游用量面板共用 utils/quota 的公共口径（厂商返回的是
// 百分比字符串，走字符串版本）
function pctOf(w: QuotaWindowView): number {
  return quotaPercentFromString(w.percent)
}
function statusOf(w: QuotaWindowView): QuotaStatus {
  return quotaStatusFromString(w.percent)
}
</script>

<template>
  <n-card title="余额 / 额度" class="panel">
    <EmptyState
      v-if="rows.length === 0"
      title="暂无余额/额度数据"
      hint="支持的上游会定期自动抓取"
    />
    <div v-else class="bal-list">
      <div
        v-for="r in rows"
        :key="r.id"
        class="bal-row"
        :class="{ dim: r.expired }"
        :title="r.tooltip"
        @click="router.push(to)"
      >
        <div class="bal-head">
          <span class="bal-name">{{ r.name }}</span>
          <n-tag v-if="r.expired" size="tiny" type="error" :bordered="false">已过期</n-tag>
          <span class="bal-time">更新于 {{ r.fetchedAt }}</span>
        </div>
        <div v-if="r.view.kind === 'quota'" class="bal-windows">
          <div v-for="w in r.view.windows" :key="w.id" class="bal-window">
            <span v-if="w.missing" class="w-text mono w-missing">{{ w.label }} —</span>
            <template v-else>
              <span class="w-text mono">
                {{ w.label }} 已用 {{ w.percent }}%<span v-if="w.reset" class="w-reset">（{{ w.reset }} 重置）</span>
              </span>
              <div class="w-track">
                <i :class="statusOf(w)" :style="{ width: pctOf(w) + '%' }"></i>
              </div>
            </template>
          </div>
          <div v-if="r.view.extraUsage" class="w-text mono bal-wallet">{{ extraUsageText(r.view.extraUsage) }}</div>
        </div>
        <div v-else class="bal-amount mono">{{ r.view.text }}</div>
      </div>
    </div>
  </n-card>
</template>

<style scoped>
.bal-row {
  padding: 10px 0;
  cursor: pointer;
}
.bal-row + .bal-row {
  border-top: 1px solid var(--border);
}
.bal-row:first-child {
  padding-top: 2px;
}
.bal-row:last-child {
  padding-bottom: 2px;
}
.bal-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}
.bal-name {
  font-size: var(--t-base);
  font-weight: 600;
  color: var(--text-1);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dim .bal-name {
  color: var(--text-4);
}
.bal-time {
  margin-left: auto;
  flex: none;
  font-size: var(--t-xs);
  color: var(--text-4);
}
.bal-windows {
  display: grid;
  grid-template-columns: 1fr;
  gap: 6px;
}
.w-text {
  display: block;
  margin-bottom: 3px;
  font-size: var(--t-sm);
  color: var(--text-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.dim .w-text {
  color: var(--text-4);
}
/* 与「上游用量与配额」共用同一种 4px 轨道与状态色，两张卡的进度条看起来是一套 */
.w-track {
  height: 4px;
  border-radius: 3px;
  background: var(--bg-subtle);
  overflow: hidden;
}
.w-track i {
  display: block;
  height: 100%;
  border-radius: 3px;
  background: var(--ok);
}
.w-track i.warning {
  background: var(--warn);
}
.w-track i.error {
  background: var(--err);
}
.w-reset,
.w-missing {
  color: var(--text-4);
}
.bal-amount {
  font-size: var(--t-md);
  font-weight: 600;
  color: var(--text-1);
}
.dim .bal-amount {
  color: var(--text-4);
}
</style>
