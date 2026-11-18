// WBStatusViewController.h — 极简主界面：大 Logo + 三个药丸
//（网关启停 / 静音保活 / 打开网页面板）。其余信息都在网页面板里。
#import <UIKit/UIKit.h>

NS_ASSUME_NONNULL_BEGIN

@interface WBStatusViewController : UIViewController

/// 刷新药丸状态（回前台时调用）。
- (void)refreshStatus;

@end

NS_ASSUME_NONNULL_END
