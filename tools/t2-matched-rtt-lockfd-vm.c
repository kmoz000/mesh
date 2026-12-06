/* VM-only prototype: create/pin one root trial lock, then exec the guard with
 * that exact no-follow lock inode on fd 9. Never stage on T2. */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#ifndef T2_PREOPEN_DISPOSABLE_VM
#error This lock-fd prototype is restricted to disposable VMs.
#endif

#define LINE 256

static int hex32(const char *s) {
    if (!s || strlen(s) != 32) return 0;
    for (size_t i = 0; i < 32; ++i)
        if (!((s[i] >= '0' && s[i] <= '9') ||
              (s[i] >= 'a' && s[i] <= 'f'))) return 0;
    return 1;
}
static int write_all(int fd, const char *p, size_t n) {
    while (n) {
        ssize_t k = write(fd, p, n);
        if (k <= 0) return -1;
        p += (size_t)k; n -= (size_t)k;
    }
    return 0;
}
static int owned_regular(int fd, mode_t mode, uint64_t dev, uint64_t ino) {
    struct stat st;
    if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_uid || st.st_gid ||
        (st.st_mode & 07777) != mode || st.st_nlink != 1) return -1;
    if (dev && (uint64_t)st.st_dev != dev) return -1;
    if (ino && (uint64_t)st.st_ino != ino) return -1;
    return 0;
}
static int one_line(int fd, char out[LINE]) {
    ssize_t n = read(fd, out, LINE);
    if (n < 2 || n >= LINE || out[n - 1] != '\n' ||
        memchr(out, '\n', (size_t)n - 1) || memchr(out, 0, (size_t)n)) return -1;
    char extra;
    if (read(fd, &extra, 1) != 0) return -1;
    out[n - 1] = 0;
    return 0;
}
static int read_owned(int dir, const char *name, char out[LINE]) {
    int fd = openat(dir, name, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return -1;
    int rc = owned_regular(fd, 0600, 0, 0) || one_line(fd, out);
    close(fd);
    return rc ? -1 : 0;
}
static int parse_u64(const char *s, uint64_t *out) {
    if (!s || !*s) return -1;
    for (const char *p = s; *p; ++p)
        if (*p < '0' || *p > '9') return -1;
    errno = 0;
    char *end;
    unsigned long long n = strtoull(s, &end, 10);
    if (errno || *end || !n) return -1;
    *out = (uint64_t)n;
    return 0;
}
static int absent(int dir, const char *name) {
    struct stat st;
    if (fstatat(dir, name, &st, AT_SYMLINK_NOFOLLOW) == 0) return -1;
    return errno == ENOENT ? 0 : -1;
}
static int vm_only(void) {
    if (geteuid() != 0 || access("/sys/class/net/eth5", F_OK) == 0 ||
        access("/sys/class/net/wmbhsta0", F_OK) == 0) return -1;
    int fd = open("/tmp/wmesh-disposable-vm-authorized",
                  O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return -1;
    char line[LINE];
    int rc = owned_regular(fd, 0600, 0, 0) || one_line(fd, line) ||
             strcmp(line, "I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY");
    close(fd);
    if (rc) return -1;
    fd = open("/proc/device-tree/model", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    char model[LINE] = {0};
    ssize_t n = read(fd, model, sizeof(model) - 1);
    close(fd);
    return n > 0 && (strstr(model, "QEMU") || strstr(model, "qemu") ||
                     strstr(model, "linux,dummy-virt")) ? 0 : -1;
}
static int boot_id(char out[LINE]) {
    int fd = open("/proc/sys/kernel/random/boot_id", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    int rc = one_line(fd, out);
    close(fd);
    return rc;
}
static int owned_dir(const char *nonce, int *dir_out, struct stat *st_out) {
    char path[160];
    if (snprintf(path, sizeof(path),
                 "/tmp/run/wmesh-matched-service-v1-root-%s", nonce) >=
        (int)sizeof(path)) return -1;
    int dir = open(path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    if (dir < 0 || fstat(dir, st_out) || !S_ISDIR(st_out->st_mode) ||
        st_out->st_uid || st_out->st_gid ||
        (st_out->st_mode & 07777) != 0700) {
        if (dir >= 0) close(dir);
        return -1;
    }
    *dir_out = dir;
    return 0;
}
static int state_identity(int dir, const char *nonce, char boot[LINE]) {
    char value[LINE];
    return boot_id(boot) || read_owned(dir, "boot", value) ||
           strcmp(value, boot) || read_owned(dir, "nonce", value) ||
           strcmp(value, nonce) || read_owned(dir, "role", value) ||
           strcmp(value, "root") ? -1 : 0;
}
static int create_lock(int dir, const struct stat *dir_st,
                       const char *boot, const char *nonce) {
    if (absent(dir, "tx.lock") || absent(dir, "tx.lock.identity")) return -1;
    int fd = openat(dir, "tx.lock", O_RDWR | O_CREAT | O_EXCL |
                    O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    struct stat st;
    int rc = owned_regular(fd, 0600, 0, 0) || fstat(fd, &st) || fsync(fd);
    close(fd);
    if (rc || fsync(dir)) return -1; /* Never reuse a partial namespace. */
    char line[LINE];
    int n = snprintf(line, sizeof(line), "%s %s %" PRIu64 " %" PRIu64
                     " %" PRIu64 " %" PRIu64 "\n", boot, nonce,
                     (uint64_t)dir_st->st_dev, (uint64_t)dir_st->st_ino,
                     (uint64_t)st.st_dev, (uint64_t)st.st_ino);
    if (n <= 0 || n >= (int)sizeof(line)) return -1;
    fd = openat(dir, "tx.lock.identity", O_WRONLY | O_CREAT | O_EXCL |
                O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    rc = write_all(fd, line, (size_t)n) || fsync(fd) ||
         owned_regular(fd, 0600, 0, 0);
    close(fd);
    if (rc || fsync(dir)) return -1;
    return printf("%s", line) == n && fflush(stdout) == 0 ? 0 : -1;
}
static int load_lock(int dir, const struct stat *dir_st,
                     const char *boot, const char *nonce) {
    char line[LINE], b[64], n[64], ds[32], is[32], dl[32], il[32], tail;
    uint64_t dir_dev, dir_ino, lock_dev, lock_ino;
    if (read_owned(dir, "tx.lock.identity", line) ||
        sscanf(line, "%63s %63s %31s %31s %31s %31s %c",
               b, n, ds, is, dl, il, &tail) != 6 ||
        strcmp(b, boot) || strcmp(n, nonce) ||
        parse_u64(ds, &dir_dev) || parse_u64(is, &dir_ino) ||
        parse_u64(dl, &lock_dev) || parse_u64(il, &lock_ino) ||
        dir_dev != (uint64_t)dir_st->st_dev ||
        dir_ino != (uint64_t)dir_st->st_ino) return -1;
    int fd = openat(dir, "tx.lock", O_RDWR | O_NOFOLLOW);
    if (fd < 0 || owned_regular(fd, 0600, lock_dev, lock_ino)) {
        if (fd >= 0) close(fd);
        return -1;
    }
    struct stat st;
    if (fstatat(dir, "tx.lock", &st, AT_SYMLINK_NOFOLLOW) ||
        (uint64_t)st.st_dev != lock_dev || (uint64_t)st.st_ino != lock_ino ||
        dup2(fd, 9) != 9) { close(fd); return -1; }
    if (fd != 9) close(fd);
    int flags = fcntl(9, F_GETFD);
    if (flags < 0 || fcntl(9, F_SETFD, flags & ~FD_CLOEXEC)) return -1;
    return 0;
}
int main(int argc, char **argv) {
    if (argc < 3 || (strcmp(argv[1], "init") && strcmp(argv[1], "exec")) ||
        !hex32(argv[2]) || vm_only()) return 2;
    int dir;
    struct stat dir_st;
    char boot[LINE];
    if (owned_dir(argv[2], &dir, &dir_st) ||
        state_identity(dir, argv[2], boot)) return 2;
    if (!strcmp(argv[1], "init")) return argc == 3 &&
        create_lock(dir, &dir_st, boot, argv[2]) == 0 ? 0 : 2;
    if (argc < 4 || load_lock(dir, &dir_st, boot, argv[2])) return 2;
    char stage[160], guard[192];
    if (snprintf(stage, sizeof(stage),
                 "/tmp/wmesh-matched-service-v1-root-%s", argv[2]) >=
            (int)sizeof(stage) ||
        snprintf(guard, sizeof(guard), "%s/guard.sh", stage) >=
            (int)sizeof(guard)) return 2;
    int stage_fd = open(stage, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    int guard_fd = stage_fd < 0 ? -1 :
        openat(stage_fd, "guard.sh", O_RDONLY | O_NOFOLLOW);
    struct stat stage_st;
    if (stage_fd < 0 || fstat(stage_fd, &stage_st) ||
        !S_ISDIR(stage_st.st_mode) || stage_st.st_uid || stage_st.st_gid ||
        (stage_st.st_mode & 07777) != 0700 || guard_fd < 0 ||
        owned_regular(guard_fd, 0755, 0, 0)) return 2;
    struct stat guard_path_st, guard_fd_st;
    if (fstat(guard_fd, &guard_fd_st) ||
        fstatat(stage_fd, "guard.sh", &guard_path_st, AT_SYMLINK_NOFOLLOW) ||
        guard_path_st.st_dev != guard_fd_st.st_dev ||
        guard_path_st.st_ino != guard_fd_st.st_ino) return 2;
    char guard_fd_path[40];
    if (snprintf(guard_fd_path, sizeof(guard_fd_path),
                 "/proc/self/fd/%d", guard_fd) >= (int)sizeof(guard_fd_path)) return 2;
    char *args[34] = {0};
    int k = 0;
    args[k++] = "/bin/sh";
    args[k++] = guard_fd_path;
    args[k++] = argv[3];
    args[k++] = "root";
    args[k++] = argv[2];
    for (int i = 4; i < argc; ++i) {
        if (k >= 33) return 2;
        args[k++] = argv[i];
    }
    args[k] = NULL;
    if (setenv("T2_PREOPEN_LOCKFD9", "1", 1)) return 2;
    execv("/bin/sh", args);
    return 2;
}
