/**
 * 用量统计-请求明细「首字时间」列：
 *   - 表格含首字时间列，按耗时格式展示（ms / s / min）；
 *   - 未记录（0 或旧记录缺字段）显示占位符 —；
 *   - 状态列仍保持最后一列。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NDataTable } from 'naive-ui'
import Usage from './Usage.vue'
import type { UsageRecord } from '@/api/usage'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { flush, mountPage } from '@/test/ui'

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  const { messageApi } = await import('@/test/naiveMessage')
  return { ...actual, useMessage: () => messageApi }
})

const BASE_RECORD: UsageRecord = {
  id: 1,
  upstream_name: 'deepseek',
  model: 'deepseek-chat',
  in_format: 'openai',
  up_format: 'openai',
  prompt_tokens: 10,
  completion_tokens: 5,
  total_tokens: 15,
  cache_read_tokens: 0,
  cache_creation_tokens: 0,
  reasoning_tokens: 0,
  duration_ms: 1200,
  first_token_ms: 320,
  stream: true,
  status: 'ok',
  created_at: '2026-12-26T17:34:05+08:00',
  error_code: 0,
  error_body: '',
}

let api: ApiMock
let wrapper: ReturnType<typeof mountPage> | null = null

beforeEach(() => {
  api = createApiMock().install()
  api.on('get', '/usage/summary', { data: { data: [] } })
  api.on('get', '/usage/daily', { data: { data: [] } })
  api.on('get', '/usage/models', { data: { data: [] } })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  api.restore()
})

async function open(records: unknown[]) {
  api.on('get', '/usage/records', { data: { data: records, total: records.length } })
  wrapper = mountPage(Usage)
  await flush()
}

function recordsTable() {
  const table = wrapper!.findAllComponents(NDataTable).find((t) => t.props('pagination'))
  expect(table, '请求明细的远程分页表格必须存在').toBeTruthy()
  return table!
}

function headers(): string[] {
  return recordsTable().findAll('thead th').map((th) => th.text())
}

function columnIndex(title: string): number {
  return headers().findIndex((h) => h.includes(title))
}

describe('用量统计-请求明细：首字时间', () => {
  it('表格含首字时间列，且状态仍为最后一列', async () => {
    await open([BASE_RECORD])
    expect(columnIndex('首字时间')).toBeGreaterThanOrEqual(0)
    const hs = headers()
    expect(hs[hs.length - 1]).toContain('状态')
  })

  it('按耗时格式展示首字时间，未记录 / 旧记录显示占位符', async () => {
    const legacy = { ...BASE_RECORD, id: 4 }
    delete (legacy as Partial<UsageRecord>).first_token_ms
    await open([
      BASE_RECORD,
      { ...BASE_RECORD, id: 2, first_token_ms: 1500 },
      { ...BASE_RECORD, id: 3, first_token_ms: 0 },
      legacy,
    ])
    const idx = columnIndex('首字时间')
    expect(idx, '必须找到首字时间列').toBeGreaterThanOrEqual(0)
    const rows = recordsTable().findAll('tbody tr')
    expect(rows.length).toBe(4)
    const values = rows.map((row) => row.findAll('td')[idx].text())
    expect(values).toEqual(['320 ms', '1.50 s', '—', '—'])
  })
})
