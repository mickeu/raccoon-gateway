// WBGlass.m — 原生液态玻璃（iOS 26 UIGlassEffect），不叠加任何自绘效果。
//
// 和 wb2（SwiftUI .glassEffect(.regular, in: .rect(cornerRadius:))）一一对应：
//   SwiftUI .glassEffect(style)        →  UIVisualEffectView + UIGlassEffect
//   SwiftUI .interactive()             →  effect.interactive = YES
//   SwiftUI in: .rect(cornerRadius: r) →  view.cornerConfiguration（原生圆角）
// 不画描边、不画高光、不加投影、不改背景色——这些系统自己会做。

#import "WBGlass.h"
#import <UIKit/UIGlassEffect.h>
#import <UIKit/UICornerConfiguration.h>
#import <QuartzCore/QuartzCore.h>

#pragma mark - 原生玻璃视图

static UIVisualEffectView *WBGlassMake(UICornerConfiguration *corners, NSInteger style, BOOL interactive) {
    UIGlassEffect *effect = [UIGlassEffect effectWithStyle:(UIGlassEffectStyle)style];
    effect.interactive = interactive;
    UIVisualEffectView *v = [[UIVisualEffectView alloc] initWithEffect:effect];
    v.translatesAutoresizingMaskIntoConstraints = NO;
    v.userInteractionEnabled = interactive;
    v.cornerConfiguration = corners;
    return v;
}

static UICornerConfiguration *WBCorners(CGFloat radius) {
    return [UICornerConfiguration configurationWithUniformRadius:[UICornerRadius fixedRadius:radius]];
}

static UICornerConfiguration *WBCornersTop(CGFloat radius) {
    return [UICornerConfiguration configurationWithTopLeftRadius:[UICornerRadius fixedRadius:radius]
                                                 topRightRadius:[UICornerRadius fixedRadius:radius]
                                               bottomLeftRadius:[UICornerRadius fixedRadius:0]
                                              bottomRightRadius:[UICornerRadius fixedRadius:0]];
}

static UICornerConfiguration *WBCornersBottom(CGFloat radius) {
    return [UICornerConfiguration configurationWithTopLeftRadius:[UICornerRadius fixedRadius:0]
                                                 topRightRadius:[UICornerRadius fixedRadius:0]
                                               bottomLeftRadius:[UICornerRadius fixedRadius:radius]
                                              bottomRightRadius:[UICornerRadius fixedRadius:radius]];
}

static UICornerConfiguration *WBCornersNone(void) {
    return WBCorners(0);
}

UIView *WBGlassView(CGFloat cornerRadius) {
    return WBGlassMake(WBCorners(cornerRadius), UIGlassEffectStyleRegular, NO);
}

UIView *WBGlassViewPopup(CGFloat cornerRadius) {
    return WBGlassMake(WBCorners(cornerRadius), UIGlassEffectStyleRegular, NO);
}

UIColor *WBBackgroundColor(void) {
    return [UIColor colorWithDynamicProvider:^UIColor * _Nonnull(UITraitCollection * _Nonnull trait) {
        if (trait.userInterfaceStyle == UIUserInterfaceStyleDark) return [UIColor blackColor];
        return [UIColor colorWithRed:232/255.0 green:232/255.0 blue:240/255.0 alpha:1.0];
    }];
}

void WBApplyBackground(UITableView *tableView) {
    if (!tableView) return;
    tableView.backgroundView = nil;
    tableView.backgroundColor = WBBackgroundColor();
}

#pragma mark - 容器铺玻璃

static void WBApplyGlassInternal(UIView *host, UICornerConfiguration *corners, CGFloat inset,
                                 NSInteger style, BOOL interactive) {
    if (!host) return;
    for (UIView *sub in host.subviews) {
        if ([sub isKindOfClass:[UIVisualEffectView class]]) return;   // 一个宿主只挂一层
    }
    UIView *glass = WBGlassMake(corners, style, interactive);
    if ([host isKindOfClass:[UIControl class]]) {
        // 药丸本身是按钮：玻璃层只负责画，别把点击吞掉
        glass.userInteractionEnabled = NO;
    }
    [host insertSubview:glass atIndex:0];
    [NSLayoutConstraint activateConstraints:@[
        [glass.leadingAnchor constraintEqualToAnchor:host.leadingAnchor constant:inset],
        [glass.trailingAnchor constraintEqualToAnchor:host.trailingAnchor constant:-inset],
        [glass.topAnchor constraintEqualToAnchor:host.topAnchor constant:inset],
        [glass.bottomAnchor constraintEqualToAnchor:host.bottomAnchor constant:-inset],
    ]];
    host.backgroundColor = UIColor.clearColor;
}

