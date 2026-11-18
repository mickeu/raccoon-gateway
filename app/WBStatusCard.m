// WBStatusCard.m — 滑动药丸：左滑停止、右滑启动，并就地显示运行状态。
// 滑轨是一条彩虹渐变圆弧（像一把弓），滑块沿弧线滑动，弓弦是一条极细的虚线。
#import "WBStatusCard.h"
#import "WBLog.h"
#import <QuartzCore/QuartzCore.h>

// 弧线采样点数：定长数组，和 newBandPath 的栈缓冲必须一致。
#define kWBArcSamples 96

@interface WBStatusCard () {
    CFTimeInterval _waveLastTick;   // 上次 tick 时刻：超 2s 没动即判定 display link 已死
    BOOL _appActive;               // 前后台：后台还在跑定时器，但屏幕不在，不必驱动动画
    CGPoint _pts[kWBArcSamples];   // 弧线采样点（滑块沿它走），定长免堆分配
    NSUInteger _ptCount;
    CGSize _sampledSize;           // 上次采样时的 bounds，变了才重算
    CGFloat _cornerRadius;         // 上次设过的圆角半径
}
@property (nonatomic, strong) UIVisualEffectView *glass;
@property (nonatomic, strong) CAGradientLayer *rainbow;
@property (nonatomic, strong) CAShapeLayer *bandMask;
@property (nonatomic, strong) CAShapeLayer *stringLayer;
@property (nonatomic, strong) UIView *knob;
@property (nonatomic, strong) UIImageView *icon;
@property (nonatomic, strong) UILabel *text;
// 频谱：贴药丸底边的实时波形，替代原来显示运行时长的那行字
@property (nonatomic, strong) CAShapeLayer *wave;
@property (nonatomic, strong) CAShapeLayer *waveFill;
@property (nonatomic, strong) CADisplayLink *waveLink;
@property (nonatomic, assign) CGFloat wavePhase;
@property (nonatomic, assign) BOOL waveOn;
@property (nonatomic, assign) BOOL dragging;
@property (nonatomic, assign) CGFloat dragStartX;
@end

@implementation WBStatusCard

static const CGFloat kKnob = 34;

