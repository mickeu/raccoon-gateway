// WBWebViewController.m — 内置 WKWebView 打开网页面板。
//
// 鉴权：config.json 里 api_key 留空（默认）时网关不启鉴权，直接进面板；
// 若用户自己设了密钥，原版前端会弹 KeyGate 手填一次并存在 localStorage。
// 这里不注入密钥——避免把密钥硬编码进前端，也避免 API 改动后失效。

#import "WBWebViewController.h"
#import "WBServer.h"
#import "libwbgateway.h"
#import "WBLog.h"
#import "WBGlass.h"
#import "WBRunCoordinator.h"
#import "WBRunPolicy.h"

#import <WebKit/WebKit.h>

// 前置声明：下面的 message handler 要调它，而类扩展在文件后半段才出现。
@class WBWebViewController;
@interface WBWebViewController (PageClose)
- (void)performCloseFromPage;
@end

// 页面里的「关闭」按钮通过 message handler 回传，避免 WKUserContentController
// 直接持有 VC 造成的循环引用。
@interface WBDiagHandler : NSObject <WKScriptMessageHandler>
@end

@implementation WBDiagHandler
- (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m {
    [WBLog logFormat:@"[panel-js] %@", m.body];
}
@end

@interface WBCloseHandler : NSObject <WKScriptMessageHandler>
@property (nonatomic, weak) WBWebViewController *owner;
@end

@implementation WBCloseHandler
- (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m {
    if ([m.name isEqualToString:@"wbclose"]) [self.owner performCloseFromPage];
}
@end

@interface WBWebViewController () <WKNavigationDelegate>
@property (nonatomic, assign) BOOL panelIsLight;
/// Main-queue load tokens invalidate callbacks after close or a newer load.
@property (nonatomic) uint64_t loadSerial;
@property (nonatomic) BOOL loadBegun;
@property (nonatomic) BOOL closing;
/// 连接级失败只自动重试一次。
@property (nonatomic, assign) BOOL retriedLoad;
/// WebContent 进程被回收后最多自愈重载的次数（无上限会反复吃内存被 jetsam 杀）。
@property (nonatomic, assign) NSInteger reloadCount;
/// 原生悬浮关闭键：页面改版也关得掉。
@property (nonatomic, strong) UIButton *closeButton;
- (void)performCloseFromPage;
@property (nonatomic, assign) NSInteger port;
@property (nonatomic, copy) NSString *route;
@property (nonatomic, strong) WKWebView *webView;
@property (nonatomic, strong) UIProgressView *progress;
@property (nonatomic, strong) UIActivityIndicatorView *spinner;
@end

@implementation WBWebViewController

- (instancetype)initWithPort:(NSInteger)port {
    return [self initWithPort:port route:nil];
}

- (instancetype)initWithPort:(NSInteger)port route:(NSString *)route {
    if (self = [super initWithNibName:nil bundle:nil]) {
        _port = port > 0 ? port : (NSInteger)WBG_Port();
        _route = [route copy];
    }
    return self;
}

- (void)viewDidLoad {
    [super viewDidLoad];
    self.title = @"网页面板";
    // 全屏 modal 要自己接管状态栏，否则样式还是父页面的
    self.modalPresentationCapturesStatusBarAppearance = YES;
    self.panelIsLight = (self.traitCollection.userInterfaceStyle != UIUserInterfaceStyleDark);
    self.view.backgroundColor = WBBackgroundColor();

    WKWebViewConfiguration *cfg = [WKWebViewConfiguration new];
    cfg.allowsInlineMediaPlayback = YES;
    // 面板页面里注入的「关闭」按钮用它回调原生
    WBCloseHandler *handler = [WBCloseHandler new];
    handler.owner = self;
    WKUserContentController *ucc = [WKUserContentController new];
    [ucc addScriptMessageHandler:handler name:@"wbclose"];
    // 诊断通道：页面里的 JS 错误与点击都会回一条日志，用来定位「按钮点了没反应」。
    WBDiagHandler *diag = [WBDiagHandler new];
    [ucc addScriptMessageHandler:diag name:@"wklog"];
    NSString *diagJS =
    @"window.__wbPost=function(m){try{window.webkit.messageHandlers.wklog.postMessage(String(m).slice(0,300));}catch(e){}};"
     "window.onerror=function(m,src,l){window.__wbPost('JSERR '+m+' @'+(src||'').split('/').pop()+':'+l);};"
     "window.addEventListener('unhandledrejection',function(e){window.__wbPost('JSREJ '+((e.reason&&e.reason.message)||e.reason));});"
     "document.addEventListener('click',function(e){var t=e.target||{};"
       "window.__wbPost('CLICK '+(t.id||'')+' | '+(t.className||'')+' | '+(t.tagName||''));},true);";
    [ucc addUserScript:[[WKUserScript alloc] initWithSource:diagJS
                                              injectionTime:WKUserScriptInjectionTimeAtDocumentStart
                                           forMainFrameOnly:YES]];
    cfg.userContentController = ucc;
    WKWebView *wv = [[WKWebView alloc] initWithFrame:CGRectZero configuration:cfg];
    wv.navigationDelegate = self;
    wv.translatesAutoresizingMaskIntoConstraints = NO;
    wv.opaque = NO;
    wv.backgroundColor = WBBackgroundColor();
    [self.view addSubview:wv];
    _webView = wv;

    // 细进度条：本地页面几乎瞬间加载完，主要给首次加载一点反馈。
    UIProgressView *pv = [[UIProgressView alloc] initWithProgressViewStyle:UIProgressViewStyleBar];
    pv.translatesAutoresizingMaskIntoConstraints = NO;
    pv.progressTintColor = [UIColor systemBlueColor];
    [self.view addSubview:pv];
    _progress = pv;

    UIActivityIndicatorView *sp = [[UIActivityIndicatorView alloc]
                                      initWithActivityIndicatorStyle:UIActivityIndicatorViewStyleMedium];
    sp.translatesAutoresizingMaskIntoConstraints = NO;
    sp.hidesWhenStopped = YES;
    [self.view addSubview:sp];
    _spinner = sp;

    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [wv.topAnchor constraintEqualToAnchor:safe.topAnchor],
        [wv.leadingAnchor constraintEqualToAnchor:self.view.leadingAnchor],
        [wv.trailingAnchor constraintEqualToAnchor:self.view.trailingAnchor],
        [wv.bottomAnchor constraintEqualToAnchor:self.view.bottomAnchor],

        [pv.topAnchor constraintEqualToAnchor:safe.topAnchor],
        [pv.leadingAnchor constraintEqualToAnchor:self.view.leadingAnchor],
        [pv.trailingAnchor constraintEqualToAnchor:self.view.trailingAnchor],
        [pv.heightAnchor constraintEqualToConstant:2],

        [sp.centerXAnchor constraintEqualToAnchor:self.view.centerXAnchor],
        [sp.centerYAnchor constraintEqualToAnchor:self.view.centerYAnchor],
    ]];

    // 关闭按钮必须在 webView 之后加：addSubview 顺序决定层级，先加会被网页盖住。
    [self installCloseButton];

    [wv addObserver:self forKeyPath:@"estimatedProgress" options:NSKeyValueObservingOptionNew context:nil];

    // Start in viewDidAppear so a fast local probe cannot be dropped before
    // the presented view has a window.
    // 不要 App 自己的顶栏（标题 / 关闭 / 刷新）：网页全屏。
    // 刷新用页面自带的刷新──少一层壳，视觉上就是网页本身。
    self.navigationController.navigationBarHidden = YES;
}

