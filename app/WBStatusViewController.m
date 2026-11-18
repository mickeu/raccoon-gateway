// WBStatusViewController.m — 极简主界面：电源滑动药丸 + 大 Logo + 保活 / 面板两枚药丸。
//
// 为什么这样排：内核换成原版 wb2api 后功能全在 React 面板里，原生页只解决
// 三件必须离开网页才能做的事——启停网关、静音保活、进面板。
// 启停放最上面用滑动药丸（WBStatusCard，左滑停 / 右滑启）而不是点按：
// 停网关会断掉面板，误触代价太大，所以要滑。

#import "WBStatusViewController.h"
#import "WBEcgView.h"
#import "WBServer.h"
#import "WBRunCoordinator.h"
#import "WBAudioKeepAlive.h"
#import "WBGlass.h"
#import "WBLog.h"
#import "WBStatusCard.h"
#import "WBWebViewController.h"
#import "WBInputPopup.h"
#import "WBAccounts.h"

@interface WBStatusViewController ()
@property (nonatomic, strong) UIImageView *logoView;
@property (nonatomic, strong) UILabel *titleLabel;
@property (nonatomic, strong) UILabel *subtitleLabel;
@property (nonatomic, strong) WBStatusCard *powerPill;
@property (nonatomic, strong) UIButton *keepAlivePill;
@property (nonatomic, strong) UIButton *panelPill;
@property (nonatomic, strong) UIButton *accountPill;
@property (nonatomic, strong) NSTimer *tickTimer;
@property (nonatomic, strong) UITextView *runtimeMessageView;
@end


// 面板入口图标：2×2 圆角网格，四格同色，笔画宽度即格边宽。
// 不用 SF Symbol 是因为按钮走 UIGlassEffect 时 symbol 有时不渲染，自己画最稳。
static UIImage *WBPanelGlyph(CGFloat side, CGFloat gap, CGFloat lw) {
    UIGraphicsImageRendererFormat *f = [UIGraphicsImageRendererFormat defaultFormat];
    f.opaque = NO;
    UIGraphicsImageRenderer *r = [[UIGraphicsImageRenderer alloc] initWithSize:CGSizeMake(side, side) format:f];
    CGFloat cell = (side - gap) / 2.0;
    UIImage *img = [r imageWithActions:^(UIGraphicsImageRendererContext *ctx) {
        CGContextRef c = ctx.CGContext;
        CGContextSetFillColorWithColor(c, [UIColor blackColor].CGColor);
        CGFloat rad = cell * 0.30;
        for (int i = 0; i < 4; i++) {
            CGFloat x = (i % 2) ? cell + gap : 0;
            CGFloat y = (i / 2) ? cell + gap : 0;
            UIBezierPath *p = [UIBezierPath bezierPathWithRoundedRect:CGRectMake(x, y, cell, cell)
                                                            cornerRadius:rad];
            // 前景两格实心、后景两格略淡，叠出层次但仍是同一视觉语言
            CGFloat a = (i == 0 || i == 3) ? 1.0 : 0.55;
            CGContextSetAlpha(c, a);
            CGContextAddPath(c, p.CGPath);
            CGContextFillPath(c);
        }
    }];
    return [img imageWithRenderingMode:UIImageRenderingModeAlwaysTemplate];
}

@implementation WBStatusViewController

#pragma mark - 构建

