// Clock-only leaf for a separately armed, exact-PID guardian. SOURCE ONLY.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <sys/xattr.h>
#include <unistd.h>

#define CLOCK_WALL_SECONDS 3
#define OUTPUT_BYTES 4096

static int decimal(const char *s, unsigned long long *out) {
    if (!s || !*s) return -1;
    for (const char *p = s; *p; ++p) if (*p < '0' || *p > '9') return -1;
    errno = 0;
    char *end = NULL;
    unsigned long long n = strtoull(s, &end, 10);
    if (errno || *end || !n) return -1;
    *out = n;
    return 0;
}

static int hex32(const char *s) {
    if (!s || strlen(s) != 32) return 0;
    for (unsigned i = 0; i < 32; ++i)
        if (!((s[i] >= '0' && s[i] <= '9') || (s[i] >= 'a' && s[i] <= 'f'))) return 0;
    return 1;
}

static int boot36(const char *s) {
    if (!s || strlen(s) != 36) return 0;
    for (unsigned i = 0; i < 36; ++i) {
        if (i == 8 || i == 13 || i == 18 || i == 23) { if (s[i] != '-') return 0; }
        else if (!((s[i] >= '0' && s[i] <= '9') || (s[i] >= 'a' && s[i] <= 'f'))) return 0;
    }
    return 1;
}

static int parse_boot_bytes(const char *raw, ssize_t n, char out[37]) {
    if (n != 37 || raw[36] != '\n') return -1;
    memcpy(out, raw, 36);
    out[36] = 0;
    return boot36(out) ? 0 : -1;
}

