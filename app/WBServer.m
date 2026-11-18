// WBServer.m — Go 网关桥接（见 WBServer.h）。
//
// 注意 WBG_LastError 的所有权：Go 侧每次新分配，调用方拷走后必须 WBG_Free。
#import "WBServer.h"
#import "WBLog.h"
#import <CoreFoundation/CoreFoundation.h>
#import "libwbgateway.h"
#include <stdlib.h>
#include <time.h>
#include <arpa/inet.h>
#include <resolv.h>

const NSInteger WBServerDefaultPort = 17867;

// 面板请求超时（秒）。
static const NSTimeInterval kPanelTimeout = 1.5;

@interface WBServer ()
/// 本次启动成功的时刻（stop 时清空）。
@property (atomic, strong) NSDate *startedAt;
@property (atomic, copy) NSString *nativeError;
@property (atomic) BOOL desiredRunning;
@end

@implementation WBServer

+ (instancetype)sharedServer {
    static WBServer *s;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ s = [[WBServer alloc] init]; });
    return s;
}

+ (NSString *)configDir {
    NSArray<NSString *> *dirs = NSSearchPathForDirectoriesInDomains(NSApplicationSupportDirectory, NSUserDomainMask, YES);
    return [dirs.firstObject stringByAppendingPathComponent:@"raccoon"];
}

+ (NSString *)configPath {
    return [[self configDir] stringByAppendingPathComponent:@"config.json"];
}

// 准备配置目录与文件：建目录、排除 iCloud 备份、首次从 bundle 复制示例配置。
+ (BOOL)prepareConfig:(NSError **)outErr {
    NSFileManager *fm = [NSFileManager defaultManager];
    NSString *dir = [self configDir];
    if (![fm fileExistsAtPath:dir]) {
        if (![fm createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:outErr]) {
            return NO;
        }
    }
    NSURL *dirURL = [NSURL fileURLWithPath:dir];
    // 状态与配置不进 iCloud 备份。
    [dirURL setResourceValue:@YES forKey:NSURLIsExcludedFromBackupKey error:nil];
    NSString *cfg = [self configPath];
    if (![fm fileExistsAtPath:cfg]) {
        NSString *example = [[NSBundle mainBundle] pathForResource:@"config.example" ofType:@"json"];
        if (example && [fm fileExistsAtPath:example]) {
            if (![fm copyItemAtPath:example toPath:cfg error:outErr]) return NO;
            [WBLog logMessage:@"首次启动：已从 bundle 复制 config.example.json"];
        } else {
            if (outErr) {
                *outErr = [NSError errorWithDomain:@"WBServer" code:1
                                          userInfo:@{NSLocalizedDescriptionKey: @"bundle 里没有 config.example.json"}];
            }
            return NO;
        }
    }
    return YES;
}

// The coordinator is the only lifecycle caller; blocking Go calls run here.
static dispatch_queue_t WBServerControlQueue(void) {
    static dispatch_queue_t q;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        q = dispatch_queue_create("com.mickeu.wbgw.control", DISPATCH_QUEUE_SERIAL);
    });
    return q;
}

- (WBServerState)state {
    return (WBServerState)WBG_State();
}

- (BOOL)isRunning {
    return [self state] == WBServerStateRunning && WBG_Port() != 0;
}

- (void)setRunIntent:(BOOL)running { self.desiredRunning = running; }

- (BOOL)startOnControlQueue {
    if (!self.desiredRunning) return NO;
    self.nativeError = nil;
    if ([self isRunning]) return YES;
    NSError *err = nil;
    if (![[self class] prepareConfig:&err]) {
        [WBLog logFormat:@"启动失败：准备配置出错 %@", err.localizedDescription ?: @"?"];
        self.lastStartCode = 0;
        self.nativeError = err.localizedDescription ?: @"配置准备失败";
        return NO;
    }
    NSString *cfg = [[self class] configPath];
    wb_log_attach();
    // 时区由 Go 侧 main.go 的 init() 钉死成北京时间（bjLoc），这里不要再按系统时区覆盖：
    // 小浣熊的签到/账单口径一律按 +08，跟设备所在时区无关。
    NSInteger port = WBServerDefaultPort;
    if (!self.desiredRunning) return NO;
    int rc = WBG_Start((char *)cfg.UTF8String, (int)port);
    self.lastStartCode = rc;
    if (rc != 1 || [self state] != WBServerStateRunning) {
        [WBLog logFormat:@"启动未完成 rc=%d %@", rc, [self lastError] ?: @"内核未运行"];
        return NO;
    }
    self.startedAt = [NSDate date];
    [WBLog logFormat:@"内核已监听，等待 readyz 验证，端口 %ld", (long)WBG_Port()];
    return YES;
}

