<script setup lang="ts">
import { ref, computed, onMounted, h, reactive } from 'vue'
import { NButton, NPopconfirm, NTag, NTooltip, useMessage } from 'naive-ui'
import type { DataTableColumns, SelectOption } from 'naive-ui'
import {
  fetchBills, fetchBillSummary, createBill, updateBill, deleteBill,
  type Bill, type BillSummary, type BillUpstreamTotal, type BillBucket,
} from '@/api/bills'
import { listUpstreams, type Upstream } from '@/api/upstreams'
import { formatInt } from '@/utils/format'
import { formatBillMoney, formatBillPercent, microsToAmount, bucketLabel, dateParam, amountInputError, billDetailText, perCurrencyLabel } from '@/utils/bill'
import { currentMonthRange, lastNDays, currentYear } from '@/utils/range'
import PageHeader from '@/components/PageHeader.vue'
import StatCard from '@/components/StatCard.vue'
import EmptyState from '@/components/EmptyState.vue'
import AppIcon from '@/components/AppIcon.vue'
import BarChart from '@/components/BarChart.vue'
import { errText } from '@/utils/errText'

const message = useMessage()

/* ---- 筛选状态：趋势图 / 按上游汇总 / 明细共用同一时间范围与上游过滤 ---- */
// 清空范围 = 后端的缺省回看窗口（summary 三份聚合共用同一个窗口，口径一致）
const range = ref<[number, number] | null>(currentMonthRange())
const rangeShortcuts: Record<string, () => [number, number]> = {
  '本月': currentMonthRange,
  '近 30 天': () => lastNDays(30),
  '今年': currentYear,
}
const upstreamFilter = ref<number | null>(null)
// 趋势桶档位；日期范围与上游过滤对三块数据都生效
const bucket = ref<BillBucket>('day')
// 趋势一次只展示一种币种；不同币种不能堆叠或共用 Y 轴合计。
const trendCurrency = ref('CNY')

const upstreams = ref<Upstream[]>([])
const upstreamOptions = computed<SelectOption[]>(() =>
  upstreams.value.map((u) => ({ label: u.enabled ? u.name : `${u.name}（已禁用）`, value: u.id })),
)

function rangeDates(): { from?: string; to?: string } {
  if (!range.value) return {}
  return { from: dateParam(range.value[0]), to: dateParam(range.value[1]) }
}
function filterParams() {
  const { from, to } = rangeDates()
  return { upstream_id: upstreamFilter.value ?? undefined, from, to }
}

/* ---- 汇总（趋势桶 + 按上游 + 按来源，后端保证同一窗口） ---- */
const summary = ref<BillSummary>({ buckets: [], upstreams: [], kinds: [] })
const summaryLoading = ref(false)
const trendCurrencies = computed(() => [...new Set(summary.value.upstreams.map((u) => u.currency))].sort())
const trendCurrencyOptions = computed<SelectOption[]>(() => trendCurrencies.value.map((currency) => ({ label: currency, value: currency })))
const trendTotalLabel = computed(() => {
  let sum = 0n
  for (const b of summary.value.buckets) {
    for (const a of b.amounts) {
      if (a.currency === trendCurrency.value) sum += BigInt(a.amount_micros)
    }
  }
  return summary.value.buckets.length ? formatBillMoney(sum.toString(), trendCurrency.value) : ''
})

// 请求序号守卫（useUpstreamList 同款）：快速改筛选时迟到的旧响应不得覆盖新数据
let summarySeq = 0
async function loadSummary() {
  const seq = ++summarySeq
  summaryLoading.value = true
  try {
    const s = await fetchBillSummary({ bucket: bucket.value, ...filterParams() })
    if (seq === summarySeq) {
      summary.value = s
      if (!trendCurrencies.value.includes(trendCurrency.value)) {
        trendCurrency.value = trendCurrencies.value[0] ?? ''
      }
    }
  } catch (e) {
    if (seq === summarySeq) {
      summary.value = { buckets: [], upstreams: [], kinds: [] }
      message.error('加载账单汇总失败：' + errText(e))
    }
  } finally {
    if (seq === summarySeq) summaryLoading.value = false
  }
}

