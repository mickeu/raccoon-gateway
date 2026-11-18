#import <Foundation/Foundation.h>

// 账号池：读写 /panel/api/accounts。
//
// 网关口子只认一份 raw JSON（phones 数组 + 可选共用 password），
// 所以这里改账号一律「读全量 → 改 → 整份写回」，不依赖网关有没有增量接口。
@interface WBAccounts : NSObject

// 手机号掩码：138****8000。原号用于读写，展示只用掩码后的结果。
+ (NSString *)mask:(NSString *)phone;

// 从 raw JSON 里取手机号列表（兼容 phones:["138..."] 与 accounts:[{phone:...}] 两种写法）。
+ (NSArray<NSString *> *)phonesFromRaw:(NSString *)raw;

// 拉当前账号池。phones 为空数组表示还没配。
+ (void)fetchPhones:(void (^)(NSArray<NSString *> *phones, NSString *errorMessage))completion;

// 追加账号（自动去重）。password 传 nil/空表示沿用现有共用密码。
+ (void)addPhones:(NSArray<NSString *> *)phones
         password:(NSString *)password
       completion:(void (^)(BOOL ok, NSString *errorMessage))completion;

// 按索引删除（索引对应 fetchPhones 返回的顺序）。
+ (void)removePhoneAtIndex:(NSUInteger)index
                completion:(void (^)(BOOL ok, NSString *errorMessage))completion;

// 把用户输入的行（支持逗号/中文逗号/分号/空格/换行分隔）拆成干净的手机号。
+ (NSArray<NSString *> *)parseInput:(NSString *)text;

@end
