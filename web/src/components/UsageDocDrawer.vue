<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted } from 'vue'
import { NDrawer, NDrawerContent, NButton } from 'naive-ui'
import AppIcon from './AppIcon.vue'
import { useClipboard } from '../composables/useClipboard'

// 客户端接入文档抽屉：与 AgentConfigDrawer 共用一份（内容随当前部署地址 origin 生成）。
defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()

const { copyText } = useClipboard()

const origin = computed(() => window.location.origin)

// 抽屉宽度：窄视口按视口钳制，不写死 680
const viewportWidth = ref(typeof window === 'undefined' ? 1280 : window.innerWidth)
const drawerWidth = computed(() => Math.min(680, Math.max(320, viewportWidth.value - 32)))

function onResize() {
  viewportWidth.value = window.innerWidth
}

onMounted(() => window.addEventListener('resize', onResize))
onUnmounted(() => window.removeEventListener('resize', onResize))

// 示例代码块。模型名占位用「upstream名称/模型名」，与 /v1/models 返回的 id 一致。
const snips = computed(() => ({
  curlOpenAI: `curl ${origin.value}/v1/chat/completions \\
  -H "Authorization: Bearer sk-all-你的密钥" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "upstream名称/模型名",
    "messages": [{"role": "user", "content": "你好"}],
    "stream": true
  }'`,
  curlAnthropic: `curl ${origin.value}/v1/messages \\
  -H "x-api-key: sk-all-你的密钥" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "upstream名称/模型名",
    "max_tokens": 1024,
    "messages": [{"role": "user", "content": "你好"}]
  }'`,
  curlModels: `curl ${origin.value}/v1/models \\
  -H "Authorization: Bearer sk-all-你的密钥"`,
  openaiSdk: `from openai import OpenAI

client = OpenAI(
    base_url="${origin.value}/v1",  # OpenAI 兼容客户端填 /v1 后缀
    api_key="sk-all-你的密钥",
)

resp = client.chat.completions.create(
    model="upstream名称/模型名",  # 或模型别名
    messages=[{"role": "user", "content": "你好"}],
)
print(resp.choices[0].message.content)`,
  anthropicSdk: `import anthropic

client = anthropic.Anthropic(
    base_url="${origin.value}",  # Anthropic SDK 填根地址，自拼 /v1/messages
    api_key="sk-all-你的密钥",
)

msg = client.messages.create(
    model="upstream名称/模型名",  # 或模型别名
    max_tokens=1024,
    messages=[{"role": "user", "content": "你好"}],
)
print(msg.content[0].text)`,
  claudeCode: `export ANTHROPIC_BASE_URL=${origin.value}
export ANTHROPIC_AUTH_TOKEN=sk-all-你的密钥
export ANTHROPIC_MODEL=upstream名称/模型名  # 可选，或模型别名`,
}))
</script>

