/* Source-only UDP authority primitive. Not wired into the loaded helper. */
#ifndef T2_MATCHED_UDP_INDEPENDENT_LOCK_PROTO_H
#define T2_MATCHED_UDP_INDEPENDENT_LOCK_PROTO_H
#include <errno.h>
#include <dirent.h>
#include <fcntl.h>
#include <limits.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

struct udp_independent_lock {
    int dir_fd, lock_fd;
    int held, consumed, poisoned;
    dev_t dir_dev, lock_dev, identity_dev;
    ino_t dir_ino, lock_ino, identity_ino;
    char path[192], identity[256];
};
#define UDP_LOCK_INITIALIZER {.dir_fd=-1,.lock_fd=-1}

static int udp_lock_decimal(const char *s, uint64_t *out) {
    if (!s || !*s) return -1;
    uint64_t n=0;
    for (const unsigned char *p=(const unsigned char *)s; *p; ++p) {
        if (*p<'0' || *p>'9' || n>(UINT64_MAX-(uint64_t)(*p-'0'))/10)
            return -1;
        n=n*10+(uint64_t)(*p-'0');
    }
    *out=n; return 0;
}

static int udp_lock_owned_stat(const struct stat *s, mode_t mode) {
    return S_ISREG(s->st_mode) && s->st_uid==0 && s->st_gid==0 &&
           (s->st_mode&07777)==mode && s->st_nlink==1;
}

static int udp_lock_close(struct udp_independent_lock *a) {
    if (a->held) return -1;
    if (a->lock_fd>=0) close(a->lock_fd);
    if (a->dir_fd>=0) close(a->dir_fd);
    a->lock_fd=a->dir_fd=-1; a->held=0;
    return 0;
}

static int udp_lock_single_thread(void) {
    DIR *tasks=opendir("/proc/self/task");
    if (!tasks) return -1;
    unsigned count=0; struct dirent *entry; int ok=0;
    errno=0;
    while ((entry=readdir(tasks))!=NULL) {
        uint64_t tid;
        if (udp_lock_decimal(entry->d_name,&tid)) continue;
        if (++count>1) { ok=-1; break; }
        errno=0;
    }
    if (!entry && errno) ok=-1;
    if (closedir(tasks)) ok=-1;
    return count==1 ? ok : -1;
}

/* Any inherited descriptor for the same inode could refer to the
 * watcher's open file description. Reject all aliases, not just FD9. */
static int udp_lock_no_inherited_alias(const struct udp_independent_lock *a) {
    DIR *fds=opendir("/proc/self/fd");
    if (!fds) return -1;
    unsigned scanned=0; int ok=0;
    struct dirent *entry;
    errno=0;
    while ((entry=readdir(fds))!=NULL) {
        if (++scanned>4096) { ok=-1; break; }
        uint64_t number;
        if (udp_lock_decimal(entry->d_name,&number)) continue;
        if (number>INT_MAX) { ok=-1; break; }
        int fd=(int)number;
        if (fd==a->lock_fd || fd==a->dir_fd || fd==dirfd(fds)) continue;
        struct stat st;
        if (fstat(fd,&st)) { ok=-1; break; }
        if (st.st_dev==a->lock_dev && st.st_ino==a->lock_ino) {
            ok=-1; break;
        }
        errno=0;
    }
    if (!entry && errno) ok=-1;
    if (closedir(fds)) ok=-1;
    return ok;
}

static int udp_lock_open_inner(struct udp_independent_lock *a, const char *nonce,
                               const char *boot) {
    if (a->consumed || a->held || a->poisoned ||
        a->dir_fd!=-1 || a->lock_fd!=-1) return -1;
    a->consumed=1;
    if (!nonce || strlen(nonce)!=32 || !boot || strlen(boot)!=36 ||
        udp_lock_single_thread()) return -1;
    for (const char *p=nonce; *p; ++p)
        if (!((*p>='0' && *p<='9') || (*p>='a' && *p<='f'))) return -1;
    /* The launcher closes FD9. Inheriting its flock OFD would bypass
     * contention and LOCK_UN could unlock the watcher. */
    if (fcntl(9,F_GETFD)>=0 || errno!=EBADF) return -1;
    int n=snprintf(a->path,sizeof(a->path),
                   "/tmp/run/wmesh-matched-service-v1-root-%s",nonce);
    if (n<0 || n>=(int)sizeof(a->path)) return -1;
    a->dir_fd=open(a->path,O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC);
    struct stat dir,path,lock,lock_path,id;
    if (a->dir_fd<0 || fstat(a->dir_fd,&dir) || lstat(a->path,&path) ||
        !S_ISDIR(dir.st_mode) || !S_ISDIR(path.st_mode) ||
        dir.st_uid || dir.st_gid || (dir.st_mode&07777)!=0700 ||
        dir.st_dev!=path.st_dev || dir.st_ino!=path.st_ino) return -1;
    a->dir_dev=dir.st_dev; a->dir_ino=dir.st_ino;
    int fd=openat(a->dir_fd,"tx.lock.identity",
                  O_RDONLY|O_NONBLOCK|O_NOFOLLOW|O_CLOEXEC);
    if (fd<0 || fstat(fd,&id) || !udp_lock_owned_stat(&id,0600)) {
        if (fd>=0) close(fd); return -1;
    }
    a->identity_dev=id.st_dev; a->identity_ino=id.st_ino;
    char line[256], extra_byte;
    ssize_t got=read(fd,line,sizeof(line)-1);
    int eof=(got>0 && read(fd,&extra_byte,1)==0);
    close(fd);
    if (got<=0 || got>=(ssize_t)sizeof(line) || line[got-1]!='\n' ||
        !eof) return -1;
    line[got-1]=0;
    char b[64],nn[40],sd[32],si[32],ld[32],li[32],extra;
    if (sscanf(line,"%63s %39s %31s %31s %31s %31s %c",
               b,nn,sd,si,ld,li,&extra)!=6 ||
        strcmp(b,boot) || strcmp(nn,nonce)) return -1;
    uint64_t sdv,siv,ldv,liv;
    if (udp_lock_decimal(sd,&sdv) || udp_lock_decimal(si,&siv) ||
        udp_lock_decimal(ld,&ldv) || udp_lock_decimal(li,&liv) ||
        sdv!=(uint64_t)dir.st_dev || siv!=(uint64_t)dir.st_ino) return -1;
    char canonical[256];
    n=snprintf(canonical,sizeof(canonical),"%s %s %llu %llu %llu %llu",
               boot,nonce,(unsigned long long)sdv,(unsigned long long)siv,
               (unsigned long long)ldv,(unsigned long long)liv);
    if (n<0 || n>=(int)sizeof(canonical) || strcmp(line,canonical)) return -1;
    memcpy(a->identity,line,(size_t)got);
    a->lock_fd=openat(a->dir_fd,"tx.lock",
                      O_RDWR|O_NONBLOCK|O_NOFOLLOW|O_CLOEXEC);
    if (a->lock_fd<0 || fstat(a->lock_fd,&lock) ||
        fstatat(a->dir_fd,"tx.lock",&lock_path,AT_SYMLINK_NOFOLLOW) ||
        !udp_lock_owned_stat(&lock,0600) ||
        lock.st_dev!=lock_path.st_dev || lock.st_ino!=lock_path.st_ino ||
        ldv!=(uint64_t)lock.st_dev || liv!=(uint64_t)lock.st_ino) return -1;
    a->lock_dev=lock.st_dev; a->lock_ino=lock.st_ino;
    if (udp_lock_no_inherited_alias(a)) return -1;
    return 0;
}

