<script lang="ts">
/** 卡内模型面板「添加」提交的载荷；页面负责发请求与提示。 */
export interface NewModelInput {
  model_name: string
  context_length: number
  max_output_length: number
  multimodal: boolean
}
</script>

<script setup lang="ts">
/**
 * 上游卡片：原「上游管理」表格的一行 → 一张卡片（设计稿 docs/design/upstreams-cards.html）。
 *
 * 纯展示 + 事件：请求、提示、二次确认都在页面（Upstreams.vue）里；这里只把
 * 表格原有的信息按卡片分区摆出来，并把用户动作 emit 回去。
 *
 * 分区（自上而下）：头部（标记 / 名称 / 备注 / 启用开关 / 更多）→ 端点（Base URL
 * + 主格式与附加端点）→ 余额/额度 → 指标（有效期 / 并发 / 日 / 月上限）→ 底部
 * （编辑 / 模型）。点「模型」在卡内展开模型管理面板（添加 / 拉取 / 配置 / 删除）。
 *
 * 视觉语言（中性克制）：颜色只走令牌，层级靠 1px 描边与表面明度差；格式 chip
 * 不按协议着色——主格式实色描边、附加端点降一级并带 + 号。
 */
import { computed, ref, watch } from 'vue'
import { NButton, NDropdown, NInput, NInputNumber, NSwitch, NTag, type DropdownOption } from 'naive-ui'
import {
  DEFAULT_MODEL_CONTEXT_LENGTH,
  DEFAULT_MODEL_MAX_OUTPUT_LENGTH,
  type Upstream,
  type UpstreamModel,
} from '@/api/upstreams'
import type { BalanceSnapshot } from '@/api/balances'
import { CTX_PRESETS } from '@/composables/useUpstreamColumns'
import { balanceView, balanceTooltip, extraUsageMonthly, formatFetchedAt, type QuotaWindowView } from '@/utils/balance'
import { quotaPercentFromString, quotaStatusFromString } from '@/utils/quota'
import { expiryLabel, isExpired } from '@/utils/upstreamStatus'
import { tagLabel, tagTone } from '@/utils/upstreamTag'
import { formatInt } from '@/utils/format'
import { useClipboard } from '@/composables/useClipboard'
import AppIcon from './AppIcon.vue'
import EmptyState from './EmptyState.vue'

const props = defineProps<{
  upstream: Upstream
  /** 最新余额/额度快照；没有快照的上游显示「暂无快照」 */
  balance?: BalanceSnapshot
  /** 模型面板是否展开 */
  expanded: boolean
  /** 已加载的模型列表（未加载时页面传空数组） */
  models: UpstreamModel[]
  /** 该上游正在拉取模型（面板「拉取模型」按钮转圈） */
  fetching: boolean
  /** 任一上游正在拉取模型（避免重复触发） */
  fetchDisabled: boolean
  /** 头部「更多」菜单的选项：文案、禁用态与危险色由页面决定 */
  moreOptions: DropdownOption[]
  /** 每次成功新增模型后 +1，卡片据此清空模型名输入 */
  modelFormEpoch: number
}>()

const emit = defineEmits<{
  (e: 'toggle', enabled: boolean): void
  (e: 'edit'): void
  (e: 'more', key: string | number): void
  (e: 'history'): void
  (e: 'toggle-models'): void
  (e: 'add-model', input: NewModelInput): void
  (e: 'fetch-models'): void
  (e: 'edit-model', model: UpstreamModel): void
  (e: 'delete-model', modelId: number): void
}>()

/* ---------- 复制出口模型名称 ---------- */
const { copyText } = useClipboard()
/** 不经过别名时该模型的对外名称：上游名/模型名 */
function publicName(m: UpstreamModel): string {
  return `${props.upstream.name}/${m.model_name}`
}
function copyModelName(e: MouseEvent, m: UpstreamModel) {
  const name = publicName(m)
  void copyText(name, e, { success: `已复制出口模型名称：${name}`, fail: `复制失败，请手动复制：${name}` })
}

/* ---------- 余额 / 额度 ---------- */
const balance = computed(() => balanceView(props.balance))
const balanceText = computed(() => (balance.value?.kind === 'balance' ? balance.value.text : null))
const quota = computed(() => (balance.value?.kind === 'quota' ? balance.value : null))
const fetchedAt = computed(() => (props.balance ? formatFetchedAt(props.balance.created_at) : ''))
const balanceTitle = computed(() =>
  props.balance ? balanceTooltip(props.balance) : '点击查看余额/额度历史',
)