const upstreamTotals = computed(() => summary.value.upstreams)
const visibleUpstreamTotals = computed(() =>
  upstreamTotals.value.filter((u) => u.currency === trendCurrency.value || trendCurrencies.value.length <= 1),
)
const upstreamCount = computed(() => new Set(upstreamTotals.value.map((u) => u.upstream_id)).size)
const totalCount = computed(() => upstreamTotals.value.reduce((a, u) => a + u.count, 0))
// 合计按币种各自归并（后端拆行正是因为跨币种加总没有意义）
const grandTotalLabel = computed(() => perCurrencyLabel(upstreamTotals.value))
// 每币种小计，占比在其币种内部计算
const totalsByCurrency = computed(() => {
  const m = new Map<string, bigint>()
  for (const u of upstreamTotals.value) m.set(u.currency, (m.get(u.currency) ?? 0n) + BigInt(u.amount_micros))
  return m
})
function kindLabel(kind: Bill['kind']): { count: number; label: string } {
  const rows = summary.value.kinds.filter((k) => k.kind === kind)
  return { count: rows.reduce((a, k) => a + k.count, 0), label: perCurrencyLabel(rows) }
}

/* ---- 趋势图 ---- */
const trendLabels = computed(() => summary.value.buckets.map((b) => bucketLabel(b.bucket)))
const trendAmountMicros = computed(() => summary.value.buckets.map((b) =>
  b.amounts.find((a) => a.currency === trendCurrency.value)?.amount_micros ?? '0',
))
const trendSeries = computed(() => [
  {
    name: `消费金额（${trendCurrency.value}）`,
    color: 'var(--chart-1)',
    // 只有绘图坐标可以转成 number；卡片、表格、占比和编辑始终走 BigInt。
    values: trendAmountMicros.value.map((micros) => Number(micros) / 1_000_000),
  },
])
// 图表只画当前币种，tooltip 与坐标轴也使用同一币种格式化。
function chartMoney(n: number): string {
  // tooltip 的值来自某个桶：找回原始字符串，避免大 int64 经绘图 number 往返后失真。
  // 非桶值（例如 Y 轴刻度）没有原始金额，才使用近似的 micros 回退。
  const index = trendSeries.value[0].values.indexOf(n)
  const micros = index >= 0
    ? trendAmountMicros.value[index]
    : BigInt(Math.round(n * 1_000_000)).toString()
  return formatBillMoney(micros, trendCurrency.value || 'CNY')
}

