/**
 * 「对外模型」清单的展开逻辑：与网关 /v1/models 的口径一致，并带上来源详情。
 *
 *   - 直连名 = 上游名/模型名：只收启用且未过期的上游（禁用/过期上游的模型不对外）；
 *   - 别名：只看当前生效配置（active_profile），当前配置下至少有一个可用绑定
 *     （上游存在、启用、未过期）才收录；与可用别名同名的直连名记入
 *     shadowedDirects（网关别名优先解析，客户端请求该名字会落到别名）。
 * 别名的容量取第一个可用绑定对应的模型配置，缺失时回落网关默认值。
 * 客户端配置导出（exportModels）与「对外模型」页共用这一份结果，避免口径漂移。
 */
import {
  listModels,
  listUpstreams,
  DEFAULT_MODEL_CONTEXT_LENGTH,
  DEFAULT_MODEL_MAX_OUTPUT_LENGTH,
  type Upstream,
  type UpstreamModel,
} from '../api/upstreams'
import { listAliases, type ModelAlias } from '../api/aliases'
import { normalizeProfileName } from './aliasProfiles'
import { isExpired } from './upstreamStatus'

export type PublicModelKind = 'alias' | 'direct'

export type AliasTargetReason = 'missing' | 'disabled' | 'expired'

/** 别名当前生效配置下的一条绑定（按优先级顺序），带可用性判定供展示。 */
export interface PublicAliasTarget {
  upstreamId: number
  upstreamName: string
  modelName: string
  available: boolean
  /** 不可用原因；available=true 时不出现 */
  reason?: AliasTargetReason
}

export interface PublicModel {
  /** 对外模型名：客户端请求时填的 model，也是 /v1/models 列出的 id */
  id: string
  kind: PublicModelKind
  contextLength: number
  maxOutputLength: number
  /** 直连名：所属上游与模型行信息 */
  upstreamId?: number
  upstreamName?: string
  upstreamTag?: string
  modelName?: string
  multimodal?: boolean
  /** 别名：当前生效配置名与其下全部绑定（含不可用节点） */
  activeProfile?: string
  targets?: PublicAliasTarget[]
}

export interface PublicModelCatalog {
  models: PublicModel[]
  /** 与可用别名同名的直连名（被别名遮蔽，不能直连到上游模型） */
  shadowedDirects: string[]
}

/**
 * 纯展开逻辑（与 IO 分离，便于测试）。aliases 的 bindings 假定已按 priority
 * 排序——后端 ListAliases 按 (priority, id) 返回，Aliases 视图也这么信任。
 * 输出顺序：直连名按上游/模型顺序在前，别名按列表顺序在后（同名时别名覆盖
 * 原位置的值）——与历史 ExportModel 顺序保持一致。
 */
export function expandPublicModels(
  ups: Upstream[],
  modelsByUpstream: ReadonlyMap<number, UpstreamModel[]>,
  aliases: ModelAlias[],
  now: number = Date.now(),
): PublicModelCatalog {
  const out = new Map<string, PublicModel>()
  const directIds = new Set<string>()
  const upsById = new Map<number, Upstream>()
  for (const u of ups) {
    if (u.id == null) continue
    upsById.set(u.id, u)
    if (!u.enabled || isExpired(u, now)) continue
    for (const m of modelsByUpstream.get(u.id) ?? []) {
      const id = `${u.name}/${m.model_name}`
      directIds.add(id)
      out.set(id, {
        id,
        kind: 'direct',
        contextLength: m.context_length,
        maxOutputLength: m.max_output_length,
        upstreamId: u.id,
        upstreamName: u.name,
        upstreamTag: u.tag,
        modelName: m.model_name,
        multimodal: m.multimodal,
      })
    }
  }
  const shadowedDirects: string[] = []
  for (const a of aliases) {
    const active = normalizeProfileName(a.active_profile ?? '')
    const activeBindings = a.bindings.filter((b) => normalizeProfileName(b.profile ?? '') === active)
    const targets: PublicAliasTarget[] = activeBindings.map((b) => {
      const u = upsById.get(b.upstream_id)
      const upstreamName = u?.name || b.upstream_name || `上游#${b.upstream_id}`
      let reason: AliasTargetReason | undefined
      if (!u) reason = 'missing'
      else if (!u.enabled) reason = 'disabled'
      else if (isExpired(u, now)) reason = 'expired'
      return reason
        ? { upstreamId: b.upstream_id, upstreamName, modelName: b.model_name, available: false, reason }
        : { upstreamId: b.upstream_id, upstreamName, modelName: b.model_name, available: true }
    })
    const live = targets.find((t) => t.available)
    if (!live) continue // 当前配置全绑定不可用：/v1/models 不列出，这里同样跳过
    const cfg = modelsByUpstream.get(live.upstreamId)?.find((m) => m.model_name === live.modelName)
    if (directIds.has(a.name) && !shadowedDirects.includes(a.name)) shadowedDirects.push(a.name)
    out.set(a.name, {
      id: a.name,
      kind: 'alias',
      contextLength: cfg && cfg.context_length > 0 ? cfg.context_length : DEFAULT_MODEL_CONTEXT_LENGTH,
      maxOutputLength: cfg && cfg.max_output_length > 0 ? cfg.max_output_length : DEFAULT_MODEL_MAX_OUTPUT_LENGTH,
      activeProfile: active,
      targets,
    })
  }
  return { models: [...out.values()], shadowedDirects }
}

/**
 * 拉取并展开「对外模型」页需要的数据：上游全量列表 + 别名 + 启用上游的模型表。
 * 禁用/过期上游的模型不会对外，不必也不拉它们的模型明细；单个上游模型拉取
 * 失败按空处理（与网关 /v1/models 跳过该上游的口径一致）。
 */
export async function collectPublicModels(): Promise<PublicModelCatalog> {
  const [ups, aliases] = await Promise.all([listUpstreams(), listAliases()])
  const modelsByUpstream = new Map<number, UpstreamModel[]>()
  await Promise.all(
    ups.map(async (u) => {
      if (u.id == null || !u.enabled || isExpired(u)) return
      modelsByUpstream.set(u.id, await listModels(u.id).catch(() => []))
    }),
  )
  return expandPublicModels(ups, modelsByUpstream, aliases)
}
