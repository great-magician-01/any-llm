<script setup lang="ts">
import { ref, computed, onMounted, h } from 'vue'
import { useMessage, NPopconfirm, NButton, NInputNumber, NTag, NSpace, NModal, NCard, NForm, NFormItem, NInput, NSwitch, NAlert, NProgress, NTooltip, NSelect } from 'naive-ui'
import type { DataTableColumns } from 'naive-ui'
import { listKeys, deleteKey, getKeyUsage, type ExtKey, type UsageTotals } from '@/api/keys'
import { listUpstreams, listModels } from '@/api/upstreams'
import { listAliases } from '@/api/aliases'
import { formatInt } from '@/utils/format'
import { buildOmpYaml } from '@/utils/ompConfig'
import { buildDshYaml } from '@/utils/dshConfig'
import { buildPiJson } from '@/utils/piConfig'
import { buildOpencodeJson } from '@/utils/opencodeConfig'
import { collectExportModels, filterAllowedModels } from '@/utils/exportModels'
import { useKeyForms } from '@/composables/useKeyForms'
import { useClipboard } from '@/composables/useClipboard'
import { useContainerWidth, fitColumns, fitScrollX, KEYS_FIT_COLUMNS } from '@/composables/useTableFit'
import { errText } from '@/utils/errText'
import { quotaPercent, quotaStatus } from '@/utils/quota'
import AppIcon from '@/components/AppIcon.vue'
import UsageDocDrawer from '@/components/UsageDocDrawer.vue'
import ClaudeCodeExportDialog from '@/components/ClaudeCodeExportDialog.vue'
import AgentConfigDrawer from '@/components/AgentConfigDrawer.vue'

const message = useMessage()
// 复制走共享实现（useClipboard）：本页此前有一份等价的本地拷贝，已合并。
const { copyText } = useClipboard()
const keys = ref<ExtKey[]>([])
const usageByKey = ref<Record<number, UsageTotals>>({})
const showDoc = ref(false)
const showAgent = ref(false) // Agent 接入配置文档抽屉（共享组件，两套皮肤同一份）

// 新增/编辑弹窗的表单状态与保存逻辑在 composables/useKeyForms（两套皮肤共用一份）
const {
  showCreateModal, createModalState, createForm, newlyCreatedKey,
  showEditModal, editForm,
  openCreate, saveCreate, resetCreateForm, openEdit, saveEdit,
} = useKeyForms(keys, { reload: () => load(), ensureModelOptions })

// 模型白名单选项：各上游模型（upstream/model）+ 别名，与 /v1/models 一致。
// 打开表单时懒加载一次。
const modelOptions = ref<Array<{ label: string; value: string }>>([])
let modelOptionsLoaded = false
async function ensureModelOptions() {
  if (modelOptionsLoaded) return
  modelOptionsLoaded = true
  try {
    const [ups, aliases] = await Promise.all([listUpstreams(), listAliases()])
    const opts: Array<{ label: string; value: string }> = []
    await Promise.all(ups.map(async (u) => {
      if (u.id == null) return
      const ms = await listModels(u.id).catch(() => [])
      for (const m of ms) {
        const id = `${u.name}/${m.model_name}`
        opts.push({ label: id, value: id })
      }
    }))
    for (const a of aliases) opts.push({ label: `${a.name}（别名）`, value: a.name })
    modelOptions.value = opts
  } catch {
    modelOptionsLoaded = false // 失败下次重试
  }
}

const origin = computed(() => window.location.origin)
// 客户端 base_url：OpenAI 兼容客户端填 <origin>/v1（SDK 自拼 /chat/completions），
// Anthropic SDK 填根地址（自拼 /v1/messages）。
const endpoints = computed(() => [
  { label: 'OpenAI base_url', url: `${origin.value}/v1` },
  { label: 'Anthropic base_url', url: origin.value },
])

