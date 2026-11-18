// WBLog.m — 日志落盘与读取（见 WBLog.h）。
#import "WBLog.h"
#import <fcntl.h>
#import <sys/stat.h>
#import <unistd.h>
#import "libwbgateway.h"
#import "WBLogWriter.h"

static NSString *s_writerError;
static void WBLogAttachFD(int fd) { WBG_SetLogFD(fd); }
static const WBLogFileOps s_fileOps = { unlink, rename, WBLogOpenPath, close, WBLogAttachFD };

static const NSUInteger kMaxLogBytes = 2 * 1024 * 1024; // 2MB 轮转

static dispatch_queue_t WBLogQueue(void) {
    static dispatch_queue_t q;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        q = dispatch_queue_create("com.mickeu.wbgateway.log", DISPATCH_QUEUE_SERIAL);
    });
    return q;
}

// 当前 fd（只在 WBLogQueue 上读写）。
static int s_fd = -1;

@implementation WBLog

+ (NSString *)logPath {
    NSArray<NSString *> *dirs = NSSearchPathForDirectoriesInDomains(NSCachesDirectory, NSUserDomainMask, YES);
    return [dirs.firstObject stringByAppendingPathComponent:@"wbgw.log"];
}

+ (NSString *)rotatedPath {
    return [[self logPath] stringByAppendingString:@".1"];
}

// 在队列上打开 fd（已打开则直接返回）。
+ (int)openFDLocked {
    if (s_fd >= 0) return s_fd;
    NSString *path = [self logPath];
    s_fd = open(path.fileSystemRepresentation, O_WRONLY | O_CREAT | O_APPEND, 0644);
    return s_fd;
}

// 轮转（队列上调用）：旧文件 → wbgw.log.1，新建空文件，新 fd 注入 Go。
// 注入在本串行队列上同步完成；Go 在返回前 dup 新 fd 并释放自己的旧副本。
// 宿主随后只关闭自己持有的旧 fd，无延迟回调，也不会关闭已被复用的数字。
+ (void)rotateLocked {
    NSString *path = [self logPath];
    NSString *rotated = [self rotatedPath];
    WBLogRotateResult result = WBLogRotate(&s_fd, path.fileSystemRepresentation,
                                           rotated.fileSystemRepresentation, &s_fileOps);
    if (result.stage != WBLogRotateOK) {
        s_writerError = [NSString stringWithFormat:@"日志轮转失败 stage=%d errno=%d rollback=%d",
                         result.stage, result.error, result.rollbackError];
        return;
    }
    s_writerError = nil;
    // Direct write only, after old fd was closed; never re-enter size checking.
    const char *note = "--- 日志轮转：旧日志已移到 wbgw.log.1 ---\n";
    int err = WBLogWriteBytes(s_fd, note, strlen(note));
    if (err) s_writerError = [NSString stringWithFormat:@"日志写入失败 errno=%d", err];
}

// 写一行（队列上调用，fd 已打开）。
+ (void)logLineLocked:(NSString *)line {
    int fd = [self openFDLocked];
    if (fd < 0) return;
    // 轮转检查：写之前看大小。
    struct stat st;
    if (fstat(fd, &st) == 0 && (NSUInteger)st.st_size > kMaxLogBytes) {
        [self rotateLocked];
        fd = s_fd;
        if (fd < 0) return;
    }
    static NSDateFormatter *fmt = nil;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        fmt = [[NSDateFormatter alloc] init];
        fmt.dateFormat = @"yyyy-MM-dd HH:mm:ss";
        fmt.locale = [[NSLocale alloc] initWithLocaleIdentifier:@"en_US_POSIX"];
    });
    NSString *full = [NSString stringWithFormat:@"[%@] %@\n", [fmt stringFromDate:[NSDate date]], line];
    const char *bytes = full.UTF8String;
    size_t len = strlen(bytes);
    int err = WBLogWriteBytes(fd, bytes, len);
    if (err) s_writerError = [NSString stringWithFormat:@"日志写入失败 errno=%d", err];
}

+ (NSString *)writerError {
    __block NSString *message;
    dispatch_sync(WBLogQueue(), ^{ message = s_writerError; });
    return message;
}

+ (void)logMessage:(NSString *)message {
    if (!message) return;
    dispatch_async(WBLogQueue(), ^{
        [self logLineLocked:message];
    });
}

+ (void)logFormat:(NSString *)format, ... {
    va_list args;
    va_start(args, format);
    NSString *msg = [[NSString alloc] initWithFormat:format arguments:args];
    va_end(args);
    [self logMessage:msg];
}

+ (void)attachToGo {
    dispatch_sync(WBLogQueue(), ^{
        int fd = [self openFDLocked];
        if (fd >= 0) WBG_SetLogFD(fd);
    });
}

+ (NSArray<NSString *> *)tailLines:(NSUInteger)count {
    __block NSArray<NSString *> *result = @[];
    dispatch_sync(WBLogQueue(), ^{
        NSString *path = [self logPath];
        NSData *data = [NSData dataWithContentsOfFile:path];
        if (!data.length) return;
        NSString *text = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        if (!text) return;
        NSArray<NSString *> *lines = [text componentsSeparatedByString:@"\n"];
        NSMutableArray<NSString *> *nonEmpty = [NSMutableArray array];
        for (NSString *l in lines) {
            if (l.length) [nonEmpty addObject:l];
        }
        NSUInteger n = MIN(count, nonEmpty.count);
        if (n) result = [nonEmpty subarrayWithRange:NSMakeRange(nonEmpty.count - n, n)];
    });
    return result;
}

@end

void wb_log_attach(void) {
    [WBLog attachToGo];
}

NSArray<NSString *> *wb_log_tail(NSUInteger count) {
    return [WBLog tailLines:count];
}

void wb_log_msg(const char *msg) {
    if (!msg) return;
    [WBLog logMessage:[NSString stringWithUTF8String:msg]];
}
