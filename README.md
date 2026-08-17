# microgrid-dispatch

县供电公司调度值长统一指挥源网荷储微电网的后端服务。围绕单回路外送线路失电恢复，管理构网型储能、风电场、光伏电站三处场站及储能电池舱，实现黑启动、离网独立运行、自动同期并网、电池舱日常巡检、设备异常上报与维修工单六条核心流程。

## 功能概览

- **黑启动**：单回路跳闸后，自动选择 SOC 达标的构网型储能舱带离网负荷；主支路失败自动切换备用支路并告警，全支路耗尽则进入故障态。
- **离网独立运行**：稳定离网运行期间切除非保供负荷（load-shed）。
- **自动同期并网**：离网稳定后执行同期并网；并网失败回退离网运行且原负荷不中断。并网与黑启动互斥，同期未完成前不得再次触发黑启动。
- **电池舱日常巡检**：定期巡检，发现温度超 40℃ 或压差超限自动生成异常工单；抢修与巡检时间重叠时巡检自动顺延。
- **设备异常上报与维修工单**：异常工单 4 小时内派单、24 小时内闭环；多处电池舱同时上报异常时按电压等级与失电影响范围排队分配。
- **持久化**：每次状态变更原子写入 JSON 快照文件，重启后自动恢复。

## 技术栈

- Go 1.26（`go.mod` 指令严格为 `1.26`，无 `toolchain`）
- 仅使用标准库，无外部依赖
- HTTP API 基于 `net/http` 增强路由（Go 1.22+ 模式匹配）

## 项目结构

```
cmd/server/main.go            # 入口，装配配置/服务/worker/HTTP
internal/config/              # 配置加载（JSON + 环境变量）
internal/domain/              # 领域模型与状态机
  station.go  battery.go  inspection.go  grid.go  workorder.go  alarm.go
internal/store/               # 文件持久化（原子写入）
internal/service/             # 应用编排（状态流、并发边界、幂等、失败恢复）
internal/worker/              # 后台任务（巡检调度、超期告警）
internal/httpapi/             # HTTP 接入层
```

## 启动方式

```bash
go run ./cmd/server
```

默认监听端口 **47711**，数据文件写入 `var/microgrid-state.json`。也可通过环境变量覆盖：

| 环境变量 | 说明 | 默认值 |
|---------|------|--------|
| `MG_CONFIG_FILE` | 配置文件路径 | `config.json` |
| `MG_DATA_FILE` | 持久化数据文件 | `var/microgrid-state.json` |
| `MG_PORT` | 监听端口 | `47711` |

## 主要接口

### 电网操作

| 方法 | 路径 | 说明 |
|------|------|------|
| `POST` | `/api/trip` | 线路跳闸 |
| `POST` | `/api/black-start` | 触发黑启动 |
| `POST` | `/api/black-start/complete` | 上报黑启动结果 `{"success":bool}` |
| `POST` | `/api/sync` | 触发同期并网 |
| `POST` | `/api/sync/complete` | 上报并网结果 `{"success":bool}` |
| `POST` | `/api/reset` | 故障复位 |

### 设备与工单

| 方法 | 路径 | 说明 |
|------|------|------|
| `GET` | `/api/stations` | 列出场站 |
| `GET` | `/api/cabins` | 列出电池舱 |
| `POST` | `/api/cabins/{id}/telemetry` | 更新舱遥测（SOC/温度/压差） |
| `POST` | `/api/anomalies` | 上报异常，创建工单 `{"cabin_id":"","reason":""}` |
| `GET` | `/api/workorders` | 列出工单 |
| `POST` | `/api/workorders/{id}/dispatch` | 派单 |
| `POST` | `/api/workorders/{id}/close` | 闭环 |
| `POST` | `/api/inspections` | 调度巡检 `{"cabin_id":"","at":"RFC3339"}` |
| `POST` | `/api/inspections/{id}/complete` | 完成巡检，上报发现 |
| `GET` | `/api/alarms` | 列出告警 |
| `POST` | `/api/alarms/{id}/acknowledge` | 确认告警 |
| `GET` | `/api/state` | 全量状态快照 |
| `GET` | `/healthz` | 健康检查 |

### 典型调用流程

```bash
# 1. 线路跳闸
curl -s localhost:47711/api/trip
# 2. 黑启动
curl -s localhost:47711/api/black-start
# 3. 上报黑启动成功 -> 离网运行
curl -s localhost:47711/api/black-start/complete -d '{"success":true}'
# 4. 同期并网
curl -s localhost:47711/api/sync
# 5. 上报并网成功 -> 恢复并网
curl -s localhost:47711/api/sync/complete -d '{"success":true}'
```

## 测试方法

```bash
go test -timeout=120s -count=1 ./...
```

测试覆盖正常路径、错误路径、状态迁移、并发与取消行为和失败恢复，不依赖任何外部服务。

## Docker

构建（支持 amd64 与 arm64）：

```bash
docker build -t microgrid-dispatch .
```

运行：

```bash
docker run -p 47711:47711 microgrid-dispatch
```

最终镜像基于 `scratch`，仅包含运行文件，以非 root 用户运行，`EXPOSE 47711`。

指定目标架构：

```bash
docker build --platform linux/arm64 -t microgrid-dispatch:arm64 .
docker build --platform linux/amd64 -t microgrid-dispatch:amd64 .
```