void WBApplyGlassContainer(UIView *host, CGFloat cornerRadius, CGFloat inset) {
    WBApplyGlassInternal(host, WBCorners(cornerRadius), inset, UIGlassEffectStyleRegular, NO);
}

void WBApplyGlassContainerPopup(UIView *host, CGFloat cornerRadius, CGFloat inset) {
    WBApplyGlassInternal(host, WBCorners(cornerRadius), inset, UIGlassEffectStyleRegular, NO);
}

void WBApplyGlassContainerClear(UIView *host, CGFloat cornerRadius, CGFloat inset, UIColor *tint) {
    if (!host) return;
    for (UIView *sub in host.subviews) {
        if ([sub isKindOfClass:[UIVisualEffectView class]]) return;
    }
    UIGlassEffect *effect = [UIGlassEffect effectWithStyle:UIGlassEffectStyleClear];
    effect.interactive = YES;
    if (tint) effect.tintColor = tint;
    UIVisualEffectView *glass = [[UIVisualEffectView alloc] initWithEffect:effect];
    glass.translatesAutoresizingMaskIntoConstraints = NO;
    glass.userInteractionEnabled = YES;
    glass.cornerConfiguration = WBCorners(cornerRadius);
    [host insertSubview:glass atIndex:0];
    [NSLayoutConstraint activateConstraints:@[
        [glass.leadingAnchor constraintEqualToAnchor:host.leadingAnchor constant:inset],
        [glass.trailingAnchor constraintEqualToAnchor:host.trailingAnchor constant:-inset],
        [glass.topAnchor constraintEqualToAnchor:host.topAnchor constant:inset],
        [glass.bottomAnchor constraintEqualToAnchor:host.bottomAnchor constant:-inset],
    ]];
    host.backgroundColor = UIColor.clearColor;
}

void WBApplyGlassInteractive(UIView *host, CGFloat cornerRadius, CGFloat inset) {
    WBApplyGlassInternal(host, WBCorners(cornerRadius), inset, UIGlassEffectStyleClear, YES);
}

void WBApplyPopupCardShadow(UIView *card) {
    // 原生玻璃自带层次，这里什么都不做（保留函数签名给调用方）。
    (void)card;
}

// 分区卡片玻璃（v15）：一个分区只一块，四角都圆（圆角 18）。
// layer 圆角，不设 cornerConfiguration——cornerConfiguration 会让玻璃
// 沿着自身形状画一圈可见边缘；layer 圆角只裁剪形状，不画这圈边缘。
UIView *WBSectionGlassView(void) {
    UIGlassEffect *effect = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
    UIVisualEffectView *glass = [[UIVisualEffectView alloc] initWithEffect:effect];
    glass.translatesAutoresizingMaskIntoConstraints = NO;
    glass.userInteractionEnabled = NO;
    glass.clipsToBounds = YES;
    glass.layer.cornerRadius = 18;
    glass.layer.cornerCurve = (CALayerCornerCurve)@"continuous";
    return glass;
}

void WBSectionGlassTint(UIView *glass, UIColor *tint) {
    if (![glass isKindOfClass:[UIVisualEffectView class]]) return;
    // 着色只走原生 UIGlassEffect.tintColor，与药丸保持同一视觉语言。
    UIGlassEffect *ge = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
    ge.tintColor = tint ? [tint colorWithAlphaComponent:0.32] : nil;
    ((UIVisualEffectView *)glass).effect = ge;
}

#pragma mark - 分区卡片

static const NSInteger kWBSectionDividerTag = 9002;

