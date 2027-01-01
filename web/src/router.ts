import { createRouter, createWebHashHistory } from 'vue-router'
import Login from '@/views/Login.vue'

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/login', name: 'login', component: Login },
    {
      path: '/',
      component: () => import('@/views/Layout.vue'),
      children: [
        { path: '', redirect: '/dashboard' },
        { path: 'dashboard', name: 'dashboard', component: () => import('@/views/Dashboard.vue') },
        { path: 'upstreams', name: 'upstreams', component: () => import('@/views/Upstreams.vue') },
        { path: 'aliases', name: 'aliases', component: () => import('@/views/Aliases.vue') },
        { path: 'models', name: 'models', component: () => import('@/views/Models.vue') },
        { path: 'keys', name: 'keys', component: () => import('@/views/Keys.vue') },
        { path: 'usage', name: 'usage', component: () => import('@/views/Usage.vue') },
        { path: 'monitoring', name: 'monitoring', component: () => import('@/views/Monitoring.vue') },
        { path: 'bills', name: 'bills', component: () => import('@/views/Bills.vue') },
        { path: 'conversations', name: 'conversations', component: () => import('@/views/Conversations.vue') },
      ],
    },
    // 旧的 /glass 液态玻璃套件已合并为单一皮肤：历史书签与深链重定向到对应页面，
    // 而不是 404（query 原样带过去）。
    { path: '/glass', redirect: '/' },
    {
      path: '/glass/:pathMatch(.*)*',
      redirect: (to) => ({
        path: '/' + (to.params.pathMatch as string[]).join('/'),
        query: to.query,
      }),
    },
  ],
})

router.beforeEach((to) => {
  // Session cookie is HttpOnly, so JS cannot read it; use a localStorage flag
  // set on login as a UI hint. Real auth is still enforced by the API (401).
  const hasSession = localStorage.getItem('authed') === '1'
  if (to.name !== 'login' && !hasSession) {
    // 深链（含 query/hash）不能丢：带上 ?redirect= 让登录后回到用户本来要去的
    // 页面。目标是落地页时不必带——根路径在守卫之前就被重定向规则解析成了
    // dashboard，带上只会让 URL 变脏。
    if (to.fullPath === '/dashboard' || to.fullPath === '/') {
      return { name: 'login' }
    }
    return { name: 'login', query: { redirect: to.fullPath } }
  }
  if (to.name === 'login' && hasSession) {
    return { name: 'dashboard' }
  }
})

// A stale index.html (cached by the browser) may reference chunk files with
// old hashes that no longer exist on the server. Vue Router surfaces the
// failed dynamic import as a navigation error; reload once to fetch the
// fresh index.html. The sessionStorage flag prevents a reload loop when the
// chunk is genuinely missing.
router.onError((error) => {
  if (error?.message?.includes('Failed to fetch dynamically imported module')) {
    const flag = 'reloaded-on-import-fail'
    if (!sessionStorage.getItem(flag)) {
      sessionStorage.setItem(flag, '1')
      window.location.reload()
    }
  }
})

router.afterEach(() => {
  sessionStorage.removeItem('reloaded-on-import-fail')
})

export default router
