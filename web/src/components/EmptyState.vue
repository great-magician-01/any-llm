<script setup lang="ts">
/**
 * 统一空态：一行主文案 + 可选的一行提示。样式类是全局 .empty-hint，
 * 旧页面里直接写 <div class="empty-hint">文案</div> 的写法仍然有效。
 */
defineProps<{ title?: string; hint?: string }>()
</script>

<template>
  <div class="empty-hint">
    <div class="empty-title"><slot>{{ title }}</slot></div>
    <div v-if="hint || $slots.hint" class="empty-sub"><slot name="hint">{{ hint }}</slot></div>
  </div>
</template>
