// One fenced writer for the temporary .39 QSDK radio policy. The POSIX lock
// stays owned by the vendor executable across exec. A separate local watcher
// can cancel a stopped writer before it restores the recorded radio state.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>

#define TOOL "/usr/sbin/cfg80211tool.1"
#define XML "/lib/wifi/qcacommands_vap.xml"
static int exists(const char *name) {
    struct stat st;
    if (lstat(name, &st) == 0) return 1;
    return errno == ENOENT ? 0 : -1;
}

static int acquire(int fd, int cancel) {
    struct flock lock = {.l_type = F_WRLCK, .l_whence = SEEK_SET};
    pid_t last = 0;
    int observed = 0;
    for (int i = 0; i < 50; i++) {
        if (fcntl(fd, F_SETLK, &lock) == 0) return 0;
        if ((errno != EACCES && errno != EAGAIN) || !cancel) return -1;
        struct flock owner = lock;
        if (fcntl(fd, F_GETLK, &owner) < 0) return -1;
        if (owner.l_type != F_UNLCK && owner.l_pid > 1) {
            // Another watchdog may already be resetting this same flag.
            // Let a healthy writer finish. Pin and cancel a stuck writer
            // only after the same lock owner has stalled for a full second.
            if (last != owner.l_pid) { last = owner.l_pid; observed = 0; }
            if (++observed <= 10) { usleep(100000); continue; }
            // Only the authenticated stage writer opens this fresh private
            // lock. Pin its process and recheck lock ownership before signal.
            int pidfd = syscall(SYS_pidfd_open, owner.l_pid, 0);
            if (pidfd < 0 && errno != ESRCH) return -1;
            if (pidfd >= 0) {
                struct flock check = lock;
                if (fcntl(fd, F_GETLK, &check) < 0) { close(pidfd); return -1; }
                if (check.l_type != F_UNLCK && check.l_pid == owner.l_pid &&
                    syscall(SYS_pidfd_send_signal, pidfd, SIGKILL, NULL, 0) < 0 && errno != ESRCH) {
                    close(pidfd); return -1;
                }
                close(pidfd);
            }
        }
        usleep(100000);
    }
    errno = ETIMEDOUT;
    return -1;
}

int main(int argc, char **argv) {
    if (argc != 2) return 2;
    int apply = !strcmp(argv[1], "apply"), cancel = !strcmp(argv[1], "cancel");
    if (!apply && !cancel && strcmp(argv[1], "reset")) return 2;
    struct stat st;
    if (geteuid() || stat(".", &st) || !S_ISDIR(st.st_mode) || st.st_uid || (st.st_mode & 0777) != 0700) return 1;
    int fd = open("writer.lock", O_RDWR | O_NOFOLLOW);
    if (fd < 0 || fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_uid || (st.st_mode & 0777) != 0600 || st.st_nlink != 1) return 1;
    if (cancel && exists("closing") != 1) return 1;
    if (acquire(fd, cancel)) { perror("radio writer lock"); return 1; }
    if (cancel) return 0;
    if (exists("restored") != 0 || exists("closing") != !apply || exists("journal") != 1) return 1;
    if (apply) {
        int issued = open("issued", O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
        if (issued < 0) return 1;
        close(issued);
    }
    // Pass a direct executable, exactly as the stock QSDK wrapper does.
    // No shell or grandchild can outlive this identified writer with its lock.
    execl(TOOL, TOOL, "-i", "ath1", "-f", XML, "-h", "none", "--START_CMD",
          "--athnewind", "--value0", apply ? "1" : "0", "--RESPONSE",
          "--athnewind", "--END_CMD", (char *)NULL);
    perror("QSDK radio writer");
    return 1;
}
