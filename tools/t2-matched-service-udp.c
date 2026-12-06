// Bounded A/B/C routed UDP load and receive evidence for relay .51.
// No route, bridge, radio, power or firewall writes. An independent exact-PID
// watchdog is mandatory because a filesystem write may block indefinitely.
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
#define MAX_EPOCHS 250000U
#define MAX_WINDOW_NS 12000000000LL
#define MAX_RX_WINDOW_NS 45000000000LL
#define MIN_INTERVAL_NS 50000LL // <=196.48 Mbit/s including IPv4+UDP headers
#define MAX_INTERVAL_NS 100000000LL
#define MAX_LATE_NS 5000000LL
#define MIN_START_LEAD_NS 250000000LL
#define MAX_START_LEAD_NS 10000000000LL
#define MAX_SCANNED 750000U

#ifdef T2_ABC_VM_FIXTURE
#define ROOT_DEVICE "t2br"
#define RELAY6_DEVICE "t26r"
#define RELAY5_DEVICE "t25r"
#define ROOT6_IP "198.18.6.1"
#define RELAY6_IP "198.18.6.2"
#define ROOT5_IP "198.18.5.1"
#define RELAY5_IP "198.18.5.2"
#else
#define ROOT_DEVICE "br-lan"
#define RELAY6_DEVICE "wmbhsta0"
#define RELAY5_DEVICE "wmbhsta1"
#define ROOT6_IP "10.98.99.1"
#define RELAY6_IP "10.98.99.2"
#define ROOT5_IP "10.99.99.1"
#define RELAY5_IP "10.99.99.2"
#endif

struct flow {
    unsigned path;
    const char *device;
    unsigned ifindex;
    struct sockaddr_in local, peer;
    int fd;
};
struct settings {
    int transmit;
    char arm;
    unsigned path; // receiver only
    unsigned epochs;
    int64_t interval_ns; // transmitter only
    int64_t target_ns;   // transmitter only, root CLOCK_MONOTONIC
    uint8_t nonce[16];
    struct flow flow[2];
    unsigned nflow;
};

