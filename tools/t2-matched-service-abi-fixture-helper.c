// Disposable OpenWrt/QEMU fixture only: hold one UDP bind or drop privilege.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/types.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc >= 3 && strcmp(argv[1], "drop") == 0) {
        if (setgid(65534) || setuid(65534)) return 2;
        execv(argv[2], &argv[2]);
        return 2;
    }
    if (argc != 5 || strcmp(argv[1], "hold") != 0) return 2;
    char *end = NULL;
    long port = strtol(argv[4], &end, 10);
    if (!end || *end || port < 1 || port > 65535) return 2;
    struct sockaddr_in local = {.sin_family = AF_INET, .sin_port = htons((uint16_t)port)};
    if (inet_pton(AF_INET, argv[3], &local.sin_addr) != 1) return 2;
    int fd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (fd < 0 || setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE,
                             argv[2], strlen(argv[2]) + 1) ||
        bind(fd, (struct sockaddr *)&local, sizeof(local))) return 2;
    if (puts("hold_ready=1") == EOF || fflush(stdout)) return 2;
    for (;;) pause();
}
