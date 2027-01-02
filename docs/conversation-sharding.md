# 对话记录分表设计（conversation_records 应用层按月分表）

> 状态：讨论稿 v2（应用层分表）。分支 `feat/conv-records-partition`，未经确认前不实施。
> 关联问题：对话归档表数据量过大导致查询卡；对话记录页只能看第一页（后者为前端 bug，与本设计无关，见文末附注）。

## 1. 背景与目标

`conversation_records` 是网关的对话归档表，**PostgreSQL 与 MySQL 建表**（SQLite 无此表，网关层门控；判定见 `db.Dialect.SupportsConversationArchive()`）。每行包含元数据 + `request_ir`/`response_ir` JSON + `request_raw`/`response_raw` 大字节（响应上限 64 MiB）。只增不减、无清理任务、单行体积大。

**目标**：按时间对这张表分表，使查询/维护只触及相关时间段；**完全兼容存量数据**；**分表逻辑全部在应用层**（Go 代码负责路由与合并，不使用 PG 分区等数据库侧特性，不把业务下放数据库）。

## 2. 现状（读代码结论）

全表只有 4 条 SQL，都在 `internal/store/conversation.go`：

| 操作 | SQL 形态 | 备注 |
|---|---|---|
| 写入 | `INSERT INTO conversation_records (...) VALUES (...)` | 经 `db.Writer` 异步队列；失败即丢，无重试语义 |
| 计数 | `SELECT COUNT(*) FROM conversation_records` | 列表页 total |
| 列表 | `SELECT <19 个元数据列> ... ORDER BY id DESC LIMIT ? OFFSET ?` | 默认 size 50，上限 200 |
| 详情 | `SELECT <元数据列>, request_ir, response_ir ... WHERE id = ?` | raw 字节列永不返回 API |

无外键、无软删除、无 UPDATE/DELETE、无聚合查询。迁移机制为启动时幂等重放 DDL（`internal/db/db.go:92-103`）。

## 3. 方案概览

- **按月分表**：`conversation_records_YYYY_MM`（如 `conversation_records_2026_09`），每月一张普通物理表。
- **存量表原地不动**：现有 `conversation_records` 保留全部历史数据，作为"历史分表"参与读取；**零迁移、零数据搬迁、零改名**。上线即生效，旧数据无感。
- **写入按 `created_at` 月份路由**到对应月分表；表不存在时自动创建（应用层负责建表）。
- **分表注册缓存**：进程内全局变量（`internal/store` 包级，RWMutex 保护）。启动时从 catalog 一次性加载；每次建表后立即注册进缓存；读写路径只查缓存，不再每次打 `pg_tables`。
- **读取由应用层合并**：列表按分表块新→旧翻页拼接；详情跨分表按 id 查。
- **id 全局唯一**：所有分表共用一个序列（`conversation_records_id_seq`，存量库沿用旧表 BIGSERIAL 自带序列），`WHERE id = ?` 语义不变。

## 4. 详细设计

### 4.1 分表规则与命名

- 表名：`conversation_records_YYYY_MM`，月份取**服务器本地时区**（与全项目"时间戳一律本地墙钟"约定一致，见 `internal/db/pgtime.go`）。
- 分表集合 = { 各月分表 } ∪ { `conversation_records`（历史分表，若存在）}。
- 排序规则（新→旧）：月分表按表名**降序**（零填充月份保证字典序 = 时间序），历史分表永远排最后。纯字符串排序即可，无需解析。

### 4.2 分表结构

每张月分表是独立普通表，列定义与原表完全一致，两处差异（下为 PG 形态；MySQL 变体见 §4.9）：

