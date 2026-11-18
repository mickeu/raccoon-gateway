// WBCreditDetail.h — 今日积分详情卡（液态玻璃）。
#import <UIKit/UIKit.h>

/// 传入 /panel/api/credit_today 的 JSON（NSDictionary），nil 表示暂无数据。
@interface WBCreditDetail : UIViewController
+ (instancetype)detailWithData:(NSDictionary *)data;
@end
