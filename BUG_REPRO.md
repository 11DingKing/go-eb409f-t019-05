# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

一点同期并网，非保供负荷就被提前恢复了，帮我修一下。

现象：

1. 黑启动成功进入离网独立运行后，/api/grid 的 loads_shed 是 true，非保供负荷按规程处于切除状态，这一步是对的。
2. 但只要 POST /api/sync 触发自动同期，在还没上报同期结果、断路器也还没合上的时候，/api/grid 立刻变成 state=synchronizing、loads_shed=false —— 负荷在没并网的情况下就被判成已恢复。
3. 这时候储能舱还在单独带着整个孤岛，非保供负荷被放回来，容量根本不够。
4. 如果同期失败（POST /api/sync/complete 传 success=false），状态回到 off_grid_running，loads_shed 又变回 true，等于负荷被二次切除，现场是一次可见的抖动；再点一次同期又抖一次。
5. 只有同期成功恢复并网之后才应该 loads_shed=false，这一步现在是对的。
6. 黑启动、主备支路切换、故障复位这些流程都没问题。

复现：POST /api/trip → POST /api/black-start → POST /api/black-start/complete {"success":true} → 看 /api/grid → POST /api/sync → 再看 /api/grid。

期望行为：
- 从黑启动成功到并网真正完成之前，loads_shed 一直是 true，同期进行中也不例外；
- 同期失败回退离网运行后 loads_shed 仍然是 true，不出现 true→false→true 的抖动；
- 同期成功恢复并网之后 loads_shed 变成 false；
- 同期进行中不丢当前带孤岛的构网型舱（active_cabin_id / active_branch 保持不变）。

修完请保证 go test -timeout=180s -count=1 ./... 全绿。

## 含 Bug 版本

- 仓库：11DingKing/go-eb409f-t019-05
- 仓库地址：https://github.com/11DingKing/go-eb409f-t019-05.git
- parent SHA：8da560c346bb07997418bbfc45071ab25773f541

## 复现步骤

```bash
git clone -- https://github.com/11DingKing/go-eb409f-t019-05.git bug-repro
cd bug-repro
git checkout --detach 8da560c346bb07997418bbfc45071ab25773f541
go test -timeout=120s -count=1 -v -run "TestLoadsStayShedUntilGridIsBack|TestLoadShedFlagSurvivesRestartWhileSynchronising|TestSync_FailureFallback" ./internal/service/
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test -timeout=120s -count=1 -v -run "TestLoadsStayShedUntilGridIsBack|TestLoadShedFlagSurvivesRestartWhileSynchronising|TestSync_FailureFallback" ./internal/service/
=== RUN   TestSync_FailureFallback
--- PASS: TestSync_FailureFallback (0.01s)
=== RUN   TestLoadsStayShedUntilGridIsBack
    load_shed_test.go:33: loads must stay shed while synchronisation is still in progress
--- FAIL: TestLoadsStayShedUntilGridIsBack (0.00s)
=== RUN   TestLoadShedFlagSurvivesRestartWhileSynchronising
    load_shed_test.go:78: grid snapshot = state synchronizing / loads_shed false, want synchronizing / true
--- FAIL: TestLoadShedFlagSurvivesRestartWhileSynchronising (0.00s)
FAIL
FAIL	microgrid-dispatch/internal/service	0.043s
FAIL

```

stderr：

```text
(empty)
```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test -timeout=120s -count=1 -v -run "TestLoadsStayShedUntilGridIsBack|TestLoadShedFlagSurvivesRestartWhileSynchronising|TestSync_FailureFallback" ./internal/service/
=== RUN   TestSync_FailureFallback
--- PASS: TestSync_FailureFallback (0.00s)
=== RUN   TestLoadsStayShedUntilGridIsBack
    load_shed_test.go:33: loads must stay shed while synchronisation is still in progress
--- FAIL: TestLoadsStayShedUntilGridIsBack (0.00s)
=== RUN   TestLoadShedFlagSurvivesRestartWhileSynchronising
    load_shed_test.go:78: grid snapshot = state synchronizing / loads_shed false, want synchronizing / true
--- FAIL: TestLoadShedFlagSurvivesRestartWhileSynchronising (0.00s)
FAIL
FAIL	microgrid-dispatch/internal/service	0.009s
FAIL

```

stderr：

```text
(empty)
```

## 通过条件

通过标准（bugfix）：
1. 定向复现命令在修复后全部通过：
   go test -timeout=120s -count=1 -v -run 'TestLoadsStayShedUntilGridIsBack|TestLoadShedFlagSurvivesRestartWhileSynchronising|TestSync_FailureFallback' ./internal/service/
2. 全量回归通过：go test -timeout=180s -count=1 ./...（本仓库全量可跑，未做范围收敛）
3. gofmt -l . 无输出，go build ./... 与 go vet ./... 均为 exit 0
4. linux/amd64 与 linux/arm64 两个架构下上述命令均通过
5. 断言的是公开行为：离网运行、同期进行中、同期失败回退、同期重试、并网成功五个节点上 /api/grid 语义等价的电网快照里 loads_shed 的取值，以及同期进行中 active_cabin_id 不丢
6. 不得通过修改或跳过测试、放宽断言使结果变绿
