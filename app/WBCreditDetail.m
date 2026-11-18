// WBCreditDetail.m — 今日积分详情（居中玻璃卡片弹窗）。
//
// 不再是 pageSheet：OverFullScreen + 淡入淡出，内容卡片居中悬浮在遮罩上，
// 卡片本身是一层玻璃（UIGlassEffect），点遮罩关闭，点卡片内部不关闭。
// 玻璃上不叠任何不透明底色，否则模糊会被挡死（深色下尤其明显）。
#import "WBCreditDetail.h"
#import "WBGlass.h"

static NSString *WBThousand(id v) {
    double d = [v respondsToSelector:@selector(doubleValue)] ? [v doubleValue] : 0;
    NSNumberFormatter *f = [[NSNumberFormatter alloc] init];
    f.numberStyle = NSNumberFormatterDecimalStyle;
    f.maximumFractionDigits = 0;
    return [f stringFromNumber:@(d)] ?: @"0";
}

static NSString *WBSigned(id v) {
    double d = [v respondsToSelector:@selector(doubleValue)] ? [v doubleValue] : 0;
    return [NSString stringWithFormat:@"%@%@", d >= 0 ? @"+" : @"−", WBThousand(@(fabs(d)))];
}

@interface WBCreditDetail ()
@property (nonatomic, strong) NSDictionary *data;
@end

static NSString *BWCompact(id v) {
    double n = [v respondsToSelector:@selector(doubleValue)] ? [v doubleValue] : 0;
    if (n >= 1000000) return [NSString stringWithFormat:@"%.1fM", n / 1000000.0];
    if (n >= 1000) return [NSString stringWithFormat:@"%.1fK", n / 1000.0];
    return [NSString stringWithFormat:@"%.0f", n];
}

@implementation WBCreditDetail

+ (instancetype)detailWithData:(NSDictionary *)data {
    WBCreditDetail *c = [[WBCreditDetail alloc] initWithNibName:nil bundle:nil];
    c->_data = [data copy];
    // 居中卡片：全屏覆盖 + 淡入淡出，绝不用底部滑上来的 sheet 形态。
    // 在这里设，任何 presenter 弹起的都是同一张居中卡片。
    c.modalPresentationStyle = UIModalPresentationOverFullScreen;
    c.modalTransitionStyle = UIModalTransitionStyleCrossDissolve;
    return c;
}

// 单元格：小标签在上、数值在下，透明底（卡片自身是玻璃，不再叠层）。
- (UIView *)metricCell:(NSString *)title value:(NSString *)value tint:(UIColor *)tint {
    UILabel *t = [[UILabel alloc] init];
    t.text = title;
    t.font = [UIFont preferredFontForTextStyle:UIFontTextStyleCaption1];
    t.textColor = [UIColor secondaryLabelColor];
    t.textAlignment = NSTextAlignmentCenter;

    UILabel *v = [[UILabel alloc] init];
    v.text = value;
    v.font = [UIFont monospacedDigitSystemFontOfSize:22 weight:UIFontWeightSemibold];
    v.textColor = tint ?: [UIColor labelColor];
    v.textAlignment = NSTextAlignmentCenter;
    v.adjustsFontSizeToFitWidth = YES;
    v.minimumScaleFactor = 0.6;

    UIStackView *s = [[UIStackView alloc] initWithArrangedSubviews:@[t, v]];
    s.axis = UILayoutConstraintAxisVertical;
    s.spacing = 4;
    s.alignment = UIStackViewAlignmentFill;
    return s;
}

- (UIView *)row:(NSArray<UIView *> *)cells {
    UIStackView *s = [[UIStackView alloc] initWithArrangedSubviews:cells];
    s.axis = UILayoutConstraintAxisHorizontal;
    s.distribution = UIStackViewDistributionFillEqually;
    s.alignment = UIStackViewAlignmentTop;
    s.spacing = 8;
    return s;
}

