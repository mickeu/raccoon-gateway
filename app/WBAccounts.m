#import "WBAccounts.h"
#import "WBServer.h"

// Only fetchPhones publishes the index-based editing snapshot. A fresh background
// read must not silently change what a displayed row index identifies.
static NSDictionary *displayedSnapshot;
static NSString *displayedRevision;
@implementation WBAccounts

+ (NSString *)mask:(NSString *)phone {
    NSString *p = [phone stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceCharacterSet]];
    if (p.length < 7) return p ?: @"";
    return [NSString stringWithFormat:@"%@****%@", [p substringToIndex:3], [p substringFromIndex:p.length - 4]];
}

// Each read/modify/write carries its own immutable revision. Never use a global
// latest ETag: another request may have refreshed it while this edit was in flight.
+ (void)request:(NSString *)method body:(NSDictionary *)body revision:(NSString *)revision
      completion:(void (^)(NSDictionary *, NSHTTPURLResponse *, NSString *))done {
    WBServer *srv = WBServer.sharedServer;
    NSInteger port = srv.port;
    if (!srv.isRunning || port <= 0) { done(nil, nil, @"网关未启动"); return; }
    NSURL *url = [NSURL URLWithString:[NSString stringWithFormat:@"http://127.0.0.1:%ld/panel/api/accounts", (long)port]];
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url];
    req.HTTPMethod = method;
    req.cachePolicy = NSURLRequestReloadIgnoringLocalAndRemoteCacheData;
    if (body) {
        req.HTTPBody = [NSJSONSerialization dataWithJSONObject:body options:0 error:NULL];
        if (!req.HTTPBody) { done(nil, nil, @"账号内容不是合法 JSON"); return; }
        [req setValue:@"application/json" forHTTPHeaderField:@"Content-Type"];
    }
    if (revision.length) [req setValue:revision forHTTPHeaderField:@"If-Match"];
    NSString *key = srv.apiKey;
    if (key.length) [req setValue:[@"Bearer " stringByAppendingString:key] forHTTPHeaderField:@"Authorization"];
    NSURLSessionConfiguration *conf = NSURLSessionConfiguration.ephemeralSessionConfiguration;
    conf.timeoutIntervalForRequest = 15;
    conf.timeoutIntervalForResource = 20;
    NSURLSession *session = [NSURLSession sessionWithConfiguration:conf];
    [[session dataTaskWithRequest:req completionHandler:^(NSData *data, NSURLResponse *response, NSError *error) {
        [session finishTasksAndInvalidate];
        NSHTTPURLResponse *http = [response isKindOfClass:NSHTTPURLResponse.class] ? (id)response : nil;
        id value = data.length ? [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL] : nil;
        NSDictionary *json = [value isKindOfClass:NSDictionary.class] ? value : nil;
        dispatch_async(dispatch_get_main_queue(), ^{
            done(json, http, error.localizedDescription);
        });
    }] resume];
}
+ (NSMutableDictionary *)validatedRaw:(id)raw {
    if (![raw isKindOfClass:NSString.class]) return nil;
    NSData *data = [raw dataUsingEncoding:NSUTF8StringEncoding];
    id obj = [NSJSONSerialization JSONObjectWithData:data options:NSJSONReadingMutableContainers error:NULL];
    if (![obj isKindOfClass:NSDictionary.class]) return nil;
    id list = obj[@"phones"] ?: obj[@"accounts"];
    if (![list isKindOfClass:NSArray.class]) return nil;
    NSMutableArray *phones = [NSMutableArray array];
    for (id item in list) {
        id phone = obj[@"phones"] ? item : ([item isKindOfClass:NSDictionary.class] ? item[@"phone"] : item);
        if (![phone isKindOfClass:NSString.class] || ![phone length] || [phones containsObject:phone]) return nil;
        [phones addObject:phone];
    }
    NSMutableDictionary *out = [obj mutableCopy];
    [out removeObjectForKey:@"accounts"];
    out[@"phones"] = phones;
    return out;
}
+ (NSArray<NSString *> *)phonesFromRaw:(NSString *)raw {
    return [self validatedRaw:raw][@"phones"] ?: @[];
}
+ (void)readSnapshot:(void (^)(NSMutableDictionary *, NSString *, NSString *))done {
    [self request:@"GET" body:nil revision:nil completion:^(NSDictionary *json, NSHTTPURLResponse *http, NSString *error) {
        if (error || http.statusCode != 200) { done(nil,nil,error ?: @"读取账号失败"); return; }
        NSMutableDictionary *dict = [self validatedRaw:json[@"raw"]];
        if (!dict) { done(nil,nil,@"账号原数据无效，拒绝覆盖"); return; }
        // Go accountRevision returns a quoted SHA256 string in BOTH ETag and
        // JSON revision. Preserve either verbatim; do not add quotes or hash it.
        NSString *revision = [http valueForHTTPHeaderField:@"ETag"];
        if (!revision.length && [json[@"revision"] isKindOfClass:NSString.class]) revision = json[@"revision"];
        done(dict, revision, nil); // nil/empty preserves legacy headerless servers
    }];
}
+ (void)fetchPhones:(void (^)(NSArray<NSString *> *, NSString *))completion {
    [self readSnapshot:^(NSMutableDictionary *dict, NSString *revision, NSString *error) {
        @synchronized(self) {
            displayedSnapshot = error ? nil : [dict copy];
            displayedRevision = error ? nil : [revision copy];
        }
        if (completion) completion(dict[@"phones"] ?: @[], error);
    }];
}
+ (void)saveDict:(NSDictionary *)dict revision:(NSString *)revision completion:(void (^)(BOOL, NSString *))completion {
    [self request:@"POST" body:dict revision:revision completion:^(NSDictionary *json, NSHTTPURLResponse *http, NSString *error) {
        if (http.statusCode == 409) {
            @synchronized(self) { displayedSnapshot = nil; displayedRevision = nil; }
            // Refresh for the caller/UI, but NEVER reapply the old edit to the new
            // revision or issue another POST. Only a new user action may retry.
            [self readSnapshot:^(NSMutableDictionary *fresh, NSString *nextRevision, NSString *refreshError) {
                if (fresh) [NSNotificationCenter.defaultCenter postNotificationName:@"WBAccountsSnapshotChanged" object:nil
                    userInfo:@{@"phones":fresh[@"phones"] ?: @[], @"revision":nextRevision ?: @""}];
                if (completion) completion(NO, refreshError ? @"账号已被其他操作修改；刷新失败，请重新读取后再编辑" : @"账号已被其他操作修改，已刷新；请重新应用编辑");
            }];
            return;
        }
        BOOL ok = !error && http.statusCode >= 200 && http.statusCode < 300 &&
                  [json[@"ok"] respondsToSelector:@selector(boolValue)] && [json[@"ok"] boolValue];
        NSString *message = [json[@"error"] isKindOfClass:NSString.class] ? json[@"error"] : @"网关拒绝保存账号";
        if (completion) completion(ok, ok ? nil : (error ?: message));
    }];
}
+ (void)addPhones:(NSArray<NSString *> *)phones password:(NSString *)password completion:(void (^)(BOOL, NSString *))completion {
    NSArray *add = [self parseInput:[phones componentsJoinedByString:@" "]];
    if (!add.count) { if (completion) completion(NO,@"没有识别到手机号（11 位数字）"); return; }
    [self readSnapshot:^(NSMutableDictionary *dict, NSString *revision, NSString *error) {
        if (error) { if (completion) completion(NO,error); return; }
        NSMutableArray *merged = [dict[@"phones"] mutableCopy];
        for (NSString *phone in add) if (![merged containsObject:phone]) [merged addObject:phone];
        dict[@"phones"] = merged;
        if (password.length) dict[@"password"] = password;
        [self saveDict:dict revision:revision completion:completion];
    }];
}
+ (void)removePhoneAtIndex:(NSUInteger)index completion:(void (^)(BOOL, NSString *))completion {
    NSMutableDictionary *dict;
    NSString *revision;
    @synchronized(self) { dict = [displayedSnapshot mutableCopy]; revision = [displayedRevision copy]; }
    NSMutableArray *phones = [dict[@"phones"] mutableCopy];
    if (!dict || index >= phones.count) { if (completion) completion(NO,@"账号列表已变化，请重新读取后再删除"); return; }
    [phones removeObjectAtIndex:index]; dict[@"phones"] = phones;
    [self saveDict:dict revision:revision completion:completion];
}

+ (NSArray<NSString *> *)parseInput:(NSString *)text {
    if (!text.length) return @[];
    NSCharacterSet *seps = [NSCharacterSet characterSetWithCharactersInString:@",，;；、 \t\r\n"];
    NSMutableArray<NSString *> *out = [NSMutableArray array];
    for (NSString *raw in [text componentsSeparatedByCharactersInSet:seps]) {
        NSMutableString *digits = [NSMutableString string];
        for (NSUInteger i = 0; i < raw.length; i++) {
            unichar c = [raw characterAtIndex:i];
            if (c >= '0' && c <= '9') [digits appendFormat:@"%C", c];
        }
        // 容忍 +86 / 86 前缀，只留后 11 位；其余长度直接丢弃，避免把验证码之类写进池子。
        NSString *p = digits;
        if (p.length == 13 && [p hasPrefix:@"86"]) p = [p substringFromIndex:2];
        if (p.length != 11) continue;
        if (![out containsObject:p]) [out addObject:p];
    }
    return out;
}

@end
