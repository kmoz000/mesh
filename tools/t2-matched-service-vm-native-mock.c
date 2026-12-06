/* Disposable OpenWrt/QEMU fixture only. No socket or payload operations. */
#define _POSIX_C_SOURCE 200809L
#include <errno.h>
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static int decimal(const char *s) {
    if (!s || !*s) return 0;
    for (; *s; ++s) if (*s < '0' || *s > '9') return 0;
    return 1;
}

static int nonce32(const char *s) {
    if (!s || strlen(s) != 32) return 0;
    for (; *s; ++s)
        if (!(*s >= '0' && *s <= '9') && !(*s >= 'a' && *s <= 'f')) return 0;
    return 1;
}

static int pause30(void) {
    struct timespec left = {30, 0};
    while (nanosleep(&left, &left) != 0) {
        if (errno != EINTR) return 2;
    }
    return 0;
}

int main(int argc, char **argv) {
    if (argc == 2 && strcmp(argv[1], "clock") == 0) {
        struct timespec now;
        if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) return 2;
        uint64_t ns = (uint64_t)now.tv_sec * UINT64_C(1000000000) + (uint64_t)now.tv_nsec;
        return printf("%" PRIu64 "\n", ns) > 0 && fflush(stdout) == 0 ? 0 : 2;
    }
    if (argc == 6 && strcmp(argv[1], "probe") == 0 &&
        strcmp(argv[2], "A") == 0 && nonce32(argv[3]) &&
        decimal(argv[4]) && decimal(argv[5])) {
        if (printf("# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 ifindex=%s load_start_mono_ns=%s\n",
                   argv[4], argv[5]) < 0 || fflush(stdout) != 0) return 2;
        return pause30();
    }
    if (argc == 8 && strcmp(argv[1], "tx") == 0 &&
        strcmp(argv[2], "A") == 0 && nonce32(argv[3]) &&
        decimal(argv[4]) && decimal(argv[5]) &&
        strcmp(argv[6], "1924187") == 0 && strcmp(argv[7], "5197") == 0) {
        /* Match the pinned production UDP TX admission lead. This mock
         * still opens no socket and emits no payload. */
        errno = 0;
        char *end = NULL;
        unsigned long long target = strtoull(argv[5], &end, 10);
        struct timespec now;
        if (errno || !end || *end || target > INT64_MAX ||
            clock_gettime(CLOCK_MONOTONIC, &now) != 0) return 2;
        uint64_t now_ns = (uint64_t)now.tv_sec * UINT64_C(1000000000) +
                          (uint64_t)now.tv_nsec;
        if ((uint64_t)target < now_ns ||
            (uint64_t)target - now_ns < UINT64_C(250000000) ||
            (uint64_t)target - now_ns > UINT64_C(10000000000)) return 2;
        if (printf("# ready=1 role=tx arm=A path=0 epochs=%s ifindex=%s\n",
                   argv[7], argv[4]) < 0 || fflush(stdout) != 0) return 2;
        return pause30();
    }
    return 2;
}
