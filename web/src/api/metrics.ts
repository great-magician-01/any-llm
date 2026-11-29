import client from './client'

export type MetricsWindow = '15m' | '1h' | '6h' | '24h'

export interface MetricsPoint {
  start: string
  request_count: number
  error_count: number
}

export interface LatencyBucket {
  label: string
  /** 闭区间上界；最后一个开放桶为 0。 */
  upper_ms: number
  count: number
}

export interface UpstreamMetrics {
  upstream_id: number
  upstream_name: string
  request_count: number
  ok_count: number
  error_count: number
  /** 0–1；无请求时为 0。 */
  error_rate: number
  avg_duration_ms: number
  p50_duration_ms: number
  p95_duration_ms: number
  p99_duration_ms: number
  in_flight: number
  /** 0 = 不限并发。 */
  max_concurrent: number
  cooling_count: number
}

export interface CooldownMetric {
  upstream_id: number
  upstream_name: string
  model: string
  until: string
  remaining_ms: number
}

export interface GatewayMetrics {
  window: MetricsWindow
  from: string
  to: string
  request_count: number
  ok_count: number
  error_count: number
  error_rate: number
  avg_duration_ms: number
  p50_duration_ms: number
  p95_duration_ms: number
  p99_duration_ms: number
  histogram: LatencyBucket[]
  trend: MetricsPoint[]
  upstreams: UpstreamMetrics[]
  cooldowns: CooldownMetric[]
}

/** 运行监控聚合：历史调用指标 + 当前进程的并发与冷却状态。 */
export async function fetchMetrics(window: MetricsWindow) {
  const { data } = await client.get('/metrics', { params: { window } })
  return data as GatewayMetrics
}