// 列宽集中在一处 computed：容器变窄时按比例压缩（操作列压缩空间最大，按钮
// 随之换行），列宽规格两套皮肤共用（KEYS_FIT_COLUMNS）；scroll-x 取
// min(列宽总和, 容器宽)，任何屏宽都不会出横向滚动条（同 Upstreams 页的模式）
const tableBox = ref<HTMLElement | null>(null)
const { width: tableWidth } = useContainerWidth(tableBox)
const colW = computed(() => fitColumns(tableWidth.value, KEYS_FIT_COLUMNS))
const scrollX = computed(() => fitScrollX(colW.value, tableWidth.value))

const columns = computed<DataTableColumns<ExtKey>>(() => [
  { title: '名称', key: 'label', width: colW.value.label, render: (row) => h('span', { style: 'font-weight: 600; color: var(--text)' }, row.label) },
  {
    title: 'Key',
    key: 'key',
    width: colW.value.key,
    // naive-ui 表格自带 word-break: break-word（允许任意点断行）：38 位 key
    // 是无空格长串，列一旦被压窄就逐字竖排、行高爆炸。code 单行 + 省略号
    // + min-width: 0 让它在 flex 里可收缩，复制按钮不压缩。
    render: (row) => h('div', { style: 'display: flex; align-items: center; gap: 6px; min-width: 0' }, [
      h('code', { class: 'mono key-chip', style: 'white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0' }, row.key),
      h(
        NTooltip,
        { trigger: 'hover' },
        {
          trigger: () =>
            h(NButton, { size: 'tiny', quaternary: true, style: 'flex-shrink: 0', onClick: (e: MouseEvent) => copyText(row.key, e) }, {
              icon: () => h(AppIcon, { name: 'copy', size: 13 }),
            }),
          default: () => '复制 Key',
        },
      ),
    ]),
  },
  {
    title: '状态',
    key: 'enabled',
    width: colW.value.enabled,
    render: (row) => h(NTag, { type: row.enabled ? 'success' : 'default', bordered: false }, { default: () => row.enabled ? '启用' : '禁用' }),
  },
  {
    title: '日 token 上限',
    key: 'daily_token_limit',
    width: colW.value.dailyLimit,
    render: (row) => row.daily_token_limit > 0
      ? h('span', { class: 'mono' }, formatInt(row.daily_token_limit))
      : h('span', { style: 'color: var(--text-4)' }, '不限'),
  },
  {
    title: '月 token 上限',
    key: 'monthly_token_limit',
    width: colW.value.monthlyLimit,
    render: (row) => row.monthly_token_limit > 0
      ? h('span', { class: 'mono' }, formatInt(row.monthly_token_limit))
      : h('span', { style: 'color: var(--text-4)' }, '不限'),
  },
  {
    title: '每分钟请求上限',
    key: 'rpm_limit',
    width: colW.value.rpmLimit,
    render: (row) => row.rpm_limit > 0
      ? h('span', { class: 'mono' }, formatInt(row.rpm_limit))
      : h('span', { style: 'color: var(--text-4)' }, '不限'),
  },
  {
    title: '模型限制',
    key: 'allowed_models',
    width: colW.value.allowed,
    render: (row) => {
      const list = row.allowed_models ?? []
      if (list.length === 0) return h('span', { style: 'color: var(--text-4)' }, '全部')
      return h(NTooltip, { trigger: 'hover' }, {
        trigger: () => h('span', { class: 'mono' }, `${list.length} 个`),
        default: () => h('div', { style: 'max-width: 360px; white-space: normal; line-height: 1.6' }, list.join('、')),
      })
    },
  },
  {
    title: '今日 / 本月用量',
    key: 'usage',
    width: colW.value.usage,
    render: (row) => {
      const u = usageByKey.value[row.id]
      if (!u) return h('span', { style: 'color: var(--text-4)' }, '—')
      const line = (label: string, used: number, limit: number) =>
        h('div', { class: 'quota-line' }, [
          h('span', { class: 'quota-text mono' }, `${label} ${formatInt(used)}${limit > 0 ? ' / ' + formatInt(limit) : ''}`),
          limit > 0
            ? h(NProgress, {
                type: 'line',
                percentage: quotaPercent(used, limit),
                status: quotaStatus(used, limit),
                height: 5,
                showIndicator: false,
                borderRadius: '3px',
              })
            : null,
        ])
      return h('div', { class: 'quota-cell' }, [
        line('日', u.daily_tokens, row.daily_token_limit),
        line('月', u.monthly_tokens, row.monthly_token_limit),
      ])
    },
  },
  {
    title: '备注',
    key: 'remark',
    width: colW.value.remark,
    ellipsis: { tooltip: true },
    render: (row) => (row.remark
      ? h('span', { style: 'color: var(--text-2)' }, row.remark)
      : h('span', { style: 'color: var(--text-4)' }, '—')),
  },
  {
    title: '操作',
    key: 'actions',
    width: colW.value.actions,
    render(row) {
      return h(NSpace, { size: 4 }, {
        default: () => [
          h(NButton, { size: 'small', onClick: () => openEdit(row) }, { default: () => '编辑' }),
          h(
            NTooltip,
            { trigger: 'hover' },
            {
              trigger: () =>
                h(NButton, { size: 'small', quaternary: true, onClick: (e: MouseEvent) => copyOpencodeConfig(row.key, row.allowed_models, e) }, { default: () => 'opencode' }),
              default: () => '复制 opencode 配置 JSON（含此密钥）',
            },
          ),
          h(
            NTooltip,
            { trigger: 'hover' },
            {
              trigger: () =>
                h(NButton, { size: 'small', quaternary: true, onClick: (e: MouseEvent) => copyOmpConfig(row.key, row.allowed_models, e) }, { default: () => 'OMP' }),
              default: () => '复制 Oh My Pi 配置 YAML（含此密钥）',
            },
          ),
          h(
            NTooltip,
            { trigger: 'hover' },
            {
              trigger: () =>
                h(NButton, { size: 'small', quaternary: true, onClick: (e: MouseEvent) => copyPiConfig(row.key, row.allowed_models, e) }, { default: () => 'pi' }),
              default: () => '复制 Pi agent 配置 JSON（~/.pi/agent/models.json，含此密钥）',
            },
          ),
          h(
            NTooltip,
            { trigger: 'hover' },
            {
              trigger: () =>
                h(NButton, { size: 'small', quaternary: true, onClick: (e: MouseEvent) => copyDshConfig(row.key, row.allowed_models, e) }, { default: () => 'dsh' }),
              default: () => '复制 dsh 配置 YAML（含此密钥）',
            },
          ),
          h(
            NTooltip,
            { trigger: 'hover' },
            {
              trigger: () =>
                h(NButton, { size: 'small', quaternary: true, onClick: () => openClaudeCodeExport(row.key, row.allowed_models) }, { default: () => 'claude-code' }),
              default: () => '导出 Claude Code 配置（含此密钥，可自定义模型槽位映射）',
            },
          ),
          h(
            NPopconfirm,
            { onPositiveClick: () => { del(row.id) } },
            {
              trigger: () =>
                h(NButton, { size: 'small', type: 'error', quaternary: true }, { default: () => '删除' }),
              default: () => '确定删除此 key？删除后该 key 不可用。',
            },
          ),
        ],
      })
    },
  },
])

