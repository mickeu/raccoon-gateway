// WBClaimRunner.m — 见头文件说明。
//
// 做法演进：一开始想点官方页面的「领取」按钮，但工作台页面不会自动弹领取框，
// 所以改成在同一个页面上下文里自己跑领取链路：
//   加载 AliyunCaptcha SDK → 注入隐藏的容器/按钮 → initAliyunCaptcha
//   → prepare 拿 claim_token → 触发验证（无感则直接回调）→ claim
// 这样不需要依赖页面 DOM 结构，验证码依然由官方 SDK 在真实 WebView 里完成。
#import "WBClaimRunner.h"
#import "WBLog.h"
#import <WebKit/WebKit.h>

@interface WBClaimRunner (WBPaths)
+ (NSString *)dataDir;
@end

static NSString *const kClaimPage = @"https://xiaohuanxiong.com/work";
static NSString *const kCookieDomain = @".xiaohuanxiong.com";
static NSInteger const kTickMs = 2000;
static NSInteger const kMaxTicks = 65;      // 130 秒上限

static void WKCookieStoreSetToken(WKHTTPCookieStore *store, NSString *token, void (^done)(void));

// WBLog 走 Go 的 fd，面板日志里看不到，另写一份文件便于排障。
static void WBClaimDebug(NSString *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    NSString *line = [[NSString alloc] initWithFormat:fmt arguments:ap];
    va_end(ap);
    NSString *path = [[WBClaimRunner dataDir] stringByAppendingPathComponent:@"claim_debug.log"];
    NSString *stamped = [NSString stringWithFormat:@"%@ %@\n", [NSDate date], line];
    NSData *d = [stamped dataUsingEncoding:NSUTF8StringEncoding];
    NSFileHandle *fh = [NSFileHandle fileHandleForWritingAtPath:path];
    if (!fh) {
        [[NSFileManager defaultManager] createFileAtPath:path contents:d attributes:nil];
    } else {
        [fh seekToEndOfFile];
        [fh writeData:d];
        [fh closeFile];
    }
}

// 页面里跑的整条领取链路。结果写进 window.__wb = {state, msg, points}。
static NSString *const kClaimJS =
@"(function(){"
" if(window.__wbStarted) return window.__wbState||'running';"
" window.__wbStarted=1;"
" var S=function(s){window.__wbState=s;};"
" var TK='__WB_TOKEN__';"
" var H={'Content-Type':'application/json','Authorization':'Bearer '+TK};"
" S('sdk');"
" (async function(){"
"  try{"
"   if(!window.initAliyunCaptcha){"
"    await new Promise(function(res,rej){var s=document.createElement('script');"
"     s.src='https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js';"
"     s.onload=res;s.onerror=function(){rej(new Error('sdk-load'));};document.head.appendChild(s);});"
"   }"
"   S('prepare');"
"   var p=await fetch('/api/web/points/v2/daily-claim/prepare',{method:'POST',credentials:'include',"
"    headers:H,body:'{}'}).then(function(r){return r.json();});"
"   var tok=p&&p.data&&p.data.claim_token;"
"   if(!tok){window.__wb={state:'no-token',msg:JSON.stringify(p).slice(0,120)};return;}"
"   var el=document.getElementById('wbCap');"
"   if(!el){el=document.createElement('div');el.id='wbCap';el.style.cssText='position:fixed;left:-9999px;top:0';document.body.appendChild(el);}"
"   var btn=document.getElementById('wbCapBtn');"
"   if(!btn){btn=document.createElement('button');btn.id='wbCapBtn';btn.style.cssText='position:fixed;left:-9999px;top:0';document.body.appendChild(btn);}"
"   var param=null;"
"   S('captcha');"
"   await new Promise(function(res,rej){"
"    try{window.initAliyunCaptcha({SceneId:'1pkmy0x3',prefix:'hk1r5l',mode:'popup',"
"      element:'#wbCap',button:'#wbCapBtn',language:'cn',"
"      captchaVerifyCallback:function(q){param=q;res();return Promise.resolve({captchaResult:true,bizResult:true});},"
"      getInstance:function(i){window.__wbInst=i;},"
"      onError:function(e){rej(new Error('captcha:'+e));}});"
"    }catch(e){rej(e);}"
"    setTimeout(function(){if(!param){try{btn.click();}catch(e){}}},600);"
"    setTimeout(function(){if(!param)rej(new Error('captcha-timeout'));},35000);"
"   });"
"   S('claim');"
"   var c=await fetch('/api/web/points/v2/daily-claim',{method:'POST',credentials:'include',"
"    headers:H,"
"    body:JSON.stringify({claim_token:tok,captcha_param:param})}).then(function(r){return r.json();});"
"   var g=(c&&c.data&&c.data.granted_points)||0;"
"   window.__wb={state:g>0?'claimed':'claim-empty',msg:JSON.stringify(c).slice(0,160),points:g};"
"  }catch(e){window.__wb={state:'error',msg:String(e).slice(0,160)};}"
" })();"
" return 'started';"
"})()";