/** 额度条阈值与用量面板 / 余额看板同口径（utils/quota）：≥80% 警告，100% 错误。 */
function quotaPercent(w: QuotaWindowView): number {
  return w.missing ? 0 : quotaPercentFromString(w.percent)
}
function quotaTone(w: QuotaWindowView): '' | 'warn' | 'err' {
  const s = quotaStatusFromString(w.percent)
  return s === 'error' ? 'err' : s === 'warning' ? 'warn' : ''
}

/* ---------- 指标 ---------- */
const expiry = computed(() => expiryLabel(props.upstream))
const expiredNow = computed(() => isExpired(props.upstream))
/** 有效期内只显示到分钟（秒在卡片里是噪音），完整时间挂在 title 上。 */
const expiryText = computed(() => (expiry.value.tone === 'ok' ? expiry.value.text.slice(0, 16) : expiry.value.text))
function limitText(n: number): string {
  return n > 0 ? formatInt(n) : '不限'
}

/* ---------- 模型面板：待添加的模型参数（卡内本地状态，折叠即丢弃） ---------- */
const newName = ref('')
const newContextLength = ref<number | null>(DEFAULT_MODEL_CONTEXT_LENGTH)
const newMaxOutput = ref<number | null>(DEFAULT_MODEL_MAX_OUTPUT_LENGTH)
const newMultimodal = ref(false)

// 只在新增成功后清空模型名：失败时保留输入，用户改了再试不必重打一遍
watch(
  () => props.modelFormEpoch,
  () => {
    newName.value = ''
  },
)

function addModel() {
  const name = newName.value.trim()
  if (!name) return
  emit('add-model', {
    model_name: name,
    context_length: newContextLength.value ?? DEFAULT_MODEL_CONTEXT_LENGTH,
    max_output_length: newMaxOutput.value ?? DEFAULT_MODEL_MAX_OUTPUT_LENGTH,
    multimodal: newMultimodal.value,
  })
}
function onNameKeyup(e: KeyboardEvent) {
  if (e.key === 'Enter') addModel()
}
function onModelClick(e: MouseEvent, m: UpstreamModel) {
  // 点关闭按钮只删除，不打开配置弹窗
  if ((e.target as HTMLElement).closest('.n-tag__close')) return
  emit('edit-model', m)
}
function fmtK(n: number): string {
  return n >= 1000 ? Math.round(n / 1000) + 'k' : String(n)
}
</script>