async function load() {
  try {
    keys.value = await listKeys()
  } catch (e) {
    message.error('加载密钥失败：' + errText(e))
    return
  }
  // load usage in parallel
  const results = await Promise.all(keys.value.map(k => getKeyUsage(k.id).catch(() => null)))
  usageByKey.value = {}
  keys.value.forEach((k, i) => {
    if (results[i]) usageByKey.value[k.id] = results[i] as UsageTotals
  })
}

async function del(id: number) {
  try {
    await deleteKey(id)
    await load()
    message.success('已删除')
  } catch {
    message.error('删除失败')
  }
}

// 导出用的模型清单（直连名 + 别名，口径与 /v1/models 一致）由
// utils/exportModels 统一收集，opencode / OMP / pi / dsh 四套导出器共用。
// 受限 key 只导出白名单内的模型（否则复制出的配置含该 key 用不了的模型）。
async function exportModels(allowedModels?: string[] | null) {
  return filterAllowedModels(await collectExportModels(), allowedModels)
}

// opencode custom provider config: aggregate every exportable model into
// the models map so the copied JSON works out of the box. 生成器在
// utils/opencodeConfig（AgentConfigDrawer 共用同一份，避免两处漂移）。
async function buildOpencodeConfig(apiKey: string, allowedModels?: string[] | null): Promise<string> {
  return buildOpencodeJson({
    baseUrl: `${origin.value}/v1`,
    apiKey,
    models: await exportModels(allowedModels),
  })
}

