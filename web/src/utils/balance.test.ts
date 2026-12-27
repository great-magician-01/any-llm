import { describe, it, expect } from 'vitest'
import { parsePayload, balanceView, balanceSummary, balanceTooltip, formatFetchedAt } from './balance'
import { formatTime, localISO } from './format'
import type { BalanceSnapshot } from '../api/balances'

function snap(payload: unknown, vendor = 'kimi-coding'): BalanceSnapshot {
  return { id: 1, upstream_id: 1, upstream_name: 'kimi', vendor, payload: payload as any, created_at: '2026-09-12T21:14:23+08:00' }
}

describe('parsePayload', () => {
  it('接受对象或 JSON 字符串', () => {
    expect(parsePayload(snap({ kind: 'quota', windows: [] }))).toEqual({ kind: 'quota', windows: [] })
    expect(parsePayload(snap('{"kind":"quota","windows":[]}'))).toEqual({ kind: 'quota', windows: [] })
  })
  it('非法字符串返回 null', () => {
    expect(parsePayload(snap('not json'))).toBeNull()
  })
})

describe('balanceView', () => {
  it('balance 快照格式化为金额', () => {
    const v = balanceView(snap({ kind: 'balance', is_available: true, balances: [{ currency: 'CNY', total: '155.70', granted: '0.00', topped_up: '155.70' }] }, 'deepseek'))
    expect(v).toEqual({ kind: 'balance', text: '¥155.70' })
  })

  it('quota 快照按固定顺序输出窗口，重置时间转本地紧凑格式', () => {
    const v = balanceView(snap({
      kind: 'quota',
      windows: [
        { id: 'weekly', used_percent: '13.0', reset_at: '2026-09-17T01:02:51Z' },
        { id: 'five_hour', used_percent: '15.0', reset_at: '2026-09-11T19:02:51Z' },
      ],
    }))
    expect(v?.kind).toBe('quota')
    if (v?.kind !== 'quota') return
    // five_hour 排在 weekly 前；UTC 转本地（测试环境时区未知，只校验格式）
    expect(v.windows.map(w => w.id)).toEqual(['five_hour', 'weekly'])
    expect(v.windows[0]).toMatchObject({ label: '5h', percent: '15.0', missing: false })
    expect(v.windows[0].reset).toMatch(/^\d{2}:\d{2}$/)
    expect(v.windows[1].reset).toMatch(/^\d{1,2}-\d{1,2}$/)
  })

  it('kimi-coding 缺 five_hour 窗口时补占位行', () => {
    const v = balanceView(snap({ kind: 'quota', windows: [{ id: 'weekly', used_percent: '13.0', reset_at: '2026-09-17T01:02:51Z' }] }))
    if (v?.kind !== 'quota') throw new Error('expected quota')
    expect(v.windows).toHaveLength(2)
    expect(v.windows[0]).toMatchObject({ id: 'five_hour', percent: null, missing: true })
  })

  it('非 kimi-coding 不补占位行', () => {
    const v = balanceView(snap({ kind: 'quota', windows: [{ id: 'weekly', used_percent: '13.0' }] }, 'other'))
    if (v?.kind !== 'quota') throw new Error('expected quota')
    expect(v.windows).toHaveLength(1)
  })

  it('空 windows 返回 null', () => {
    expect(balanceView(snap({ kind: 'quota', windows: [] }))).toBeNull()
    expect(balanceView(undefined)).toBeNull()
  })
})

describe('balanceSummary', () => {
  it('quota 摘要带紧凑重置时间', () => {
    const s = balanceSummary(snap({
      kind: 'quota',
      windows: [
        { id: 'five_hour', used_percent: '15.0', reset_at: '2026-09-11T19:02:51Z' },
        { id: 'weekly', used_percent: '13.0', reset_at: '2026-09-17T01:02:51Z' },
      ],
    }))
    expect(s).toMatch(/^5h 15\.0%（\d{2}:\d{2} 重置） · 周 13\.0%（\d{1,2}-\d{1,2} 重置）$/)
  })

  it('无重置时间的窗口不带后缀；占位窗口不进摘要', () => {
    const s = balanceSummary(snap({ kind: 'quota', windows: [{ id: 'monthly', used_percent: '50.0' }] }))
    expect(s).toBe('月 50.0%')
  })
})

