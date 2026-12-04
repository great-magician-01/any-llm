<script setup lang="ts">
import AppIcon, { type IconName } from './AppIcon.vue'

/**
 * 指标卡：标签 + 数值 + 副文案（可带变化率）。
 * 新语言里不再给每张卡配一个彩色图标块——彩色只留给强调色与语义色。
 */
withDefaults(
  defineProps<{
    label: string
    value: string
    sub?: string
    icon?: IconName
    /** 变化率文案，如 +12.4%；留空不显示 */
    delta?: string
    deltaDir?: 'up' | 'down'
  }>(),
  { sub: '', icon: undefined, delta: '', deltaDir: 'up' },
)
</script>

<template>
  <div class="stat-card">
    <div class="stat-label">
      <span>{{ label }}</span>
      <AppIcon v-if="icon" :name="icon" :size="14" class="stat-icon" />
    </div>
    <div class="stat-value">{{ value }}</div>
    <div v-if="sub || delta" class="stat-sub">
      <span v-if="delta" class="delta" :class="deltaDir">{{ delta }}</span>
      <span>{{ sub }}</span>
    </div>
  </div>
</template>

<style scoped>
.stat-card {
  padding: 14px 16px 12px;
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: var(--r-lg);
}
.stat-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--t-sm);
  color: var(--text-3);
}
.stat-icon {
  color: var(--text-4);
}
.stat-value {
  margin-top: 10px;
  font-size: var(--t-2xl);
  font-weight: 600;
  line-height: 1.2;
  color: var(--text-1);
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
}
.stat-sub {
  margin-top: 8px;
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--t-sm);
  color: var(--text-3);
}
.delta {
  padding: 1px 6px;
  border-radius: 999px;
  font-size: var(--t-xs);
  font-variant-numeric: tabular-nums;
}
.delta.up {
  color: var(--ok);
  background: var(--ok-soft);
}
.delta.down {
  color: var(--err);
  background: var(--err-soft);
}
</style>
