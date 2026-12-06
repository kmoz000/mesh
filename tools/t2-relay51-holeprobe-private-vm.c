/* Disposable OpenWrt/QEMU private-file mechanics only. No target admission. */
#define _GNU_SOURCE
#include <errno.h>
#include <dirent.h>
#include <ifaddrs.h>
#include <fcntl.h>
#include <inttypes.h>
#include <linux/falloc.h>
#include <linux/magic.h>
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <arpa/inet.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/statvfs.h>
#include <sys/vfs.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#ifndef HOLEPROBE_VM_ONLY
#define HOLEPROBE_VM_ONLY 0
#endif

#define MAX_STAGE 128
#define TAG_LEN 16
static const unsigned char tag0[TAG_LEN] = "BEFORE_PUNCH_01";
static const unsigned char tag1[TAG_LEN] = "AFTER__PUNCH_02";
static volatile sig_atomic_t alarmed;

static void on_alarm(int sig) { (void)sig; alarmed = 1; }

static int write_all(int fd, const void *buf, size_t len) {
    const unsigned char *p = buf;
    while (len) {
        ssize_t n = write(fd, p, len);
        if (n <= 0) return -1;
        p += n;
        len -= (size_t)n;
    }
    return 0;
}

static int read_exact(int fd, void *buf, size_t len) {
    unsigned char *p = buf;
    while (len) {
        ssize_t n = read(fd, p, len);
        if (n <= 0) return -1;
        p += n;
        len -= (size_t)n;
    }
    return 0;
}

static int wait_byte(int fd, unsigned char wanted) {
    struct pollfd pfd = {.fd = fd, .events = POLLIN};
    unsigned char got;
    int rc = poll(&pfd, 1, 2000);
    if (rc != 1 || !(pfd.revents & POLLIN) || read_exact(fd, &got, 1) || got != wanted) return -1;
    return 0;
}

