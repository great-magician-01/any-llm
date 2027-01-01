/**
 * 路由层还缺的契约（router.test.ts 只覆盖了登录态跳转与 /glass 重定向）。
 *
 * 守的规则：
 *   - \`/\` 落到 dashboard（不是空白页）；
 *   - 业务页面集合完整（加页面漏注册 = 回归）；
 *   - 未登录深链必须把原目标带进 \`?redirect=\`（登录后要回得去），落地页除外；
 *   - 登录成功后用来防重载循环的 sessionStorage 标记，每次导航都要清掉。
 */
import { beforeEach, describe, expect, it } from 'vitest'
import router from './router'

/** 全部业务页面（不含 login） */
const BUSINESS_PAGES = [
  'dashboard',
  'upstreams',
  'aliases',
  'models',
  'keys',
  'usage',
  'monitoring',
  'bills',
  'conversations',
]

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

describe('router 根路径与业务页面', () => {
  // 注意：vue-router 对「导航到当前所在位置」会直接返回重复导航、跳过守卫，
  // 所以每个用例先把落点挪开，再访问 '/'（否则断言的是上一次用例的残留状态）。
  it('已登录访问 / 重定向到 dashboard', async () => {
    localStorage.setItem('authed', '1')
    await router.push('/keys')
    await router.push('/')

    expect(router.currentRoute.value.name).toBe('dashboard')
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it('未登录访问 / 仍先落到登录页', async () => {
    await router.push('/keys') // 未登录 → 被弹回 login
    await router.push('/')

    expect(router.currentRoute.value.name).toBe('login')
  })

  it('每个业务页面都注册了命名路由', () => {
    const names = router.getRoutes().map((r) => r.name).filter(Boolean)
    for (const page of BUSINESS_PAGES) {
      expect(names, '缺少路由 ' + page).toContain(page)
    }
  })

  it('登录页可解析', () => {
    expect(router.resolve('/login').name).toBe('login')
  })

  // 规则：登录成功后用来防重载循环的 sessionStorage 标记，每次导航都要清掉
  it('afterEach 清掉「动态 import 失败已重载」标记', async () => {
    localStorage.setItem('authed', '1')
    sessionStorage.setItem('reloaded-on-import-fail', '1')
    await router.push('/dashboard')

    expect(sessionStorage.getItem('reloaded-on-import-fail')).toBeNull()
  })
})

describe('router 未登录深链', () => {
  // 规则：未登录深链不能丢目标——守卫把 fullPath（含 query）写进 ?redirect=，
  // 登录页消费后跳回去。深链分享、会话过期回来都靠这条。
  it('未登录访问深链时把原目标带进 ?redirect=', async () => {
    await router.push('/usage?range=7d')

    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query).toEqual({ redirect: '/usage?range=7d' })
  })

  // 规则：目标是落地页时不该在 URL 上挂没意义的 redirect
  // （根路径在守卫之前就被重定向规则解析成了 dashboard）
  it('未登录访问根路径/落地页时不带 redirect', async () => {
    await router.push('/keys') // 先挪开，否则 push('/') 会被当作重复导航跳过
    await router.push('/')
    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query).toEqual({})

    await router.push('/dashboard')
    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query).toEqual({})
  })

  // 规则：有会话时深链（含 query）要原样直达，不能被守卫改写
  it('已登录时深链正常直达（不经过登录页）', async () => {
    localStorage.setItem('authed', '1')
    await router.push('/usage?range=7d')

    expect(router.currentRoute.value.name).toBe('usage')
    expect(router.currentRoute.value.query).toEqual({ range: '7d' })
  })
})
