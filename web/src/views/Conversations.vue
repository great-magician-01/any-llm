<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, h } from 'vue'
import { useMessage, NButton } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { fetchConversations, fetchConversation, type ConversationListItem, type ConversationDetail,
  fetchConvSessions, fetchConvSession, type ConvSessionListItem, type ConvSessionDetail } from '@/api/conversations'
import { formatInt, formatTime } from '@/utils/format'
import { parseIR, type IRContentBlock, type IRRequest, type IRResponse } from '@/utils/ir'
import { errText } from '@/utils/errText'
import AppIcon from '@/components/AppIcon.vue'
import IrContent from '@/components/IrContent.vue'
import PageHeader from '@/components/PageHeader.vue'
import EmptyState from '@/components/EmptyState.vue'

const message = useMessage()
const rows = ref<ConversationListItem[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
// SQLite 下后端返回 disabled: true（对话归档仅 PostgreSQL / MySQL 记录）
const disabled = ref(false)

async function load() {
  loading.value = true
  try {
    const r = await fetchConversations(page.value, pageSize)
    rows.value = r.data
    total.value = r.total
    disabled.value = !!r.disabled
  } catch (e) {
    message.error('加载失败：' + errText(e))
  } finally {
    loading.value = false
  }
}

/* ---- 表格单元的统一排版（不混用多种标签规格） ---- */

/** 等宽文本：模型名 / 标识 / 数字，统一 --t-sm 字号 */
function monoCell(text: string) {
  return h('span', { class: 'mono', style: 'font-size: var(--t-sm); white-space: nowrap' }, text)
}

/** 状态：.status + .status-dot（成功 / 失败） */
function statusCell(ok: boolean) {
  return h('span', { class: 'status' }, [
    h('i', { class: ['status-dot', ok ? 'ok' : 'err'] }),
    ok ? '成功' : '失败',
  ])
}

/** Harness：小号 chip（等宽、1px 描边），无值时占位 */
function harnessCell(name?: string) {
  return name ? h('span', { class: 'chip' }, name) : h('span', { class: 'muted' }, '—')
}

const columns: DataTableColumns<ConversationListItem> = [
  { title: '时间', key: 'created_at', width: 162, render: (row) => monoCell(formatTime(row.created_at)) },
  { title: '模型', key: 'model', minWidth: 168, ellipsis: { tooltip: true }, render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); font-weight: 600; color: var(--text-1)' }, row.model) },
  { title: '上游', key: 'upstream_name', width: 128, ellipsis: { tooltip: true }, render: (row) => h('span', { class: 'num-nw', style: 'font-size: var(--t-sm)' }, row.upstream_name) },
  { title: 'Harness', key: 'harness', width: 112, render: (row) => harnessCell(row.harness) },
  { title: '格式', key: 'format', width: 170, render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: 11.5px; color: var(--text-3)' }, row.in_format + ' → ' + row.up_format) },
  { title: 'Tokens', key: 'total_tokens', width: 104, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm); font-weight: 600; color: var(--text-1)', title: '输入 ' + formatInt(row.prompt_tokens) + ' · 输出 ' + formatInt(row.completion_tokens) + ' · 缓存读 ' + formatInt(row.cache_read_tokens) }, formatInt(row.total_tokens)) },
  { title: '状态', key: 'status', width: 128, render: (row) => h('div', { style: 'display:flex;align-items:center;gap:6px;white-space:nowrap' }, [
    statusCell(row.status === 'ok'),
    h('span', { style: 'font-size: 11px; color: var(--text-4)' }, row.stream ? '流式' : '非流式'),
  ]) },
  {
    title: '操作',
    key: 'actions',
    width: 78,
    align: 'right',
    render: (row) => h(NButton, { text: true, type: 'primary', size: 'small', onClick: () => openDetail(row) }, { default: () => '查看' }),
  },
]

/* ---- 详情抽屉 ---- */
const showDrawer = ref(false)
const detail = ref<ConversationDetail | null>(null)
const detailError = ref('')
const showRaw = ref(false)

const reqIR = computed(() => (detail.value ? parseIR<IRRequest>(detail.value.request_ir) : null))
const respIR = computed(() => (detail.value ? parseIR<IRResponse>(detail.value.response_ir) : null))
const systemBlocks = computed(() => reqIR.value?.System ?? [])
const messages = computed(() => reqIR.value?.Messages ?? [])
const replyBlocks = computed(() => respIR.value?.Content ?? [])

async function openDetail(row: ConversationListItem) {
  showDrawer.value = true
  detail.value = null
  detailError.value = ''
  showRaw.value = false
  try {
    detail.value = await fetchConversation(row.id)
  } catch (e) {
    // 抽屉里给一行内联错误（不直接关掉，用户还能看到是哪条记录出的问题）
    detailError.value = '加载详情失败：' + errText(e)
    message.error(detailError.value)
  }
}

/** 美化 IR 原始 JSON 文本，解析失败时原样展示 */
function prettyRaw(json: string): string {
  try {
    return JSON.stringify(JSON.parse(json), null, 2)
  } catch {
    return json
  }
}

/* ---- 会话聚合 tab ---- */
const tab = ref<'requests' | 'sessions'>('requests')
const sessRows = ref<ConvSessionListItem[]>([])
const sessTotal = ref(0)
const sessPage = ref(1)
const sessLoaded = ref(false)
const sessLoading = ref(false)

async function loadSessions() {
  sessLoading.value = true
  try {
    const r = await fetchConvSessions(sessPage.value, pageSize)
    sessRows.value = r.data
    sessTotal.value = r.total
    if (r.disabled) disabled.value = true
    sessLoaded.value = true
  } catch (e) {
    message.error('加载失败：' + errText(e))
  } finally {
    sessLoading.value = false
  }
}

function onTabChange(t: string | number) {
  if (t === 'sessions' && !sessLoaded.value) loadSessions()
}

function refresh() {
  if (tab.value === 'sessions') loadSessions()
  else load()
}

const sessColumns: DataTableColumns<ConvSessionListItem> = [
  { title: '会话 ID', key: 'session_id', minWidth: 164, ellipsis: { tooltip: true }, render: (row) => monoCell(row.session_id) },
  { title: 'Harness', key: 'harness', width: 104, render: (row) => harnessCell(row.harness) },
  { title: '模型', key: 'model', minWidth: 150, ellipsis: { tooltip: true }, render: (row) => h('span', { class: 'mono num-nw', style: 'font-size: var(--t-sm)' }, row.model) },
  { title: '轮数', key: 'turn_count', width: 64, align: 'right', render: (row) => h('span', { class: 'mono num-nw' }, String(row.turn_count)) },
  { title: 'Tokens', key: 'total_tokens', width: 104, align: 'right', render: (row) => h('span', { class: 'mono num-nw', style: 'font-weight: 600; color: var(--text-1)' }, formatInt(row.total_tokens)) },
  { title: '状态', key: 'status', width: 92, render: (row) => statusCell(row.status === 'ok') },
  { title: '首轮时间', key: 'created_at', width: 158, render: (row) => monoCell(formatTime(row.created_at)) },
  { title: '最后活跃', key: 'last_active_at', width: 158, render: (row) => monoCell(formatTime(row.last_active_at)) },
  { title: '操作', key: 'actions', width: 72, align: 'right', render: (row) => h(NButton, { text: true, type: 'primary', size: 'small', onClick: () => openSession(row) }, { default: () => '查看' }) },
]

/* ---- 会话详情抽屉 ---- */
const showSessDrawer = ref(false)
const sessDetail = ref<ConvSessionDetail | null>(null)
const sessDetailError = ref('')

interface SessionMessage { Role: string; Content?: IRContentBlock[] }
function isToolOnly(m: SessionMessage): boolean {
  return !!m.Content && m.Content.length > 0 && m.Content.every((b) => b.Type === 'tool_result')
}
function msgRoleLabel(m: SessionMessage): string {
  if (m.Role === 'assistant') return '助手'
  if (isToolOnly(m)) return '工具返回'
  return m.Role === 'user' ? '用户' : m.Role
}
const sessMessages = computed<SessionMessage[]>(() => {
  if (!sessDetail.value?.messages) return []
  try {
    const arr = JSON.parse(sessDetail.value.messages)
    return Array.isArray(arr) ? arr : []
  } catch {
    return []
  }
})

function markerText(m: SessionMessage): string {
  return m.Content?.[0]?.Text || '历史已压缩'
}

async function openSession(row: ConvSessionListItem) {
  showSessDrawer.value = true
  sessDetail.value = null
  sessDetailError.value = ''
  try {
    sessDetail.value = await fetchConvSession(row.id)
  } catch (e) {
    sessDetailError.value = '加载会话失败：' + errText(e)
    message.error(sessDetailError.value)
  }
}

/* ---- 抽屉宽度：窄视口按视口钳制，不写死 720 ---- */
const viewportWidth = ref(typeof window === 'undefined' ? 1280 : window.innerWidth)
const drawerWidth = computed(() => Math.min(720, Math.max(320, viewportWidth.value - 32)))

function onResize() {
  viewportWidth.value = window.innerWidth
}

onMounted(() => {
  window.addEventListener('resize', onResize)
  load()
})
onUnmounted(() => window.removeEventListener('resize', onResize))
</script>

<template>
  <div>
    <PageHeader crumb="观测 / 对话记录" title="对话记录" description="查看归档的完整请求与响应内容">
      <template #actions>
        <n-button quaternary circle :loading="loading" aria-label="刷新" title="刷新" @click="refresh">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
      </template>
    </PageHeader>

    <n-card v-if="disabled" class="panel">
      <EmptyState title="对话归档未启用" hint="仅在使用 PostgreSQL 或 MySQL（DB_TYPE=postgres/mysql）时记录" />
    </n-card>

    <n-tabs v-else v-model:value="tab" type="line" animated @update:value="onTabChange">
      <n-tab-pane name="requests" tab="按请求">
        <n-card title="对话明细" class="panel">
          <template #header-extra>
            <span class="toolbar-label">共 {{ formatInt(total) }} 条</span>
          </template>
          <n-data-table
            :bordered="false"
            :columns="columns"
            :data="rows"
            :loading="loading"
            :scroll-x="1090"
            remote
            :pagination="{ page: page, pageSize, itemCount: total, onChange: (p: number) => { page = p; load() } }"
          >
            <template #empty>
              <EmptyState title="暂无对话记录" />
            </template>
          </n-data-table>
        </n-card>
      </n-tab-pane>
      <n-tab-pane name="sessions" tab="按会话">
        <n-card title="会话聚合" class="panel">
          <template #header-extra>
            <span class="toolbar-label">共 {{ formatInt(sessTotal) }} 个会话</span>
          </template>
          <n-data-table
            :bordered="false"
            :columns="sessColumns"
            :data="sessRows"
            :loading="sessLoading"
            :scroll-x="1110"
            remote
            :pagination="{ page: sessPage, pageSize, itemCount: sessTotal, onChange: (p: number) => { sessPage = p; loadSessions() } }"
          >
            <template #empty>
              <EmptyState title="暂无会话记录" />
            </template>
          </n-data-table>
        </n-card>
      </n-tab-pane>
    </n-tabs>

    <n-drawer v-model:show="showDrawer" :width="drawerWidth" placement="right">
      <n-drawer-content :title="detail ? `对话详情 #${detail.id}` : '对话详情'" closable>
        <div v-if="detailError" class="drawer-error">{{ detailError }}</div>
        <div v-else-if="!detail" class="empty-hint">加载中…</div>
        <template v-else>
          <n-descriptions :column="2" size="small" class="kv">
            <n-descriptions-item label="模型">
              <span class="mono">{{ detail.model }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="上游">{{ detail.upstream_name }}</n-descriptions-item>
            <n-descriptions-item label="Harness">{{ detail.harness || '—' }}</n-descriptions-item>
            <n-descriptions-item label="格式">
              <span class="mono">{{ detail.in_format }} → {{ detail.up_format }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="User-Agent" :span="2">
              <span class="mono ua-text">{{ detail.user_agent || '—' }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="时间">
              <span class="mono">{{ formatTime(detail.created_at) }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="流式">{{ detail.stream ? '流式' : '非流式' }}</n-descriptions-item>
            <n-descriptions-item label="Tokens" :span="2">
              <span class="mono">
                输入 {{ formatInt(detail.prompt_tokens) }} · 输出 {{ formatInt(detail.completion_tokens) }} · 合计 {{ formatInt(detail.total_tokens) }}
              </span>
              <span v-if="detail.cache_read_tokens || detail.cache_creation_tokens || detail.reasoning_tokens" class="mono tokens-extra">
                （缓存读 {{ formatInt(detail.cache_read_tokens) }} · 缓存写 {{ formatInt(detail.cache_creation_tokens) }} · 推理 {{ formatInt(detail.reasoning_tokens) }}）
              </span>
            </n-descriptions-item>
            <n-descriptions-item label="状态">
              <span class="status"><i class="status-dot" :class="detail.status === 'ok' ? 'ok' : 'err'"></i>{{ detail.status === 'ok' ? '成功' : '失败' }}</span>
            </n-descriptions-item>
          </n-descriptions>

          <div class="raw-toggle">
            <span class="muted">原始 JSON</span>
            <n-switch v-model:value="showRaw" size="small" />
          </div>

          <template v-if="!showRaw">
            <n-collapse v-if="systemBlocks.length" class="system-collapse">
              <n-collapse-item name="system">
                <template #header><span class="sys-title">系统提示（{{ systemBlocks.length }} 段）</span></template>
                <pre v-for="(s, i) in systemBlocks" :key="i" class="mono pre-wrap sys-text">{{ s.Text }}</pre>
              </n-collapse-item>
            </n-collapse>

            <div v-if="reqIR" class="msg-list">
              <div v-for="(m, i) in messages" :key="i" class="msg msg-box" :class="[m.Role, { 'tool-only': isToolOnly(m) }]">
                <div class="msg-role">{{ msgRoleLabel(m) }}<span v-if="isToolOnly(m)" class="tool-tag mono">tool_result</span></div>
                <IrContent :blocks="m.Content ?? []" :role="m.Role" />
              </div>
              <div v-if="replyBlocks.length" class="msg msg-box assistant">
                <div class="msg-role reply">本次回复</div>
                <IrContent :blocks="replyBlocks" role="assistant" />
              </div>
            </div>
            <EmptyState v-else title="请求内容为空或 IR 解析失败" />
          </template>

          <template v-else>
            <div class="raw-title mono">request_ir</div>
            <pre class="mono pre-wrap raw-block">{{ prettyRaw(detail.request_ir) }}</pre>
            <div class="raw-title mono">response_ir</div>
            <pre class="mono pre-wrap raw-block">{{ prettyRaw(detail.response_ir) }}</pre>
          </template>
        </template>
      </n-drawer-content>
    </n-drawer>

    <n-drawer v-model:show="showSessDrawer" :width="drawerWidth" placement="right">
      <n-drawer-content :title="sessDetail ? `会话 ${sessDetail.session_id}` : '会话详情'" closable>
        <div v-if="sessDetailError" class="drawer-error">{{ sessDetailError }}</div>
        <div v-else-if="!sessDetail" class="empty-hint">加载中…</div>
        <template v-else>
          <n-descriptions :column="2" size="small" class="kv">
            <n-descriptions-item label="会话 ID" :span="2">
              <span class="mono ua-text">{{ sessDetail.session_id }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="模型">
              <span class="mono">{{ sessDetail.model }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="Harness">{{ sessDetail.harness || '—' }}</n-descriptions-item>
            <n-descriptions-item label="格式">
              <span class="mono">{{ sessDetail.in_format }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="轮数">{{ sessDetail.turn_count }}</n-descriptions-item>
            <n-descriptions-item label="首轮时间">
              <span class="mono">{{ formatTime(sessDetail.created_at) }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="最后活跃">
              <span class="mono">{{ formatTime(sessDetail.last_active_at) }}</span>
            </n-descriptions-item>
            <n-descriptions-item label="Tokens" :span="2">
              <span class="mono">
                输入 {{ formatInt(sessDetail.prompt_tokens) }} · 输出 {{ formatInt(sessDetail.completion_tokens) }} · 合计 {{ formatInt(sessDetail.total_tokens) }}
              </span>
              <span v-if="sessDetail.cache_read_tokens || sessDetail.cache_creation_tokens || sessDetail.reasoning_tokens" class="mono tokens-extra">
                （缓存读 {{ formatInt(sessDetail.cache_read_tokens) }} · 缓存写 {{ formatInt(sessDetail.cache_creation_tokens) }} · 推理 {{ formatInt(sessDetail.reasoning_tokens) }}）
              </span>
            </n-descriptions-item>
            <n-descriptions-item label="状态">
              <span class="status"><i class="status-dot" :class="sessDetail.status === 'ok' ? 'ok' : 'err'"></i>{{ sessDetail.status === 'ok' ? '成功' : '失败' }}</span>
            </n-descriptions-item>
          </n-descriptions>

          <div v-if="sessMessages.length" class="msg-list">
            <template v-for="(m, i) in sessMessages" :key="i">
              <div v-if="m.Role === '_marker'" class="msg-marker">{{ markerText(m) }}</div>
              <div v-else class="msg msg-box" :class="[m.Role, { 'tool-only': isToolOnly(m) }]">
                <div class="msg-role">{{ msgRoleLabel(m) }}<span v-if="isToolOnly(m)" class="tool-tag mono">tool_result</span></div>
                <IrContent :blocks="m.Content ?? []" :role="m.Role === 'user' ? 'user' : 'assistant'" />
              </div>
            </template>
          </div>
          <EmptyState v-else title="会话内容为空或解析失败" />
        </template>
      </n-drawer-content>
    </n-drawer>
  </div>
</template>

<style scoped>
/* 抽屉内的键值表：无边框，靠令牌排版 */
.kv :deep(.n-descriptions-table-header) {
  padding: var(--s2) var(--s3) 0 0;
  color: var(--text-3);
  font-size: var(--t-sm);
  font-weight: 500;
  text-align: left;
}
.kv :deep(.n-descriptions-table-content) {
  padding: 0 var(--s3) var(--s2) 0;
  color: var(--text-2);
  font-size: var(--t-base);
  vertical-align: top;
}
.drawer-error {
  margin-bottom: var(--s3);
  padding: var(--s2) var(--s3);
  border: 1px solid var(--border);
  border-left: 2px solid var(--err);
  border-radius: var(--r-md);
  background: var(--bg-subtle);
  color: var(--err);
  font-size: var(--t-sm);
}
.ua-text {
  font-size: var(--t-sm);
  word-break: break-all;
}
.tokens-extra {
  color: var(--text-3);
  font-size: var(--t-sm);
}
.raw-toggle {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--s2);
  margin: var(--s4) 0 var(--s1);
}
.system-collapse {
  margin-top: var(--s3);
}
.sys-title {
  color: var(--text-3);
  font-size: var(--t-sm);
}
/* 内嵌块：bg-subtle 底 + 1px 描边，不用面板色 */
.sys-text {
  margin: var(--s2) 0 0;
  padding: var(--s3);
  border-radius: var(--r-md);
  background: var(--bg-subtle);
  border: 1px solid var(--border);
  color: var(--text-3);
  font-size: var(--t-sm);
  line-height: 1.6;
  max-height: 320px;
  overflow: auto;
}
.pre-wrap {
  white-space: pre-wrap;
  word-break: break-word;
}
.msg-list {
  display: flex;
  flex-direction: column;
  gap: var(--s4);
  margin-top: var(--s4);
}
.msg-box {
  border: 1px solid var(--border);
  border-left: 3px solid var(--border-strong);
  border-radius: var(--r-md);
  padding: var(--s2) var(--s3);
  background: var(--bg);
  min-width: 0;
}
.msg-box.user {
  background: var(--bg-subtle);
}
.msg-box.assistant {
  border-left-color: var(--accent);
}
.msg-box.tool-only {
  border-left-color: var(--text-4);
  background: var(--bg-subtle);
}
.msg-role {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--t-xs);
  font-weight: 600;
  letter-spacing: 0.03em;
  color: var(--text-3);
  margin-bottom: var(--s2);
  padding-bottom: 6px;
  border-bottom: 1px solid color-mix(in srgb, var(--border) 65%, transparent);
}
.msg.assistant .msg-role {
  color: var(--accent-text);
}
.tool-tag {
  margin-left: auto;
  font-weight: 400;
  color: var(--text-4);
}
.msg-marker {
  margin: var(--s1) 0;
  padding: var(--s1) var(--s3);
  text-align: center;
  font-size: var(--t-sm);
  color: var(--text-4);
  border-top: 1px dashed var(--border);
  border-bottom: 1px dashed var(--border);
}
.raw-title {
  margin: var(--s3) 0 var(--s2);
  font-size: var(--t-sm);
  font-weight: 600;
  color: var(--text-3);
}
.raw-block {
  margin: 0;
  padding: var(--s3);
  border-radius: var(--r-md);
  background: var(--bg-subtle);
  border: 1px solid var(--border);
  font-size: var(--t-sm);
  line-height: 1.6;
  max-height: 480px;
  overflow: auto;
}
</style>