- (void)viewDidLoad {
    [super viewDidLoad];
    self.view.backgroundColor = WBBackgroundColor();
    [[NSNotificationCenter defaultCenter] addObserver:self
                                             selector:@selector(refreshStatus)
                                                 name:@"WB2GatewayRefreshStatus"
                                               object:nil];
    // 回前台补启 / URL scheme / 面板打开：统一从这里进状态机，
    // 谁都不许绕过 targetRunning 直接去 startAsync。
    [[NSNotificationCenter defaultCenter] addObserver:self
                                             selector:@selector(onResumeRequest:)
                                                 name:@"WB2GatewayResumeRequest"
                                               object:nil];
    [[NSNotificationCenter defaultCenter] addObserver:self
                                             selector:@selector(onPowerRequest:)
                                                 name:@"WB2GatewayPowerRequest"
                                               object:nil];
    [[NSNotificationCenter defaultCenter] addObserver:self
                                             selector:@selector(onOpenPanelRequest:)
                                                 name:@"WB2GatewayOpenPanel"
                                               object:nil];

    // ---- 电源滑动药丸（最上面，Logo 之上）----
    _powerPill = [WBStatusCard new];
    _powerPill.translatesAutoresizingMaskIntoConstraints = NO;
    __weak typeof(self) weakSelf = self;
    _powerPill.onStart = ^{ [weakSelf startGateway]; };
    _powerPill.onStop  = ^{ [weakSelf stopGateway]; };
    [self.view addSubview:_powerPill];

    // 图标只放桌面：这里保留同尺寸透明占位，不改动任何药丸/标题的位置与间距，
    // 布局与 WorkBuddy 主面板一模一样（只少一张图）。
    UIView *logoSpacer = [UIView new];
    logoSpacer.userInteractionEnabled = NO;
    logoSpacer.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:logoSpacer];

    UILabel *title = [UILabel new];
    title.text = @"Raccoon · 网关";
    title.font = [UIFont systemFontOfSize:22 weight:UIFontWeightSemibold];
    title.textAlignment = NSTextAlignmentCenter;
    title.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:title];
    _titleLabel = title;

    UILabel *sub = [UILabel new];
    sub.text = @"本机运行 · 不经过任何服务器";
    // 副标题比标题小两号，且不铺满标题宽度——两端各收一点，读起来才有层级。
    sub.font = [UIFont systemFontOfSize:12 weight:UIFontWeightRegular];
    sub.textColor = [UIColor secondaryLabelColor];
    sub.textAlignment = NSTextAlignmentCenter;
    sub.adjustsFontSizeToFitWidth = YES;
    sub.minimumScaleFactor = 0.9;
    sub.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:sub];
    _subtitleLabel = sub;

    // ---- 静音保活（整条药丸，状态写在文字里；移到 Logo 上方、水平居中）----
    _keepAlivePill = [self makePill:@"静音保活" glyph:@"ecg" action:@selector(toggleKeepAlive)];
    // 带秒后会变宽，字号收到 15 并允许缩放，避免和右边的面板药丸挤在一起
    UILabel *kaLab = [self labelInPill:_keepAlivePill];
    // 等宽数字：秒数跳动时宽度不抖
    kaLab.font = [UIFont monospacedDigitSystemFontOfSize:15 weight:UIFontWeightSemibold];
    kaLab.adjustsFontSizeToFitWidth = YES;
    kaLab.minimumScaleFactor = 0.8;
    [self.view addSubview:_keepAlivePill];

    // ---- 面板（圆形箭头按钮，无文字）与账号（加号）----
    _panelPill = [self makeArrowButton:@selector(openWebPanel)];
    [self.view addSubview:_panelPill];

    _accountPill = [self makeRoundButton:@"person.badge.plus" action:@selector(addAccountTapped)];
    [self.view addSubview:_accountPill];

    _runtimeMessageView = [UITextView new];
    _runtimeMessageView.translatesAutoresizingMaskIntoConstraints = NO;
    _runtimeMessageView.editable = NO;
    _runtimeMessageView.selectable = YES;
    _runtimeMessageView.scrollEnabled = YES;
    _runtimeMessageView.backgroundColor = UIColor.clearColor;
    _runtimeMessageView.textColor = UIColor.systemRedColor;
    _runtimeMessageView.font = [UIFont preferredFontForTextStyle:UIFontTextStyleFootnote];
    _runtimeMessageView.accessibilityLabel = @"网关运行与保存错误";
    [self.view addSubview:_runtimeMessageView];

    // ---- 布局 ----
    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    // 电源药丸底 → 标题顶 的空白区，用来给保活药丸定位（不让它贴住上边缘）
    UILayoutGuide *gap = [UILayoutGuide new];
    [self.view addLayoutGuide:gap];
    [NSLayoutConstraint activateConstraints:@[
        [_powerPill.topAnchor constraintEqualToAnchor:safe.topAnchor constant:28],
        [_powerPill.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor constant:32],
        [_powerPill.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor constant:-32],
        // 弓形弧线需要竖向空间：两端贴底、顶点贴顶
        [_powerPill.heightAnchor constraintEqualToConstant:64],

        [logoSpacer.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],
        [logoSpacer.topAnchor constraintEqualToAnchor:_powerPill.bottomAnchor constant:52],
        [logoSpacer.widthAnchor constraintEqualToConstant:104],
        [logoSpacer.heightAnchor constraintEqualToConstant:104],

        [title.topAnchor constraintEqualToAnchor:logoSpacer.bottomAnchor constant:18],
        [gap.topAnchor constraintEqualToAnchor:_powerPill.bottomAnchor],
        [gap.bottomAnchor constraintEqualToAnchor:title.topAnchor],
        [title.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],

        [sub.topAnchor constraintEqualToAnchor:title.bottomAnchor constant:6],
        [sub.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],
        // 上限而非等宽：自然宽度若已更窄就不动，超出才压一点，避免出现省略号。
        [sub.widthAnchor constraintLessThanOrEqualToAnchor:title.widthAnchor multiplier:0.94],

        // 保活药丸：在电源药丸与标题之间的空白区里垂直居中（不挤在上边缘）
        [_keepAlivePill.centerYAnchor constraintEqualToAnchor:gap.centerYAnchor],
        [_keepAlivePill.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],
        [_keepAlivePill.heightAnchor constraintEqualToConstant:40],

        // 面板：圆形箭头按钮，位置仍在副标题下方、水平居中
        [_panelPill.topAnchor constraintEqualToAnchor:sub.bottomAnchor constant:56],
        [_panelPill.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor constant:40],
        [_accountPill.centerYAnchor constraintEqualToAnchor:_panelPill.centerYAnchor],
        [_accountPill.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor constant:-40],
        [_panelPill.heightAnchor constraintEqualToConstant:64],
        [_panelPill.widthAnchor constraintEqualToConstant:64],
        [_runtimeMessageView.topAnchor constraintEqualToAnchor:_panelPill.bottomAnchor constant:16],
        [_runtimeMessageView.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor constant:24],
        [_runtimeMessageView.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor constant:-24],
        [_runtimeMessageView.bottomAnchor constraintEqualToAnchor:safe.bottomAnchor constant:-12],
        // 保活药丸取两级之间的宽度：比标题文字宽出一截，又明显窄于电源药丸，
        // 自上而下收窄，视觉上才有层级。
        [_keepAlivePill.widthAnchor constraintEqualToAnchor:_powerPill.widthAnchor multiplier:0.72],
    ]];

    [self refreshPills];
}

