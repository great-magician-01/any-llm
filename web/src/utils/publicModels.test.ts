import { describe, it, expect } from 'vitest'
import { expandPublicModels } from './publicModels'
import { DEFAULT_MODEL_CONTEXT_LENGTH, DEFAULT_MODEL_MAX_OUTPUT_LENGTH } from '../api/upstreams'
import type { Upstream, UpstreamModel } from '../api/upstreams'
import type { ModelAlias } from '../api/aliases'

const up = (id: number, name: string, over: Partial<Upstream> = {}): Upstream => ({
  id,
  name,
  base_url: '',
  api_key: '',
  format: 'openai',
  enabled: true,
  daily_token_limit: 0,
  monthly_token_limit: 0,
  max_concurrent: 100,
  expires_at: null,
  ...over,
})

const mod = (name: string, context_length = 1000, max_output_length = 100, over: Partial<UpstreamModel> = {}): UpstreamModel => ({
  id: 0,
  upstream_id: 0,
  model_name: name,
  manual: false,
  context_length,
  max_output_length,
  multimodal: false,
  ...over,
})

const alias = (name: string, bindings: Array<[number, string]>, over: Partial<ModelAlias> = {}): ModelAlias => ({
  id: 0,
  name,
  bindings: bindings.map(([upstream_id, model_name], i) => ({ upstream_id, model_name, priority: i + 1 })),
  ...over,
})

const past = '2020-01-01T00:00:00+08:00'
const future = '2999-01-01T00:00:00+08:00'

