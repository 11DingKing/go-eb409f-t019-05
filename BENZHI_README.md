# BENZHI_README

## 项目说明

- 项目：11DingKing/go-eb409f-t019-05
- 项目用途：县供电公司调度值长统一指挥源网荷储微电网的后端服务。围绕单回路外送线路失电恢复，管理构网型储能、风电场、光伏电站三处场站及储能电池舱，实现黑启动、离网独立运行、自动同期并网、电池舱日常巡检、设备异常上报与维修工单六条核心流程。
- Go 工具链：`golang:1.26`
- 前端工具链：无

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd '/app' && GOTOOLCHAIN=local go build ./...

# 启动
cd '/app' && GOTOOLCHAIN=local go run ./cmd/server

# 测试
cd '/app' && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh benzhi-task-85-amd64 linux/amd64
./build_benzhi_docker.sh benzhi-task-85-arm64 linux/arm64
docker run -it benzhi-task-85-amd64:latest
docker run -it --platform linux/arm64 benzhi-task-85-arm64:latest
```

## 题目验证命令

1. 预期退出码 0：`go test -timeout=120s -count=1 -v -run "TestLoadsStayShedUntilGridIsBack|TestLoadShedFlagSurvivesRestartWhileSynchronising|TestSync_FailureFallback" ./internal/service/`
2. 预期退出码 0：`go test -buildvcs=false -count=1 ./...`
3. 预期退出码 0：`GOTOOLCHAIN=local go build -buildvcs=false ./... && GOTOOLCHAIN=local go vet ./...`

## Bug 复现

Bug 现象、触发步骤和完整错误信息见 `BUG_REPRO.md`。
