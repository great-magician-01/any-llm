<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import SideNav from '@/components/SideNav.vue'
import AppIcon from '@/components/AppIcon.vue'

const route = useRoute()

/** 侧栏折叠状态落盘：刷新后保持用户的选择 */
const collapsed = ref(localStorage.getItem('any-llm-sider-collapsed') === '1')
function toggleCollapsed() {
  collapsed.value = !collapsed.value
  localStorage.setItem('any-llm-sider-collapsed', collapsed.value ? '1' : '0')
}

/** 窄屏抽屉：导航后自动收起 */
const drawerOpen = ref(false)
watch(
  () => route.fullPath,
  () => {
    drawerOpen.value = false
  },
)
</script>

<template>
  <div class="app" :class="{ collapsed }">
    <aside class="sider">
      <SideNav :collapsed="collapsed" show-toggle @toggle="toggleCollapsed" />
    </aside>

    <header class="mobile-bar">
      <button class="icon-btn" aria-label="打开导航" @click="drawerOpen = true">
        <AppIcon name="sidebar" :size="16" />
      </button>
      <span class="mobile-title">any-llm</span>
    </header>

    <n-drawer v-model:show="drawerOpen" :width="248" placement="left">
      <n-drawer-content :native-scrollbar="false" :body-content-style="{ padding: 0 }">
        <SideNav @navigate="drawerOpen = false" />
      </n-drawer-content>
    </n-drawer>

    <main class="main">
      <div class="page">
        <router-view />
      </div>
    </main>
  </div>
</template>

<style scoped>
/* 外壳：侧栏与内容区同底色，只用一条描边分隔 */
.app {
  display: flex;
  height: 100vh;
  background: var(--bg);
}
.sider {
  width: 228px;
  flex: none;
  background: var(--bg-sider);
  border-right: 1px solid var(--border);
  transition: width var(--dur) var(--ease);
}
.app.collapsed .sider {
  width: 68px;
}
.main {
  flex: 1;
  min-width: 0;
  overflow: auto;
}
/* 宽屏时放大内容上限让表格各列完整显示；窄屏自然收缩，由表格自身的
   scroll-x 提供横向滚动（见 Upstreams/Usage 等页） */
.page {
  max-width: 1560px;
  margin: 0 auto;
  padding: 26px 30px 56px;
}
.mobile-bar {
  display: none;
}
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: var(--r-md);
  background: transparent;
  color: var(--text-2);
  cursor: pointer;
}
.icon-btn:hover {
  background: var(--bg-subtle);
  color: var(--text-1);
}
.icon-btn:focus-visible {
  outline: none;
  box-shadow: var(--ring);
}
.mobile-title {
  font-size: var(--t-md);
  font-weight: 600;
  color: var(--text-1);
}

@media (max-width: 900px) {
  .app {
    flex-direction: column;
  }
  .sider {
    display: none;
  }
  .mobile-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 48px;
    flex: none;
    padding: 0 12px;
    border-bottom: 1px solid var(--border);
  }
  .page {
    padding: 20px 16px 48px;
  }
}
</style>
