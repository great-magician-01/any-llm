import client from './client'

// 配置导出/导入：上游（含真实 API Key 与模型列表）+ 模型别名。
// 绑定按上游名引用，文件可跨实例迁移；导入同名覆盖、不同名保留。

export interface ConfigUpstreamModel {
  model_name: string
  manual: boolean
  context_length: number
  max_output_length: number
  /** 旧版导出文件可能没有该字段；导入侧按「否」处理。 */
  multimodal?: boolean
}

export interface ConfigUpstreamKey {
  api_key: string
  enabled: boolean
  daily_token_limit: number
  monthly_token_limit: number
}

export interface ConfigUpstream {
  name: string
  base_url: string
  api_key: string
  /** 多 key 列表（选填）：缺省按旧版单 key api_key 语义导入，显式空数组 = 清空 key */
  keys?: ConfigUpstreamKey[]
  format: string
  /** 附加格式端点（选填）；缺省保持现状，显式空数组表示清空 */
  extra_endpoints?: { format: string; base_url: string }[]
  /** 选填备注；缺省保持现状，空串表示清除 */
  remark?: string
  /** 上游标记（官方/中转）；缺省保持现状，空串表示清回默认的官方 */
  tag?: string
  enabled?: boolean
  /** 有效期截止时刻；缺省保持现状，null 表示清除（恢复永久有效） */
  expires_at?: string | null
  daily_token_limit?: number
  monthly_token_limit?: number
  max_concurrent?: number
  models?: ConfigUpstreamModel[]
}

export interface ConfigBinding {
  upstream: string
  model_name: string
  /** 所属配置名；v1 文件缺省 = default */
  profile?: string
}

export interface ConfigAlias {
  name: string
  /** 当前生效配置；v1 文件缺省 = default（或第一条绑定所属配置） */
  active_profile?: string
  bindings: ConfigBinding[]
}

export interface ConfigFile {
  version: number
  exported_at?: string
  upstreams: ConfigUpstream[]
  aliases: ConfigAlias[]
}

export interface ImportResult {
  upstreams_created: number
  upstreams_updated: number
  aliases_created: number
  aliases_updated: number
  aliases_skipped: number
  bindings_dropped: number
}

export async function exportConfig() {
  const { data } = await client.get('/config/export')
  return data as ConfigFile
}

export async function importConfig(payload: ConfigFile) {
  const { data } = await client.post('/config/import', payload)
  return data as ImportResult
}