static int udp_lock_open(struct udp_independent_lock *a, const char *nonce,
                         const char *boot) {
    /* Caller must initialize exactly once with UDP_LOCK_INITIALIZER. A
     * rejected reuse never closes descriptors belonging to that caller. */
    if (!a || a->consumed || a->held || a->poisoned ||
        a->dir_fd!=-1 || a->lock_fd!=-1) return -1;
    int rc=udp_lock_open_inner(a,nonce,boot);
    if (rc) udp_lock_close(a);
    return rc;
}

/* A new openat creates a distinct open file description. All caller
 * authority checks and sendto must execute between these calls. */
static int udp_lock_drop(struct udp_independent_lock *a);
static int udp_lock_take(struct udp_independent_lock *a) {
    struct stat fd,path,dir,dir_path,id,id_path;
    if (!a->consumed || a->held || a->poisoned ||
        a->lock_fd<0 || a->dir_fd<0 || udp_lock_single_thread()) return -1;
    if (flock(a->lock_fd,LOCK_EX|LOCK_NB)) return -1;
    a->held=1;
    if (fstat(a->lock_fd,&fd) ||
        fstatat(a->dir_fd,"tx.lock",&path,AT_SYMLINK_NOFOLLOW) ||
        fstat(a->dir_fd,&dir) || lstat(a->path,&dir_path) ||
        !udp_lock_owned_stat(&fd,0600) ||
        fd.st_dev!=a->lock_dev || fd.st_ino!=a->lock_ino ||
        path.st_dev!=fd.st_dev || path.st_ino!=fd.st_ino ||
        !S_ISDIR(dir_path.st_mode) || dir_path.st_uid || dir_path.st_gid ||
        (dir_path.st_mode&07777)!=0700 ||
        dir.st_dev!=a->dir_dev || dir.st_ino!=a->dir_ino ||
        dir_path.st_dev!=a->dir_dev || dir_path.st_ino!=a->dir_ino) {
        (void)udp_lock_drop(a); return -1;
    }
    int identity_fd=openat(a->dir_fd,"tx.lock.identity",
                           O_RDONLY|O_NONBLOCK|O_NOFOLLOW|O_CLOEXEC);
    char line[256], extra;
    ssize_t got=identity_fd<0 ? -1 : read(identity_fd,line,sizeof(line)-1);
    int eof=got>0 && read(identity_fd,&extra,1)==0;
    int bad=identity_fd<0 || fstat(identity_fd,&id) ||
            fstatat(a->dir_fd,"tx.lock.identity",&id_path,
                    AT_SYMLINK_NOFOLLOW) ||
            !udp_lock_owned_stat(&id,0600) ||
            id.st_dev!=a->identity_dev || id.st_ino!=a->identity_ino ||
            id_path.st_dev!=id.st_dev || id_path.st_ino!=id.st_ino ||
            got<1 || got>=(ssize_t)sizeof(line) || line[got-1]!='\n' ||
            !eof;
    if (identity_fd>=0) close(identity_fd);
    if (bad) { (void)udp_lock_drop(a); return -1; }
    line[got-1]=0;
    if (strcmp(line,a->identity)) { (void)udp_lock_drop(a); return -1; }
    return 0;
}

static int udp_lock_drop(struct udp_independent_lock *a) {
    if (!a->held) return -1;
    if (flock(a->lock_fd,LOCK_UN)) {
        a->poisoned=1;
        return -1;
    }
    a->held=0;
    return 0;
}
#endif