@interface WBClaimRunner () <WKNavigationDelegate>
+ (NSString *)dataDir;
+ (NSString *)queuePath;
+ (NSString *)resultsPath;
@property (nonatomic, strong) NSMutableArray<NSDictionary *> *queue;
@property (nonatomic, strong) NSDictionary *task;
@property (nonatomic, strong) WKWebView *web;
@property (nonatomic, strong) NSTimer *timer;
@property (nonatomic, assign) BOOL busy;
@property (nonatomic, assign) NSInteger ticks;
@property (nonatomic, strong) NSString *lastState;
@end

@implementation WBClaimRunner

+ (instancetype)shared {
    static WBClaimRunner *s;
    static dispatch_once_t once;
    dispatch_once(&once, ^{ s = [[WBClaimRunner alloc] init]; });
    return s;
}

+ (void)start {
    WBClaimRunner *r = [self shared];
    r.queue = [NSMutableArray array];
    NSString *dir = [self dataDir];
    NSString *ver = [[NSBundle mainBundle] objectForInfoDictionaryKey:@"CFBundleVersion"] ?: @"?";
    [[ver dataUsingEncoding:NSUTF8StringEncoding] writeToFile:[dir stringByAppendingPathComponent:@"claim_worker"] atomically:YES];
    WBClaimDebug(@"就绪，领取器版本 %@", ver);
    NSTimer *t = [NSTimer timerWithTimeInterval:4.0 target:r selector:@selector(scan) userInfo:nil repeats:YES];
    [[NSRunLoop mainRunLoop] addTimer:t forMode:NSRunLoopCommonModes];
}

+ (NSString *)dataDir {
    NSString *base = [NSSearchPathForDirectoriesInDomains(NSApplicationSupportDirectory, NSUserDomainMask, YES) firstObject];
    NSString *dir = [base stringByAppendingPathComponent:@"raccoon"];
    [[NSFileManager defaultManager] createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:NULL];
    return dir;
}

+ (NSString *)queuePath { return [[self dataDir] stringByAppendingPathComponent:@"claim_queue.json"]; }
+ (NSString *)resultsPath { return [[self dataDir] stringByAppendingPathComponent:@"claim_results.json"]; }

- (void)scan {
    if (self.busy) return;
    NSArray *tasks = [self readJSONArray:[WBClaimRunner queuePath]];
    if (tasks.count == 0) return;
    self.queue = [tasks mutableCopy];
    self.busy = YES;
    [self runNext];
}

- (void)runNext {
    if (self.queue.count == 0) {
        [self writeJSONArray:@[] to:[WBClaimRunner queuePath]];
        self.busy = NO;
        return;
    }
    self.task = self.queue.firstObject;
    [self.queue removeObjectAtIndex:0];
    [self writeJSONArray:self.queue to:[WBClaimRunner queuePath]];
    self.ticks = 0;
    self.lastState = @"";
    [self prepareWeb];
}

- (void)prepareWeb {
    NSString *token = self.task[@"token"] ?: @"";
    if (token.length == 0) {
        [self finish:@"failed" points:0 msg:@"任务缺少 token"];
        return;
    }
    WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
    cfg.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore];
    WKWebView *w = [[WKWebView alloc] initWithFrame:CGRectMake(-10, -10, 390, 844) configuration:cfg];
    w.navigationDelegate = self;
    w.alpha = 0.02;
    UIWindow *win = UIApplication.sharedApplication.keyWindow ?: UIApplication.sharedApplication.windows.firstObject;
    [win addSubview:w];
    self.web = w;

    __weak typeof(self) weakSelf = self;
    WKCookieStoreSetToken(w.configuration.websiteDataStore.httpCookieStore, token, ^{
        __strong typeof(weakSelf) self = weakSelf;
        if (!self) return;
        WBClaimDebug(@"%@ cookie 就绪，加载工作台", self.task[@"phone"] ?: @"?");
        [w loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:kClaimPage]
                                        cachePolicy:NSURLRequestReloadIgnoringLocalCacheData
                                    timeoutInterval:30]];
        [self scheduleTick];
    });
}

