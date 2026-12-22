<script setup lang="ts">
import { computed } from 'vue'
import AppIcon, { type IconName } from './AppIcon.vue'

/**
 * 指标卡：标签 + 数值 + 副文案（可带变化率），可选右侧迷你趋势线。
 * 颜色只走令牌，视觉层级靠字号、字重与表面层次。
 */
const props = withDefaults(
  defineProps<{
    label: string
    value: string
    sub?: string
    icon?: IconName
    /** 变化率文案，如 +12.4%；留空不显示 */
    delta?: string
    deltaDir?: 'up' | 'down' | 'neutral'
    /** 迷你趋势线数据（留空不画） */
    spark?: number[]
    /** 迷你趋势线颜色变量 */
    sparkColor?: string
  }>(),
  { sub: '', icon: undefined, delta: '', deltaDir: 'up', spark: undefined, sparkColor: 'var(--chart-1)' },
)

const SPARK_W = 76
const SPARK_H = 32
const sparkLine = computed(() => {
  const vals = props.spark ?? []
  if (vals.length < 2) return ''
  const min = Math.min(...vals)
  const max = Math.max(...vals)
  const span = max - min || 1
  return vals
    .map((v, i) => {
      const x = 2 + (i * (SPARK_W - 4)) / (vals.length - 1)
      const y = SPARK_H - 3 - ((v - min) / span) * (SPARK_H - 8)
      return x.toFixed(1) + ',' + y.toFixed(1)
    })
    .join(' ')
})
const sparkArea = computed(() => {
  if (!sparkLine.value) return ''
  return '2,' + SPARK_H + ' ' + sparkLine.value + ' ' + (SPARK_W - 2) + ',' + SPARK_H
})
</script>

<template>
  <div class="stat-card">
    <div class="stat-label">
      <span class="stat-label-left">
        <span v-if="icon" class="stat-icon-box"><AppIcon :name="icon" :size="13" /></span>
        <span>{{ label }}</span>
      </span>
      <span v-if="delta && !spark" class="delta" :class="deltaDir">{{ delta }}</span>
    </div>
    <div class="stat-mid">
      <div class="stat-value">{{ value }}</div>
      <svg
        v-if="sparkLine"
        class="stat-spark"
        :width="SPARK_W"
        :height="SPARK_H"
        :viewBox="'0 0 ' + SPARK_W + ' ' + SPARK_H"
        aria-hidden="true"
      >
        <polygon :points="sparkArea" :style="{ fill: sparkColor }" opacity="0.12" />
        <polyline :points="sparkLine" fill="none" :style="{ stroke: sparkColor }" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
      </svg>
    </div>
    <div v-if="sub || delta" class="stat-sub">
      <span v-if="sub" class="stat-sub-text">{{ sub }}</span>
      <span v-if="delta && spark" class="delta" :class="deltaDir">{{ delta }}</span>
      <span v-else-if="delta" />
    </div>
  </div>
</template>

<style scoped>
.stat-card {
  padding: 15px 18px 13px;
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: var(--r-lg);
  box-shadow: var(--card-shadow);
  transition: border-color var(--dur) var(--ease);
}
.stat-card:hover {
  border-color: var(--border-strong);
}
.stat-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--t-sm);
  color: var(--text-3);
  white-space: nowrap;
}
.stat-label-left {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.stat-icon-box {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: var(--bg-subtle);
  color: var(--text-3);
  flex: none;
}
.stat-mid {
  margin-top: 10px;
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 8px;
}
.stat-value {
  font-size: 27px;
  font-weight: 650;
  line-height: 1.15;
  color: var(--text-1);
  letter-spacing: -0.03em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.stat-spark {
  flex: none;
}
.stat-sub {
  margin-top: 9px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--t-sm);
  color: var(--text-3);
  min-height: 20px;
}
.stat-sub-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.delta {
  padding: 1px 6px;
  border-radius: 5px;
  font-size: var(--t-xs);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.delta.up {
  color: var(--ok);
  background: var(--ok-soft);
}
.delta.down {
  color: var(--err);
  background: var(--err-soft);
}
@media (max-width: 640px) {
  .stat-card { padding: 12px 13px 11px; }
  .stat-spark { display: none; }
  .stat-value { font-size: 22px; }
  .stat-sub { font-size: 11.5px; }
}
.delta.neutral {
  color: var(--text-3);
  background: var(--bg-subtle);
}
</style>
