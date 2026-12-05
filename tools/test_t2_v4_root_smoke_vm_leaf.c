// Disposable VM stand-in for the root smoke capture and sender leaves.
// It never opens a network socket. The live source is not linked to this file.
#define _GNU_SOURCE
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

static int mark(const char *name) {
    int fd = open(name, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0600);
    if (fd < 0) return -1;
    int good = dprintf(fd, "pid=%ld\n", (long)getpid()) > 0 && fsync(fd) == 0;
    close(fd);
    return good ? 0 : -1;
}
int main(int argc, char **argv) {
    if (argc < 2) return 2;
    if (strstr(argv[0], "probe")) {
        if (argc < 5 || mark("probe.started")) return 2;
        printf("# ready=1 boot=%s iface=br-lan ifindex=%s vm_mock=1\n", argv[2], argv[4]);
        if (fflush(stdout)) return 2;
        struct timespec wait = {.tv_sec = 5};
        nanosleep(&wait, NULL);
        return 0;
    }
    if (strstr(argv[0], "sender")) return mark("sender.started") ? 2 : 0;
    return 2;
}
