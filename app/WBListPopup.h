// WBListPopup.h — 通用列表弹窗（帐号池 / 模型共用）。
//
// 和今日积分弹窗完全同一套外观：OverFullScreen + 淡入淡出、全屏遮罩（浅 0.2 / 深 0.35）、
// 居中玻璃卡片（圆角 28，WBApplyGlassContainerPopup）、玻璃胶囊按钮。
// 内容区可滚动（上限 70% 屏高），所以号再多也不会撑破卡片。
#import <UIKit/UIKit.h>

typedef NS_ENUM(NSInteger, WBListPopupMode) {
    WBListPopupModeRows = 0,  // 每项一行：标签左、明细右（模型 + 倍率）
    WBListPopupModeGrid = 1,  // 每行三个等宽格子（帐号号码）
    WBListPopupModeLogs = 2,  // 每项一条多行文本：窄屏自动折行，不缩字不截断（日志）
};

@interface WBListPopup : UIViewController

// items: @{@"text": 主文本, @"detail": 右侧明细（可空）, @"tint": UIColor（可空）}
+ (instancetype)popupWithTitle:(NSString *)title
                       caption:(NSString *)caption
                         items:(NSArray<NSDictionary *> *)items
                          mode:(WBListPopupMode)mode
                    actionText:(NSString *)actionText
                        onItem:(void (^)(NSInteger index))onItem
                      onAction:(void (^)(void))onAction;

// 弹窗开着时更新标题下的说明和条目（5 秒轮询刷新用），不用重建弹窗。
- (void)reloadWithCaption:(NSString *)caption items:(NSArray<NSDictionary *> *)items;

// 先关掉当前弹窗，再执行 block（在弹窗里点「添加账号」时用）。
- (void)dismissThen:(void (^)(void))block;
@end
