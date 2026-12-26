/** 数字格式化工具 */

/** 1234567 -> "1,234,567" */
export function formatInt(n: number): string {
  return Math.round(n).toLocaleString('en-US')
}

/** 1234567 -> "1.2M"，12345 -> "12.3k"，小数字原样带千分位 */
export function formatCompact(n: number): string {
  const abs = Math.abs(n)
  if (abs >= 1_000_000_000) return trim1(n / 1_000_000_000) + 'B'
  if (abs >= 1_000_000) return trim1(n / 1_000_000) + 'M'
  if (abs >= 10_000) return trim1(n / 1_000) + 'k'
  return formatInt(n)
}

function trim1(v: number): string {
  const s = v.toFixed(1)
  return s.endsWith('.0') ? s.slice(0, -2) : s
}

/** 0.853 -> "85.3%"，无样本时返回 "—" */
export function formatPercent(part: number, total: number): string {
  if (total <= 0) return '—'
  return ((part / total) * 100).toFixed(1) + '%'
}

/** 输出速度 token/s：45.2 -> "45.2"，无有效计时（耗时 0 或无输出）时返回 "—" */
export function formatSpeed(completionTokens: number, durationMs: number): string {
  if (durationMs <= 0 || completionTokens <= 0) return '—'
  return ((completionTokens * 1000) / durationMs).toFixed(1)
}

/** 耗时格式化：<1s 显示整数毫秒，<10s 两位秒，<60s 一位秒，其余分钟；0/无效值视为未记录返回 "—" */
export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '—'
  if (ms < 1000) return `${Math.max(1, Math.round(ms))} ms`
  if (ms < 10000) return `${(ms / 1000).toFixed(2)} s`
  if (ms < 60000) return `${(ms / 1000).toFixed(1)} s`
  return `${(ms / 60000).toFixed(1)} min`
}

/** Date -> 本地 RFC3339 "YYYY-MM-DDTHH:mm:ss±HH:MM"（带时区偏移，后端按绝对时刻解析） */
export function localISO(d: Date): string {
  const p = (x: number) => String(x).padStart(2, '0')
  const off = -d.getTimezoneOffset()
  const sign = off < 0 ? '-' : '+'
  const abs = Math.abs(off)
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}${sign}${p(Math.floor(abs / 60))}:${p(abs % 60)}`
}

/** "110.00" + "CNY" -> "¥110.00"；USD 用 $，其他币种前缀币种代码，金额保留原始字符串避免精度问题 */
export function formatMoney(amount: string, currency: string): string {
  const symbol = currency === 'CNY' ? '¥' : currency === 'USD' ? '$' : currency ? currency + ' ' : ''
  return symbol + amount
}

/** 后端 created_at -> "YYYY-MM-DD HH:mm:ss" */
export function formatTime(iso: string): string {
  const d = new Date(iso)
  if (isNaN(d.getTime())) return iso
  const p = (x: number) => String(x).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}
