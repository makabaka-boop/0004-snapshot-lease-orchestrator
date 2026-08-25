# 临时数据库快照租约编排服务

面向测试团队与自动化流水线的 Go 后端服务：按需从已登记源库创建只读快照，并以租约方式管理其完整资源生命周期。

## 项目用途

- 幂等获取（`POST /v1/leases`）：源库白名单、资源类型、ttl 上下限、幂等键必填、每租户并发配额校验；
- 租约续期（`POST /v1/leases/{id}/renew`）与主动释放（`POST /v1/leases/{id}/release`）；
- 查询（`GET /v1/leases/{id}`）与健康检查（`GET /healthz`）；
- 租约列表与过滤分页（`GET /v1/leases?status=&owner=&limit=&offset=`）；
- 源库管理（`POST /v1/sources`、`PATCH /v1/sources/{id}`、`GET /v1/sources`）；
- SQLite 持久化 + 变更事件留痕 + 后台回收器 + 释放 outbox 重试等。

## 标准命令

```bash
go build ./...              # 编译全部包
go test -count=1 ./...      # 运行全部测试
go run ./cmd/server         # 启动服务（默认监听 :8080）
./scripts/smoke_test.sh    # 端到端冒烟（可选）
```

启动后可通过 `curl http://127.0.0.1:8080/healthz` 检查健康状态；可用环境变量覆盖监听地址、DB 路径、TTL 上下限等，详见项目 README.md。

## 镜像使用

- 评测镜像基于 `golang:1.22` 单阶段构建，保留完整 Go 工具链并在镜像构建阶段预下载依赖（容器内可离线编译/测试）；
- 构建脚本支持指定目标平台：

```bash
./build_benzhi_docker.sh snapshot-lease linux/amd64
./build_benzhi_docker.sh snapshot-lease linux/arm64
```

- 启动容器（进入 bash）：

```bash
docker run -it snapshot-lease:latest
```
