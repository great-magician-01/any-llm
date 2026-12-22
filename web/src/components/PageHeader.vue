<script setup lang="ts">
/**
 * 统一页头：可选面包屑眉标 + 标题 + 一句话描述（左）、统一操作区（右）。
 * 样式类沿用全局 .page-header 与 .page-header-side。
 */
defineProps<{ title: string; description?: string; crumb?: string }>()
</script>

<template>
  <header class="page-header">
    <div class="page-header-main">
      <div v-if="crumb" class="page-crumb"><span>{{ crumb.split(' / ')[0] }}</span><span class="crumb-sep">/</span><b>{{ crumb.split(' / ')[1] || crumb }}</b></div>
      <div class="page-title-row">
        <h1>{{ title }}</h1>
        <slot name="badge" />
      </div>
      <p v-if="description || $slots.default"><slot>{{ description }}</slot></p>
    </div>
    <div v-if="$slots.actions" class="page-header-side">
      <slot name="actions" />
    </div>
  </header>
</template>

<style scoped>
.page-header-main {
  min-width: 0;
}
.crumb-sep {
  margin: 0 6px;
  color: var(--text-4);
}
.page-title-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.page-header-side {
  align-self: center;
}
</style>
