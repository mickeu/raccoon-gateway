// WBStatusCard.h — 「网关」标题右侧的滑动药丸：左滑停止、右滑启动，兼显示运行状态。
#import <UIKit/UIKit.h>

@interface WBStatusCard : UIView

// 运行中：绿底 + 时长；已停止：红底 + 右滑启动。
@property (nonatomic, assign) BOOL running;
// 运行时长文案（运行中才显示）。
@property (nonatomic, copy) NSString *uptimeText;
@property (nonatomic, copy) void (^onStart)(void);
@property (nonatomic, copy) void (^onStop)(void);

- (void)applyRunning:(BOOL)running uptime:(NSString *)uptime;
@end