// 玻璃药丸：整块可点，文字居中；不用 UIButton 自带背景，靠 WBGlass 出材质。
- (UIButton *)makePill:(NSString *)text action:(SEL)action {
    return [self makePill:text glyph:nil action:action];
}

// glyph 走 SF Symbol 模板图，tintColor 用 labelColor，深色模式下自动翻白。
- (UIButton *)makePill:(NSString *)text glyph:(NSString *)symbolName action:(SEL)action {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeCustom];
    b.translatesAutoresizingMaskIntoConstraints = NO;
    WBApplyGlassInteractive(b, 24, 0);

    UILabel *lab = [UILabel new];
    lab.text = text;
    lab.font = [UIFont systemFontOfSize:17 weight:UIFontWeightSemibold];
    lab.textColor = [UIColor labelColor];
    lab.textAlignment = NSTextAlignmentCenter;
    lab.userInteractionEnabled = NO;
    lab.tag = 2001;
    lab.translatesAutoresizingMaskIntoConstraints = NO;

    UIView *icon = nil;
    if ([symbolName isEqualToString:@"ecg"]) {
        WBEcgView *ecg = [[WBEcgView alloc] initWithFrame:CGRectMake(0, 0, 30, 16)];
        ecg.tag = 2002;
        ecg.translatesAutoresizingMaskIntoConstraints = NO;
        [ecg.widthAnchor constraintEqualToConstant:30].active = YES;
        [ecg.heightAnchor constraintEqualToConstant:16].active = YES;
        icon = ecg;
    } else if (symbolName.length) {
        UIImage *img = [UIImage systemImageNamed:symbolName];
        UIImageView *iv = [[UIImageView alloc] initWithImage:[img imageWithRenderingMode:UIImageRenderingModeAlwaysTemplate]];
        iv.tintColor = [UIColor labelColor];
        iv.contentMode = UIViewContentModeScaleAspectFit;
        iv.userInteractionEnabled = NO;
        iv.tag = 2002;
        iv.translatesAutoresizingMaskIntoConstraints = NO;
        [iv.widthAnchor constraintEqualToConstant:17].active = YES;
        [iv.heightAnchor constraintEqualToConstant:17].active = YES;
        icon = iv;
    }

    UIStackView *row = [[UIStackView alloc] initWithArrangedSubviews:icon ? @[icon, lab] : @[lab]];
    row.axis = UILayoutConstraintAxisHorizontal;
    row.alignment = UIStackViewAlignmentCenter;
    row.spacing = 6;
    row.userInteractionEnabled = NO;
    row.translatesAutoresizingMaskIntoConstraints = NO;
    [b addSubview:row];

    [NSLayoutConstraint activateConstraints:@[
        [row.centerXAnchor constraintEqualToAnchor:b.centerXAnchor],
        [row.centerYAnchor constraintEqualToAnchor:b.centerYAnchor],
        [b.widthAnchor constraintGreaterThanOrEqualToAnchor:row.widthAnchor constant:44],
        [b.widthAnchor constraintGreaterThanOrEqualToConstant:96],
    ]];

    [b addTarget:self action:action forControlEvents:UIControlEventTouchUpInside];
    return b;
}