static int64_t mono_ns(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) return -1;
    return (int64_t)t.tv_sec * 1000000000LL + t.tv_nsec;
}
static struct timespec ns_time(int64_t ns) {
    struct timespec t = {.tv_sec = ns / 1000000000LL, .tv_nsec = ns % 1000000000LL};
    return t;
}
static int decimal_u32(const char *s, unsigned *out) {
    if (!s || !*s) return -1;
    for (const char *p = s; *p; p++) if (*p < '0' || *p > '9') return -1;
    char *end = NULL;
    errno = 0;
    unsigned long n = strtoul(s, &end, 10);
    if (errno || *end || n > UINT32_MAX) return -1;
    *out = (unsigned)n;
    return 0;
}
static int decimal_i64(const char *s, int64_t *out) {
    if (!s || !*s) return -1;
    for (const char *p = s; *p; p++) if (*p < '0' || *p > '9') return -1;
    char *end = NULL;
    errno = 0;
    long long n = strtoll(s, &end, 10);
    if (errno || *end || n <= 0) return -1;
    *out = n;
    return 0;
}
static int hex_digit(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}
static int nonce16(const char *hex, uint8_t out[16]) {
    if (!hex || strlen(hex) != 32) return -1;
    for (unsigned i = 0; i < 16; i++) {
        int hi = hex_digit(hex[i * 2]), lo = hex_digit(hex[i * 2 + 1]);
        if (hi < 0 || lo < 0) return -1;
        out[i] = (uint8_t)((hi << 4) | lo);
    }
    return 0;
}
static unsigned assigned_path(char arm, unsigned epoch) {
    return arm == 'A' ? 6U : arm == 'B' ? 5U : (epoch & 1U) ? 5U : 6U;
}
static unsigned expected_on_path(char arm, unsigned path, unsigned epochs) {
    if (arm == 'A') return path == 6 ? epochs : 0;
    if (arm == 'B') return path == 5 ? epochs : 0;
    return path == 6 ? (epochs + 1U) / 2U : epochs / 2U;
}
static int valid_schedule(unsigned epochs, int64_t interval_ns) {
    return epochs >= 100 && epochs <= MAX_EPOCHS &&
           interval_ns >= MIN_INTERVAL_NS && interval_ns <= MAX_INTERVAL_NS &&
           (int64_t)(epochs - 1U) * interval_ns < MAX_WINDOW_NS;
}
static int fidelity_met(unsigned sent, unsigned epochs) {
    return epochs != 0 && sent <= epochs && sent * 100U >= epochs * 95U;
}
static int64_t minimum_gap_ns(int64_t interval_ns) {
    // A late wake may recover phase, but actual sends never exceed the
    // requested packet rate by more than about 5% over one epoch.
    return interval_ns - (interval_ns + 19) / 20;
}
static int64_t planned_epoch_ns(int64_t target_ns, int64_t last_ns,
                                int64_t interval_ns) {
    int64_t earliest = last_ns < 0 ? target_ns :
                       last_ns + minimum_gap_ns(interval_ns);
    return earliest > target_ns ? earliest : target_ns;
}
static int epoch_sendable(int64_t now_ns, int64_t target_ns, int64_t last_ns,
                          int64_t interval_ns) {
    return now_ns >= target_ns && now_ns - target_ns <= MAX_LATE_NS &&
           (last_ns < 0 || now_ns - last_ns >= minimum_gap_ns(interval_ns));
}
static const char *root_ip(unsigned path) { return path == 6 ? ROOT6_IP : ROOT5_IP; }
static const char *relay_ip(unsigned path) { return path == 6 ? RELAY6_IP : RELAY5_IP; }
static uint16_t root_port(unsigned path) { return path == 6 ? 52160 : 52161; }
static int init_flow(struct flow *f, int transmit, unsigned path, unsigned ifindex) {
    f->path = path;
    f->device = transmit ? ROOT_DEVICE : path == 6 ? RELAY6_DEVICE : RELAY5_DEVICE;
    f->ifindex = ifindex;
    f->fd = -1;
    if (ifindex == 0 || ifindex > INT_MAX || if_nametoindex(f->device) != ifindex) return -1;
    f->local.sin_family = f->peer.sin_family = AF_INET;
    f->local.sin_port = htons(transmit ? root_port(path) : 5201);
    f->peer.sin_port = htons(transmit ? 5201 : root_port(path));
    if (inet_pton(AF_INET, transmit ? root_ip(path) : relay_ip(path),
                  &f->local.sin_addr) != 1 ||
        inet_pton(AF_INET, transmit ? relay_ip(path) : root_ip(path),
                  &f->peer.sin_addr) != 1) return -1;
    return 0;
}
// tx ARM NONCE ROOT_IFINDEX TARGET_ROOT_MONO_NS INTERVAL_NS EPOCHS
// rx ARM PATH NONCE RELAY_IFINDEX EPOCHS
static int parse_settings(int argc, char **argv, struct settings *s) {
    if (argc < 2) return -1;
    s->transmit = strcmp(argv[1], "tx") == 0;
    if ((!s->transmit && strcmp(argv[1], "rx")) ||
        argc != (s->transmit ? 8 : 7) || strlen(argv[2]) != 1 ||
        (argv[2][0] != 'A' && argv[2][0] != 'B' && argv[2][0] != 'C')) return -1;
    s->arm = argv[2][0];
    unsigned ifindex = 0;
    if (s->transmit) {
        int64_t now = mono_ns();
        if (nonce16(argv[3], s->nonce) || decimal_u32(argv[4], &ifindex) ||
            decimal_i64(argv[5], &s->target_ns) ||
            decimal_i64(argv[6], &s->interval_ns) ||
            decimal_u32(argv[7], &s->epochs) || now < 0 ||
            s->target_ns - now < MIN_START_LEAD_NS ||
            s->target_ns - now > MAX_START_LEAD_NS) return -1;
    } else {
        if (strlen(argv[3]) != 1 || (argv[3][0] != '5' && argv[3][0] != '6') ||
            nonce16(argv[4], s->nonce) || decimal_u32(argv[5], &ifindex) ||
            decimal_u32(argv[6], &s->epochs)) return -1;
        s->path = (unsigned)(argv[3][0] - '0');
        if (expected_on_path(s->arm, s->path, s->epochs) == 0) return -1;
    }
    if (s->transmit ? !valid_schedule(s->epochs, s->interval_ns) :
        (s->epochs < 100 || s->epochs > MAX_EPOCHS)) return -1;
    if (s->transmit) {
        if (s->arm != 'B' && init_flow(&s->flow[s->nflow++], 1, 6, ifindex)) return -1;
        if (s->arm != 'A' && init_flow(&s->flow[s->nflow++], 1, 5, ifindex)) return -1;
    } else if (init_flow(&s->flow[s->nflow++], 0, s->path, ifindex)) return -1;
    return 0;
}
static void put32(uint8_t *p, uint32_t v) {
    for (int i = 3; i >= 0; i--) { p[i] = (uint8_t)v; v >>= 8; }
}
static uint32_t get32(const uint8_t *p) {
    return (uint32_t)p[0] << 24 | (uint32_t)p[1] << 16 | (uint32_t)p[2] << 8 | p[3];
}
static void put64(uint8_t *p, uint64_t v) {
    for (int i = 7; i >= 0; i--) { p[i] = (uint8_t)v; v >>= 8; }
}
static uint64_t get64(const uint8_t *p) {
    uint64_t v = 0;
    for (unsigned i = 0; i < 8; i++) v = v << 8 | p[i];
    return v;
}
static void make_payload(uint8_t p[PACKET_BYTES], const struct settings *s,
                         unsigned path, uint32_t epoch, int64_t sent_ns) {
    memset(p, 0, PACKET_BYTES);
    memcpy(p, "WMAB", 4);
    p[4] = 1; p[5] = (uint8_t)s->arm; p[6] = (uint8_t)path;
    memcpy(p + 8, s->nonce, 16);
    put32(p + 24, epoch);
    put64(p + 28, (uint64_t)sent_ns);
    for (unsigned i = 36; i < PACKET_BYTES; i++)
        p[i] = (uint8_t)(epoch + path + i);
}
static int validate_payload(const uint8_t p[PACKET_BYTES],
                            const struct settings *s, uint32_t *epoch,
                            uint64_t *sent_ns) {
    if (memcmp(p, "WMAB", 4) || p[4] != 1 || p[5] != (uint8_t)s->arm ||
        p[6] != s->path || p[7] || memcmp(p + 8, s->nonce, 16)) return -1;
    *epoch = get32(p + 24);
    *sent_ns = get64(p + 28);
    if (*epoch >= s->epochs || assigned_path(s->arm, *epoch) != s->path || !*sent_ns) return -1;
    for (unsigned i = 36; i < PACKET_BYTES; i++)
        if (p[i] != (uint8_t)(*epoch + s->path + i)) return -1;
    return 0;
}
static int validate_datagram(const uint8_t p[PACKET_BYTES], ssize_t length,
                             int flags, const struct sockaddr_in *source,
                             socklen_t source_len, const struct in_pktinfo *info,
                             const struct settings *s, const struct flow *f,
                             uint32_t *epoch, uint64_t *sent_ns) {
    return length == (ssize_t)PACKET_BYTES &&
           !(flags & (MSG_TRUNC | MSG_CTRUNC)) &&
           source_len == sizeof(*source) && source && info &&
           info->ipi_ifindex == (int)f->ifindex &&
           info->ipi_addr.s_addr == f->local.sin_addr.s_addr &&
           source->sin_family == AF_INET &&
           source->sin_addr.s_addr == f->peer.sin_addr.s_addr &&
           source->sin_port == f->peer.sin_port &&
           !validate_payload(p, s, epoch, sent_ns);
}
static int open_flow(struct flow *f, int transmit) {
    int fd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return -1;
    if (setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, f->device,
                   (socklen_t)(strlen(f->device) + 1)) ||
        bind(fd, (const struct sockaddr *)&f->local, sizeof(f->local))) goto fail;
    char bound[IFNAMSIZ] = {0};
    socklen_t bound_len = sizeof(bound);
    if (getsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, bound, &bound_len) ||
        strcmp(bound, f->device)) { errno = ENODEV; goto fail; }
    struct sockaddr_in actual = {0};
    socklen_t actual_len = sizeof(actual);
    if (getsockname(fd, (struct sockaddr *)&actual, &actual_len) ||
        actual_len != sizeof(actual) || actual.sin_addr.s_addr != f->local.sin_addr.s_addr ||
        actual.sin_port != f->local.sin_port) { errno = EADDRNOTAVAIL; goto fail; }
    if (transmit) {
        int ttl = 1;
        if (setsockopt(fd, IPPROTO_IP, IP_TTL, &ttl, sizeof(ttl))) goto fail;
        socklen_t len = sizeof(ttl);
        if (getsockopt(fd, IPPROTO_IP, IP_TTL, &ttl, &len) ||
            len != sizeof(ttl) || ttl != 1) goto fail;
    } else {
        int enable = 1;
        if (setsockopt(fd, IPPROTO_IP, IP_PKTINFO, &enable, sizeof(enable))) goto fail;
        socklen_t len = sizeof(enable);
        if (getsockopt(fd, IPPROTO_IP, IP_PKTINFO, &enable, &len) ||
            len != sizeof(enable) || enable != 1) goto fail;
    }
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags < 0 || fcntl(fd, F_SETFL, flags | O_NONBLOCK)) goto fail;
    f->fd = fd;
    return 0;
