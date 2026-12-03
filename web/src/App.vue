<script setup lang="ts">
import { computed } from 'vue'
import { darkTheme, lightTheme, zhCN, dateZhCN } from 'naive-ui'
import { useTheme } from './composables/useTheme'
import { themeOverrides } from '@/themes/theme'

const { isDark, theme } = useTheme()
const naiveTheme = computed(() => (isDark.value ? darkTheme : lightTheme))
const overrides = computed(() => themeOverrides(theme.value))
</script>

<template>
  <n-config-provider
    :theme="naiveTheme"
    :theme-overrides="overrides"
    :locale="zhCN"
    :date-locale="dateZhCN"
  >
    <n-message-provider>
      <!-- 全局对话框提供者：页面里的破坏性操作用 useDialog() 二次确认，不必各自再挂一个 -->
      <n-dialog-provider>
        <router-view />
      </n-dialog-provider>
    </n-message-provider>
  </n-config-provider>
</template>
