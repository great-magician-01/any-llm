import client from './client'

export interface UpstreamEndpoint {
  format: string
  base_url: string
}

export interface UpstreamKey {
  id?: number
  upstream_id?: number
  api_key: string
  enabled: boolean
  daily_token_limit: number
  monthly_token_limit: number
  created_at?: string; updated_at?: string
}

export interface Upstream {
  id?: number; name: string; base_url: string; api_key: string; format: string
  /** 多 key 列表（按配置顺序，靠前优先）：前一把 key 429 时冷却 60 秒并换下一把；
   * 每把 key 可独立启用并配置日/月 token 限额（0 = 不限）。后端返回的 api_key 为掩码。 */
  keys?: UpstreamKey[]
  /** 附加格式端点（选填）：其余格式的原生入口；网关按入站 endpoint 命中后原生
   * 直通，未命中走主格式（base_url/format）转译。空 = 单格式上游。 */
  extra_endpoints?: UpstreamEndpoint[]
  /** 选填备注，仅管理端元数据（列表展示/配置导出用），网关路由与转发不读它 */
  remark?: string
  /** 上游标记：official = 官方源站，relay = 中转站。缺省/未知值按默认的官方处理，
   * 编辑时可改（显式空串 = 清回默认）。与 remark 同地位：仅管理端元数据。 */
  tag?: string
  enabled: boolean
  daily_token_limit: number; monthly_token_limit: number
  max_concurrent: number
  /** 有效期截止时刻（ISO 带偏移）；null/缺省 = 永久有效。到期后网关侧等同禁用。 */
  expires_at?: string | null
  model_count?: number
  created_at?: string; updated_at?: string
}

export interface UpstreamModel {
  id: number; upstream_id: number; model_name: string; manual: boolean
  context_length: number; max_output_length: number
  /** 是否多模态（接受图片等非文本输入）；默认 false。仅管理端配置/展示。 */
  multimodal: boolean
}

// 上游列表的启用状态过滤；缺省（不传）后端返回全量——Dashboard/Keys/Aliases
// 等页面依赖全量口径，只有上游管理页默认传 'enabled'。
export type UpstreamStatusFilter = 'enabled' | 'disabled' | 'all'

export async function listUpstreams(status?: UpstreamStatusFilter) {
  // axios 的默认序列化器会丢掉 undefined，不缺省判空分支
  const { data } = await client.get('/upstreams', { params: { status } })
  return data.data as Upstream[]
}

export async function createUpstream(u: Upstream & { fetch_models?: boolean }) {
  const { data } = await client.post('/upstreams', u)
  return data as Upstream
}

export async function updateUpstream(id: number, u: Partial<Upstream>) {
  const { data } = await client.put(`/upstreams/${id}`, u)
  return data as Upstream
}

export async function deleteUpstream(id: number) {
  await client.delete(`/upstreams/${id}`)
}

/**
 * 拉取模型分两步（防止 OpenRouter 这类模型大户一次全量灌库后再手动清库）：
 * - previewModels：{"preview": true} 只回源拉取候选模型名，后端不写库；
 * - saveSelectedModels：{"models": [...]} 把用户勾选的模型名同步进模型表
 *   （不再回源；软删未勾选的自动模型、保留手动模型与已配长度）。
 * 直接 POST 空体仍是旧式「拉取并全量覆盖」，保留给兼容脚本调用。
 */
export async function previewModels(id: number) {
  const { data } = await client.post(`/upstreams/${id}/fetch-models`, { preview: true })
  return data.models as string[]
}

export async function saveSelectedModels(id: number, models: string[]) {
  const { data } = await client.post(`/upstreams/${id}/fetch-models`, { models })
  return data.models as string[]
}

// 连通性测试结果（与后端 upstream.TestResult 对应）：reachable=false 是网络层
// 失败；reachable=true 而 ok=false 是收到了应答但非 2xx（401/403 多为 key 无效，
// 404 多为该端点没有模型列表）；ok=true 时 models 为模型数。
export interface ConnectivityTestResult {
  ok: boolean
  reachable: boolean
  latency_ms: number
  status?: number
  models?: number
  detail?: string
}

// 测未保存的表单配置（新增上游时用，后端不查库）
export async function testUpstreamConfig(u: { base_url: string; api_key: string; format: string }) {
  const { data } = await client.post('/upstreams/test', u)
  return data as ConnectivityTestResult
}

// 测已保存的上游；override 带表单里的当前值（api_key 为空或掩码时后端沿用库存真 key）
export async function testUpstream(id: number, override?: { base_url?: string; api_key?: string; format?: string }) {
  const { data } = await client.post(`/upstreams/${id}/test`, override ?? {})
  return data as ConnectivityTestResult
}

export async function listModels(upstreamId: number) {
  const { data } = await client.get(`/upstreams/${upstreamId}/models`)
  return data.data as UpstreamModel[]
}

export const DEFAULT_MODEL_CONTEXT_LENGTH = 1000000
export const DEFAULT_MODEL_MAX_OUTPUT_LENGTH = 200000

export async function addModel(upstreamId: number, model_name: string, context_length = DEFAULT_MODEL_CONTEXT_LENGTH, max_output_length = DEFAULT_MODEL_MAX_OUTPUT_LENGTH, multimodal = false) {
  await client.post(`/upstreams/${upstreamId}/models`, { model_name, context_length, max_output_length, multimodal })
}

export async function updateModel(upstreamId: number, modelId: number, context_length: number, max_output_length: number, multimodal = false) {
  await client.put(`/upstreams/${upstreamId}/models/${modelId}`, { context_length, max_output_length, multimodal })
}

export async function deleteModel(upstreamId: number, modelId: number) {
  await client.delete(`/upstreams/${upstreamId}/models/${modelId}`)
}

import type { UsageTotals } from './types'

export type { UsageTotals }

export async function getUpstreamUsage(id: number) {
  const { data } = await client.get(`/usage/upstream/${id}`)
  return data as UsageTotals
}