fail:
    { int saved = errno; close(fd); errno = saved; }
    return -1;
}
static int summary(const struct settings *s, unsigned sent5, unsigned sent6,
                   unsigned accepted, unsigned duplicates, unsigned rejected,
                   unsigned scanned, unsigned skipped, int64_t first,
                   int64_t last, int status) {
    struct rusage usage;
    if (getrusage(RUSAGE_SELF, &usage)) return 2;
    int64_t user_us = (int64_t)usage.ru_utime.tv_sec * 1000000LL + usage.ru_utime.tv_usec;
    int64_t sys_us = (int64_t)usage.ru_stime.tv_sec * 1000000LL + usage.ru_stime.tv_usec;
    if (fprintf(stderr,
        "matched_udp_summary role=%s arm=%c path=%u epochs=%u interval_ns=%" PRId64
        " target_ns=%" PRId64 " sent5=%u sent6=%u accepted=%u bytes=%u"
        " unseen_scheduled=%u duplicates=%u rejected=%u scanned=%u skipped=%u"
        " first_mono_ns=%" PRId64 " last_mono_ns=%" PRId64
        " cpu_user_us=%" PRId64 " cpu_sys_us=%" PRId64 " exit=%d\n",
        s->transmit ? "tx" : "rx", s->arm, s->transmit ? 0U : s->path,
        s->epochs, s->interval_ns, s->target_ns, sent5, sent6, accepted,
        PACKET_BYTES * (s->transmit ? sent5 + sent6 : accepted),
        s->transmit ? 0U : expected_on_path(s->arm, s->path, s->epochs) - accepted,
        duplicates, rejected, scanned, skipped, first, last, user_us, sys_us,
        status) < 0 || fflush(stderr) || ferror(stderr)) return 2;
    return status;
}
static int transmit(struct settings *s) {
    uint8_t payload[PACKET_BYTES];
    unsigned sent5 = 0, sent6 = 0, skipped = 0;
    int64_t first = -1, last = -1;
    for (unsigned k = 0; k < s->epochs; k++) {
        int64_t target = s->target_ns + (int64_t)k * s->interval_ns;
        int64_t planned = planned_epoch_ns(target, last, s->interval_ns);
        struct timespec ts = ns_time(planned);
        int rc;
        do { rc = clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &ts, NULL); }
        while (rc == EINTR);
        if (rc) return summary(s, sent5, sent6, 0, 0, 0, 0, skipped, first, last, 2);
        int64_t now = mono_ns();
        if (now < 0 || now - s->target_ns >= MAX_WINDOW_NS)
            return summary(s, sent5, sent6, 0, 0, 0, 0, skipped, first, last, 2);
        unsigned path = assigned_path(s->arm, k);
        if (!epoch_sendable(now, target, last, s->interval_ns)) {
            skipped++;
            if (printf("skip,%c,%u,%u,%s\n", s->arm, k, path,
                       now - target > MAX_LATE_NS ? "late" : "gap") < 0)
                return 2;
            continue;
        }
        struct flow *f = NULL;
        for (unsigned i = 0; i < s->nflow; i++)
            if (s->flow[i].path == path) f = &s->flow[i];
        if (!f) return 2;
        make_payload(payload, s, path, k, now);
        ssize_t n = sendto(f->fd, payload, sizeof(payload), 0,
                           (const struct sockaddr *)&f->peer, sizeof(f->peer));
        if (n != (ssize_t)sizeof(payload)) {
            if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK || errno == ENOBUFS)) {
                skipped++;
                if (printf("skip,%c,%u,%u,send_busy\n", s->arm, k, path) < 0)
                    return 2;
                continue;
            }
            return summary(s, sent5, sent6, 0, 0, 0, 0, skipped, first, last, 2);
        }
        if (first < 0) first = now;
        last = now;
        if (path == 5) sent5++; else sent6++;
        if (printf("tx,%c,%u,%u,%" PRId64 ",%u\n", s->arm, k, path, now,
                   PACKET_BYTES) < 0) return 2;
    }
    if (fflush(stdout) || ferror(stdout)) return 2;
    unsigned total = sent5 + sent6;
    return summary(s, sent5, sent6, 0, 0, 0, 0, skipped, first, last,
                   fidelity_met(total, s->epochs) ? 0 : 3);
}
static int receive(struct settings *s) {
    struct flow *f = &s->flow[0];
    uint8_t payload[PACKET_BYTES], seen[MAX_EPOCHS] = {0};
    unsigned accepted = 0, duplicates = 0, rejected = 0, scanned = 0;
    int64_t first = -1, last = -1, start = mono_ns();
    if (start < 0) return 2;
    int64_t deadline = start + MAX_RX_WINDOW_NS;
    int capped = 0;
    for (;;) {
        int64_t now = mono_ns();
        if (now < 0) return 2;
        if (now >= deadline) break;
        if (scanned >= MAX_SCANNED) { capped = 1; break; }
        int wait_ms = (int)((deadline - now + 999999LL) / 1000000LL);
        if (wait_ms > 1000) wait_ms = 1000;
        struct pollfd pfd = {.fd = f->fd, .events = POLLIN};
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
        struct msghdr msg = {.msg_name = &source, .msg_namelen = sizeof(source),
                             .msg_iov = &iov, .msg_iovlen = 1,
                             .msg_control = control, .msg_controllen = sizeof(control)};
        ssize_t n = recvmsg(f->fd, &msg, 0);
        if (n < 0) {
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
        uint32_t epoch = 0;
        uint64_t sent_ns = 0;
        if (!validate_datagram(payload, n, msg.msg_flags, &source,
                               msg.msg_namelen, info, s, f, &epoch, &sent_ns)) {
            rejected++;
            continue;
        }
        if (seen[epoch]) { duplicates++; continue; }
        seen[epoch] = 1;
        accepted++;
        if (first < 0) first = observed;
        last = observed;
        if (printf("rx,%c,%u,%u,%" PRId64 ",%u,%" PRIu64 "\n",
                   s->arm, epoch, s->path, observed, f->ifindex, sent_ns) < 0)
            return 2;
    }
    if (fflush(stdout) || ferror(stdout)) return 2;
    if (capped) fprintf(stderr, "matched_udp_scan_cap=hit\n");
    unsigned expected = expected_on_path(s->arm, s->path, s->epochs);
    return summary(s, 0, 0, accepted, duplicates, rejected, scanned, 0,
                   first, last, !capped && fidelity_met(accepted, expected) &&
                   !duplicates && !rejected ? 0 : 3);
}

#ifndef T2_ABC_UNIT_TEST
// Socket ABI only: exact production tuple/device/options, zero packet I/O.
static int abi_only(int argc, char **argv) {
    int tx = argc == 5 && strcmp(argv[2], "tx") == 0;
    int rx = argc == 6 && strcmp(argv[2], "rx") == 0;
    if ((!tx && !rx) || strlen(argv[3]) != 1 ||
        (argv[3][0] != 'A' && argv[3][0] != 'B' && argv[3][0] != 'C')) return 2;
    unsigned path = 0, ifindex = 0;
    if (rx) {
        if (strlen(argv[4]) != 1 ||
            (argv[4][0] != '5' && argv[4][0] != '6')) return 2;
        path = (unsigned)(argv[4][0] - '0');
        if ((argv[3][0] == 'A' && path != 6) ||
            (argv[3][0] == 'B' && path != 5)) return 2;
    }
    if (decimal_u32(argv[tx ? 4 : 5], &ifindex)) return 2;
    struct flow flow[2] = {{.fd = -1}, {.fd = -1}};
    unsigned count = 0;
    if (tx) {
        if (argv[3][0] != 'B' && init_flow(&flow[count++], 1, 6, ifindex)) return 2;
        if (argv[3][0] != 'A' && init_flow(&flow[count++], 1, 5, ifindex)) return 2;
    } else if (init_flow(&flow[count++], 0, path, ifindex)) return 2;
    unsigned opened = 0;
    for (; opened < count; opened++) if (open_flow(&flow[opened], tx)) break;
    for (unsigned i = 0; i < opened; i++) close(flow[i].fd);
    if (opened != count) { perror("matched UDP abi socket/bind/device"); return 2; }
    return printf("abi_ok=1 protocol=udp role=%s arm=%c path=%u ifindex=%u sockets=%u sent=0 received=0\n",
                  tx ? "tx" : "rx", argv[3][0], path, ifindex, count) < 0 ||
           fflush(stdout) ? 2 : 0;
}
int main(int argc, char **argv) {
    if (argc >= 2 && strcmp(argv[1], "abi") == 0) return abi_only(argc, argv);
    struct settings s = {0};
    if (parse_settings(argc, argv, &s)) {
        fprintf(stderr, "usage: %s tx A|B|C NONCE32 ROOT_IFINDEX ROOT_TARGET_NS INTERVAL_NS EPOCHS | rx A|B|C 5|6 NONCE32 RELAY_IFINDEX EPOCHS\n", argv[0]);
        return 2;
    }
    for (unsigned i = 0; i < s.nflow; i++) {
        if (open_flow(&s.flow[i], s.transmit)) {
            perror("matched UDP socket/bind/device");
            for (unsigned j = 0; j < i; j++) close(s.flow[j].fd);
            return 2;
        }
    }
    // TX batches receipts; RX remains line-buffered for immediate evidence.
    // Independent watchdog must bound any blocked output or filesystem I/O.
    if (setvbuf(stdout, NULL, s.transmit ? _IOFBF : _IOLBF,
                s.transmit ? 8192 : 0) ||
        printf("# ready=1 role=%s arm=%c path=%u epochs=%u ifindex=%u\n",
               s.transmit ? "tx" : "rx", s.arm, s.transmit ? 0U : s.path,
               s.epochs, s.flow[0].ifindex) < 0 || fflush(stdout)) return 2;
    int result = s.transmit ? transmit(&s) : receive(&s);
    for (unsigned i = 0; i < s.nflow; i++) close(s.flow[i].fd);
    return result;
}
#endif