// 圆形玻璃按钮：只有一个 chevron 箭头，点击进网页面板。
- (UIButton *)makeArrowButton:(SEL)action {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeCustom];
    b.translatesAutoresizingMaskIntoConstraints = NO;
    b.backgroundColor = [UIColor clearColor];
    WBApplyGlassInteractive(b, 32, 0);
    // 箭头单独一张 imageView：玻璃层插在 index 0，不受影响，且 tintColor 跟随深/浅色
    UIImageView *arw = [[UIImageView alloc] initWithImage:WBPanelGlyph(30, 8.0, 0)];
    arw.translatesAutoresizingMaskIntoConstraints = NO;
    arw.contentMode = UIViewContentModeScaleAspectFit;
    arw.tintColor = [UIColor labelColor];
    arw.userInteractionEnabled = NO;
    [b addSubview:arw];
    [NSLayoutConstraint activateConstraints:@[
        [arw.centerXAnchor constraintEqualToAnchor:b.centerXAnchor constant:1.5],
        [arw.centerYAnchor constraintEqualToAnchor:b.centerYAnchor],
        [arw.widthAnchor constraintEqualToConstant:13],
        [arw.heightAnchor constraintEqualToConstant:30],
        [b.widthAnchor constraintEqualToConstant:64],
        [b.heightAnchor constraintEqualToConstant:64],
    ]];
    [b addTarget:self action:action forControlEvents:UIControlEventTouchUpInside];
    return b;
}

- (UIView *)viewWithTag:(NSInteger)tag in:(UIView *)root {
    if (root.tag == tag) return root;
    for (UIView *sub in root.subviews) {
        UIView *hit = [self viewWithTag:tag in:sub];
        if (hit) return hit;
    }
    return nil;
}

