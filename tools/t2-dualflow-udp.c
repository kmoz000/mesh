// Fixed two-flow UDP evidence helper. An external exact-PID watchdog is required.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <limits.h>
#include <net/if.h>
#include <poll.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define PACKET_BYTES 1200U
#define TARGET_PACKETS 4167U
#define MIN_PACKETS 4000U
#define SEND_WINDOW_NS 10000000000LL
#ifdef T2_VM_FIXTURE
#define RECEIVE_WINDOW_NS 15000000000LL
#else
#define RECEIVE_WINDOW_NS 40000000000LL
#endif
#define SPACING_NS 2400000LL
#define MAX_SCANNED_PACKETS 12000U
#define START_MIN_LEAD_NS 250000000LL
#define START_MAX_LEAD_NS 10000000000LL
#define START_MAX_LATE_NS 250000000LL

#ifdef T2_VM_FIXTURE
#define ROOT_DEVICE "t2br"
#define RELAY_6_DEVICE "t26r"
#define RELAY_5_DEVICE "t25r"
#define ROOT_6_IP "198.18.6.1"
#define RELAY_6_IP "198.18.6.2"
#define ROOT_5_IP "198.18.5.1"
#define RELAY_5_IP "198.18.5.2"
#else
#define ROOT_DEVICE "br-lan"
#define RELAY_6_DEVICE "wmbhsta0"
#define RELAY_5_DEVICE "wmbhsta1"
#define ROOT_6_IP "10.98.99.1"
#define RELAY_6_IP "10.98.99.2"
#define ROOT_5_IP "10.99.99.1"
#define RELAY_5_IP "10.99.99.2"
#endif

struct settings {
    int transmit;
    unsigned flow;
    uint8_t nonce[16];
    const char *device;
    unsigned ifindex;
    int64_t target_ns;
    struct sockaddr_in local, peer;
};

static int64_t mono_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts)) return -1;
    return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}
static struct timespec as_timespec(int64_t ns) {
    struct timespec ts = {.tv_sec = ns / 1000000000LL, .tv_nsec = ns % 1000000000LL};
    return ts;
}
static void put32(uint8_t *p, uint32_t v) {
    for (int i = 3; i >= 0; --i) { p[i] = (uint8_t)v; v >>= 8; }
}
static uint32_t get32(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) | ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8) | p[3];
}
static void put64(uint8_t *p, uint64_t v) {
    for (int i = 7; i >= 0; --i) { p[i] = (uint8_t)v; v >>= 8; }
}
static uint64_t get64(const uint8_t *p) {
    uint64_t v = 0;
    for (unsigned i = 0; i < 8; ++i) v = (v << 8) | p[i];
    return v;
}
static int hex_digit(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}
static int parse_nonce(const char *hex, uint8_t out[16]) {
    if (strlen(hex) != 32) return -1;
    for (unsigned i = 0; i < 16; ++i) {
        int hi = hex_digit(hex[2 * i]), lo = hex_digit(hex[2 * i + 1]);
        if (hi < 0 || lo < 0) return -1;
        out[i] = (uint8_t)((hi << 4) | lo);
    }
    return 0;
}
static int parse_settings(int argc, char **argv, struct settings *s) {
    if ((argc != 5 && argc != 6) ||
        (strcmp(argv[1], "tx") && strcmp(argv[1], "rx")) ||
        (strcmp(argv[2], "5") && strcmp(argv[2], "6")) ||
        parse_nonce(argv[3], s->nonce)) return -1;
    s->transmit = strcmp(argv[1], "tx") == 0;
    if (argc != (s->transmit ? 6 : 5)) return -1;
    if (s->transmit) {
        const char *p = argv[5];
        if (!*p) return -1;
        for (; *p; ++p) if (*p < '0' || *p > '9') return -1;
        char *target_end = NULL;
        errno = 0;
        long long target = strtoll(argv[5], &target_end, 10);
        int64_t now = mono_ns();
        if (errno || *target_end || target <= 0 || now < 0 ||
            target - now < START_MIN_LEAD_NS ||
            target - now > START_MAX_LEAD_NS) return -1;
        s->target_ns = target;
    }
    s->flow = (unsigned)(argv[2][0] - '0');
    s->device = s->transmit ? ROOT_DEVICE :
                (s->flow == 6 ? RELAY_6_DEVICE : RELAY_5_DEVICE);
    char *end = NULL;
    errno = 0;
    unsigned long index = strtoul(argv[4], &end, 10);
    if (errno || !argv[4][0] || *end || !index || index > INT_MAX ||
        if_nametoindex(s->device) != index) return -1;
    s->ifindex = (unsigned)index;
    const char *root_ip = s->flow == 6 ? ROOT_6_IP : ROOT_5_IP;
    const char *relay_ip = s->flow == 6 ? RELAY_6_IP : RELAY_5_IP;
    uint16_t root_port = s->flow == 6 ? 52160 : 52161;
    s->local.sin_family = s->peer.sin_family = AF_INET;
    s->local.sin_port = htons(s->transmit ? root_port : 5201);
    s->peer.sin_port = htons(s->transmit ? 5201 : root_port);
    if (inet_pton(AF_INET, s->transmit ? root_ip : relay_ip,
                  &s->local.sin_addr) != 1 ||
        inet_pton(AF_INET, s->transmit ? relay_ip : root_ip,
                  &s->peer.sin_addr) != 1 ||
        s->local.sin_addr.s_addr == s->peer.sin_addr.s_addr) return -1;
    return 0;
}