```sql
CREATE TABLE IF NOT EXISTS conversation_records_2026_09 (
    id BIGINT NOT NULL DEFAULT nextval('conversation_records_id_seq') PRIMARY KEY,
    ext_key_id BIGINT,
    upstream_id BIGINT,
    upstream_name TEXT NOT NULL,
    model TEXT NOT NULL,
    in_format TEXT NOT NULL,
    up_format TEXT NOT NULL,
    harness TEXT NOT NULL,
    user_agent TEXT NOT NULL,
    stream INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'ok',
    prompt_tokens INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    request_ir JSONB NOT NULL DEFAULT '{}'::jsonb,
    response_ir JSONB NOT NULL DEFAULT '{}'::jsonb,
    request_raw BYTEA NOT NULL,
    response_raw BYTEA NOT NULL,
    created_at TIMESTAMP(0) NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_conv_2026_09_created  ON conversation_records_2026_09(created_at);
CREATE INDEX IF NOT EXISTS idx_conv_2026_09_ext_key  ON conversation_records_2026_09(ext_key_id);
CREATE INDEX IF NOT EXISTS idx_conv_2026_09_harness  ON conversation_records_2026_09(harness);
```

- **id 保留主键**（普通表无分区键限制），默认值指向共享序列 —— 详情查询 `WHERE id=?` 在每张分表上都走主键索引。
- 共享序列：建表前 `CREATE SEQUENCE IF NOT EXISTS conversation_records_id_seq`（存量库该序列已存在且归旧表所有，直接复用；全新库则新建）。
- 索引名带月份后缀（索引名 schema 级唯一）。
- 全新库：schema 定义（`internal/db/schema.go`）里**不含** base 表 `conversation_records`，新库只有月分表。存量库的 base 表自动成为历史分表，无需任何操作。

### 4.3 写入路由

`InsertConversation` 改动：

1. 由 `r.CreatedAt`（缺省 `time.Now()`）算出月份键（`YYYY-MM`）；
2. MySQL 下先经 `db.NextShardID` 从计数器表取一个共享 id（§4.9），PG 跳过这步；
2. **查注册缓存**拿到月分表名；命中 → 直接 `INSERT`；
3. 未命中 → 调 `EnsureConversationShard(d, month)` 建表并**注册进缓存**，然后 `INSERT`；若 `INSERT` 仍报 `undefined_table`（`42P01`，例如缓存刚加载后表被外部 drop）→ 重建一次再重试。

`db.Writer` 单 goroutine 串行写，进程内无建表竞态；`CREATE TABLE IF NOT EXISTS` + 重试对多实例竞态也容错。`main.go` 启动时（仅 PG）先 `LoadConvShards(d)` 加载缓存、再 `EnsureConversationShard(d, time.Now())` 预建当月分表，让常见路径不走建表分支。跨月由写入路径自愈，**不需要额外定时任务**。

### 4.4 分表注册缓存

进程内全局变量（`internal/store` 包级），结构：

```go
// months 按新→旧排列；byMonth 以 "2006-01" 月份键索引表名；
// hasBase 记录历史分表 conversation_records 是否存在。
var convShards struct {
    sync.RWMutex
    loaded  bool
    months  []string
    byMonth map[string]string
    hasBase bool
}
```

- **启动加载**：`LoadConvShards(d)` 从 catalog 一次性读出全部匹配表并填充缓存（可重复调用，每次全量重载——测试用它做 schema 隔离）。catalog 查询已收进 `db.ListTablesLike`，方言差异不外溢：
  ```sql
  -- PostgreSQL
  SELECT tablename FROM pg_tables WHERE schemaname = current_schema() AND tablename LIKE $1
  -- MySQL
  SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME LIKE ?
  ```
  两者都是粗粒度 `LIKE 'conversation_records%'`，真正的准入是 Go 侧的 `convShardNameRe` 白名单 + `== convBaseTable` 精确匹配——不为不同 catalog 的正则语法（PG 的 `~`、MySQL 的 `REGEXP`）分叉。
- **建表注册**：`EnsureConversationShard` 成功后把新表名插入缓存（保持 months 新→旧有序）。
- **惰性兜底**：读路径发现缓存未加载（如漏调启动加载）时自动从 catalog 加载一次再使用。
- 读路径拿到的表名一律再经白名单正则校验后才拼进动态 SQL（表名来自 catalog/自身生成，无注入面）。
- 表名零填充月份保证字典序 = 时间序：月分表名直接倒序排列、base 追加在最后即得新→旧顺序。