- (UILabel *)labelInPill:(UIButton *)pill {
    return (UILabel *)[self viewWithTag:2001 in:pill];
}

- (UIView *)iconInPill:(UIButton *)pill {
    return [self viewWithTag:2002 in:pill];
}

#pragma mark - 状态刷新

- (void)viewWillAppear:(BOOL)animated {
    [super viewWillAppear:animated];
    // 从面板返回时真实态可能已变（内核自退/被系统回收），先对齐再画。
    [self refreshStatus];
    // 先掐掉可能残留的上一轮 timer：连续两次 viewWillAppear（sheet 改尺寸、
    // OverFullScreen 呈现）会叠出多个 1Hz timer，每个都重建整卡。
    [_tickTimer invalidate];
    _tickTimer = nil;
    __weak typeof(self) weakSelf = self;
    _tickTimer = [NSTimer scheduledTimerWithTimeInterval:1.0 repeats:YES block:^(NSTimer *t) {
        [weakSelf refreshPills];
    }];
}

- (void)viewWillDisappear:(BOOL)animated {
    [super viewWillDisappear:animated];
    [_tickTimer invalidate];
    _tickTimer = nil;
}

- (void)refreshPills {
    WBRunCoordinator *run = WBRunCoordinator.shared;
    NSString *message = run.statusMessage ?: @"";
    if (![_runtimeMessageView.text isEqualToString:message]) _runtimeMessageView.text = message;
    _runtimeMessageView.hidden = message.length == 0;
    BOOL running = run.targetRunning;
    NSString *uptime = nil;
    if (running) uptime = run.ready ? [self uptimeText:WBG_Uptime()] : @"恢复中";
    else if (WBServer.sharedServer.state != WBServerStateStopped) uptime = @"停止中";
    [_powerPill applyRunning:running uptime:uptime];

    WBAudioKeepAlive *ka = [WBAudioKeepAlive sharedKeepAlive];
    BOOL wantKeep = [ka isEnabled];   // 用户意图，点了立刻变
    BOOL keepOn = [ka isRunning];
    UILabel *lab = [self labelInPill:_keepAlivePill];
    // 运行中只给时间，不混中文单位
    if (!wantKeep) {
        lab.text = @"已停止";
    } else if (keepOn) {
        lab.text = [self uptimeText:(int64_t)[ka runningSeconds]];
    } else {
        lab.text = @"等待播放/恢复";
    }
    // 运行中给淡青色（与电源药丸的时间同色），停止态用次要灰拉开层级。
    lab.textColor = wantKeep ? [UIColor colorWithDynamicProvider:^UIColor *(UITraitCollection *t) {
        return t.userInterfaceStyle == UIUserInterfaceStyleDark
            ? [UIColor colorWithRed:0.56 green:0.94 blue:0.96 alpha:1.0]
            : [UIColor colorWithRed:0.06 green:0.62 blue:0.68 alpha:1.0];
    }] : [UIColor secondaryLabelColor];
    UIView *icon = [self iconInPill:_keepAlivePill];
    icon.tintColor = lab.textColor;
    if ([icon isKindOfClass:[WBEcgView class]]) {
        ((WBEcgView *)icon).animating = keepOn;   // 保活着才跳，停掉就定格成一条基线
    }
}

// 24 小时制、带秒：HH:MM:SS，超过一天就继续累加小时数。
- (NSString *)uptimeText:(int64_t)sec {
    if (sec < 0) sec = 0;
    return [NSString stringWithFormat:@"%02lld:%02lld:%02lld",
            (long long)(sec / 3600), (long long)((sec % 3600) / 60), (long long)(sec % 60)];
}

#pragma mark - 动作

- (void)startGateway { [self requestPower:YES]; }
- (void)stopGateway { [self requestPower:NO]; }