<template>
  <article class="up-card" :class="{ open: expanded, off: !upstream.enabled, expired: expiredNow }">
    <header class="up-head">
      <div class="up-title">
        <div class="up-name-row">
          <n-tag :type="tagTone(upstream.tag)" size="small" :bordered="false">{{ tagLabel(upstream.tag) }}</n-tag>
          <span class="up-name" :title="upstream.name">{{ upstream.name }}</span>
          <n-tag v-if="expiredNow" type="error" size="small" :bordered="false" class="exp-tag">已过期</n-tag>
        </div>
        <div v-if="upstream.remark" class="up-remark" :title="upstream.remark">{{ upstream.remark }}</div>
      </div>
      <div class="up-head-actions">
        <n-switch
          :value="upstream.enabled"
          size="small"
          :title="expiredNow ? '开关开启但已过期，网关会跳过' : upstream.enabled ? '已启用' : '已禁用'"
          :aria-label="'启用 ' + upstream.name"
          @update:value="emit('toggle', $event)"
        />
        <n-dropdown trigger="click" :options="moreOptions" @select="emit('more', $event)">
          <n-button quaternary circle size="small" aria-label="更多操作" title="更多">
            <template #icon><AppIcon name="more" :size="16" /></template>
          </n-button>
        </n-dropdown>
      </div>
    </header>

    <div class="up-body">
      <section class="up-sec">
        <div class="up-url" :title="upstream.base_url">{{ upstream.base_url }}</div>
        <div class="up-formats">
          <span class="chip primary" :title="'主格式：' + upstream.base_url">{{ upstream.format }}</span>
          <span
            v-for="ep in upstream.extra_endpoints ?? []"
            :key="ep.format"
            class="chip extra"
            :title="'附加端点：' + ep.base_url"
          >+ {{ ep.format }}</span>
        </div>
      </section>

      <section
        class="up-sec up-bal"
        role="button"
        tabindex="0"
        :title="balanceTitle"
        @click="emit('history')"
        @keydown.enter.prevent="emit('history')"
        @keydown.space.prevent="emit('history')"
      >
        <div class="up-bal-head">
          <span class="up-label">余额/额度</span>
          <span v-if="balance" class="up-time">更新于 {{ fetchedAt }}</span>
        </div>
        <div class="up-bal-body">
          <div v-if="!balance" class="up-none">暂无快照</div>
          <div v-else-if="balanceText" class="up-amount">{{ balanceText }}</div>
          <div v-else-if="quota" class="up-quotas">
            <div v-for="w in quota.windows" :key="w.id" class="q">
              <div class="q-top">
                <span class="q-label">{{ w.label }}</span>
                <span class="q-pct" :class="w.missing ? 'none' : quotaTone(w)">{{ w.missing ? '—' : w.percent + '%' }}</span>
              </div>
              <div class="quota-bar" :class="quotaTone(w)"><i :style="{ width: quotaPercent(w) + '%' }" /></div>
              <div class="q-reset">{{ w.missing ? '本次未返回' : w.reset ? w.reset + ' 重置' : ' ' }}</div>
            </div>
            <div v-if="quota.extraUsage" class="q q-wallet">
              <div class="q-top">
                <span class="q-label">加油包</span>
                <span class="q-pct">{{ quota.extraUsage.balance }}</span>
              </div>
              <div class="q-wallet-used">{{ extraUsageMonthly(quota.extraUsage) }}</div>
            </div>
          </div>
        </div>
      </section>

      <section class="up-sec">
        <div class="up-metrics">
          <div class="m">
            <div class="up-label">有效期至</div>
            <n-tag v-if="expiry.tone === 'error'" class="m-tag" type="error" size="small" :bordered="false">已过期</n-tag>
            <div
              v-else
              class="m-val"
              :class="{ sm: expiry.tone === 'ok', none: expiry.tone === 'muted' }"
              :title="expiry.tone === 'ok' ? expiry.text : undefined"
            >{{ expiryText }}</div>
          </div>
          <div class="m">
            <div class="up-label">并发上限</div>
            <div class="m-val" :class="{ none: !(upstream.max_concurrent > 0) }">{{ limitText(upstream.max_concurrent) }}</div>
          </div>
          <div class="m">
            <div class="up-label">日 token 上限</div>
            <div class="m-val" :class="{ none: !(upstream.daily_token_limit > 0) }">{{ limitText(upstream.daily_token_limit) }}</div>
          </div>
          <div class="m">
            <div class="up-label">月 token 上限</div>
            <div class="m-val" :class="{ none: !(upstream.monthly_token_limit > 0) }">{{ limitText(upstream.monthly_token_limit) }}</div>
          </div>
        </div>
      </section>
    </div>

    <footer class="up-foot">
      <n-button size="small" secondary @click="emit('edit')">编辑</n-button>
      <!-- 模型数取列表接口的 model_count（展开后才加载明细，不能拿明细长度当计数） -->
      <n-button size="small" quaternary :aria-expanded="expanded" @click="emit('toggle-models')">
        <template #icon><AppIcon :name="expanded ? 'up' : 'down'" :size="14" /></template>
        模型 <span class="num model-num">{{ upstream.model_count ?? 0 }}</span>
      </n-button>
    </footer>

    <section v-if="expanded" class="up-models">
      <div class="mf">
        <n-input v-model:value="newName" size="small" placeholder="模型名，如 gpt-4o" aria-label="模型名" @keyup="onNameKeyup" />
        <n-button type="primary" size="small" @click="addModel">添加</n-button>
      </div>
      <div class="mf mf-params">
        <label class="mf-field">
          <span class="mf-label">上下文长度</span>
          <n-input-number v-model:value="newContextLength" size="small" :min="0" :step="1000" placeholder="上下文长度" />
        </label>
        <span class="presets">
          <n-button
            v-for="p in CTX_PRESETS"
            :key="p.value"
            size="small"
            quaternary
            :type="newContextLength === p.value ? 'primary' : 'default'"
            @click="newContextLength = p.value"
          >{{ p.label }}</n-button>
        </span>
      </div>
      <div class="mf mf-params">
        <label class="mf-field">
          <span class="mf-label">最大输出</span>
          <n-input-number v-model:value="newMaxOutput" size="small" :min="0" :step="1000" placeholder="最大输出长度" />
        </label>
        <span class="mm"><n-switch v-model:value="newMultimodal" size="small" />多模态</span>
        <n-button size="small" secondary :loading="fetching" :disabled="fetchDisabled" @click="emit('fetch-models')">拉取模型</n-button>
      </div>
      <div v-if="models.length" class="mtags">
        <n-tag
          v-for="m in models"
          :key="m.id"
          class="mtag"
          :type="m.manual ? 'default' : 'info'"
          :bordered="false"
          closable
          @click="onModelClick($event, m)"
          @close="emit('delete-model', m.id)"
        >
          <span class="mtag-name">{{ m.model_name }}</span>
          <span v-if="m.manual" class="mtag-x">手动</span>
          <span v-if="m.multimodal" class="mtag-x">多模态</span>
          <span class="mtag-x mono mtag-size">{{ fmtK(m.context_length) }} / {{ fmtK(m.max_output_length) }}</span>
          <button
            type="button"
            class="mtag-copy"
            :aria-label="`复制出口模型名称 ${publicName(m)}`"
            :title="`复制出口模型名称：${publicName(m)}`"
            @click.stop="copyModelName($event, m)"
          >
            <AppIcon name="copy" :size="12" />
          </button>
        </n-tag>
      </div>
      <EmptyState v-else title="暂无模型" hint="可手动添加模型名，或点击「拉取模型」从上游获取" />
    </section>
  </article>
