// Disposable VM only: exact-source valid and invalid UDP probes.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

static void put32(uint8_t *p, uint32_t n) {
    for (int i = 3; i >= 0; --i) { p[i] = (uint8_t)n; n >>= 8; }
}
static void put64(uint8_t *p, uint64_t n) {
    for (int i = 7; i >= 0; --i) { p[i] = (uint8_t)n; n >>= 8; }
}
int main(int argc, char **argv) {
    if (argc != 3 || (strcmp(argv[1], "wrong") &&
        strcmp(argv[1], "duplicate") && strcmp(argv[1], "flood")) ||
        strlen(argv[2]) != 32) return 2;
    int flood = strcmp(argv[1], "flood") == 0;
    int wrong = strcmp(argv[1], "wrong") == 0;
    uint8_t nonce[16];
    for (unsigned i = 0; i < 16; ++i) {
        unsigned n;
        if (sscanf(argv[2] + i * 2, "%2x", &n) != 1) return 2;
        nonce[i] = (uint8_t)n;
    }
    int fd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (fd < 0 || setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE,
                             "t2br", sizeof("t2br"))) return 2;
    struct sockaddr_in local = {.sin_family = AF_INET,
                                .sin_port = htons(wrong || flood ? 52162 : 52160)};
    struct sockaddr_in remote = {.sin_family = AF_INET,
                                 .sin_port = htons(5201)};
    if (inet_pton(AF_INET, "198.18.6.1", &local.sin_addr) != 1 ||
        inet_pton(AF_INET, "198.18.6.2", &remote.sin_addr) != 1 ||
        bind(fd, (struct sockaddr *)&local, sizeof(local))) return 2;
    uint8_t p[1200] = {0};
    memcpy(p, "WM2F", 4);
    p[4] = 1; p[5] = 6;
    memcpy(p + 8, nonce, 16);
    put32(p + 24, 0);
    put64(p + 28, 1);
    for (unsigned i = 36; i < sizeof(p); ++i) p[i] = (uint8_t)(6 + i);
    unsigned count = flood ? 24000U : 1U;
    struct timespec pause = {.tv_nsec = 500000};
    for (unsigned i = 0; i < count; ++i) {
        const void *data = flood ? (const void *)"x" : (const void *)p;
        size_t length = flood ? 1U : sizeof(p);
        if (sendto(fd, data, length, 0, (struct sockaddr *)&remote,
                   sizeof(remote)) != (ssize_t)length) return 1;
        if (flood) nanosleep(&pause, NULL);
    }
    close(fd);
    return 0;
}