async function buildOmpConfig(apiKey: string, allowedModels?: string[] | null): Promise<string> {
  return buildOmpYaml({
    baseUrl: `${origin.value}/v1`,
    apiKey,
    models: (await exportModels(allowedModels)).map((m) => ({ id: m.id, contextWindow: m.contextLength, maxTokens: m.maxOutputLength })),
  })
}

async function copyOpencodeConfig(apiKey: string, allowedModels?: string[] | null, evt?: MouseEvent) {
  try {
    const json = await buildOpencodeConfig(apiKey, allowedModels)
    await copyText(json, evt)
  } catch (e: any) {
    message.error('生成配置失败：' + (e?.message || String(e)))
  }
}

async function copyOmpConfig(apiKey: string, allowedModels?: string[] | null, evt?: MouseEvent) {
  try {
    const yaml = await buildOmpConfig(apiKey, allowedModels)
    await copyText(yaml, evt)
  } catch (e: any) {
    message.error('生成配置失败：' + (e?.message || String(e)))
  }
}

async function buildPiConfig(apiKey: string, allowedModels?: string[] | null): Promise<string> {
  return buildPiJson({
    baseUrl: `${origin.value}/v1`,
    apiKey,
    models: (await exportModels(allowedModels)).map((m) => ({ id: m.id, contextWindow: m.contextLength, maxTokens: m.maxOutputLength })),
  })
}

async function copyPiConfig(apiKey: string, allowedModels?: string[] | null, evt?: MouseEvent) {
  try {
    const json = await buildPiConfig(apiKey, allowedModels)
    await copyText(json, evt)
  } catch (e: any) {
    message.error('生成配置失败：' + (e?.message || String(e)))
  }
}

async function buildDshConfig(apiKey: string, allowedModels?: string[] | null): Promise<string> {
  return buildDshYaml({
    baseUrl: `${origin.value}/v1`,
    apiKey,
    models: (await exportModels(allowedModels)).map((m) => ({ id: m.id, contextWindow: m.contextLength, maxTokens: m.maxOutputLength })),
  })
}

async function copyDshConfig(apiKey: string, allowedModels?: string[] | null, evt?: MouseEvent) {
  try {
    const yaml = await buildDshConfig(apiKey, allowedModels)
    await copyText(yaml, evt)
  } catch (e: any) {
    message.error('生成配置失败：' + (e?.message || String(e)))
  }
}

// Claude Code 配置导出：打开映射弹窗（共享组件），选择各模型槽位后生成
// 追加到 ~/.bashrc 的 export 段。
const claudeCodeShow = ref(false)
const claudeCodeKey = ref('')
const claudeCodeAllowed = ref<string[] | null>(null)
function openClaudeCodeExport(apiKey: string, allowedModels?: string[] | null) {
  claudeCodeKey.value = apiKey
  claudeCodeAllowed.value = allowedModels ?? null
  claudeCodeShow.value = true
}

onMounted(load)
</script>