- (instancetype)initWithFrame:(CGRect)frame {
    self = [super initWithFrame:frame];
    if (!self) return nil;
    _appActive = YES;
    // 后台回来要立刻重建频谱：iOS 长时间驻留后台后 display link 常常再也不回调，
    // 进去看到的是一张静止的图，切一次开关才恢复。
    [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(onAppDidBecomeActive)
                                                 name:UIApplicationDidBecomeActiveNotification object:nil];
    [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(onAppDidEnterBackground)
                                                 name:UIApplicationDidEnterBackgroundNotification object:nil];
    self.clipsToBounds = NO;

    // 背景直接吃 iOS26 原生液态玻璃，颜色只走 tintColor，不自绘。
    UIGlassEffect *ge = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
    ge.tintColor = [[UIColor systemRedColor] colorWithAlphaComponent:0.20];
    _glass = [[UIVisualEffectView alloc] initWithEffect:ge];
    _glass.userInteractionEnabled = NO;
    [self addSubview:_glass];

    // 弓弦：两端之间一条极淡的虚线，让圆弧读起来像一把弓
    _stringLayer = [CAShapeLayer layer];
    _stringLayer.strokeColor = [[UIColor whiteColor] colorWithAlphaComponent:0.22].CGColor;
    _stringLayer.fillColor = [UIColor clearColor].CGColor;
    _stringLayer.lineWidth = 1.2;
    _stringLayer.lineDashPattern = @[@3, @4];
    [self.layer addSublayer:_stringLayer];

    // 彩虹弧：渐变横向铺满，再用「锥形带」形状做 mask，看起来像弓臂
    _rainbow = [CAGradientLayer layer];
    _rainbow.colors = @[
        (id)[UIColor systemRedColor].CGColor,
        (id)[UIColor systemOrangeColor].CGColor,
        (id)[UIColor systemYellowColor].CGColor,
        (id)[UIColor systemGreenColor].CGColor,
        (id)[UIColor systemTealColor].CGColor,
        (id)[UIColor systemBlueColor].CGColor,
        (id)[UIColor systemPurpleColor].CGColor,
    ];
    _rainbow.locations = @[@0.0, @0.17, @0.33, @0.50, @0.66, @0.83, @1.0];
    _rainbow.startPoint = CGPointMake(0, 0.5);
    _rainbow.endPoint = CGPointMake(1, 0.5);
    _rainbow.opacity = 0.28f;

    _bandMask = [CAShapeLayer layer];
    _bandMask.fillColor = [UIColor blackColor].CGColor;
    _rainbow.mask = _bandMask;
    [self.layer addSublayer:_rainbow];

    UIImageSymbolConfiguration *cfg =
        [UIImageSymbolConfiguration configurationWithPointSize:15 weight:UIImageSymbolWeightBold];
    _icon = [[UIImageView alloc] initWithImage:[UIImage systemImageNamed:@"power" withConfiguration:cfg]];
    _icon.tintColor = [UIColor colorWithWhite:0.11 alpha:1.0];
    _icon.contentMode = UIViewContentModeCenter;

    _knob = [[UIView alloc] initWithFrame:CGRectMake(0, 0, kKnob, kKnob)];
    _knob.backgroundColor = [UIColor whiteColor];
    _knob.layer.cornerRadius = kKnob / 2;
    _knob.layer.cornerCurve = kCACornerCurveContinuous;
    _knob.layer.shadowColor = [UIColor blackColor].CGColor;
    _knob.layer.shadowOpacity = 0.18f;
    _knob.layer.shadowRadius = 5;
    _knob.layer.shadowOffset = CGSizeMake(0, 1.5);
    [_knob addSubview:_icon];

    _text = [[UILabel alloc] initWithFrame:CGRectZero];
    // 提示文字是辅助信息，字号压到 13 并允许缩排，不要盖过频谱和彩虹弧。
    _text.font = [UIFont systemFontOfSize:13 weight:UIFontWeightMedium];
    _text.textColor = [UIColor whiteColor];
    _text.textAlignment = NSTextAlignmentCenter;

    // 波形夹在玻璃与滑块之间：玻璃在最底层做材质，波形浮在它上面才不会被糊掉
    _waveFill = [CAShapeLayer layer];
    _waveFill.fillColor = [UIColor clearColor].CGColor;
    [self.layer addSublayer:_waveFill];
    _wave = [CAShapeLayer layer];
    _wave.fillColor = [UIColor clearColor].CGColor;
    _wave.lineWidth = 2.0;
    _wave.lineCap = kCALineCapRound;
    _wave.lineJoin = kCALineJoinRound;
    // 不加描边层：跟着波形起伏的那条粗线就是它，只留下面的填充色块。

    [self addSubview:_knob];
    [self addSubview:_text];

    UIPanGestureRecognizer *pan = [[UIPanGestureRecognizer alloc] initWithTarget:self action:@selector(onPan:)];
    [self addGestureRecognizer:pan];
    return self;
}

- (void)dealloc {
    // CADisplayLink 强引用 target，不 invalidate 会一直以 60Hz 调已释放的 self。
    [_waveLink invalidate];
    _waveLink = nil;
    [[NSNotificationCenter defaultCenter] removeObserver:self];
}

// link 自己持 target，dealloc 永远不会被调到——必须在离开窗口时就停。
- (void)didMoveToWindow {
    [super didMoveToWindow];
    if (!self.window) {
        [self stopWaveLink];
        return;
    }
    // 回到窗口要把 link 补回来。_waveOn 表示「想要动」而不是「对象还在」，
    // 所以离开窗口不复位它；否则 setWaveRunning:YES 会被幂等判断挡住。
    [self startWaveLink];
}

#pragma mark - 频谱驱动（display link 生命周期）

// link 在后台被系统停掉后，paused 仍是 NO、对象也还在，只能整条重建。
- (void)startWaveLink {
    if (!_waveOn || !_appActive || !self.window) return;
    if (self.waveLink) {
        self.waveLink.paused = NO;
        return;
    }
    _waveLastTick = CACurrentMediaTime();
    self.waveLink = [CADisplayLink displayLinkWithTarget:self selector:@selector(onWaveTick)];
    [self.waveLink addToRunLoop:[NSRunLoop mainRunLoop] forMode:NSRunLoopCommonModes];
}

- (void)stopWaveLink {
    [self.waveLink invalidate];
    self.waveLink = nil;
    _waveLastTick = 0;
}

