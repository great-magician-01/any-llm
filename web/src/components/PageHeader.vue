<script setup lang="ts">
/**
 * 统一页头：标题 + 描述（左）、操作区（右）。
 * 样式类沿用全局 .page-header，页面只需要把内容搬进来，不再各写一份结构。
 */
defineProps<{ title: string; description?: string }>()
</script>

<template>
  <header class="page-header">
    <div>
      <h1>{{ title }}</h1>
      <p v-if="description || $slots.default"><slot>{{ description }}</slot></p>
    </div>
    <div v-if="$slots.actions" class="page-header-side">
      <slot name="actions" />
    </div>
  </header>
</template>
