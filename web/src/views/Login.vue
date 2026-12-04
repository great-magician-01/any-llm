<script setup lang="ts">
import { ref } from 'vue'
import client from '@/api/client'
import BrandMark from '@/components/BrandMark.vue'
import ThemePicker from '@/components/ThemePicker.vue'
import { useLoginRedirect } from '@/composables/useLoginRedirect'
import { errText } from '@/utils/errText'

/** 深链被守卫弹到登录页时会带 ?redirect=，登录后跳回原目标；无深链时回概览页 */
const goAfterLogin = useLoginRedirect('/')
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
    // 区分「密码错误」与网络/服务端故障：一律显示密码错误会把运维问题
    // 误导成凭据问题（400/401 之外的失败不是用户输入的问题）。
    const status = (e as { response?: { status?: number } })?.response?.status
    error.value = status === 401 ? '密码错误' : '登录失败：' + errText(e)
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-page">
    <div class="login-card">
      <BrandMark :size="44" />
      <h1 class="login-title">any-llm</h1>
      <p class="login-sub">统一 LLM 网关 · 管理后台</p>
      <n-input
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
      <p class="login-foot">OpenAI / Anthropic 兼容 · 多上游聚合</p>
      <ThemePicker class="login-theme" />
    </div>
  </div>
</template>

<style scoped>
/* 登录页：纯色背景 + 一张描边卡片，没有光球、网格与渐变 */
.login-page {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 100vh;
  padding: 24px;
  background: var(--bg);
}
.login-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  width: min(360px, 100%);
  padding: 36px 32px 24px;
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: var(--r-xl);
  box-shadow: var(--shadow-pop);
}
.login-title {
  margin: 16px 0 0;
  font-size: var(--t-xl);
  font-weight: 600;
  color: var(--text-1);
  letter-spacing: -0.02em;
}
.login-sub {
  margin: 6px 0 24px;
  font-size: var(--t-base);
  color: var(--text-3);
}
.login-input {
  width: 100%;
}
.login-btn {
  margin-top: 12px;
  font-weight: 600;
}
.login-alert {
  margin-top: 12px;
  width: 100%;
}
.login-foot {
  margin: 20px 0 0;
  font-size: var(--t-xs);
  color: var(--text-4);
}
.login-theme {
  margin-top: 14px;
}
</style>
