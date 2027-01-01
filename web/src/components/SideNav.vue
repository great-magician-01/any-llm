<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import client from '@/api/client'
import BrandMark from './BrandMark.vue'
import AppIcon, { type IconName } from './AppIcon.vue'
import ThemePicker from './ThemePicker.vue'

/**
 * 侧栏导航：品牌 + 分组菜单 + 网关健康卡 + 外观与账号。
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
      { label: '对外模型', path: '/models', icon: 'box' },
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

/** /health 是无需鉴权的存活探针；失败只影响侧栏小状态卡，不打扰任何页面 */
const healthOk = ref<boolean | null>(null)
async function probeHealth() {
  try {
    const r = await fetch('/health', { cache: 'no-store' })
    // 无 /health 或旧版本时 SPA fallback 会返回 HTML 200，必须核对 Content-Type 与 status 字段
    const ct = r.headers.get('content-type') || ''
    if (!r.ok || !ct.includes('application/json')) {
      healthOk.value = false
      return
    }
    const data = (await r.json()) as { status?: string }
    healthOk.value = data?.status === 'ok'
  } catch {
    healthOk.value = false
  }
}
let healthTimer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void probeHealth()
  healthTimer = setInterval(() => void probeHealth(), 60_000)
})
onBeforeUnmount(() => {
  if (healthTimer) clearInterval(healthTimer)
})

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
      <BrandMark :size="30" />
      <div v-if="!collapsed" class="brand-text">
        <span class="brand-name">any-llm</span>
        <span class="brand-sub">LLM GATEWAY</span>
      </div>
      <button
        v-if="showToggle && !collapsed"
        class="icon-btn collapse-btn"
        aria-label="折叠侧栏"
        title="折叠侧栏"
        @click="emit('toggle')"
      >
        <AppIcon name="sidebar" :size="14" />
      </button>
    </div>
    <div v-if="collapsed && showToggle" class="expand-wrap">
      <button class="icon-btn" aria-label="展开侧栏" title="展开侧栏" @click="emit('toggle')">
        <AppIcon name="sidebar" :size="14" />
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
      <div v-if="!collapsed" class="health-card">
        <div class="health-top">
          <span class="status-dot" :class="healthOk === null ? '' : healthOk ? 'ok' : 'err'"></span>
          <span class="health-title">{{ healthOk === null ? '正在探测网关' : healthOk ? '网关运行正常' : '网关健康异常' }}</span>
          <span class="health-ep mono">/health</span>
        </div>
      </div>
      <ThemePicker :collapsed="collapsed" />
      <div class="user-row">
        <span class="avatar">A</span>
        <div v-if="!collapsed" class="user-info">
          <span class="user-name">管理员</span>
          <span class="user-sub">Session</span>
        </div>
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
  padding: 16px 12px 12px;
  background: var(--bg-sider);
}
.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 2px 8px 14px;
}
.brand-text {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  line-height: 1.2;
}
.brand-name {
  font-size: 14.5px;
  font-weight: 600;
  color: var(--text-1);
  letter-spacing: -0.02em;
}
.brand-sub {
  margin-top: 2px;
  font-family: var(--mono);
  font-size: 9.5px;
  letter-spacing: 0.14em;
  color: var(--text-4);
}
.collapse-btn {
  flex: none;
  width: 26px;
  height: 26px;
}
.expand-wrap {
  display: flex;
  justify-content: center;
  margin-bottom: 8px;
}
.collapsed .brand {
  justify-content: center;
  padding: 2px 0 12px;
}

.nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-top: 4px;
}
.nav-group {
  padding: 14px 10px 6px;
  font-size: var(--t-xs);
  color: var(--text-4);
  letter-spacing: 0.06em;
}
.nav-item {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 34px;
  padding: 0 10px;
  border: 1px solid transparent;
  border-radius: var(--r-md);
  color: var(--text-3);
  font-size: var(--t-base);
  text-decoration: none;
  cursor: pointer;
  transition:
    background var(--dur) var(--ease),
    color var(--dur) var(--ease),
    border-color var(--dur) var(--ease);
}
.nav-item:hover {
  background: var(--bg-subtle);
  color: var(--text-1);
}
.nav-item.active {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 20%, transparent);
  color: var(--accent-text);
  font-weight: 500;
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
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-top: 12px;
}
.health-card {
  padding: 9px 11px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--bg-elevated);
}
.health-top {
  display: flex;
  align-items: center;
  gap: 7px;
}
.health-title {
  font-size: var(--t-sm);
  font-weight: 500;
  color: var(--text-1);
}
.health-ep {
  margin-left: auto;
  font-size: 10px;
  color: var(--text-4);
}
.user-row {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 10px 6px 0;
  border-top: 1px solid var(--border);
}
.collapsed .user-row {
  flex-direction: column;
  padding-left: 0;
  padding-right: 0;
}
.avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  flex: none;
  border: 1px solid color-mix(in srgb, var(--accent) 32%, transparent);
  border-radius: 50%;
  background: var(--accent-soft);
  font-size: var(--t-xs);
  font-weight: 600;
  color: var(--accent-text);
}
.user-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  line-height: 1.25;
}
.user-name {
  font-size: var(--t-sm);
  color: var(--text-1);
  font-weight: 500;
}
.user-sub {
  font-size: 10.5px;
  color: var(--text-4);
}
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  flex: none;
  padding: 0;
  border: 1px solid transparent;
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
  border-color: var(--border);
  color: var(--text-1);
}
.icon-btn:focus-visible {
  outline: none;
  box-shadow: var(--ring);
}
</style>