// The view only renders and submits intent; it never owns lifecycle timers.
- (void)requestPower:(BOOL)wantStart {
    [[WBRunCoordinator shared] requestRunning:wantStart];
    [self refreshPills];
}
- (void)toggleKeepAlive {
    if (!WBRunCoordinator.shared.targetRunning) { [self toast:@"请先右滑启动网关"]; return; }
    [[WBRunCoordinator shared] requestAudioRecovery];
    [self refreshPills];
}

// 与面板箭头同规格的圆形玻璃按钮，图标换成 SF Symbol。
- (UIButton *)makeRoundButton:(NSString *)symbol action:(SEL)action {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    b.translatesAutoresizingMaskIntoConstraints = NO;
    b.backgroundColor = [UIColor clearColor];
    WBApplyGlassInteractive(b, 32, 0);
    UIImageView *iv = [[UIImageView alloc] initWithImage:[UIImage systemImageNamed:symbol]];
    iv.translatesAutoresizingMaskIntoConstraints = NO;
    iv.contentMode = UIViewContentModeScaleAspectFit;
    iv.tintColor = [UIColor labelColor];
    iv.userInteractionEnabled = NO;
    [b addSubview:iv];
    [NSLayoutConstraint activateConstraints:@[
        [iv.centerXAnchor constraintEqualToAnchor:b.centerXAnchor],
        [iv.centerYAnchor constraintEqualToAnchor:b.centerYAnchor],
        [iv.widthAnchor constraintEqualToConstant:26],
        [iv.heightAnchor constraintEqualToConstant:26],
        [b.widthAnchor constraintEqualToConstant:64],
        [b.heightAnchor constraintEqualToConstant:64],
    ]];
    [b addTarget:self action:action forControlEvents:UIControlEventTouchUpInside];
    return b;
}

// 批量添加账号：手机号可多行/逗号分隔，密码留在本地配置里给网关自动登录用。
- (void)addAccountTapped {
    __weak typeof(self) ws = self;
    WBInputPopup *popup = [WBInputPopup addAccountPopupWithOnAdd:^(NSString *phoneText, NSString *passwordText) {
        __strong typeof(ws) s2 = ws;
        if (!s2) return;
        NSArray<NSString *> *phones = [WBAccounts parseInput:phoneText];
        if (!phones.count) { [s2 toast:@"没识别到手机号"]; return; }
        [WBAccounts addPhones:phones password:(passwordText.length ? passwordText : nil)
                    completion:^(BOOL ok, NSString *err) {
            dispatch_async(dispatch_get_main_queue(), ^{
                if (ok) [s2 toast:[NSString stringWithFormat:@"已添加 %lu 个账号", (unsigned long)phones.count]];
                else [s2 toast:(err.length ? err : @"添加失败")];
            });
        }];
    }];
    [self presentViewController:popup animated:YES completion:nil];
}

- (void)openWebPanel { [self openPanelRoute:nil]; }

// 打开面板只负责展示：启停一律由电源药丸负责。以前这里用「端口非 0」判可打开，
// 端口虚高时 loadRequest 打到没人 listen 的端口 → 白页 → 又触发 stop+start
// 重建内核，正是「进网页白屏/卡死 + 网关反复重启」的入口。
- (void)openPanelRoute:(NSString *)route {
    WBServer *srv = [WBServer sharedServer];
    [WBLog logFormat:@"面板：点了 route=%@ state=%d port=%d running=%d",
        route ?: @"-", (int)[srv state], (int)WBG_Port(), (int)[srv isRunning]];
    if (![srv isRunning]) { [self toast:@"请先启动网关"]; return; }
    uint64_t generation = WBRunCoordinator.shared.generation;
    __weak typeof(self) ws = self;
    [srv probeReady:^(BOOL ready) {
        __strong typeof(ws) s2 = ws;
        if (!s2 || !s2.isViewLoaded || !s2.view.window || s2.presentedViewController ||
            generation != WBRunCoordinator.shared.generation || !WBRunCoordinator.shared.targetRunning) return;
        [WBLog logFormat:@"面板：probeReady=%d", (int)ready];
        if (!ready) { [s2 toast:@"网关还在启动，请稍候"]; return; }
        int port = (int)WBG_Port();
        if (port <= 0) { [s2 toast:@"网关端口未就绪"]; return; }
        [WBLog logFormat:@"面板：presenting port=%d", port];
        [s2 presentPanelOnPort:port route:route];
    }];
}

