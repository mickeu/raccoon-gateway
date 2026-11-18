// WBAudioKeepAlive.h — 串行静音音频保活。
// Playback + MixWithOthers，实际 session 采样率、单声道 8192 帧原生循环。
// 每秒检查实际 render sample，连续前进后才发布运行；失败指数退避至 30 秒。
// iOS 仍可挂起/终止进程，此机制不能承诺系统级永久后台运行。
#import <Foundation/Foundation.h>

NS_ASSUME_NONNULL_BEGIN

@interface WBAudioKeepAlive : NSObject

+ (instancetype)sharedKeepAlive;

/// 启动保活（异步投递；仅用户/前台/协调器意图可授权恢复）。
- (void)start;
/// 停止保活（幂等）。
- (void)stop;
/// 是否正在播放静音音频。
- (BOOL)isRunning;
/// 本次运行时长（秒）；未运行返回 0。用来判断中途有没有被系统停过。
- (NSTimeInterval)runningSeconds;

/// 用户意图（持久化）：YES = 期望保活常开，默认 YES。
/// 必须和运行态分开：以前按 isRunning 判方向，任何一次回后台、任何一次起内核
/// 都会把保活无条件拉起，用户点了停止立刻又活过来，看起来像「点了停不掉」。
- (BOOL)isEnabled;
/// 用户点击切换：持久化意图并立即启停。
- (void)setEnabled:(BOOL)enabled;
/// 只按已保存的意图启动（App 启动 / 回后台时用），不改变意图。
- (void)startIfEnabled;
/// 内核停止时跟着停：本次运行内不再自动拉起，但不写默认值（下次启动照旧）。
- (void)stopForKernel;

/// 前台受控恢复；不更改停止意图，也不绕过已有退避。
- (void)recoverOnForeground;

@end

NS_ASSUME_NONNULL_END
