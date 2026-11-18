#define _POSIX_C_SOURCE 200809L
#include "../WBLogWriter.h"
#include <assert.h>
#include <dirent.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
static int fault, calls, opens, attaches, closes;
static int removePath(const char *p) { ++calls; if (fault==1) {errno=EACCES;return -1;} return unlink(p); }
static int movePath(const char *p,const char *q) { ++calls; if (fault==2 || (fault==4 && opens)) {errno=EACCES;return -1;} return rename(p,q); }
static int openPath(const char *p,int flags,mode_t mode) { ++calls;++opens; if(fault==3||fault==4){errno=EMFILE;return -1;} return open(p,flags,mode); }
static int closeFD(int fd) { ++calls;++closes; return close(fd); }
static void attachFD(int fd) { ++calls;++attaches;assert(fcntl(fd,F_GETFD)>=0); }
static int fdCount(void) {
    DIR *dir=opendir("/proc/self/fd");assert(dir);int n=0;struct dirent *ent;
    while((ent=readdir(dir))) if(strcmp(ent->d_name,".") && strcmp(ent->d_name,"..")) ++n;
    closedir(dir);return n;
}
int main(void) {
    char dir[]="/tmp/raccoon-log-XXXXXX";assert(mkdtemp(dir));
    char path[256],rotated[256];snprintf(path,sizeof(path),"%s/current",dir);snprintf(rotated,sizeof(rotated),"%s/old",dir);
    WBLogFileOps ops={removePath,movePath,openPath,closeFD,attachFD};
    int fd=open(path,O_CREAT|O_WRONLY|O_APPEND,0600);assert(fd>=0);assert(ftruncate(fd,3*1024*1024)==0);
    int baseline=fdCount(),original=fd;
    for(fault=1;fault<=3;++fault) {
        for(int i=0;i<100;++i) {
            calls=opens=attaches=closes=0;
            WBLogRotateResult r=WBLogRotate(&fd,path,rotated,&ops);
            assert((int)r.stage==fault && r.error && !r.rollbackError);
            assert(fd==original && !attaches && !closes && calls<=4 && opens<=1);
            assert(fdCount()==baseline);
            assert(WBLogWriteBytes(fd,"still processing queue\n",23)==0);
        }
    }
    // Open failure plus failed rollback retains the writer on the old inode.
    fault=4;calls=opens=attaches=closes=0;
    WBLogRotateResult r=WBLogRotate(&fd,path,rotated,&ops);
    assert(r.stage==WBLogRotateOpen && r.rollbackError && fd==original);
    assert(fdCount()==baseline && WBLogWriteBytes(fd,"alive\n",6)==0);
    for(int i=0;i<100;++i) {
        calls=opens=attaches=closes=0;
        r=WBLogRotate(&fd,path,rotated,&ops);
        assert(r.stage==WBLogRotateMove && calls==0 && fd==original);
        assert(access(rotated,F_OK)==0 && fdCount()==baseline);
        assert(WBLogWriteBytes(fd,"alive\n",6)==0);
    }
    assert(rename(rotated,path)==0);
    fault=0;calls=opens=attaches=closes=0;
    r=WBLogRotate(&fd,path,rotated,&ops);
    assert(r.stage==WBLogRotateOK && fd!=original && opens==1 && attaches==1 && closes==1);
    assert(fcntl(original,F_GETFD)<0 && errno==EBADF && fdCount()==baseline);
    // Production's rotation note uses this same low-level write; it never calls
    // rotation or opens another fd, even if the new file is already oversized.
    assert(ftruncate(fd,3*1024*1024)==0);int before=calls;
    assert(WBLogWriteBytes(fd,"rotation note\n",14)==0 && calls==before);
    assert(fdCount()==baseline);
    close(fd);unlink(path);unlink(rotated);rmdir(dir);
    puts("PASS production POSIX log adapter: 300 remove/move/open failures, rollback failure, old writer usable, bounded calls, FD stable, direct note, recovery");
    return 0;
}
