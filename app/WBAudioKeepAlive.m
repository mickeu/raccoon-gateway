#import "WBAudioKeepAlive.h"
#import "WBLog.h"
#import "WBAudioRecoveryPolicy.h"
#import <AVFoundation/AVFoundation.h>

static NSString *const kEnabledKey = @"wb.keepalive.enabled";
static dispatch_queue_t AudioQueue(void) {
    static dispatch_queue_t q;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ q = dispatch_queue_create("raccoon.audio", DISPATCH_QUEUE_SERIAL); });
    return q;
}

@interface WBAudioKeepAlive () { WBAudioRecoveryPolicy _policy; WBAudioRenderPolicy _render; }
// All mutable state and all AVAudio calls belong exclusively to AudioQueue.
@property(nonatomic, strong) AVAudioEngine *engine;
@property(nonatomic, strong) AVAudioPlayerNode *player;
@property(nonatomic, strong) AVAudioPCMBuffer *buffer;
@property(nonatomic) dispatch_source_t monitor;
@property(nonatomic) uint64_t routeSerial;
@property(nonatomic) BOOL categoryConfigured;
@property(nonatomic) NSTimeInterval heartbeatAt;
// Immutable/atomic snapshots are the only values read outside AudioQueue.
@property(atomic) BOOL enabledSnapshot;
@property(atomic) BOOL runningSnapshot;
@property(atomic, strong) NSDate *startedAt;
@end

