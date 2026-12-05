// One-shot root-local process owner for the V4 packet timing feasibility smoke.
// It writes only inside a caller-created root-owned 0700 /tmp directory.
#define _GNU_SOURCE
#include <errno.h>
#include <dirent.h>
#include <fcntl.h>
#include <inttypes.h>
#include <limits.h>
#include <net/if.h>
#include <signal.h>
#include <ctype.h>
#include <stdatomic.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#define CAPTURE_SECONDS 5
#define SUPERVISOR_SECONDS 6
enum { CAPTURE_SLOT, GUARD_BEFORE_SLOT, SENDER_SLOT, GUARD_AFTER_SLOT, SLOT_COUNT };
struct child_slot {
    _Atomic unsigned known;
    pid_t pid;
    unsigned long long start;
};
struct shared_state { struct child_slot child[SLOT_COUNT]; };
static volatile sig_atomic_t interrupted;
static void on_signal(int sig) { interrupted = sig; }
static long long mono_ns(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) return -1;
    return (long long)t.tv_sec * 1000000000LL + t.tv_nsec;
}
static int exact_boot(const char *want) {
    char got[80];
    FILE *f = fopen("/proc/sys/kernel/random/boot_id", "r");
    if (!f || !fgets(got, sizeof(got), f)) { if (f) fclose(f); return 0; }
    fclose(f);
    got[strcspn(got, "\r\n")] = 0;
    return strcmp(got, want) == 0;
}
static unsigned long long proc_start(pid_t pid) {
    char path[80], line[1024];
    snprintf(path, sizeof(path), "/proc/%ld/stat", (long)pid);
    FILE *f = fopen(path, "r");
    if (!f || !fgets(line, sizeof(line), f)) { if (f) fclose(f); return 0; }
    fclose(f);
    char *p = strrchr(line, ')');
    if (!p || p[1] != ' ') return 0;
    p += 2; // Field 3 (state) begins here.
    for (int field = 3; field <= 22; field++) {
        while (*p == ' ') p++;
        if (!*p) return 0;
        char *end = p;
        while (*end && *end != ' ' && *end != '\n') end++;
        if (field == 22) {
            char saved = *end; *end = 0;
            errno = 0;
            unsigned long long value = strtoull(p, NULL, 10);
            *end = saved;
            return errno ? 0 : value;
        }
        p = end;
    }
    return 0;
}
// 1 = original process exited/reused, 0 = still live or unreadable.
// Unreadable proc state must never count as verified cleanup.
static int original_exited(pid_t pid, unsigned long long expected_start) {
    char path[80], line[1024];
    snprintf(path, sizeof(path), "/proc/%ld/stat", (long)pid);
    FILE *f = fopen(path, "r");
    if (!f) return errno == ENOENT;
    int good = fgets(line, sizeof(line), f) != NULL;
    fclose(f);
    if (!good) return 0;
    char *p = strrchr(line, ')');
    if (!p || p[1] != ' ' || !p[2] || p[3] != ' ') return 0;
    char state = p[2];
    p += 2;
    for (int field = 3; field <= 22; field++) {
        while (*p == ' ') p++;
        if (!*p) return 0;
        char *end = p;
        while (*end && *end != ' ' && *end != '\n') end++;
        if (field == 22) {
            char saved = *end; *end = 0;
            errno = 0;
            unsigned long long current = strtoull(p, NULL, 10);
            *end = saved;
            if (errno || !current) return 0;
            return current != expected_start || state == 'Z' || state == 'X';
        }
        p = end;
    }
    return 0;
}
// 0 = no live member, 1 = at least one live member, -1 = unknown.
// A guard shell stays unreaped until this exact process group is drained.
static int group_live(pid_t group) {
    DIR *dir = opendir("/proc");
    if (!dir) return -1;
    int active = 0, unknown = 0;
    struct dirent *entry;
    while ((entry = readdir(dir))) {
        if (!isdigit((unsigned char)entry->d_name[0])) continue;
        char path[PATH_MAX], line[1024];
        int path_len = snprintf(path, sizeof(path), "/proc/%s/stat", entry->d_name);
        if (path_len < 0 || path_len >= (int)sizeof(path)) { unknown = 1; continue; }
        FILE *f = fopen(path, "r");
        if (!f) { if (errno != ENOENT) unknown = 1; continue; }
        int good = fgets(line, sizeof(line), f) != NULL;
        fclose(f);
        if (!good) { unknown = 1; continue; }
        char *p = strrchr(line, ')');
        if (!p || p[1] != ' ' || !p[2] || p[3] != ' ') { unknown = 1; continue; }
        char state = p[2];
        p += 4; // Field 4 (ppid); field 5 is process group.
        char *end = NULL;
        errno = 0;
        strtol(p, &end, 10);
        if (errno || end == p) { unknown = 1; continue; }
        p = end;
        errno = 0;
        long got_group = strtol(p, &end, 10);
        if (errno || end == p) { unknown = 1; continue; }
        if (got_group == (long)group && state != 'Z' && state != 'X') active = 1;
    }
    closedir(dir);
    return unknown ? -1 : active;
}
static int leaves_exited(struct shared_state *shared, long long deadline) {
    int all = 1;
    for (unsigned i = 0; i < SLOT_COUNT; i++) {
        if (!atomic_load_explicit(&shared->child[i].known, memory_order_acquire)) {
            all = 0; continue;
        }
        pid_t pid = shared->child[i].pid;
        unsigned long long start = shared->child[i].start;
        if (pid <= 0 || !start) { all = 0; continue; }
        while (!original_exited(pid, start) && mono_ns() < deadline) {
            // Kill only if this is still the exact receipted process.
            if (proc_start(pid) == start) kill(pid, SIGKILL);
            struct timespec tiny = {.tv_nsec = 10000000L};
            nanosleep(&tiny, NULL);
        }
        if (!original_exited(pid, start)) all = 0;
    }
    return all;
}
static int note(FILE *receipt, const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    int ok = vfprintf(receipt, fmt, args);
    va_end(args);
    return ok < 0 || fflush(receipt) || ferror(receipt) || fsync(fileno(receipt));
}
static int owned_binary(int dir, const char *name) {
    int fd = openat(dir, name, O_RDONLY | O_NOFOLLOW);
    struct stat st;
    if (fd < 0 || fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_uid != 0 ||
        (st.st_mode & 0777) != 0700 || st.st_nlink != 1) {
        if (fd >= 0) close(fd);
        return -1;
    }
    return fd;
}
struct identity { pid_t pid; unsigned long long start; };
static int transfer(int fd, void *data, size_t bytes, int write_mode) {
    unsigned char *p = data;
    while (bytes) {
        ssize_t n = write_mode ? write(fd, p, bytes) : read(fd, p, bytes);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) return -1;
        p += n; bytes -= (size_t)n;
    }
    return 0;
}
// A leaf cannot exec (and the sender cannot send) until its own PID/starttime
// is durably receipted by the worker and visible to the watchdog.
static pid_t launch_gated(int executable, char *const argv[], int output, int error,
                          int shell, FILE *receipt, struct shared_state *shared,
                          unsigned slot, const char *role) {
    int identity_pipe[2], release_pipe[2];
    if (pipe2(identity_pipe, O_CLOEXEC)) return -1;
    if (pipe2(release_pipe, O_CLOEXEC)) {
        close(identity_pipe[0]); close(identity_pipe[1]);
        return -1;
    }
    pid_t parent = getpid();
    pid_t pid = fork();
    if (pid == 0) {
        close(identity_pipe[0]); close(release_pipe[1]);
        struct rlimit cpu = {.rlim_cur = 1, .rlim_max = 1};
        if (prctl(PR_SET_PDEATHSIG, SIGKILL) || getppid() != parent ||
            (shell && setpgid(0, 0)) || setpriority(PRIO_PROCESS, 0, 10) ||
            setrlimit(RLIMIT_CPU, &cpu) || dup2(output, STDOUT_FILENO) < 0 ||
            dup2(error, STDERR_FILENO) < 0) _exit(125);
        struct identity own = {.pid = getpid(), .start = proc_start(getpid())};
        char release = 0;
        if (!own.start || transfer(identity_pipe[1], &own, sizeof(own), 1) ||
            transfer(release_pipe[0], &release, 1, 0) || release != 'G' ||
            getppid() != parent) _exit(125);
        close(identity_pipe[1]); close(release_pipe[0]);
        char *const env[] = {"PATH=/usr/sbin:/usr/bin:/sbin:/bin", NULL};
        if (shell) execve("/bin/sh", argv, env);
        else fexecve(executable, argv, env);
        _exit(126);
    }
    close(identity_pipe[1]); close(release_pipe[0]);
    if (pid < 0) { close(identity_pipe[0]); close(release_pipe[1]); return -1; }
    struct identity own = {0};
    int valid = !transfer(identity_pipe[0], &own, sizeof(own), 0) &&
                own.pid == pid && own.start && proc_start(pid) == own.start;
    close(identity_pipe[0]);
    if (valid) valid = !note(receipt, "%s_pid=%ld %s_start=%llu\n",
                             role, (long)pid, role, own.start);
    if (valid) {
        shared->child[slot].pid = pid;
        shared->child[slot].start = own.start;
        atomic_store_explicit(&shared->child[slot].known, 1, memory_order_release);
        char release = 'G';
        valid = !transfer(release_pipe[1], &release, 1, 1);
    }
    close(release_pipe[1]);
    if (valid) return pid;
    kill(pid, SIGKILL);
    if (shell) kill(-pid, SIGKILL);
    while (waitpid(pid, NULL, 0) < 0 && errno == EINTR) { }
    return -1;
}
static int ready(int dir, const char *boot, unsigned ifindex) {
    int fd = openat(dir, "capture.csv", O_RDONLY | O_NOFOLLOW);
    if (fd < 0) return 0;
    char data[512] = {0}, expected[200];
    ssize_t n = read(fd, data, sizeof(data) - 1);
    close(fd);
    if (n <= 0) return 0;
    snprintf(expected, sizeof(expected), "# ready=1 boot=%s iface=br-lan ifindex=%u ", boot, ifindex);
    return strstr(data, expected) != NULL;
}
static void reap_or_stop(pid_t *pid, int *status, long long deadline_ns) {
    if (*pid <= 0) return;
    for (;;) {
        pid_t got = waitpid(*pid, status, WNOHANG);
        if (got == *pid || (got < 0 && errno == ECHILD)) { *pid = 0; return; }
        if (mono_ns() >= deadline_ns) break;
        struct timespec tiny = {.tv_nsec = 10000000L};
        nanosleep(&tiny, NULL);
    }
    kill(*pid, SIGTERM); // Still our unreaped child; PID cannot be reused.
    long long grace = mono_ns() + 200000000LL;
    while (mono_ns() < grace) {
        pid_t got = waitpid(*pid, status, WNOHANG);
        if (got == *pid || (got < 0 && errno == ECHILD)) { *pid = 0; return; }
        struct timespec tiny = {.tv_nsec = 10000000L};
        nanosleep(&tiny, NULL);
    }
    kill(*pid, SIGKILL);
    while (waitpid(*pid, status, 0) < 0 && errno == EINTR) { }
    *pid = 0;
}
// Keep the guard leader zombie (and thus its PGID reserved) until every
// process in that group has gone. A shell that exits after spawning a
// background child cannot turn into a false terminal success.
static int drain_guard(pid_t *pid, int *status, long long deadline_ns) {
    if (*pid <= 0) return 1;
    pid_t leader = *pid;
    siginfo_t info = {0};
    for (;;) {
        if (waitid(P_PID, (id_t)leader, &info, WEXITED | WNOHANG | WNOWAIT) < 0) return 0;
        if (info.si_pid == leader) break;
        if (mono_ns() >= deadline_ns) {
            kill(-leader, SIGTERM);
            break;
        }
        struct timespec tiny = {.tv_nsec = 10000000L};
        nanosleep(&tiny, NULL);
    }
    int uncertain = 0;
    long long settle = mono_ns() + 200000000LL;
    while (mono_ns() < settle) {
        info.si_pid = 0;
        if (waitid(P_PID, (id_t)leader, &info, WEXITED | WNOHANG | WNOWAIT) < 0) return 0;
        int members_now = group_live(leader);
        if (members_now < 0) uncertain = 1;
        if (info.si_pid == leader && members_now == 0) break;
        struct timespec tiny = {.tv_nsec = 10000000L};
        nanosleep(&tiny, NULL);
    }
    int members = group_live(leader);
    if (members < 0) uncertain = 1;
    int had_lingering = members != 0;
    if (members != 0) {
        kill(-leader, SIGKILL);
        settle = mono_ns() + 300000000LL;
        while (mono_ns() < settle && group_live(leader) != 0) {
            struct timespec tiny = {.tv_nsec = 10000000L};
            nanosleep(&tiny, NULL);
        }
    }
    info.si_pid = 0;
    if (waitid(P_PID, (id_t)leader, &info, WEXITED | WNOHANG | WNOWAIT) < 0 ||
        info.si_pid != leader || group_live(leader) != 0) return 0;
    if (waitpid(leader, status, 0) != leader) return 0;
    *pid = 0;
    return !had_lingering && !uncertain;
}
int main(int argc, char **argv) {
    // workdir must contain exact hash-pinned executable basenames: probe, sender.
    if (argc != 6 || geteuid() != 0 ||
        strncmp(argv[1], "/tmp/t2-v4-root-smoke-", 22) != 0 ||
        !exact_boot(argv[2])) return 2;
    char *end = NULL;
    errno = 0;
    unsigned long index = strtoul(argv[3], &end, 10);
    if (errno || !*argv[3] || *end || index == 0 || index > INT_MAX ||
        if_nametoindex("br-lan") != index) return 2;
    end = NULL; errno = 0;
    unsigned long radio_index = strtoul(argv[4], &end, 10);
    if (errno || !*argv[4] || *end || radio_index == 0 || radio_index > INT_MAX ||
        if_nametoindex("wmbh1") != radio_index || strlen(argv[5]) != 16) return 2;
    int dir = open(argv[1], O_RDONLY | O_DIRECTORY | O_NOFOLLOW);
    struct stat st;
    if (dir < 0 || fstat(dir, &st) || st.st_uid != 0 ||
        (st.st_mode & 0777) != 0700 || !S_ISDIR(st.st_mode)) return 2;
    int probe = owned_binary(dir, "probe"), sender = owned_binary(dir, "sender");
    int guard = owned_binary(dir, "guard");
    if (probe < 0 || sender < 0 || guard < 0) return 2;
    int csv = openat(dir, "capture.csv", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int cerr = openat(dir, "capture.err", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int slog = openat(dir, "sender.csv", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int serr = openat(dir, "sender.err", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int glog = openat(dir, "guard-before.txt", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int gerr = openat(dir, "guard-before.err", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int postlog = openat(dir, "guard-after.txt", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int posterr = openat(dir, "guard-after.err", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int receipt_fd = openat(dir, "receipt.txt", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    int watch_fd = openat(dir, "watchdog.txt", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    if (csv < 0 || cerr < 0 || slog < 0 || serr < 0 || glog < 0 || gerr < 0 ||
        postlog < 0 || posterr < 0 || receipt_fd < 0 || watch_fd < 0) return 2;
    FILE *receipt = fdopen(receipt_fd, "w"), *watch_receipt = fdopen(watch_fd, "w");
    if (!receipt || !watch_receipt) return 2;
    struct shared_state *shared = mmap(NULL, sizeof(*shared), PROT_READ | PROT_WRITE,
                                       MAP_SHARED | MAP_ANONYMOUS, -1, 0);
    if (shared == MAP_FAILED) return 2;
    if (fsync(dir)) return 2;
    // Block terminal signals across fork. The child becomes an independent
    // watchdog before unblocking, so SSH HUP/SIGKILL of the waiting parent
    // cannot orphan the worker or its leaves.
    sigset_t blocked, previous;
    sigemptyset(&blocked);
    sigaddset(&blocked, SIGHUP);
    sigaddset(&blocked, SIGINT);
    sigaddset(&blocked, SIGTERM);
    if (sigprocmask(SIG_BLOCK, &blocked, &previous)) return 2;
    pid_t watchdog = fork();
    if (watchdog < 0) return 2;
    if (watchdog > 0) {
        sigprocmask(SIG_SETMASK, &previous, NULL);
        fclose(receipt); fclose(watch_receipt);
        close(probe); close(sender); close(guard); close(csv); close(cerr);
        close(slog); close(serr); close(glog); close(gerr);
        close(postlog); close(posterr); close(dir);
        int watch_status = 0;
        while (waitpid(watchdog, &watch_status, 0) < 0) {
            if (errno != EINTR) return 3;
        }
        return WIFEXITED(watch_status) ? WEXITSTATUS(watch_status) : 3;
    }
    struct sigaction ignore = {.sa_handler = SIG_IGN};
    sigemptyset(&ignore.sa_mask);
    if (sigaction(SIGHUP, &ignore, NULL) || setsid() < 0) _exit(3);
    struct sigaction sa = {.sa_handler = on_signal};
    sigemptyset(&sa.sa_mask);
    if (sigaction(SIGINT, &sa, NULL) || sigaction(SIGTERM, &sa, NULL) ||
        sigprocmask(SIG_SETMASK, &previous, NULL)) _exit(3);
    int null_fd = open("/dev/null", O_RDWR);
    if (null_fd < 0 || dup2(null_fd, STDIN_FILENO) < 0 ||
        dup2(null_fd, STDOUT_FILENO) < 0 || dup2(null_fd, STDERR_FILENO) < 0) _exit(3);
    if (null_fd > STDERR_FILENO) close(null_fd);
    long long deadline = mono_ns() + (long long)SUPERVISOR_SECONDS * 1000000000LL;
    unsigned long long watch_start = proc_start(getpid());
    if (!watch_start || note(watch_receipt,
        "watchdog_pid=%ld watchdog_start=%llu boot=%s bridge_ifindex=%lu radio_ifindex=%lu nonce=%s deadline_mono_ns=%lld prearmed=1\n",
        (long)getpid(), watch_start, argv[2], index, radio_index, argv[5], deadline)) _exit(3);
    pid_t watch_pid = getpid();
    pid_t worker = fork();
    if (worker < 0) _exit(3);
    if (worker > 0) {
        fclose(receipt);
        close(probe); close(sender); close(guard); close(csv); close(cerr);
        close(slog); close(serr); close(glog); close(gerr);
        close(postlog); close(posterr);
        unsigned long long worker_start = proc_start(worker);
        int worker_status = -1;
        if (!worker_start || note(watch_receipt, "worker_pid=%ld worker_start=%llu\n",
                                   (long)worker, worker_start)) {
            kill(worker, SIGKILL);
            reap_or_stop(&worker, &worker_status, deadline);
            note(watch_receipt, "terminal=quarantine reason=worker_receipt_error\n");
            _exit(3);
        }
        reap_or_stop(&worker, &worker_status, deadline);
        long long settle = mono_ns() + 500000000LL;
        int leaves_ok = leaves_exited(shared, settle);
        int groups_ok = 1;
        unsigned guard_slots[] = {GUARD_BEFORE_SLOT, GUARD_AFTER_SLOT};
        for (unsigned i = 0; i < 2; i++) {
            unsigned slot = guard_slots[i];
            if (!atomic_load_explicit(&shared->child[slot].known, memory_order_acquire) ||
                group_live(shared->child[slot].pid) != 0) groups_ok = 0;
        }
        int worker_ok = WIFEXITED(worker_status) && WEXITSTATUS(worker_status) == 0;
        int complete = worker_ok && leaves_ok && groups_ok && exact_boot(argv[2]);
        if (note(watch_receipt,
            "terminal=%s worker_status=%d leaves_exited=%d guard_groups_exited=%d\n",
            complete ? "verified" : "quarantine", worker_status, leaves_ok, groups_ok)) complete = 0;
        fclose(watch_receipt);
        close(dir);
        _exit(complete ? 0 : 3);
    }
    fclose(watch_receipt);
    if (prctl(PR_SET_PDEATHSIG, SIGKILL) || getppid() != watch_pid) _exit(3);
    char index_text[20], radio_index_text[20];
    snprintf(index_text, sizeof(index_text), "%lu", index);
    snprintf(radio_index_text, sizeof(radio_index_text), "%lu", radio_index);
    char *probe_args[] = {"probe", "5", argv[2], "br-lan", index_text,
                          "10.99.99.1", "10.99.99.2", "41001", "5203", "5204", argv[5], "1", NULL};
    char *sender_args[] = {"sender", argv[2], index_text, argv[5], "1", NULL};
    char guard_path[PATH_MAX];
    if (snprintf(guard_path, sizeof(guard_path), "%s/guard", argv[1]) >= (int)sizeof(guard_path)) _exit(3);
    char *guard_args[] = {"sh", guard_path, argv[2], index_text, radio_index_text,
                          "06:03:7f:12:4b:4b", NULL};
    pid_t capture = -1, send = -1, guard_pid = -1;
    int cap_status = -1, send_status = -1, guard_status = -1;
    int post_status = -1, success = 0, guard_is_post = 0;
    unsigned long long own_worker_start = proc_start(getpid());
    if (!own_worker_start || note(receipt,
        "worker_pid=%ld worker_start=%llu boot=%s bridge_ifindex=%lu radio_ifindex=%lu nonce=%s deadline_mono_ns=%lld\n",
        (long)getpid(), own_worker_start, argv[2], index, radio_index, argv[5], deadline)) goto cleanup;
    capture = launch_gated(probe, probe_args, csv, cerr, 0, receipt,
                           shared, CAPTURE_SLOT, "capture");
    if (capture <= 0) goto cleanup;
    long long ready_deadline = mono_ns() + 2000000000LL;
    while (!ready(dir, argv[2], (unsigned)index) && !interrupted && mono_ns() < ready_deadline) {
        struct timespec tiny = {.tv_nsec = 10000000L};
        nanosleep(&tiny, NULL);
    }
    if (!ready(dir, argv[2], (unsigned)index) || interrupted || !exact_boot(argv[2]) ||
        if_nametoindex("br-lan") != index) goto cleanup;
    if (note(receipt, "capture_ready=1\n")) goto cleanup;
    guard_pid = launch_gated(guard, guard_args, glog, gerr, 1, receipt,
                              shared, GUARD_BEFORE_SLOT, "guard_before");
    if (guard_pid <= 0) goto cleanup;
    long long guard_deadline = mono_ns() + 1000000000LL;
    if (guard_deadline > deadline) guard_deadline = deadline;
    int guard_group_clear = drain_guard(&guard_pid, &guard_status, guard_deadline);
    if (!guard_group_clear || !WIFEXITED(guard_status) || WEXITSTATUS(guard_status) != 0 ||
        interrupted || !exact_boot(argv[2])) goto cleanup;
    if (note(receipt, "route_guard_before=passed\n")) goto cleanup;
    send = launch_gated(sender, sender_args, slog, serr, 0, receipt,
                         shared, SENDER_SLOT, "sender");
    if (send <= 0) goto cleanup;
    reap_or_stop(&send, &send_status, deadline);
    if (!WIFEXITED(send_status) || WEXITSTATUS(send_status) != 0 || interrupted) goto cleanup;
    guard_is_post = 1;
    guard_pid = launch_gated(guard, guard_args, postlog, posterr, 1, receipt,
                              shared, GUARD_AFTER_SLOT, "guard_after");
    if (guard_pid <= 0) goto cleanup;
    guard_deadline = mono_ns() + 1000000000LL;
    if (guard_deadline > deadline) guard_deadline = deadline;
    int post_group_clear = drain_guard(&guard_pid, &post_status, guard_deadline);
    if (!post_group_clear || !WIFEXITED(post_status) || WEXITSTATUS(post_status) != 0 || interrupted) goto cleanup;
    if (note(receipt, "route_guard_after=passed\n")) goto cleanup;
    reap_or_stop(&capture, &cap_status, deadline);
    success = !interrupted && WIFEXITED(send_status) && WEXITSTATUS(send_status) == 0 &&
              WIFEXITED(cap_status) && WEXITSTATUS(cap_status) == 0 && exact_boot(argv[2]);
cleanup:
    if (guard_pid > 0)
        drain_guard(&guard_pid, guard_is_post ? &post_status : &guard_status, deadline);
    reap_or_stop(&send, &send_status, deadline);
    reap_or_stop(&capture, &cap_status, deadline);
    if (note(receipt, "cleanup_complete=1 guard_before_status=%d guard_after_status=%d sender_status=%d capture_status=%d success=%d\n",
             guard_status, post_status, send_status, cap_status, success)) success = 0;
    if (fsync(dir)) success = 0;
    fclose(receipt);
    close(probe); close(sender); close(guard); close(csv); close(cerr);
    close(slog); close(serr); close(glog); close(gerr);
    close(postlog); close(posterr); close(dir);
    return success ? 0 : 3;
}
