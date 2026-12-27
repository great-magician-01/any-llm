import { describe, it, expect } from 'vitest'
import { buildCalendarGrid, filterMonthLabels, levelFor, summarizeCalendar, type CalendarCell } from './calendar'

describe('levelFor', () => {
  it('无用量或窗口全零时为 0', () => {
    expect(levelFor(0, 100)).toBe(0)
    expect(levelFor(50, 0)).toBe(0)
  })

  it('按占峰值比例分四桶，任意正用量至少 1 级', () => {
    expect(levelFor(1, 100)).toBe(1)
    expect(levelFor(25, 100)).toBe(1)
    expect(levelFor(26, 100)).toBe(2)
    expect(levelFor(50, 100)).toBe(2)
    expect(levelFor(51, 100)).toBe(3)
    expect(levelFor(75, 100)).toBe(3)
    expect(levelFor(76, 100)).toBe(4)
    expect(levelFor(100, 100)).toBe(4)
  })
})

describe('buildCalendarGrid', () => {
  // 2026-09-24 是周四；回推 364 天是 2025-09-25（同为周四），再回退到周日 2025-09-21
  const today = new Date(2026, 8, 24)

  it('以今天收尾、首格为周日、共 53 列', () => {
    const g = buildCalendarGrid([], today)
    expect(g.cols).toBe(53)
    expect(g.cells[0].date).toBe('2025-09-21')
    expect(g.cells[0].row).toBe(0)
    const last = g.cells[g.cells.length - 1]
    expect(last.date).toBe('2026-09-24')
    expect(last.col).toBe(52)
    expect(last.row).toBe(4)
  })

  it('stats 按日期字符串分桶（不受时区影响），缺失日补 0', () => {
    const g = buildCalendarGrid(
      [{ day: '2026-09-24T00:00:00+08:00', total_tokens: 100, request_count: 3, error_count: 1 }],
      today,
    )
    const last = g.cells[g.cells.length - 1]
    expect(last.tokens).toBe(100)
    expect(last.requests).toBe(3)
    expect(last.errors).toBe(1)
    expect(last.level).toBe(4) // 唯一有量的一天即峰值
    const empty = g.cells.find((c) => c.date === '2026-09-23')!
    expect(empty.tokens).toBe(0)
    expect(empty.level).toBe(0)
  })

  it('月份标签：1 号落在哪列标哪列，首列补当月', () => {
    const g = buildCalendarGrid([], today)
    // 首列 2025-09-21…27 不含 1 号 → 补「9月」
    expect(g.monthLabels[0]).toEqual({ col: 0, text: '9月' })
    // 2025-10-01（周三）所在列的周日是 2025-09-28，即第 1 列
    expect(g.monthLabels[1]).toEqual({ col: 1, text: '10月' })
    // 2026-09-01 在窗口内，且没有 10 月（今天 9/24 之后不生成格子）
    const texts = g.monthLabels.map((m) => m.text)
    expect(texts).toContain('9月')
    expect(texts).not.toContain('13月')
    expect(g.monthLabels[g.monthLabels.length - 1].text).toBe('9月')
  })
})

describe('filterMonthLabels', () => {
  it('前导残月与下一标签只隔 1 列时丢掉前导标签', () => {
    const labels = [
      { col: 0, text: '12月' },
      { col: 1, text: '1月' },
      { col: 5, text: '2月' },
    ]
    expect(filterMonthLabels(labels)).toEqual([
      { col: 1, text: '1月' },
      { col: 5, text: '2月' },
    ])
  })

  it('前导标签与下一标签隔 2 列及以上时保留', () => {
    const labels = [
      { col: 0, text: '9月' },
      { col: 2, text: '10月' },
    ]
    expect(filterMonthLabels(labels)).toEqual(labels)
  })

  it('空数组与单标签原样返回', () => {
    expect(filterMonthLabels([])).toEqual([])
    const one = [{ col: 0, text: '12月' }]
    expect(filterMonthLabels(one)).toEqual(one)
  })
})

describe('summarizeCalendar', () => {
  const cell = (date: string, tokens: number): CalendarCell => ({
    date, col: 0, row: 0, tokens, requests: tokens > 0 ? 1 : 0, errors: 0, level: tokens > 0 ? 1 : 0,
  })

  it('空窗口返回全零', () => {
    expect(summarizeCalendar([])).toEqual({
      activeDays: 0, totalDays: 0, peakTokens: 0, peakDate: '', longestStreak: 0, dailyAvg: 0,
    })
  })

  it('统计活跃天数、单日峰值与日期、最长连续与日均（含 0 值日）', () => {
    const cells = [
      cell('2026-09-01', 10),
      cell('2026-09-02', 30),
      cell('2026-09-03', 0),
      cell('2026-09-04', 20),
      cell('2026-09-05', 20),
      cell('2026-09-06', 50),
      cell('2026-09-07', 0),
    ]
    const s = summarizeCalendar(cells)
    expect(s.activeDays).toBe(5)
    expect(s.totalDays).toBe(7)
    expect(s.peakTokens).toBe(50)
    expect(s.peakDate).toBe('2026-09-06')
    expect(s.longestStreak).toBe(3)
    expect(s.dailyAvg).toBeCloseTo(130 / 7, 6)
  })

  it('并列峰值取先出现的一天', () => {
    const s = summarizeCalendar([cell('2026-09-01', 50), cell('2026-09-02', 50)])
    expect(s.peakDate).toBe('2026-09-01')
    expect(s.longestStreak).toBe(2)
  })
})