### 4.5 列表分页（核心逻辑，应用层合并）

全局顺序 = 分表块顺序（新→旧），块内 `ORDER BY created_at DESC, id DESC`（秒级精度下同秒需 id 决胜，保证翻页稳定）。因为新写入只进月分表、历史分表只读，分块顺序与全局时间序一致。

算法（`ConversationRecordsList` 重写）：

1. 从**注册缓存**取分表快照（新→旧）；
2. 一条 `UNION ALL` 取各分表行数：`SELECT 't1', COUNT(*) FROM t1 UNION ALL SELECT 't2', COUNT(*) FROM t2 ...`，求和得 total；
3. 纯函数 `convPageWindows(counts, offset, size)`：从头累计行数，跳过整块不足 offset 的分表，得出本页落在哪 1~2（极少数更多）张分表上、各自的 `LIMIT/OFFSET`；
4. 只对命中的分表发查询，按顺序拼接结果。

效果：翻页只触碰相关分表 + 各分表一次索引计数；深翻页（大 offset）也只多几次空跳计数，不会对全量数据排序。

### 4.6 详情查询

```sql
SELECT <cols>, request_ir, response_ir FROM conversation_records_2026_09 WHERE id = ?
UNION ALL
SELECT <cols>, request_ir, response_ir FROM conversation_records       WHERE id = ?
```

每个分支独立带 `WHERE id = ?`（显式下推，各自走主键索引），id 全局唯一 → 0 或 1 行，`QueryRow` 语义不变。

### 4.7 SQLite 与测试路径

- 分表机制在 PG 与 MySQL 上启用（`db.DialectOf(d).SupportsConversationArchive()` 门控）。SQLite 下 `InsertConversation` / 列表 / 详情保持**旧的单表逻辑**（该路径只被单测使用；生产上 handler 层已门控，SQLite 永不进这些函数）。
- 现有 `internal/store/conversation_test.go`（SQLite 内存库、手工建单表）继续有效，覆盖非分表逻辑；分表逻辑由 PG e2e 与纯函数单测覆盖。

### 4.9 MySQL 差异

MySQL 没有 `CREATE SEQUENCE`，共享 id 用计数器表模拟：

