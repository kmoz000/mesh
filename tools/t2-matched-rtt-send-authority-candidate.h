/* SOURCE CANDIDATE ONLY: native per-send authority for a future preopen RTT
 * sender. Not linked into production, staged, or qualified on QSDK. */
#ifndef T2_MATCHED_RTT_SEND_AUTHORITY_CANDIDATE_H
#define T2_MATCHED_RTT_SEND_AUTHORITY_CANDIDATE_H
#include <errno.h>
#include <dirent.h>
#include <fcntl.h>
#include <inttypes.h>
#include <limits.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#define RTT_AUTH_LINE 256
#define RTT_AUTH_CMDLINE 512
struct rtt_proc_image {
    uint64_t pid,start;
    dev_t exe_dev;
    ino_t exe_ino;
    unsigned char cmdline[RTT_AUTH_CMDLINE];
    size_t cmdline_len;
};
#ifdef T2_RTT_POSTTARGET_VM_DIAG
struct rtt_vm_auth_trace {
    int64_t start_ns, lock_ns, receipts_ns, owners_ns, images_ns;
    int64_t transaction_scan_ns, watcher_scan_ns, state_ns, tail_ns;
    int64_t cutoff_ns, syscall_return_ns, unlock_ns;
    unsigned busy_retries;
};
#endif
struct rtt_send_authority {
    int dir, lock;
    dev_t dir_dev, lock_dev, identity_dev, target_dev, done_dev;
    dev_t child_dev, transaction_dev, watcher_dev, deadline_dev;
    dev_t approval_dev, socket_dev, target_ready_dev;
    ino_t dir_ino, lock_ino, identity_ino, target_ino, done_ino;
    ino_t child_ino, transaction_ino, watcher_ino, deadline_ino;
    ino_t approval_ino, socket_ino, target_ready_ino;
    char path[192], boot[64], nonce[33], arm;
    char lock_identity[RTT_AUTH_LINE], child[RTT_AUTH_LINE];
    char transaction[RTT_AUTH_LINE], watcher[RTT_AUTH_LINE];
    char target[RTT_AUTH_LINE], done[RTT_AUTH_LINE];
    char socket_ready[RTT_AUTH_LINE], target_ready[RTT_AUTH_LINE];
    char deadline[RTT_AUTH_LINE];
    int64_t target_ns, hard_ns;
    struct rtt_proc_image child_image, transaction_image, watcher_image;
    dev_t guard_dev; ino_t guard_ino;
    size_t guard_len;
    unsigned char *guard_bytes;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    uint64_t vm_lock_wait_ns,vm_identity_ns,vm_guard_scan_ns;
    uint64_t vm_tail_ns,vm_sendto_ns,vm_unlock_ns,vm_calls;
    unsigned vm_last_stage,vm_measuring;
    struct rtt_vm_auth_trace vm_trace;
#endif
};
#ifdef T2_RTT_POSTTARGET_VM_DIAG
static int64_t rtt_vm_now(void) {
    struct timespec ts;
    if(clock_gettime(CLOCK_MONOTONIC,&ts)) return -1;
    return (int64_t)ts.tv_sec*INT64_C(1000000000)+ts.tv_nsec;
}
static void rtt_vm_add(uint64_t *total,int64_t start,int64_t end) {
    if(start>=0&&end>=start) *total+=(uint64_t)(end-start);
}
#endif
static int rtt_auth_u64(const char *s, uint64_t *v) {
    if (!s || !*s) return -1;
    for (const char *p=s; *p; p++) if (*p<'0'||*p>'9') return -1;
    errno=0; char *end=NULL; unsigned long long n=strtoull(s,&end,10);
    if (errno||!*s||*end||!n) return -1;
    *v=(uint64_t)n; return 0;
}
static int rtt_auth_file(int dir,const char *name,char out[RTT_AUTH_LINE],
                         struct stat *st) {
    int fd=openat(dir,name,O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if (fd<0) return -1;
    ssize_t n; char extra; int rc=-1;
    if (!fstat(fd,st)&&S_ISREG(st->st_mode)&&!st->st_uid&&!st->st_gid&&
        (st->st_mode&07777)==0600&&st->st_nlink==1&&
        (n=read(fd,out,RTT_AUTH_LINE))>1&&n<RTT_AUTH_LINE&&
        out[n-1]=='\n'&&!memchr(out,'\n',(size_t)n-1)&&
        !memchr(out,0,(size_t)n)&&read(fd,&extra,1)==0) {
        out[n-1]=0; rc=0;
    }
    close(fd); return rc;
}
static int rtt_auth_absent(int dir,const char *name) {
    struct stat st;
    return fstatat(dir,name,&st,AT_SYMLINK_NOFOLLOW)<0&&errno==ENOENT?0:-1;
}
static int rtt_auth_active(int dir) {
    int fd=openat(dir,"active",O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) return -1;
    struct stat st; int rc=fstat(fd,&st)||!S_ISREG(st.st_mode)||st.st_uid||
        st.st_gid||(st.st_mode&07777)!=0600||st.st_nlink!=1||st.st_size!=0;
    close(fd); return rc?-1:0;
}
static int rtt_auth_write_once(int dir,const char *name,const char *value) {
    if(!value||rtt_auth_absent(dir,name)) return -1;
    int fd=openat(dir,name,O_WRONLY|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC,0600);
    if(fd<0) return -1;
    size_t n=strlen(value); struct stat st;
    int rc=write(fd,value,n)==(ssize_t)n&&fsync(fd)==0&&
           fstat(fd,&st)==0&&S_ISREG(st.st_mode)&&!st.st_uid&&!st.st_gid&&
           (st.st_mode&07777)==0600&&st.st_nlink==1?0:-1;
    close(fd); return rc||fsync(dir)?-1:0;
}
static int rtt_auth_same(int dir,const char *name,const char *expected,
                         dev_t dev,ino_t ino) {
    char s[RTT_AUTH_LINE]; struct stat st;
    return rtt_auth_file(dir,name,s,&st)||strcmp(s,expected)||
        (dev&&st.st_dev!=dev)||(ino&&st.st_ino!=ino)?-1:0;
}
static int rtt_auth_proc(uint64_t pid,uint64_t start) {
    char path[48],raw[1024];
    int z=snprintf(path,sizeof(path),"/proc/%" PRIu64 "/stat",pid);
    if (z<0||z>=(int)sizeof(path)) return -1;
    int fd=open(path,O_RDONLY|O_CLOEXEC); if(fd<0) return -1;
    ssize_t n=read(fd,raw,sizeof(raw)-1); close(fd);
    if(n<=0||n>=(ssize_t)sizeof(raw)) return -1;
    raw[n]=0; char *end=strrchr(raw,')');
    if(!end||end[1]!=' ') return -1;
    char *save=NULL,*tok=strtok_r(end+2," \n",&save);
    if(!tok||(tok[0]!='R'&&tok[0]!='S')||tok[1]) return -1;
    for(int field=3;field<22;field++) {
        tok=strtok_r(NULL," \n",&save); if(!tok) return -1;
    }
    uint64_t seen=0; return rtt_auth_u64(tok,&seen)||seen!=start?-1:0;
}
static int rtt_auth_owner(const char *line,const char *boot,const char *nonce,
                          int transaction,uint64_t own_pid) {
    char b[64],n[64],role[16],pid[32],start[32],tail;
    int fields=transaction?
        sscanf(line,"%63s %63s %15s %31s %31s %c",b,n,role,pid,start,&tail):
        sscanf(line,"%63s %63s %31s %31s %c",b,n,pid,start,&tail);
    uint64_t p=0,s=0;
    if(fields!=(transaction?5:4)||strcmp(b,boot)||strcmp(n,nonce)||
       (transaction&&strcmp(role,"root"))||rtt_auth_u64(pid,&p)||
       rtt_auth_u64(start,&s)||(own_pid&&p!=own_pid)) return -1;
    return rtt_auth_proc(p,s);
}
static int rtt_auth_image_pair(const char *line,int transaction,
                                uint64_t *pid,uint64_t *start) {
    char b[64],n[64],role[16],p[32],s[32],tail;
    int fields=transaction?
        sscanf(line,"%63s %63s %15s %31s %31s %c",b,n,role,p,s,&tail):
        sscanf(line,"%63s %63s %31s %31s %c",b,n,p,s,&tail);
    if(fields!=(transaction?5:4)||rtt_auth_u64(p,pid)||
       rtt_auth_u64(s,start)) return -1;
    return 0;
}
static int rtt_auth_image_read(struct rtt_proc_image *image) {
    char path[64]; struct stat st;
    if(rtt_auth_proc(image->pid,image->start)) return -1;
    int z=snprintf(path,sizeof(path),"/proc/%" PRIu64 "/exe",image->pid);
    if(z<0||z>=(int)sizeof(path)||stat(path,&st)||!S_ISREG(st.st_mode))
        return -1;
    image->exe_dev=st.st_dev; image->exe_ino=st.st_ino;
    z=snprintf(path,sizeof(path),"/proc/%" PRIu64 "/cmdline",image->pid);
    if(z<0||z>=(int)sizeof(path)) return -1;
    int fd=open(path,O_RDONLY|O_CLOEXEC);
    if(fd<0) return -1;
    ssize_t n=read(fd,image->cmdline,sizeof(image->cmdline));
    unsigned char extra; ssize_t trailing=read(fd,&extra,1); close(fd);
    if(n<=0||n>=(ssize_t)sizeof(image->cmdline)||trailing!=0||
       image->cmdline[n-1]!=0||rtt_auth_proc(image->pid,image->start))
        return -1;
    image->cmdline_len=(size_t)n;
    return 0;
}
static int rtt_auth_image_same(const struct rtt_proc_image *pinned) {
    struct rtt_proc_image now={.pid=pinned->pid,.start=pinned->start};
    return rtt_auth_image_read(&now)||now.exe_dev!=pinned->exe_dev||
        now.exe_ino!=pinned->exe_ino||
        now.cmdline_len!=pinned->cmdline_len||
        memcmp(now.cmdline,pinned->cmdline,pinned->cmdline_len)?-1:0;
}
static int rtt_auth_guard_image(const struct rtt_proc_image *image,
                                 const char *action,const char *nonce) {
    struct stat shell;
    if(stat("/bin/sh",&shell)||!S_ISREG(shell.st_mode)||
       shell.st_dev!=image->exe_dev||shell.st_ino!=image->exe_ino)
        return -1;
    const char *fields[5]; size_t lengths[5],offset=0;
    for(unsigned i=0;i<5;i++) {
        if(offset>=image->cmdline_len) return -1;
        const unsigned char *end=memchr(image->cmdline+offset,0,
                                         image->cmdline_len-offset);
        if(!end) return -1;
        fields[i]=(const char *)image->cmdline+offset;
        lengths[i]=(size_t)(end-(image->cmdline+offset));
        offset+=lengths[i]+1;
    }
    if(offset!=image->cmdline_len||strcmp(fields[0],"/bin/sh")||
       strncmp(fields[1],"/proc/self/fd/",14)||lengths[1]<=14||
       strcmp(fields[2],action)||strcmp(fields[3],"root")||
       strcmp(fields[4],nonce)) return -1;
    for(size_t i=14;i<lengths[1];i++)
        if(fields[1][i]<'0'||fields[1][i]>'9') return -1;
    return 0;
}
static int rtt_auth_guard_file(struct rtt_send_authority *a) {
    char path[192];
    int z=snprintf(path,sizeof(path),
                   "/tmp/wmesh-matched-service-v1-root-%s/guard.sh",a->nonce);
    if(z<0||z>=(int)sizeof(path)) return -1;
    int fd=open(path,O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) return -1;
    struct stat st; int rc=-1;
    if(fstat(fd,&st)||!S_ISREG(st.st_mode)||st.st_uid||st.st_gid||
       (st.st_mode&07777)!=0755||st.st_nlink!=1||
       st.st_size<=0||st.st_size>INT64_C(131072)) goto done;
    a->guard_bytes=malloc((size_t)st.st_size);
    if(!a->guard_bytes) goto done;
    size_t used=0;
    while(used<(size_t)st.st_size) {
        ssize_t n=read(fd,a->guard_bytes+used,(size_t)st.st_size-used);
        if(n<=0) goto done;
        used+=(size_t)n;
    }
    unsigned char extra;
    if(read(fd,&extra,1)!=0) goto done;
    a->guard_dev=st.st_dev; a->guard_ino=st.st_ino;
    a->guard_len=used; rc=0;
done:
    close(fd); return rc;
}
static int rtt_auth_guard_fd_same(struct rtt_send_authority *a,
                                   const struct rtt_proc_image *image) {
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    int64_t vm_started=rtt_vm_now();
#endif
    const char *prefix="/proc/self/fd/";
    const char *cursor=(const char *)image->cmdline;
    size_t first=strlen(cursor)+1;
    if(first>=image->cmdline_len) return -1;
    cursor+=first;
    if(strncmp(cursor,prefix,strlen(prefix))) return -1;
    const char *number_text=cursor+strlen(prefix);
    uint64_t fd_number=0;
    if(rtt_auth_u64(number_text,&fd_number)||fd_number>INT_MAX) return -1;
    char proc_path[96],stage_path[192];
    int z=snprintf(proc_path,sizeof(proc_path),
                   "/proc/%" PRIu64 "/fd/%" PRIu64,image->pid,fd_number);
    int y=snprintf(stage_path,sizeof(stage_path),
                   "/tmp/wmesh-matched-service-v1-root-%s/guard.sh",a->nonce);
    if(z<0||z>=(int)sizeof(proc_path)||y<0||y>=(int)sizeof(stage_path))
        return -1;
    int stage=open(stage_path,O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    /* O_PATH resolves the proc magic link without opening its target for I/O.
     * A rebound FIFO/device must not block stop while this lock is held. */
    int proc=open(proc_path,O_PATH|O_CLOEXEC);
    struct stat ss,ps; int rc=-1;
    if(stage<0||proc<0||fstat(stage,&ss)||fstat(proc,&ps)||
       !S_ISREG(ss.st_mode)||ss.st_uid||ss.st_gid||
       (ss.st_mode&07777)!=0755||ss.st_nlink!=1||
       ss.st_dev!=a->guard_dev||ss.st_ino!=a->guard_ino||
       ps.st_dev!=ss.st_dev||ps.st_ino!=ss.st_ino||
       (size_t)ss.st_size!=a->guard_len) goto done;
    unsigned char buffer[4096]; size_t used=0;
    while(used<a->guard_len) {
        size_t ask=a->guard_len-used;
        if(ask>sizeof(buffer)) ask=sizeof(buffer);
        ssize_t n=read(stage,buffer,ask);
        if(n<=0||memcmp(buffer,a->guard_bytes+used,(size_t)n)) goto done;
        used+=(size_t)n;
    }
    unsigned char extra;
    if(read(stage,&extra,1)==0) rc=0;
done:
    if(stage>=0) close(stage);
    if(proc>=0) close(proc);
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    if(a->vm_measuring)
        rtt_vm_add(&a->vm_guard_scan_ns,vm_started,rtt_vm_now());
#endif
    return rc;
}
static int rtt_auth_child_image(const struct rtt_proc_image *image,
                                 const char *nonce) {
    char path[192];
    int z=snprintf(path,sizeof(path),
                   "/tmp/wmesh-matched-service-v1-root-%s/"
                   "t2-matched-service-icmp-rtt",nonce);
    struct stat st;
    if(z<0||z>=(int)sizeof(path)||lstat(path,&st)||
       !S_ISREG(st.st_mode)||st.st_uid||st.st_gid||
       (st.st_mode&07777)!=0755||st.st_nlink!=1||
       st.st_dev!=image->exe_dev||st.st_ino!=image->exe_ino)
        return -1;
    return 0;
}
static int rtt_auth_clock(int64_t *now) {
    struct timespec ts;
    if(clock_gettime(CLOCK_MONOTONIC,&ts)) return -1;
    *now=(int64_t)ts.tv_sec*INT64_C(1000000000)+ts.tv_nsec;
    return 0;
}
static int rtt_auth_guardian_until(const struct rtt_send_authority *a,
                                    int64_t required_ns) {
    uint64_t seconds=0;
    if(rtt_auth_u64(a->deadline,&seconds)||
       seconds>(uint64_t)(INT64_MAX/INT64_C(1000000000))||
       (int64_t)seconds*INT64_C(1000000000)<required_ns) return -1;
    return 0;
}
static int rtt_auth_boot_current(const char *expected) {
    char boot[RTT_AUTH_LINE];
    int fd=open("/proc/sys/kernel/random/boot_id",O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) return -1;
    ssize_t n=read(fd,boot,sizeof(boot)-1); close(fd);
    if(n<=1||n>=(ssize_t)sizeof(boot)||boot[n-1]!='\n') return -1;
    boot[n-1]=0; return strcmp(boot,expected)?-1:0;
}
static int rtt_auth_open(struct rtt_send_authority *a,char arm,
                         const char *nonce,unsigned ifindex) {
    memset(a,0,sizeof(*a)); a->dir=-1; a->lock=-1;
    if((arm!='A'&&arm!='B'&&arm!='C')||!nonce||strlen(nonce)!=32||!ifindex)
        return -1;
    for(const char *p=nonce;*p;p++)
        if(!((*p>='0'&&*p<='9')||(*p>='a'&&*p<='f'))) return -1;
    int n=snprintf(a->path,sizeof(a->path),
                   "/tmp/run/wmesh-matched-service-v1-root-%s",nonce);
    if(n<0||n>=(int)sizeof(a->path)) return -1;
    a->dir=open(a->path,O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC);
    struct stat st,pathst;
    if(a->dir<0||fstat(a->dir,&st)||lstat(a->path,&pathst)||
       !S_ISDIR(st.st_mode)||!S_ISDIR(pathst.st_mode)||st.st_uid||st.st_gid||
       (st.st_mode&07777)!=0700||st.st_dev!=pathst.st_dev||
       st.st_ino!=pathst.st_ino) return -1;
    a->dir_dev=st.st_dev; a->dir_ino=st.st_ino;
    char rawboot[RTT_AUTH_LINE];
    int bootfd=open("/proc/sys/kernel/random/boot_id",O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(bootfd<0) return -1;
    ssize_t z=read(bootfd,rawboot,sizeof(rawboot)-1); close(bootfd);
    if(z<=1||z>=(ssize_t)sizeof(rawboot)||rawboot[z-1]!='\n') return -1;
    rawboot[z-1]=0;
    if(strlen(rawboot)>=sizeof(a->boot)) return -1;
    strcpy(a->boot,rawboot); strcpy(a->nonce,nonce); a->arm=arm;
    char s[RTT_AUTH_LINE];
    if(rtt_auth_file(a->dir,"boot",s,&st)||strcmp(s,a->boot)||
       rtt_auth_file(a->dir,"nonce",s,&st)||strcmp(s,nonce)||
       rtt_auth_file(a->dir,"role",s,&st)||strcmp(s,"root")||
       rtt_auth_file(a->dir,"arm",s,&st)||strlen(s)!=1||s[0]!=arm||
       rtt_auth_file(a->dir,"ifindex.6",s,&st)) return -1;
    uint64_t ix=0;
    if(rtt_auth_u64(s,&ix)||ix!=ifindex) return -1;
    if(rtt_auth_file(a->dir,"tx.lock.identity",a->lock_identity,&st)) return -1;
    a->identity_dev=st.st_dev; a->identity_ino=st.st_ino;
    char b[64],nn[64],sd[32],si[32],ld[32],li[32],tail;
    if(sscanf(a->lock_identity,"%63s %63s %31s %31s %31s %31s %c",
              b,nn,sd,si,ld,li,&tail)!=6||strcmp(b,a->boot)||strcmp(nn,nonce))
        return -1;
    uint64_t d=0,i=0,lv=0,lino=0;
    if(rtt_auth_u64(sd,&d)||rtt_auth_u64(si,&i)||
       rtt_auth_u64(ld,&lv)||rtt_auth_u64(li,&lino)||
       d!=(uint64_t)a->dir_dev||i!=(uint64_t)a->dir_ino) return -1;
    a->lock=openat(a->dir,"tx.lock",O_RDWR|O_NOFOLLOW|O_CLOEXEC);
    if(a->lock<0||fstat(a->lock,&st)||!S_ISREG(st.st_mode)||
       st.st_uid||st.st_gid||(st.st_mode&07777)!=0600||st.st_nlink!=1||
       (uint64_t)st.st_dev!=lv||(uint64_t)st.st_ino!=lino) return -1;
    a->lock_dev=st.st_dev; a->lock_ino=st.st_ino;
    int64_t approval_start=0,approval_now=0;
    if(rtt_auth_file(a->dir,"child.rtt.owner",a->child,&st)) return -1;
    a->child_dev=st.st_dev; a->child_ino=st.st_ino;
    if(rtt_auth_file(a->dir,"transact.owner",a->transaction,&st)) return -1;
    a->transaction_dev=st.st_dev; a->transaction_ino=st.st_ino;
    if(rtt_auth_file(a->dir,"watch.ready",a->watcher,&st)) return -1;
    a->watcher_dev=st.st_dev; a->watcher_ino=st.st_ino;
    if(rtt_auth_file(a->dir,"deadline",a->deadline,&st)) return -1;
    a->deadline_dev=st.st_dev; a->deadline_ino=st.st_ino;
    uint64_t guardian_seconds=0;
    if(rtt_auth_u64(a->deadline,&guardian_seconds)||
       rtt_auth_clock(&approval_now)||
       guardian_seconds<=(uint64_t)(approval_now/INT64_C(1000000000))||
       rtt_auth_owner(a->child,a->boot,nonce,0,(uint64_t)getpid())||
       rtt_auth_owner(a->transaction,a->boot,nonce,1,0)||
       rtt_auth_owner(a->watcher,a->boot,nonce,0,0)) return -1;
    /* Fork can precede parent approval. Wait only for an absent receipt;
     * a present malformed receipt or identity change is an immediate error. */
    if(rtt_auth_clock(&approval_start)) return -1;
    for(;;) {
        struct stat approved_st;
        if(fstatat(a->dir,"child.rtt.approved",&approved_st,
                   AT_SYMLINK_NOFOLLOW)==0) {
            if(rtt_auth_same(a->dir,"child.rtt.approved",a->child,0,0))
                return -1;
            a->approval_dev=approved_st.st_dev;
            a->approval_ino=approved_st.st_ino;
            break;
        }
        if(errno!=ENOENT||rtt_auth_clock(&approval_now)||
           approval_now-approval_start>INT64_C(3000000000)||
           rtt_auth_owner(a->child,a->boot,nonce,0,(uint64_t)getpid())||
           rtt_auth_owner(a->transaction,a->boot,nonce,1,0)||
           rtt_auth_owner(a->watcher,a->boot,nonce,0,0)||
           rtt_auth_absent(a->dir,"stop.request")) return -1;
        struct timespec nap={.tv_nsec=100000000}; nanosleep(&nap,NULL);
    }
    if(rtt_auth_boot_current(a->boot)||rtt_auth_active(a->dir)||
       rtt_auth_absent(a->dir,"stop.request")||
       rtt_auth_absent(a->dir,"quarantine")||
       rtt_auth_absent(a->dir,"launch.target")||
       rtt_auth_absent(a->dir,"publish.done")) return -1;
    if(rtt_auth_image_pair(a->child,0,&a->child_image.pid,
                            &a->child_image.start)||
       rtt_auth_image_pair(a->transaction,1,&a->transaction_image.pid,
                            &a->transaction_image.start)||
       rtt_auth_image_pair(a->watcher,0,&a->watcher_image.pid,
                            &a->watcher_image.start)||
       rtt_auth_image_read(&a->child_image)||
       rtt_auth_image_read(&a->transaction_image)||
       rtt_auth_image_read(&a->watcher_image)||
       rtt_auth_guard_file(a)||
       rtt_auth_child_image(&a->child_image,nonce)||
       rtt_auth_guard_image(&a->transaction_image,"transact",nonce)||
       rtt_auth_guard_image(&a->watcher_image,"watch",nonce)||
       rtt_auth_guard_fd_same(a,&a->transaction_image)||
       rtt_auth_guard_fd_same(a,&a->watcher_image)) return -1;
    return 0;
}
static int rtt_auth_precommit_check(struct rtt_send_authority *a) {
    struct stat st,ps,ds;
    int acquired=0;
    for(int attempt=0;attempt<30;attempt++) {
        if(flock(a->lock,LOCK_EX|LOCK_NB)==0) { acquired=1; break; }
        if(errno!=EWOULDBLOCK&&errno!=EAGAIN) return -1;
        struct timespec nap={.tv_nsec=100000000}; nanosleep(&nap,NULL);
    }
    if(!acquired) return -1;
    if(fstat(a->lock,&st)||fstatat(a->dir,"tx.lock",&ps,AT_SYMLINK_NOFOLLOW)||
       !S_ISREG(st.st_mode)||st.st_uid||st.st_gid||
       (st.st_mode&07777)!=0600||st.st_nlink!=1||
       st.st_dev!=a->lock_dev||st.st_ino!=a->lock_ino||
       ps.st_dev!=st.st_dev||ps.st_ino!=st.st_ino||
       fstat(a->dir,&ds)||lstat(a->path,&ps)||
       !S_ISDIR(ps.st_mode)||ps.st_uid||ps.st_gid||
       (ps.st_mode&07777)!=0700||
       ds.st_dev!=a->dir_dev||ds.st_ino!=a->dir_ino||
       ps.st_dev!=ds.st_dev||ps.st_ino!=ds.st_ino||
       rtt_auth_same(a->dir,"tx.lock.identity",a->lock_identity,
                     a->identity_dev,a->identity_ino)||
       rtt_auth_same(a->dir,"child.rtt.owner",a->child,
                     a->child_dev,a->child_ino)||
       rtt_auth_same(a->dir,"child.rtt.approved",a->child,
                     a->approval_dev,a->approval_ino)||
       rtt_auth_same(a->dir,"transact.owner",a->transaction,
                     a->transaction_dev,a->transaction_ino)||
       rtt_auth_same(a->dir,"watch.ready",a->watcher,
                     a->watcher_dev,a->watcher_ino)||
       rtt_auth_same(a->dir,"deadline",a->deadline,
                     a->deadline_dev,a->deadline_ino)||
       rtt_auth_owner(a->child,a->boot,a->nonce,0,(uint64_t)getpid())||
       rtt_auth_owner(a->transaction,a->boot,a->nonce,1,0)||
       rtt_auth_owner(a->watcher,a->boot,a->nonce,0,0)||
       rtt_auth_image_same(&a->child_image)||
       rtt_auth_image_same(&a->transaction_image)||
       rtt_auth_image_same(&a->watcher_image)||
       rtt_auth_child_image(&a->child_image,a->nonce)||
       rtt_auth_guard_image(&a->transaction_image,"transact",a->nonce)||
       rtt_auth_guard_image(&a->watcher_image,"watch",a->nonce)||
       rtt_auth_guard_fd_same(a,&a->transaction_image)||
       rtt_auth_guard_fd_same(a,&a->watcher_image)||
       rtt_auth_active(a->dir)||rtt_auth_absent(a->dir,"stop.request")||
       rtt_auth_absent(a->dir,"quarantine")) {
        flock(a->lock,LOCK_UN); return -1;
    }
    int64_t now=0;
    if(rtt_auth_clock(&now)||rtt_auth_guardian_until(a,now)) {
        flock(a->lock,LOCK_UN); return -1;
    }
    return 0;
}
static int rtt_auth_socket_ready(struct rtt_send_authority *a,unsigned ifindex) {
    if(rtt_auth_precommit_check(a)) return -1;
    int64_t now=0;
    if(rtt_auth_clock(&now)||
       rtt_auth_guardian_until(a,now+INT64_C(70000000000))) goto fail;
    char b[64],n[64],pid[32],start[32],tail,line[RTT_AUTH_LINE];
    uint64_t p=0,s=0;
    int fields=sscanf(a->child,"%63s %63s %31s %31s %c",
                      b,n,pid,start,&tail);
    if(fields!=4||rtt_auth_u64(pid,&p)||rtt_auth_u64(start,&s)||
       p!=(uint64_t)getpid()) goto fail;
    int z=snprintf(line,sizeof(line),"%s %s %" PRIu64 " %" PRIu64
                   " %u\n",a->boot,a->nonce,p,s,ifindex);
    if(z<0||z>=(int)sizeof(line)||
       rtt_auth_absent(a->dir,"launch.target")||
       rtt_auth_absent(a->dir,"publish.done")||
       rtt_auth_write_once(a->dir,"socket.ready",line)) goto fail;
    line[z-1]=0;
    strcpy(a->socket_ready,line);
    struct stat ready_st;
    if(rtt_auth_same(a->dir,"socket.ready",a->socket_ready,0,0)||
       fstatat(a->dir,"socket.ready",&ready_st,AT_SYMLINK_NOFOLLOW)) goto fail;
    a->socket_dev=ready_st.st_dev; a->socket_ino=ready_st.st_ino;
    return flock(a->lock,LOCK_UN)?-1:0;
fail:
    flock(a->lock,LOCK_UN); return -1;
}
static int rtt_auth_no_target_temp(int dir) {
    int dupfd=dup(dir); if(dupfd<0) return -1;
    DIR *entries=fdopendir(dupfd);
    if(!entries) { close(dupfd); return -1; }
    struct dirent *entry; int bad=0;
    errno=0;
    while((entry=readdir(entries)))
        if(!strncmp(entry->d_name,"launch.target.tmp.",18)) { bad=1; break; }
    int read_error=errno;
    closedir(entries); return bad||read_error?-1:0;
}
static int rtt_auth_accept_target(struct rtt_send_authority *a,unsigned ifindex) {
    int64_t started=0,now=0;
    if(rtt_auth_clock(&started)) return -1;
    for(;;) {
        if(rtt_auth_clock(&now)||now-started>INT64_C(25000000000)||
           rtt_auth_precommit_check(a)) return -1;
        struct stat maybe;
        if(fstatat(a->dir,"publish.done",&maybe,AT_SYMLINK_NOFOLLOW)<0) {
            if(errno!=ENOENT) { flock(a->lock,LOCK_UN); return -1; }
            if(flock(a->lock,LOCK_UN)) return -1;
            struct timespec nap={.tv_nsec=100000000};
            nanosleep(&nap,NULL); continue;
        }
        struct stat targetst,donest;
        char tb[64],tn[64],arm[8],idx[32],t[32],tail;
        char db[64],dn[64],dev[32],ino[32],dt[32];
        uint64_t ix=0,tv=0,dv=0,iv=0,done_time=0;
        if(rtt_auth_file(a->dir,"launch.target",a->target,&targetst)||
           rtt_auth_file(a->dir,"publish.done",a->done,&donest)||
           sscanf(a->target,"%63s %63s %7s %31s %31s %c",
                  tb,tn,arm,idx,t,&tail)!=5||
           sscanf(a->done,"%63s %63s %31s %31s %31s %c",
                  db,dn,dev,ino,dt,&tail)!=5||
           strcmp(tb,a->boot)||strcmp(tn,a->nonce)||strlen(arm)!=1||
           arm[0]!=a->arm||rtt_auth_u64(idx,&ix)||ix!=ifindex||
           rtt_auth_u64(t,&tv)||strcmp(db,a->boot)||strcmp(dn,a->nonce)||
           rtt_auth_u64(dev,&dv)||rtt_auth_u64(ino,&iv)||
           rtt_auth_u64(dt,&done_time)||dv!=(uint64_t)targetst.st_dev||
           iv!=(uint64_t)targetst.st_ino||done_time!=tv||
           tv>INT64_MAX-INT64_C(40000000000)||
           rtt_auth_clock(&now)||
           (int64_t)tv-now<INT64_C(10250000000)||
           (int64_t)tv-now>INT64_C(15000000000)||
           rtt_auth_guardian_until(a,(int64_t)tv+INT64_C(26000000000))||
           rtt_auth_no_target_temp(a->dir)) {
            flock(a->lock,LOCK_UN); return -1;
        }
        char canonical_target[RTT_AUTH_LINE],canonical_done[RTT_AUTH_LINE];
        int ct=snprintf(canonical_target,sizeof(canonical_target),
                        "%s %s %c %u %" PRIu64,
                        a->boot,a->nonce,a->arm,ifindex,tv);
        int cd=snprintf(canonical_done,sizeof(canonical_done),
                        "%s %s %" PRIu64 " %" PRIu64 " %" PRIu64,
                        a->boot,a->nonce,dv,iv,tv);
        if(ct<0||ct>=(int)sizeof(canonical_target)||
           cd<0||cd>=(int)sizeof(canonical_done)||
           strcmp(a->target,canonical_target)||strcmp(a->done,canonical_done)) {
            flock(a->lock,LOCK_UN); return -1;
        }
        a->target_dev=targetst.st_dev; a->target_ino=targetst.st_ino;
        a->done_dev=donest.st_dev; a->done_ino=donest.st_ino;
        a->target_ns=(int64_t)tv;
        a->hard_ns=a->target_ns+INT64_C(40000000000);
        char b[64],n[64],pid[32],start[32],line[RTT_AUTH_LINE];
        uint64_t p=0,s=0;
        if(sscanf(a->child,"%63s %63s %31s %31s %c",
                  b,n,pid,start,&tail)!=4||rtt_auth_u64(pid,&p)||
           rtt_auth_u64(start,&s)||p!=(uint64_t)getpid()) {
            flock(a->lock,LOCK_UN); return -1;
        }
        int z=snprintf(line,sizeof(line),
                       "%s %s %" PRIu64 " %" PRIu64 " %u %" PRIu64 "\n",
                       a->boot,a->nonce,p,s,ifindex,tv);
        int write_rc=z<0||z>=(int)sizeof(line)?-1:
            rtt_auth_write_once(a->dir,"child.rtt.target.ready",line);
        struct stat ready_st;
        if(!write_rc) {
            line[z-1]=0;
            strcpy(a->target_ready,line);
        }
        if(write_rc||
           fstatat(a->dir,"child.rtt.target.ready",&ready_st,
                   AT_SYMLINK_NOFOLLOW)||
           rtt_auth_same(a->dir,"child.rtt.target.ready",a->target_ready,
                         ready_st.st_dev,ready_st.st_ino)) {
            flock(a->lock,LOCK_UN); return -1;
        }
        a->target_ready_dev=ready_st.st_dev;
        a->target_ready_ino=ready_st.st_ino;
        if(flock(a->lock,LOCK_UN)) return -1;
        return 0;
    }
}
/* Caller opens and pins the directory, lock, receipts, and target before
 * calling this. A lock path change, inaccessible /proc or unknown state is a
 * hard refusal. No signal is sent to any PID from this module. */
static int rtt_auth_lock_and_check(struct rtt_send_authority *a) {
    struct stat fdst,pathst,dirst,stat_path;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    int64_t vm_before_lock=rtt_vm_now(),vm_after_lock=-1,vm_after_identity=-1;
    a->vm_last_stage=1;
#endif
    if(flock(a->lock,LOCK_EX|LOCK_NB)) {
        /* A competing owner is not an authority failure.  The caller may
         * wait only until this epoch's existing physical-send cutoff. */
        return (errno==EWOULDBLOCK||errno==EAGAIN) ? -2 : -1;
    }
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_after_lock=rtt_vm_now();
    a->vm_trace.lock_ns=vm_after_lock;
    a->vm_last_stage=2;
#endif
    if(fstat(a->lock,&fdst)||!S_ISREG(fdst.st_mode)||fdst.st_uid||fdst.st_gid||
       (fdst.st_mode&07777)!=0600||fdst.st_nlink!=1||
       fdst.st_dev!=a->lock_dev||fdst.st_ino!=a->lock_ino||
       fstatat(a->dir,"tx.lock",&pathst,AT_SYMLINK_NOFOLLOW)||
       pathst.st_dev!=fdst.st_dev||pathst.st_ino!=fdst.st_ino||
       fstat(a->dir,&dirst)||lstat(a->path,&stat_path)||
       !S_ISDIR(stat_path.st_mode)||stat_path.st_uid||stat_path.st_gid||
       (stat_path.st_mode&07777)!=0700||
       dirst.st_dev!=a->dir_dev||dirst.st_ino!=a->dir_ino||
       stat_path.st_dev!=a->dir_dev||stat_path.st_ino!=a->dir_ino||
       rtt_auth_same(a->dir,"tx.lock.identity",a->lock_identity,
                     a->identity_dev,a->identity_ino)||
       rtt_auth_same(a->dir,"child.rtt.owner",a->child,
                     a->child_dev,a->child_ino)||
       rtt_auth_same(a->dir,"transact.owner",a->transaction,
                     a->transaction_dev,a->transaction_ino)||
       rtt_auth_same(a->dir,"watch.ready",a->watcher,
                     a->watcher_dev,a->watcher_ino)||
       rtt_auth_same(a->dir,"deadline",a->deadline,
                     a->deadline_dev,a->deadline_ino)||
       rtt_auth_same(a->dir,"socket.ready",a->socket_ready,
                     a->socket_dev,a->socket_ino)||
       rtt_auth_same(a->dir,"child.rtt.target.ready",a->target_ready,
                     a->target_ready_dev,a->target_ready_ino)||
       rtt_auth_same(a->dir,"child.rtt.approved",a->child,
                     a->approval_dev,a->approval_ino)) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    a->vm_trace.receipts_ns=rtt_vm_now();
#endif
    if(rtt_auth_owner(a->child,a->boot,a->nonce,0,(uint64_t)getpid())||
       rtt_auth_owner(a->transaction,a->boot,a->nonce,1,0)||
       rtt_auth_owner(a->watcher,a->boot,a->nonce,0,0)) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    a->vm_trace.owners_ns=rtt_vm_now();
#endif
    if(rtt_auth_image_same(&a->child_image)||
       rtt_auth_image_same(&a->transaction_image)||
       rtt_auth_image_same(&a->watcher_image)||
       rtt_auth_child_image(&a->child_image,a->nonce)||
       rtt_auth_guard_image(&a->transaction_image,"transact",a->nonce)||
       rtt_auth_guard_image(&a->watcher_image,"watch",a->nonce)) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    a->vm_trace.images_ns=rtt_vm_now();
#endif
    if(rtt_auth_guard_fd_same(a,&a->transaction_image)) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    a->vm_trace.transaction_scan_ns=rtt_vm_now();
#endif
    if(rtt_auth_guard_fd_same(a,&a->watcher_image)) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    a->vm_trace.watcher_scan_ns=rtt_vm_now();
#endif
    if(rtt_auth_same(a->dir,"launch.target",a->target,
                     a->target_dev,a->target_ino)||
       rtt_auth_same(a->dir,"publish.done",a->done,
                     a->done_dev,a->done_ino)||
       rtt_auth_active(a->dir)||
       rtt_auth_absent(a->dir,"stop.request")||
       rtt_auth_absent(a->dir,"quarantine")) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_after_identity=rtt_vm_now();
    a->vm_trace.state_ns=vm_after_identity;
    a->vm_last_stage=3;
#endif
    char boot[RTT_AUTH_LINE]; struct stat st;
    int fd=open("/proc/sys/kernel/random/boot_id",O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) goto fail;
    ssize_t n=read(fd,boot,sizeof(boot)-1); close(fd);
    if(n<=1||n>=(ssize_t)sizeof(boot)||boot[n-1]!='\n') goto fail;
    boot[n-1]=0;
    if(strcmp(boot,a->boot)) goto fail;
    int64_t now=0;
    if(rtt_auth_clock(&now)||now>=a->hard_ns) goto fail;
    if(rtt_auth_file(a->dir,"launch.target",boot,&st)) goto fail;
    uint64_t guardian_seconds=0;
    if(rtt_auth_u64(a->deadline,&guardian_seconds)||
       guardian_seconds<=(uint64_t)(now/INT64_C(1000000000))) goto fail;
    char done[RTT_AUTH_LINE],db[64],dn[64],dev[32],ino[32],target[32],tail;
    struct stat ds;
    if(rtt_auth_file(a->dir,"publish.done",done,&ds)||
       sscanf(done,"%63s %63s %31s %31s %31s %c",db,dn,dev,ino,target,&tail)!=5)
        goto fail;
    uint64_t dv=0,iv=0,tv=0;
    if(strcmp(db,a->boot)||strcmp(dn,a->nonce)||rtt_auth_u64(dev,&dv)||
       rtt_auth_u64(ino,&iv)||rtt_auth_u64(target,&tv)||
       dv!=(uint64_t)st.st_dev||iv!=(uint64_t)st.st_ino||
       tv!=(uint64_t)a->target_ns) goto fail;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    int64_t vm_after_tail=rtt_vm_now();
    a->vm_trace.tail_ns=vm_after_tail;
    rtt_vm_add(&a->vm_lock_wait_ns,vm_before_lock,vm_after_lock);
    rtt_vm_add(&a->vm_identity_ns,vm_after_lock,vm_after_identity);
    rtt_vm_add(&a->vm_tail_ns,vm_after_identity,vm_after_tail);
    a->vm_calls++;
    a->vm_last_stage=0;
#endif
    return 0;
fail:
    flock(a->lock,LOCK_UN); return -1;
}
static ssize_t rtt_auth_send(struct rtt_send_authority *a,int fd,
                              const void *packet,size_t size,
                              const struct sockaddr *peer,socklen_t peer_len,
                              const volatile sig_atomic_t *interrupted,
                              int64_t latest_ns) {
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    memset(&a->vm_trace,0,sizeof(a->vm_trace));
    a->vm_trace.start_ns=rtt_vm_now();
#endif
    for(;;) {
        int check=rtt_auth_lock_and_check(a);
        if(check==0) break;
        if(check!=-2) return -1;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
        a->vm_trace.busy_retries++;
#endif
        if(*interrupted) return -1;
        int64_t waiting_now=0;
        if(rtt_auth_clock(&waiting_now)) return -1;
        if(waiting_now>latest_ns) return -2;
        struct timespec pause={.tv_sec=0,.tv_nsec=1000000};
        if(nanosleep(&pause,NULL)&&errno!=EINTR) return -1;
    }
    if(*interrupted) { flock(a->lock,LOCK_UN); return -1; }
    int64_t before_send=0;
    if(rtt_auth_clock(&before_send)) { flock(a->lock,LOCK_UN); return -1; }
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    a->vm_trace.cutoff_ns=before_send;
#endif
    if(before_send>latest_ns) {
        if(flock(a->lock,LOCK_UN)) return -1;
        return -2; /* No syscall: the epoch missed its physical send cutoff. */
    }
    /* The lock stays held through this nonblocking syscall. */
    ssize_t sent=sendto(fd,packet,size,MSG_DONTWAIT,peer,peer_len);
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    int64_t vm_after_send=rtt_vm_now();
    a->vm_trace.syscall_return_ns=vm_after_send;
#endif
    if(flock(a->lock,LOCK_UN)) return -1;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    int64_t vm_after_unlock=rtt_vm_now();
    a->vm_trace.unlock_ns=vm_after_unlock;
    rtt_vm_add(&a->vm_sendto_ns,before_send,vm_after_send);
    rtt_vm_add(&a->vm_unlock_ns,vm_after_send,vm_after_unlock);
#endif
    return sent;
}
static void rtt_auth_close(struct rtt_send_authority *a) {
    if(a->lock>=0) close(a->lock);
    if(a->dir>=0) close(a->dir);
    free(a->guard_bytes); a->guard_bytes=NULL;
    a->lock=a->dir=-1;
}
#endif
