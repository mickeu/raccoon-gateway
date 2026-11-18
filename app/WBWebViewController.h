// WBWebViewController.h — App 内置网页面板（WKWebView）。
//
// 为什么不跳 Safari：面板是网关自己吐的本地页面（127.0.0.1:端口/panel/），
// 用内置 WebView 打开，用户停留在 App 内、切回不丢状态，观感也像原生。
#import <UIKit/UIKit.h>

NS_ASSUME_NONNULL_BEGIN

@interface WBWebViewController : UIViewController

/// port 为 0 时自动用当前网关端口。
- (instancetype)initWithPort:(NSInteger)port;

/// route 是面板 hash 路由（accounts / taskscenter / config …），nil 打开默认页。
- (instancetype)initWithPort:(NSInteger)port route:(nullable NSString *)route;

@end

/// UINavigationController 不把 preferredStatusBarStyle 转发给 topViewController，
/// 用它包一层，面板页才能自己决定状态栏字符深浅。
@interface WBStatusNavController : UINavigationController
@end

NS_ASSUME_NONNULL_END