describe('balanceTooltip', () => {
  it('包含完整重置时间与抓取时间', () => {
    const s = snap({ kind: 'quota', windows: [{ id: 'weekly', used_percent: '13.0', reset_at: '2026-09-17T01:02:51Z' }] })
    const t = balanceTooltip(s)
    // 时刻渲染随运行环境时区变化，与 formatTime 的输出对齐即可（本测试只验证组装）
    expect(t).toContain(`周 13.0%，重置于 ${formatTime('2026-09-17T01:02:51Z')}`)
    expect(t).toContain(`抓取于 ${formatTime(s.created_at)}`)
    expect(t).toContain('5h 窗口本次未返回')
  })

  it('末行动作提示可替换（概览看板跳上游页，不是开历史弹窗）', () => {
    const s = snap({ kind: 'balance', is_available: true, balances: [{ currency: 'CNY', total: '1.00', granted: '0.00', topped_up: '1.00' }] }, 'deepseek')
    const t = balanceTooltip(s, '点击查看上游')
    expect(t).toContain('点击查看上游')
    expect(t).not.toContain('点击查看历史')
  })
})

describe('extra_usage（Kimi 加油包）', () => {
  const wallet = (over: Record<string, unknown> = {}) => ({
    currency: 'CNY', balance: '175.00', total: '175.00',
    monthly_used: '50.00', monthly_limit: '100.00', monthly_limit_enabled: false, ...over,
  })
  const withWallet = (over: Record<string, unknown> = {}) => snap({
    kind: 'quota',
    windows: [
      { id: 'five_hour', used_percent: '10.0', reset_at: '2026-09-11T19:02:51Z' },
      { id: 'monthly', used_percent: '40.0', reset_at: '2026-10-01T00:00:00Z' },
    ],
    extra_usage: wallet(over),
  })

  it('balanceView 输出加油包余额与本月已用；未启用月上限时 limit 为 null', () => {
    const v = balanceView(withWallet())
    if (v?.kind !== 'quota') throw new Error('expected quota')
    expect(v.windows.map(w => w.id)).toEqual(['five_hour', 'monthly'])
    expect(v.extraUsage).toEqual({ balance: '¥175.00', used: '¥50.00', limit: null })
  })

  it('启用月上限时输出上限金额', () => {
    const v = balanceView(withWallet({ monthly_limit_enabled: true }))
    if (v?.kind !== 'quota') throw new Error('expected quota')
    expect(v.extraUsage).toEqual({ balance: '¥175.00', used: '¥50.00', limit: '¥100.00' })
  })

  it('只有加油包没有窗口也能生成视图，不补 5h 占位', () => {
    const v = balanceView(snap({ kind: 'quota', windows: [], extra_usage: wallet() }))
    if (v?.kind !== 'quota') throw new Error('expected quota')
    expect(v.windows).toEqual([])
    expect(v.extraUsage?.balance).toBe('¥175.00')
  })

  it('摘要与 tooltip 带上加油包', () => {
    const s = withWallet({ monthly_limit_enabled: true })
    expect(balanceSummary(s)).toContain('加油包 ¥175.00（本月已用 ¥50.00 / ¥100.00）')
    expect(balanceTooltip(s)).toContain('加油包余额 ¥175.00，本月已用 ¥50.00（月上限 ¥100.00）')
  })

  it('未启用月上限时 tooltip 标注未设月上限', () => {
    expect(balanceTooltip(withWallet())).toContain('加油包余额 ¥175.00，本月已用 ¥50.00（未设月上限）')
  })
})

describe('不同厂商的 tooltip 提示互不串用', () => {
  it('MiniMax 快照不出现 Kimi 的 5h 提示', () => {
    const s = snap({
      kind: 'quota',
      windows: [
        { id: 'five_hour', used_percent: '8.0', reset_at: '2026-12-08T12:00:19Z' },
        { id: 'weekly', used_percent: '19.0', reset_at: '2026-12-14T12:00:00Z' },
      ],
    }, 'minimax')
    const t = balanceTooltip(s)
    expect(t).toContain('5h 8.0%')
    expect(t).toContain('周 19.0%')
    expect(t).not.toContain('厂商仅在有活跃用量时返回 5h 窗口')
    expect(t).not.toContain('5h 窗口本次未返回')
  })
})

describe('formatFetchedAt', () => {
  it('当天只显示时刻，跨天带日期', () => {
    expect(formatFetchedAt(localISO(new Date()))).toMatch(/^\d{2}:\d{2}:\d{2}$/)
    // 用本地各字段拼期望值，避免依赖运行环境时区
    const d = new Date('2000-06-15T12:00:00Z')
    const p = (x: number) => String(x).padStart(2, '0')
    expect(formatFetchedAt(d.toISOString()))
      .toBe(`${d.getMonth() + 1}-${d.getDate()} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`)
  })
})
