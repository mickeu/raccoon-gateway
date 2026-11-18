#import "WBEcgView.h"
#import <QuartzCore/QuartzCore.h>
#include <math.h>

// 心电波形：一次心跳用高斯包络拼出 P-QRS-T。
// 不用折线是因为 16pt 高的图标里折角会糊成一团，包络看起来才像"在跳"。
static double EcgSample(double p) {   // p ∈ [0,1) 一个心动周期
    double v = 0.0;
    v += 0.20 * exp(-pow((p - 0.120) / 0.045, 2));   // P
    v -= 0.18 * exp(-pow((p - 0.255) / 0.016, 2));   // Q
    v += 1.00 * exp(-pow((p - 0.285) / 0.012, 2));   // R
    v -= 0.42 * exp(-pow((p - 0.325) / 0.020, 2));   // S
    v += 0.26 * exp(-pow((p - 0.520) / 0.070, 2));   // T
    return v;
}

// 上面这条的上下界（R 顶 +1.00、S 底 -0.42）。以中点为 0 归一，
// 波形才会在图标里上下对称分布，而不是整体浮在基线上方。
static const double kEcgMid   = 0.29;    // (1.00 + (-0.42)) / 2
static const double kEcgScale = 0.71;    // (1.00 - (-0.42)) / 2

@interface WBEcgView ()
@property (nonatomic, strong) CAShapeLayer *wave;
@property (nonatomic, strong) CADisplayLink *link;
@property (nonatomic, assign) CFTimeInterval lastTick;
@property (nonatomic, assign) double phase;
@property (nonatomic, assign) BOOL appActive;   // 后台不驱动动画，回前台再重建 link
@end

@implementation WBEcgView

- (instancetype)initWithFrame:(CGRect)frame {
    self = [super initWithFrame:frame];
    if (self) {
        _appActive = YES;
        // 同样的后台冻死问题：回来必须整条重建 display link
        [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(onAppBecameActive)
                                                     name:UIApplicationDidBecomeActiveNotification object:nil];
        [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(onAppDidEnterBackground)
                                                     name:UIApplicationDidEnterBackgroundNotification object:nil];
        self.backgroundColor = [UIColor clearColor];
        self.opaque = NO;
        self.userInteractionEnabled = NO;
        self.contentMode = UIViewContentModeRedraw;
        // 图标只有十几点高，禁止子层抗锯齿模糊边缘
        self.layer.allowsEdgeAntialiasing = YES;

        _wave = [CAShapeLayer layer];
        _wave.fillColor = UIColor.clearColor.CGColor;
        _wave.lineCap = kCALineCapRound;
        _wave.lineJoin = kCALineJoinRound;
        _wave.strokeColor = self.tintColor.CGColor;
        _wave.frame = self.bounds;
        [self.layer addSublayer:_wave];
    }
    return self;
}

- (void)layoutSubviews {
    [super layoutSubviews];
    _wave.frame = self.bounds;
    _wave.lineWidth = MAX(1.2, CGRectGetHeight(self.bounds) * 0.105);
    [self rebuild];
}

- (void)tintColorDidChange {
    [super tintColorDidChange];
    _wave.strokeColor = self.tintColor.CGColor;
}

- (void)setAnimating:(BOOL)animating {
    if (_animating == animating) {
        [self ensureLink];   // 每秒被 refreshPills 幂等调一次，顺便当看门狗
        return;
    }
    _animating = animating;
    if (animating) {
        [self ensureLink];
    } else {
        [_link invalidate];
        _link = nil;
        _phase = 0;
        _lastTick = 0;
        [self rebuild];
    }
}

// 后台挂久了 CADisplayLink 会静默停掉（对象还在、paused 仍是 NO），
// 只能靠「两秒没 tick」判定死亡并重建。
- (void)ensureLink {
    if (!_animating || !_appActive || !self.window) return;
    if (_link) {
        if (CACurrentMediaTime() - _lastTick <= 2.0) {
            _link.paused = NO;
            return;
        }
        [_link invalidate];
        _link = nil;
    }
    _lastTick = 0;
    _link = [CADisplayLink displayLinkWithTarget:self selector:@selector(onTick)];
    [_link addToRunLoop:[NSRunLoop mainRunLoop] forMode:NSRunLoopCommonModes];
}

- (void)onAppBecameActive {
    _appActive = YES;
    [_link invalidate];
    _link = nil;
    _lastTick = 0;
    [self ensureLink];
    [self rebuild];
}

- (void)onAppDidEnterBackground {
    _appActive = NO;
    [_link invalidate];
    _link = nil;
    _lastTick = 0;
}

- (void)onTick {
    // 按真实帧间隔推进相位：固定 1/60 在 60Hz 屏上正确，在 ProMotion 120Hz 上
    // 相当于心跳翻倍（126 bpm），看起来像心动过速。静息心率取 46 bpm ≈ 1.3 秒一个周期。
    CFTimeInterval now = CACurrentMediaTime();
    if (_lastTick == 0) _lastTick = now;
    CFTimeInterval dt = now - _lastTick;
    _lastTick = now;
    if (dt <= 0 || dt > 0.5) dt = 1.0 / 60.0;   // 丢帧/后台回来时不要跳一大步
    _phase += dt / 1.30;
    if (_phase >= 1.0) _phase -= 1.0;
    [self rebuild];
}

- (void)rebuild {
    CGFloat w = CGRectGetWidth(self.bounds);
    CGFloat h = CGRectGetHeight(self.bounds);
    if (w < 4 || h < 4) { _wave.path = nil; return; }

    CGFloat midY = h * 0.5;
    CGFloat amp = h * 0.40;                 // 上下各 40%：留出线宽，尖峰不贴边
    CGFloat beatW = w;                      // 一个心动周期铺满宽度，闪光频率降下来才像静息心电

    UIBezierPath *p = [UIBezierPath bezierPath];
    NSUInteger steps = (NSUInteger)MAX(w * 3.0, 24);
    for (NSUInteger i = 0; i <= steps; i++) {
        CGFloat x = w * (CGFloat)i / (CGFloat)steps;
        // 直接对可见宽度取样：波形是 x 的连续函数，滚动时不存在接缝问题。
        // 相位取负号：心电图的走纸方向是从左向右推进，用 +phase 会看起来往后倒。
        double t = fmod((double)(x / beatW - _phase) + 1.0, 1.0);
        double v = (EcgSample(t) - kEcgMid) / kEcgScale;
        if (v > 1) v = 1; else if (v < -1) v = -1;
        CGFloat y = midY - (CGFloat)v * amp;
        if (i == 0) [p moveToPoint:CGPointMake(x, y)];
        else [p addLineToPoint:CGPointMake(x, y)];
    }
    _wave.path = p.CGPath;
}

- (void)didMoveToWindow {
    [super didMoveToWindow];
    // 视图离开窗口就必须掐断 display link：CADisplayLink 强引用 target，
    // 不主动失效它会一直以 60fps 回调已不可见的视图。
    if (!self.window) {
        [_link invalidate];
        _link = nil;
        return;
    }
    // 回到窗口要把 link 补回来：离开时只是失效了对象，_animating 仍是 YES，
    // setAnimating: 会因"状态没变"直接返回，动画就永久停住（从网页面板返回就是这条路径）。
    [self ensureLink];
    [self rebuild];
}

- (void)dealloc {
    // CADisplayLink 强持 target：不显式失效，这个视图连同它的图层永远不会释放。
    [_link invalidate];
    [[NSNotificationCenter defaultCenter] removeObserver:self];
}

@end