- (void)viewDidAppear:(BOOL)animated {
    [super viewDidAppear:animated];
    if (!self.loadBegun) { self.loadBegun = YES; [self loadPanel]; }
}

- (void)loadPanel {
    if (self.closing) return;
    uint64_t serial = ++self.loadSerial;
    WBRunCoordinator *run = WBRunCoordinator.shared;
    WBServer *server = WBServer.sharedServer;
    NSInteger port = server.port;
    if (!run.targetRunning || !server.isRunning || port <= 0) { [self autoStartThenLoad]; return; }
    self.port = port;
    [self.spinner startAnimating];
    [self waitReadyThenLoad:0 serial:serial generation:run.generation port:port];
}

// Reuse the bounded, identity-validating server probe. Both asynchronous edges
// check their load token and the latest run intent before requesting or loading.
- (BOOL)loadIsCurrent:(uint64_t)serial generation:(uint64_t)generation port:(NSInteger)port {
    WBRunCoordinator *run = WBRunCoordinator.shared;
    WBServer *server = WBServer.sharedServer;
    return !self.closing && self.isViewLoaded && self.view.window != nil &&
        WBPanelLoadIsCurrent(serial, self.loadSerial, generation, run.generation,
                             run.targetRunning, (int)server.state, (int)port, (int)server.port);
}
- (void)waitReadyThenLoad:(NSInteger)attempt serial:(uint64_t)serial
             generation:(uint64_t)generation port:(NSInteger)port {
    if (![self loadIsCurrent:serial generation:generation port:port]) {
        if (serial == self.loadSerial) [self.spinner stopAnimating];
        return;
    }
    __weak typeof(self) ws = self;
    [WBServer.sharedServer probeReady:^(BOOL ready) {
        __strong typeof(ws) self2 = ws;
        if (!self2) return;
        if (![self2 loadIsCurrent:serial generation:generation port:port]) {
            if (serial == self2.loadSerial) [self2.spinner stopAnimating];
            return;
        }
        if (ready) { [self2 loadPanelNowOnPort:port]; return; }
        if (attempt < 5) {
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.35 * NSEC_PER_SEC)),
                           dispatch_get_main_queue(), ^{
                [ws waitReadyThenLoad:attempt + 1 serial:serial generation:generation port:port];
            });
            return;
        }
        [self2.spinner stopAnimating];
        [self2 showError:@"网关未就绪，请返回主界面检查运行状态"];
    }];
}