/* ---- 明细 ---- */
const bills = ref<Bill[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const billsLoading = ref(false)
// 页头刷新按钮的忙碌态：任一数据块还在拉取就算忙
const loading = computed(() => summaryLoading.value || billsLoading.value)

let billsSeq = 0
async function loadBills() {
  const seq = ++billsSeq
  billsLoading.value = true
  try {
    const r = await fetchBills({ bucket: bucket.value, page: page.value, size: pageSize, ...filterParams() })
    if (seq !== billsSeq) return
    bills.value = r.data
    total.value = r.total
  } catch (e) {
    if (seq === billsSeq) message.error('加载账单明细失败：' + errText(e))
  } finally {
    if (seq === billsSeq) billsLoading.value = false
  }
}

// 改筛选（范围/上游/档位）回第 1 页，汇总与明细一起重查
function onFilterChange() {
  page.value = 1
  loadAll()
}

function loadAll() {
  loadSummary()
  loadBills()
}

// 显式日期范围与 bucket 无关，只重查汇总；清空范围后明细也采用 bucket 的
// 缺省回看窗口，因此必须一起重查，否则图表与明细会停留在不同窗口。
function onBucketChange() {
  if (range.value) loadSummary()
  else onFilterChange()
}

/* ---- 表格列 ---- */
// billed_at 的 JSON 串自带服务端本地日期前缀（手动记账是当日零点）：直接取
// 字符串前缀而不是 new Date() 换算——后者按浏览器时区解释，跨时区的浏览器会
// 把日期看偏一天（而且与后端按服务端本地日分桶的口径对不上）。
// 手动记账只到日；自动记账来自快照，展示到分钟帮助对账。
function billDateLabel(b: Bill): string {
  const s = b.billed_at ?? ''
  return b.kind === 'auto' && s.length >= 16 ? s.slice(0, 16).replace('T', ' ') : s.slice(0, 10)
}

const billColumns: DataTableColumns<Bill> = [
  { title: '账单日期', key: 'billed_at', width: 150, render: (row) => h('span', { class: 'mono', style: 'font-size: var(--t-sm)' }, billDateLabel(row)) },
  { title: '上游', key: 'upstream_name', width: 150, ellipsis: { tooltip: true } },
  {
    title: '类型',
    key: 'kind',
    width: 92,
    render: (row) => {
      const tag = h(NTag, { size: 'small', bordered: false, type: row.kind === 'auto' ? 'info' : 'default' }, { default: () => (row.kind === 'auto' ? '自动' : '手动') })
      const text = billDetailText(row.detail)
      // 自动账单悬浮展示推导依据（前后余额），金额怎么来的可审计
      if (row.kind !== 'auto' || !text) return tag
      return h(NTooltip, null, { trigger: () => tag, default: () => text })
    },
  },
  {
    title: '金额',
    key: 'amount_micros',
    width: 168,
    align: 'right',
    render: (row) => h('span', { class: 'mono num-nw', style: 'font-weight: 600; color: var(--text-1)' }, formatBillMoney(row.amount_micros, row.currency)),
  },
  {
    title: '备注',
    key: 'note',
    minWidth: 180,
    ellipsis: { tooltip: true },
    render: (row) => h('span', { style: row.note ? '' : 'color: var(--text-4)' }, row.note || '—'),
  },
  {
    title: '操作',
    key: 'actions',
    width: 130,
    render: (row) =>
      h('div', { style: 'display: flex; gap: 4px' }, [
        row.kind === 'manual'
          ? h(NButton, { size: 'small', quaternary: true, type: 'primary', onClick: () => openEdit(row) }, { default: () => '编辑' })
          : null,
        h(NPopconfirm, { onPositiveClick: () => removeBill(row) }, {
          trigger: () => h(NButton, { size: 'small', quaternary: true, type: 'error' }, { default: () => '删除' }),
          default: () => '删除这条账单？',
        }),
      ]),
  },
]

const upstreamColumns: DataTableColumns<BillUpstreamTotal> = [
  { title: '上游', key: 'upstream_name', minWidth: 160, ellipsis: { tooltip: true } },
  { title: '消费金额', key: 'amount_micros', width: 140, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'font-weight: 600; color: var(--text-1)' }, formatBillMoney(row.amount_micros, row.currency)) },
  { title: '笔数', key: 'count', width: 80, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, formatInt(row.count)) },
  // 列表已按单一币种过滤，同列占比分母一致，合计恒为 100%
  { title: '占比', key: 'share', width: 96, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, formatBillPercent(row.amount_micros, (totalsByCurrency.value.get(row.currency) ?? 0n).toString())) },
]

/* ---- 记账表单 ---- */
const showForm = ref(false)
const editing = ref<Bill | null>(null)
const form = reactive({
  upstream_id: null as number | null,
  date: null as number | null,
  amount: '',
  currency: 'CNY',
  note: '',
})

function openCreate() {
  editing.value = null
  form.upstream_id = upstreamFilter.value ?? (upstreams.value[0]?.id ?? null)
  form.date = Date.now()
  form.amount = ''
  form.currency = 'CNY'
  form.note = ''
  showForm.value = true
}

function openEdit(b: Bill) {
  editing.value = b
  form.upstream_id = b.upstream_id
  // 日期从 billed_at 的服务端本地日期前缀取（不用 new Date() 换算成浏览器
  // 时区——那会让跨时区浏览器的「保存不改日期」把账单挪一天）；无时区部分的
  // "YYYY-MM-DDT00:00:00" 按本地时区解析，dateParam 能原样还原。
  const day = (b.billed_at ?? '').slice(0, 10)
  const parsed = new Date(`${day}T00:00:00`)
  form.date = isNaN(parsed.getTime()) ? null : parsed.getTime()
  form.amount = microsToAmount(b.amount_micros)
  form.currency = b.currency
  form.note = b.note
  showForm.value = true
}

