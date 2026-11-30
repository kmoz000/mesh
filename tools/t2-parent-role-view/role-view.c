/* Run a private T2 mesh actor with only its appointed, already-owned APs.
 * role-view [athN wifiN IFINDEX BSSID]... -- /absolute/program [arguments]
 * The caller's watchdog owns the actor and the independently leased APs. */
#define _GNU_SOURCE
#include <ctype.h>
#include <errno.h>
#include <fcntl.h>
#include <net/if.h>
#include <sched.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mount.h>
#include <sys/stat.h>
#include <unistd.h>

struct ap {
    const char *name, *radio, *idx, *mac;
    char owner[128], ctrl[128], sock[160];
    int owner_fd, socket_fd;
};

static void fail(const char *message) {
    fprintf(stderr, "role-view: %s\n", message);
    exit(1);
}
static void must(int rc, const char *name) {
    if (rc < 0) { perror(name); exit(1); }
}
static bool numbered(const char *s, const char *prefix, unsigned low, unsigned high) {
    size_t n = strlen(prefix);
    if (strncmp(s, prefix, n) || !s[n] || (s[n]=='0' && s[n+1])) return false;
    if (strlen(s+n)>2 || strspn(s+n, "0123456789") != strlen(s+n)) return false;
    unsigned k = (unsigned)atoi(s+n);
    return k >= low && k <= high;
}
static void expect(int dir, const char *name, const char *value) {
    int fd = openat(dir, name, O_RDONLY|O_CLOEXEC|O_NOFOLLOW);
    must(fd, name);
    char buf[96];
    ssize_t n = read(fd, buf, sizeof(buf)-1);
    close(fd);
    if (n <= 0 || n >= (ssize_t)sizeof(buf)-1) fail("invalid identity read");
    if (buf[n-1]=='\n') --n;
    buf[n]=0;
    if (strcmp(buf, value)) fail("live identity differs from requested AP");
}
static void inspect(struct ap *ap) {
    if (!numbered(ap->name,"ath",4,31) || !numbered(ap->radio,"wifi",0,31))
        fail("expected numeric private AP and QSDK radio");
    char path[128];
    snprintf(path,sizeof(path),"/sys/class/net/%s",ap->name);
    int live=open(path,O_RDONLY|O_DIRECTORY|O_CLOEXEC);
    must(live,"open live interface");
    expect(live,"ifindex",ap->idx); expect(live,"address",ap->mac);
    char phy[128], radio_phy[128];
    ssize_t n=readlinkat(live,"phy80211",phy,sizeof(phy)-1);
    if (n<1 || n>=(ssize_t)sizeof(phy)-1) fail("missing AP PHY");
    phy[n]=0;
    const char *base=strrchr(phy,'/');
    if (!base || !numbered(base+1,"phy",0,99)) fail("invalid AP PHY");
    snprintf(path,sizeof(path),"/sys/class/net/%s/phy80211",ap->radio);
    n=readlink(path,radio_phy,sizeof(radio_phy)-1);
    if (n<1 || n>=(ssize_t)sizeof(radio_phy)-1) fail("missing anchor PHY");
    radio_phy[n]=0;
    if (!strrchr(radio_phy,'/') || strcmp(strrchr(radio_phy,'/'),base)) fail("radio differs from AP PHY");
    snprintf(ap->owner,sizeof(ap->owner),"/var/run/wmeshd-root-ap-%s",ap->name);
    snprintf(ap->ctrl,sizeof(ap->ctrl),"/var/run/hostapd-%s",ap->radio);
    snprintf(ap->sock,sizeof(ap->sock),"%s/%s",ap->ctrl,ap->name);
    ap->owner_fd=open(ap->owner,O_RDONLY|O_NOFOLLOW|O_DIRECTORY|O_CLOEXEC);
    must(ap->owner_fd,"open AP receipt directory");
    struct stat st;
    must(fstat(ap->owner_fd,&st),"stat AP receipts");
    if (st.st_uid || (st.st_mode&0777)!=0700) fail("untrusted AP receipt directory");
    snprintf(path,sizeof(path),"%s:%s",base+1,ap->name);
    expect(ap->owner_fd,"owner",path); expect(ap->owner_fd,"ifindex",ap->idx);
    expect(ap->owner_fd,"qsdk-ready",ap->idx); expect(ap->owner_fd,"mac",ap->mac);
    ap->socket_fd=open(ap->sock,O_PATH|O_NOFOLLOW|O_CLOEXEC);
    must(ap->socket_fd,"open AP socket");
    must(fstat(ap->socket_fd,&st),"stat AP socket");
    if (!S_ISSOCK(st.st_mode) || st.st_uid) fail("invalid AP socket");
    close(live);
}
static void pin(int fd, const char *target) {
    char source[64];
    snprintf(source,sizeof(source),"/proc/self/fd/%d",fd);
    must(mount(source,target,NULL,MS_BIND,NULL),"bind AP object");
    must(mount(NULL,target,NULL,MS_REMOUNT|MS_BIND|MS_RDONLY|MS_NOSUID|MS_NODEV|MS_NOEXEC,NULL),"read-only AP bind");
    close(fd);
}
int main(int argc, char **argv) {
    /* Pin objects from our private copy of the mount tree, before hiding
     * the chassis runtime. Linux forbids bind sources from another tree. */
    must(unshare(CLONE_NEWNS),"private mount namespace");
    must(mount(NULL,"/",NULL,MS_REC|MS_PRIVATE,NULL),"private mount propagation");
    struct ap aps[2];
    int pos=1, count=0;
    while (pos<argc && strcmp(argv[pos],"--")) {
        if (count==2 || argc-pos<4) fail("at most two AP appointments are supported");
        struct ap ap={.name=argv[pos],.radio=argv[pos+1],.idx=argv[pos+2],.mac=argv[pos+3]};
        if (count && !strcmp(aps[0].name,ap.name)) fail("duplicate AP appointment");
        inspect(&ap);
        aps[count++]=ap; pos+=4;
    }
    if (++pos>=argc || argv[pos][0]!='/') fail("expected -- and an absolute executable");
    must(mount("tmpfs","/var/run","tmpfs",MS_NOSUID|MS_NODEV|MS_NOEXEC,"mode=0700,size=4m"),"private actor runtime");
    for (int i=0;i<count;i++) {
        struct ap *ap=&aps[i];
        must(mkdir(ap->owner,0700),"make actor receipt directory");
        pin(ap->owner_fd,ap->owner);
        if (mkdir(ap->ctrl,0700)<0 && errno!=EEXIST) { perror("make socket directory"); return 1; }
        int fd=open(ap->sock,O_CREAT|O_EXCL|O_WRONLY|O_CLOEXEC,0600);
        must(fd,"make socket target"); close(fd);
        pin(ap->socket_fd,ap->sock);
    }
    execv(argv[pos],argv+pos);
    perror("execute actor"); return 1;
}