// 每秒被 applyRunning: 调一次当看门狗：想要动却两秒没 tick，重建即恢复。
- (void)maintainWaveLink {
    if (!_waveOn || !_appActive || !self.window) return;
    if (!self.waveLink || CACurrentMediaTime() - _waveLastTick > 2.0) {
        [self stopWaveLink];
        [self startWaveLink];
    }
}

- (void)onAppDidBecomeActive {
    // 回前台必须整体重建：已被系统停掉的 link 光 unpause 是叫不醒的。
    _appActive = YES;
    [self stopWaveLink];
    [self startWaveLink];
    [self drawWave];
}

- (void)onAppDidEnterBackground {
    // 界面不可见，动了也没人看，停掉省电；回来由 didBecomeActive 重建。
    _appActive = NO;
    [self stopWaveLink];
}

#pragma mark - 弧线几何

- (CGFloat)arcInset {
    return 14 + kKnob / 2;      // 两端留出滑块的半宽，滑块贴边也不裁切
}

- (CGPoint)arcPointAt:(CGFloat)u {
    CGFloat w = self.bounds.size.width, h = self.bounds.size.height;
    if (w < 40 || h < 24) return CGPointMake(w / 2, h / 2);
    CGFloat px = [self arcInset];
    CGFloat yEnd = h - kKnob / 2 - 4;      // 两端贴近底边
    CGFloat yApex = kKnob / 2 + 2;         // 顶点贴近顶边
    CGPoint p0 = CGPointMake(px, yEnd), p2 = CGPointMake(w - px, yEnd);
    CGPoint p1 = CGPointMake(w / 2, 2 * yApex - yEnd);
    CGFloat t = u, it = 1 - u;
    return CGPointMake(it * it * p0.x + 2 * it * t * p1.x + t * t * p2.x,
                       it * it * p0.y + 2 * it * t * p1.y + t * t * p2.y);
}

// 沿弧采样，供滑块吸附与弓臂形状使用
- (void)rebuildSamplesIfNeeded {
    // 弧只由 bounds 决定；bounds 不变就不重算，也不做堆分配。
    if (_ptCount == kWBArcSamples && CGSizeEqualToSize(_sampledSize, self.bounds.size)) return;
    _sampledSize = self.bounds.size;
    _ptCount = kWBArcSamples;
    for (NSUInteger i = 0; i < kWBArcSamples; i++) {
        _pts[i] = [self arcPointAt:(CGFloat)i / (CGFloat)(kWBArcSamples - 1)];
    }
}

- (CGFloat)uForX:(CGFloat)x {
    CGFloat best = 0, bestD = CGFLOAT_MAX;
    for (NSUInteger i = 0; i < _ptCount; i++) {
        CGFloat d = fabs(_pts[i].x - x);
        if (d < bestD) { bestD = d; best = (CGFloat)i / (CGFloat)(_ptCount - 1); }
    }
    return best;
}

// 弓臂形状：沿弧两侧按厚度包一条闭合带，两端收细、中间最粗
- (CGPathRef)newBandPath {
    NSUInteger n = _ptCount;
    if (n < 4) return CGPathCreateMutable();
    NSAssert(n <= kWBArcSamples, @"采样点超过定长缓冲");
    CGPoint outer[kWBArcSamples], inner[kWBArcSamples];
    for (NSUInteger i = 0; i < n; i++) {
        CGFloat u = (CGFloat)i / (CGFloat)(n - 1);
        CGPoint p = _pts[i];
        CGPoint a = _pts[i == 0 ? 0 : i - 1], b = _pts[i == n - 1 ? n - 1 : i + 1];
        CGFloat dx = b.x - a.x, dy = b.y - a.y;
        CGFloat len = hypot(dx, dy);
        CGFloat nx = len > 0 ? -dy / len : 0, ny = len > 0 ? dx / len : 1;
        CGFloat thick = 2.0 + 6.0 * sin(M_PI * u);   // 两端 2pt，中间 8pt
        outer[i] = CGPointMake(p.x + nx * thick / 2, p.y + ny * thick / 2);
        inner[i] = CGPointMake(p.x - nx * thick / 2, p.y - ny * thick / 2);
    }
    CGMutablePathRef path = CGPathCreateMutable();
    CGPathMoveToPoint(path, NULL, outer[0].x, outer[0].y);
    for (NSUInteger i = 1; i < n; i++) CGPathAddLineToPoint(path, NULL, outer[i].x, outer[i].y);
    for (NSUInteger i = n; i > 0; i--) CGPathAddLineToPoint(path, NULL, inner[i - 1].x, inner[i - 1].y);
    CGPathCloseSubpath(path);
    return path;
}