- (void)startAsync:(void (^)(BOOL, NSString *, uint64_t))completion {
    dispatch_async(WBServerControlQueue(), ^{
        uint64_t before = WBG_RuntimeGeneration();
        BOOL ok = [self startOnControlQueue];
        uint64_t runtimeGeneration = WBG_RuntimeGeneration();
        if (!ok && runtimeGeneration == before) runtimeGeneration = 0;
        NSString *message = ok ? nil : ([self lastError] ?: @"内核启动失败");
        dispatch_async(dispatch_get_main_queue(), ^{ if (completion) completion(ok, message, runtimeGeneration); });
    });
}
- (void)stopAsync:(void (^)(BOOL joined, NSString *message))completion {
    dispatch_async(WBServerControlQueue(), ^{
        WBG_Stop();
        // Read the retained Go error on this same serial operation, before any
        // new Start clears it. Native preparation errors are not close errors.
        NSString *message = [self goLastError];
        BOOL joined = [self state] == WBServerStateStopped;
        if (joined) self.startedAt = nil;
        [WBLog logMessage:joined ? (message.length ? @"内核已停止，存在运行/收尾错误" : @"内核已停止并收尾") : @"内核仍在收尾"];
        dispatch_async(dispatch_get_main_queue(), ^{ if (completion) completion(joined, message); });
    });
}

// 就绪探测走异步 NSURLSession：绝不在主线程等待 HTTP。
- (void)probeReady:(void (^)(BOOL))completion {
    NSInteger port = WBG_Port();
    if (port <= 0 || [self state] != WBServerStateRunning) {
        // 回调统一回主线程，调用方不用再考虑自己跑在哪个队列上。
        dispatch_async(dispatch_get_main_queue(), ^{ if (completion) completion(NO); });
        return;
    }
    NSURL *url = [NSURL URLWithString:[NSString stringWithFormat:@"http://127.0.0.1:%ld/readyz", (long)port]];
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url];
    req.timeoutInterval = 1.2;
    req.cachePolicy = NSURLRequestReloadIgnoringLocalAndRemoteCacheData;
    NSURLSessionConfiguration *conf = NSURLSessionConfiguration.ephemeralSessionConfiguration;
    conf.timeoutIntervalForRequest = 1.2;
    conf.timeoutIntervalForResource = 2.0;
    conf.URLCache = nil;
    NSURLSession *session = [NSURLSession sessionWithConfiguration:conf];
    [[session dataTaskWithRequest:req
               completionHandler:^(NSData *d, NSURLResponse *r, NSError *e) {
        [session finishTasksAndInvalidate];
        id json = d.length ? [NSJSONSerialization JSONObjectWithData:d options:0 error:NULL] : nil;
        BOOL valid = [json isKindOfClass:NSDictionary.class] &&
                     [json[@"service"] isKindOfClass:NSString.class] &&
                     [json[@"service"] isEqualToString:@"raccoon-gateway"] &&
                     [json[@"ready"] isKindOfClass:NSNumber.class] && [json[@"ready"] boolValue] &&
                     [json[@"port"] isKindOfClass:NSNumber.class] && [json[@"port"] integerValue] == port;
        BOOL ready = !e && [r isKindOfClass:NSHTTPURLResponse.class] && [(NSHTTPURLResponse *)r statusCode] == 200 && valid;
        dispatch_async(dispatch_get_main_queue(), ^{
            if (completion) completion(ready && self.state == WBServerStateRunning && self.port == port);
        });
    }] resume];
}
- (NSTimeInterval)runningSeconds {
    if (![self isRunning]) return 0;
    // 以 Go 侧进程启动时间为准：App 冷启自启不经过 -start，本地计时会一直是 0。
    NSTimeInterval up = (NSTimeInterval)WBG_Uptime();
    if (up > 0) return up;
    if (self.startedAt) return -[self.startedAt timeIntervalSinceNow];
    return 0;
}