- (void)presentPanelOnPort:(int)port route:(NSString *)route {
    // 用 App 内置 WKWebView 打开，不跳 Safari：停留在 App 内，切回来不丢页。
    WBWebViewController *web = [[WBWebViewController alloc] initWithPort:port route:route];
    // 必须用转发子类，否则状态栏样式不会被面板页接管（浅色下仍是白字）
    WBStatusNavController *nav = [[WBStatusNavController alloc] initWithRootViewController:web];
    nav.modalPresentationStyle = UIModalPresentationFullScreen;
    nav.modalPresentationCapturesStatusBarAppearance = YES;
    [self presentViewController:nav animated:YES completion:nil];
}

#pragma mark - 辅助

// 提示改成浮层：原来是 presentViewController:，面板正在呈现或正在 dismiss 时
// 会被 UIKit 丢弃甚至抛 NSInternalInconsistencyException。
- (void)toast:(NSString *)msg {
    if (!msg.length || !self.view) return;
    UIView *old = [self.view viewWithTag:0x7A11];
    [old removeFromSuperview];
    UILabel *lab = [UILabel new];
    lab.tag = 0x7A11;
    lab.text = msg;
    lab.font = [UIFont systemFontOfSize:13 weight:UIFontWeightMedium];
    lab.textColor = [UIColor whiteColor];
    lab.backgroundColor = [UIColor colorWithWhite:0 alpha:0.84];
    lab.textAlignment = NSTextAlignmentCenter;
    lab.numberOfLines = 0;
    lab.layer.cornerRadius = 12;
    lab.layer.cornerCurve = kCACornerCurveContinuous;
    lab.clipsToBounds = YES;
    CGFloat maxW = self.view.bounds.size.width - 48;
    CGSize sz = [lab sizeThatFits:CGSizeMake(maxW, CGFLOAT_MAX)];
    CGSize box = CGSizeMake(MIN(maxW, sz.width + 30), sz.height + 20);
    lab.frame = CGRectMake(0, 0, box.width, box.height);
    CGFloat bottom = self.view.safeAreaInsets.bottom;
    lab.center = CGPointMake(CGRectGetMidX(self.view.bounds),
                             CGRectGetMaxY(self.view.bounds) - bottom - 28 - box.height / 2);
    lab.alpha = 0;
    [self.view addSubview:lab];
    [UIView animateWithDuration:0.18 animations:^{ lab.alpha = 1; }];
    __weak typeof(lab) wlab = lab;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1.7 * NSEC_PER_SEC)),
                   dispatch_get_main_queue(), ^{
        [UIView animateWithDuration:0.25 animations:^{ wlab.alpha = 0; }
                         completion:^(BOOL finished) { [wlab removeFromSuperview]; }];
    });
}

- (void)onResumeRequest:(NSNotification *)note {
    [[WBRunCoordinator shared] recoverOnForeground];
}

- (void)onPowerRequest:(NSNotification *)note {
    // URL scheme 的 start/stop：和滑药丸走同一条意图通道。
    [self requestPower:[note.object boolValue]];
}

- (void)onOpenPanelRequest:(NSNotification *)note {
    [self openWebPanel];
}

- (void)refreshStatus { [self refreshPills]; }

- (void)dealloc {
    // 通知中心是 weak 引用，但 iOS 9 以后仍需显式注销以避免 selector 悬空告警。
    [[NSNotificationCenter defaultCenter] removeObserver:self];
    [_tickTimer invalidate];
}
@end
