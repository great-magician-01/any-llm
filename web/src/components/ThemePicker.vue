<script setup lang="ts">
import { computed } from 'vue'
import { useTheme } from '@/composables/useTheme'
import { THEMES } from '@/utils/themes'

/**
 * 外观切换：一排主题色点（底色 = 主题背景，中心点 = 强调色）+ 当前主题名。
 * 选中即生效，没有二级菜单——主题是一次性选择，不是连续调参。
 */
const { theme, setTheme } = useTheme()
const current = computed(() => THEMES.find((t) => t.id === theme.value) ?? THEMES[0])
</script>

<template>
  <div class="theme-picker">
    <div class="theme-row" role="radiogroup" aria-label="界面主题">
      <button
        v-for="t in THEMES"
        :key="t.id"
        type="button"
        class="sw"
        :class="{ on: t.id === theme }"
        role="radio"
        :aria-checked="t.id === theme"
        :aria-label="t.name"
        :title="t.name + ' · ' + t.hint"
        :style="{ '--sw-bg': t.css.bg, '--sw-accent': t.css.accent }"
        @click="setTheme(t.id)"
      ></button>
    </div>
    <div class="theme-caption">主题 · <span class="theme-name">{{ current.name }}</span></div>
  </div>
</template>

<style scoped>
.theme-row {
  display: flex;
  align-items: center;
  gap: 6px;
}
.sw {
  position: relative;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: 50%;
  background: var(--sw-bg);
  cursor: pointer;
  transition: box-shadow var(--dur) var(--ease);
}
.sw::after {
  content: '';
  position: absolute;
  inset: 0;
  margin: auto;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--sw-accent);
}
.sw:hover {
  box-shadow:
    0 0 0 2px var(--bg),
    0 0 0 3px var(--border-strong);
}
.sw.on,
.sw:focus-visible {
  outline: none;
  box-shadow:
    0 0 0 2px var(--bg),
    0 0 0 3.5px var(--accent);
}
.theme-caption {
  padding-top: 8px;
  font-size: var(--t-xs);
  color: var(--text-4);
}
</style>