// 上游账单拉失败时不要显示伪造的 0，统一显示破折号。
- (NSString *)usageText:(id)err ok:(NSString *)ok {
    if (![err isKindOfClass:[NSString class]] || [(NSString *)err length] == 0) return ok ?: @"—";
    return @"—";
}

- (NSString *)checkinText {
    NSDictionary *d = self.data ?: @{};
    NSString *usageErr = [d[@"usage_err"] isKindOfClass:[NSString class]] ? d[@"usage_err"] : @"";
    id signedN = d[@"checkin_signed"], totalN = d[@"checkin_total"];
    if (!signedN || !totalN) return @"—";
    // 跨零点：23:5x 签完，Go 按开始那天记账，跨日后 signed 归零但积分已到账。
    // 有签到积分就是今天签过的证据，按全签显示，不报「缺 N」。
    if ([signedN integerValue] == 0 && [d[@"checkin_today"] integerValue] > 0) {
        return [NSString stringWithFormat:@"%@/%@", WBThousand(totalN), WBThousand(totalN)];
    }
    NSString *txt = [NSString stringWithFormat:@"%@/%@", WBThousand(signedN), WBThousand(totalN)];
    NSArray *missing = [d[@"checkin_missing"] isKindOfClass:[NSArray class]] ? d[@"checkin_missing"] : nil;
    if (missing.count) return [NSString stringWithFormat:@"%@ 缺 %lu", txt, (unsigned long)missing.count];
    return txt;
}

// Tokens 行：标签左对齐，数值与其它卡片一致的 17pt semibold 右对齐，
// 两者垂直居中（alignment = Center，不用 FirstBaseline——字号不同时基线对齐会偏移）。
- (UIView *)tokenBlock {
    NSDictionary *d = self.data ?: @{};
    UILabel *t = [[UILabel alloc] init];
    t.text = @"今日 Tokens";
    t.font = [UIFont preferredFontForTextStyle:UIFontTextStyleCaption1];
    t.textColor = [UIColor secondaryLabelColor];
    t.textAlignment = NSTextAlignmentLeft;

    UILabel *v = [[UILabel alloc] init];
    v.text = WBThousand(d[@"today_tokens"]);
    v.font = [UIFont monospacedDigitSystemFontOfSize:20 weight:UIFontWeightSemibold];
    v.textColor = [UIColor labelColor];
    v.textAlignment = NSTextAlignmentRight;
    v.adjustsFontSizeToFitWidth = YES;
    v.minimumScaleFactor = 0.5;

    UIStackView *s = [[UIStackView alloc] initWithArrangedSubviews:@[t, v]];
    s.axis = UILayoutConstraintAxisHorizontal;
    s.alignment = UIStackViewAlignmentCenter;
    s.spacing = 12;
    [t setContentHuggingPriority:UILayoutPriorityRequired forAxis:UILayoutConstraintAxisHorizontal];
    return s;
}

// 玻璃胶囊关闭按钮：高 44、圆角 23、撑满内容区；按下整颗胶囊变淡 0.6。
- (UIView *)closeButton {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    [b setTitle:@"关闭" forState:UIControlStateNormal];
    b.titleLabel.font = [UIFont systemFontOfSize:17 weight:UIFontWeightSemibold];
    [b setTitleColor:[UIColor labelColor] forState:UIControlStateNormal];
    b.backgroundColor = UIColor.clearColor;
    [b addTarget:self action:@selector(close:) forControlEvents:UIControlEventTouchUpInside];
    [b addTarget:self action:@selector(closePressDown:) forControlEvents:UIControlEventTouchDown];
    [b addTarget:self action:@selector(closePressUp:) forControlEvents:UIControlEventTouchUpInside | UIControlEventTouchUpOutside | UIControlEventTouchCancel];

    UIView *wrap = [[UIView alloc] init];
    wrap.translatesAutoresizingMaskIntoConstraints = NO;
    b.translatesAutoresizingMaskIntoConstraints = NO;
    [wrap addSubview:b];
    [NSLayoutConstraint activateConstraints:@[
        [b.leadingAnchor constraintEqualToAnchor:wrap.leadingAnchor],
        [b.trailingAnchor constraintEqualToAnchor:wrap.trailingAnchor],
        [b.topAnchor constraintEqualToAnchor:wrap.topAnchor],
        [b.bottomAnchor constraintEqualToAnchor:wrap.bottomAnchor],
        [wrap.heightAnchor constraintEqualToConstant:44],
    ]];
    WBApplyGlassContainerPopup(wrap, 23, 0);
    return wrap;
}

