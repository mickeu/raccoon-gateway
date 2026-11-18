#ifndef WB_LOG_WRITER_H
#define WB_LOG_WRITER_H
#include <errno.h>
#include <fcntl.h>
#include <stddef.h>
#include <unistd.h>
#include <stdio.h>
#include <sys/stat.h>

typedef struct {
    int (*removePath)(const char *);
    int (*movePath)(const char *, const char *);
    int (*openPath)(const char *, int, mode_t);
    int (*closeFD)(int);
    void (*attachFD)(int);
} WBLogFileOps;
typedef enum { WBLogRotateOK, WBLogRotateRemove, WBLogRotateMove, WBLogRotateOpen } WBLogRotateStage;
typedef struct { WBLogRotateStage stage; int error, rollbackError; } WBLogRotateResult;
static inline int WBLogOpenPath(const char *p, int flags, mode_t mode) { return open(p, flags, mode); }
// Called only on the native serial log queue. On any failure the original fd
// stays owned, open and usable. No callback into the high-level logging path.
static inline WBLogRotateResult WBLogRotate(int *writer, const char *path,
                                          const char *rotated, const WBLogFileOps *ops) {
    WBLogRotateResult result = { WBLogRotateOK, 0, 0 };
    struct stat source, current;
    if (stat(path, &source) != 0 || fstat(*writer, &current) != 0) {
        result.stage = WBLogRotateMove; result.error = errno; return result;
    }
    if (source.st_dev != current.st_dev || source.st_ino != current.st_ino) {
        result.stage = WBLogRotateMove; result.error = ESTALE; return result;
    }
    if (ops->removePath(rotated) != 0 && errno != ENOENT) {
        result.stage = WBLogRotateRemove; result.error = errno; return result;
    }
    if (ops->movePath(path, rotated) != 0) {
        result.stage = WBLogRotateMove; result.error = errno; return result;
    }
    int next = ops->openPath(path, O_WRONLY | O_CREAT | O_APPEND, 0644);
    if (next < 0) {
        result.stage = WBLogRotateOpen; result.error = errno;
        // Restore the source pathname if possible. Even rollback failure cannot
        // invalidate the old writer (it continues pointing to the rotated inode).
        if (ops->movePath(rotated, path) != 0) result.rollbackError = errno;
        return result;
    }
    int old = *writer;
    *writer = next;
    ops->attachFD(next); // synchronous borrowed fd; Go owns its dup
    if (old >= 0) ops->closeFD(old);
    return result;
}
static inline int WBLogWriteBytes(int fd, const char *bytes, size_t len) {
    size_t off = 0;
    while (off < len) {
        ssize_t n = write(fd, bytes + off, len - off);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) return n < 0 ? errno : EIO;
        off += (size_t)n;
    }
    return 0;
}
#endif
