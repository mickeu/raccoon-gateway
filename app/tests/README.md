# 原生隔离回归

运行：

```sh
GOROOT=/opt/go1.26.9 GO_BIN=/opt/go1.26.9/bin/go GOMAXPROCS=1 GODEBUG=asyncpreemptoff=1 sh app/tests/run-isolated.sh
python3 app/tests/account_contract_static.py
```

- `native_policy_test.c` 直接 include 生产使用的 `WBAudioRecoveryPolicy.h` / `WBRunPolicy.h`，不是另写 Python 模拟；覆盖音频中断许可、媒体丢失/重置、排缓冲失败后的统一 fault/retry 决策、退避、代际取消、真实 sample 前进判据、启停意图交错、旧 readyz 结果与持续失败恢复。
- `run-isolated.sh` 复制原始 `go/ioslib.go`（不改源）到临时目录，只替换依赖的生命周期函数为无网络 stub。重复检查独立 C 字符串的分配/读取/释放、空/非空/中文错误、并发读错、启动失败、WBG_State 四态透传。
- 不会链接/构建 iOS App，不会启动生产网关，不会读取生产配置、账号或密钥，不请求真实上游。

- `WBPanelLoadIsCurrent` 是网页页和测试共用的生产判定；新增用例验证新加载/关闭、启停换代复用同端口、停止意图、非 Running 状态及端口变化会拒绝旧回调。这不执行 UIKit 或 NSURLSession。
- `account_contract_static.py` 仅做源码字符串契约检查，不是账号 HTTP/JSON 运行测试，也不能证明 409 在原生 UI 已刷新列表。
- 不使用 `-race`；Cgo 并发用例在 GOMAXPROCS=1 下验证交错调用，不证明多 P 并行无数据竞争。

这些测试不执行 UIKit / AVFoundation / NSURLSession；它们证明共用策略决策和 Cgo 所有权接口，不证明真机音频渲染、系统通知顺序、锁屏保活或杀进程后的可恢复性。`scheduleBuffer` 抛异常的 ObjC catch→fault 连线需源码/语法审查及真机故障注入联合确认。