static int read_boot(char out[37]) {
    int fd = open("/proc/sys/kernel/random/boot_id", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    char raw[40] = {0};
    ssize_t n = read(fd, raw, sizeof(raw));
    int close_rc = close(fd);
    if (close_rc) return -1;
    return parse_boot_bytes(raw, n, out);
}

static int proc_start(pid_t pid, unsigned long long *start) {
    char path[64], raw[4096];
    if (snprintf(path, sizeof(path), "/proc/%ld/stat", (long)pid) >= (int)sizeof(path)) return -1;
    int fd = open(path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    ssize_t n = read(fd, raw, sizeof(raw) - 1);
    int close_rc = close(fd);
    if (n <= 0 || n == (ssize_t)sizeof(raw) - 1 || close_rc) return -1;
    raw[n] = 0;
    char *last = strrchr(raw, ')');
    if (!last || last[1] != ' ') return -1;
    char *save = NULL, *token = strtok_r(last + 2, " \n", &save);
    for (unsigned field = 1; field <= 20; ++field) {
        if (!token) return -1;
        if (field == 1 && (*token == 'Z' || *token == 'X')) return -1;
        if (field == 20) return decimal(token, start);
        token = strtok_r(NULL, " \n", &save);
    }
    return -1;
}

static int no_caps(int fd) {
    char value[256];
    errno = 0;
    ssize_t n = fgetxattr(fd, "security.capability", value, sizeof(value));
    return n < 0 && errno == ENODATA ? 0 : -1;
}

static int checked_file(int fd, const struct stat *dir, mode_t mode) {
    struct stat st;
    if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_uid != 0 ||
        (st.st_mode & 07777) != mode || st.st_nlink != 1 || st.st_dev != dir->st_dev ||
        (st.st_mode & (S_ISUID | S_ISGID)) || no_caps(fd)) return -1;
    return 0;
}

static int output(int dirfd, const struct stat *dir, const char *label,
                  const char *suffix) {
    char name[64];
    if (snprintf(name, sizeof(name), "child.%s.%s", label, suffix) >= (int)sizeof(name)) return -1;
    int fd = openat(dirfd, name, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0 || checked_file(fd, dir, 0600)) return -1;
    return fd;
}

static int default_signal(int number) {
    struct sigaction action = {.sa_handler = SIG_DFL};
    sigemptyset(&action.sa_mask);
    if (sigaction(number, &action, NULL)) return -1;
    sigset_t unblock;
    sigemptyset(&unblock); sigaddset(&unblock, number);
    return sigprocmask(SIG_UNBLOCK, &unblock, NULL);
}

#ifdef CLOCK_LEAF_VM_DIAG
static int vm_fail(unsigned phase, int saved_errno) {
    dprintf(STDERR_FILENO, "vm_leaf_pre_owner phase=%u errno=%d\n", phase, saved_errno);
    return 2;
}
#define PRE_OWNER_FAIL(phase) return vm_fail((phase), errno)
#else
#define PRE_OWNER_FAIL(phase) return 2
#endif

int main(int argc, char **argv) {
    if (argc != 7 || geteuid() != 0 || getuid() != 0 || !boot36(argv[2]) || !hex32(argv[3])) PRE_OWNER_FAIL(1);
    const char *helper = NULL;
    if (!strcmp(argv[4], "root-udp") || !strcmp(argv[4], "relay-udp")) helper = "udp-clock";
    else if (!strcmp(argv[4], "root-rtt") || !strcmp(argv[4], "relay-rtt")) helper = "icmp-rtt";
    else PRE_OWNER_FAIL(2);
    char expected_stage[PATH_MAX];
    if (snprintf(expected_stage, sizeof(expected_stage), "/tmp/wmesh-matched-clock-abi-%s", argv[3]) >=
        (int)sizeof(expected_stage) || strcmp(argv[1], expected_stage)) PRE_OWNER_FAIL(3);
    unsigned long long parent_number, expected_start;
    if (decimal(argv[5], &parent_number) || decimal(argv[6], &expected_start) ||
        parent_number > INT_MAX || (pid_t)parent_number != getppid()) PRE_OWNER_FAIL(4);
    pid_t parent = (pid_t)parent_number;
    if (prctl(PR_SET_PDEATHSIG, SIGKILL) || getppid() != parent) PRE_OWNER_FAIL(5);
    unsigned long long start;
    if (proc_start(parent, &start) || start != expected_start) PRE_OWNER_FAIL(6);
    struct stat gate;
    if (fstat(3, &gate) || !S_ISFIFO(gate.st_mode)) PRE_OWNER_FAIL(7);
    char boot[37];
    if (read_boot(boot) || strcmp(boot, argv[2])) PRE_OWNER_FAIL(8);
    int dirfd = open(argv[1], O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    struct stat dir;
    if (dirfd < 0 || fstat(dirfd, &dir) || !S_ISDIR(dir.st_mode) ||
        dir.st_uid != 0 || (dir.st_mode & 07777) != 0700) PRE_OWNER_FAIL(9);
    int helperfd = openat(dirfd, helper, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (helperfd < 0 || checked_file(helperfd, &dir, 0700)) PRE_OWNER_FAIL(10);
    int self = open("/proc/self/exe", O_RDONLY | O_CLOEXEC);
    struct stat selfst;
    if (self < 0 || fstat(self, &selfst) || (selfst.st_mode & (S_ISUID | S_ISGID)) ||
        no_caps(self)) PRE_OWNER_FAIL(11);
    close(self);
    if (default_signal(SIGALRM) || default_signal(SIGXFSZ) || default_signal(SIGTERM)) PRE_OWNER_FAIL(12);
    struct rlimit cpu = {.rlim_cur = 1, .rlim_max = 1};
    struct rlimit file = {.rlim_cur = OUTPUT_BYTES, .rlim_max = OUTPUT_BYTES};
    struct rlimit core = {.rlim_cur = 0, .rlim_max = 0};
    if (setrlimit(RLIMIT_CPU, &cpu) || setrlimit(RLIMIT_FSIZE, &file) ||
        setrlimit(RLIMIT_CORE, &core)) PRE_OWNER_FAIL(13);
    alarm(CLOCK_WALL_SECONDS);
    int out = output(dirfd, &dir, argv[4], "stdout");
    int err = output(dirfd, &dir, argv[4], "stderr");
    int owner = output(dirfd, &dir, argv[4], "owner");
    if (out < 0 || err < 0 || owner < 0) PRE_OWNER_FAIL(14);
    unsigned long long child_start;
    if (proc_start(getpid(), &child_start) ||
        dprintf(owner, "%s %s %ld %llu\n", argv[2], argv[3], (long)getpid(), child_start) < 0 ||
        fsync(owner) || fsync(dirfd)) PRE_OWNER_FAIL(15);
    char release = 0;
    if (read(3, &release, 1) != 1 || release != 'G' ||
        getppid() != parent || proc_start(parent, &start) || start != expected_start ||
        read_boot(boot) || strcmp(boot, argv[2])) return 2;
    struct stat same;
    if (stat(argv[1], &same) || same.st_dev != dir.st_dev || same.st_ino != dir.st_ino ||
        checked_file(helperfd, &dir, 0700) ||
        dup2(out, STDOUT_FILENO) < 0 || dup2(err, STDERR_FILENO) < 0) return 2;
    close(out); close(err); close(owner); close(dirfd); close(3);
    char *args[] = {(char *)helper, "clock", NULL};
    char *env[] = {"PATH=/usr/sbin:/usr/bin:/sbin:/bin", NULL};
    fexecve(helperfd, args, env);
    return 2;
}
