/* Disposable QEMU prototype only: one immutable target publication. No sockets. */
#ifndef T2_PREOPEN_DISPOSABLE_VM
#error "This prototype must be built only for the disposable VM"
#endif
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <time.h>
#include <unistd.h>

#define LEAD_NS INT64_C(15000000000)
#define MIN_LEAD_NS INT64_C(10250000000)
#define MIN_REMAINING_S 70
#define MAX_LINE 256

static int decimal(const char *s) {
    if (!s || !*s) return 0;
    for (; *s; ++s) if (*s < '0' || *s > '9') return 0;
    return 1;
}
static int nonce32(const char *s) {
    if (!s || strlen(s) != 32) return 0;
    for (; *s; ++s)
        if (!(*s >= '0' && *s <= '9') && !(*s >= 'a' && *s <= 'f')) return 0;
    return 1;
}
static int parse_u64(const char *s, uint64_t *v) {
    if (!decimal(s)) return -1;
    errno = 0;
    char *end;
    unsigned long long x = strtoull(s, &end, 10);
    if (errno || *end) return -1;
    *v = (uint64_t)x;
    return 0;
}
static int mono_ns(int64_t *ns) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t) || t.tv_sec > (INT64_MAX - t.tv_nsec) / 1000000000LL)
        return -1;
    *ns = (int64_t)t.tv_sec * 1000000000LL + t.tv_nsec;
    return 0;
}
static int regular_owned(int fd, mode_t mode, uint64_t dev, uint64_t ino) {
    struct stat st;
    if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_uid != 0 || st.st_gid != 0 ||
        (st.st_mode & 07777) != mode || st.st_nlink != 1) return -1;
    if (dev && (uint64_t)st.st_dev != dev) return -1;
    if (ino && (uint64_t)st.st_ino != ino) return -1;
    return 0;
}
static int read_line_fd(int fd, char out[MAX_LINE]) {
    ssize_t n = read(fd, out, MAX_LINE);
    if (n < 2 || n >= MAX_LINE || out[n - 1] != '\n' ||
        memchr(out, '\n', (size_t)n - 1) || memchr(out, '\0', (size_t)n)) return -1;
    char extra;
    if (read(fd, &extra, 1) != 0) return -1;
    out[n - 1] = '\0';
    return 0;
}
static int read_owned(int dir, const char *name, char out[MAX_LINE]) {
    int fd = openat(dir, name, O_RDONLY | O_NONBLOCK | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return -1;
    int rc = regular_owned(fd, 0600, 0, 0) || read_line_fd(fd, out);
    close(fd);
    return rc ? -1 : 0;
}
static int empty_owned(int dir, const char *name) {
    int fd = openat(dir, name, O_RDONLY | O_NONBLOCK | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return -1;
    char byte;
    int rc = regular_owned(fd, 0600, 0, 0) || read(fd, &byte, 1) != 0;
    close(fd);
    return rc ? -1 : 0;
}
static int absent(int dir, const char *name) {
    struct stat st;
    if (fstatat(dir, name, &st, AT_SYMLINK_NOFOLLOW) == 0) return -1;
    return errno == ENOENT ? 0 : -1;
}
static int self_vm(void) {
    if (geteuid() != 0) return -1;
    int fd = open("/tmp/wmesh-disposable-vm-authorized", O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return -1;
    char line[MAX_LINE];
    int rc = regular_owned(fd, 0600, 0, 0) || read_line_fd(fd, line) ||
             strcmp(line, "I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY");
    close(fd);
    if (rc || access("/sys/class/net/eth5", F_OK) == 0 ||
        access("/sys/class/net/wmbhsta0", F_OK) == 0) return -1;
    fd = open("/proc/device-tree/model", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    char model[MAX_LINE] = {0};
    ssize_t n = read(fd, model, sizeof(model) - 1);
    close(fd);
    if (n <= 0 || (!strstr(model, "QEMU") && !strstr(model, "qemu") &&
                   !strstr(model, "linux,dummy-virt"))) return -1;
    return 0;
}
static int boot_id(char out[MAX_LINE]) {
    int fd = open("/proc/sys/kernel/random/boot_id", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    int rc = read_line_fd(fd, out);
    close(fd);
    return rc;
}
static int proc_live(uint64_t pid, uint64_t expected_start) {
    if (pid < 2 || pid > INT32_MAX) return -1;
    char path[64];
    if (snprintf(path, sizeof(path), "/proc/%" PRIu64 "/stat", pid) >= (int)sizeof(path)) return -1;
    int fd = open(path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    char buf[4096];
    ssize_t n = read(fd, buf, sizeof(buf) - 1);
    close(fd);
    if (n <= 0 || n >= (ssize_t)sizeof(buf) - 1) return -1;
    buf[n] = '\0';
    char *end = strrchr(buf, ')');
    if (!end || end[1] != ' ') return -1;
    *end = '\0';
    char head[32];
    if (snprintf(head, sizeof(head), "%" PRIu64 " (", pid) >= (int)sizeof(head) ||
        strncmp(buf, head, strlen(head))) return -1;
    char *save = NULL;
    char *tok = strtok_r(end + 2, " \n", &save);
    if (!tok || (strcmp(tok, "R") && strcmp(tok, "S"))) return -1;
    for (int field = 4; field <= 22; ++field) {
        tok = strtok_r(NULL, " \n", &save);
        if (!tok) return -1;
        if (field == 22) {
            uint64_t start;
            if (parse_u64(tok, &start) || start != expected_start) return -1;
        }
    }
    return kill((pid_t)pid, 0) == 0 ? 0 : -1;
}
static int owner_line(const char *line, const char *boot, const char *nonce,
                      int transaction, uint64_t *pid, uint64_t *start) {
    char b[64], n[64], role[16], p[32], s[32], tail;
    int got = transaction ? sscanf(line, "%63s %63s %15s %31s %31s %c", b,n,role,p,s,&tail)
                          : sscanf(line, "%63s %63s %31s %31s %c", b,n,p,s,&tail);
    if (got != (transaction ? 5 : 4) || strcmp(b, boot) || strcmp(n, nonce) ||
        (transaction && strcmp(role, "root")) || parse_u64(p, pid) ||
        parse_u64(s, start)) return -1;
    return proc_live(*pid, *start);
}
static int write_all(int fd, const char *data, size_t n) {
    while (n) {
        ssize_t x = write(fd, data, n);
        if (x <= 0) return -1;
        data += x; n -= (size_t)x;
    }
    return 0;
}
static int vm_marker(const char *kind, const char *nonce) {
    char path[128];
    if (snprintf(path, sizeof(path), "/tmp/wmesh-rtt-preopen-vm-%s-%s", kind, nonce) >=
        (int)sizeof(path)) return -1;
    struct stat st;
    if (lstat(path, &st)) return errno == ENOENT ? 0 : -1;
    if (!S_ISREG(st.st_mode) || st.st_uid || st.st_gid ||
        (st.st_mode & 07777) != 0600 || st.st_nlink != 1) return -1;
    return 1;
}
static int vm_pause(int dir, const char *kind, const char *nonce) {
    int present = vm_marker(kind, nonce);
    if (present <= 0) return present;
    char name[64];
    if (snprintf(name, sizeof(name), "vm.pause.%s.entered", kind) >= (int)sizeof(name)) return -1;
    int fd = openat(dir, name, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    close(fd);
    for (int i = 0; i < 300; ++i) {
        present = vm_marker(kind, nonce);
        if (present == 0) return 0;
        if (present < 0) return -1;
        struct timespec t = {.tv_sec = 0, .tv_nsec = 100000000};
        if (nanosleep(&t, NULL) && errno != EINTR) return -1;
    }
    return -1;
}
static int claim_once(int dir, const char *boot, const char *nonce,
                      uint64_t *claim_dev, uint64_t *claim_ino) {
    char line[MAX_LINE];
    int n = snprintf(line, sizeof(line), "%s %s root\n", boot, nonce);
    if (n <= 0 || n >= (int)sizeof(line) || absent(dir, "publish.intent")) return -1;
    int fd = openat(dir, "publish.intent", O_WRONLY | O_CREAT | O_EXCL |
                    O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    int fault = vm_marker("partial-claim", nonce);
    if (fault < 0) { close(fd); return -1; }
    if (fault == 1) {
        /* Deliberately incomplete VM receipt; no second attempt may proceed. */
        (void)write_all(fd, line, (size_t)n / 2);
        close(fd);
        return -1;
    }
    struct stat st;
    int rc = write_all(fd, line, (size_t)n) || fsync(fd) ||
             regular_owned(fd, 0600, 0, 0) || fstat(fd, &st);
    if (!rc) { *claim_dev = (uint64_t)st.st_dev; *claim_ino = (uint64_t)st.st_ino; }
    close(fd);
    /* Even a failed fsync/write leaves an intent: the nonce is consumed. */
    if (rc || fsync(dir)) return -1;
    return 0;
}
static int claim_unchanged(int dir, const char *boot, const char *nonce,
                           uint64_t dev, uint64_t ino) {
    int fd = openat(dir, "publish.intent", O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return -1;
    char line[MAX_LINE], expected[MAX_LINE];
    int n = snprintf(expected, sizeof(expected), "%s %s root", boot, nonce);
    int rc = n <= 0 || n >= (int)sizeof(expected) ||
             regular_owned(fd, 0600, dev, ino) || read_line_fd(fd, line) ||
             strcmp(line, expected);
    close(fd);
    return rc ? -1 : 0;
}
static int prepare_temp(int dir, const char *line, char tmp[64]) {
    if (snprintf(tmp, 64, "launch.target.tmp.%ld", (long)getpid()) >= 64) return -1;
    if (absent(dir, "launch.target") || absent(dir, tmp)) return -1;
    int fd = openat(dir, tmp, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    int rc = write_all(fd, line, strlen(line)) || fsync(fd) || regular_owned(fd, 0600, 0, 0);
    close(fd);
    if (rc) return -1; /* Ambiguous temp is retained; no replay. */
    return 0;
}
static int commit_temp(int dir, const char *tmp, const char *nonce) {
    if (linkat(dir, tmp, dir, "launch.target", 0)) return -1;
    /* A failure after link consumes this nonce; the target is not replayed. */
    if (vm_marker("fail-post-link", nonce) != 0) return -1;
    if (fsync(dir)) return -1;
    if (unlinkat(dir, tmp, 0) || fsync(dir)) return -1;
    return 0;
}
static int commit_done(int dir, const char *boot, const char *nonce,
                       const char *target_line, int64_t target_ns) {
    int target_fd = openat(dir, "launch.target", O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (target_fd < 0 || regular_owned(target_fd, 0600, 0, 0)) {
        if (target_fd >= 0) close(target_fd);
        return -1;
    }
    struct stat st, path_st;
    char actual[MAX_LINE];
    if (fstat(target_fd, &st) ||
        fstatat(dir, "launch.target", &path_st, AT_SYMLINK_NOFOLLOW) ||
        !S_ISREG(path_st.st_mode) || path_st.st_dev != st.st_dev ||
        path_st.st_ino != st.st_ino || read_line_fd(target_fd, actual)) {
        close(target_fd); return -1;
    }
    close(target_fd);
    size_t target_len = strlen(target_line);
    if (target_len < 2 || target_line[target_len - 1] != '\n' ||
        strlen(actual) != target_len - 1 ||
        memcmp(actual, target_line, target_len - 1) ||
        absent(dir, "publish.done")) return -1;
    char done[MAX_LINE];
    int n = snprintf(done, sizeof(done), "%s %s %" PRIu64 " %" PRIu64
                 " %" PRId64 "\n", boot, nonce, (uint64_t)st.st_dev,
                 (uint64_t)st.st_ino, target_ns);
    if (n <= 0 || n >= (int)sizeof(done)) return -1;
    int fd = openat(dir, "publish.done", O_WRONLY | O_CREAT | O_EXCL |
                    O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    int rc = write_all(fd, done, (size_t)n) || fsync(fd) ||
             regular_owned(fd, 0600, 0, 0);
    close(fd);
    return rc || fsync(dir) ? -1 : 0;
}
static int same_lock(int dir, uint64_t dev, uint64_t ino) {
    struct stat st;
    if (fstatat(dir, "tx.lock", &st, AT_SYMLINK_NOFOLLOW) ||
        !S_ISREG(st.st_mode) || st.st_uid || st.st_gid ||
        (st.st_mode & 07777) != 0600 || st.st_nlink != 1 ||
        (uint64_t)st.st_dev != dev || (uint64_t)st.st_ino != ino) return -1;
    return 0;
}
int main(int argc, char **argv) {
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    uint64_t vm_expiry=0,vm_txn_pid=0,vm_txn_start=0;
    uint64_t vm_child_pid=0,vm_child_start=0,vm_watch_pid=0,vm_watch_start=0;
    uint64_t vm_lock_dev=0,vm_lock_ino=0;
#define VM_REFUSE(reason) do { \
    int vm_errno=errno; \
    int64_t vm_stamp=-1; (void)mono_ns(&vm_stamp); \
    fprintf(stderr,"publisher_vm_refuse stage=%s mono_ns=%" PRId64 \
            " expiry_ns=%" PRIu64 " txn=%" PRIu64 "/%" PRIu64 \
            " child=%" PRIu64 "/%" PRIu64 " watch=%" PRIu64 "/%" PRIu64 \
            " lock=%" PRIu64 "/%" PRIu64 " errno=%d\n",reason,vm_stamp,vm_expiry, \
            vm_txn_pid,vm_txn_start,vm_child_pid,vm_child_start, \
            vm_watch_pid,vm_watch_start,vm_lock_dev,vm_lock_ino,vm_errno); \
    return 2; \
} while(0)
#else
#define VM_REFUSE(reason) do { return 2; } while(0)
#endif
    if (argc == 2 && !strcmp(argv[1], "clock") && !self_vm()) {
        int64_t clock;
        if (mono_ns(&clock)) return 2;
        return printf("%" PRId64 "\n", clock) > 0 && fflush(stdout) == 0 ? 0 : 2;
    }
    /* publish NONCE32 IFINDEX STATE_DEV STATE_INO LOCK_DEV LOCK_INO */
    if (argc != 8 || strcmp(argv[1], "publish") || !nonce32(argv[2]) ||
        !decimal(argv[3]) || self_vm()) VM_REFUSE("arguments_or_vm");
    uint64_t dev, ino, lock_dev, lock_ino;
    if (parse_u64(argv[4], &dev) || parse_u64(argv[5], &ino) ||
        parse_u64(argv[6], &lock_dev) || parse_u64(argv[7], &lock_ino) ||
        !dev || !ino || !lock_dev || !lock_ino) VM_REFUSE("identity_arguments");
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_lock_dev=lock_dev; vm_lock_ino=lock_ino;
#endif
    char path[128];
    if (snprintf(path, sizeof(path), "/tmp/run/wmesh-matched-service-v1-root-%s", argv[2]) >= (int)sizeof(path)) VM_REFUSE("state_path");
    int dir = open(path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    if (dir < 0) VM_REFUSE("state_open");
    struct stat st;
    if (fstat(dir, &st) || !S_ISDIR(st.st_mode) || st.st_uid || st.st_gid ||
        (st.st_mode & 07777) != 0700 || (uint64_t)st.st_dev != dev || (uint64_t)st.st_ino != ino) VM_REFUSE("state_identity");
    int lock = openat(dir, "tx.lock", O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (lock < 0) VM_REFUSE("lock_open");
    if (regular_owned(lock, 0600, lock_dev, lock_ino)) VM_REFUSE("lock_identity");
    int64_t wait_start=0,wait_end=0;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    unsigned wait_attempts=0;
#endif
    for (;;) {
        if (flock(lock, LOCK_EX | LOCK_NB)==0) break;
        int lock_errno=errno;
        if (lock_errno!=EWOULDBLOCK && lock_errno!=EAGAIN) {
            errno=lock_errno;
            VM_REFUSE("lock_error");
        }
        if (wait_start==0) {
            if (mono_ns(&wait_start) || wait_start<0 ||
                wait_start>INT64_MAX-INT64_C(2000000000))
                VM_REFUSE("lock_wait_clock");
            /* This immutable receipt only shortens the pre-lock wait. All
             * authority and lease checks below are repeated under lock. */
            char hint[MAX_LINE],hb[64],hn[64],hr[16],hp[32],he[32],extra;
            uint64_t prepared_hint=0,expiry_hint=0;
            if (read_owned(dir,"launch.prepare",hint) ||
                sscanf(hint,"%63s %63s %15s %31s %31s %c",
                       hb,hn,hr,hp,he,&extra)!=5 ||
                parse_u64(hp,&prepared_hint) || parse_u64(he,&expiry_hint) ||
                prepared_hint>UINT64_MAX-UINT64_C(6000000000) ||
                expiry_hint!=prepared_hint+UINT64_C(6000000000) ||
                expiry_hint>INT64_MAX) VM_REFUSE("lock_wait_hint");
            wait_end=wait_start+INT64_C(2000000000);
            if ((int64_t)expiry_hint<wait_end) wait_end=(int64_t)expiry_hint;
        }
#ifdef T2_RTT_POSTTARGET_VM_DIAG
        if (wait_attempts==0) {
            int locks=open("/proc/locks", O_RDONLY | O_NONBLOCK | O_CLOEXEC);
            fprintf(stderr,"publisher_vm_locks expected_dev=%" PRIu64
                    " expected_ino=%" PRIu64 " open_errno=%d\n",
                    lock_dev,lock_ino,locks<0?errno:0);
            if (locks>=0) {
                char raw[16384]; ssize_t got=read(locks,raw,sizeof(raw));
                if (got>0) (void)fwrite(raw,1,(size_t)got,stderr);
                fprintf(stderr,"\npublisher_vm_locks_bytes=%zd\n",got);
                close(locks);
            }
        }
#endif
#ifdef T2_RTT_POSTTARGET_VM_DIAG
        wait_attempts++;
#endif
        int64_t waiting_now=0;
        if (mono_ns(&waiting_now)) VM_REFUSE("lock_wait_clock");
        if (waiting_now>=wait_end) {
            errno=lock_errno;
            VM_REFUSE("lock_wait_expired");
        }
        struct timespec pause={.tv_sec=0,.tv_nsec=1000000};
        if (nanosleep(&pause,NULL) && errno!=EINTR)
            VM_REFUSE("lock_wait_sleep");
    }
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    if (wait_attempts) {
        int64_t acquired=-1; (void)mono_ns(&acquired);
        fprintf(stderr,"publisher_vm_lock_wait attempts=%u start_ns=%" PRId64
                " acquired_ns=%" PRId64 " cap_ns=%" PRId64 "\n",
                wait_attempts,wait_start,acquired,wait_end);
    }
#endif
    if (same_lock(dir, lock_dev, lock_ino) ||
        empty_owned(dir, "active") ||
        absent(dir, "stop.request") || absent(dir, "quarantine") ||
        absent(dir, "launch.target") || absent(dir, "publish.intent")) VM_REFUSE("namespace");
    char boot[MAX_LINE], file[MAX_LINE];
    if (boot_id(boot) || read_owned(dir, "boot", file) || strcmp(file, boot) ||
        read_owned(dir, "nonce", file) || strcmp(file, argv[2]) ||
        read_owned(dir, "role", file) || strcmp(file, "root") ||
        read_owned(dir, "arm", file) || strcmp(file, "A") ||
        read_owned(dir, "ifindex.6", file) || strcmp(file, argv[3])) VM_REFUSE("boot_role_arm_ifindex");
    uint64_t pid, start, txn_pid, txn_start, child_pid, child_start, watch_pid, watch_start;
    if (read_owned(dir, "transact.owner", file) ||
        owner_line(file, boot, argv[2], 1, &pid, &start)) VM_REFUSE("transaction_owner");
    txn_pid = pid; txn_start = start;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_txn_pid=pid; vm_txn_start=start;
#endif
    if (
        read_owned(dir, "child.rtt.owner", file) ||
        owner_line(file, boot, argv[2], 0, &pid, &start)) VM_REFUSE("child_owner");
    child_pid = pid; child_start = start;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_child_pid=pid; vm_child_start=start;
#endif
    if (read_owned(dir, "watch.ready", file) ||
        owner_line(file, boot, argv[2], 0, &pid, &start)) VM_REFUSE("watch_owner");
    watch_pid = pid; watch_start = start;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_watch_pid=pid; vm_watch_start=start;
#endif
    char owner_copy[MAX_LINE];
    if (read_owned(dir, "child.rtt.owner", owner_copy) ||
        read_owned(dir, "child.rtt.approved", file) || strcmp(file, owner_copy)) VM_REFUSE("child_approval");
    char socket_ready[MAX_LINE];
    if (snprintf(socket_ready, sizeof(socket_ready), "%s %s", owner_copy, argv[3]) >=
        (int)sizeof(socket_ready) || read_owned(dir, "socket.ready", file) ||
        strcmp(file, socket_ready)) VM_REFUSE("socket_ready");
    int64_t now;
    if (mono_ns(&now) || now > INT64_MAX - LEAD_NS || read_owned(dir, "deadline", file)) VM_REFUSE("guardian_deadline_read");
    uint64_t deadline;
    if (parse_u64(file, &deadline) || deadline > INT64_MAX / UINT64_C(1000000000) ||
        (int64_t)(deadline * UINT64_C(1000000000)) - now <
            (int64_t)MIN_REMAINING_S * INT64_C(1000000000)) VM_REFUSE("guardian_margin");
    if (read_owned(dir, "launch.prepare", file)) VM_REFUSE("prepare_read");
    char b[64], n[64], role[16], prep[32], exp[32], tail;
    if (sscanf(file, "%63s %63s %15s %31s %31s %c", b,n,role,prep,exp,&tail) != 5 ||
        strcmp(b,boot) || strcmp(n,argv[2]) || strcmp(role,"root")) VM_REFUSE("prepare_shape");
    uint64_t prepared=0, expiry=0;
    if (parse_u64(prep, &prepared) || parse_u64(exp, &expiry) ||
        (uint64_t)now > expiry || expiry != prepared + UINT64_C(6000000000)) {
#ifdef T2_RTT_POSTTARGET_VM_DIAG
        vm_expiry=expiry;
#endif
        VM_REFUSE("prepare_lease");
    }
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    vm_expiry=expiry;
#endif
    if (read_owned(dir, "launch.approved", file)) VM_REFUSE("approval_read");
    char approved[MAX_LINE];
    if (snprintf(approved,sizeof(approved),"%s %s",boot,argv[2]) >= (int)sizeof(approved) || strcmp(file,approved)) VM_REFUSE("approval_shape");
    /* Last clock read is still under the exact lock, immediately before publication. */
    if (mono_ns(&now) || (uint64_t)now > expiry || now > INT64_MAX - LEAD_NS)
        VM_REFUSE("final_lease");
    if (same_lock(dir, lock_dev, lock_ino)) VM_REFUSE("final_lock");
    if (proc_live(txn_pid, txn_start)) VM_REFUSE("final_transaction");
    if (proc_live(child_pid, child_start)) VM_REFUSE("final_child");
    if (absent(dir, "stop.request") || absent(dir, "quarantine"))
        VM_REFUSE("final_stop_or_quarantine");
    int64_t target_value = now + LEAD_NS;
    char target[MAX_LINE];
    if (snprintf(target,sizeof(target),"%s %s A %s %" PRId64 "\n",
                 boot,argv[2],argv[3],target_value) >= (int)sizeof(target)) VM_REFUSE("target_format");
    uint64_t claim_dev, claim_ino;
    if (claim_once(dir, boot, argv[2], &claim_dev, &claim_ino)) VM_REFUSE("claim_once");
    if (vm_pause(dir, "after-claim", argv[2])) return 2;
    char tmp[64];
    if (prepare_temp(dir, target, tmp)) return 2;
    if (vm_pause(dir, "after-temp", argv[2])) return 2;
    /* The durable temp may have stalled; no permission comes from old checks. */
    if (read_owned(dir, "deadline", file) || parse_u64(file, &deadline) ||
        deadline > INT64_MAX / UINT64_C(1000000000) ||
        read_owned(dir, "transact.owner", file) ||
        owner_line(file, boot, argv[2], 1, &pid, &start) ||
        pid != txn_pid || start != txn_start ||
        read_owned(dir, "child.rtt.owner", file) ||
        owner_line(file, boot, argv[2], 0, &pid, &start) ||
        pid != child_pid || start != child_start ||
        read_owned(dir, "watch.ready", file) ||
        owner_line(file, boot, argv[2], 0, &pid, &start) ||
        pid != watch_pid || start != watch_start ||
        claim_unchanged(dir, boot, argv[2], claim_dev, claim_ino) ||
        same_lock(dir, lock_dev, lock_ino) ||
        empty_owned(dir, "active") ||
        absent(dir, "stop.request") || absent(dir, "quarantine") ||
        absent(dir, "launch.target") ||
        mono_ns(&now) || (uint64_t)now > expiry ||
        (int64_t)(deadline * UINT64_C(1000000000)) - now <
            (int64_t)MIN_REMAINING_S * INT64_C(1000000000)) return 2;
    if (target_value - now < MIN_LEAD_NS || target_value - now > LEAD_NS) return 2;
    if (commit_temp(dir, tmp, argv[2])) return 2;
    /* VM fault interleaving only: permit stop to acquire this exact inode
     * after a visible link, before the durability completion receipt. */
    int yield = vm_marker("yield-after-link", argv[2]);
    if (yield < 0) return 2;
    if (yield == 1) {
        if (flock(lock, LOCK_UN) || vm_pause(dir, "yield-after-link", argv[2]) ||
            flock(lock, LOCK_EX | LOCK_NB)) return 2;
    }
    /* A visible target alone has no authority: a failure here consumes the
     * nonce but never writes the durable completion receipt. */
    if (vm_pause(dir, "before-done", argv[2]) ||
        vm_marker("fail-before-done", argv[2]) != 0 ||
        same_lock(dir, lock_dev, lock_ino) ||
        proc_live(txn_pid, txn_start) || proc_live(child_pid, child_start) ||
        proc_live(watch_pid, watch_start) ||
        absent(dir, "stop.request") || absent(dir, "quarantine") ||
        mono_ns(&now) || target_value - now < MIN_LEAD_NS ||
        commit_done(dir, boot, argv[2], target, target_value)) return 2;
    if (write_all(STDOUT_FILENO,target,strlen(target))) return 2;
    return 0;
}
