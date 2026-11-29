import client from './client'

export interface ExtKey {
  id: number; key: string; label: string; remark: string; enabled: boolean;
  daily_token_limit: number; monthly_token_limit: number;
  /** 每分钟请求数上限；0/缺省 = 不限 */
  rpm_limit: number;
  /** 可用模型白名单（对外名：别名或 upstream/model）；空/缺省 = 不限 */
  allowed_models?: string[] | null;
  created_at?: string
}

export async function listKeys() {
  const { data } = await client.get('/keys')
  return data.data as ExtKey[]
}

export async function createKey(label: string, remark = '', dailyTokenLimit = 0, monthlyTokenLimit = 0, rpmLimit = 0, allowedModels: string[] = []) {
  const { data } = await client.post('/keys', {
    label,
    remark,
    daily_token_limit: dailyTokenLimit,
    monthly_token_limit: monthlyTokenLimit,
    rpm_limit: rpmLimit,
    allowed_models: allowedModels,
  })
  return data as ExtKey
}

export async function updateKey(id: number, patch: Partial<Pick<ExtKey, 'label' | 'remark' | 'enabled' | 'daily_token_limit' | 'monthly_token_limit' | 'rpm_limit' | 'allowed_models'>>) {
  const { data } = await client.put(`/keys/${id}`, patch)
  return data as ExtKey
}

export async function deleteKey(id: number) {
  await client.delete(`/keys/${id}`)
}

import type { UsageTotals } from './types'

export type { UsageTotals }

export async function getKeyUsage(id: number) {
  const { data } = await client.get(`/usage/key/${id}`)
  return data as UsageTotals
}