describe('expandPublicModels', () => {
  it('直连名带出来源详情（上游 / 模型 / 标记 / 多模态 / 长度）', () => {
    const { models, shadowedDirects } = expandPublicModels(
      [up(1, 'deepseek', { tag: 'relay' })],
      new Map([[1, [mod('deepseek-chat', 128000, 8192, { multimodal: true })]]]),
      [],
    )
    expect(shadowedDirects).toEqual([])
    expect(models).toEqual([{
      id: 'deepseek/deepseek-chat',
      kind: 'direct',
      contextLength: 128000,
      maxOutputLength: 8192,
      upstreamId: 1,
      upstreamName: 'deepseek',
      upstreamTag: 'relay',
      modelName: 'deepseek-chat',
      multimodal: true,
    }])
  })

  it('禁用或过期上游的直连名不列出', () => {
    const ups = [up(1, 'on'), up(2, 'off', { enabled: false }), up(3, 'gone', { expires_at: past }), up(4, 'ok-until', { expires_at: future })]
    const modelsBy = new Map<number, UpstreamModel[]>([
      [1, [mod('m1')]],
      [2, [mod('m2')]],
      [3, [mod('m3')]],
      [4, [mod('m4')]],
    ])
    const ids = expandPublicModels(ups, modelsBy, []).models.map((m) => m.id)
    expect(ids).toEqual(['on/m1', 'ok-until/m4'])
  })

  it('别名只展开当前生效配置的绑定，并标注每条绑定的可用性', () => {
    const ups = [up(1, 'disabled-up', { enabled: false }), up(2, 'live-up'), up(3, 'expired-up', { expires_at: past })]
    const modelsBy = new Map<number, UpstreamModel[]>([[2, [mod('real', 64000, 4096)]]])
    const a: ModelAlias = {
      id: 1,
      name: 'fast',
      active_profile: '峰期',
      bindings: [
        { upstream_id: 1, upstream_name: 'disabled-up', upstream_enabled: false, model_name: 'peak', priority: 0, profile: '峰期' },
        { upstream_id: 2, upstream_name: 'live-up', upstream_enabled: true, model_name: 'real', priority: 1, profile: '峰期' },
        { upstream_id: 3, upstream_name: 'expired-up', upstream_enabled: true, model_name: 'old', priority: 2, profile: '峰期' },
        { upstream_id: 99, upstream_name: '', upstream_enabled: false, model_name: 'ghost', priority: 3, profile: '峰期' },
        { upstream_id: 2, upstream_name: 'live-up', upstream_enabled: true, model_name: 'off-peak', priority: 4, profile: '谷期' },
      ],
    }
    const { models, shadowedDirects } = expandPublicModels(ups, modelsBy, [a])
    const fast = models.find((m) => m.id === 'fast')!
    expect(fast).toMatchObject({ kind: 'alias', activeProfile: '峰期', contextLength: 64000, maxOutputLength: 4096 })
    expect(fast.targets).toEqual([
      { upstreamId: 1, upstreamName: 'disabled-up', modelName: 'peak', available: false, reason: 'disabled' },
      { upstreamId: 2, upstreamName: 'live-up', modelName: 'real', available: true },
      { upstreamId: 3, upstreamName: 'expired-up', modelName: 'old', available: false, reason: 'expired' },
      { upstreamId: 99, upstreamName: '上游#99', modelName: 'ghost', available: false, reason: 'missing' },
    ])
    // 非当前生效配置的绑定不参与展开
    expect((fast.targets ?? []).some((t) => t.modelName === 'off-peak')).toBe(false)
    expect(shadowedDirects).toEqual([])
  })

  it('当前生效配置全绑定不可用的别名不列出（与 /v1/models 一致）', () => {
    const ups = [up(1, 'a', { enabled: false }), up(2, 'gone', { expires_at: past })]
    const modelsBy = new Map<number, UpstreamModel[]>([[1, [mod('m')]], [2, [mod('m')]]])
    const aliases = [alias('dead', [[1, 'm'], [2, 'm']]), alias('ghost', [[99, 'm']])]
    expect(expandPublicModels(ups, modelsBy, aliases).models).toEqual([])
  })

  it('别名与可用直连名同 id 时按别名展示，并记入 shadowedDirects', () => {
    const ups = [up(1, 'a'), up(2, 'b')]
    const modelsBy = new Map<number, UpstreamModel[]>([
      [1, [mod('m', 1000, 100)]],
      [2, [mod('real', 2000, 200)]],
    ])
    // 别名就叫 "a/m"：网关按别名优先解析到 b/real，直连 a/m 实际不可达
    const { models, shadowedDirects } = expandPublicModels(ups, modelsBy, [alias('a/m', [[2, 'real']])])
    expect(models.map((m) => [m.id, m.kind])).toEqual([['a/m', 'alias'], ['b/real', 'direct']])
    const shadowed = models.find((m) => m.id === 'a/m')!
    expect(shadowed).toMatchObject({ kind: 'alias', contextLength: 2000, maxOutputLength: 200 })
    expect(shadowedDirects).toEqual(['a/m'])
  })

  it('别名绑定指向的模型行不存在时回落默认长度', () => {
    const out = expandPublicModels([up(1, 'a')], new Map([[1, []]]), [alias('x', [[1, 'deleted-model']])])
    expect(out.models).toEqual([expect.objectContaining({
      id: 'x',
      kind: 'alias',
      contextLength: DEFAULT_MODEL_CONTEXT_LENGTH,
      maxOutputLength: DEFAULT_MODEL_MAX_OUTPUT_LENGTH,
    })])
  })

  it('无 active_profile 的旧数据按 default 配置处理', () => {
    const a: ModelAlias = {
      id: 1,
      name: 'legacy',
      bindings: [
        { upstream_id: 1, model_name: 'm', priority: 0, profile: '' },
        { upstream_id: 1, model_name: 'other', priority: 1, profile: 'other' },
      ],
    }
    const { models } = expandPublicModels([up(1, 'a')], new Map([[1, [mod('m')]]]), [a])
    const legacy = models.find((m) => m.id === 'legacy')!
    expect(legacy.activeProfile).toBe('default')
    expect(legacy.targets).toHaveLength(1)
    expect(legacy.targets![0].modelName).toBe('m')
  })
})