- (void)closePressDown:(UIButton *)sender {
    sender.superview.alpha = 0.6;
}

- (void)closePressUp:(UIButton *)sender {
    sender.superview.alpha = 1.0;
}

- (void)close:(id)sender {
    [self dismissViewControllerAnimated:YES completion:nil];
}

// 数据条：一块独立玻璃（圆角 16，内边距 14/12），玻璃上不叠任何色块。
// v9：弹窗背景是主背景色（浅灰 RGB(232,232,240) / 深色纯黑，alpha 0.50），
// 走 WBApplyGlassContainerPopup；辉光/阴影/描边和主界面卡片完全一样。
// 三条数据条和弹窗卡片、关闭按钮一致。
- (UIView *)cardWithContent:(UIView *)content {
    UIView *wrap = [[UIView alloc] init];
    content.translatesAutoresizingMaskIntoConstraints = NO;
    [wrap addSubview:content];
    [NSLayoutConstraint activateConstraints:@[
        [content.leadingAnchor constraintEqualToAnchor:wrap.leadingAnchor constant:14],
        [content.trailingAnchor constraintEqualToAnchor:wrap.trailingAnchor constant:-14],
        [content.topAnchor constraintEqualToAnchor:wrap.topAnchor constant:12],
        [content.bottomAnchor constraintEqualToAnchor:wrap.bottomAnchor constant:-12],
    ]];
    WBApplyGlassContainerPopup(wrap, 16, 0);
    return wrap;
}

