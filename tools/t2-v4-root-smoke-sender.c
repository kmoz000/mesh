// Four-packet root-only feasibility sender. Build separately for the T2.
// No route, bridge, radio, firewall, or service writes.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <net/if.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/prctl.h>
#include <time.h>
#include <unistd.h>

static int boot_ok(const char *want) {
    char got[80];
    FILE *f = fopen("/proc/sys/kernel/random/boot_id", "r");
    if (!f || !fgets(got, sizeof(got), f)) { if (f) fclose(f); return 0; }
    fclose(f);
    got[strcspn(got, "\r\n")] = 0;
    return strcmp(got, want) == 0;
}
static int nonce_hex(const char *s, unsigned char out[8]) {
    if (strlen(s) != 16) return -1;
    for (int i = 0; i < 8; i++) {
        unsigned value = 0;
        for (int j = 0; j < 2; j++) {
            char c = s[i * 2 + j];
            unsigned digit;
            if (c >= '0' && c <= '9') digit = (unsigned)(c - '0');
            else if (c >= 'a' && c <= 'f') digit = (unsigned)(c - 'a' + 10);
            else return -1;
            value = 16 * value + digit;
        }
        out[i] = (unsigned char)value;
    }
    return 0;
}
static long long nanoseconds(clockid_t clock_id) {
    struct timespec t;
    if (clock_gettime(clock_id, &t)) return -1;
    return (long long)t.tv_sec * 1000000000LL + t.tv_nsec;
}
static int send_one(const char *boot, unsigned ifindex, unsigned source_port,
                    unsigned dest_port, const void *body, size_t bytes,
                    const char *name) {
    if (!boot_ok(boot) || if_nametoindex("br-lan") != ifindex) return -1;
    int fd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return -1;
    int ttl = 1;
    struct sockaddr_in src = {.sin_family = AF_INET, .sin_port = htons(source_port)};
    struct sockaddr_in dst = {.sin_family = AF_INET, .sin_port = htons(dest_port)};
    inet_pton(AF_INET, "10.99.99.1", &src.sin_addr);
    inet_pton(AF_INET, "10.99.99.2", &dst.sin_addr);
    int fail = setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, "br-lan", sizeof("br-lan")) ||
               setsockopt(fd, IPPROTO_IP, IP_TTL, &ttl, sizeof(ttl)) ||
               bind(fd, (struct sockaddr *)&src, sizeof(src));
    struct sockaddr_in got = {0};
    socklen_t got_len = sizeof(got);
    if (!fail) fail = getsockname(fd, (struct sockaddr *)&got, &got_len) ||
                      got_len != sizeof(got) || got.sin_port != src.sin_port ||
                      got.sin_addr.s_addr != src.sin_addr.s_addr;
    long long mono = nanoseconds(CLOCK_MONOTONIC), utc = nanoseconds(CLOCK_REALTIME);
    if (!fail) fail = mono < 0 || utc < 0 ||
                      sendto(fd, body, bytes, MSG_DONTWAIT,
                             (struct sockaddr *)&dst, sizeof(dst)) != (ssize_t)bytes;
    int saved_errno = errno;
    close(fd);
    if (fail) { errno = saved_errno; return -1; }
    if (printf("sent,%s,%lld,%lld,%u,%u,%zu\n", name, mono, utc,
               source_port, dest_port, bytes) < 0 || fflush(stdout) || ferror(stdout)) return -1;
    return 0;
}
int main(int argc, char **argv) {
    if (argc != 5) return 2;
    int parent_death_signal = 0;
    if (prctl(PR_GET_PDEATHSIG, &parent_death_signal) ||
        parent_death_signal != SIGKILL) return 2;
    char *end = NULL;
    errno = 0;
    unsigned long index = strtoul(argv[2], &end, 10);
    if (errno || !*argv[2] || *end || index == 0 || index > 2147483647UL) return 2;
    end = NULL; errno = 0;
    unsigned long block = strtoul(argv[4], &end, 10);
    if (errno || !*argv[4] || *end || block < 1 || block > 20) return 2;
    unsigned char nonce[8];
    if (nonce_hex(argv[3], nonce) || !boot_ok(argv[1]) ||
        if_nametoindex("br-lan") != index) return 2;
    unsigned char marker[16] = {'W','M','S','4',1,1,(unsigned char)block,0};
    memcpy(marker + 8, nonce, sizeof(nonce));
    unsigned char data[1200] = {0};
    if (send_one(argv[1], (unsigned)index, 5203, 5204, marker, sizeof(marker), "start")) return 3;
    usleep(100000);
    if (send_one(argv[1], (unsigned)index, 41001, 5201, data, sizeof(data), "data1")) return 3;
    usleep(100000);
    if (send_one(argv[1], (unsigned)index, 41001, 5201, data, sizeof(data), "data2")) return 3;
    usleep(100000);
    marker[5] = 2;
    if (send_one(argv[1], (unsigned)index, 5203, 5204, marker, sizeof(marker), "end")) return 3;
    return 0;
}
