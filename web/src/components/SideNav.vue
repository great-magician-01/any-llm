<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import client from '@/api/client'
import BrandMark from './BrandMark.vue'
import AppIcon, { type IconName } from './AppIcon.vue'
import ThemePicker from './ThemePicker.vue'

/**
 * 侧栏导航：品牌 + 分组菜单 + 外观与账号。
 * Layout 的固定侧栏与窄屏抽屉共用这一份（collapsed 决定是否只留图标）。
 */
withDefaults(defineProps<{ collapsed?: boolean; showToggle?: boolean }>(), {
  collapsed: false,
  showToggle: false,
})
const emit = defineEmits<{ navigate: []; toggle: [] }>()

const router = useRouter()
const route = useRoute()

interface NavItem {
  label: string
  path: string
  icon: IconName
}
const NAV_GROUPS: { label: string; items: NavItem[] }[] = [
  {
    label: '网关',
    items: [
      { label: '概览', path: '/dashboard', icon: 'dashboard' },
      { label: '上游管理', path: '/upstreams', icon: 'layers' },
      { label: '模型别名', path: '/aliases', icon: 'link' },
      { label: 'API 密钥', path: '/keys', icon: 'key' },
    ],
  },
  {
    label: '观测',
    items: [
      { label: '用量统计', path: '/usage', icon: 'chart' },
      { label: '运行监控', path: '/monitoring', icon: 'pulse' },
      { label: '账单', path: '/bills', icon: 'wallet' },
      { label: '对话记录', path: '/conversations', icon: 'chat' },
    ],
  },
]

function go(path: string) {
  router.push(path)
  emit('navigate')
}

async function logout() {
  try {
    await client.post('/logout')
  } catch {
    // 登出接口失败也要清本地态并回登录页，否则用户卡在一个即将失效的会话里
  }
  localStorage.removeItem('authed')
  router.push('/login')
}
</script>

<template>
  <div class="side-nav" :class="{ collapsed }">
    <div class="brand">
      <BrandMark :size="26" />
      <div v-if="!collapsed" class="brand-text">
        <span class="brand-name">any-llm</span>
        <span class="brand-sub">LLM GATEWAY</span>
      </div>
      <button
        v-if="showToggle"
        class="icon-btn"
        :aria-label="collapsed ? '展开侧栏' : '折叠侧栏'"
        :title="collapsed ? '展开侧栏' : '折叠侧栏'"
        @click="emit('toggle')"
      >
        <AppIcon name="sidebar" :size="15" />
      </button>
    </div>

    <nav class="nav">
      <template v-for="g in NAV_GROUPS" :key="g.label">
        <div v-if="!collapsed" class="nav-group">{{ g.label }}</div>
        <a
          v-for="it in g.items"
          :key="it.path"
          class="nav-item"
          :class="{ active: route.path === it.path }"
          :href="'#' + it.path"
          :title="collapsed ? it.label : undefined"
          :aria-current="route.path === it.path ? 'page' : undefined"
          @click.prevent="go(it.path)"
        >
          <AppIcon :name="it.icon" :size="16" />
          <span v-if="!collapsed">{{ it.label }}</span>
        </a>
      </template>
    </nav>

    <div class="sider-foot">
      <ThemePicker v-if="!collapsed" />
      <div class="user-row">
        <span class="avatar">A</span>
        <span v-if="!collapsed" class="user-name">管理员</span>
        <button class="icon-btn" aria-label="退出登录" title="退出登录" @click="logout">
          <AppIcon name="logout" :size="15" />
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.side-nav {
  display: flex;
  flex-direction: column;
  height: 100%;
  padding: 14px 12px 12px;
}
.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 4px 8px 12px;
}
.brand-text {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  line-height: 1.25;
}
.brand-name {
  font-size: var(--t-md);
  font-weight: 600;
  color: var(--text-1);
  letter-spacing: -0.01em;
}
.brand-sub {
  font-size: 10px;
  letter-spacing: 0.14em;
  color: var(--text-4);
}
.collapsed .brand {
  flex-direction: column;
  gap: 6px;
  padding: 4px 0 12px;
}

.nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-top: 4px;
}
.nav-group {
  padding: 14px 8px 6px;
  font-size: var(--t-xs);
  color: var(--text-4);
  letter-spacing: 0.04em;
}
.nav-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 9px;
  height: var(--h-md);
  padding: 0 8px;
  border-radius: var(--r-md);
  color: var(--text-2);
  font-size: var(--t-base);
  text-decoration: none;
  cursor: pointer;
  transition:
    background var(--dur) var(--ease),
    color var(--dur) var(--ease);
}
.nav-item:hover {
  background: var(--bg-subtle);
  color: var(--text-1);
}
.nav-item.active {
  background: var(--accent-soft);
  color: var(--accent-text);
}
/* 激活指示条贴在侧栏边缘 */
.nav-item.active::before {
  content: '';
  position: absolute;
  left: -12px;
  top: 8px;
  bottom: 8px;
  width: 2px;
  border-radius: 2px;
  background: var(--accent);
}
.nav-item .app-icon {
  color: var(--text-4);
}
.nav-item:hover .app-icon {
  color: var(--text-2);
}
.nav-item.active .app-icon {
  color: var(--accent-text);
}
.collapsed .nav-item {
  justify-content: center;
  padding: 0;
}

.sider-foot {
  margin-top: auto;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.user-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
  padding: 0 2px;
}
.collapsed .user-row {
  flex-direction: column;
  gap: 6px;
}
.avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  flex: none;
  border: 1px solid var(--border);
  border-radius: 50%;
  background: var(--bg-subtle);
  font-size: var(--t-xs);
  color: var(--text-2);
}
.user-name {
  flex: 1;
  font-size: var(--t-sm);
  color: var(--text-2);
}
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  flex: none;
  padding: 0;
  border: 0;
  border-radius: var(--r-md);
  background: transparent;
  color: var(--text-3);
  cursor: pointer;
  transition:
    background var(--dur) var(--ease),
    color var(--dur) var(--ease);
}
.icon-btn:hover {
  background: var(--bg-subtle);
  color: var(--text-1);
}
.icon-btn:focus-visible {
  outline: none;
  box-shadow: var(--ring);
}
</style>
