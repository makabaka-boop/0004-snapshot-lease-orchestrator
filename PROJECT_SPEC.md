# 项目文档：临时数据库快照租约编排服务

## 1. 业务目标与真实使用者

本服务面向测试团队与自动化流水线（CI/CD），解决“临时只读数据库快照的按需创建与安全回收”问题。真实使用者包括：
- 测试工程师：在集成测试、数据校验时需要与生产形态一致但不污染生产数据的只读快照；
- 自动化流水线（Job/Pipeline）：任务开始前以程序化方式获取快照、任务结束后释放；
- 平台管理员：登记源库、查看变更留痕、排查回收失败。

业务目标：
1. 按需从已登记源库创建只读快照，以源库白名单杜绝任意数据源访问；
2. 以“租约”表达资源使用期限，超时自动回收，避免快照无限堆积；
3. 全过程可追溯，每次状态迁移均写入变更事件留痕；
4. 失败可补偿：快照已建但租约未落地则回滚删除，释放失败可标记重试。

## 2. 核心业务闭环

闭环由 API 层、编排服务、快照适配层、后台回收器四个角色组成：
1. 用户携幂等键发起获取（POST /v1/leases）；
2. 服务校验源库白名单、资源类型、租约时长上下限、幂等键必填；
3. 命中同一幂等键则直接返回既有租约（幂等去重）；
4. 编排依次执行：创建快照（creating）→ 生成连接串 → 写入租约（active，expires_at=now+ttl）；
5. 若租约写入失败而快照已创建，进入补偿：删除快照并留痕后返回 5xx；
6. 到期前调用续期延长 expires_at；用毕调用释放，租约转 released 并删除快照；
7. 后台回收器周期性扫描过期租约，标记 expired 并清理快照；释放失败标记重试，由回收器重试；
8. 每次状态迁移在同一事务内写入 change_event 留痕日志。

## 3. 实体字段与关系

SQLite 持久化四类数据：源库、资源池（快照）、租约、变更事件。

source_database（源库白名单）：
- id TEXT PK（UUID）
- name TEXT NOT NULL
- host TEXT NOT NULL
- port INT NOT NULL
- db_name TEXT NOT NULL
- engine TEXT NOT NULL（postgres|mysql）
- status TEXT NOT NULL（active|disabled）
- created_at、updated_at

snapshot（资源池条目）：
- id TEXT PK
- source_database_id TEXT NOT NULL FK→source_database.id
- resource_type TEXT NOT NULL（如 readonly_snapshot）
- engine_snapshot_ref TEXT（引擎侧快照标识）
- connection_string TEXT
- status TEXT NOT NULL（creating|ready|releasing|released|failed）
- retry_count INT NOT NULL DEFAULT 0
- created_at、updated_at、released_at

lease（租约）：
- id TEXT PK
- snapshot_id TEXT NOT NULL FK→snapshot.id
- idempotency_key TEXT NOT NULL UNIQUE
- owner TEXT NOT NULL
- ttl_seconds INT NOT NULL
- status TEXT NOT NULL（active|released|expired）
- expires_at TEXT NOT NULL
- released_at TEXT
- created_at、updated_at

change_event（变更事件）：
- id INTEGER PK AUTOINCREMENT
- entity_type TEXT NOT NULL（source|snapshot|lease）
- entity_id TEXT NOT NULL
- event_type TEXT NOT NULL（CREATED|STATUS_CHANGED|RENEWED|RELEASED|EXPIRED|COMPENSATED）
- from_status TEXT
- to_status TEXT
- detail TEXT
- created_at TEXT NOT NULL

关系：一个源库可拥有多个快照；一个快照对应一条租约（1:1）；租约与快照同生共死；任意实体的状态迁移产生多条 change_event。

## 4. 状态流转与约束

快照状态机：
- creating → ready（创建成功）
- creating → failed（创建失败，终态）
- ready → releasing（触发释放）
- releasing → released（引擎删除成功，终态）
- releasing → failed（删除失败，进入重试，retry_count+1，由回收器重试）
约束：仅 ready 可进入 releasing；released/failed 为终态。

租约状态机：
- active（签发/续期保持，expires_at 更新）
- active → released（主动释放）
- active → expired（到期由回收器标记）
约束：续期仅对 active 且未过期租约有效；释放仅对 active 有效；幂等键全局唯一。

全局约束：源库必须 active 且在白名单内；ttl 必须在 [min_ttl, max_ttl]（默认 60s~24h）；资源类型必须受支持；所有状态迁移写 change_event，且事件写入与状态变更在同一 SQLite 事务内。

## 5. API 输入输出与错误语义

统一错误体：{"error":{"code":"...","message":"..."}}。

- POST /v1/leases
  请求：{"idempotency_key":"k1","source_database_id":"s1","resource_type":"readonly_snapshot","ttl_seconds":3600}
  成功 201：返回 lease + snapshot（含 connection_string、expires_at）。
  400：缺幂等键、非法 ttl、未知资源类型、源库不在白名单。
  409：幂等键已存在但源库/资源类型参数不一致（幂等冲突）。
  422：源库已禁用。
  503：下游引擎不可用。
  500：编排失败（已完成补偿后返回）。

