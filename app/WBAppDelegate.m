// WBAppDelegate.m — 启动顺序：开日志交 fd → 设 rootViewController →
// 音频 delegate → 立即启动网关 → 刷新状态。
// 后台：申请后台任务 + 启动静音音频保活；回前台刷新状态；退出时停网关。
#import "WBAppDelegate.h"
#import "WBLog.h"
#import "WBServer.h"
#import "WBRunCoordinator.h"
#import "WBAudioKeepAlive.h"
#import "WBStatusViewController.h"
#import "WBClaimRunner.h"

@interface WBAppDelegate ()
@property (nonatomic, assign) UIBackgroundTaskIdentifier bgTask;
@end

// 上次是不是干净退出：进程被系统回收 / 崩溃时走不到 willTerminate，
// 这个标记是事后判断「被杀」还是「正常关闭」的唯一线索。
static NSString *const kWBDirtyExitKey = @"wb.launch.dirty";
static NSString *const kWBDirtyExitAtKey = @"wb.launch.dirtyAt";

@implementation WBAppDelegate

- (BOOL)application:(UIApplication *)application didFinishLaunchingWithOptions:(NSDictionary *)launchOptions {
    self.bgTask = UIBackgroundTaskInvalid;
    // 0. 先判上次退出方式，再把自己标成 dirty。
    NSUserDefaults *ud = [NSUserDefaults standardUserDefaults];
    if ([ud boolForKey:kWBDirtyExitKey]) {
        NSDate *at = [ud objectForKey:kWBDirtyExitAtKey];
        NSTimeInterval ago = at ? -[at timeIntervalSinceNow] : 0;
        NSInteger n = [ud integerForKey:@"wb.launch.dirtyCount"] + 1;
        [ud setInteger:n forKey:@"wb.launch.dirtyCount"];
        [WBLog logFormat:@"上次未干净退出（崩溃或被系统回收），距本次启动 %.0f 秒，连续第 %ld 次",
                      ago, (long)n];
        NSDate *lastAlive = [ud objectForKey:@"wb.alive.last"];
        if (lastAlive) {
            [WBLog logFormat:@"上次保活最后一次心跳在 %.0f 秒前（含死后空窗）",
                          -[lastAlive timeIntervalSinceNow]];
        }
    } else {
        [ud setInteger:0 forKey:@"wb.launch.dirtyCount"];
    }
    [ud setBool:YES forKey:kWBDirtyExitKey];
    [ud setObject:[NSDate date] forKey:kWBDirtyExitAtKey];
    [ud synchronize];
    // 1. 开日志（fd 交给 Go；WBLog 内部 lazy open，这里先暖一下）。
    [WBLog logMessage:@"WB2Gateway 启动"];
    // 2. 根视图。
    self.window = [[UIWindow alloc] initWithFrame:[UIScreen mainScreen].bounds];
    WBStatusViewController *vc = [[WBStatusViewController alloc] init];
    self.window.rootViewController = vc;
    [self.window makeKeyAndVisible];
    // All cold/URL/user/foreground intents share one persistent coordinator.
    // A launch URL stop must win before any cold auto-start is queued.
    NSURL *launchURL = launchOptions[UIApplicationLaunchOptionsURLKey];
    NSString *scheme = launchURL.scheme.lowercaseString;
    BOOL launchStop = ([scheme isEqualToString:@"raccoongw"] || [scheme isEqualToString:@"wbgateway"]) &&
                      [launchURL.host.lowercaseString isEqualToString:@"stop"];
    [[WBRunCoordinator shared] beginWithAutoStart:!launchStop];
    // 5. 刷新状态（VC 在 viewDidAppear 里也会刷新一次）。
    [vc refreshStatus];
    // 需要验证码的每日积分领取交给 WebView 跑。
    [WBClaimRunner start];
    return YES;
}

- (void)applicationDidEnterBackground:(UIApplication *)application {
    // 后台任务 + 静音音频保活，让网关进程不被挂起。
    if (self.bgTask == UIBackgroundTaskInvalid) {
        __weak typeof(self) weakSelf = self;
        self.bgTask = [application beginBackgroundTaskWithName:@"WB2Gateway" expirationHandler:^{
            __strong typeof(weakSelf) strongSelf = weakSelf;
            if (!strongSelf) return;
            if (strongSelf.bgTask != UIBackgroundTaskInvalid) [application endBackgroundTask:strongSelf.bgTask];
            strongSelf.bgTask = UIBackgroundTaskInvalid;
        }];
    }
    [[WBRunCoordinator shared] enteredBackground];
    [WBLog logMessage:@"进入后台：按当前启停意图协调保活"];
}

- (void)applicationWillEnterForeground:(UIApplication *)application {
    if (self.bgTask != UIBackgroundTaskInvalid) {
        [application endBackgroundTask:self.bgTask];
        self.bgTask = UIBackgroundTaskInvalid;
    }
    [[WBRunCoordinator shared] recoverOnForeground];
    // 回前台刷新状态（VC 也监听了该通知，双保险）。
    [[NSNotificationCenter defaultCenter] postNotificationName:@"WB2GatewayRefreshStatus" object:nil];
}

- (void)applicationWillTerminate:(UIApplication *)application {
    // Termination cannot promise asynchronous Go drain; request stop without blocking UIKit.
    [[WBRunCoordinator shared] requestRunning:NO];
    // 正常退出：清掉 dirty 标记，下次启动才不会误判成「被系统回收」。
    NSUserDefaults *ud = [NSUserDefaults standardUserDefaults];
    [ud setBool:NO forKey:kWBDirtyExitKey];
    [ud synchronize];
}

- (void)applicationDidReceiveMemoryWarning:(UIApplication *)application {
    // 内存警告是被 Jetsam 回收前的最后窗口：先清能清的大块，别白等。
    [WBLog logMessage:@"收到内存警告，清理缓存"];
    [[NSURLCache sharedURLCache] removeAllCachedResponses];
}

// URL scheme：raccoongw://start | raccoongw://stop | raccoongw://status
- (BOOL)application:(UIApplication *)app openURL:(NSURL *)url options:(NSDictionary<UIApplicationOpenURLOptionsKey, id> *)options {
    NSString *sch = [url scheme];
    // 同时接受旧 scheme，方便沿用 workbuddy 时代的启动脚本
    if (![sch isEqualToString:@"raccoongw"] && ![sch isEqualToString:@"wbgateway"]) return NO;
    NSString *action = url.host.lowercaseString;
    if ([action isEqualToString:@"start"]) {
        [[WBRunCoordinator shared] requestRunning:YES];
    } else if ([action isEqualToString:@"stop"]) {
        [[WBRunCoordinator shared] requestRunning:NO];
    } else if ([action isEqualToString:@"status"]) {
        // 状态已在界面上；这里只刷新。
    } else {
        return NO;
    }
    [[NSNotificationCenter defaultCenter] postNotificationName:@"WB2GatewayRefreshStatus" object:nil];
    return YES;
}

@end
