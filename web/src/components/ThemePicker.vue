<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useTheme } from '@/composables/useTheme'
import { THEMES } from '@/utils/themes'

/**
 * 外观切换：触发按钮（显示当前主题与半色色样）+ 弹出主题列表。
 * 列表项保留 role="radio" / aria-label / aria-checked 与 .sw 类名，方便键盘与测试定位；
 * 菜单用 v-show 控制显隐，选项始终挂载在 DOM 中。
 */
withDefaults(defineProps<{ collapsed?: boolean }>(), { collapsed: false })

const { theme, setTheme } = useTheme()
const current = computed(() => THEMES.find((t) => t.id === theme.value) ?? THEMES[0])
const open = ref(false)
const rootEl = ref<HTMLElement | null>(null)

function select(id: (typeof THEMES)[number]['id']) {
  setTheme(id)
  open.value = false
}

function onDocClick(e: MouseEvent) {
  if (open.value && rootEl.value && !rootEl.value.contains(e.target as Node)) {
    open.value = false
  }
}
onMounted(() => document.addEventListener('click', onDocClick))
onBeforeUnmount(() => document.removeEventListener('click', onDocClick))
</script>

<template>
  <div ref="rootEl" class="theme-picker" :class="{ collapsed }">
    <div v-show="open" class="theme-menu" role="radiogroup" aria-label="界面主题">
      <button
        v-for="t in THEMES"
        :key="t.id"
        type="button"
        class="sw tp-opt"
        :class="{ on: t.id === theme }"
        role="radio"
        :aria-checked="t.id === theme"
        :aria-label="t.name"
        @click="select(t.id)"
      >
        <span class="tp-sw" aria-hidden="true">
          <i class="tp-half accent" :style="{ background: t.css.accent }"></i>
          <i class="tp-half surface" :style="{ background: t.css.elevated }"></i>
        </span>
        <span class="tp-name-col">
          <span class="tp-label">{{ t.name }}</span>
          <span class="tp-hint">{{ t.hint }}</span>
        </span>
      </button>
    </div>

    <button
      v-if="collapsed"
      type="button"
      class="tp-trigger-icon"
      :aria-label="'主题：' + current.name"
      :title="'主题：' + current.name"
      @click.stop="open = !open"
    >
      <span class="tp-sw lg" aria-hidden="true">
        <i class="tp-half accent" :style="{ background: current.css.accent }"></i>
        <i class="tp-half surface" :style="{ background: current.css.elevated }"></i>
      </span>
    </button>
    <button v-else type="button" class="tp-trigger" :aria-expanded="open" aria-label="切换界面主题" @click.stop="open = !open">
      <span class="tp-sw" aria-hidden="true">
        <i class="tp-half accent" :style="{ background: current.css.accent }"></i>
        <i class="tp-half surface" :style="{ background: current.css.elevated }"></i>
      </span>
      <span class="tp-trigger-text">主题 · <span class="theme-name">{{ current.name }}</span></span>
      <svg class="tp-chevron" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="m6 15 6-6 6 6" />
      </svg>
    </button>
  </div>
</template>

<style scoped>
.theme-picker {
  position: relative;
}
.theme-menu {
  position: absolute;
  left: 0;
  right: 0;
  bottom: calc(100% + 8px);
  z-index: 30;
  padding: 6px;
  border-radius: var(--r-lg);
  background: var(--bg-elevated);
  border: 1px solid var(--border-strong);
  box-shadow: var(--shadow-pop);
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 200px;
}
.tp-opt {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 8px 9px;
  border: 1px solid transparent;
  border-radius: var(--r-md);
  background: transparent;
  text-align: left;
  cursor: pointer;
  transition: background var(--dur) var(--ease);
}
.tp-opt:hover {
  background: var(--bg-subtle);
}
.tp-opt.on {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 20%, transparent);
}
.tp-sw {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  overflow: hidden;
  display: inline-flex;
  border: 1px solid var(--border-strong);
  flex: none;
}
.tp-sw.lg {
  width: 22px;
  height: 22px;
}
.tp-half {
  width: 50%;
  height: 100%;
  display: block;
}
.tp-name-col {
  display: flex;
  flex-direction: column;
  line-height: 1.3;
  min-width: 0;
}
.tp-label {
  font-size: var(--t-base);
  font-weight: 500;
  color: var(--text-1);
}
.tp-hint {
  font-size: var(--t-xs);
  color: var(--text-3);
}
.tp-trigger {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  height: 34px;
  padding: 0 10px;
  border-radius: var(--r-md);
  border: 1px solid var(--border);
  background: transparent;
  color: var(--text-2);
  font-size: var(--t-sm);
  cursor: pointer;
  transition: background var(--dur) var(--ease), color var(--dur) var(--ease);
}
.tp-trigger:hover {
  background: var(--bg-subtle);
  color: var(--text-1);
}
.tp-trigger-text {
  flex: 1;
  text-align: left;
  white-space: nowrap;
}
.tp-chevron {
  color: var(--text-4);
  flex: none;
}
.tp-trigger-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 34px;
  border-radius: var(--r-md);
  border: 1px solid var(--border);
  background: transparent;
  cursor: pointer;
}
.tp-trigger-icon:hover {
  background: var(--bg-subtle);
}
.collapsed .theme-menu {
  left: calc(100% + 8px);
  right: auto;
  bottom: 0;
}
</style>