- (void)autoStartThenLoad {
    // 面板绝不自己启内核：启停只有一个主人（主界面的电源药丸）。
    // 以前这里直接 startAsync，等于第二套意图；主界面刷新时又会把刚拉起来的内核
    // 判成「不是我要的」，于是出现「刚开面板就被停掉 / 反复重建」。
    [_spinner stopAnimating];
    [self showError:@"网关没有运行，请先回到主界面右滑启动"];
}

- (void)loadPanelNowOnPort:(NSInteger)port {
    NSString *s = [NSString stringWithFormat:@"http://127.0.0.1:%ld/panel/", (long)port];
    if (_route.length) s = [s stringByAppendingFormat:@"#%@", _route];
    [WBLog logFormat:@"[panel] load %@", s];
    [_webView loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:s]
                                           cachePolicy:NSURLRequestUseProtocolCachePolicy
                                       timeoutInterval:15]];
}

- (void)reloadPanel { [self loadPanel]; }

- (void)performCloseFromPage { [self closeSelf]; }
#pragma mark - 沉浸：页面背景与状态栏同色

// 页面底色由前端主题决定（HeroUI 用 oklch）。原生这边做两件事：
// ① 把 body 的实际颜色光栅化成 RGBA，② 用它同时刷「页面 html/body」和「WebView 底色」。
// 只有这样，状态栏那条不管由谁在画，都跟页面主体是同一个色值，不会留色带。
- (void)syncPanelBackground {
    __weak typeof(self) wself = self;
    NSString *js =
    @"(function(){"
     "function raster(c){try{var cv=document.createElement('canvas');cv.width=cv.height=1;"
       "var cx=cv.getContext('2d');cx.clearRect(0,0,1,1);cx.fillStyle=c;cx.fillRect(0,0,1,1);"
       "var d=cx.getImageData(0,0,1,1).data;if(d[3]===0)return '';"
       "return 'rgba('+d[0]+', '+d[1]+', '+d[2]+', '+(d[3]/255).toFixed(3)+')';}catch(e){return '';}}"
     "function opaque(el){var cs=getComputedStyle(el).backgroundColor;"
       "if(!cs||cs==='transparent')return '';var v=raster(cs);if(!v)return '';"
       "var m=/rgba\\(\\d+, \\d+, \\d+, ([\\d.]+)\\)/.exec(v);"
       "if(m&&parseFloat(m[1])<0.98)return '';return v;}"
     "var el=document.elementFromPoint(Math.round(innerWidth/2),2)||document.body;"
     "var v='';for(var i=0;i<8&&el;i++){v=opaque(el);if(v)break;el=el.parentElement;}"
     "if(!v)v=opaque(document.body)||opaque(document.documentElement);"
     "if(!v)return '';"
     "var st=document.getElementById('wb-immersive');"
     "if(!st){st=document.createElement('style');st.id='wb-immersive';"
       "(document.head||document.documentElement).appendChild(st);}"
     // 页面底色只留在 html：状态栏取色仍拿到同一个 v，body/#root 透明，卡片
     // 的 backdrop-filter 才能采到下面的柔光（纯色底上磨砂和实心没区别）。
     "st.textContent=':root{--wb-bg:'+v+';color-scheme:light dark;}"
       "html{background-color:'+v+' !important;}"
       "body{background-color:'+v+' !important;}';"
     "return v;})()";
    [_webView evaluateJavaScript:js completionHandler:^(id res, NSError *err) {
        typeof(self) sself = wself;
        if (!sself || ![res isKindOfClass:[NSString class]]) return;
        // 取不到就退回系统色：至少深浅方向是对的，不会白底配白条
        UIColor *c = [WBWebViewController colorFromCSS:res];
        if (!c) c = [UIColor systemBackgroundColor];
        sself.webView.opaque = NO;
        sself.webView.backgroundColor = c;
        sself.webView.scrollView.backgroundColor = c;
        sself.view.backgroundColor = c;
        sself.panelIsLight = [WBWebViewController isLightColor:c];
        [sself setNeedsStatusBarAppearanceUpdate];
        [WBLog logFormat:@"[panel] bg %@ light=%d", res, (int)sself.panelIsLight];
    }];
}

