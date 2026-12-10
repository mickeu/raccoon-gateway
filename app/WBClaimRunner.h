// WBClaimRunner.h — 用宿主里的 WKWebView 完成「需要验证码」的每日积分领取。
//
// Go 内核把任务写进 claim_queue.json，这里每 4 秒扫一次，用真实页面上下文
// 打开工作台并点官方页面的「领取」按钮，让阿里云验证码 SDK 无感通过，
// 结果写回 claim_results.json。
#import <Foundation/Foundation.h>

@interface WBClaimRunner : NSObject

/// App 启动时调用一次；内部自管定时器与 WebView 生命周期。
+ (void)start;

@end
