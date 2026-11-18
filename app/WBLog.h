// WBLog.h — 日志落盘与读取。
//
// 日志文件：Library/Caches/wbgw.log（O_APPEND 打开，Go 侧持有独立 dup，
// 写操作天然按追加顺序排队，不互相覆盖）。
// 轮转：文件超过 2MB 时把旧文件改名成 wbgw.log.1（只留 1 份），新建空文件，
// 并通过 WBG_SetLogFD 把新 fd 同步注入 Go（复制后切换 writer，释放旧副本）。
// 线程安全：所有文件操作走一条串行队列。
#import <Foundation/Foundation.h>

NS_ASSUME_NONNULL_BEGIN

@interface WBLog : NSObject

/// 写一条带时间戳的日志（文件 + 串行队列，线程安全）。
+ (void)logMessage:(NSString *)message;
+ (void)logFormat:(NSString *)format, ... NS_FORMAT_FUNCTION(1, 2);

/// 日志文件路径（Library/Caches/wbgw.log）。
+ (NSString *)logPath;

/// 在日志串行队列内同步注入；Go dup 后只拥有副本，宿主只拥有原 fd。
+ (void)attachToGo;

/// 最近一次轮转/写入错误；成功轮转后清除。
+ (nullable NSString *)writerError;

/// 读最后 N 行（非空行），供 UI 显示。
+ (NSArray<NSString *> *)tailLines:(NSUInteger)count;

@end

/// C 接口（给 Go 桥接与 C 代码用）。
void wb_log_attach(void);
NSArray<NSString *> *wb_log_tail(NSUInteger count);
void wb_log_msg(const char *msg);

NS_ASSUME_NONNULL_END
