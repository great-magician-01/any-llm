/**
 * 「对外模型」页的运行时测试：列表口径与 /v1/models 一致（禁用/过期上游不列出、
 * 别名只看当前生效配置、同名直连名被别名遮蔽），并支持筛选与复制对外名称。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Models from './Models.vue'
import { createApiMock, type ApiMock } from '@/test/apiMock'
import { bodyHas, clickButton, fillInput, flush, mountPage } from '@/test/ui'
import { messagesOf, resetMessages } from '@/test/naiveMessage'
import type { Upstream, UpstreamModel } from '@/api/upstreams'
import type { ModelAlias } from '@/api/aliases'

vi.mock('naive-ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('naive-ui')>()
  const { messageApi } = await import('@/test/naiveMessage')
  return { ...actual, useMessage: () => messageApi }
})

const upstream = (id: number, name: string, over: Partial<Upstream> = {}): Upstream => ({
  id,
  name,
  base_url: 'https://example.com',
  api_key: 'sk',
  format: 'openai',
  enabled: true,
  daily_token_limit: 0,
  monthly_token_limit: 0,
  max_concurrent: 100,
  expires_at: null,
  ...over,
})

const model = (name: string, over: Partial<UpstreamModel> = {}): UpstreamModel => ({
  id: 1,
  upstream_id: 1,
  model_name: name,
  manual: false,
  context_length: 128000,
  max_output_length: 8192,
  multimodal: false,
  ...over,
})

const ALIAS: ModelAlias = {
  id: 1,
  name: 'deepseek',
  active_profile: '峰期',
  bindings: [
    { id: 1, alias_id: 1, upstream_id: 1, upstream_name: 'up-a', upstream_enabled: true, model_name: 'peak-model', priority: 0, profile: '峰期' },
    { id: 2, alias_id: 1, upstream_id: 2, upstream_name: 'up-b', upstream_enabled: true, model_name: 'valley-model', priority: 1, profile: '谷期' },
  ],
  created_at: '2026-01-01T00:00:00+08:00',
}

const DEFAULT_UPS = [
  upstream(1, 'up-a'),
  upstream(2, 'up-b', { enabled: false }),
  upstream(3, 'old', { expires_at: '2020-01-01T00:00:00+08:00' }),
]

let api: ApiMock
let wrapper: ReturnType<typeof mountPage> | null = null
const clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
const writeText = vi.fn(async (_text: string) => {})

beforeEach(() => {
  resetMessages()
  writeText.mockClear()
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true, writable: true })
  api = createApiMock().install()
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  api.restore()
  if (clipboardDescriptor) Object.defineProperty(navigator, 'clipboard', clipboardDescriptor)
  else delete (navigator as any).clipboard
})

async function open(over: { ups?: Upstream[]; aliases?: ModelAlias[]; models?: Record<number, UpstreamModel[]> } = {}) {
  const ups = over.ups ?? DEFAULT_UPS
  const aliases = over.aliases ?? [structuredClone(ALIAS)]
  const models = over.models ?? {
    1: [model('peak-model', { context_length: 64000, max_output_length: 4096 }), model('other', { id: 2 })],
  }
  api.on('get', '/upstreams', { data: { data: ups } })
  api.on('get', '/aliases', { data: { data: aliases } })
  for (const [id, ms] of Object.entries(models)) {
    api.on('get', `/upstreams/${id}/models`, { data: { data: ms } })
  }
  wrapper = mountPage(Models)
  await flush()
}

describe('Models 页（对外模型）', () => {
  it('展示别名与直连名；禁用/过期上游与非当前配置的绑定不列出', async () => {
    await open()

    expect(api.callsTo('get', '/upstreams')).toHaveLength(1)
    expect(api.callsTo('get', '/aliases')).toHaveLength(1)
    expect(api.callsTo('get', '/upstreams/1/models')).toHaveLength(1)
    // 禁用/过期上游的模型不会对外，不必拉模型明细
    expect(api.callsTo('get', '/upstreams/2/models')).toHaveLength(0)
    expect(api.callsTo('get', '/upstreams/3/models')).toHaveLength(0)

    expect(bodyHas('deepseek')).toBe(true)
    expect(bodyHas('up-a/peak-model')).toBe(true)
    expect(bodyHas('up-a/other')).toBe(true)
    expect(bodyHas('当前配置：峰期')).toBe(true)
    expect(document.body.textContent).toContain('up-a / peak-model')
    expect(bodyHas('别名 1 个 · 直连 2 个')).toBe(true)
    expect(bodyHas('valley-model')).toBe(false)
    expect(bodyHas('up-b')).toBe(false)
    expect(bodyHas('old/')).toBe(false)
    expect(messagesOf('error')).toHaveLength(0)
  })

  it('点「复制」把对外模型名称写入剪贴板', async () => {
    await open()

    const copyButtons = Array.from(document.querySelectorAll('button')).filter(
      (b) => (b.textContent ?? '').replace(/\s+/g, '') === '复制',
    )
    expect(copyButtons).toHaveLength(3)
    // 列表排序：别名在前；同类按名称升序
    copyButtons[0].click()
    await flush()
    expect(writeText).toHaveBeenLastCalledWith('deepseek')
    expect(messagesOf('success')).toContain('已复制对外模型名称：deepseek')

    copyButtons[1].click()
    await flush()
    expect(writeText).toHaveBeenLastCalledWith('up-a/other')
  })

  it('支持按类型与关键词筛选', async () => {
    await open()
    const search = document.querySelector('input[placeholder^="搜索模型名"]') as HTMLInputElement

    await fillInput(search, 'peak')
    await flush()
    // 别名去向里也含 peak-model，按关键词命中保留
    expect(bodyHas('deepseek')).toBe(true)
    expect(bodyHas('up-a/peak-model')).toBe(true)
    expect(bodyHas('up-a/other')).toBe(false)

    await fillInput(search, '')
    await flush()
    await clickButton('直连')
    expect(bodyHas('deepseek')).toBe(false)
    expect(bodyHas('up-a/peak-model')).toBe(true)
    expect(bodyHas('up-a/other')).toBe(true)

    await clickButton('别名')
    expect(bodyHas('deepseek')).toBe(true)
    expect(bodyHas('up-a/other')).toBe(false)

    await clickButton('全部')
    expect(bodyHas('up-a/other')).toBe(true)
  })

  it('直连名被同名别名遮蔽时只展示别名并提示', async () => {
    await open({
      aliases: [{
        id: 9,
        name: 'up-a/peak-model',
        active_profile: 'default',
        bindings: [{ id: 1, alias_id: 9, upstream_id: 1, upstream_name: 'up-a', upstream_enabled: true, model_name: 'other', priority: 0, profile: 'default' }],
      }],
      models: {
        1: [model('peak-model', { context_length: 64000, max_output_length: 4096 }), model('other', { id: 2, context_length: 32000, max_output_length: 2048 })],
      },
    })

    expect(bodyHas('遮蔽直连同名')).toBe(true)
    expect(bodyHas('有 1 个直连名与别名同名')).toBe(true)
    expect(bodyHas('当前配置：默认')).toBe(true)
    const names = Array.from(document.body.querySelectorAll('code.chip')).map((e) => e.textContent)
    expect(names).toEqual(['up-a/peak-model', 'up-a/other'])
    expect(bodyHas('别名 1 个 · 直连 1 个')).toBe(true)
  })
})
