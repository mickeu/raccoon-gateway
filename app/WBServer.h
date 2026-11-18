// WBServer.h — Go 网关桥接：启动/停止/状态/面板查询。
//
// 配置路径：Application Support/raccoon/config.json。
// 首次启动若不存在，从 bundle 里的 config.example.json 复制一份。
// 状态查询（/panel/api/credit_today 与 /panel/api/pool）用 NSURLSession，
// 1.5 秒超时，且只在主线程之外执行，回调回主线程。
#import <Foundation/Foundation.h>

NS_ASSUME_NONNULL_BEGIN

/// 网关默认端口（冲突时 Go 侧按 +1/+2 降级）。
extern const NSInteger WBServerDefaultPort;

// Go 侧导出的 C 接口（c-archive）。WBServer.m 里用，界面层也要读端口/时长。
extern int  WBG_State(void);
extern int  WBG_Port(void);
extern long long WBG_Uptime(void);
extern char *WBG_LastError(void);
extern uint64_t WBG_RuntimeGeneration(void);
extern void  WBG_Free(char *p);

typedef NS_ENUM(NSInteger, WBServerState) {
    WBServerStateStopped = 0,
    WBServerStateStarting = 1,
    WBServerStateRunning = 2,
    WBServerStateStopping = 3,
};

@interface WBServer : NSObject

+ (instancetype)sharedServer;

/// 配置文件路径（Application Support/raccoon/config.json）。
+ (NSString *)configPath;

/// Only WBRunCoordinator issues lifecycle requests. All Go start/stop calls run
/// on one serial queue; completions return on main. No delayed start retry is
/// kept here, so an obsolete request cannot resurrect a stopped gateway.
- (void)setRunIntent:(BOOL)running;
- (void)startAsync:(void (^)(BOOL ok, NSString * _Nullable errorMessage, uint64_t runtimeGeneration))completion;
/// joined is only the lifecycle barrier; errorMessage separately carries Go's
/// retained runtime/close error and must not be interpreted as a join failure.
- (void)stopAsync:(void (^)(BOOL joined, NSString * _Nullable errorMessage))completion;
/// 是否正在运行。
/// 内核启停状态（0 停止 / 1 启动中 / 2 运行 / 3 停止中），以 Go 状态机为唯一真相。
- (WBServerState)state;
- (BOOL)isRunning;
/// 最近一次 start 的返回码：1 成功 / 0 失败（小浣熊 ABI 不使用 WorkBuddy 的 busy 返回码）。
@property (atomic, assign) int lastStartCode;
/// 异步探活 /readyz（主线程回调）。
- (void)probeReady:(void (^)(BOOL ready))completion;
/// 本次运行时长（秒）；未运行返回 0。用来判断网关中途有没有重启过。
- (NSTimeInterval)runningSeconds;
/// 冷启动是否自动启动网关（读 config.json 的 auto_start；键不存在返回 YES，默认真）。
- (BOOL)autoStart;
/// 实际监听端口（未启动返回 0）。
- (NSInteger)port;
/// 最近一次错误（Go 侧缓存的只读字符串已拷走；无错误返回 nil）。
- (nullable NSString *)lastError;
/// Reads the current Go error before an automatic successor Start can clear it.
- (nullable NSString *)captureRetirementErrorForGeneration:(uint64_t)generation;
/// 网关地址（http://127.0.0.1:PORT/v1），未启动时端口为默认端口。
// 面板 JSON 读写：GET 直接返回解析后的对象，POST 把 body 序列化后提交。

- (NSString *)baseURLString;
/// 配置里的 api_key（读 config.json；缺失返回 @""）。
- (NSString *)apiKey;

/// 合并写 config.json（只覆盖给定键），落盘后需自行重启网关生效。
/// 返回 NO = 无配置/写失败（见 lastError）。
- (BOOL)applyConfigPatch:(NSDictionary *)patch;
// 异步 POST 面板接口（补签等触发型接口用），回调回主线程。
- (void)postPanelPath:(NSString *)path completion:(void (^)(BOOL ok))completion;

/// 本地状态快照（running/port/address/error），同步返回。
- (NSDictionary *)statusSnapshot;

/// 面板状态（credit_today + overview），后台线程请求，1.5 秒超时，回调在主线程。
/// 结果：@{@"credit_today": id, @"overview": id, @"error": NSString*}（error 仅失败时有）。
/// 注意：面板接口要 Bearer 鉴权（api_key）；没有独立的 /panel/api/pool 路由，
/// 池计数与每账号状态在 /panel/api/overview 里。
- (void)GETJSON:(NSString *)path completion:(void (^)(id json, NSString *errorMessage))completion;
- (void)POSTJSON:(NSString *)path body:(id)body completion:(void (^)(id json, NSString *errorMessage))completion;

@end

NS_ASSUME_NONNULL_END
