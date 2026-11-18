#import "WBRunCoordinator.h"
#import "WBRunPolicy.h"
#import "WBRunNoticePolicy.h"
#import "WBServer.h"
#import "WBAudioKeepAlive.h"
#import "WBLog.h"

@interface WBRunCoordinator () { WBRunPolicy _policy; WBRunNoticeState _notice; }
@property(nonatomic) BOOL begun;
@property(nonatomic, readwrite, copy) NSString *statusMessage;
@property(nonatomic, strong) NSTimer *monitor;
@end
@implementation WBRunCoordinator
+ (instancetype)shared {
    static WBRunCoordinator *s;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ s = [WBRunCoordinator new]; });
    return s;
}
- (BOOL)targetRunning { return _policy.desired; }
- (BOOL)busy { return _policy.busy; }
- (BOOL)ready { return _policy.ready && WBServer.sharedServer.isRunning; }
- (uint64_t)generation { return _policy.generation; }
- (void)beginWithAutoStart:(BOOL)allowAutoStart {
    NSAssert(NSThread.isMainThread, @"main queue required");
    if (self.begun) return;
    self.begun = YES;
    __weak typeof(self) ws = self;
    self.monitor = [NSTimer timerWithTimeInterval:1 repeats:YES block:^(NSTimer *t) { [ws reconcile]; }];
    [NSRunLoop.mainRunLoop addTimer:self.monitor forMode:NSRunLoopCommonModes];
    WBRunRequest(&_policy, allowAutoStart && WBServer.sharedServer.autoStart);
    [WBServer.sharedServer setRunIntent:_policy.desired];
    // Cold launch observes the saved audio preference; it never overwrites it.
    if (_policy.desired) [WBAudioKeepAlive.sharedKeepAlive startIfEnabled];
    else [WBAudioKeepAlive.sharedKeepAlive stopForKernel];
    [self reconcile];
    [self notify];
}
- (void)notify {
    [NSNotificationCenter.defaultCenter postNotificationName:@"WB2GatewayRefreshStatus" object:nil];
}
- (void)requestRunning:(BOOL)running {
    NSAssert(NSThread.isMainThread, @"main queue required");
    WBRunRequest(&_policy, running);
    self.statusMessage = nil;
    WBRunNoticeReset(&_notice);
    [WBServer.sharedServer setRunIntent:running];
    // Apply audio intent now, not from the completion of a possibly obsolete start.
    if (running) [WBAudioKeepAlive.sharedKeepAlive setEnabled:YES];
    else [WBAudioKeepAlive.sharedKeepAlive stopForKernel];
    [self notify];
    [self reconcile];
}
- (void)recoverOnForeground {
    NSAssert(NSThread.isMainThread, @"main queue required");
    if (_policy.desired) [WBAudioKeepAlive.sharedKeepAlive recoverOnForeground];
    [self reconcile];
    [self notify];
}
- (void)enteredBackground {
    NSAssert(NSThread.isMainThread, @"main queue required");
    if (_policy.desired) [WBAudioKeepAlive.sharedKeepAlive startIfEnabled];
    [self reconcile];
}
- (void)requestAudioRecovery {
    NSAssert(NSThread.isMainThread, @"main queue required");
    if (_policy.desired) [WBAudioKeepAlive.sharedKeepAlive setEnabled:YES];
}
- (void)reconcile {
    NSAssert(NSThread.isMainThread, @"main queue required");
    WBServer *srv = WBServer.sharedServer;
    int state = (int)srv.state;
    uint64_t runtime = WBG_RuntimeGeneration();
    if (!_policy.busy && _policy.desired && state == WBServerStateRunning)
        WBRunNoticeObserveRunning(&_notice, runtime);
    // Capture synchronously on main, before WBRunNext/startAsync can enqueue
    // WBG_Start (which clears LastError). Only the coordinator issues Start.
    if (WBRunNoticeMayCaptureRetirement(&_notice, &_policy, state, runtime)) {
        NSString *message = [srv captureRetirementErrorForGeneration:runtime];
        if (WBRunNoticeRetirement(&_notice, &_policy, state, runtime, message.length > 0) != WBRunNoticeNone) {
            NSString *detail = [NSString stringWithFormat:@"运行代 %llu 自动退出；运行或尾数据保存有错误：%@",
                                (unsigned long long)runtime, message];
            self.statusMessage = self.statusMessage.length ? [self.statusMessage stringByAppendingFormat:@"\n%@", detail] : detail;
            [self notify];
        }
    }
    WBRunAction action = WBRunNext(&_policy, state, NSProcessInfo.processInfo.systemUptime);
    if (action == WBRunNone) return;
    if (action == WBRunProbe) {
        uint64_t token = _policy.probe;
        [srv probeReady:^(BOOL ready) {
            BOOL wasRestart = self->_policy.restart;
            if (!WBRunProbeFinished(&self->_policy, token, ready, NSProcessInfo.processInfo.systemUptime)) return;
            if (!wasRestart && self->_policy.restart) [WBLog logMessage:@"内核：连续三次 readyz 失败，受控重建"];
            [self notify];
            if (self->_policy.restart) [self reconcile];
        }];
        return;
    }
    uint64_t token = _policy.operation;
    if (action == WBRunStop) _notice.managedStop = true;
    void (^finish)(BOOL, NSString *) = ^(BOOL ok, NSString *message) {
        WBRunNoticeKind notice = WBRunNoticeAccept(&self->_notice, &self->_policy, token, action, ok, message.length > 0);
        if (!WBRunFinish(&self->_policy, token, action, ok, NSProcessInfo.processInfo.systemUptime)) return;
        // Retain the first failure until a new explicit intent. Automatic success
        // cannot erase a failure that occurred while the status view was hidden.
        if (notice != WBRunNoticeNone) {
            NSString *prefix = notice == WBRunNoticeStartFailed ? @"本次运行曾启动失败" :
                (notice == WBRunNoticeStoppedWithError ? @"本次停止已完成；运行或尾数据保存有错误" : @"本次停止曾未完成");
            NSString *detail = [NSString stringWithFormat:@"%@：%@", prefix, message.length ? message : @"请稍后重试"];
            self.statusMessage = self.statusMessage.length ? [self.statusMessage stringByAppendingFormat:@"\n%@", detail] : detail;
        }
        if (!ok) [WBLog logMessage:@"内核：转换未完成，按真实状态继续轮询/退避"];
        [self notify];
        [self reconcile];
    };
    if (action == WBRunStart) [srv startAsync:^(BOOL ok, NSString *message, uint64_t runtimeGeneration) {
        WBRunNoticeObserveStart(&self->_notice, &self->_policy, token, runtimeGeneration);
        finish(ok, message);
    }];
    else [srv stopAsync:^(BOOL joined, NSString *message) { finish(joined, message); }];
}
@end
