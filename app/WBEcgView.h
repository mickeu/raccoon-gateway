#import <UIKit/UIKit.h>

// 心电图图标：波形自右向左滚动，R 尖峰扫过时有真实心电机的节奏感。
// SF Symbol 是静态的，做不出"一跳一跳"，所以这里自绘。
@interface WBEcgView : UIView

// YES 时波形持续滚动；NO 时静止在基线。颜色跟随 tintColor，深浅色自动适配。
@property (nonatomic, assign, getter=isAnimating) BOOL animating;

@end