- (NSInteger)port {
    return (NSInteger)WBG_Port();
}

- (nullable NSString *)lastError {
    if (self.nativeError.length) return self.nativeError;
    return [self goLastError];
}

- (nullable NSString *)goLastError {
    const char *c = WBG_LastError();
    if (!c) return nil;
    // Go 侧每次新分配，所有权移交调用方：拷走再 free，否则每次都漏一块。
    NSString *msg = *c ? [NSString stringWithUTF8String:c] : nil;
    WBG_Free((char *)c);
    return msg;
}

- (nullable NSString *)captureRetirementErrorForGeneration:(uint64_t)generation {
    if (generation == 0 || WBG_State() != WBServerStateStopped || WBG_RuntimeGeneration() != generation) return nil;
    return [self goLastError];
}

- (NSString *)baseURLString {
    NSInteger p = [self port];
    if (p == 0) p = WBServerDefaultPort;
    return [NSString stringWithFormat:@"http://127.0.0.1:%ld/v1", (long)p];
}

- (NSString *)apiKey {
    // 缓存：面板每次请求都会取它，而它只在这里用到；配置改动很少。
    // 缓存键带上文件 mtime，配置被 applyConfigPatch 重写后自动失效。
    static NSString *cachedKey;
    static NSTimeInterval cachedMtime;
    NSString *path = [[self class] configPath];
    NSDictionary *attrs = [[NSFileManager defaultManager] attributesOfItemAtPath:path error:nil];
    NSTimeInterval mtime = [attrs[NSFileModificationDate] timeIntervalSince1970];
    if (cachedKey && mtime == cachedMtime) return cachedKey;
    NSData *data = [NSData dataWithContentsOfFile:path];
    id json = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
    NSString *key = [json isKindOfClass:[NSDictionary class]] ? json[@"api_key"] : nil;
    cachedKey = [key isKindOfClass:[NSString class]] ? key : @"";
    cachedMtime = mtime;
    return cachedKey;
}

// 合并写 config.json：先读原文件再覆盖指定键，避免把其他字段冲掉。
- (BOOL)applyConfigPatch:(NSDictionary *)patch {
    if (![patch isKindOfClass:[NSDictionary class]] || patch.count == 0) return NO;
    NSString *path = [[self class] configPath];
    NSData *data = [NSData dataWithContentsOfFile:path];
    id json = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
    if (![json isKindOfClass:NSDictionary.class]) {
        [WBLog logMessage:@"配置未读取为有效对象，拒绝覆盖"];
        return NO;
    }
    NSMutableDictionary *cfg = [json mutableCopy];
    [cfg addEntriesFromDictionary:patch];
    NSError *err = nil;
    NSData *out = [NSJSONSerialization dataWithJSONObject:cfg
                                                 options:NSJSONWritingPrettyPrinted | NSJSONWritingSortedKeys
                                                   error:&err];
    if (!out) {
        [WBLog logMessage:[NSString stringWithFormat:@"配置写入失败：%@", err.localizedDescription]];
        return NO;
    }
    // 原子替换，避免写一半被 Go 侧读到残缺配置。
    if (![out writeToFile:path options:NSDataWritingAtomic error:&err]) {
        [WBLog logMessage:[NSString stringWithFormat:@"配置写入失败：%@", err.localizedDescription]];
        return NO;
    }
    return YES;
}

// 冷启动是否自动启动网关：config.json 的 auto_start；键不存在、不是布尔值、
// 配置读不到时都默认 YES（与 Go 侧 Config.AutoStartEnabled 同语义）。
- (BOOL)autoStart {
    NSData *data = [NSData dataWithContentsOfFile:[[self class] configPath]];
    if (!data) return YES;
    id json = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![json isKindOfClass:[NSDictionary class]]) return YES;
    id v = json[@"auto_start"];
    if (![v isKindOfClass:[NSNumber class]]) return YES;
    return [v boolValue];
}

- (NSDictionary *)statusSnapshot {
    return @{
        @"running": @([self isRunning]),
        @"port": @([self port]),
        @"address": [self baseURLString],
        @"error": [self lastError] ?: [NSNull null],
    };
}