static void make_payload(uint8_t p[PACKET_BYTES], const struct settings *s,
                         uint32_t seq, int64_t sent_ns) {
    memset(p, 0, PACKET_BYTES);
    memcpy(p, "WM2F", 4);
    p[4] = 1;
    p[5] = (uint8_t)s->flow;
    memcpy(p + 8, s->nonce, 16);
    put32(p + 24, seq);
    put64(p + 28, (uint64_t)sent_ns);
    for (unsigned i = 36; i < PACKET_BYTES; ++i)
        p[i] = (uint8_t)(seq + s->flow + i);
}
static int validate_payload(const uint8_t p[PACKET_BYTES],
                            const struct settings *s, uint32_t *seq,
                            uint64_t *sent_ns) {
    if (memcmp(p, "WM2F", 4) || p[4] != 1 || p[5] != s->flow ||
        p[6] || p[7] || memcmp(p + 8, s->nonce, 16)) return -1;
    *seq = get32(p + 24);
    *sent_ns = get64(p + 28);
    if (*seq >= TARGET_PACKETS) return -1;
    for (unsigned i = 36; i < PACKET_BYTES; ++i)
        if (p[i] != (uint8_t)(*seq + s->flow + i)) return -1;
    return 0;
}

static int open_socket(const struct settings *s) {
    int fd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return -1;
    if (setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, s->device,
                   (socklen_t)(strlen(s->device) + 1)) ||
        bind(fd, (const struct sockaddr *)&s->local, sizeof(s->local))) {
        int saved = errno; close(fd); errno = saved; return -1;
    }
    char bound[IFNAMSIZ] = {0};
    socklen_t bound_len = sizeof(bound);
    if (getsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, bound, &bound_len) ||
        strcmp(bound, s->device)) {
        close(fd); errno = ENODEV; return -1;
    }
    if (!s->transmit) {
        int enable = 1;
        if (setsockopt(fd, IPPROTO_IP, IP_PKTINFO, &enable, sizeof(enable))) {
            int saved = errno; close(fd); errno = saved; return -1;
        }
    }
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags < 0 || fcntl(fd, F_SETFL, flags | O_NONBLOCK) < 0) {
        int saved = errno; close(fd); errno = saved; return -1;
    }
    return fd;
}

