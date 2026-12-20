/* Private static helper for QSDK images without util-linux nsenter. */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

int main(int argc, char **argv) {
    char path[64];
    int first;
    if (argc >= 5 && strcmp(argv[1], "-t") == 0 && strcmp(argv[3], "-n") == 0) {
        const char *pid = argv[2];
        if (!*pid || strspn(pid, "0123456789") != strlen(pid)) return 2;
        errno = 0;
        long number = strtol(pid, NULL, 10);
        if (errno || number <= 1 || number > INT_MAX) return 2;
        snprintf(path, sizeof(path), "/proc/%ld/ns/net", number);
        first = 4;
    } else if (argc >= 3 &&
               (strcmp(argv[1], "--net=/proc/self/ns/net") == 0 ||
                strcmp(argv[1], "--net=/proc/self/fd/6") == 0)) {
        snprintf(path, sizeof(path), "%s", argv[1] + strlen("--net="));
        first = 2;
    } else {
        return 2;
    }
    const char *cmd = argv[first];
    if (strcmp(cmd, "ip") && strcmp(cmd, "ping") && strcmp(cmd, "true")) return 2;
    int fd = open(path, O_CLOEXEC | O_RDONLY);
    if (fd < 0 || setns(fd, CLONE_NEWNET) != 0) {
        perror("enter network namespace");
        return 1;
    }
    close(fd);
    if (strcmp(cmd, "true") == 0) return argc == first + 1 ? 0 : 2;
    execv(strcmp(cmd, "ip") == 0 ? "/sbin/ip" : "/bin/ping", argv + first);
    perror(cmd);
    return 1;
}