async function submitForm() {
  const amtErr = amountInputError(form.amount)
  if (amtErr) {
    message.warning(amtErr)
    return
  }
  if (form.upstream_id == null) {
    message.warning('请选择上游')
    return
  }
  if (form.date == null) {
    message.warning('请选择账单日期')
    return
  }
  const currency = form.currency.trim().toUpperCase()
  if (!currency) {
    message.warning('请填写币种')
    return
  }
  const input = {
    upstream_id: form.upstream_id,
    date: dateParam(form.date),
    amount: form.amount.trim(),
    currency,
    note: form.note.trim() || undefined,
  }
  try {
    if (editing.value) {
      await updateBill(editing.value.id, input)
      message.success('账单已更新')
    } else {
      await createBill(input)
      message.success('已记一笔')
    }
    showForm.value = false
    onFilterChange()
  } catch (e) {
    message.error((editing.value ? '更新失败：' : '记账失败：') + errText(e))
  }
}

async function removeBill(b: Bill) {
  try {
    await deleteBill(b.id)
    message.success('已删除')
    // 删除末页唯一一行后回退一页，避免 controlled pagination 停留在空页。
    if (bills.value.length === 1 && page.value > 1) page.value--
    loadAll()
  } catch (e) {
    message.error('删除失败：' + errText(e))
  }
}

async function loadUpstreams() {
  // 账单页选上游要含禁用的：禁用上游的历史账单仍在，也要能继续手动记
  try {
    upstreams.value = await listUpstreams('all')
  } catch (e) {
    message.error('加载上游列表失败：' + errText(e))
  }
}

onMounted(() => {
  loadUpstreams()
  loadAll()
})
</script>

