// Disposable VM only: exact-source UDP and FIFO capacity probes.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <fcntl.h>
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/ioctl.h>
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
    if (argc == 2 && (!strcmp(argv[1], "pipe-cap") ||
                      !strcmp(argv[1], "pipe-state"))) {
        struct stat st;
        if (fstat(9, &st) || !S_ISFIFO(st.st_mode)) {
            fprintf(stderr, "fifo_fd9_invalid\n");
            return 2;
        }
        if (!strcmp(argv[1], "pipe-cap")) {
            int set_capacity = fcntl(9, F_SETPIPE_SZ, 4096);
            int read_capacity = fcntl(9, F_GETPIPE_SZ);
            if (set_capacity != 4096 || read_capacity != 4096) {
                fprintf(stderr, "fifo_capacity_unverified set=%d read=%d\n",
                        set_capacity, read_capacity);
                return 2;
            }
            puts("fifo_capacity=4096");
            return 0;
        }
        int capacity = fcntl(9, F_GETPIPE_SZ), unread = -1;
        struct timespec ts;
        if (capacity != 4096 || ioctl(9, FIONREAD, &unread) ||
            unread < 0 || unread > capacity ||
            clock_gettime(CLOCK_MONOTONIC, &ts)) {
            fprintf(stderr, "fifo_state_unverified capacity=%d unread=%d\n",
                    capacity, unread);
            return 2;
        }
        uint64_t ns = (uint64_t)ts.tv_sec * 1000000000ULL +
                      (uint64_t)ts.tv_nsec;
        printf("%" PRIu64 ",%d,%d\n", ns, capacity, unread);
        return 0;
    }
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
