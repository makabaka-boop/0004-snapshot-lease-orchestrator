# 临时数据库快照租约编排服务

面向测试团队与自动化流水线的 Go 后端服务：按需从已登记源库创建只读快照，并以租约方式管理其完整资源生命周期。

## 功能

- 幂等获取（`POST /v1/leases`）：源库白名单、资源类型、ttl 上下限、幂等键必填、每租户并发配额校验；
- 租约续期（`POST /v1/leases/{id}/renew`）与主动释放（`POST /v1/leases/{id}/release`）；
- 查询（`GET /v1/leases/{id}`）与健康检查（`GET /healthz`）；
- 租约列表与过滤分页（`GET /v1/leases?status=&owner=&limit=&offset=`）；
- 源库管理（`POST /v1/sources`、`PATCH /v1/sources/{id}` 启用/禁用、`GET /v1/sources`）；
- 释放重试独立 outbox + 指数退避，失败自动重试；
- 到期预警 webhook 通知 + 宽限期配置；
- 每租户并发配额，超限拒绝（429）；
- 可观测性：`GET /metrics` Prometheus 文本格式 + 结构化 JSON 日志；
- SQLite 持久化资源池、租约、变更事件、释放 outbox，状态迁移与留痕同事务；
- 后台回收器扫描过期租约并清理快照，释放失败可重试；
- 编排失败补偿回滚；postgres/mysql 最小可用快照适配。

## 启动

```bash
go run ./cmd/server
# 默认监听 :8080；可通过环境变量覆盖：
#   LISTEN_ADDR=:8080 DB_PATH=snapshot-lease.db MIN_TTL=60 MAX_TTL=86400 RECLAIM_EVERY=10
#   MAX_LEASES_PER_OWNER=100 DEFAULT_PAGE_SIZE=20 MAX_PAGE_SIZE=100
#   EXPIRY_WARNING_LEAD=300 GRACE_PERIOD=0 WEBHOOK_URL=... OUTBOX_POLL_INTERVAL=5 OUTBOX_MAX_ATTEMPTS=8
```

启动时会自动登记一个默认源库 `source-default`（postgres/127.0.0.1:5432/appdb），便于本地冒烟。

## API 示例

```bash
# 获取租约
curl -s -X POST http://127.0.0.1:8080/v1/leases \
  -H 'Content-Type: application/json' \
  -d '{"idempotency_key":"k1","source_database_id":"source-default","resource_type":"readonly_snapshot","ttl_seconds":3600}'

# 列表（按 owner 过滤 + 分页）
curl -s 'http://127.0.0.1:8080/v1/leases?owner=pipeline&limit=20'

# 登记源库
curl -s -X POST http://127.0.0.1:8080/v1/sources \
  -H 'Content-Type: application/json' \
  -d '{"name":"mysql-prod","host":"10.0.0.1","port":3306,"db_name":"app","engine":"mysql"}'

# 禁用源库
curl -s -X PATCH http://127.0.0.1:8080/v1/sources/<id> \
  -H 'Content-Type: application/json' -d '{"status":"disabled"}'

# 指标
curl -s http://127.0.0.1:8080/metrics
```

## 测试与冒烟

```bash
go test -count=1 ./...
./scripts/smoke_test.sh
```

## 容器

Dockerfile 通过 `TARGETARCH` 支持 `linux/arm64` 与 `linux/amd64`，暴露 8080：

```bash
docker build -t snapshot-lease .
docker run --rm -p 8080:8080 snapshot-lease
```

## 模块结构

- `cmd/server`：装配依赖、结构化日志、metrics、HTTP(8080)、优雅停机、后台回收器；
- `internal/config`：环境变量/默认值；
- `internal/domain`：实体、状态机、领域错误；
- `internal/store`：SQLite 连接、迁移、各 repository（source/snapshot/lease/event/outbox）；
- `internal/service`：租约编排、续期、释放、补偿、回收、列表、源库、配额、outbox、预警；
- `internal/snapshot`：引擎适配接口 + postgres/mysql 实现；
- `internal/reclaimer`：后台定时扫描（过期回收 + 预警 + outbox 重试）；
- `internal/httpapi`：路由、DTO、校验、错误映射；
- `internal/metrics`：Prometheus 文本格式指标注册表；
- `internal/logging`：结构化 JSON 日志。

详见 `PROJECT_SPEC.md`。
