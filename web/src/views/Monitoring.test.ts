import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Monitoring from './Monitoring.vue'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { bodyHas, flush, mountPage } from '@/test/ui'
import { resetMessages } from '@/test/naiveMessage'

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  const { messageApi } = await import('@/test/naiveMessage')
  return { ...actual, useMessage: () => messageApi }
})

const response = {
  window: '1h',
  from: '2026-11-29T12:32:00+08:00',
  to: '2026-11-29T13:32:00+08:00',
  request_count: 4,
  ok_count: 3,
  error_count: 1,
  error_rate: 0.25,
  avg_duration_ms: 250,
  p50_duration_ms: 200,
  p95_duration_ms: 1000,
  p99_duration_ms: 1000,
  histogram: [
    { label: '≤100 ms', upper_ms: 100, count: 1 },
    { label: '100–300 ms', upper_ms: 300, count: 2 },
    { label: '300–500 ms', upper_ms: 500, count: 0 },
    { label: '0.5–1 s', upper_ms: 1000, count: 1 },
    { label: '1–2 s', upper_ms: 2000, count: 0 },
    { label: '2–5 s', upper_ms: 5000, count: 0 },
    { label: '5–10 s', upper_ms: 10000, count: 0 },
    { label: '>10 s', upper_ms: 0, count: 0 },
  ],
  trend: [{ start: '2026-11-29T13:30:00+08:00', request_count: 4, error_count: 1 }],
  upstreams: [
    {
      upstream_id: 1, upstream_name: 'busy-up', request_count: 4, ok_count: 3, error_count: 1,
      error_rate: 0.25, avg_duration_ms: 250, p50_duration_ms: 200, p95_duration_ms: 1000,
      p99_duration_ms: 1000, in_flight: 3, max_concurrent: 5, cooling_count: 1,
    },
    {
      upstream_id: 2, upstream_name: 'idle-up', request_count: 0, ok_count: 0, error_count: 0,
      error_rate: 0, avg_duration_ms: 0, p50_duration_ms: 0, p95_duration_ms: 0,
      p99_duration_ms: 0, in_flight: 1, max_concurrent: 0, cooling_count: 0,
    },
  ],
  cooldowns: [{
    upstream_id: 1, upstream_name: 'busy-up', model: 'model-x',
    until: '2026-11-29T13:33:00+08:00', remaining_ms: 42000,
  }],
}

let api: ApiMock
let wrapper: ReturnType<typeof mountPage> | null = null

beforeEach(() => {
  resetMessages()
  api = createApiMock().install()
  api.on('get', '/metrics', { data: response })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  api.restore()
})

describe('运行监控页', () => {
  it('展示历史指标、上游并发和具体冷却候选', async () => {
    wrapper = mountPage(Monitoring)
    await flush()

    expect(api.callsTo('get', '/metrics')).toHaveLength(1)
    expect(api.callsTo('get', '/metrics')[0].params).toEqual({ window: '1h' })
    for (const text of [
      '运行监控', '25.0%', '250 ms', '1.00 s', 'busy-up', '3 / 5', '60%',
      'idle-up', '1 / 不限', '1 个候选', 'model-x', '约 42 秒',
    ]) {
      expect(bodyHas(text), `页面应包含 ${text}`).toBe(true)
    }
  })

  it('切换时间窗口会按新参数重新查询', async () => {
    wrapper = mountPage(Monitoring)
    await flush()

    // 时间窗口改用共享的 .seg 分段控件（不再是 n-radio-button）
    const buttons = wrapper.findAll('.seg > button')
    const day = buttons.find((el) => el.text().includes('24 小时'))
    expect(day).toBeDefined()
    await day!.trigger('click')
    await flush()

    const calls = api.callsTo('get', '/metrics')
    expect(calls).toHaveLength(2)
    expect(calls[1].params).toEqual({ window: '24h' })
  })
})
