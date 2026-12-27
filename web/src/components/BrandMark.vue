<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 32 })
</script>

<template>
  <!--
    单色品牌标：亮底（--text-1）+ 反色箭头（--bg），任何主题下对比度恒定。
    旧版是品牌渐变底 + 白箭头，在机体主题（浅色副色）下会糊成一片。
  -->
  <svg
    class="brand-mark"
    :width="size"
    :height="size"
    viewBox="0 0 48 48"
    xmlns="http://www.w3.org/2000/svg"
    aria-hidden="true"
  >
    <rect width="48" height="48" rx="11" fill="var(--text-1)" />
    <g
      fill="none"
      stroke="var(--bg)"
      stroke-width="3"
      stroke-linecap="round"
      stroke-linejoin="round"
    >
      <path d="M14 13.5C18 13.5 19.8 20.6 24.4 22.6" />
      <path d="M14 24h9" />
      <path d="M14 34.5C18 34.5 19.8 27.4 24.4 25.4" />
      <path d="M25 24h9.2" />
      <path d="M30.6 19.2 36.5 24l-5.9 4.8" />
    </g>
    <circle cx="11.3" cy="13.5" r="2.3" fill="var(--bg)" />
    <circle cx="11.3" cy="24" r="2.3" fill="var(--bg)" />
    <circle cx="11.3" cy="34.5" r="2.3" fill="var(--bg)" />
  </svg>
</template>

<style scoped>
.brand-mark {
  display: block;
  flex: none;
  border-radius: 23%;
}
</style>