static int summary(const struct settings *s, unsigned scanned, unsigned packets,
                   unsigned duplicates, unsigned rejected,
                   int64_t first, int64_t last, int status) {
    struct rusage usage;
    if (getrusage(RUSAGE_SELF, &usage)) return 2;
    int64_t user_us = (int64_t)usage.ru_utime.tv_sec * 1000000LL +
                      usage.ru_utime.tv_usec;
    int64_t sys_us = (int64_t)usage.ru_stime.tv_sec * 1000000LL +
                     usage.ru_stime.tv_usec;
    if (fprintf(stderr,
        "dualflow_summary role=%s flow=%u ifindex=%u target_mono_ns=%" PRId64 " scanned=%u packets=%u bytes=%u duplicates=%u rejected=%u first_mono_ns=%" PRId64 " last_mono_ns=%" PRId64 " cpu_user_us=%" PRId64 " cpu_sys_us=%" PRId64 " exit=%d\n",
        s->transmit ? "tx" : "rx", s->flow, s->ifindex, s->target_ns, scanned, packets,
        packets * PACKET_BYTES, duplicates, rejected, first, last,
        user_us, sys_us, status) < 0) return 2;
    return status;
}

static int send_flow(int fd, const struct settings *s) {
    uint8_t payload[PACKET_BYTES];
    int64_t start = s->target_ns, first = -1, last = -1;
    int64_t before = mono_ns();
    if (before < 0 || before >= start) {
        fprintf(stderr, "dualflow_start_target_missed=before_wait\n");
        return summary(s, 0, 0, 0, 0, first, last, 2);
    }
    unsigned packets = 0;
    for (uint32_t seq = 0; seq < TARGET_PACKETS; ++seq) {
        int64_t planned = start + (int64_t)seq * SPACING_NS;
        if (last >= 0 && planned < last + SPACING_NS)
            planned = last + SPACING_NS; // never catch up with a burst
        struct timespec at = as_timespec(planned);
        int rc;
        do { rc = clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &at, NULL); }
        while (rc == EINTR);
        if (rc) return 2;
        int64_t now = mono_ns();
        if (now < 0) return 2;
        if (seq == 0 && now - start > START_MAX_LATE_NS) {
            fprintf(stderr, "dualflow_start_target_missed=late_wakeup\n");
            return summary(s, 0, 0, 0, 0, first, last, 2);
        }
        if (now - start >= SEND_WINDOW_NS) break;
        make_payload(payload, s, seq, now);
        ssize_t sent = sendto(fd, payload, sizeof(payload), 0,
                              (const struct sockaddr *)&s->peer,
                              sizeof(s->peer));
        if (sent != (ssize_t)sizeof(payload)) {
            perror("sendto");
            return summary(s, packets, packets, 0, 0, first, last, 2);
        }
        if (first < 0) first = now;
        last = now;
        packets++;
        if (printf("tx,%u,%u,%" PRId64 ",%u\n", s->flow, seq, now,
                   PACKET_BYTES) < 0) return 2;
    }
    if (fflush(stdout) || ferror(stdout)) return 2;
    return summary(s, packets, packets, 0, 0, first, last,
                   packets >= MIN_PACKETS ? 0 : 3);
}

