// Disposable OpenWrt VM only: invalid ICMP flood and blocked FIFO reader.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

static uint16_t sum(const uint8_t *p, size_t n) {
    unsigned x = 0;
    for (size_t i = 0; i < n; i += 2)
        x += (unsigned)p[i] << 8 | (i + 1 < n ? p[i + 1] : 0);
    while (x >> 16) x = (x & 65535U) + (x >> 16);
    return (uint16_t)~x;
}
int main(int argc, char **argv) {
    if (argc == 3 && strcmp(argv[1], "holdfifo") == 0) {
        int fd = open(argv[2], O_RDONLY);
        if (fd < 0 || fcntl(fd, F_SETPIPE_SZ, 4096) < 0) return 2;
        char c;
        do {
            if (read(fd, &c, 1) != 1) return 2;
        } while (c != '\n');
        puts("fifo_ready_consumed"); fflush(stdout);
        int capacity = fcntl(fd, F_GETPIPE_SZ);
        if (capacity <= 0 || capacity > 4096) return 2;
        struct timespec poll_gap = {.tv_nsec = 100000000L};
        int full = 0;
        for (unsigned i = 0; i < 450; ++i) {
            int pending = 0;
            if (ioctl(fd, FIONREAD, &pending) < 0) return 2;
            if (pending >= capacity) { full = 1; break; }
            nanosleep(&poll_gap, NULL);
        }
        if (!full) return 2;
        printf("fifo_full=%d\n", capacity); fflush(stdout);
        sleep(15);
        close(fd);
        return 0;
    }
    if (argc != 5 ||
        (strcmp(argv[1], "flood") && strcmp(argv[1], "one"))) return 2;
    int fd = socket(AF_INET, SOCK_RAW, IPPROTO_ICMP);
    if (fd < 0 || setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE,
                             argv[2], strlen(argv[2]) + 1)) return 2;
    struct sockaddr_in src = {.sin_family = AF_INET};
    struct sockaddr_in dst = {.sin_family = AF_INET};
    if (inet_pton(AF_INET, argv[3], &src.sin_addr) != 1 ||
        inet_pton(AF_INET, argv[4], &dst.sin_addr) != 1 ||
        bind(fd, (struct sockaddr *)&src, sizeof(src))) return 2;
    uint8_t packet[72] = {8};
    memcpy(packet + 8, "INVALID-VM-FLOOD", 16);
    struct timespec gap = {.tv_nsec = 250000L};
    unsigned count = strcmp(argv[1], "one") == 0 ? 1U : 12000U;
    for (unsigned i = 0; i < count; ++i) {
        packet[2] = packet[3] = 0;
        packet[6] = (uint8_t)(i >> 8); packet[7] = (uint8_t)i;
        uint16_t c = sum(packet, sizeof(packet));
        packet[2] = (uint8_t)(c >> 8); packet[3] = (uint8_t)c;
        if (sendto(fd, packet, sizeof(packet), 0,
                   (struct sockaddr *)&dst, sizeof(dst)) != (ssize_t)sizeof(packet))
            return 2;
        nanosleep(&gap, NULL);
    }
    close(fd);
    printf("sent=%u\n", count);
    return 0;
}
