/* Disposable OpenWrt VM control prototype. Opens real ICMP sockets; sends none.
 * The production RTT logger still needs its own lock-held per-send integration. */
#ifndef T2_PREOPEN_DISPOSABLE_VM
#error VM-only preopen prototype
#endif
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <limits.h>
#include <net/if.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#define WIDTH 256
#define MIN_LEAD INT64_C(10250000000)
#define MAX_LEAD INT64_C(15000000000)
static char state_path[160];
static dev_t state_dev;
static ino_t state_ino;
static dev_t identity_dev;
static ino_t identity_ino;
static char identity_line[WIDTH];
static int ns(int64_t *out) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) return -1;
    *out = (int64_t)t.tv_sec * INT64_C(1000000000) + t.tv_nsec;
    return 0;
}
static int number(const char *s, uint64_t *out) {
    if (!s || !*s) return -1;
    for (const char *p=s; *p; ++p) if (*p<'0'||*p>'9') return -1;
    errno=0; char *end; unsigned long long v=strtoull(s,&end,10);
    if (errno||*end||!v) return -1;
    *out=(uint64_t)v; return 0;
}
static int owned(int fd, mode_t mode, struct stat *out) {
    if (fstat(fd,out)||!S_ISREG(out->st_mode)||out->st_uid||out->st_gid||
        (out->st_mode&07777)!=mode||out->st_nlink!=1) return -1;
    return 0;
}
static int line(int dir,const char *name,char out[WIDTH],struct stat *st) {
    int fd=openat(dir,name,O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) return -1;
    ssize_t n; char extra; int rc=-1;
    if(!owned(fd,0600,st)&&(n=read(fd,out,WIDTH))>1&&n<WIDTH&&
       out[n-1]=='\n'&&!memchr(out,'\n',(size_t)n-1)&&
       !memchr(out,0,(size_t)n)&&read(fd,&extra,1)==0) {
        out[n-1]=0; rc=0;
    }
    close(fd); return rc;
}
static int absent(int dir,const char *name) {
    struct stat st;
    return fstatat(dir,name,&st,AT_SYMLINK_NOFOLLOW)<0&&errno==ENOENT?0:-1;
}
static int write_once(int dir,const char *name,const char *value) {
    if(absent(dir,name)) return -1;
    int fd=openat(dir,name,O_WRONLY|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC,0600);
    if(fd<0) return -1;
    size_t n=strlen(value); struct stat st;
    int rc=write(fd,value,n)==(ssize_t)n&&fsync(fd)==0&&
           owned(fd,0600,&st)==0?0:-1;
    close(fd); return rc||fsync(dir)?-1:0;
}
static int vm(void) {
    if(geteuid()||access("/sys/class/net/eth5",F_OK)==0||
       access("/sys/class/net/wmbhsta0",F_OK)==0) return -1;
    int fd=open("/tmp/wmesh-disposable-vm-authorized",O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) return -1;
    struct stat st; char s[WIDTH]; ssize_t n=read(fd,s,sizeof(s)-1);
    int rc=owned(fd,0600,&st)||n<=0||n>=WIDTH;
    close(fd);
    if(rc) return -1;
    s[n]=0;
    if(strcmp(s,"I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY\n")) return -1;
    fd=open("/proc/device-tree/model",O_RDONLY|O_CLOEXEC);
    if(fd<0) return -1;
    n=read(fd,s,sizeof(s)-1); close(fd);
    if(n<=0) return -1;
    s[n]=0;
    return strstr(s,"QEMU")||strstr(s,"qemu")||strstr(s,"linux,dummy-virt")?0:-1;
}
static int self_start(uint64_t *start) {
    char path[48],raw[1024];
    snprintf(path,sizeof(path),"/proc/%ld/stat",(long)getpid());
    int fd=open(path,O_RDONLY|O_CLOEXEC); if(fd<0) return -1;
    ssize_t n=read(fd,raw,sizeof(raw)-1); close(fd);
    if(n<=0||n>=(ssize_t)sizeof(raw)) return -1;
    raw[n]=0; char *end=strrchr(raw,')');
    if(!end||end[1]!=' ') return -1;
    char *save,*tok=strtok_r(end+2," \n",&save);
    for(int field=3;field<22;field++) {
        if(!tok) return -1;
        tok=strtok_r(NULL," \n",&save);
    }
    return number(tok,start);
}
static int open_path(const char *ip,unsigned ifindex) {
    if(if_nametoindex("t2br")!=ifindex) return -1;
    int fd=socket(AF_INET,SOCK_RAW|SOCK_NONBLOCK,IPPROTO_ICMP);
    if(fd<0) return -1;
    int one=1,readback=0; socklen_t len=sizeof(readback);
    char device[IFNAMSIZ]={0}; socklen_t device_len=sizeof(device);
    struct sockaddr_in addr={.sin_family=AF_INET},got;
    socklen_t got_len=sizeof(got);
    if(inet_pton(AF_INET,ip,&addr.sin_addr)!=1||
       setsockopt(fd,SOL_SOCKET,SO_BINDTODEVICE,"t2br",5)||
       getsockopt(fd,SOL_SOCKET,SO_BINDTODEVICE,device,&device_len)||
       strcmp(device,"t2br")||
       setsockopt(fd,IPPROTO_IP,IP_PKTINFO,&one,sizeof(one))||
       getsockopt(fd,IPPROTO_IP,IP_PKTINFO,&readback,&len)||!readback||
       bind(fd,(struct sockaddr*)&addr,sizeof(addr))||
       getsockname(fd,(struct sockaddr*)&got,&got_len)||
       got.sin_addr.s_addr!=addr.sin_addr.s_addr) { close(fd); return -1; }
    return fd;
}
static int check_lock(int dir,int lock,uint64_t dev,uint64_t ino) {
    struct stat st,path,dir_st,state_st;
    if(owned(lock,0600,&st)) return -1;
    int acquired=0;
    for(int i=0;i<10;i++) {
        if(flock(lock,LOCK_EX|LOCK_NB)==0) { acquired=1; break; }
        if(errno!=EWOULDBLOCK&&errno!=EAGAIN) return -1;
        struct timespec nap={.tv_nsec=100000000}; nanosleep(&nap,NULL);
    }
    if(!acquired) return -1;
    if((uint64_t)st.st_dev!=dev||(uint64_t)st.st_ino!=ino||
       fstat(dir,&dir_st)||lstat(state_path,&state_st)||
       !S_ISDIR(state_st.st_mode)||state_st.st_uid||state_st.st_gid||
       (state_st.st_mode&07777)!=0700||
       state_st.st_dev!=state_dev||state_st.st_ino!=state_ino||
       dir_st.st_dev!=state_dev||dir_st.st_ino!=state_ino||
       fstatat(dir,"tx.lock",&path,AT_SYMLINK_NOFOLLOW)||
       path.st_dev!=st.st_dev||path.st_ino!=st.st_ino) {
        flock(lock,LOCK_UN); return -1;
    }
    return 0;
}
static int owner(int dir,const char *name,const char *boot,const char *nonce,
                 uint64_t expected_pid,uint64_t expected_start,int transaction) {
    char s[WIDTH],b[64],n[64],r[16],p[32],t[32],tail; struct stat st;
    int count;
    if(line(dir,name,s,&st)) return -1;
    count=transaction?sscanf(s,"%63s %63s %15s %31s %31s %c",b,n,r,p,t,&tail):
        sscanf(s,"%63s %63s %31s %31s %c",b,n,p,t,&tail);
    uint64_t pid,start;
    if(count!=(transaction?5:4)||strcmp(b,boot)||strcmp(n,nonce)||
       (transaction&&strcmp(r,"root"))||number(p,&pid)||number(t,&start)||
       (expected_pid&&pid!=expected_pid)||(expected_start&&start!=expected_start)) return -1;
    char path[48],raw[1024];
    snprintf(path,sizeof(path),"/proc/%" PRIu64 "/stat",pid);
    int fd=open(path,O_RDONLY|O_CLOEXEC); if(fd<0) return -1;
    ssize_t sz=read(fd,raw,sizeof(raw)-1); close(fd);
    if(sz<=0||sz>=(ssize_t)sizeof(raw)) return -1;
    raw[sz]=0;
    char *end=strrchr(raw,')'); if(!end||end[1]!=' ') return -1;
    char *save,*tok=strtok_r(end+2," \n",&save);
    if(!tok||(tok[0]!='R'&&tok[0]!='S')||tok[1]) return -1;
    for(int field=3;field<22;field++) {
        tok=strtok_r(NULL," \n",&save); if(!tok) return -1;
    }
    uint64_t seen; return number(tok,&seen)||seen!=start?-1:0;
}
static int same_receipt(int dir,const char *name,const char *expected) {
    char value[WIDTH]; struct stat st;
    return line(dir,name,value,&st)||strcmp(value,expected)?-1:0;
}
static int same_lock_identity(int dir) {
    char value[WIDTH]; struct stat st;
    return line(dir,"tx.lock.identity",value,&st)||
        strcmp(value,identity_line)||st.st_dev!=identity_dev||
        st.st_ino!=identity_ino?-1:0;
}
int main(int argc,char **argv) {
    if(argc!=5||strcmp(argv[1],"probe_prepare")||strcmp(argv[2],"A")||
       strlen(argv[3])!=32||vm()) return 2;
    for(const char *p=argv[3];*p;p++)
        if(!((*p>='0'&&*p<='9')||(*p>='a'&&*p<='f'))) return 2;
    uint64_t ifindex,start; if(number(argv[4],&ifindex)||ifindex>UINT_MAX||
        self_start(&start)) return 2;
    snprintf(state_path,sizeof(state_path),
             "/tmp/run/wmesh-matched-service-v1-root-%s",argv[3]);
    int dir=open(state_path,O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC);
    struct stat dst,st;
    if(dir<0||fstat(dir,&dst)||dst.st_uid||dst.st_gid||
       (dst.st_mode&07777)!=0700) return 2;
    state_dev=dst.st_dev; state_ino=dst.st_ino;
    char boot[WIDTH],s[WIDTH],b[64],n[64],ds[32],is[32],ld[32],li[32],tail;
    int bootfd=open("/proc/sys/kernel/random/boot_id",O_RDONLY|O_CLOEXEC);
    if(bootfd<0) return 2;
    ssize_t z=read(bootfd,boot,sizeof(boot)-1); close(bootfd);
    if(z<2||boot[z-1]!='\n') return 2;
    boot[z-1]=0;
    if(line(dir,"boot",s,&st)||strcmp(s,boot)||line(dir,"nonce",s,&st)||
       strcmp(s,argv[3])||line(dir,"role",s,&st)||strcmp(s,"root")||
       line(dir,"arm",s,&st)||strcmp(s,"A")||
       line(dir,"ifindex.6",s,&st)||strcmp(s,argv[4])||
       line(dir,"tx.lock.identity",s,&st)||
       sscanf(s,"%63s %63s %31s %31s %31s %31s %c",b,n,ds,is,ld,li,&tail)!=6||
       strcmp(b,boot)||strcmp(n,argv[3])) return 2;
    strcpy(identity_line,s); identity_dev=st.st_dev; identity_ino=st.st_ino;
    uint64_t dv,iv,lv,lin;
    if(number(ds,&dv)||number(is,&iv)||number(ld,&lv)||number(li,&lin)||
       dv!=(uint64_t)dst.st_dev||iv!=(uint64_t)dst.st_ino) return 2;
    int lock=openat(dir,"tx.lock",O_RDWR|O_NOFOLLOW|O_CLOEXEC);
    if(lock<0||check_lock(dir,lock,lv,lin)) return 2;
    if(same_lock_identity(dir)||absent(dir,"stop.request")||absent(dir,"quarantine")||
       owner(dir,"child.rtt.owner",boot,argv[3],(uint64_t)getpid(),start,0)||
       owner(dir,"transact.owner",boot,argv[3],0,0,1)||
       owner(dir,"watch.ready",boot,argv[3],0,0,0)) return 2;
    char child_exact[WIDTH],txn_exact[WIDTH],watch_exact[WIDTH];
    if(line(dir,"child.rtt.owner",child_exact,&st)||
       line(dir,"transact.owner",txn_exact,&st)||
       line(dir,"watch.ready",watch_exact,&st)) return 2;
    if(line(dir,"child.rtt.approved",s,&st)) return 2;
    char expected[WIDTH];
    int formatted=snprintf(expected,sizeof(expected),"%s %s %ld %" PRIu64,
                           boot,argv[3],(long)getpid(),start);
    if(formatted<0||formatted>=(int)sizeof(expected)) return 2;
    if(strcmp(s,expected)) return 2;
    int fd6=open_path("198.18.6.1",(unsigned)ifindex);
    int fd5=open_path("198.18.5.1",(unsigned)ifindex);
    if(fd6<0||fd5<0) return 2;
    formatted=snprintf(expected,sizeof(expected),"%s %s %ld %" PRIu64 " %s\n",
                       boot,argv[3],(long)getpid(),start,argv[4]);
    if(formatted<0||formatted>=(int)sizeof(expected)) return 2;
    if(write_once(dir,"socket.ready",expected)||flock(lock,LOCK_UN)) return 2;
    char hold_path[160];
    snprintf(hold_path,sizeof(hold_path),
             "/tmp/wmesh-rtt-preopen-vm-hold-child-%s",argv[3]);
    struct stat hold_st;
    if(lstat(hold_path,&hold_st)==0) {
        if(!S_ISREG(hold_st.st_mode)||hold_st.st_uid||hold_st.st_gid||
           (hold_st.st_mode&07777)!=0600||hold_st.st_nlink!=1||
           write_once(dir,"vm.child.held","held\n")) return 2;
        for(int i=0;i<300;i++) {
            if(lstat(hold_path,&hold_st)<0) {
                if(errno!=ENOENT) return 2;
                break;
            }
            if(i==299) return 2;
            struct timespec nap={.tv_nsec=100000000}; nanosleep(&nap,NULL);
        }
    } else if(errno!=ENOENT) return 2;
    int64_t beginning,now; if(ns(&beginning)) return 2;
    for(;;) {
        if(ns(&now)||now-beginning>INT64_C(25000000000)) return 2;
        if(check_lock(dir,lock,lv,lin)) return 2;
        if(same_lock_identity(dir)||absent(dir,"stop.request")||absent(dir,"quarantine")||
           same_receipt(dir,"child.rtt.owner",child_exact)||
           same_receipt(dir,"transact.owner",txn_exact)||
           same_receipt(dir,"watch.ready",watch_exact)||
           owner(dir,"child.rtt.owner",boot,argv[3],(uint64_t)getpid(),start,0)||
           owner(dir,"transact.owner",boot,argv[3],0,0,1)||
           owner(dir,"watch.ready",boot,argv[3],0,0,0)) return 2;
        struct stat done_path;
        int done_present=fstatat(dir,"publish.done",&done_path,AT_SYMLINK_NOFOLLOW)==0;
        if(!done_present&&errno!=ENOENT) return 2;
        if(done_present) {
            if(line(dir,"publish.done",s,&st)) return 2;
            char done[WIDTH]; strcpy(done,s);
            int targetfd=openat(dir,"launch.target",O_RDONLY|O_NOFOLLOW|O_CLOEXEC);
            struct stat targetst,pst;
            if(targetfd<0||owned(targetfd,0600,&targetst)||
               line(dir,"launch.target",s,&pst)) return 2;
            close(targetfd);
            char tb[64],tn[64],arm[8],idx[32],t[32];
            if(sscanf(s,"%63s %63s %7s %31s %31s %c",tb,tn,arm,idx,t,&tail)!=5||
               strcmp(tb,boot)||strcmp(tn,argv[3])||strcmp(arm,"A")||
               strcmp(idx,argv[4])) return 2;
            uint64_t target,dd,di,dt; char db[64],dn[64],dev[32],ino[32],ts[32];
            if(number(t,&target)||
               sscanf(done,"%63s %63s %31s %31s %31s %c",db,dn,dev,ino,ts,&tail)!=5||
               strcmp(db,boot)||strcmp(dn,argv[3])||number(dev,&dd)||
               number(ino,&di)||number(ts,&dt)||target!=dt||
               dd!=(uint64_t)targetst.st_dev||di!=(uint64_t)targetst.st_ino||
               pst.st_dev!=targetst.st_dev||pst.st_ino!=targetst.st_ino||
               (int64_t)target-now<MIN_LEAD||(int64_t)target-now>MAX_LEAD)
                return 2;
            formatted=snprintf(expected,sizeof(expected),
                               "%s %s %ld %" PRIu64 " %s %" PRIu64 "\n",
                               boot,argv[3],(long)getpid(),start,argv[4],target);
            if(formatted<0||formatted>=(int)sizeof(expected)) return 2;
            if(write_once(dir,"child.rtt.target.ready",expected)||
               flock(lock,LOCK_UN)) return 2;
            if(printf("# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=%s load_start_mono_ns=%" PRIu64 "\n",
                      argv[4],target)<0||fflush(stdout)) return 2;
            /* This VM-only control helper intentionally has no send/recv path. */
            for(;;) {
                if(ns(&now)) return 2;
                if(now>=(int64_t)target+INT64_C(21000000000)) break;
                if(check_lock(dir,lock,lv,lin)||same_lock_identity(dir)||
                   absent(dir,"stop.request")||
                   absent(dir,"quarantine")||
                   same_receipt(dir,"child.rtt.owner",child_exact)||
                   same_receipt(dir,"transact.owner",txn_exact)||
                   same_receipt(dir,"watch.ready",watch_exact)||
                   owner(dir,"child.rtt.owner",boot,argv[3],(uint64_t)getpid(),start,0)||
                   owner(dir,"transact.owner",boot,argv[3],0,0,1)||
                   owner(dir,"watch.ready",boot,argv[3],0,0,0)||
                   flock(lock,LOCK_UN)) return 2;
                struct timespec nap={.tv_nsec=100000000};
                nanosleep(&nap,NULL);
            }
            close(fd6); close(fd5); return 0;
        }
        if(flock(lock,LOCK_UN)) return 2;
        struct timespec nap={.tv_nsec=100000000}; nanosleep(&nap,NULL);
    }
}