static int receive_flow(int fd, const struct settings *s) {
    uint8_t payload[PACKET_BYTES], seen[TARGET_PACKETS] = {0};
    unsigned scanned = 0, packets = 0, duplicates = 0, rejected = 0;
    int64_t first = -1, last = -1;
    int64_t start = mono_ns();
    if (start < 0) return 2;
    int64_t deadline = start + RECEIVE_WINDOW_NS;
    int capped = 0;
    for (;;) {
        int64_t now = mono_ns();
        if (now < 0) return 2;
        if (now >= deadline) break;
        if (scanned >= MAX_SCANNED_PACKETS) { capped = 1; break; }
        int wait_ms = (int)((deadline - now + 999999LL) / 1000000LL);
        if (wait_ms > 1000) wait_ms = 1000;
        struct pollfd pfd = {.fd = fd, .events = POLLIN};
        int ready = poll(&pfd, 1, wait_ms);
        if (ready < 0) {
            if (errno == EINTR) continue;
            return 2;
        }
        if (!ready) continue;
        if (pfd.revents & (POLLERR | POLLHUP | POLLNVAL)) return 2;
        if (!(pfd.revents & POLLIN)) continue;
        struct sockaddr_in source = {0};
        uint8_t control[CMSG_SPACE(sizeof(struct in_pktinfo))];
        struct iovec iov = {.iov_base = payload, .iov_len = sizeof(payload)};
        struct msghdr msg = {.msg_name = &source,
                             .msg_namelen = sizeof(source),
                             .msg_iov = &iov, .msg_iovlen = 1,
                             .msg_control = control,
                             .msg_controllen = sizeof(control)};
        ssize_t received = recvmsg(fd, &msg, 0);
        if (received < 0) {
            if (errno == EINTR || errno == EAGAIN || errno == EWOULDBLOCK) continue;
            return 2;
        }
        scanned++;
        int64_t observed = mono_ns();
        if (observed < 0) return 2;
        if (observed >= deadline) { rejected++; break; }
        struct in_pktinfo *info = NULL;
        for (struct cmsghdr *cmsg = CMSG_FIRSTHDR(&msg); cmsg;
             cmsg = CMSG_NXTHDR(&msg, cmsg)) {
            if (cmsg->cmsg_level == IPPROTO_IP && cmsg->cmsg_type == IP_PKTINFO &&
                cmsg->cmsg_len >= CMSG_LEN(sizeof(struct in_pktinfo)))
                info = (struct in_pktinfo *)CMSG_DATA(cmsg);
        }
        uint32_t seq = 0;
        uint64_t sent_ns = 0;
        if (received != (ssize_t)PACKET_BYTES ||
            (msg.msg_flags & (MSG_TRUNC | MSG_CTRUNC)) ||
            msg.msg_namelen != sizeof(source) || !info ||
            info->ipi_ifindex != (int)s->ifindex ||
            info->ipi_addr.s_addr != s->local.sin_addr.s_addr ||
            source.sin_family != AF_INET ||
            source.sin_addr.s_addr != s->peer.sin_addr.s_addr ||
            source.sin_port != s->peer.sin_port ||
            validate_payload(payload, s, &seq, &sent_ns)) {
            rejected++;
            continue;
        }
        if (seen[seq]) { duplicates++; continue; }
        seen[seq] = 1;
        packets++;
        if (first < 0) first = observed;
        last = observed;
        // sent_ns belongs to the root clock; do not subtract it from relay time.
        if (printf("rx,%u,%u,%" PRId64 ",%u,%" PRIu64 "\n",
                   s->flow, seq, observed, s->ifindex, sent_ns) < 0) return 2;
    }
    if (fflush(stdout) || ferror(stdout)) return 2;
    if (capped) fprintf(stderr, "dualflow_scan_cap=hit\n");
    int status = !capped && packets >= MIN_PACKETS &&
                 !duplicates && !rejected ? 0 : 3;
    return summary(s, scanned, packets, duplicates, rejected, first, last, status);
}

int main(int argc, char **argv) {
    if (argc == 2 && strcmp(argv[1], "clock") == 0) {
        int64_t now = mono_ns();
        if (now < 0) return 2;
        return printf("%" PRId64 "\n", now) < 0 || fflush(stdout) ? 2 : 0;
    }
    struct settings s = {0};
    if (parse_settings(argc, argv, &s)) {
        fprintf(stderr, "usage: %s clock | rx 5|6 RUN_NONCE_32_HEX EXPECTED_IFINDEX | tx 5|6 RUN_NONCE_32_HEX EXPECTED_IFINDEX START_MONO_NS\n", argv[0]);
        return 2;
    }
    int fd = open_socket(&s);
    if (fd < 0) { perror("socket/bind/device/pktinfo"); return 2; }
    // Batch TX receipts; keep RX line-buffered for immediate evidence and
    // blocked-output watchdog qualification. Ready/final flushes are explicit.
    // Filesystem writes may still block, so an external watchdog is required.
    if (setvbuf(stdout, NULL, s.transmit ? _IOFBF : _IOLBF,
                s.transmit ? 8192 : 0) ||
        printf("# ready=1 role=%s flow=%u ifindex=%u\n",
               s.transmit ? "tx" : "rx", s.flow, s.ifindex) < 0 ||
        fflush(stdout)) { close(fd); return 2; }
    int result = s.transmit ? send_flow(fd, &s) : receive_flow(fd, &s);
    close(fd);
    return result;
}