<template>
  <div>
    <header class="page-header">
      <div>
        <h1>API 密钥</h1>
        <p>对外访问网关使用的 Key，请求时通过 Authorization: Bearer 携带</p>
      </div>
      <div class="page-header-side">
        <n-button quaternary @click="showDoc = true">
          <template #icon><AppIcon name="doc" :size="15" /></template>
          使用文档
        </n-button>
        <n-button quaternary @click="showAgent = true">
          <template #icon><AppIcon name="link" :size="15" /></template>
          Agent 配置
        </n-button>
        <n-button quaternary circle @click="load">
          <template #icon><AppIcon name="refresh" :size="16" /></template>
        </n-button>
      </div>
    </header>

    <n-card title="访问地址" class="panel">
      <p style="margin: 0 0 12px; color: var(--text-3); font-size: 13px">
        复制以下 URL 作为客户端 base_url（OpenAI 兼容客户端用 <code class="mono code-chip">/v1</code> 后缀，Anthropic SDK 用根地址），模型名格式：<code class="mono code-chip">upstream-name/model-name</code>
      </p>
      <n-space vertical :size="10">
        <n-input-group v-for="ep in endpoints" :key="ep.url">
          <n-tag :bordered="false" type="info" class="mono" style="min-width: 150px; justify-content: center; height: auto; align-self: stretch">{{ ep.label }}</n-tag>
          <n-input :value="ep.url" readonly style="font-family: monospace" />
          <n-button type="primary" @click="copyText(ep.url, $event)">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            复制
          </n-button>
        </n-input-group>
      </n-space>
    </n-card>

    <n-card title="密钥列表" class="panel">
      <template #header-extra>
        <n-button type="primary" size="small" @click="openCreate">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          新增密钥
        </n-button>
      </template>
      <!-- tableBox 量出表格可用宽度，驱动各列自适应（见 useTableFit） -->
      <div ref="tableBox">
        <n-data-table :bordered="false" :columns="columns" :data="keys" :scroll-x="scrollX" />
      </div>
    </n-card>

    <n-modal :show="showCreateModal" @update:show="(s: boolean) => { showCreateModal = s }">
      <n-card :title="createModalState === 'form' ? '新增密钥' : '密钥已生成'" :bordered="false" style="width:560px" role="dialog" aria-modal="true">
        <template v-if="createModalState === 'form'">
          <n-form label-placement="top">
            <n-form-item label="名称">
              <n-input v-model:value="createForm.label" placeholder="名称，如：我的应用" />
            </n-form-item>
            <n-form-item label="备注">
              <n-input v-model:value="createForm.remark" placeholder="备注（可选）" />
            </n-form-item>
            <n-form-item label="单日 token 上限（0 = 不限）">
              <n-input-number v-model:value="createForm.daily_token_limit" :min="0" :step="1000" style="width: 100%" />
            </n-form-item>
            <n-form-item label="单月 token 上限（0 = 不限）">
              <n-input-number v-model:value="createForm.monthly_token_limit" :min="0" :step="10000" style="width: 100%" />
            </n-form-item>
            <n-form-item label="每分钟请求上限 RPM（0 = 不限）">
              <n-input-number v-model:value="createForm.rpm_limit" :min="0" :step="10" style="width: 100%" />
            </n-form-item>
            <n-form-item label="可用模型（留空 = 不限）">
              <n-select
                v-model:value="createForm.allowed_models"
                :options="modelOptions"
                multiple
                filterable
                tag
                clearable
                placeholder="留空则可用全部模型；可多选或手动输入"
                max-tag-count="responsive"
              />
            </n-form-item>
          </n-form>
        </template>
        <template v-else>
          <n-alert type="info" style="margin-bottom: 12px">
            密钥已生成，之后也可以随时在列表中查看和复制。
          </n-alert>
          <n-input-group>
            <n-input :value="newlyCreatedKey" readonly style="font-family: monospace" />
            <n-button type="primary" @click="copyText(newlyCreatedKey, $event)">复制</n-button>
          </n-input-group>
          <n-button block style="margin-top: 12px" @click="copyOpencodeConfig(newlyCreatedKey, createForm.allowed_models, $event)">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            复制 opencode 配置 JSON（含此密钥）
          </n-button>
          <n-button block style="margin-top: 8px" @click="copyOmpConfig(newlyCreatedKey, createForm.allowed_models, $event)">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            复制 Oh My Pi 配置 YAML（含此密钥）
          </n-button>
          <n-button block style="margin-top: 8px" @click="copyPiConfig(newlyCreatedKey, createForm.allowed_models, $event)">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            复制 Pi agent 配置 JSON（含此密钥）
          </n-button>
          <n-button block style="margin-top: 8px" @click="copyDshConfig(newlyCreatedKey, createForm.allowed_models, $event)">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            复制 dsh 配置 YAML（含此密钥）
          </n-button>
          <n-button block style="margin-top: 8px" @click="openClaudeCodeExport(newlyCreatedKey, createForm.allowed_models)">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            导出 Claude Code 配置（含此密钥）
          </n-button>
        </template>
        <template #footer>
          <div style="text-align: right">
            <template v-if="createModalState === 'form'">
              <n-button @click="showCreateModal = false" style="margin-right: 8px">取消</n-button>
              <n-button type="primary" @click="saveCreate">保存</n-button>
            </template>
            <template v-else>
              <n-button @click="showCreateModal = false" style="margin-right: 8px">关闭</n-button>
              <n-button type="primary" @click="resetCreateForm">再新增</n-button>
            </template>
          </div>
        </template>
      </n-card>
    </n-modal>

    <n-modal :show="showEditModal" @update:show="(s: boolean) => { if (!s) showEditModal = false }">
      <n-card title="编辑密钥" :bordered="false" style="width:500px">
        <n-form label-placement="top">
          <n-form-item label="名称">
            <n-input v-model:value="editForm.label" />
          </n-form-item>
          <n-form-item label="备注">
            <n-input v-model:value="editForm.remark" placeholder="备注（可选）" />
          </n-form-item>
          <n-form-item label="启用">
            <n-switch v-model:value="editForm.enabled" />
          </n-form-item>
          <n-form-item label="单日 token 上限（0 = 不限）">
            <n-input-number v-model:value="editForm.daily_token_limit" :min="0" :step="1000" style="width: 100%" />
          </n-form-item>
          <n-form-item label="单月 token 上限（0 = 不限）">
            <n-input-number v-model:value="editForm.monthly_token_limit" :min="0" :step="10000" style="width: 100%" />
          </n-form-item>
          <n-form-item label="每分钟请求上限 RPM（0 = 不限）">
            <n-input-number v-model:value="editForm.rpm_limit" :min="0" :step="10" style="width: 100%" />
          </n-form-item>
          <n-form-item label="可用模型（留空 = 不限）">
            <n-select
              v-model:value="editForm.allowed_models"
              :options="modelOptions"
              multiple
              filterable
              tag
              clearable
              placeholder="留空则可用全部模型；可多选或手动输入"
              max-tag-count="responsive"
            />
          </n-form-item>
          <n-button type="primary" block @click="saveEdit">保存</n-button>
        </n-form>
      </n-card>
    </n-modal>

    <ClaudeCodeExportDialog v-model:show="claudeCodeShow" :api-key="claudeCodeKey" :allowed-models="claudeCodeAllowed" />
    <UsageDocDrawer v-model:show="showDoc" />
    <AgentConfigDrawer v-model:show="showAgent" :keys="keys" />
  </div>
</template>

<style scoped>
.key-chip {
  padding: 3px 8px;
  border-radius: 6px;
  background: var(--overlay-1);
  border: 1px solid var(--border-soft);
  font-size: 12px;
  color: var(--text-2);
}
.code-chip {
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--overlay-2);
  color: var(--text-2);
  font-size: 12px;
}
.quota-cell {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 2px 0;
}
.quota-line {
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.quota-text {
  font-size: 12px;
  color: var(--text-3);
}
</style>
