# any-llm

通用 LLM API 网关，将多个上游模型服务统一为 OpenAI / Anthropic / Responses 兼容接口。单二进制部署，内置管理界面。

![alt text](docs/image.png)

## 特性

- **统一网关**：对外提供 OpenAI（`/v1/chat/completions`）、Anthropic（`/v1/messages`）、Responses（`/v1/responses`）兼容 API，流式与非流式均支持
- **多上游管理**：通过 Web UI 管理多个模型服务商（OpenAI / Anthropic / Responses 格式），支持自动拉取模型列表、启用/禁用、有效期（到期自动失效，延长即恢复）、备注（选填）与官方/中转标记（默认官方）；同一上游可挂多个格式的额外端点，入站格式匹配时原生直通、零转换；名称仅要求启用上游间不重复，禁用即释放，可先备好同名替换再切换
- **协议转换**：请求经过内部 IR 层翻译，三种格式任意互转
- **模型别名**：固定对外模型名，绑定有序的「上游 + 真实模型」列表，按优先级自动故障转移，上游侧报错的候选自动进入 60 秒冷却；同一别名可存多套命名配置（如峰期 / 谷期 / 节假日），在别名列表页一键切换当前生效配置，切换对全部调用方立即生效
- **对外模型清单**：新增「对外模型」页，汇总当前对外可用的模型名称（别名与 `上游/模型` 直连名，与 `/v1/models` 口径一致）及其来源去向，支持一键复制名称；上游管理的模型面板里也可直接复制某个模型的出口名称（`上游名/模型名`）
- **Token 限额**：外部 Key 与上游均可设置日 / 月 Token 配额（0 = 不限），超限返回 429
- **并发控制**：每个上游可设并发上限（默认 100，0 = 不限），占满的别名候选自动跳过并故障转移，全部占满返回 429
- **模型权限**：每个外部 Key 可限定可用模型白名单（别名或 `上游/模型`，留空 = 不限），越权请求返回 403，`/v1/models` 按 Key 过滤
- **API Key 管理**：创建和管理外部 API Key（`sk-all-*` 格式，存量 `all-sk-` 前缀密钥仍可用），可单独启用/禁用，一键复制调用示例或客户端配置（opencode / Oh My Pi / Pi agent / dsh / Claude Code），内置各 agent 的接入配置文档（「Agent 配置」抽屉）
- **用量统计**：按 Key / 上游 / 模型维度记录 Token 用量与调用耗时（token/s），支持按日汇总图表
- **对话记录**：自动归档每次调用的完整请求/响应，支持按请求 / 按会话两种视图浏览，自动识别调用客户端（Claude Code、Codex、Aider 等，未知客户端按「名称/版本」形态自动提取）；PostgreSQL / MySQL 存储，应用层按月分表（[设计文档](docs/conversation-sharding.md)）
- **余额快照**：定时抓取厂商余额/额度（DeepSeek 余额、Kimi for Coding 额度与加油包余额/本月用量、MiniMax M Plan 额度、阶跃星辰账户余额——Step Plan 订阅通道除外，其套餐月池与钱包余额相互独立），保留历史趋势
- **配置备份**：上游与别名配置一键导出/导入
- **灵活存储**：支持 SQLite（默认，纯 Go）、PostgreSQL 和 MySQL 8.0.13+（同为纯 Go 驱动）
- **单二进制**：Go 后端，内嵌 Vue 前端，零 CGO 依赖运行
- **界面主题**：经典与液态玻璃两套界面，五套主题一键切换——深色 / 浅色（默认蓝）+ EVA 系列（初号机紫绿 / 明日香红橙 / 凌波丽蓝黄）。EVA 机体主题是完整换肤：文字色阶、语义色、代码块、阴影、滚动条随机体温染色，并带 NERV 风格六边形蜂窝纹理（背景 / 登录页 / 玻璃噪声）与页头双色警示条纹；默认深浅主题保持原样不参与装饰

## 快速开始

### 二进制运行

```bash
# 1. 构建前端（必需，dist 会被嵌入到 Go 二进制中）
cd web && npm run build && cd ..
# 2. 构建后端
go build -o any-llm ./cmd/any-llm/
# 3. 运行
./any-llm
```