- POST /v1/leases/{id}/renew
  请求：{"ttl_seconds":7200}（可选，缺省沿用原 ttl）
  成功 200：返回新的 expires_at。
  404：租约不存在。
  409：租约非 active 或已过期。
  400：新 ttl 越界。

- POST /v1/leases/{id}/release
  成功 200/202：释放已受理，触发快照删除。
  404：租约不存在。
  409：已 released/expired（重复释放策略：幂等返回当前状态）。

- GET /v1/leases/{id}
  成功 200：返回租约+快照摘要；404 不存在。

- GET /healthz
  成功 200：{"status":"ok"}；DB 探活失败返回 503。

## 6. 持久化与变更留存

SQLite 单文件（WAL 模式），启动时执行迁移建表。事务边界：状态变更 + change_event 插入 + 补偿标记使用同一事务提交，保证留痕不丢。变更事件只追加不更新，作为审计与排障依据。连接串仅存储于 snapshot 表，日志输出时脱敏。

## 7. 模块边界

- cmd/server：装配依赖、启动 HTTP(8080)、优雅停机、后台回收器。
- internal/config：环境变量/默认值。
- internal/domain：实体、状态机、领域错误（不依赖存储与 HTTP）。
- internal/store：SQLite 连接、迁移、各 repository（source/snapshot/lease/event）。
- internal/service：租约编排、续期、释放、补偿逻辑（调用 store 与 snapshot 适配层）。
- internal/snapshot：引擎适配接口 + postgres/mysql 实现（创建/删除/生成连接串）。
- internal/reclaimer：后台定时扫描过期租约与释放重试。
- internal/httpapi：路由、DTO、校验、错误映射。

依赖方向：httpapi→service→(store,snapshot)；reclaimer→(service/store)；domain 被各层引用。

## 8. 关键测试

- 幂等去重：同幂等键并发/串行请求只创建一条租约与一个快照。
- 续期：active 租约续期更新 expires_at；过期/已释放租约续期返回 409。
- 释放补偿：释放中引擎删除失败 → 快照进入 releasing/重试，回收器重试成功。
- 超时回收：制造过期租约，回收器将其转 expired 并清理快照。
- 回滚：快照创建成功但租约写入失败 → 快照被删除并写 COMPENSATED 事件。
- 校验：缺幂等键、ttl 越界、源库不在白名单分别返回 400/422。

## 9. 启动冒烟与验收场景

冒烟（scripts/smoke_test.sh）：真实启动服务 → curl /healthz 期待 200 → 创建租约 → 查询租约 → 续期 → 释放 → 再次释放验证幂等 → trap 清理进程与临时数据目录。
验收：Dockerfile 支持 linux/arm64 与 linux/amd64，EXPOSE 8080；容器启动后冒烟脚本全绿；达到规模与文件数门槛。

## 10. 分阶段实施计划

### 阶段一：初始核心版本
目标规模：约 1900 行非测试 Go 有效代码、21 个生产 .go 文件（区间 1600~2200 行、18~24 文件）。内容：上述全部 API、postgres+mysql 最小可用快照适配、SQLite 持久化与变更事件、后台回收器、补偿回滚、Dockerfile 与冒烟脚本。该版本完整可运行，不凑代码。

### 阶段二：第一次业务扩写
目标规模：累计约 3200 行非测试 Go 有效代码、34 个生产 .go 文件（区间 2600~3800 行、28~40 文件）。新增真实业务能力：
1. 租约列表与过滤（GET /v1/leases?status=&owner=）及分页；
2. 源库管理（POST /v1/sources、PATCH /v1/sources/{id} 启用/禁用）；
3. 释放重试独立 outbox 与指数退避；
4. 到期预警通知（webhook）与宽限期配置；
5. 每租户并发配额与超限拒绝；
6. 可观测性 metrics（/metrics）与结构化日志。
这些能力均被 API/回收器真实调用，不产生死代码。

> 实现状态：✅ 已完成。当前扩写已落地全部六项能力，并补齐对应的单元测试、
> HTTP 冒烟测试与冒烟脚本清单项。详见 `README.md`。

## 11. 规模与质量约束

规模仅统计非测试生产 .go 有效代码；前端 HTML/CSS/JS/TS、测试代码、vendor、空行、纯注释均不计。初始核心版本不为了达到最终下限而凑代码；即便初始版本行数已超过最终下限，仍必须通过上述真实业务能力完成第一次扩写。禁止复制粘贴、空实现、无调用模块、无意义包装等死代码。最终验收：非测试 Go 源码严格 >2000 且 <5000 行；非测试 .go 文件严格 >20 且 <50 个。

代码质量与规模约束：不得用重复代码、死代码、空实现、无调用模块或无意义包装凑行数；每个生产文件、类型和函数都必须服务于文档中的真实业务路径，并由 API、业务服务、后台任务或启动流程实际使用。

本阶段最终提醒：只实现初始核心版本并按上面的初始规模分多轮、小批量写文件；不要尝试在单次响应中输出整个项目，最终交付规模留到第一次业务扩写。