</template>

<style scoped>
.up-card {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  background: var(--bg-elevated);
  border: 1px solid var(--border);
  border-radius: var(--r-lg);
  /* 卡片自身的宽度决定内部排版（窄卡片指标改单列），用容器查询而不是视口断点 */
  container-type: inline-size;
  transition: border-color var(--dur) var(--ease);
}
.up-card:hover,
.up-card.open {
  border-color: var(--border-strong);
}
.up-card.expired {
  border-color: color-mix(in srgb, var(--err) 42%, transparent);
}
.exp-tag {
  flex: none;
}

/* 头部：标记 + 名称 / 备注 / 开关 + 更多 */
.up-head {
  display: flex;
  align-items: flex-start;
  gap: var(--s2);
  padding: 14px 16px 12px;
}
.up-title {
  flex: 1;
  min-width: 0;
}
.up-name-row {
  display: flex;
  align-items: center;
  gap: var(--s2);
  min-width: 0;
}
.up-name {
  font-size: var(--t-md);
  font-weight: 600;
  color: var(--text-1);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.up-card.off .up-name {
  color: var(--text-3);
}
.up-remark {
  margin-top: 3px;
  font-size: var(--t-sm);
  color: var(--text-3);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.up-head-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: none;
  margin-top: -2px;
}

.up-body {
  display: flex;
  flex-direction: column;
  padding: 0 16px;
}
.up-sec {
  padding: 6px 0 10px;
}
.up-label {
  font-size: var(--t-sm);
  color: var(--text-3);
}

/* 端点：Base URL + 主格式 / 附加端点（不靠颜色区分主从） */
.up-url {
  font-family: var(--mono);
  font-size: var(--t-sm);
  color: var(--text-2);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.up-formats {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}
.chip.primary {
  border-color: var(--border-strong);
  color: var(--text-1);
}
.chip.extra {
  background: transparent;
  color: var(--text-3);
}

/* 余额 / 额度：金额与三格额度条占同一高度，同排卡片的分隔线才能对齐 */
.up-bal {
  margin: 2px 0 4px;
  padding: 10px 12px !important;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: var(--bg-subtle);
  cursor: pointer;
  transition: border-color var(--dur) var(--ease);
}
.up-bal:hover {
  border-color: var(--border-strong);
}
.up-bal:focus-visible {
  outline: none;
  box-shadow: var(--ring);
}
.up-bal-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.up-time {
  font-size: var(--t-xs);
  color: var(--text-4);
  white-space: nowrap;
}
.up-bal-body {
  display: flex;
  flex-direction: column;
  justify-content: center;
  min-height: 56px;
}
.up-amount {
  font-family: var(--mono);
  font-size: var(--t-xl);
  font-weight: 600;
  line-height: 1.3;
  color: var(--text-1);
  letter-spacing: -0.01em;
}
.up-none {
  font-size: var(--t-sm);
  color: var(--text-4);
}
.up-quotas {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
.q {
  min-width: 0;
}
.q-top {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 4px;
  font-size: var(--t-sm);
}
.q-label {
  color: var(--text-3);
}
.q-pct {
  font-family: var(--mono);
  color: var(--text-1);
}
.q-pct.none {
  color: var(--text-4);
}
.q-pct.warn {
  color: var(--warn);
}
.q-pct.err {
  color: var(--err);
}
.q .quota-bar {
  width: 100%;
}
.q-reset {
  margin-top: 5px;
  font-size: var(--t-xs);
  color: var(--text-4);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.q-wallet .q-pct {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.q-wallet-used {
  margin-top: 5px;
  font-size: var(--t-xs);
  color: var(--text-4);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* 指标：有效期 / 并发 / 日 / 月 */
.up-metrics {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 16px;
}
.m {
  min-width: 0;
}
.m-val {
  margin-top: 2px;
  font-family: var(--mono);
  font-size: var(--t-base);
  color: var(--text-1);
  font-variant-numeric: tabular-nums;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.m-val.sm {
  font-size: var(--t-sm);
}
.m-val.none {
  font-family: var(--font);
  color: var(--text-4);
}
.m-tag {
  margin-top: 2px;
}

/* 底部：编辑 + 模型展开（margin-top:auto 让操作栏在同排等高的卡片里贴底） */
.up-foot {
  margin-top: auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 16px;
  border-top: 1px solid var(--border);
}

/* 模型面板（展开态）：次级表面，与卡片主体分层 */
.model-num {
  margin-left: 4px;
  font-size: var(--t-xs);
  color: var(--text-3);
}
.up-models {
  padding: 12px 16px 14px;
  border-top: 1px solid var(--border);
  border-radius: 0 0 calc(var(--r-lg) - 1px) calc(var(--r-lg) - 1px);
  background: var(--bg-subtle);
}
.mf {
  display: flex;
  align-items: center;
  gap: 8px;
}
.mf + .mf {
  margin-top: 8px;
}
.mf .n-input,
.mf .n-input-number {
  flex: 1 1 auto;
  min-width: 0;
}
.presets {
  display: flex;
  gap: 2px;
  flex: none;
}
.mm {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex: none;
  font-size: var(--t-sm);
  color: var(--text-2);
}
.mtags {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 12px;
  max-height: 248px;
  overflow-y: auto;
}
.mtag {
  width: 100%;
  justify-content: flex-start;
}
.mf-label {
  display: block;
  margin-bottom: 4px;
  font-size: 11px;
  color: var(--text-4);
}
.mf-field {
  display: block;
  flex: 1 1 auto;
  min-width: 0;
}
.mtag-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.mtag-x {
  flex: none;
  margin-left: 8px;
  font-size: var(--t-xs);
  color: var(--text-3);
}
.mtag-x:last-of-type {
  margin-left: auto;
}
.mtag-copy {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 5px;
  background: transparent;
  color: var(--text-4);
  cursor: pointer;
  transition:
    background var(--dur) var(--ease),
    color var(--dur) var(--ease),
    border-color var(--dur) var(--ease);
}
.mtag-copy:hover {
  background: var(--bg-subtle);
  border-color: var(--border);
  color: var(--text-1);
}
.mtag-copy:focus-visible {
  outline: none;
  box-shadow: var(--ring);
}
.up-models :deep(.empty-hint) {
  padding: 20px 8px 6px;
}

/* 窄卡片：指标改单列 */
@container (max-width: 300px) {
  .up-metrics {
    grid-template-columns: 1fr;
  }
}
.up-models .mtag {
  background: var(--bg-elevated) !important;
  border: 1px solid var(--border) !important;
  color: var(--text-1) !important;
  gap: 8px;
}
.up-models .mtag :deep(.n-tag__content) {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
}
.up-models .mtag .mtag-name {
  color: var(--text-1) !important;
  margin-right: 0;
}
.up-models .mtag .mtag-x {
  margin-left: 0 !important;
  margin-right: 0 !important;
  color: var(--text-3) !important;
}
.up-models .mtag .mtag-size {
  margin-left: auto !important;
  color: var(--text-4) !important;
}
</style>