@implementation WBAudioKeepAlive
+ (instancetype)sharedKeepAlive {
    static WBAudioKeepAlive *s;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ s = [WBAudioKeepAlive new]; });
    return s;
}
- (instancetype)init {
    if ((self = [super init])) {
        NSNumber *v = [[NSUserDefaults standardUserDefaults] objectForKey:kEnabledKey];
        _enabledSnapshot = v ? v.boolValue : YES;
        NSNotificationCenter *nc = NSNotificationCenter.defaultCenter;
        [nc addObserver:self selector:@selector(interruption:) name:AVAudioSessionInterruptionNotification object:nil];
        [nc addObserver:self selector:@selector(route:) name:AVAudioSessionRouteChangeNotification object:nil];
        [nc addObserver:self selector:@selector(reset:) name:AVAudioSessionMediaServicesWereResetNotification object:nil];
        [nc addObserver:self selector:@selector(lost:) name:AVAudioSessionMediaServicesWereLostNotification object:nil];
        [nc addObserver:self selector:@selector(configuration:) name:AVAudioEngineConfigurationChangeNotification object:nil];
        dispatch_async(AudioQueue(), ^{
            self.monitor = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, AudioQueue());
            dispatch_source_set_timer(self.monitor, dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC), NSEC_PER_SEC, NSEC_PER_SEC / 5);
            __weak typeof(self) ws = self;
            dispatch_source_set_event_handler(self.monitor, ^{ [ws checkHealth]; });
            dispatch_resume(self.monitor);
        });
    }
    return self;
}
- (BOOL)isEnabled { return self.enabledSnapshot; }
- (BOOL)isRunning { return self.runningSnapshot; }
- (NSTimeInterval)runningSeconds {
    NSDate *start = self.startedAt;
    return self.runningSnapshot && start ? MAX(0, -start.timeIntervalSinceNow) : 0;
}
- (void)setEnabled:(BOOL)enabled {
    dispatch_async(AudioQueue(), ^{
        [[NSUserDefaults standardUserDefaults] setBool:enabled forKey:kEnabledKey];
        self.enabledSnapshot = enabled;
        [self applyDesired:enabled explicitRequest:enabled];
        if (enabled) [self requestRecovery:@"用户显式恢复"];
    });
}
- (void)start { [self startIfEnabled]; }
- (void)startIfEnabled {
    dispatch_async(AudioQueue(), ^{
        if (self.enabledSnapshot) [self applyDesired:YES explicitRequest:NO];
    });
}
- (void)recoverOnForeground {
    dispatch_async(AudioQueue(), ^{
        if (!self.enabledSnapshot) return;
        [self requestRecovery:@"前台受控恢复"];
    });
}
- (void)requestRecovery:(NSString *)reason {
    // A newly started engine has not yet produced the second sample needed by
    // runningSnapshot. Do not tear it down while waiting for that confirmation.
    BOOL engineRunning = NO, playerPlaying = NO;
    @try {
        engineRunning = self.engine.isRunning;
        playerPlaying = self.player.isPlaying;
    } @catch (__unused NSException *e) {}
    if (WBRecoveryRequest(&_policy, engineRunning, playerPlaying)) [self fault:reason];
}
- (void)stop { [self stopForKernel]; }
- (void)stopForKernel {
    dispatch_async(AudioQueue(), ^{
        self.enabledSnapshot = NO; // session-only stop, preference survives cold launch
        [self applyDesired:NO explicitRequest:NO];
    });
}
- (void)applyDesired:(BOOL)desired explicitRequest:(BOOL)explicitRequest {
    if (!WBRecoverySetDesired(&_policy, desired, explicitRequest)) return;
    [self discardEngine];
    if (desired) {
        if (!WBRecoveryBlocked(&self->_policy)) [self attemptStart];
    } else {
        @try {
            [[AVAudioSession sharedInstance] setActive:NO withOptions:AVAudioSessionSetActiveOptionNotifyOthersOnDeactivation error:NULL];
        } @catch (__unused NSException *e) {}
        [WBLog logMessage:@"保活：用户意图停止"];
    }
}
- (void)discardEngine {
    WBRecoveryResetHealth(&_policy);
    self.runningSnapshot = NO;
    self.startedAt = nil;
    @try { [self.player stop]; } @catch (__unused NSException *e) {}
    @try { [self.engine stop]; } @catch (__unused NSException *e) {}
    self.player = nil;
    self.engine = nil;
    self.buffer = nil;
    WBRenderReset(&_render, NSProcessInfo.processInfo.systemUptime);
}
- (void)attemptStart {
    if (!WBRecoveryMayStart(&_policy)) return;
    BOOL ok = NO;
    @try {
        AVAudioSession *session = AVAudioSession.sharedInstance;
        NSError *err = nil;
        if (!self.categoryConfigured) {
            self.categoryConfigured = [session setCategory:AVAudioSessionCategoryPlayback
                withOptions:AVAudioSessionCategoryOptionMixWithOthers error:&err];
        }
        if (self.categoryConfigured && [session setActive:YES error:&err]) {
            AVAudioFormat *fmt = [[AVAudioFormat alloc] initStandardFormatWithSampleRate:session.sampleRate channels:1];
            if (fmt) {
                self.engine = [AVAudioEngine new];
                self.player = [AVAudioPlayerNode new];
                [self.engine attachNode:self.player];
                [self.engine connect:self.player to:self.engine.mainMixerNode format:fmt];
                self.buffer = [[AVAudioPCMBuffer alloc] initWithPCMFormat:fmt frameCapacity:8192];
                if (self.buffer && self.buffer.floatChannelData) {
                    self.buffer.frameLength = 8192;
                    memset(self.buffer.floatChannelData[0], 0, 8192 * sizeof(float));
                    // Native looping avoids callback starvation and stale completion re-enqueue.
                    [self.player scheduleBuffer:self.buffer atTime:nil options:AVAudioPlayerNodeBufferLoops completionHandler:nil];
                    if ([self.engine startAndReturnError:&err]) {
                        [self.player play];
                        ok = self.engine.isRunning && self.player.isPlaying;
                    }
                }
            }
        }
    } @catch (__unused NSException *e) { ok = NO; }
    if (!ok) { [self fault:@"启动/排缓冲失败"]; return; }
    WBRecoveryActivated(&self->_policy);
    WBRenderReset(&_render, NSProcessInfo.processInfo.systemUptime);
    // Publish running only after actual render sample progress has been observed.
    [WBLog logMessage:@"保活：引擎启动，等待播放进度"];
}
- (void)fault:(NSString *)reason {
    WBRecoveryFault(&_policy);
    [self discardEngine];
    [self retry:reason];
}
- (void)retry:(NSString *)reason {
    NSTimeInterval delay = WBRecoveryScheduleRetry(&_policy);
    if (delay == 0) return;
    uint64_t generation = _policy.generation;
    [WBLog logFormat:@"保活：%@，%.1fs 后恢复", reason, delay];
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(delay * NSEC_PER_SEC)), AudioQueue(), ^{
        if (!WBRecoveryConsumeRetry(&self->_policy, generation)) return;
        [self attemptStart];
    });
}
- (void)checkHealth {
    if (!WBRecoveryMayStart(&_policy) || _policy.retryPending) return;
    @try {
        if (!self.engine.isRunning || !self.player.isPlaying) { [self fault:@"引擎已停"]; return; }
        AVAudioTime *render = self.player.lastRenderTime;
        AVAudioTime *time = render ? [self.player playerTimeForNodeTime:render] : nil;
        NSTimeInterval now = NSProcessInfo.processInfo.systemUptime;
        int result = WBRenderObserve(&_render, now, time.isSampleTimeValid, time.sampleTime);
        if (result < 0) { [self fault:@"播放进度停滞"]; return; }
        if (result > 0) {
            if (!self.runningSnapshot) {
                self.startedAt = NSDate.date;
                self.runningSnapshot = YES;
                [WBLog logMessage:@"保活：播放进度确认，已恢复运行"];
            }
            if (WBRecoveryProgress(&_policy, now, YES)) _policy.failures = 0;
            if (now - self.heartbeatAt >= 60) {
                self.heartbeatAt = now;
                [NSUserDefaults.standardUserDefaults setObject:NSDate.date forKey:@"wb.alive.last"];
            }
        } else {
            // A frozen or invalid sample cannot keep a stale green UI snapshot alive.
            self.runningSnapshot = NO;
            self.startedAt = nil;
            WBRecoveryProgress(&_policy, now, NO);
        }
    } @catch (__unused NSException *e) { [self fault:@"健康检查异常"]; }
}
- (void)interruption:(NSNotification *)note {
    NSNumber *type = note.userInfo[AVAudioSessionInterruptionTypeKey];
    if (!type) return;
    BOOL began = type.unsignedIntegerValue == AVAudioSessionInterruptionTypeBegan;
    BOOL mayResume = [note.userInfo[AVAudioSessionInterruptionOptionKey] unsignedIntegerValue] & AVAudioSessionInterruptionOptionShouldResume;
    dispatch_async(AudioQueue(), ^{
        // Ended without ShouldResume retains the gate; explicit/foreground can authorize later.
        WBRecoveryInterruption(&self->_policy, began || !mayResume);
        [self fault:began ? @"中断开始" : @"中断结束"];
    });
}
- (void)route:(NSNotification *)note {
    NSUInteger reason = [note.userInfo[AVAudioSessionRouteChangeReasonKey] unsignedIntegerValue];
    if (reason == AVAudioSessionRouteChangeReasonCategoryChange) return;
    dispatch_async(AudioQueue(), ^{
        uint64_t serial = ++self.routeSerial;
        uint64_t generation = self->_policy.generation;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC), AudioQueue(), ^{
            if (!WBRecoveryDelayedIsCurrent(&self->_policy, generation, serial, self.routeSerial)) return;
            [self checkHealth];
        });
    });
}
- (void)configuration:(NSNotification *)note {
    dispatch_async(AudioQueue(), ^{
        // Old-engine notifications may arrive after a rebuild; never tear down its successor.
        if (note.object != self.engine) return;
        if (!WBRecoveryMayStart(&self->_policy) || self->_policy.retryPending) return;
        // Configuration notifications can be emitted by our own graph setup.
        // Inspect real state/progress instead of unconditionally rebuilding again.
        [self checkHealth];
    });
}
- (void)lost:(NSNotification *)note {
    dispatch_async(AudioQueue(), ^{
        self.categoryConfigured = NO;
        WBRecoveryMediaLost(&self->_policy);
        [self fault:@"媒体服务丢失"];
    });
}
- (void)reset:(NSNotification *)note {
    dispatch_async(AudioQueue(), ^{
        self.categoryConfigured = NO;
        WBRecoveryMediaReset(&self->_policy);
        [self fault:@"媒体服务重置"];
    });
}
- (void)dealloc {
    [NSNotificationCenter.defaultCenter removeObserver:self];
    if (_monitor) dispatch_source_cancel(_monitor);
}
@end
