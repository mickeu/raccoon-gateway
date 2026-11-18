# RaccoonGateway

把一台 iOS 设备变成「小浣熊（CodeBuddy）账号池 + OpenAI 兼容网关」。内核 Go，编成静态库链进 ObjC 宿主 App，服务跑在设备本地 `127.0.0.1:17867`，账号与用量不出设备。

- Bundle ID：`com.mickeu.raccoongw`，显示名 `Raccoon · 网关`
- 版本：`1.0.0`，构建号沿用源码里的 `CFBundleVersion`（本次交付构建为 `84`）
- 交付形态：**源码**，不签名、不安装、不含任何账号数据

---

## 目录

```
go/                  Go 内核（网关 / 账号池 / 用量 / 面板 API / 内嵌 webpanel）
app/                 ObjC 宿主界面
  WBStatusViewController.m   主界面（电源与保活药丸、面板与账号入口）
  WBServer.m                 WBG_* C 导出封装、配置目录与首次启动初始化
  WBWebViewController.m      内嵌面板 WebView
  WBGlass.m                  液态玻璃控件
scripts/             构建、检查与打包
config.example.json  首次启动复制到沙盒的默认配置
```

Go 侧职责：`accounts.go` 登录与 token 轮询、`chat.go` 上游透传与流式、`checkin.go` 签到、
`usage_store.go` 用量落盘、`panel*.go` 面板接口、`webpanel/` 前端（`//go:embed` 编进二进制）。

## 构建（Linux + clang + iOS SDK，不需要 Mac）

环境变量：

```sh
export GOROOT=/path/to/go            # Go 1.26+
export GO_BIN=$GOROOT/bin/go
export CLANG=/usr/bin/clang          # clang 18/19
export IOS_SDK=/path/to/iPhoneOSXX.sdk
```

三步：

```sh
# 1) Go 内核 → out/libwbgateway.a + out/libwbgateway.h
sh scripts/build_go.sh

# 2) ObjC 宿主 → out/RaccoonGateway.app（未签名）
sh scripts/build_app.sh

# 3) 打包（可选）
python3 scripts/pack_app.py out/RaccoonGateway.app out/RaccoonGateway.app.zip
```

要点：

- `build_go.sh` 先走 `GOOS=ios -buildmode=c-archive`；若报 `not supported on ios`，自动降级到
  `GOOS=darwin` + `scripts/patch_platform.py` 把 `LC_BUILD_VERSION` 的 platform 改回 iOS。
- c-archive 产出的归档没有符号索引，脚本会用 `llvm-ranlib` 补索引，否则 `ld64.lld` 找不到 `WBG_*`。
- 链接顺序固定：目标文件 → 静态库 → framework → 系统库。顺序错会报几百行 undefined symbols。
- `-fmodules` 不要开：Linux 上的 clang 读新版 iOS SDK 的 modulemap 会失败，纯 `#import` 正常。
- 想消除构建机路径：给 `GOFLAGS` 加 `-trimpath`，并把 `IOS_SDK` 指向不含个人目录的路径
  （例如 `/sdk` 软链），否则绝对路径会进 `__go_buildinfo`。

## 运行

App 首次启动把 `config.example.json` 复制成沙盒内 `config.json`：

| 键 | 说明 |
|---|---|
| `listen` | 监听地址，默认 `127.0.0.1:17867` |
| `api_key` | 非空时 `/v1/*` 与 `/panel/api/*` 要求 `X-Api-Key` 或 `Authorization: Bearer`；留空即不鉴权 |
| `nation` | 手机号区号，默认 `86` |
| `password` | 账号池统一密码，首次输入账号时写入 |
| `max_attempts` | 单请求换号重试上限 |
| `auto_start` | 冷启动是否自动拉起内核 |

端点：`POST /v1/chat/completions`（流式/非流式）、`GET /v1/models`、`GET /readyz`、面板 `/panel/`。

## 边界

- 未签名产物不能直接安装；签名、描述文件与设备 UDID 由使用者自备。
- 保活依赖 App 进程存活与音频会话；系统挂起或杀死进程后，App 内部代码不能自行拉起。
- 未做真机布局、保活与真实上游账号的验收。