```sql
CREATE TABLE IF NOT EXISTS id_sequences (
  name VARCHAR(64) NOT NULL,
  next_id BIGINT NOT NULL,          -- 已发出的最后一个 id（0 = 尚未发出）
  PRIMARY KEY (name)
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

分配一个 id 是两条语句（`db.NextShardID`）：

```sql
INSERT IGNORE INTO id_sequences (name, next_id) VALUES ('conversation_records_id_seq', 0);
UPDATE id_sequences SET next_id = LAST_INSERT_ID(next_id + 1) WHERE name = 'conversation_records_id_seq';
```

新 id 从 `UPDATE` 的 OK 包里读回（`res.LastInsertId()`），与连接无关。两条语句不是原子的，中途崩溃只会烧掉一个 id —— id 只要求唯一、不要求连续，可接受。PG 侧不变：`id` 列仍是 `DEFAULT nextval('<共享序列>')`，不显式传值。

其余 MySQL 差异，都由 `internal/db` 的 schema 渲染器处理，`internal/store` 不感知：

| 差异 | MySQL 处理 |
|---|---|
| 无 `CREATE INDEX IF NOT EXISTS` | 索引内联进 `CREATE TABLE`，故一张分表只有一条 DDL |
| `JSON` 列不能带 `DEFAULT` | 丢掉 `'{}'` 默认值；`insertConversationInto` 恒给值 |
| `BYTEA` / `JSONB` / `TIMESTAMP(0)` | `LONGBLOB` / `JSON` / `DATETIME(0)`（MySQL 的 `TIMESTAMP` 只到 2038 年） |
| `TEXT` 不能建索引 | `harness`、`status` 等被索引或带默认值的列渲染成 `VARCHAR` |
| `TEXT` 上限 64 KiB | `user_agent` 仍用 `TEXT`（UA 短）；真正长的文本列在别处已用 `LONGTEXT` |
| 大小写/重音不敏感的默认排序规则 | 建表带 `COLLATE=utf8mb4_bin`，DSN 同设，保持与 PG/SQLite 一致的字节比较语义 |
| `max_allowed_packet` 默认 64 MiB | 恰好等于 `response_raw` 的归档上限；DSN 用 `maxAllowedPacket=0` 跟随服务器值，启动时 < 128 MiB 告警 |

### 4.8 代码落点

| 文件 | 改动 |
|---|---|
| `internal/store/conversation_shard.go`（新） | 分表命名/建表（`EnsureConversationShard`）/注册缓存（`LoadConvShards` + 包级变量）/`convPageWindows` 纯函数 |
| `internal/store/conversation_shard_test.go`（新） | 命名、正则、排序、分页窗口计算、DDL 生成、注册缓存行为的单测 |
| `internal/store/conversation.go` | `InsertConversation` 缓存查表+建表重试；`ConversationRecordsList` 分块分页；`GetConversation` 跨分表 UNION ALL；三者加 PG/SQLite 分支 |
| `internal/db/migrations.go` | 移除 base 表建表 SQL（`migrateSoftDeletePG` 的 FK 兜底保留，对存量库仍生效）；分表 DDL 改由 `db.ConversationShardDDL` 按方言渲染 |
| `cmd/any-llm/main.go` | PG 时启动 `LoadConvShards` + `EnsureConversationShard`（失败记 warn，不阻断——插入路径会兜底重试） |
| `internal/gateway/pg_conv_e2e_test.go` | e2e 断言改查月分表/经 model 层（原断言直查 base 表） |
| `AGENTS.md` | conversations 条目补充分表说明 |

## 5. 边界情况

| 场景 | 行为 |
|---|---|
| 存量数据 | 原地不动，读取自动并入历史分表，管理页无感 |
| 全新部署 | 无 base 表，只有月分表；序列显式创建 |
| 跨月 | 当月第一条写入触发自动建表并注册进缓存（或启动时已预建） |
| 停机数月后重启 | 中间月份无数据、不建表；启动加载只发现真实存在的表，查询不报错 |
| 并发实例同时建表 | `IF NOT EXISTS` + 重试容错。**注意**：分表注册缓存是进程内的——多实例部署时，A 实例建的表 B 实例要重启（或等其写入路径惰性加载）才可见；当前部署形态为单实例，可接受 |
| 显式回填历史月份（仅测试场景） | 会建对应月分表；与 base 表同月数据的相对次序不再严格按时间（生产路径 `created_at` 恒为当前时间，不触发；注释说明） |
| 清理旧数据 | 自动保留清理（见 §8）：对早于上月的月分表执行 `TRUNCATE`（保留空表与注册缓存）；不 `DROP`，存量历史分表与 `conversation_sessions_*` 不清理 |
| 回滚 | 旧表未动；删掉月分表、代码回退即可 |

## 6. 验证

1. 单测：`convPageWindows` 各窗口边界（页跨分表、offset 跳过整表、空表、深翻页）、命名/排序/正则、DDL 生成。
2. 现有 SQLite 单测保持绿（非分表路径回归）。
3. PG e2e（`DB_TEST_PG_DSN` 存在才跑）、MySQL e2e（`DB_TEST_MYSQL_DSN` 存在才跑，`internal/db/mysql_e2e_test.go`，CI 里由 `mysql:8.0` service 提供）：旧结构 + 数据 → 启动新版 → 断言旧数据经列表/详情可见、新写入落当月分表、翻页跨「月分表/历史分表」拼接正确、二次启动幂等。本机无 docker，需用户 PG 环境执行。
4. 回归：`go test ./...`、`go vet ./...`（gofmt 检查先 strip `\r`）。
5. 现网验证：部署重启 → 发新请求 → 确认落 `conversation_records_当月`；管理页历史数据/详情/翻页正常。

## 7. 已确认的决策

1. 分表周期：**按月**（数据量不大，库配置弱）。
2. 实现方式：**应用层分表**（用户拍板，不使用 PG 原生分区）。
3. 存量表：原地保留为历史分表，零迁移。
4. 自动清理：已实现（见 §8）——按月 `TRUNCATE` 过期月分表，保留「当月 + 上月」；只清 `conversation_records_YYYY_MM`，保留空分表，历史分表与 `conversation_sessions_*` 不动。
5. id：全部分表共享序列，月分表各自保留 `PRIMARY KEY (id)`。
6. 分表发现：**进程内注册缓存**（启动加载 + 建表注册 + 惰性兜底），不逐查询打 catalog。

## 8. 自动保留清理（2027-01 实现）

- **规则**：以服务器本地时间当前月为基准，保留「当月 + 上月」，清空更早月份的 `conversation_records_YYYY_MM` 月分表。3 月执行时 cutoff 为 2 月 1 日，清空 1 月及更早（实际保留 1~2 个月数据）。
- **方式**：`TRUNCATE TABLE`，不 `DROP`——分表本身保留下来（存在过的证明），注册缓存与读路径（列表/详情/计数）不需变动，空表照常参与扇出。已空的过期分表直接跳过，重复执行幂等。
- **范围**：只处理注册缓存里白名单正则匹配的 `conversation_records_YYYY_MM`；存量历史分表 `conversation_records` 不处理；`conversation_sessions_*` 不清理。
- **调度**：`cmd/any-llm/conv_cleanup.go` 的后台循环，启动时跑一次（补跑停机期间跨过的月份），之后每小时检查本地月份是否变化，跨月即执行；失败只记日志，下个周期/下次启动重试。
- **入口**：`store.CleanupConversationRecords(d, now)`（`internal/store/conversation_cleanup.go`）；SQLite 无归档分表，直接返回空。

## 附注：对话记录页只能看一页（独立前端 bug）

与分表无关，根因：`n-data-table` 缺少 `remote` 属性，naive-ui 忽略传入的 `itemCount: total`，按当前页 20 行计算页数并把页码钳回第 1 页（已核对 `naive-ui/es/data-table/src/use-table-data.mjs`）。后端 `page`/`size`/`total` 链路正常。

修复：4 处表格各加 `remote` 属性——`themes/classic/views/Conversations.vue`、`themes/glass/views/GlassConversations.vue`、`themes/classic/views/Usage.vue`（请求明细，同款 bug）、`themes/glass/views/GlassUsage.vue`。

---

## 附：conversation_sessions 会话聚合分表（2026-10）

在按轮归档之上叠加了**会话聚合表** `conversation_sessions_YYYY_MM`（设计文档：
`docs/superpowers/specs/2026-10-07-conversation-sessions.md`）。它复用本文件描述的
全部机制，差异只有几点：

- **每行一个会话，upsert 而非纯插入**：写入路径先按 `session_id` 跨分表扇出查
  （各表有 `UNIQUE(session_id)`），命中则 UPDATE 原行、未命中才 INSERT 到当月分表；
- **分片归属键是首轮 `created_at`**：跨月续聊更新首轮月份的原行，不搬移；
- 行 id 全局唯一（PG 新序列 `conversation_sessions_id_seq`；MySQL 复用
  `id_sequences` 计数器），详情按 id 跨分表扇出，与按轮归档相同；
- 注册缓存是同一份代码的两个实例（`shardRegistry`）：`convShards` 管
  `conversation_records`，`sessShards` 管 `conversation_sessions`，
  `ListTablesLike` 的前缀天然不互相误捞；
- 会话 id 的提取规则（dsh 头 / 会话亲和头 / responses 链 / claude-code
  metadata / 自定义头）在 `internal/gateway/convid.go`；提取不到 id 的请求
  不进会话表，行为与上线前完全一致。