// 把页面实际取色情况落盘，用来核对「状态栏那条到底是谁在画」。
- (void)dumpPanelDiag {
    NSString *js =
    @"JSON.stringify({"
     "body:getComputedStyle(document.body).backgroundColor,"
     "html:getComputedStyle(document.documentElement).backgroundColor,"
     "var:(document.documentElement.style.getPropertyValue('--wb-bg')||''),"
     "css:(document.getElementById('wb-immersive')||{}).textContent||'',"
     "top:(function(){var a=[],e=document.elementFromPoint(Math.round(innerWidth/2),3);"
       "while(e&&a.length<4){var r=e.getBoundingClientRect();"
       "a.push(e.tagName+'|'+(e.className||'').toString().slice(0,28)+'|'+"
       "getComputedStyle(e).backgroundColor+'|y'+Math.round(r.y)+'h'+Math.round(r.height));"
       "e=e.parentElement;}return a;})()})";
    [_webView evaluateJavaScript:js completionHandler:^(id res, NSError *err) {
        if (![res isKindOfClass:[NSString class]]) return;
        NSString *dir = [NSSearchPathForDirectoriesInDomains(NSApplicationSupportDirectory, NSUserDomainMask, YES).firstObject
                         stringByAppendingPathComponent:@"raccoon"];
        [[NSFileManager defaultManager] createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:nil];
        [[res dataUsingEncoding:NSUTF8StringEncoding]
            writeToFile:[dir stringByAppendingPathComponent:@"panel-diag.json"] atomically:YES];
        [WBLog logFormat:@"[panel] diag %@", res];
    }];
}

+ (UIColor *)colorFromCSS:(NSString *)css {
    if (css.length == 0) return nil;
    NSCharacterSet *nonDigits = [[NSCharacterSet characterSetWithCharactersInString:@"0123456789."] invertedSet];
    NSMutableArray<NSNumber *> *v = [NSMutableArray array];
    for (NSString *tok in [css componentsSeparatedByString:@","]) {
        NSString *t = [tok stringByTrimmingCharactersInSet:nonDigits];
        if (t.length) [v addObject:@(t.doubleValue)];
    }
    if (v.count < 3) return nil;
    CGFloat a = v.count > 3 ? v[3].doubleValue : 1.0;
    return [UIColor colorWithRed:v[0].doubleValue / 255.0
                           green:v[1].doubleValue / 255.0
                            blue:v[2].doubleValue / 255.0
                           alpha:a];
}

+ (BOOL)isLightColor:(UIColor *)c {
    CGFloat r = 0, g = 0, b = 0, a = 0;
    if (![c getRed:&r green:&g blue:&b alpha:&a]) return YES;
    return (0.299 * r + 0.587 * g + 0.114 * b) > 0.6;
}

- (UIStatusBarStyle)preferredStatusBarStyle {
    // 固定 Default：系统按自身外观决定黑/白字符，永远不会和背景撞色。
    // 之前按 traitCollection 算，modal 里 trait 偶尔不更新 → 浅色下冒出白字。
    return UIStatusBarStyleDefault;
}

- (void)closeSelf {
    self.closing = YES;
    ++self.loadSerial;
    [self.webView stopLoading];
    [self.spinner stopAnimating];
    [self dismissViewControllerAnimated:YES completion:nil];
}

- (void)observeValueForKeyPath:(NSString *)keyPath
                      ofObject:(id)object
                        change:(NSDictionary *)change
                       context:(void *)context {
    if ([keyPath isEqualToString:@"estimatedProgress"]) {
        CGFloat p = _webView.estimatedProgress;
        _progress.progress = p;
        _progress.hidden = p >= 1.0;
    }
}

