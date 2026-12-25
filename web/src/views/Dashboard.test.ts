/**
 * 「概览」页的组件测试。
 *
 * 守的规则：
 *   - 「复制 Base URL」必须走共享的 useClipboard（HTTP + 非 localhost 的局域网部署下
 *     navigator.clipboard 不存在，只能退回 execCommand 才能真正复制成功——直接调
 *     navigator.clipboard.writeText 会永远弹「复制失败」）；
 *   - 复制成功/失败的提示都要带上 Base URL 原文：失败时用户得知道该手动复制什么。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Dashboard from './Dashboard.vue'
// ?raw 取源码做防回归断言（vite/client 已声明 *?raw 模块）
import SRC from './Dashboard.vue?raw'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { clickButton, flush, mountPage } from '@/test/ui'
import { messagesOf, resetMessages } from '@/test/naiveMessage'

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  const { messageApi } = await import('@/test/naiveMessage')
  return { ...actual, useMessage: () => messageApi }
})

const clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
const execDescriptor = Object.getOwnPropertyDescriptor(document, 'execCommand')

const zeroTotals = () => ({ request_count: 0, total_tokens: 0, ok_count: 0, error_count: 0 })
const overview = (overrides: Record<string, any> = {}) => ({
  today: zeroTotals(),
  month: zeroTotals(),
  all_time: zeroTotals(),
  models: [],
  daily: [],
  upstream_totals: [],
  ...overrides,
})

/** /api/admin/metrics 最小响应（Dashboard 只读 p95_duration_ms 与 upstreams[].in_flight） */
const metricsResp = () => ({
  window: '1h', from: '', to: '', request_count: 0, ok_count: 0, error_count: 0, error_rate: 0,
  avg_duration_ms: 0, p50_duration_ms: 0, p95_duration_ms: 120, p99_duration_ms: 0,
  histogram: [], trend: [], upstreams: [], cooldowns: [],
})

/** 概览首屏：一个聚合请求 + 上游 + 密钥 + 余额快照。 */
function baseRoutes(api: ApiMock) {
  api.on('get', '/usage/overview', { data: overview() })
  api.on('get', '/upstreams', { data: { data: [] } })
  api.on('get', '/keys', { data: { data: [] } })
  api.on('get', '/balances', { data: { data: [] } })
}

let api: ApiMock
let wrapper: ReturnType<typeof mountPage> | null = null

beforeEach(() => {
  resetMessages()
  api = createApiMock().install()
  // 模拟「HTTP + 非 localhost」的部署（内网/局域网访问就是这样）：剪贴板 API 不可用
  Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true, writable: true })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  api.restore()
  if (clipboardDescriptor) Object.defineProperty(navigator, 'clipboard', clipboardDescriptor)
  else delete (navigator as any).clipboard
  if (execDescriptor) Object.defineProperty(document, 'execCommand', execDescriptor)
  else delete (document as any).execCommand
})

/**
 * 让 execCommand('copy') 照浏览器行为同步触发一次 copy 事件，
 * 返回 setData 供断言「剪贴板里真的写进去了」。
 */
function stubExecCommand(fireCopyEvent: boolean) {
  const setData = vi.fn()
  Object.defineProperty(document, 'execCommand', {
    value: () => {
      if (fireCopyEvent) {
        const event = new Event('copy') as Event & { clipboardData: unknown }
        event.clipboardData = { setData }
        document.dispatchEvent(event)
      }
      return true
    },
    configurable: true,
    writable: true,
  })
  return setData
}

async function open() {
  baseRoutes(api)
  wrapper = mountPage(Dashboard)
  await flush()
}