<template>
  <div>
    <PageHeader
      crumb="观测 / 账单"
      title="账单"
      description="上游消费流水：余额类上游按余额变动自动记账，其余手动记一笔"
    >
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="loadAll">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
        <n-button type="primary" @click="openCreate">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          记一笔
        </n-button>
      </template>
    </PageHeader>

    <!-- 筛选条：时间范围与上游过滤同时作用于趋势图、按上游汇总与账单明细 -->
    <div class="filter-bar">
      <div class="filter-bar-left">
        <span class="toolbar-label">筛选</span>
        <n-date-picker
          v-model:value="range"
          type="daterange"
          size="small"
          clearable
          :is-date-disabled="(ts: number) => ts > Date.now()"
          :shortcuts="rangeShortcuts"
          class="filter-range"
          @update:value="onFilterChange"
        />
        <n-select
          :value="upstreamFilter"
          size="small"
          clearable
          filterable
          placeholder="全部上游"
          :options="upstreamOptions"
          :consistent-menu-width="false"
          class="filter-upstream"
          @update:value="(v: number | null) => { upstreamFilter = v; onFilterChange() }"
        />
      </div>
      <div class="filter-bar-right">
        <span class="muted">作用于下方全部图表与表格</span>
      </div>
    </div>

    <div class="stat-grid bills-kpis">
      <StatCard label="支出合计" :value="grandTotalLabel || '—'" :sub="'共 ' + formatInt(totalCount) + ' 笔 · 按币种分别合计'" icon="wallet" />
      <StatCard label="自动记账金额" :value="kindLabel('auto').label || formatInt(kindLabel('auto').count)" :sub="'共 ' + formatInt(kindLabel('auto').count) + ' 笔 · 来自余额快照联动'" icon="pulse" />
      <StatCard label="手动记账金额" :value="kindLabel('manual').label || formatInt(kindLabel('manual').count)" :sub="'共 ' + formatInt(kindLabel('manual').count) + ' 笔 · 手动补记'" icon="doc" />
      <StatCard label="涉及上游" :value="formatInt(upstreamCount)" sub="按当前范围与过滤条件" icon="layers" />
    </div>


    <n-card title="消费趋势" class="panel">
      <template #header-extra>
        <div class="toolbar toolbar-tight">
          <span class="trend-total mono">{{ trendTotalLabel }}</span>
          <n-select
            v-if="trendCurrencies.length"
            v-model:value="trendCurrency"
            size="small"
            aria-label="趋势币种"
            :options="trendCurrencyOptions"
            class="currency-select"
          />
          <n-radio-group v-model:value="bucket" size="small" @update:value="onBucketChange">
            <n-radio-button value="day">按日</n-radio-button>
            <n-radio-button value="month">按月</n-radio-button>
            <n-radio-button value="year">按年</n-radio-button>
          </n-radio-group>
        </div>
      </template>
      <BarChart v-if="trendLabels.length" :labels="trendLabels" :series="trendSeries" mode="stacked" :format-value="chartMoney" />
      <EmptyState v-else title="当前范围暂无账单" hint="换个时间范围或清空筛选试试" />
    </n-card>

    <n-card title="按上游汇总" class="panel">
      <template #header-extra><span class="muted" style="font-size: var(--t-sm)">按币种分档 · 当前 {{ trendCurrency }} · 合计 {{ trendTotalLabel }}</span></template>
      <n-data-table
        :bordered="false"
        :columns="upstreamColumns"
        :data="visibleUpstreamTotals"
        :loading="summaryLoading"
        :scroll-x="560"
      >
        <template #empty>
          <EmptyState title="当前范围暂无账单" hint="换个时间范围或清空筛选试试" />
        </template>
      </n-data-table>
    </n-card>

    <n-card title="账单明细" class="panel">
      <n-data-table
        :bordered="false"
        :columns="billColumns"
        :data="bills"
        :loading="billsLoading"
        :scroll-x="860"
        remote
        :pagination="{ page: page, pageSize, itemCount: total, onChange: (p: number) => { page = p; loadBills() } }"
      >
        <template #empty>
          <EmptyState title="当前范围暂无账单" hint="换个时间范围或清空筛选试试" />
        </template>
      </n-data-table>
    </n-card>

    <n-modal :show="showForm" @update:show="(s: boolean) => { showForm = s }">
      <n-card
        :title="editing ? '编辑账单' : '记一笔'"
        :bordered="false"
        style="width: min(460px, calc(100vw - 32px))"
        role="dialog"
        aria-modal="true"
      >
        <n-form label-placement="top">
          <n-form-item label="上游">
            <n-select v-model:value="form.upstream_id" :options="upstreamOptions" filterable placeholder="选择上游" />
          </n-form-item>
          <n-form-item label="账单日期">
            <n-date-picker
              v-model:value="form.date"
              type="date"
              style="width: 100%"
              :is-date-disabled="(ts: number) => ts > Date.now()"
              clearable
            />
          </n-form-item>
          <n-form-item label="金额">
            <n-input v-model:value="form.amount" placeholder="如 12.50" @keydown.enter="submitForm" />
          </n-form-item>
          <n-form-item label="币种">
            <n-input v-model:value="form.currency" placeholder="如 CNY / USD" maxlength="16" @keydown.enter="submitForm" />
          </n-form-item>
          <n-form-item label="备注（可选）">
            <n-input v-model:value="form.note" placeholder="如：订阅费、充值赠送扣除等" />
          </n-form-item>
        </n-form>
        <n-alert type="info" :show-icon="false" style="margin-bottom: 4px">
          金额按上游的计费币种填写（余额类上游与其余额同币种）。
        </n-alert>
        <template #footer>
          <div style="text-align: right">
            <n-button @click="showForm = false" style="margin-right: 8px">取消</n-button>
            <n-button type="primary" @click="submitForm">保存</n-button>
          </div>
        </template>
      </n-card>
    </n-modal>
  </div>
</template>

<style scoped>
.header-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--s2);
}

/* 卡片标题栏里的控件行：复用共享 .toolbar，只需要去掉它自带的下外边距 */
.toolbar-tight {
  margin-bottom: 0;
  justify-content: flex-end;
}
/* 主操作靠右，筛选控件靠左 */
.toolbar-primary {
  margin-left: auto;
}
/* 筛选控件：可伸缩 + 最小宽度，窄屏换行时不会被压扁 */
.filter-range {
  flex: 1 1 260px;
  min-width: 220px;
  max-width: 340px;
}
.filter-upstream {
  flex: 0 1 180px;
  min-width: 150px;
}
.currency-select {
  width: 96px;
  min-width: 88px;
}
.trend-total {
  font-weight: 600;
  color: var(--text-1);
}

/* 窄屏：筛选控件整行铺开，主操作不再靠右；stat-grid 本身是 auto-fit 栅格，
   卡片会自动折行，这里只处理工具条与页头操作区。 */
@media (max-width: 720px) {
  .filter-range,
  .filter-upstream {
    flex: 1 1 100%;
    max-width: none;
  }
  .toolbar-primary {
    margin-left: 0;
  }
}
</style>