<template>
  <n-drawer :show="show" @update:show="(v: boolean) => emit('update:show', v)" :width="drawerWidth" placement="right">
    <n-drawer-content title="使用文档 · 客户端接入" closable>
      <div class="doc">
        <section class="doc-section">
          <h3>接入信息</h3>
          <ul>
            <li>OpenAI 兼容客户端 base_url：<code class="mono chip">{{ origin }}/v1</code>（SDK 自动拼 <code class="mono">/chat/completions</code>）</li>
            <li>Anthropic SDK base_url：<code class="mono chip">{{ origin }}</code>（SDK 自动拼 <code class="mono">/v1/messages</code>）</li>
            <li>鉴权：请求头 <code class="mono">Authorization: Bearer &lt;key&gt;</code>；Anthropic 协议也可用 <code class="mono">x-api-key: &lt;key&gt;</code></li>
            <li>模型名：格式为 <code class="mono">upstream名称/模型名</code>，或「模型别名」页配置的固定别名；<code class="mono">GET /v1/models</code> 返回当前密钥实际可用的模型清单</li>
          </ul>
          <p class="doc-note">
            对外端点共四个：<code class="mono">POST /v1/chat/completions</code>（OpenAI 对话）、<code class="mono">POST /v1/messages</code>（Anthropic 对话）、<code class="mono">POST /v1/responses</code>（OpenAI Responses / Codex）、<code class="mono">GET /v1/models</code>。客户端协议任选其一，网关自动完成格式转换，模型名与鉴权方式不变。
          </p>
        </section>

        <section class="doc-section">
          <h3>curl 快速验证</h3>
          <div class="code-block">
            <div class="code-head">
              <span>OpenAI 对话（流式）</span>
              <n-button size="small" secondary @click="copyText(snips.curlOpenAI, $event)">
                <template #icon><AppIcon name="copy" :size="13" /></template>
                复制
              </n-button>
            </div>
            <pre class="code-body"><code>{{ snips.curlOpenAI }}</code></pre>
          </div>
          <div class="code-block">
            <div class="code-head">
              <span>Anthropic 对话</span>
              <n-button size="small" secondary @click="copyText(snips.curlAnthropic, $event)">
                <template #icon><AppIcon name="copy" :size="13" /></template>
                复制
              </n-button>
            </div>
            <pre class="code-body"><code>{{ snips.curlAnthropic }}</code></pre>
          </div>
          <div class="code-block">
            <div class="code-head">
              <span>列出当前密钥可用模型</span>
              <n-button size="small" secondary @click="copyText(snips.curlModels, $event)">
                <template #icon><AppIcon name="copy" :size="13" /></template>
                复制
              </n-button>
            </div>
            <pre class="code-body"><code>{{ snips.curlModels }}</code></pre>
          </div>
        </section>

        <section class="doc-section">
          <h3>OpenAI SDK（Python）</h3>
          <div class="code-block">
            <div class="code-head">
              <span>chat.completions</span>
              <n-button size="small" secondary @click="copyText(snips.openaiSdk, $event)">
                <template #icon><AppIcon name="copy" :size="13" /></template>
                复制
              </n-button>
            </div>
            <pre class="code-body"><code>{{ snips.openaiSdk }}</code></pre>
          </div>
        </section>

        <section class="doc-section">
          <h3>Anthropic SDK（Python）</h3>
          <div class="code-block">
            <div class="code-head">
              <span>messages.create</span>
              <n-button size="small" secondary @click="copyText(snips.anthropicSdk, $event)">
                <template #icon><AppIcon name="copy" :size="13" /></template>
                复制
              </n-button>
            </div>
            <pre class="code-body"><code>{{ snips.anthropicSdk }}</code></pre>
          </div>
        </section>

        <section class="doc-section">
          <h3>Claude Code</h3>
          <p class="doc-note">设置以下环境变量后正常启动即可，模型用 <code class="mono">upstream名称/模型名</code> 或别名。密钥列表每行的「更多」菜单里点「导出 claude-code 配置」可生成含该密钥的完整环境变量段（可自定义 fable / opus / sonnet / haiku / 主会话 / 子代理各槽位的模型映射与 <code class="mono">[1M]</code> 上下文标记，变量集与 cc-switch 一致），整段追加到 <code class="mono">~/.bashrc</code> 或 <code class="mono">~/.zshrc</code> 后 <code class="mono">source</code> 生效；新建密钥后的弹窗里也有同款入口。</p>
          <div class="code-block">
            <div class="code-head">
              <span>环境变量</span>
              <n-button size="small" secondary @click="copyText(snips.claudeCode, $event)">
                <template #icon><AppIcon name="copy" :size="13" /></template>
                复制
              </n-button>
            </div>
            <pre class="code-body"><code>{{ snips.claudeCode }}</code></pre>
          </div>
        </section>

        <section class="doc-section">
          <h3>客户端配置一键导出</h3>
          <p class="doc-note">
            密钥列表每行的「更多」菜单里提供导出 opencode / omp / pi / dsh / claude-code 配置的入口，会生成含该密钥的完整客户端配置（受限密钥只导出白名单内的模型），新建密钥后的弹窗里也提供同样的一组导出按钮。opencode / omp / pi / dsh 直接复制配置文本，粘贴进对应客户端的配置文件即可（pi 的 JSON 合并进 <code class="mono">~/.pi/agent/models.json</code> 的 providers 段；dsh 的文本包含 settings.yaml 与 .credentials.yaml 两段，按段头注释分别粘贴）；claude-code 会先弹出模型槽位映射弹窗，确认后复制追加到 shell 配置文件的环境变量段。页头的「Agent 配置」按钮把这几个已接入 agent 的配置文件位置与粘贴步骤集中成文档抽屉，并按选中的密钥生成配置预览与一键复制。
          </p>
        </section>

        <section class="doc-section">
          <h3>常见返回码</h3>
          <ul>
            <li><code class="mono">401</code>：密钥缺失、错误或已被禁用</li>
            <li><code class="mono">403</code>：请求的模型不在该密钥的「可用模型」白名单内</li>
            <li><code class="mono">404</code>：模型名拼写错误，或对应上游已禁用 / 已过期</li>
            <li><code class="mono">429</code>：超出密钥或上游的日 / 月 token 限额，或上游并发已满</li>
          </ul>
          <p class="doc-note">流式请求：OpenAI 协议加 <code class="mono">"stream": true</code>，Anthropic SDK 使用 <code class="mono">client.messages.stream(...)</code>。日 / 月限额按服务器本地时间的自然日 / 自然月累计。</p>
        </section>
      </div>
    </n-drawer-content>
  </n-drawer>
</template>

<style scoped>
.doc {
  display: flex;
  flex-direction: column;
  gap: var(--s5);
  padding-bottom: var(--s2);
}
.doc-section h3 {
  margin: 0 0 var(--s2);
  font-size: var(--t-md);
  font-weight: 600;
  color: var(--text-1);
}
.doc-section ul {
  margin: 0;
  padding-left: var(--s4);
  display: flex;
  flex-direction: column;
  gap: var(--s1);
  font-size: var(--t-base);
  color: var(--text-2);
  line-height: 1.7;
}
.doc-note {
  margin: var(--s2) 0 0;
  font-size: var(--t-base);
  color: var(--text-3);
  line-height: 1.7;
}
.code-block {
  margin-top: var(--s2);
  border: 1px solid var(--border);
  border-radius: var(--r-md);
  overflow: hidden;
}
.code-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--s2);
  padding: var(--s1) var(--s2) var(--s1) var(--s3);
  font-size: var(--t-sm);
  color: var(--text-3);
  background: var(--bg-subtle);
  border-bottom: 1px solid var(--border);
}
.code-body {
  margin: 0;
  padding: var(--s3);
  overflow-x: auto;
  font-size: var(--t-sm);
  line-height: 1.6;
  color: var(--text-2);
}
</style>
