<script setup lang="ts">
import { computed } from 'vue'
import type { Upstream, UsageTotals } from '@/api/upstreams'
import { isExpired } from '@/utils/upstreamStatus'
import { formatInt } from '@/utils/format'
import { quotaPercent, quotaStatus, type QuotaStatus } from '@/utils/quota'
import EmptyState from './EmptyState.vue'

const props = defineProps<{
  upstreams: Upstream[]
  /** upstream id -> 今日/本月 token；未加载完成的行显示占位 */
  usage: Record<number, UsageTotals>
}>()

function usageOf(u: Upstream): UsageTotals | undefined {
  return u.id != null ? props.usage[u.id] : undefined
}

// 本月用量多的排前面，概览一眼看到消耗大头；已禁用的上游不再展示（过期仍显示，续期即恢复）
const rows = computed(() =>
  props.upstreams
    .filter((u) => u.enabled)
    .sort((a, b) => (usageOf(b)?.monthly_tokens ?? 0) - (usageOf(a)?.monthly_tokens ?? 0)),
)

interface Quota {
  label: string
  used: number
  limit: number
  text: string
}

function quotas(u: Upstream): Quota[] {
  const t = usageOf(u)
  const mk = (label: string, used: number | undefined, limit: number): Quota => ({
    label,
    used: used ?? 0,
    limit,
    text: t
      ? label + ' ' + formatInt(used ?? 0) + (limit > 0 ? ' / ' + formatInt(limit) : '')
      : label + ' —',
  })
  return [mk('日', t?.daily_tokens, u.daily_token_limit), mk('月', t?.monthly_tokens, u.monthly_token_limit)]
}

// 进度条状态阈值与 API 密钥页共用 utils/quota 的公共口径
function pct(q: Quota): number {
  return quotaPercent(q.used, q.limit)
}
function statusOf(q: Quota): QuotaStatus {
  return quotaStatus(q.used, q.limit)
}
</script>

<template>
  <n-card title="上游用量与配额" class="panel">
    <EmptyState v-if="rows.length === 0" title="暂无上游" />
    <div v-else class="up-list">
      <div
        v-for="u in rows"
        :key="u.id"
        class="up-row"
        :class="{ dim: isExpired(u) }"
      >
        <div class="up-head">
          <span class="up-name">{{ u.name }}</span>
          <n-tag v-if="isExpired(u)" size="tiny" type="error" :bordered="false">已过期</n-tag>
        </div>
        <div class="up-quotas">
          <div v-for="q in quotas(u)" :key="q.label" class="up-quota">
            <div class="q-row">
              <span class="q-text mono">{{ q.text }}</span>
              <span v-if="q.limit > 0" class="q-pct mono">{{ pct(q) }}%</span>
            </div>
            <div class="q-track" :class="{ muted: q.limit <= 0 }">
              <i v-if="q.limit > 0" :class="statusOf(q)" :style="{ width: pct(q) + '%' }"></i>
            </div>
          </div>
        </div>
      </div>
    </div>
  </n-card>
</template>

<style scoped>
.up-row {
  padding: 10px 0;
}
.up-row + .up-row {
  border-top: 1px solid var(--border);
}
.up-row:first-child {
  padding-top: 2px;
}
.up-row:last-child {
  padding-bottom: 2px;
}
.up-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}
.up-name {
  font-size: var(--t-base);
  font-weight: 600;
  color: var(--text-1);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dim .up-name {
  color: var(--text-4);
}
.up-quotas {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
@media (max-width: 640px) {
  .up-quotas {
    grid-template-columns: 1fr;
  }
}
.q-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 6px;
  margin-bottom: 5px;
}
.q-pct {
  font-size: var(--t-xs);
  color: var(--text-4);
}
.q-track {
  height: 4px;
  border-radius: 3px;
  background: var(--bg-subtle);
  overflow: hidden;
}
.q-track i {
  display: block;
  height: 100%;
  border-radius: 3px;
  background: var(--ok);
}
.q-track i.warning {
  background: var(--warn);
}
.q-track i.error {
  background: var(--err);
}
.q-track.muted {
  opacity: 0.55;
}
.q-text {
  font-size: var(--t-xs);
  color: var(--text-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.dim .q-text {
  color: var(--text-4);
}
</style>