#pragma mark - WKNavigationDelegate

- (void)webView:(WKWebView *)webView didStartProvisionalNavigation:(WKNavigation *)nav {
    [_spinner startAnimating];
    _progress.hidden = NO;
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)nav {
    // 自检：把 DOM 里按钮是否就位写进日志，排查「点了没反应」不用再猜。
    [webView evaluateJavaScript:@"JSON.stringify({menu:!!document.getElementById('btnMenu'),btn:document.querySelectorAll('button').length,icons:document.querySelectorAll('.icon-btn').length,openDrawer:typeof openDrawer,href:location.href})"
              completionHandler:^(id r, NSError *e) {
        [WBLog logFormat:@"[panel-js] DOM %@ err=%@", r ?: @"nil", e.localizedDescription ?: @"-"];
    }];
    _retriedLoad = NO;       // 这次成功加载了，下次再断可以重新自动重试一轮
    self.reloadCount = 0;
    [_spinner stopAnimating];
    _progress.hidden = YES;
    [WBLog logFormat:@"[panel] finish %@", webView.URL.absoluteString];
    [self injectPageChrome];
    // React 首帧可能晚于 didFinish：连续补取几次，取到就停
    [self syncPanelBackground];
    __weak typeof(self) wself = self;
    for (NSNumber *d in @[@0.6, @1.6, @3.0]) {
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(d.doubleValue * NSEC_PER_SEC)),
                       dispatch_get_main_queue(), ^{ [wself syncPanelBackground]; [wself dumpPanelDiag]; });
    }
}

// 网页全屏：不挂原生顶栏。页面头部原来那个「深浅色切换」开关，主题跟随系统后已无意义，
// 直接把它改造成红色电源键——点一下关闭网页面板，位置和尺寸都保持原样，不新增控件。
- (void)injectPageChrome {
    // 只做「系统明暗切换后重载一次」。绝不改页面 DOM：原来用 innerHTML 替换
    // 页面头部按钮的子节点，React 下次 reconcile 会对已不存在的子节点 removeChild
    // → NotFoundError → 整页跳到 error boundary（用户看到的就是白屏）。
    // 关闭入口改成下面的原生悬浮按钮，不再依赖页面里的按钮。
    NSString *js =
    @"(function(){"
     "if(window.__wbChromeV3){return;}window.__wbChromeV3=1;"
     // 原生 ✕ 悬浮在右上角（36×36，内缩 14pt）：页面 header 右侧那排按钮
     //（主题/刷新余额/添加账号）会被它盖住。只加一条 CSS 把 header 右侧内容
     // 左移，DOM 结构一点不动（innerHTML 那种改法会让 React reconcile 抛错白屏）。
     "if(!document.getElementById('wb-native-inset')){"
       "var st=document.createElement('style');st.id='wb-native-inset';"
       "st.textContent='.appbar-row{padding-right:56px !important}';"
       "(document.head||document.documentElement).appendChild(st);}"
     "var mq=matchMedia('(prefers-color-scheme: dark)');"
     "if(mq.addEventListener)mq.addEventListener('change',function(){"
       "var now=Date.now();if(now-(window.__wbLastReload||0)<1500)return;"
       "window.__wbLastReload=now;location.reload();});"
     "})();";
    [_webView evaluateJavaScript:js completionHandler:nil];
}

- (void)installCloseButton {
    if (_closeButton) return;
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    b.translatesAutoresizingMaskIntoConstraints = NO;
    UIImage *icon = [UIImage systemImageNamed:@"xmark"];
    [b setImage:icon forState:UIControlStateNormal];
    _closeButton = b;
    [self updateCloseButtonAppearance];
    b.layer.cornerRadius = 18;
    b.layer.cornerCurve = kCACornerCurveContinuous;
    b.accessibilityLabel = @"关闭";
    [b addTarget:self action:@selector(closeSelf) forControlEvents:UIControlEventTouchUpInside];
    [self.view addSubview:b];
    [NSLayoutConstraint activateConstraints:@[
        [b.trailingAnchor constraintEqualToAnchor:self.view.safeAreaLayoutGuide.trailingAnchor constant:-14],
        [b.topAnchor constraintEqualToAnchor:self.view.safeAreaLayoutGuide.topAnchor constant:8],
        [b.widthAnchor constraintEqualToConstant:36],
        [b.heightAnchor constraintEqualToConstant:36],
    ]];

    [self updateCloseButtonAppearance];
}

