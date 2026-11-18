// WBInputPopup.h — 玻璃输入弹窗（添加账号）与玻璃确认弹窗（账号操作确认）。
//
// 沿用 WBListPopup 的弹窗外壳：居中、CrossDissolve、遮罩 0.12、玻璃卡圆角 28、
// 宽度 = 屏宽 - 48、点遮罩关闭。不用系统 sheet 形态。
//
// v11 新增：替代 WBStatusViewController 里两处 UIAlertController（添加账号、
// 账号操作确认），系统原生白底输入框和整套玻璃断档的问题就此收口。
// toast（WBStatusViewController.m 的 toast:）不动，仍是系统 alert。
#import <UIKit/UIKit.h>

@interface WBInputPopup : UIViewController

// 单行输入（改网关地址 / API Key 这类）：一条玻璃输入条 + 取消/保存。
+ (instancetype)inputPopupWithTitle:(NSString *)title
                            message:(NSString *)message
                        placeholder:(NSString *)placeholder
                            initial:(NSString *)initial
                             secure:(BOOL)secure
                           onSubmit:(void (^)(NSString *text))onSubmit;

// 添加账号：手机号 + 密码两条玻璃输入条，底部取消/添加。
// onAdd 在点"添加"后回调（phoneText、passwordText 原样回传，
// 解析与写回由调用方做，和原来 UIAlertController 的行为一致）。
+ (instancetype)addAccountPopupWithOnAdd:(void (^)(NSString *phoneText, NSString *passwordText))onAdd;

// 确认操作：纯按钮，无输入框。onConfirm 在点确认后回调。
// confirmTitle 是确认按钮文字（如"移除"），确认按钮文字用 systemRedColor
//（破坏性操作，和原来 UIAlertActionStyleDestructive 的红色一致）。
+ (instancetype)confirmPopupWithTitle:(NSString *)title
                              message:(NSString *)message
                         confirmTitle:(NSString *)confirmTitle
                            onConfirm:(void (^)(void))onConfirm;

@end
