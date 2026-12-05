/* Disposable VM fixture helper only: inspect a FIFO without consuming bytes. */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/ioctl.h>
#include <sys/stat.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc != 2) return 2;
    struct stat st;
    if (lstat(argv[1], &st) != 0 || !S_ISFIFO(st.st_mode) ||
        st.st_uid != 0 || (st.st_mode & 0777) != 0600) return 2;
    int fd = open(argv[1], O_RDONLY | O_NONBLOCK | O_CLOEXEC | O_NOFOLLOW);
    if (fd < 0) return 2;
    struct stat opened;
    if (fstat(fd, &opened) != 0 || !S_ISFIFO(opened.st_mode) ||
        opened.st_dev != st.st_dev || opened.st_ino != st.st_ino) return 2;
    int queued = -1;
    int capacity = fcntl(fd, F_GETPIPE_SZ);
    if (capacity <= 0 || ioctl(fd, FIONREAD, &queued) != 0 ||
        queued < 0 || queued > capacity) return 2;
    if (printf("bytes=%d capacity=%d\n", queued, capacity) < 0 ||
        fflush(stdout) != 0 || ferror(stdout)) return 2;
    return close(fd) == 0 ? 0 : 2;
}