服务默认监听 `0.0.0.0:6718`，浏览器打开 `http://localhost:6718` 进入管理界面。

默认管理员密码为 `admin`，建议通过环境变量修改。

### Docker 运行

```bash
# 构建镜像
docker build -t any-llm .

# 运行（数据库、日志和会话密钥持久化到宿主机）
# 镜像默认 DB_TYPE=postgres（配套 compose 里的 PG 服务）；裸 `docker run`
# 没有可用的 PG，这里显式用 SQLite。
docker run -d \
  -p 6718:6718 \
  -v $PWD/data:/data \
  -e ANY_LLM_PORT=6718 \
  -e DB_TYPE=sqlite \
  -e ANY_LLM_DB_PATH=/data/any-llm.db \
  -e ANY_LLM_LOG_FILE=/data/logs/any-llm.log \
  -e ANY_LLM_MASTER_PASSWORD=your-password \
  -e ANY_LLM_SESSION_SECRET_FILE=/data/.session-secret \
  --name any-llm \
  any-llm

# 查看容器日志
docker logs -f any-llm
```

或使用仓库自带的 `docker compose`：

```bash
echo 'ANY_LLM_MASTER_PASSWORD=your-password' >> .env
docker compose up -d
```

> 从 `docker` 分支的 GitHub Actions 可直接下载预构建镜像（`.tar` 格式，非 `.tar.gz`）。
> 完整部署说明见 [docs/docker.md](docs/docker.md)。

## 配置

所有配置通过环境变量或 `.env` 文件设置（`.env` 不会覆盖已存在的环境变量）。

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `ANY_LLM_HOST` | `0.0.0.0` | 监听地址 |
| `ANY_LLM_PORT` | `6718` | 监听端口 |
| `ANY_LLM_DB_PATH` | `./any-llm.db` | SQLite 数据库路径 |
| `ANY_LLM_MASTER_PASSWORD` | `admin` | 管理员密码 |
| `ANY_LLM_SESSION_SECRET` | 见说明 | 会话密钥。留空时自动生成并保存到 `ANY_LLM_SESSION_SECRET_FILE` 指定的文件，重启后登录状态不丢失 |
| `ANY_LLM_SESSION_SECRET_FILE` | `./.session-secret` | 自动生成的会话密钥的保存路径（仅 `ANY_LLM_SESSION_SECRET` 为空时生效） |
| `ANY_LLM_SESSION_TTL` | `24h` | 管理员会话有效期：Go duration（`24h`、`168h`）或纯小时数（`24`）；`0` = 永不过期。滑动续期：剩余不足一半时自动重新签发，活跃期间不掉线 |
| `ANY_LLM_BALANCE_INTERVAL` | `10m` | 厂商余额/额度快照轮询间隔：Go duration（`10m`、`30m`）或纯小时数；`0` = 关闭自动抓取（含启动时），管理页手动刷新仍可用 |
| `ANY_LLM_LOG_FILE` | `./logs/any-llm.log` | 日志基础路径，实际写入 `{dir}/{日期}/{filename}.log`（无 `.log` 后缀会自动补上；`.log`/`..log` 这类基础名启动即拒绝）；留空仅输出到 stdout |
| `ANY_LLM_LOG_LEVEL` | `info` | 日志级别：`debug` / `info` / `warn` / `error` |
| `DB_TYPE` | `sqlite` | 数据库类型：`sqlite` / `postgres` / `mysql`（不区分大小写） |
| `DB_HOST` | `localhost` | PostgreSQL / MySQL 主机（`DB_TYPE=postgres` 或 `mysql` 时生效） |
| `DB_PORT` | `5432` | PostgreSQL 端口；`mysql` 时默认 3306 |
| `DB_USER` | `postgres` | PostgreSQL / MySQL 用户名 |
| `DB_PASSWORD` | （空） | PostgreSQL / MySQL 密码 |
| `DB_NAME` | `amanuensis` | PostgreSQL / MySQL 数据库名 |
| `DB_SCHEMA` | `public` | PostgreSQL schema（不存在则自动创建）；MySQL 下忽略（库名即 `DB_NAME`） |

