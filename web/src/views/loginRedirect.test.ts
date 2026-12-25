/**
 * 登录页的落点契约：
 *   - 带 \`?redirect=\` 时登录成功要回到原目标（深链分享、会话过期回来都靠它）；
 *   - 没有 redirect 时回默认落地页 /dashboard；
 *   - 开放重定向必须被挡住：\`//evil.com\`（协议相对 URL）、\`https://evil.com\`、
 *     \`/\\evil.com\`（部分浏览器把 '\\' 当 '/'）一律回落默认页，绝不跳外站；
 *   - 登录失败时不跳转，并显示「密码错误」。
 *
 * 这是路由守卫与登录页之间的回归网：守卫负责把原目标写进 \`?redirect=\`，
 * 登录页负责安全消费。
 */
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import naive from 'naive-ui'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { bodyHas, clickButton, flush } from '@/test/ui'
import Login from './Login.vue'
import type { AnyWrapper } from '@/test/ui'

let api: ApiMock
let router: Router
let wrapper: AnyWrapper | null = null

/** 只挂登录页与它可能跳去的落点；'/' 按真实路由那样重定向到 dashboard */
function makeRouter(): Router {
  const blank = { template: '<div />' }
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', redirect: '/dashboard' },
      { path: '/login', name: 'login', component: Login },
      { path: '/dashboard', name: 'dashboard', component: blank },
      { path: '/usage', name: 'usage', component: blank },
    ],
  })
}

async function mountLoginAt(initial: string): Promise<void> {
  router = makeRouter()
  await router.push(initial)
  await router.isReady()
  wrapper = mount(Login as any, { global: { plugins: [naive, router] }, attachTo: document.body })
  await flush()
}

/** 填密码并点「进入控制台」 */
async function submitLogin(password = 'admin'): Promise<void> {
  await wrapper!.find('input').setValue(password)
  await clickButton('进入控制台')
  await flush()
}

beforeEach(() => {
  api = createApiMock().install()
  localStorage.clear()
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  api.restore()
  document.body.innerHTML = ''
})

describe('登录页落点', () => {
  it('带 ?redirect= 时登录后回到原目标（含 query）', async () => {
    api.on('post', '/login', { data: { ok: true } })
    await mountLoginAt('/login?redirect=%2Fusage%3Frange%3D7d')

    await submitLogin('s3cret')

    expect(router.currentRoute.value.fullPath).toBe('/usage?range=7d')
    // 顺带钉住提交体：密码要真的发出去
    expect(api.callsTo('post', '/login')).toHaveLength(1)
    expect(api.callsTo('post', '/login')[0].data).toEqual({ password: 's3cret' })
  })

  it('没有 redirect 时回默认落地页', async () => {
    api.on('post', '/login', { data: { ok: true } })
    await mountLoginAt('/login')

    await submitLogin()

    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it.each([
    ['//evil.com', '协议相对 URL'],
    ['https://evil.com', '绝对 URL'],
    ['/\\evil.com', '反斜杠变体'],
  ])('开放重定向被挡住：%s（%s）', async (redirect) => {
    api.on('post', '/login', { data: { ok: true } })
    await mountLoginAt('/login?redirect=' + encodeURIComponent(redirect))

    await submitLogin()

    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it('登录失败不跳转并提示密码错误', async () => {
    api.on('post', '/login', { status: 401, data: { error: 'wrong password' } })
    await mountLoginAt('/login?redirect=%2Fusage')

    await submitLogin('wrong')

    expect(router.currentRoute.value.name).toBe('login')
    expect(bodyHas('密码错误')).toBe(true)
  })

  // 规则：naive-ui 的 NInput 不把 $attrs 透传到内部 input，id 必须走 inputProps；
  // 否则 <label for> 指向根 div，点击标签不聚焦、读屏也无法关联
  it('管理员密码标签与密码输入框通过 id 关联', async () => {
    await mountLoginAt('/login')
    expect(wrapper!.find('label[for="login-password"]').exists()).toBe(true)
    expect(wrapper!.find('input#login-password').exists()).toBe(true)
  })
})
