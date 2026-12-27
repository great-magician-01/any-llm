import { beforeEach, describe, expect, it } from 'vitest'
import router from './router'

describe('router auth guard', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('redirects unauthenticated users to /login', async () => {
    await router.push('/upstreams')
    expect(router.currentRoute.value.name).toBe('login')
  })

  it('lets authenticated users through to protected pages', async () => {
    localStorage.setItem('authed', '1')
    await router.push('/keys')
    expect(router.currentRoute.value.name).toBe('keys')
  })

  it('bounces authenticated users away from /login', async () => {
    localStorage.setItem('authed', '1')
    await router.push('/login')
    expect(router.currentRoute.value.name).toBe('dashboard')
  })
})

// 旧的 /glass 液态玻璃套件已合并为单一皮肤：历史书签必须落到对应页面，而不是 404
describe('router 旧 /glass 套件重定向', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('已登录：/glass 深链重定向到对应页面', async () => {
    localStorage.setItem('authed', '1')
    await router.push('/glass/keys')
    expect(router.currentRoute.value.name).toBe('keys')
    expect(router.currentRoute.value.path).toBe('/keys')
  })

  it('已登录：/glass 根路径落到 dashboard', async () => {
    localStorage.setItem('authed', '1')
    await router.push('/keys')
    await router.push('/glass')
    expect(router.currentRoute.value.name).toBe('dashboard')
  })

  it('未登录：/glass 深链先回登录页，并带 redirect', async () => {
    await router.push('/glass/usage')
    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query).toEqual({ redirect: '/usage' })
  })
})