- (void)tick {
    self.ticks += 1;
    if (self.ticks > kMaxTicks) {
        [self finish:@"failed" points:0 msg:[NSString stringWithFormat:@"超时（%@）", self.lastState ?: @""]];
        return;
    }
    __weak typeof(self) weakSelf = self;
    [self.web evaluateJavaScript:@"window.__wb ? JSON.stringify(window.__wb) : (window.__wbStarted ? window.__wbState : '')"
               completionHandler:^(id result, NSError *error) {
        __strong typeof(weakSelf) self = weakSelf;
        if (!self) return;
        if (error) {
            [self finish:@"failed" points:0 msg:error.localizedDescription];
            return;
        }
        NSString *s = [result isKindOfClass:[NSString class]] ? result : @"";
        self.lastState = s.length > 80 ? [s substringToIndex:80] : s;
        if (self.ticks % 5 == 0) WBClaimDebug(@"tick %ld %@", (long)self.ticks, self.lastState);
        if ([s hasPrefix:@"{"]) {
            id obj = [NSJSONSerialization JSONObjectWithData:[s dataUsingEncoding:NSUTF8StringEncoding] options:0 error:NULL];
            if ([obj isKindOfClass:[NSDictionary class]]) {
                NSString *state = obj[@"state"] ?: @"";
                NSString *msg = obj[@"msg"] ?: @"";
                double pts = [obj[@"points"] doubleValue];
                if ([state isEqualToString:@"claimed"]) {
                    [self finish:@"granted" points:pts msg:@"页面内领取成功"];
                    return;
                }
                if ([state isEqualToString:@"claim-empty"] || [state isEqualToString:@"no-token"]) {
                    [self finish:@"manual" points:0 msg:[NSString stringWithFormat:@"%@ %@", state, msg]];
                    return;
                }
                if ([state isEqualToString:@"error"]) {
                    [self finish:@"failed" points:0 msg:msg];
                    return;
                }
            }
        }
        [self scheduleTick];
    }];
}

- (void)scheduleTick {
    [self.timer invalidate];
    NSTimer *t = [NSTimer timerWithTimeInterval:(kTickMs / 1000.0) target:self selector:@selector(tick) userInfo:nil repeats:NO];
    [[NSRunLoop mainRunLoop] addTimer:t forMode:NSRunLoopCommonModes];
    self.timer = t;
}

- (void)finish:(NSString *)state points:(double)points msg:(NSString *)msg {
    [self.timer invalidate];
    self.timer = nil;
    NSDictionary *task = self.task;
    [self.web removeFromSuperview];
    self.web = nil;
    self.task = nil;
    if (task[@"id"]) {
        NSArray *old = [self readJSONArray:[WBClaimRunner resultsPath]];
        NSMutableArray *all = [old mutableCopy] ?: [NSMutableArray array];
        [all addObject:@{ @"id": task[@"id"], @"state": state, @"points": @(points), @"msg": msg ?: @"" }];
        [self writeJSONArray:all to:[WBClaimRunner resultsPath]];
        WBClaimDebug(@"%@ → %@ %@", task[@"phone"] ?: @"?", state, msg ?: @"");
    }
    [self runNext];
}

- (NSArray *)readJSONArray:(NSString *)path {
    NSData *d = [NSData dataWithContentsOfFile:path];
    if (!d) return @[];
    id obj = [NSJSONSerialization JSONObjectWithData:d options:0 error:NULL];
    return [obj isKindOfClass:[NSArray class]] ? obj : @[];
}

- (BOOL)writeJSONArray:(NSArray *)arr to:(NSString *)path {
    NSData *d = [NSJSONSerialization dataWithJSONObject:arr options:NSJSONWritingPrettyPrinted error:NULL];
    return d && [d writeToFile:path atomically:YES];
}

#pragma mark - WKNavigationDelegate

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation {
    WBClaimDebug(@"页面加载完成 %@", webView.URL.absoluteString ?: @"?");
    // 页面加载完把领取脚本注入进去；跑起来后 tick 只看 window.__wb。
    NSString *tk = self.task[@"token"] ?: @"";
    NSString *js = [kClaimJS stringByReplacingOccurrencesOfString:@"__WB_TOKEN__" withString:tk];
    [webView evaluateJavaScript:js completionHandler:^(id r, NSError *e) {
        if (e) WBClaimDebug(@"注入失败：%@", e.localizedDescription);
        else WBClaimDebug(@"注入返回：%@", r);
    }];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    WBClaimDebug(@"加载失败：%@", error.localizedDescription);
    [self finish:@"failed" points:0 msg:error.localizedDescription];
}

@end

static void WKCookieStoreSetToken(WKHTTPCookieStore *store, NSString *token, void (^done)(void)) {
    NSMutableDictionary *props = [NSMutableDictionary dictionary];
    props[NSHTTPCookieName] = @"raccoon_token";
    props[NSHTTPCookieValue] = token;
    props[NSHTTPCookieDomain] = kCookieDomain;
    props[NSHTTPCookiePath] = @"/";
    props[NSHTTPCookieSecure] = @"TRUE";
    NSHTTPCookie *cookie = [NSHTTPCookie cookieWithProperties:props];
    if (!cookie) { done(); return; }
    [store setCookie:cookie completionHandler:^{ done(); }];
}