#pragma mark - 状态

// 控制中心切换深浅色时重跑布局，让文字色/阴影跟着换
- (void)traitCollectionDidChange:(UITraitCollection *)prev {
    [super traitCollectionDidChange:prev];
    if (prev.userInterfaceStyle != self.traitCollection.userInterfaceStyle) {
        [self setNeedsLayout];
        [self applyWaveColors];   // 深浅色下深浅阈值不同，得重算
    }
}

// 把颜色整体压暗：波形要比玻璃底更深才读得出层次，浅色玻璃尤其明显。
static UIColor *WBDarken(UIColor *c, CGFloat k) {
    CGFloat r = 0, g = 0, b = 0, a = 1;
    if (![c getRed:&r green:&g blue:&b alpha:&a]) {
        CGFloat w = 0;
        if (![c getWhite:&w alpha:&a]) return c;
        r = g = b = w;
    }
    return [UIColor colorWithRed:r * (1 - k) green:g * (1 - k) blue:b * (1 - k) alpha:a];
}

- (void)applyWaveColors {
    BOOL dark = (self.traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark);
    // 停止态用浅灰：没有律动时不该抢眼，灰色同时和运行的绿形成冷暖差。
    UIColor *base = self.running ? WBDarken([UIColor systemGreenColor], dark ? 0.0 : 0.30)
                                 : [UIColor colorWithWhite:dark ? 0.72 : 0.62 alpha:1.0];
    self.wave.strokeColor = [base colorWithAlphaComponent:1.0].CGColor;
    self.waveFill.fillColor = [base colorWithAlphaComponent:self.running ? 0.42 : 0.55].CGColor;
}

- (void)applyRunning:(BOOL)running uptime:(NSString *)uptime {
    [self maintainWaveLink];   // 1Hz 调用，兼作 display link 看门狗
    // 每秒都会调一次，状态和时间都没变就直接返回：重建 UIGlassEffect +
    // 全量 layout 会让每秒都有一次离屏合成，连续拖动时叠加成卡顿。
    BOOL stateChanged = (running != self.running);
    BOOL textChanged = !((uptime == nil && self.uptimeText == nil) ||
                         [uptime isEqualToString:self.uptimeText]);
    if (!stateChanged && !textChanged) return;
    self.running = running;
    self.uptimeText = uptime;
    if (!stateChanged) {
        [self refreshText];
        return;
    }
    // UIVisualEffect 是拷贝语义，改属性不生效，必须整块重设 effect。
    UIColor *tint = running ? [UIColor systemGreenColor] : [UIColor systemRedColor];
    UIGlassEffect *ge = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
    ge.tintColor = [tint colorWithAlphaComponent:running ? 0.08 : 0.16];
    self.glass.effect = ge;
    // 弓臂运行时全饱和，停止时压暗
    self.rainbow.opacity = running ? 0.95f : 0.30f;
    // 白滑块上的电源键：开=红，关=灰
    self.icon.tintColor = running ? [UIColor systemGreenColor] : [UIColor systemRedColor];
    [self applyWaveColors];
    [self setWaveRunning:running];
    [self layoutKnobAnimated:NO];
    [self refreshText];
}

- (NSString *)idleText {
    // The slider position expresses intent; this text distinguishes recovery/drain
    // from actual ready uptime instead of leaving a permanently green false-positive.
    return self.uptimeText;
}

- (void)refreshText {
    if (self.dragging) return;
    self.text.text = [self idleText];
}

- (void)layoutKnobAnimated:(BOOL)animated {
    if (_ptCount == 0) return;
    CGFloat u = self.running ? 1.0 : 0.0;
    CGPoint p = _pts[(NSUInteger)lround(u * (CGFloat)(_ptCount - 1))];
    void (^blk)(void) = ^{
        self.knob.center = p;
        self.icon.frame = self.knob.bounds;
    };
    if (animated) [UIView animateWithDuration:0.26 delay:0
                                      options:UIViewAnimationOptionCurveEaseOut
                                   animations:blk completion:nil];
    else blk();
}