describe('Dashboard 页', () => {
  it('首屏只请求聚合接口，不再重复汇总或逐上游拉取', async () => {
    await open()

    expect(api.callsTo('get', '/usage/overview')).toHaveLength(1)
    expect(api.callsTo('get', '/usage/summary')).toHaveLength(0)
    expect(api.callsTo('get', '/usage/daily')).toHaveLength(0)
    expect(api.calls.filter((c) => c.url.startsWith('/usage/upstream/'))).toHaveLength(0)
  })

  it('直接使用聚合结果，并给无用量记录的上游补零', async () => {
    api.on('get', '/usage/overview', {
      data: overview({
        today: { request_count: 3, total_tokens: 42, ok_count: 2, error_count: 1 },
        month: { request_count: 4, total_tokens: 50, ok_count: 3, error_count: 1 },
        all_time: { request_count: 5, total_tokens: 60, ok_count: 4, error_count: 1 },
        models: [{ group_key: 'model-top', request_count: 1, total_tokens: 42, ok_count: 1, error_count: 0 }],
        upstream_totals: [{ upstream_id: 1, daily_tokens: 12, monthly_tokens: 34 }],
      }),
    })
    api.on('get', '/upstreams', {
      data: {
        data: [
          { id: 1, name: 'with-usage', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 },
          { id: 2, name: 'without-usage', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 },
        ],
      },
    })
    api.on('get', '/keys', { data: { data: [] } })
    api.on('get', '/balances', { data: { data: [] } })

    wrapper = mountPage(Dashboard)
    await flush()

    const text = wrapper.text()
    expect(text).toContain('model-top')
    expect(text).toContain('with-usage')
    expect(text).toContain('日 12')
    expect(text).toContain('月 34')
    expect(text).toContain('without-usage')
    expect(text).toContain('日 0')
    expect(text).toContain('月 0')
    expect(text).not.toContain('日 —')
    expect(text).not.toContain('月 —')
  })

  // 规则：剪贴板 API 不可用（局域网 HTTP）时点「复制 Base URL」必须退回 execCommand
  // 复制成功，不能直接弹复制失败
  it('剪贴板 API 不可用时仍能复制 Base URL（退回 execCommand）', async () => {
    const setData = stubExecCommand(true)
    await open()

    await clickButton('复制 Base URL')

    const expected = window.location.origin + '/v1'
    expect(setData).toHaveBeenCalledWith('text/plain', expected)
    expect(messagesOf('warning')).toHaveLength(0)
    expect(messagesOf('success')).toContain('已复制：' + expected)
    // 回退用的临时 textarea 用完必须摘掉
    expect(document.querySelector('textarea')).toBeNull()
  })

  // 规则：回退也失败时提示手动复制，并且必须带上 Base URL 原文
  it('回退也失败时提示手动复制并带上 Base URL', async () => {
    stubExecCommand(false)
    await open()

    await clickButton('复制 Base URL')

    const expected = window.location.origin + '/v1'
    expect(messagesOf('error')).toContain('复制失败，请手动复制：' + expected)
    expect(document.querySelector('textarea')).toBeNull()
  })

  // 规则：概览的「上游用量」和「余额/额度」卡片只展示启用中的上游——
  // 已禁用代表下线观察，不应再占概览版面（过期的仍显示，续期即恢复服务）
  it('上游用量与余额/额度卡片隐藏已禁用的上游', async () => {
    api.on('get', '/usage/overview', {
      data: overview({
        upstream_totals: [
          { upstream_id: 1, daily_tokens: 100, monthly_tokens: 200 },
          { upstream_id: 2, daily_tokens: 5, monthly_tokens: 6 },
        ],
      }),
    })
    api.on('get', '/keys', { data: { data: [] } })
    api.on('get', '/upstreams', {
      data: {
        data: [
          { id: 1, name: 'up-enabled', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 },
          { id: 2, name: 'up-disabled', enabled: false, daily_token_limit: 0, monthly_token_limit: 0 },
        ],
      },
    })
    const snapshot = (id: number, upstreamId: number, name: string) => ({
      id,
      upstream_id: upstreamId,
      upstream_name: name,
      vendor: 'deepseek',
      payload: {
        kind: 'balance',
        is_available: true,
        balances: [{ currency: 'CNY', total: '169.29', granted: '0', topped_up: '169.29' }],
      },
      created_at: new Date().toISOString(),
    })
    api.on('get', '/balances', { data: { data: [snapshot(11, 1, 'up-enabled'), snapshot(12, 2, 'up-disabled')] } })

    wrapper = mountPage(Dashboard)
    await flush()

    const text = wrapper.text()
    expect(text).toContain('up-enabled')
    expect(text).not.toContain('up-disabled')
  })

  // 规则：余额/额度看板的额度型快照展示各窗口，Kimi 快照还要展示加油包
  // 余额与本月已用/上限（后端归一化的 extra_usage 字段）
  it('余额/额度看板展示额度窗口与 Kimi 加油包余额/本月用量', async () => {
    api.on('get', '/usage/overview', { data: overview() })
    api.on('get', '/keys', { data: { data: [] } })
    api.on('get', '/upstreams', {
      data: { data: [{ id: 1, name: 'kimi', enabled: true, daily_token_limit: 0, monthly_token_limit: 0 }] },
    })
    api.on('get', '/balances', {
      data: {
        data: [{
          id: 1,
          upstream_id: 1,
          upstream_name: 'kimi',
          vendor: 'kimi-coding',
          payload: {
            kind: 'quota',
            windows: [
              { id: 'five_hour', used_percent: '10.0', reset_at: '2030-01-02T03:04:05+08:00' },
              { id: 'monthly', used_percent: '40.0' },
            ],
            extra_usage: {
              currency: 'CNY', balance: '175.00', total: '200.00',
              monthly_used: '50.00', monthly_limit: '100.00', monthly_limit_enabled: true,
            },
          },
          created_at: new Date().toISOString(),
        }],
      },
    })

    wrapper = mountPage(Dashboard)
    await flush()

    const text = (wrapper.text()).replace(/\s+/g, ' ')
    expect(text).toContain('5h 已用 10.0%')
    expect(text).toContain('月 已用 40.0%')
    expect(text).toContain('加油包 ¥175.00（本月已用 ¥50.00 / ¥100.00）')
  })


  // 规则：实时并发「上限」只统计网关实际会调度的上游（启用且未过期）；
  // max_concurrent=0 语义是「不限」，任一启用上游不限时整体显示不限
  it('实时并发：上限只统计启用且未过期上游，0 并发显示不限', async () => {
    const mountWith = async (list: any[]) => {
      api.on('get', '/usage/overview', { data: overview() })
      api.on('get', '/keys', { data: { data: [] } })
      api.on('get', '/balances', { data: { data: [] } })
      api.on('get', '/metrics', { data: metricsResp() })
      api.on('get', '/upstreams', { data: { data: list } })
      wrapper = mountPage(Dashboard)
      await flush()
      return wrapper.text()
    }

    let text = await mountWith([
      { id: 1, name: 'finite', enabled: true, max_concurrent: 100, daily_token_limit: 0, monthly_token_limit: 0 },
      { id: 2, name: 'off', enabled: false, max_concurrent: 500, daily_token_limit: 0, monthly_token_limit: 0 },
      { id: 3, name: 'expired', enabled: true, expires_at: '2000-01-01T00:00:00+08:00', max_concurrent: 500, daily_token_limit: 0, monthly_token_limit: 0 },
    ])
    expect(text).toContain('上限 100')

    wrapper!.unmount()
    wrapper = null
    api.restore()
    api = createApiMock().install()
    text = await mountWith([
      { id: 1, name: 'unlimited', enabled: true, max_concurrent: 0, daily_token_limit: 0, monthly_token_limit: 0 },
      { id: 2, name: 'finite', enabled: true, max_concurrent: 100, daily_token_limit: 0, monthly_token_limit: 0 },
    ])
    expect(text).toContain('上限 不限')

    wrapper!.unmount()
    wrapper = null
    api.restore()
    api = createApiMock().install()
    text = await mountWith([
      { id: 1, name: 'off', enabled: false, max_concurrent: 100, daily_token_limit: 0, monthly_token_limit: 0 },
    ])
    expect(text).toContain('上限 0')
  })

  // 规则：/usage/overview 的 daily 是固定 370 天零填充窗口（长度恒 > 0），
  // 趋势图空态必须按「是否有调用数据」判断，不能按 daily.length
  it('趋势图：零填充的全 0 daily 显示空态，有数据时才渲染柱图', async () => {
    const dayStat = (day: string, total: number) => ({
      day, request_count: total > 0 ? 1 : 0, total_tokens: total, prompt_tokens: total, completion_tokens: 0,
      cache_read_tokens: 0, cache_creation_tokens: 0, reasoning_tokens: 0, ok_count: total > 0 ? 1 : 0, error_count: 0,
    })
    const post = (daily: any[]) => ({
      today: zeroTotals(), month: zeroTotals(), all_time: zeroTotals(), models: [], daily, upstream_totals: [],
    })
    api.on('get', '/usage/overview', { data: post(Array.from({ length: 370 }, () => dayStat('2026-12-01T00:00:00+08:00', 0))) })
    api.on('get', '/upstreams', { data: { data: [] } })
    api.on('get', '/keys', { data: { data: [] } })
    api.on('get', '/balances', { data: { data: [] } })
    wrapper = mountPage(Dashboard)
    await flush()
    expect(wrapper.text()).toContain('暂无每日趋势数据')

    wrapper.unmount()
    wrapper = null
    api.restore()
    api = createApiMock().install()
    api.on('get', '/usage/overview', { data: post([dayStat('2026-12-01T00:00:00+08:00', 42)]) })
    api.on('get', '/upstreams', { data: { data: [] } })
    api.on('get', '/keys', { data: { data: [] } })
    api.on('get', '/balances', { data: { data: [] } })
    wrapper = mountPage(Dashboard)
    await flush()
    expect(wrapper.text()).not.toContain('暂无每日趋势数据')
  })

  // 规则：「本月 Token」卡的迷你趋势只取当前自然月的日桶，不能与「今日 Token」
  // 复用同一段「近 14 天」数据（此前两条 spark 表达式完全相同）
  it('本月 Token 迷你趋势只取当前自然月的日桶', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-25T12:00:00Z'))
    try {
      const dayStat = (day: string, total: number) => ({
        day, request_count: 1, total_tokens: total, prompt_tokens: total, completion_tokens: 0,
        cache_read_tokens: 0, cache_creation_tokens: 0, reasoning_tokens: 0, ok_count: 1, error_count: 0,
      })
      const daily = [
        dayStat(new Date(Date.UTC(2026, 10, 25, 12)).toISOString(), 100),
        dayStat(new Date(Date.UTC(2026, 10, 26, 12)).toISOString(), 90),
        dayStat(new Date(Date.UTC(2026, 11, 10, 12)).toISOString(), 10),
        dayStat(new Date(Date.UTC(2026, 11, 11, 12)).toISOString(), 20),
        dayStat(new Date(Date.UTC(2026, 11, 12, 12)).toISOString(), 30),
      ]
      api.on('get', '/usage/overview', { data: { today: zeroTotals(), month: zeroTotals(), all_time: zeroTotals(), models: [], daily, upstream_totals: [] } })
      api.on('get', '/upstreams', { data: { data: [] } })
      api.on('get', '/keys', { data: { data: [] } })
      api.on('get', '/balances', { data: { data: [] } })
      wrapper = mountPage(Dashboard)
      await flush()

      const cards = Array.from(document.body.querySelectorAll('.stat-card')) as HTMLElement[]
      const sparkOf = (label: string) => {
        const c = cards.find((el) => (el.querySelector('.stat-label')?.textContent ?? '').includes(label))
        return c?.querySelector('polyline')?.getAttribute('points') ?? ''
      }
      const todaySpark = sparkOf('今日 Token')
      const monthSpark = sparkOf('本月 Token')
      expect(todaySpark).not.toBe('')
      expect(monthSpark).not.toBe('')
      expect(monthSpark).not.toBe(todaySpark)
    } finally {
      vi.useRealTimers()
    }
  })

  // 规则：复制必须走共享的 useClipboard——直接调 navigator.clipboard 在
  // HTTP + 非 localhost 的部署下会永远弹「复制失败」（历史上私藏过实现）
  it('从共享的 useClipboard 复制，不私藏剪贴板实现', () => {
    expect(SRC, '必须引入共享的 useClipboard').toContain("from '@/composables/useClipboard'")
    expect(SRC, '必须调用 useClipboard()').toContain('useClipboard()')
    expect(SRC, '不允许直接调用剪贴板 API 写文本').not.toContain('navigator.clipboard.writeText')
    expect(SRC, '不允许私藏 execCopy 回退实现').not.toContain('function execCopy')
  })
})
