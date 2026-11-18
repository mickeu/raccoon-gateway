// WBGlass.h — 玻璃工具（UIKit 版）。
//
// 做法照抄已验证好看的那套（ReaderApp / Minis 同款思路）：
//   系统材质 .ultraThinMaterial（UIVisualEffectView）
// + 一条 0.8pt 的白色渐变细描边（上亮下暗，浅深两色各自取值）
// + 悬浮件（按钮/弹窗）再叠一层很软的投影
// 不再用 UIGlassEffect，也不再手绘"高光色块"——那两层叠上去只会把卡片糊成一块板。
#import <UIKit/UIKit.h>

/// 一层玻璃视图（UIVisualEffectView 子类）：材质 + 渐变细描边 + 圆角裁剪。
/// 描边颜色按 trait 重取，深色/浅色各一套。
@interface WBGlassEffectView : UIVisualEffectView
- (instancetype)initWithCornerRadius:(CGFloat)radius;
/// 悬浮件（按钮、弹窗卡片）传 YES：玻璃外挂一层软投影，从背景里浮起来。
- (instancetype)initWithCornerRadius:(CGFloat)radius floating:(BOOL)floating;
@end

/// 一层玻璃（自带圆角裁剪与细描边）。返回的视图 userInteractionEnabled = NO。
UIView *WBGlassView(CGFloat cornerRadius);

/// 弹窗卡片玻璃：和 WBGlassView 同款，但带悬浮投影。
UIView *WBGlassViewPopup(CGFloat cornerRadius);

/// 分区卡片玻璃（v15）：一个分区一块，Regular 玻璃、圆角 18、四角都圆。
/// 由 WBStatusViewController 持有，插在 tableView 最下层（cell 下面），
/// frame 取该分区所有行的并集；行本身透明，只透出这一块玻璃。
/// 不要每行各铺一块——每块玻璃自己画一圈边缘，1pt 重叠也融不掉，
/// 三行会读成三张卡片贴在一起（v15 之前网关卡的样子）。
UIView *WBSectionGlassView(void);
/// 给分区玻璃上 tint（保活用：运行绿 / 停止红，alpha 0.32，和药丸同色系）。
/// glass 不是 UIVisualEffectView 时什么都不做。
void WBSectionGlassTint(UIView *glass, UIColor *tint);

/// 给 cell 挂分隔线（v15：只剩分隔线，玻璃改由分区统一铺）。
/// 分隔线画在 contentView 上、玻璃之上；leading 锚到文字左沿、
/// trailing 离卡右沿 16pt、末行隐藏。
void WBApplySectionCard(UITableViewCell *cell, BOOL showDivider);

/// 行首系统图标：28x28pt 彩色圆角方块（圆角约 6pt）+ 居中白色 SF Symbol。
/// 做法照设置页：方块填 tileColor，符号白色、pointSize 约 18、weight semibold。
/// 用 main screen scale 渲染，真机清晰。systemName 为 nil/空串或 tileColor 为 nil 返回 nil。
UIImage *WBSectionRowIcon(NSString *systemName, UIColor *tileColor);

/// 给任意容器铺玻璃（内部约束到四条边）。
void WBApplyGlassContainer(UIView *host, CGFloat cornerRadius, CGFloat inset);

/// 给弹窗容器铺玻璃（带悬浮投影）。
void WBApplyGlassContainerPopup(UIView *host, CGFloat cornerRadius, CGFloat inset);

/// 按钮玻璃：Clear + interactive + 按压缩放。
void WBApplyGlassInteractive(UIView *host, CGFloat cornerRadius, CGFloat inset);
/// Clear 玻璃（弹窗里的眼睛按钮、次按钮）。
void WBApplyGlassContainerClear(UIView *host, CGFloat cornerRadius, CGFloat inset, UIColor *tint);
/// 弹窗卡片软投影（只给弹窗卡用）。
void WBApplyPopupCardShadow(UIView *card);

/// 值行对齐：自定义小箭头，不占值标签布局空间。
void WBApplyValueRowAccessory(UITableViewCell *cell, BOOL showChevron);

/// 窗口背景色：深色纯黑，浅色浅灰 RGB(232,232,240)。
UIColor *WBBackgroundColor(void);

/// 给表格铺背景（清掉 v3 残留的 backgroundView）。
void WBApplyBackground(UITableView *tableView);