UIImage *WBSectionRowIcon(NSString *systemName, UIColor *tileColor) {
    if (!systemName.length || !tileColor) return nil;
    UIImage *symbol = [UIImage systemImageNamed:systemName];
    if (!symbol) return nil;
    // v16 自适应深色图标（手机系统设置的做法）：浅色是彩色方块 + 白色符号，
    // 深色是暗底方块 + 彩色符号。按当前外观渲染（C 函数，拿主屏的 trait）。
    BOOL dark = [UIScreen mainScreen].traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark;
    // 符号 pointSize 约 18、weight semibold。
    UIImageSymbolConfiguration *config =
        [UIImageSymbolConfiguration configurationWithPointSize:18 weight:UIImageSymbolWeightSemibold];
    symbol = [symbol imageWithConfiguration:config];
    // 浅色符号白色；深色符号填 tileColor（accent 色本身是动态色，深色下系统会给更亮的版本）。
    UIColor *symbolColor = dark ? tileColor : [UIColor whiteColor];
    symbol = [symbol imageWithTintColor:symbolColor renderingMode:UIImageRenderingModeAlwaysOriginal];
    CGSize size = CGSizeMake(28, 28);
    UIGraphicsImageRendererFormat *format = [[UIGraphicsImageRendererFormat alloc] init];
    format.scale = UIScreen.mainScreen.scale;
    format.opaque = NO;
    UIGraphicsImageRenderer *renderer = [[UIGraphicsImageRenderer alloc] initWithSize:size format:format];
    return [renderer imageWithActions:^(UIGraphicsImageRendererContext *ctx) {
        // 圆角方块（圆角约 6pt）：浅色填 tileColor；深色填暗灰（白 0.14，接近设置页实测的
        // 28,28,30、但在咱们深色玻璃卡上能看出来是块方块）。
        UIBezierPath *path = [UIBezierPath bezierPathWithRoundedRect:CGRectMake(0, 0, size.width, size.height)
                                                        cornerRadius:6];
        UIColor *tile = dark ? [UIColor colorWithWhite:0.14 alpha:1.0] : tileColor;
        [tile setFill];
        [path fill];
        // 符号居中。
        CGSize symbolSize = symbol.size;
        CGRect symbolRect = CGRectMake((size.width - symbolSize.width) / 2.0,
                                       (size.height - symbolSize.height) / 2.0,
                                       symbolSize.width, symbolSize.height);
        [symbol drawInRect:symbolRect];
    }];
}

void WBApplySectionCard(UITableViewCell *cell, BOOL showDivider) {
    if (!cell) return;
    cell.backgroundView = nil;
    cell.selectedBackgroundView = nil;
    cell.backgroundColor = UIColor.clearColor;
    cell.contentView.backgroundColor = UIColor.clearColor;

    // v15：玻璃不再每行一块。一个分区只一块（WBSectionGlassView），由
    // WBStatusViewController 插在 tableView 最下层（cell 下面），行本身
    // 透明，只透出那块玻璃。这里只剩分隔线。
    // （v15 之前每行 contentView 各挂一块玻璃，每块自己画一圈边缘，
    //  1pt 重叠融不掉，网关卡三行读成三张独立圆角卡片贴在一起。）
    // 分隔线：显式画在 contentView 上、玻璃之上，玻璃模糊不到它。
    // 两端缩进（实测用户发的三张原生图：设置通用页浅色/深色、Minis 服务商页深色）：
    // 左端锚到文字左沿（cell.textLabel.leadingAnchor），跟着图标走——
    // 有图标时文字顶到图标右边、分隔线左端也跟过去（约 52pt，和设置页一样）；
    // 没图标时文字在 16pt，分隔线左端也在 16pt。v14 之前是固定 leading +16，
    // 加图标后文字右移，固定值就对不上了，所以改成锚到文字。
    // 右端离卡片右沿 16pt（v12 写成贴边是错的——三张图里分隔线右端都在卡片
    // 右沿内 16pt 处停住，不是贴边）。末行隐藏。
    UIView *divider = [cell.contentView viewWithTag:kWBSectionDividerTag];
    if (!divider) {
        divider = [[UIView alloc] init];
        divider.tag = kWBSectionDividerTag;
        divider.translatesAutoresizingMaskIntoConstraints = NO;
        divider.userInteractionEnabled = NO;
        // 浅色下系统 separator 叠在玻璃上实际只到 ~226，太淡；深色下同样偏暗。两档都固定灰阶。
        divider.backgroundColor = [UIColor colorWithDynamicProvider:^UIColor *(UITraitCollection *tc) {
            if (tc.userInterfaceStyle == UIUserInterfaceStyleDark) return [UIColor colorWithWhite:0.42 alpha:1.0];
            return [UIColor colorWithWhite:0.72 alpha:1.0];
        }];
        [cell.contentView addSubview:divider];
        [NSLayoutConstraint activateConstraints:@[
            [divider.leadingAnchor constraintEqualToAnchor:cell.textLabel.leadingAnchor],
            [divider.trailingAnchor constraintEqualToAnchor:cell.contentView.trailingAnchor constant:-16],
            [divider.bottomAnchor constraintEqualToAnchor:cell.contentView.bottomAnchor],
            [divider.heightAnchor constraintEqualToConstant:1.0 / UIScreen.mainScreen.scale],
        ]];
    }
    divider.hidden = !showDivider;
}

#pragma mark - 值行箭头

static const NSInteger kWBValueChevronTag = 9003;

void WBApplyValueRowAccessory(UITableViewCell *cell, BOOL showChevron) {
    // 主界面统一不要右侧箭头，保留函数签名免得改所有调用点。
    if (!cell) return;
    cell.accessoryType = UITableViewCellAccessoryNone;
    UIView *old = [cell.contentView viewWithTag:kWBValueChevronTag];
    if (old) old.hidden = YES;
}