// 外观切换必须重算配色：否则深色时期创建的浅色玻璃底会在浅色页面上彻底看不见
// （用户看到的就是「切浅色后叉不见了，退出重进才有」）。
- (void)updateCloseButtonAppearance {
    if (!_closeButton) return;
    BOOL dark = (self.traitCollection.userInterfaceStyle == UIUserInterfaceStyleDark);
    _closeButton.tintColor = [UIColor whiteColor];
    _closeButton.backgroundColor = dark ? [UIColor colorWithWhite:1 alpha:0.26]
                                      : [UIColor colorWithWhite:0 alpha:0.46];
    _closeButton.layer.borderWidth = 1.0 / [UIScreen mainScreen].scale;
    _closeButton.layer.borderColor = [UIColor colorWithWhite:1 alpha:(dark ? 0.42 : 0.30)].CGColor;
}

- (void)traitCollectionDidChange:(UITraitCollection *)previousTraitCollection {
    [super traitCollectionDidChange:previousTraitCollection];
    if (previousTraitCollection &&
        previousTraitCollection.userInterfaceStyle != self.traitCollection.userInterfaceStyle) {
        [self updateCloseButtonAppearance];
    }
}

- (void)webView:(WKWebView *)webView
didFailProvisionalNavigation:(WKNavigation *)nav
      withError:(NSError *)error {
    [_spinner stopAnimating];
    [WBLog logFormat:@"[panel] FAIL %@ code=%ld", error.localizedDescription, (long)error.code];

    if (self.closing || error.code == NSURLErrorCancelled) return;
    // 连接失败仅按当前运行意图重新探测一次，不从面板启动内核。
    BOOL unreachable = (error.code == NSURLErrorCannotConnectToHost ||
                        error.code == NSURLErrorNetworkConnectionLost ||
                        error.code == NSURLErrorTimedOut ||
                        error.code == NSURLErrorCannotFindHost);
    if (unreachable && !_retriedLoad) {
        _retriedLoad = YES;
        _port = 0;
        [self loadPanel];
        return;
    }
    [self showError:[NSString stringWithFormat:@"加载失败：%@", error.localizedDescription]];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView {
    // WebContent 进程被 iOS 回收（内存压力）时会白屏，需要重载；
    // 但无限自愈会每次吃掉几十上百 MB，几次后被 jetsam 杀掉 = 「进网页就闪退」。
    if (self.reloadCount >= 2) {
        [WBLog logFormat:@"[panel] WebContent 连续终止 %ld 次，停止自愈", (long)self.reloadCount];
        [self showError:@"页面进程已被系统回收（内存不足），请关闭面板后重开"];
        return;
    }
    self.reloadCount += 1;
    [WBLog logFormat:@"[panel] WebContent 进程终止，第 %ld 次重载", (long)self.reloadCount];
    [self loadPanel];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)nav withError:(NSError *)error {
    [_spinner stopAnimating];
}

- (void)showError:(NSString *)msg {
    // 面板已经关掉、或在 present 别的 VC 时硬调 present 会被 UIKit 丢弃，
    // 某些系统版本直接抛 NSInternalInconsistencyException。
    if (!self.isViewLoaded || self.view.window == nil || self.presentedViewController) return;
    UIAlertController *a = [UIAlertController alertControllerWithTitle:@"网页面板"
                                                              message:msg
                                                       preferredStyle:UIAlertControllerStyleAlert];
    [a addAction:[UIAlertAction actionWithTitle:@"重试" style:UIAlertActionStyleDefault
                                       handler:^(UIAlertAction *x) { [self loadPanel]; }]];
    [a addAction:[UIAlertAction actionWithTitle:@"关闭" style:UIAlertActionStyleCancel
                                       handler:^(UIAlertAction *x) { [self closeSelf]; }]];
    [self presentViewController:a animated:YES completion:nil];
}

- (void)dealloc {
    @try { [_webView removeObserver:self forKeyPath:@"estimatedProgress"]; } @catch (__unused NSException *e) {}
    // script message handler 被 userContentController 强持有，不摘会跟着 configuration 一直活着。
    @try { [_webView.configuration.userContentController removeScriptMessageHandlerForName:@"wbclose"]; }
    @catch (__unused NSException *e) {}
}

@end

@implementation WBStatusNavController
- (UIViewController *)childForStatusBarStyle { return self.topViewController; }
- (UIViewController *)childForStatusBarHidden { return self.topViewController; }
@end