- (void)layoutSubviews {
    [super layoutSubviews];
    self.wave.frame = self.bounds;
    self.waveFill.frame = self.bounds;
    [self drawWave];
    CGFloat h = self.bounds.size.height;
    // 圆角只在半径真的变化时才设：布局期写会影响布局的属性等于自激，
    // 每秒一次外加拖动时的高频 layout 会把主线程排满。
    if (fabs(h - _cornerRadius) > 0.5) {
        _cornerRadius = h;
        UICornerConfiguration *cc = [UICornerConfiguration configurationWithUniformRadius:
                                     [UICornerRadius fixedRadius:h / 2]];
        self.cornerConfiguration = cc;
        self.glass.cornerConfiguration = cc;
    }
    self.glass.frame = self.bounds;

    [self rebuildSamplesIfNeeded];

    self.rainbow.frame = self.bounds;
    CGPathRef band = [self newBandPath];
    self.bandMask.path = band;
    CGPathRelease(band);

    // 弓弦：两端点之间一条直线
    CGFloat px = [self arcInset];
    CGFloat yEnd = h - kKnob / 2 - 4;
    CGMutablePathRef s = CGPathCreateMutable();
    CGPathMoveToPoint(s, NULL, px, yEnd);
    CGPathAddLineToPoint(s, NULL, self.bounds.size.width - px, yEnd);
    self.stringLayer.path = s;
    CGPathRelease(s);
    self.stringLayer.frame = self.bounds;

    // 文字：横向居中，纵向下移到弧顶之下（弧最高点约 y=19，字顶给到 30 才不被彩虹压住）
    CGFloat th = 22;
    self.text.frame = CGRectMake(px + kKnob / 2, (h - th) / 2 + 9,
                                 MAX(self.bounds.size.width - 2 * (px + kKnob / 2), 0), th);
    BOOL dark = (self.traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark);
    // 时间文字统一淡青色：白字在彩虹弧上对比过强，浅色下用略深的青保证可读。
    self.text.textColor = dark ? [UIColor colorWithRed:0.56 green:0.94 blue:0.96 alpha:1.0]
                               : [UIColor colorWithRed:0.06 green:0.62 blue:0.68 alpha:1.0];
    self.text.layer.shadowColor = [UIColor blackColor].CGColor;
    // 弓弦是白色半透明，浅色玻璃上等于消失：按外观取反色，深浅都有对比。
    self.stringLayer.strokeColor = dark ? [[UIColor whiteColor] colorWithAlphaComponent:0.30].CGColor
                                        : [[UIColor blackColor] colorWithAlphaComponent:0.22].CGColor;
    self.text.layer.shadowOpacity = dark ? 0.55f : 0.0f;
    self.text.layer.shadowRadius = 3;
    self.text.layer.shadowOffset = CGSizeMake(0, 0);

    [self layoutKnobAnimated:NO];
}

#pragma mark - 手势

- (void)onPan:(UIPanGestureRecognizer *)g {
    if (_ptCount == 0) return;
    CGPoint t = [g translationInView:self];
    if (g.state == UIGestureRecognizerStateBegan) {
        self.dragging = YES;
        self.dragStartX = self.knob.center.x;
        [self setWaveVisible:NO];
    } else if (g.state == UIGestureRecognizerStateChanged) {
        CGFloat x = self.dragStartX + t.x;
        self.knob.center = [self arcPointAt:[self uForX:x]];
        self.text.text = (fabs(t.x) > 8) ? (t.x < 0 ? @"左滑停止" : @"右滑启动") : [self idleText];
    } else if (g.state == UIGestureRecognizerStateEnded) {
        self.dragging = NO;
        [self setWaveVisible:YES];
        // 位移或用甩动速度任一成立就生效：药丸很窄，慢速轻扫常常到不了 26pt，
        // 用户看到的就是「滑了没反应」。速度用 px/s，250 已经是明确的甩动。
        CGPoint v = [g velocityInView:self];
        BOOL wantStop = (t.x < 0) || (fabs(t.x) < 1 && v.x < 0);
        BOOL enough = (fabs(t.x) > 16) || (fabs(v.x) > 260);
        // 只发「方向意图」，不拿 self.running 当闸门：那个值由 VC 异步写入，
        // 忙碌期必然和用户此刻的意图不一致，会静默吞掉「停止」。
        if (enough) {
            if (wantStop) { if (self.onStop) self.onStop(); }
            else { if (self.onStart) self.onStart(); }
        }
        self.text.text = [self idleText];
        [self layoutKnobAnimated:YES];
    } else {
        // Cancelled / Failed：手势被打断（来电、控制中心、父视图抢手势）时
        // translation 仍有残值，按 Ended 处理会误启停。
        self.dragging = NO;
        [self setWaveVisible:YES];
        self.text.text = [self idleText];
        [self layoutKnobAnimated:YES];
    }
}