static int receipt(int dirfd, const char *name, const char *body) {
    int fd = openat(dirfd, name, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    if (fd < 0) return -1;
    size_t n = strlen(body);
    int bad = write_all(fd, body, n) || fsync(fd);
    if (close(fd)) bad = 1;
    if (fsync(dirfd)) bad = 1;
    return bad ? -1 : 0;
}

static int read_small(int fd, char *out, size_t cap) {
    ssize_t n = read(fd, out, cap - 1);
    if (n < 0 || (size_t)n == cap - 1) return -1;
    out[n] = 0;
    return (int)n;
}

static int check_boot(const char *expected) {
    char buf[80];
    int fd = open("/proc/sys/kernel/random/boot_id", O_RDONLY | O_CLOEXEC | O_NOFOLLOW);
    if (fd < 0) return -1;
    int n = read_small(fd, buf, sizeof(buf));
    close(fd);
    if (n != 37 || buf[36] != '\n') return -1;
    buf[36] = 0;
    return strcmp(buf, expected) ? -1 : 0;
}

static int check_nonce(const char *s) {
    if (strlen(s) != 32) return -1;
    for (size_t i = 0; i < 32; i++)
        if (!((s[i] >= '0' && s[i] <= '9') || (s[i] >= 'a' && s[i] <= 'f'))) return -1;
    return 0;
}

static int file_contains(const char *path, const char *needle) {
    int fd = open(path, O_RDONLY | O_CLOEXEC | O_NOFOLLOW);
    if (fd < 0) return 0;
    unsigned char data[512];
    ssize_t n = read(fd, data, sizeof(data));
    close(fd);
    if (n <= 0 || n == (ssize_t)sizeof(data)) return 0;
    size_t want = strlen(needle);
    for (size_t i = 0; i + want <= (size_t)n; i++)
        if (!strncasecmp((const char *)data + i, needle, want)) return 1;
    return 0;
}

static int qemu_only_topology(void) {
    if (!(file_contains("/proc/device-tree/model", "qemu") ||
          file_contains("/proc/device-tree/model", "linux,dummy-virt") ||
          file_contains("/proc/device-tree/compatible", "qemu") ||
          file_contains("/proc/device-tree/compatible", "linux,dummy-virt"))) return -1;
    DIR *dir = opendir("/sys/bus/virtio/devices");
    if (!dir) return -1;
    int virtio = 0;
    struct dirent *entry;
    while ((entry = readdir(dir)) != NULL)
        if (!strncmp(entry->d_name, "virtio", 6)) virtio++;
    closedir(dir);
    if (!virtio) return -1;
    dir = opendir("/sys/class/net");
    if (!dir) return -1;
    while ((entry = readdir(dir)) != NULL) {
        const char *name = entry->d_name;
        if (!strncmp(name, "ath", 3) || !strncmp(name, "wmbh", 4) ||
            !strcmp(name, "eth5")) { closedir(dir); return -1; }
    }
    closedir(dir);
    struct ifaddrs *all = NULL;
    if (getifaddrs(&all)) return -1;
    int bad = 0;
    for (struct ifaddrs *it = all; it; it = it->ifa_next) {
        if (!it->ifa_addr || it->ifa_addr->sa_family != AF_INET) continue;
        uint32_t ip = ntohl(((struct sockaddr_in *)it->ifa_addr)->sin_addr.s_addr);
        if ((ip & UINT32_C(0xffffff00)) == UINT32_C(0xc0a81800) || /* 192.168.24/24 */
            (ip & UINT32_C(0xffffff00)) == UINT32_C(0x0a626200) || /* 10.98.98/24 */
            (ip & UINT32_C(0xffffff00)) == UINT32_C(0x0a626300) || /* 10.98.99/24 */
            (ip & UINT32_C(0xffffff00)) == UINT32_C(0x0a636300) || /* 10.99.99/24 */
            (ip & UINT32_C(0xffffff00)) == UINT32_C(0x0affff00)) bad = 1; /* 10.255.255/24 */
    }
    freeifaddrs(all);
    return bad ? -1 : 0;
}

static int mount_id_for(const char *path) {
    FILE *fp = fopen("/proc/self/mountinfo", "r");
    if (!fp) return -1;
    char *line = NULL;
    size_t cap = 0, best_len = 0;
    int best_id = -1;
    while (getline(&line, &cap, fp) > 0) {
        char *save = NULL, *field = strtok_r(line, " ", &save);
        if (!field) continue;
        char *tail = NULL;
        errno = 0;
        long parsed = strtol(field, &tail, 10);
        if (errno || !tail || *tail || parsed <= 0 || parsed > INT32_MAX) continue;
        int id = (int)parsed;
        for (int number = 2; number <= 5 && field; number++)
            field = strtok_r(NULL, " ", &save);
        if (!field || field[0] != '/') continue;
        size_t len = strlen(field);
        if (len > best_len && !strncmp(path, field, len) &&
            (field[len - 1] == '/' || path[len] == '/' || path[len] == 0)) {
            best_len = len;
            best_id = id;
        }
    }
    free(line);
    fclose(fp);
    return best_id;
}

static int proc_start(pid_t pid, unsigned long long *out) {
    char path[64], buf[1024], *end, *save, *word;
    if (snprintf(path, sizeof(path), "/proc/%ld/stat", (long)pid) >= (int)sizeof(path)) return -1;
    int fd = open(path, O_RDONLY | O_CLOEXEC | O_NOFOLLOW);
    if (fd < 0) return -1;
    int n = read_small(fd, buf, sizeof(buf));
    close(fd);
    if (n < 0 || !(end = strrchr(buf, ')')) || end[1] != ' ') return -1;
    int field = 3;
    for (word = strtok_r(end + 2, " ", &save); word; word = strtok_r(NULL, " ", &save), field++) {
        if (field == 22) {
            char *tail;
            errno = 0;
            unsigned long long value = strtoull(word, &tail, 10);
            if (errno || *tail || !value) return -1;
            *out = value;
            return 0;
        }
    }
    return -1;
}

static uint64_t mono_ns(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) return 0;
    return (uint64_t)t.tv_sec * UINT64_C(1000000000) + (uint64_t)t.tv_nsec;
}

