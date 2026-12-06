/**
 * 上游管理页仍在用的表格列：余额/额度历史弹窗。
 *
 * 上游列表本身已从表格改成卡片（components/UpstreamCard.vue），原来的 14 列
 * 列定义与展开行模型面板随之删除；这里只剩历史弹窗那三列，以及卡内模型面板
 * 与模型编辑弹窗共用的上下文长度档位。
 */
import { h } from 'vue'
import { NTag } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import type { BalanceSnapshot } from '@/api/balances'
import { balanceSummary } from '@/utils/balance'
import { formatTime } from '@/utils/format'

/** 上下文长度常用档位（卡内模型面板与模型编辑弹窗共用）。 */
export const CTX_PRESETS = [
  { label: '200k', value: 200000 },
  { label: '400k', value: 400000 },
  { label: '1M', value: 1000000 },
]

export function useUpstreamColumns() {
  const historyColumns: DataTableColumns<BalanceSnapshot> = [
    { title: '时间', key: 'created_at', width: 170, render: (row) => h('span', { class: 'mono', style: 'font-size: var(--t-sm)' }, formatTime(row.created_at)) },
    { title: '厂商', key: 'vendor', width: 110, render: (row) => h(NTag, { size: 'small', bordered: false }, { default: () => row.vendor }) },
    { title: '内容', key: 'payload', render: (row) => h('span', { class: 'mono', style: 'font-size: var(--t-sm)' }, balanceSummary(row) ?? '-') },
  ]

  return { historyColumns }
}