#pragma mark - 频谱

- (void)setWaveRunning:(BOOL)on {
    if (_waveOn == on) {
        [self startWaveLink];   // 幂等：每秒被调一次，顺便当健康检查
        return;
    }
    _waveOn = on;
    [self stopWaveLink];
    if (on) {
        [self startWaveLink];
    } else {
        _wavePhase = 0;
        [self drawWave];
    }
}

- (void)setWaveVisible:(BOOL)visible {
    self.wave.hidden = !visible;
    self.waveFill.hidden = !visible;
}

- (void)onWaveTick {
    _waveLastTick = CACurrentMediaTime();
    self.wavePhase += 0.019;   // 60fps 下约 1.1 rad/s：慢速律动，太快像噪声在抖
    [self drawWave];
}

- (void)drawWave {
    CGFloat w = self.bounds.size.width;
    CGFloat h = self.bounds.size.height;
    if (w < 80 || h < 24) {
        self.wave.path = nil;
        self.waveFill.path = nil;
        return;
    }

    // 只占药丸中间一半并居中：波形是点缀，铺满整条会显得冗长。
    CGFloat span = MAX(w * 0.5, 1);
    CGFloat x0 = (w - span) * 0.5;
    CGFloat base = h - 3.5;              // 基线压在药丸底边内侧
    CGFloat amp = MIN(h * 0.52, 30);     // 起伏拉大，读得出律动；上限防顶到文字

    NSUInteger n = 72;
    CGPoint prev = CGPointMake(x0, base);
    CGMutablePathRef line = CGPathCreateMutable();
    CGMutablePathRef fill = CGPathCreateMutable();
    CGPathMoveToPoint(line, NULL, x0, base);
    CGPathMoveToPoint(fill, NULL, x0, base);

    for (NSUInteger i = 1; i <= n; i++) {
        CGFloat u = (CGFloat)i / (CGFloat)n;
        CGFloat x = x0 + u * span;
        // 两端收窄的包络：波形像贴着药丸底部的一层涟漪，不会顶到两端圆弧
        CGFloat env = sin(M_PI * u);
        env *= env;
        // 三个频率叠加，避开单正弦那种机械感
        CGFloat sig = 0.52 * sin(u * 9.0 + self.wavePhase)
                    + 0.30 * sin(u * 16.5 - self.wavePhase * 1.6 + 1.2)
                    + 0.18 * sin(u * 27.0 + self.wavePhase * 2.4 + 2.1);
        CGFloat y = base - amp * env * (0.5 + 0.5 * sig);
        CGPoint cur = CGPointMake(x, y);
        CGPoint mid = CGPointMake((prev.x + cur.x) * 0.5, (prev.y + cur.y) * 0.5);
        CGPathAddQuadCurveToPoint(line, NULL, prev.x, prev.y, mid.x, mid.y);
        CGPathAddQuadCurveToPoint(fill, NULL, prev.x, prev.y, mid.x, mid.y);
        prev = cur;
    }
    CGPathAddLineToPoint(line, NULL, prev.x, prev.y);
    CGPathAddLineToPoint(fill, NULL, prev.x, prev.y);
    CGPathAddLineToPoint(fill, NULL, x0 + span, base + 2);
    CGPathAddLineToPoint(fill, NULL, x0, base + 2);
    CGPathCloseSubpath(fill);

    self.wave.path = line;
    self.waveFill.path = fill;
    CGPathRelease(line);
    CGPathRelease(fill);
}

@end