static int check_stage(int *dirfd, char *stage, size_t cap, const char *nonce, const char *boot) {
    if (qemu_only_topology()) return -1;
    if (snprintf(stage, cap, "/tmp/wmesh-rsyslog-holeprobe-%s", nonce) >= (int)cap) return -1;
    struct stat sb;
    if (lstat(stage, &sb) || !S_ISDIR(sb.st_mode) || sb.st_uid || (sb.st_mode & 07777) != 0700) return -1;
    int fd = open(stage, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0 || fstat(fd, &sb) || !S_ISDIR(sb.st_mode) || sb.st_uid || (sb.st_mode & 07777) != 0700) return -1;
    struct stat tmp;
    if (lstat("/tmp", &tmp) || !S_ISDIR(tmp.st_mode) || sb.st_dev != tmp.st_dev ||
        mount_id_for("/tmp") < 0 || mount_id_for("/tmp") != mount_id_for(stage)) return -1;
    struct statfs type;
    if (fstatfs(fd, &type) || type.f_type != TMPFS_MAGIC || statfs("/tmp", &type) || type.f_type != TMPFS_MAGIC) return -1;
    DIR *entries = fdopendir(dup(fd));
    if (!entries) return -1;
    int count = 0;
    struct dirent *entry;
    while ((entry = readdir(entries)) != NULL) {
        if (!strcmp(entry->d_name, ".") || !strcmp(entry->d_name, "..")) continue;
        if (strcmp(entry->d_name, ".vm-sentinel")) { closedir(entries); return -1; }
        count++;
    }
    closedir(entries);
    if (count != 1) return -1;
    struct statvfs fs;
    if (fstatvfs(fd, &fs) || (uint64_t)fs.f_bavail * fs.f_frsize < 2 * 1024 * 1024) return -1;
    int sent = openat(fd, ".vm-sentinel", O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (sent < 0 || fstat(sent, &sb) || !S_ISREG(sb.st_mode) || sb.st_uid || sb.st_nlink != 1 || (sb.st_mode & 07777) != 0600) return -1;
    char buf[96], wanted[96];
    if (snprintf(wanted, sizeof(wanted), "VM_ONLY %s %s\n", boot, nonce) >= (int)sizeof(wanted)) return -1;
    int n = read_small(sent, buf, sizeof(buf));
    close(sent);
    if (n != (int)strlen(wanted) || memcmp(buf, wanted, (size_t)n)) return -1;
    *dirfd = fd;
    return 0;
}

static int child_run(int dirfd, int gate0, int ack0, int gate1, int ack1, pid_t parent, dev_t dev, ino_t ino) {
    if (prctl(PR_SET_PDEATHSIG, SIGKILL) || getppid() != parent) return 110;
    int fd = openat(dirfd, "sample", O_WRONLY | O_APPEND | O_NOFOLLOW | O_CLOEXEC);
    struct stat sb;
    if (fd < 0 || fstat(fd, &sb) || sb.st_dev != dev || sb.st_ino != ino || !(fcntl(fd, F_GETFL) & O_APPEND)) return 111;
    unsigned long long start;
    if (proc_start(getpid(), &start)) return 112;
    char body[96];
    snprintf(body, sizeof(body), "%ld %llu %d\n", (long)getpid(), start, fd);
    if (receipt(dirfd, "child.owner", body)) return 113;
    if (wait_byte(gate0, 'G')) return 114;
    if (write_all(fd, tag0, TAG_LEN) || fsync(fd) || write_all(ack0, "A", 1)) return 115;
    if (wait_byte(gate1, 'H')) return 116;
    if (write_all(fd, tag1, TAG_LEN) || fsync(fd) || write_all(ack1, "B", 1)) return 117;
    close(fd);
    return 0;
}

static int check_child_owner(int dirfd, const char *stage, pid_t pid, unsigned long long start, dev_t dev, ino_t ino) {
    int fd = -1;
    for (int i = 0; i < 100 && !alarmed; i++) {
        fd = openat(dirfd, "child.owner", O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
        if (fd >= 0) break;
        if (errno != ENOENT) return -1;
        struct timespec pause = {.tv_nsec = 20000000};
        nanosleep(&pause, NULL);
    }
    if (fd < 0) return -1;
    struct stat owner_stat;
    char body[96];
    int n = read_small(fd, body, sizeof(body));
    if (fstat(fd, &owner_stat) || close(fd) || n < 0 || !S_ISREG(owner_stat.st_mode) || owner_stat.st_uid || owner_stat.st_nlink != 1 || (owner_stat.st_mode & 07777) != 0600) return -1;
    long owner_pid;
    unsigned long long owner_start;
    int child_fd, used = 0;
    if (sscanf(body, "%ld %llu %d%n", &owner_pid, &owner_start, &child_fd, &used) != 3 || body[used] != '\n' || body[used + 1] || owner_pid != pid || owner_start != start || child_fd < 0) return -1;
    char path[160], target[160], info[512];
    if (snprintf(path, sizeof(path), "/proc/%ld/fd/%d", (long)pid, child_fd) >= (int)sizeof(path)) return -1;
    ssize_t link_n = readlink(path, target, sizeof(target) - 1);
    if (link_n < 0) return -1;
    target[link_n] = 0;
    char expected[160];
    if (snprintf(expected, sizeof(expected), "%s/sample", stage) >= (int)sizeof(expected) || strcmp(target, expected)) return -1;
    if (snprintf(path, sizeof(path), "/proc/%ld/fdinfo/%d", (long)pid, child_fd) >= (int)sizeof(path)) return -1;
    fd = open(path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0 || read_small(fd, info, sizeof(info)) < 0) return -1;
    close(fd);
    char *flags = strstr(info, "flags:");
    if (!flags) return -1;
    unsigned long bits = strtoul(flags + 6, NULL, 8);
    if (!(bits & O_APPEND)) return -1;
    struct stat sample;
    if (fstatat(dirfd, "sample", &sample, AT_SYMLINK_NOFOLLOW) || sample.st_dev != dev || sample.st_ino != ino) return -1;
    return 0;
}

static int reap_bounded(pid_t pid, int *status, int milliseconds) {
    for (int elapsed = 0; elapsed < milliseconds; elapsed += 20) {
        pid_t got = waitpid(pid, status, WNOHANG);
        if (got == pid) return 0;
        if (got < 0) return -1;
        struct timespec pause = {.tv_nsec = 20000000};
        nanosleep(&pause, NULL);
    }
    return -1;
}

static int private_probe(const char *nonce, const char *boot) {
    char stage[MAX_STAGE], body[192];
    int dirfd = -1, fd = -1, gate0[2], ack0[2], gate1[2], ack1[2];
    pid_t child = -1;
    int child_status = -1, rc = 3;
    unsigned char *pattern = NULL, *verify = NULL;
    pid_t parent_pid = getpid();
    if (check_nonce(nonce) || check_boot(boot) || check_stage(&dirfd, stage, sizeof(stage), nonce, boot)) return 3;
    long page = sysconf(_SC_PAGESIZE);
    if (page < 4096 || page > 32768 || (page & (page - 1))) goto out;
    size_t initial = (size_t)page + 64;
    pattern = malloc(initial); verify = malloc(initial + 2 * TAG_LEN);
    if (!pattern || !verify) goto out;
    memset(pattern, 0xA5, initial);
    unsigned long long own_start;
    if (proc_start(getpid(), &own_start)) goto out;
    snprintf(body, sizeof(body), "%s %s %ld %llu\n", boot, nonce, (long)getpid(), own_start);
    if (receipt(dirfd, "actor.owner", body)) goto out;
    fd = openat(dirfd, "sample", O_RDWR | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
    struct stat sb;
    if (fd < 0 || write_all(fd, pattern, initial) || fsync(fd) || fstat(fd, &sb) || sb.st_size != (off_t)initial || sb.st_nlink != 1) goto out;
    dev_t dev = sb.st_dev;
    ino_t ino = sb.st_ino;
    if (pipe2(gate0, O_CLOEXEC) || pipe2(ack0, O_CLOEXEC) || pipe2(gate1, O_CLOEXEC) || pipe2(ack1, O_CLOEXEC)) goto out;
    child = fork();
    if (child < 0) goto out;
    if (child == 0) {
        close(gate0[1]); close(ack0[0]); close(gate1[1]); close(ack1[0]);
        _exit(child_run(dirfd, gate0[0], ack0[1], gate1[0], ack1[1], parent_pid, dev, ino));
    }
    close(gate0[0]); close(ack0[1]); close(gate1[0]); close(ack1[1]);
    unsigned long long child_start;
    if (proc_start(child, &child_start)) goto out;
    if (check_child_owner(dirfd, stage, child, child_start, dev, ino)) goto out;
    if (write_all(gate0[1], "G", 1) || wait_byte(ack0[0], 'A')) goto out;
    if (fstat(fd, &sb) || sb.st_size != (off_t)(initial + TAG_LEN) || pread(fd, verify, initial + TAG_LEN, 0) != (ssize_t)(initial + TAG_LEN) || memcmp(verify, pattern, initial) || memcmp(verify + initial, tag0, TAG_LEN)) goto out;
    blkcnt_t blocks_before = sb.st_blocks;
    struct statvfs free_before, free_after;
    if (fstatvfs(dirfd, &free_before)) goto out;
    uint64_t before = mono_ns();
    if (!before || fallocate(fd, FALLOC_FL_PUNCH_HOLE | FALLOC_FL_KEEP_SIZE, 0, page)) goto out;
    uint64_t elapsed = mono_ns() - before;
    if (elapsed > UINT64_C(500000000)) goto out;
    if (pread(fd, verify, initial + TAG_LEN, 0) != (ssize_t)(initial + TAG_LEN)) goto out;
    for (long i = 0; i < page; i++) if (verify[i]) goto out;
    if (memcmp(verify + page, pattern + page, 64) || memcmp(verify + initial, tag0, TAG_LEN)) goto out;
    if (write_all(gate1[1], "H", 1) || wait_byte(ack1[0], 'B')) goto out;
    if (reap_bounded(child, &child_status, 2000)) goto out;
    child = -1;
    if (!WIFEXITED(child_status) || WEXITSTATUS(child_status)) goto out;
    if (fstat(fd, &sb) || fstatvfs(dirfd, &free_after) || sb.st_dev != dev || sb.st_ino != ino || sb.st_size != (off_t)(initial + 2 * TAG_LEN) || sb.st_blocks > blocks_before - page / 512 || pread(fd, verify, initial + 2 * TAG_LEN, 0) != (ssize_t)(initial + 2 * TAG_LEN) || memcmp(verify + initial, tag0, TAG_LEN) || memcmp(verify + initial + TAG_LEN, tag1, TAG_LEN) || alarmed) goto out;
    snprintf(body, sizeof(body), "%s %s %ld %llu %" PRIu64 " %ld %lld %ld %ld %llu %llu\n", boot, nonce, (long)getpid(), own_start, elapsed, page, (long long)sb.st_size, (long)blocks_before, (long)sb.st_blocks, (unsigned long long)free_before.f_bavail, (unsigned long long)free_after.f_bavail);
    if (receipt(dirfd, "probe.complete", body)) goto out;
    printf("private_probe=passed page=%ld punch_ns=%" PRIu64 "\n", page, elapsed);
    rc = 0;
out:
    if (child > 0) {
        kill(child, SIGKILL); /* direct unreaped child: no PID reuse */
        if (reap_bounded(child, &child_status, 2000)) alarmed = 1;
    }
    if (rc && dirfd >= 0) {
        snprintf(body, sizeof(body), "%s %s errno=%d alarm=%d\n", boot, nonce, errno, alarmed);
        receipt(dirfd, "probe.quarantine", body);
    }
    if (fd >= 0) close(fd);
    if (dirfd >= 0) close(dirfd);
    free(pattern); free(verify);
    return rc;
}

int main(int argc, char **argv) {
    if (argc == 2 && !strcmp(argv[1], "clock")) {
        uint64_t n = mono_ns();
        if (!n) return 3;
        printf("%" PRIu64 "\n", n);
        return 0;
    }
    if (argc != 4 || strcmp(argv[1], "private")) return 2;
#if !HOLEPROBE_VM_ONLY
    (void)argv;
    return 77; /* default build cannot mutate even a private file */
#else
    if (geteuid() != 0) return 3;
    struct sigaction sa = {.sa_handler = on_alarm};
    sigemptyset(&sa.sa_mask);
    if (sigaction(SIGALRM, &sa, NULL)) return 3;
    alarm(5);
    return private_probe(argv[2], argv[3]);
#endif
}