- (void)viewDidLoad {
    [super viewDidLoad];
    // 透明底：遮罩 + 玻璃卡片自己就是背景，绝不能再盖一层不透明底色
    //（那会把模糊挡死，深色下尤其明显）。
    self.view.backgroundColor = [UIColor clearColor];

    // 全屏遮罩：黑 + 动态 alpha（浅色 0.2 / 深色 0.35），点遮罩关闭。
    // 卡片后面是主界面本身（透出来看）：遮罩压太黑，玻璃就糊不出层次。
    // 浅色 0.35 → 0.2，深色 0.5 → 0.35（同降 0.15，深色仍比浅色多一点遮挡）。
    UIView *dim = [[UIView alloc] init];
    dim.translatesAutoresizingMaskIntoConstraints = NO;
    dim.backgroundColor = [UIColor colorWithDynamicProvider:^UIColor * _Nonnull(UITraitCollection * _Nonnull trait) {
        CGFloat a = (trait.userInterfaceStyle == UIUserInterfaceStyleDark) ? 0.35 : 0.2;
        return [[UIColor blackColor] colorWithAlphaComponent:a];
    }];
    [dim addGestureRecognizer:[[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(close:)]];
    [self.view addSubview:dim];
    [NSLayoutConstraint activateConstraints:@[
        [dim.leadingAnchor constraintEqualToAnchor:self.view.leadingAnchor],
        [dim.trailingAnchor constraintEqualToAnchor:self.view.trailingAnchor],
        [dim.topAnchor constraintEqualToAnchor:self.view.topAnchor],
        [dim.bottomAnchor constraintEqualToAnchor:self.view.bottomAnchor],
    ]];

    // 居中卡片容器：自身一层玻璃（WBApplyGlassContainerPopup，圆角 28），
    // v9：背景是主背景色（浅灰 RGB(232,232,240) / 深色纯黑，alpha 0.50），
    // 辉光/阴影/描边和主界面卡片完全一样，和数据条、关闭按钮一致。
    // 宽 = 屏宽 - 48，高由内容自适应（UIStackView intrinsic），上限 70% 屏高。
    // 卡片是普通 UIView（userInteractionEnabled 默认 YES），点内部不透到遮罩。
    UIView *card = [[UIView alloc] init];
    card.translatesAutoresizingMaskIntoConstraints = NO;
    card.layer.cornerRadius = 28;
    card.layer.cornerCurve = (CALayerCornerCurve)@"continuous";
    card.clipsToBounds = YES;
    WBApplyGlassContainerPopup(card, 28, 0);
    [self.view addSubview:card];

    UILabel *title = [[UILabel alloc] init];
    title.text = @"今日";
    title.font = [UIFont preferredFontForTextStyle:UIFontTextStyleTitle3];
    title.textAlignment = NSTextAlignmentCenter;

    UILabel *sub = [[UILabel alloc] init];
    NSDictionary *d = self.data ?: @{};
    NSString *updated = [d[@"updated"] isKindOfClass:[NSString class]] ? d[@"updated"] : @"—";
    NSString *ck = [self checkinText];
    sub.text = [ck length] ? [NSString stringWithFormat:@"%@ · 更新于 %@", ck, updated]
                           : [NSString stringWithFormat:@"更新于 %@", updated];
    sub.font = [UIFont preferredFontForTextStyle:UIFontTextStyleCaption1];
    sub.textColor = [UIColor secondaryLabelColor];
    sub.textAlignment = NSTextAlignmentCenter;

    // 标题 + 更新时间一组，间距 4。
    UIStackView *head = [[UIStackView alloc] initWithArrangedSubviews:@[title, sub]];
    head.axis = UILayoutConstraintAxisVertical;
    head.spacing = 4;
    head.alignment = UIStackViewAlignmentFill;

    UIStackView *root = [[UIStackView alloc] initWithArrangedSubviews:@[
        head,
        [self cardWithContent:[self row:@[
            [self metricCell:@"总计" value:WBThousand(d[@"points"]) tint:nil],
            [self metricCell:@"今日获得"
                       value:[@"+" stringByAppendingString:WBThousand(d[@"checkin_today"])]
                        tint:[UIColor systemGreenColor]],
        ]]],
        [self cardWithContent:[self row:@[
            [self metricCell:@"净变化" value:WBSigned(d[@"net_change"]) tint:nil],
            [self metricCell:@"今日请求" value:WBThousand(d[@"today_requests"]) tint:nil],
            [self metricCell:@"今日消耗"
                       value:[@"−" stringByAppendingString:WBThousand(d[@"used_today"])]
                        tint:[UIColor systemRedColor]],
        ]]],
        // 今日 Tokens 独立一行（体积大，和请求挤一行会截断）。
        [self cardWithContent:[self tokenBlock]],
    ]];
    root.axis = UILayoutConstraintAxisVertical;
    root.spacing = 10;  // 条与条之间 10pt
    root.translatesAutoresizingMaskIntoConstraints = NO;
    [card addSubview:root];

    [NSLayoutConstraint activateConstraints:@[
        // 卡片：水平居中 + 垂直居中到安全区中心，宽 = 屏宽 - 48，高 ≤ 屏高 70%。
        [card.centerXAnchor constraintEqualToAnchor:self.view.safeAreaLayoutGuide.centerXAnchor],
        [card.centerYAnchor constraintEqualToAnchor:self.view.safeAreaLayoutGuide.centerYAnchor],
        [card.widthAnchor constraintEqualToAnchor:self.view.widthAnchor constant:-48],
        [card.heightAnchor constraintLessThanOrEqualToAnchor:self.view.heightAnchor multiplier:0.7],
        // 内容在卡片内留 20pt 边距。
        [root.leadingAnchor constraintEqualToAnchor:card.leadingAnchor constant:20],
        [root.trailingAnchor constraintEqualToAnchor:card.trailingAnchor constant:-20],
        [root.topAnchor constraintEqualToAnchor:card.topAnchor constant:20],
        [root.bottomAnchor constraintEqualToAnchor:card.bottomAnchor constant:-20],
    ]];
}

@end