复制 `.env.example` 为 `.env` 并修改后重启服务即可。

## 使用

### 管理后台

访问 `http://localhost:6718`，使用管理员密码登录：

1. **Dashboard（总览）**：用量统计卡片、本月模型用量 Top、资源与快捷操作
2. **Upstreams（上游服务）**：添加模型服务商，配置 API 地址、密钥、协议格式（可附加其他格式的额外端点，匹配入站格式时原生直通），支持自动拉取模型列表、启用/禁用、有效期、日/月 Token 限额与并发上限，以及选填的备注与官方/中转标记；模型可配置上下文/输出长度与多模态标记；DeepSeek / Kimi / MiniMax M Plan / 阶跃星辰（按量付费通道）上游自动抓取余额/额度快照；支持配置导出/导入与按启用状态过滤
3. **Keys（API 密钥）**：创建和管理外部 API Key，可填写名称与备注，设置日/月 Token 限额与可用模型白名单，一键复制调用示例或客户端配置（opencode / Oh My Pi / Pi agent / dsh / Claude Code），内置客户端接入使用文档与各 agent 接入配置文档（「Agent 配置」抽屉，按选中密钥生成配置预览与一键复制）
4. **Aliases（模型别名）**：维护固定对外模型名及绑定列表；一个别名可配置多套命名绑定链（如峰期 / 谷期 / 节假日），在列表中一键切换当前生效配置
5. **Conversations（对话记录）**：按请求查看归档的完整请求/响应与 Token 明细，或按会话聚合查看同一对话的多轮调用（PostgreSQL / MySQL，SQLite 下显示禁用提示）
6. **Usage（用量）**：Token 消耗、调用耗时（token/s）与按日汇总图表，请求明细支持按模型筛选

### 调用网关

获取 Key 后，像使用 OpenAI 一样调用：

```bash
curl http://localhost:6718/v1/chat/completions \
  -H "Authorization: Bearer sk-all-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "my-upstream/gpt-4",
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

- 模型格式为 `上游名称/模型名称`（如 `my-openai/gpt-4`），或任意已配置的**模型别名**（优先于直连路由）
- API Key 格式：`sk-all-` 前缀 + 32 位字符（历史 `all-sk-` 前缀密钥照常鉴权），通过 `Authorization: Bearer ...` 或 `x-api-key` 头传递

### 可用端点

| 端点 | 说明 |
|------|------|
| `GET /v1/models` | 列出可用模型（含别名）；需携带 API Key，并按该 Key 的模型白名单过滤 |
| `POST /v1/chat/completions` | OpenAI 兼容聊天接口 |
| `POST /v1/messages` | Anthropic 兼容消息接口 |
| `POST /v1/responses` | Responses 格式聊天接口 |

## 开发

```bash
# 后端（终端 1）
go run ./cmd/any-llm/

# 前端（终端 2，HMR 开发服务器，代理到后端）
cd web && npm run dev

# 运行后端测试
go test ./...

# 运行前端测试
cd web && npm run test
```

前端开发服务器默认代理 `/api` 和 `/v1` 到 `localhost:6718`。

## 项目结构

```
cmd/any-llm/          # 入口，嵌入前端 dist
internal/
  adminapi/           # 管理后台 API
  auth/               # 会话认证（HMAC-SHA256，滑动续期）
  config/             # 环境变量加载
  db/                 # 数据库初始化与迁移（SQLite / PostgreSQL / MySQL，单一定义按方言渲染）
  gateway/            # 公开 API 网关路由
  logger/             # slog 日志封装
  store/              # 数据模型与 CRUD（含配置读缓存）
  translate/          # OpenAI / Anthropic / Responses 格式翻译（IR 层）
  upstream/           # 上游 HTTP 客户端与余额快照轮询
web/                  # Vue 3 前端（Naive UI + Vite）
  src/views/          # 页面视图（单套，两套主题皮肤共用）
  src/themes/classic/ # 经典皮肤（theme.ts）
  src/themes/glass/   # 液态玻璃皮肤（/glass 路由前缀：GlassShell + glass.css + theme.ts）
  src/components/     # 共享组件
```
