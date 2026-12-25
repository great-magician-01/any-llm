<script setup lang="ts">
import { ref } from 'vue'
import client from '@/api/client'
import BrandMark from '@/components/BrandMark.vue'
import { THEMES } from '@/utils/themes'
import { useTheme } from '@/composables/useTheme'
import { useLoginRedirect } from '@/composables/useLoginRedirect'
import { errText } from '@/utils/errText'

/** 深链被守卫弹到登录页时会带 ?redirect=，登录后跳回原目标；无深链时回概览页 */
const goAfterLogin = useLoginRedirect('/')
const { theme, setTheme } = useTheme()
const password = ref('')
const loading = ref(false)
const error = ref('')

async function login() {
  loading.value = true
  error.value = ''
  try {
    await client.post('/login', { password: password.value })
    localStorage.setItem('authed', '1')
    await goAfterLogin()
  } catch (e) {
    // 区分「密码错误」与网络/服务端故障
    const status = (e as { response?: { status?: number } })?.response?.status
    error.value = status === 401 ? '密码错误' : '登录失败：' + errText(e)
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-page">
    <div class="login-grid-bg" aria-hidden="true"></div>
    <div class="login-card">
      <div class="login-accent-bar" aria-hidden="true"></div>
      <div class="login-brand-row">
        <BrandMark :size="44" />
      </div>
      <h1 class="login-title">any-llm</h1>
      <p class="login-sub">统一 LLM 网关 · 管理控制台</p>

      <label class="login-label" for="login-password">管理员密码</label>
      <n-input
        :input-props="{ id: 'login-password' }"
        v-model:value="password"
        type="password"
        size="large"
        placeholder="管理员密码"
        show-password-on="click"
        class="login-input"
        @keyup.enter="login"
      />
      <n-button type="primary" size="large" block :loading="loading" class="login-btn" @click="login">
        进入控制台
      </n-button>
      <n-alert v-if="error" type="error" :bordered="false" class="login-alert">
        {{ error }}
      </n-alert>

      <div class="login-theme-block">
        <div class="login-theme-caption">选择外观主题</div>
        <div class="login-theme-pills" role="radiogroup" aria-label="界面主题">
          <button
            v-for="t in THEMES"
            :key="t.id"
            type="button"
            class="theme-pill"
            :class="{ on: theme === t.id }"
            role="radio"
            :aria-checked="theme === t.id"
            @click="setTheme(t.id)"
          >
            <span class="pill-dot" :style="{ background: t.css.accent }"></span>
            {{ t.name }}
          </button>
        </div>
      </div>

      <div class="login-tags">
        <span class="login-tag mono">OpenAI Compatible</span>
        <span class="login-tag mono">Anthropic</span>
        <span class="login-tag mono">Responses</span>
      </div>
    </div>
    <div class="login-foot-note mono">any-llm gateway · 单二进制部署 · OpenAI / Anthropic 兼容</div>
  </div>
</template>

<style scoped>
/* 登录页：细线网格背景 + 卡片内联主题选择，遵守单一视觉语言（无径向光晕） */
.login-page {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-height: 100vh;
  padding: 24px;
  background: var(--bg);
  overflow: hidden;
}
.login-grid-bg {
  position: absolute;
  inset: 0;
  pointer-events: none;
  background-image:
    linear-gradient(to right, var(--border) 1px, transparent 1px),
    linear-gradient(to bottom, var(--border) 1px, transparent 1px);
  background-size: 44px 44px;
  opacity: 0.45;
}
.login-card {
  position: relative;
  display: flex;
  flex-direction: column;
  width: min(392px, 100%);
  padding: 32px 32px 24px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-strong);
  border-radius: var(--r-xl);
  box-shadow: var(--shadow-pop);
}
.login-accent-bar {
  width: 44px;
  height: 3px;
  border-radius: 3px;
  background: var(--accent);
  margin: 0 auto 20px;
}
.login-brand-row {
  display: flex;
  justify-content: center;
}
.login-title {
  margin: 14px 0 4px;
  text-align: center;
  font-size: 24px;
  font-weight: 650;
  color: var(--text-1);
  letter-spacing: -0.03em;
}
.login-sub {
  margin: 0 0 24px;
  text-align: center;
  font-size: var(--t-base);
  color: var(--text-3);
}
.login-label {
  display: block;
  margin-bottom: 7px;
  font-size: var(--t-sm);
  font-weight: 500;
  color: var(--text-2);
}
.login-btn {
  margin-top: 14px;
  font-weight: 600;
  height: 40px;
}
.login-alert {
  margin-top: 12px;
  width: 100%;
}
.login-theme-block {
  margin-top: 24px;
  padding-top: 18px;
  border-top: 1px solid var(--border);
}
.login-theme-caption {
  margin-bottom: 10px;
  text-align: center;
  font-size: var(--t-xs);
  color: var(--text-4);
}
.login-theme-pills {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 6px;
}
.theme-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--border);
  background: transparent;
  color: var(--text-2);
  font-size: var(--t-sm);
  cursor: pointer;
  transition: background var(--dur) var(--ease), border-color var(--dur) var(--ease);
}
.theme-pill:hover {
  background: var(--bg-subtle);
  color: var(--text-1);
}
.theme-pill.on {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 36%, transparent);
  color: var(--text-1);
  font-weight: 500;
}
.pill-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
}
.login-tags {
  margin-top: 20px;
  display: flex;
  justify-content: center;
  flex-wrap: wrap;
  gap: 6px;
}
.login-tag {
  padding: 2px 7px;
  border-radius: 5px;
  border: 1px solid var(--border);
  font-size: 10.5px;
  color: var(--text-4);
}
.login-foot-note {
  position: relative;
  margin-top: 20px;
  font-size: 11px;
  color: var(--text-4);
}
</style>