- (void)postPanelPath:(NSString *)path completion:(void (^)(BOOL ok))completion {
    NSString *urlString = [NSString stringWithFormat:@"http://127.0.0.1:%ld%@", (long)[self port], path];
    NSURL *url = [NSURL URLWithString:urlString];
    if (!url) { if (completion) dispatch_async(dispatch_get_main_queue(), ^{ completion(NO); }); return; }
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url];
    req.HTTPMethod = @"POST";
    [req setValue:@"application/json" forHTTPHeaderField:@"Content-Type"];
    [req setHTTPBody:[@"{}" dataUsingEncoding:NSUTF8StringEncoding]];
    NSString *key = [self apiKey];
    if (key.length) [req setValue:[NSString stringWithFormat:@"Bearer %@", key] forHTTPHeaderField:@"Authorization"];
    NSURLSessionConfiguration *conf = [NSURLSessionConfiguration ephemeralSessionConfiguration];
    conf.timeoutIntervalForRequest = kPanelTimeout;
    // 一次性 session，用完必须 invalidate，否则 session 与它的 delegate 队列
    // 会一直留着（每次签到都新建一个 = 泄漏）。
    NSURLSession *session = [NSURLSession sessionWithConfiguration:conf];
    [[session dataTaskWithRequest:req completionHandler:^(NSData *data, NSURLResponse *response, NSError *error) {
        NSInteger code = [(NSHTTPURLResponse *)response statusCode];
        BOOL ok = (!error && code >= 200 && code < 300);
        [session finishTasksAndInvalidate];
        dispatch_async(dispatch_get_main_queue(), ^{ if (completion) completion(ok); });
    }] resume];
}

// 面板 JSON 请求：全异步。原来用 NSURLSession 信号量同步等待，而等待上限
// 与 timeoutIntervalForRequest 是同一个值，超时返回后回调仍会写已释放的
// __block 变量——堆破坏。这里改成纯回调，单次回调由 session 保证。
- (void)requestJSON:(NSString *)path
             method:(NSString *)method
               body:(id)body
         completion:(void (^)(id json, NSString *errorMessage))completion {
    void (^done)(id, NSString *) = ^(id json, NSString *msg) {
        dispatch_async(dispatch_get_main_queue(), ^{ if (completion) completion(json, msg); });
    };
    NSInteger port = [self port];
    if (port <= 0) { done(nil, @"网关未启动"); return; }
    NSURL *url = [NSURL URLWithString:[NSString stringWithFormat:@"http://127.0.0.1:%ld%@", (long)port, path]];
    if (!url) { done(nil, @"地址无效"); return; }

    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url];
    req.HTTPMethod = method;
    req.timeoutInterval = 15;
    if (body) {
        NSData *data = [NSJSONSerialization isValidJSONObject:body]
            ? [NSJSONSerialization dataWithJSONObject:body options:0 error:nil] : nil;
        if (!data) { done(nil, @"请求内容不是合法 JSON"); return; }
        req.HTTPBody = data;
        [req setValue:@"application/json" forHTTPHeaderField:@"Content-Type"];
    }
    // 面板接口要 Bearer 鉴权（api_key，见 panel.withAuth）。
    NSString *key = [self apiKey];
    if (key.length) [req setValue:[NSString stringWithFormat:@"Bearer %@", key] forHTTPHeaderField:@"Authorization"];

    [[[NSURLSession sharedSession] dataTaskWithRequest:req
                                    completionHandler:^(NSData *data, NSURLResponse *response, NSError *error) {
        if (error) { done(nil, error.localizedDescription); return; }
        NSInteger code = [(NSHTTPURLResponse *)response statusCode];
        id json = data.length ? [NSJSONSerialization JSONObjectWithData:data options:NSJSONReadingAllowFragments error:NULL] : nil;
        if (!json) { done(nil, [NSString stringWithFormat:@"响应无效（HTTP %ld）", (long)code]); return; }
        done(json, nil);
    }] resume];
}

- (void)GETJSON:(NSString *)path completion:(void (^)(id json, NSString *errorMessage))completion {
    [self requestJSON:path method:@"GET" body:nil completion:completion];
}

- (void)POSTJSON:(NSString *)path body:(id)body completion:(void (^)(id json, NSString *errorMessage))completion {
    [self requestJSON:path method:@"POST" body:(body ?: @{}) completion:completion];
}

@end
