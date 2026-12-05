// Read-only packet timing feasibility probe. Linux AF_PACKET needs CAP_NET_RAW.
// It does not prove RF egress when QSDK offload hides packets.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <limits.h>
#include <linux/if_ether.h>
#include <linux/if_packet.h>
#include <net/if.h>
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define MAX_SCANNED 200000U
#define MAX_MATCHED 10000U
#define FRAME_BYTES 2048U
#define MAX_QUEUE_AGE_NS 5000000LL
struct cfg {
    const char *iface;
    unsigned ifindex, data_port, marker_port, marker_source, block;
    unsigned char src[4], dst[4], nonce[8];
};
static volatile sig_atomic_t signalled;
static void sig(int n) { signalled = n; }
static uint16_t u16(const unsigned char *p) { return (uint16_t)((p[0] << 8) | p[1]); }
static int64_t ns(struct timespec t) { return (int64_t)t.tv_sec * 1000000000LL + t.tv_nsec; }
static int uintarg(const char *s, unsigned lo, unsigned hi, unsigned *out) {
    char *end = NULL;
    errno = 0;
    unsigned long v = strtoul(s, &end, 10);
    if (errno || !*s || *end || v < lo || v > hi) return -1;
    *out = (unsigned)v;
    return 0;
}
static int noncearg(const char *s, unsigned char out[8]) {
    if (strlen(s) != 16) return -1;
    for (int i = 0; i < 8; i++) {
        unsigned value = 0;
        for (int j = 0; j < 2; j++) {
            char c = s[i * 2 + j];
            unsigned digit;
            if (c >= '0' && c <= '9') digit = (unsigned)(c - '0');
            else if (c >= 'a' && c <= 'f') digit = (unsigned)(c - 'a' + 10);
            else return -1;
            value = value * 16 + digit;
        }
        out[i] = (unsigned char)value;
    }
    return 0;
}
static int bootok(const char *want) {
    char got[80];
    FILE *f = fopen("/proc/sys/kernel/random/boot_id", "r");
    if (!f || !fgets(got, sizeof(got), f)) { if (f) fclose(f); return 0; }
    fclose(f);
    got[strcspn(got, "\r\n")] = 0;
    return strcmp(got, want) == 0;
}
// AF_PACKET SOCK_DGRAM strips Ethernet; only one exact interface and outgoing path.
// 1=data; 2=START; 3=END; 0=irrelevant.
static int classify(const struct cfg *c, const unsigned char *p, size_t n,
                    const struct sockaddr_ll *from, unsigned *srcport, unsigned *bytes) {
    if (from->sll_ifindex != (int)c->ifindex || from->sll_pkttype != PACKET_OUTGOING ||
        from->sll_protocol != htons(ETH_P_IP) ||
        n < 28 || p[0] >> 4 != 4 || p[9] != 17) return 0;
    size_t ihl = (size_t)(p[0] & 15) * 4;
    if (ihl < 20 || ihl + 8 > n || (u16(p + 6) & 0x3fff)) return 0;
    size_t total = u16(p + 2);
    if (total < ihl + 8 || total > n ||
        memcmp(p + 12, c->src, 4) || memcmp(p + 16, c->dst, 4)) return 0;
    const unsigned char *udp = p + ihl;
    size_t udplen = u16(udp + 4);
    if (udplen < 8 || udplen != total - ihl) return 0;
    unsigned source = u16(udp), dest = u16(udp + 2);
    const unsigned char *payload = udp + 8;
    int kind = 0;
    if (source == c->data_port && dest == 5201 && udplen == 1208) kind = 1;
    else if (source == c->marker_source && dest == c->marker_port && udplen == 24 &&
             memcmp(payload, "WMS4", 4) == 0 && payload[4] == 1 &&
             payload[6] == c->block && payload[7] == 0 &&
             memcmp(payload + 8, c->nonce, 8) == 0) {
        if (payload[5] == 1) kind = 2;
        if (payload[5] == 2) kind = 3;
    }
    if (kind) { *srcport = source; *bytes = (unsigned)total; }
    return kind;
}
// State 0 awaits START, state 1 accepts data, state 2 has seen END.
// Every accepted data packet must be inside the same nonce-marked interval.
static int transition(unsigned *state, unsigned *data, int kind) {
    if (kind == 2 && *state == 0) { *state = 1; return 0; }
    if (kind == 1 && *state == 1) { (*data)++; return 0; }
    if (kind == 3 && *state == 1 && *data >= 2) { *state = 2; return 0; }
    return -1;
}
int main(int argc, char **argv) {
    if (argc != 12) {
        fprintf(stderr, "usage: %s seconds boot iface ifindex src_ip dst_ip data_src_port marker_src_port marker_dst_port nonce_hex16 block_1_to_20\n", argv[0]);
        return 2;
    }
    unsigned seconds;
    struct cfg c = {.iface = argv[3]};
    if (uintarg(argv[1], 1, 60, &seconds) || !bootok(argv[2]) ||
        !*c.iface || strlen(c.iface) >= IFNAMSIZ ||
        uintarg(argv[4], 1, INT_MAX, &c.ifindex) ||
        inet_pton(AF_INET, argv[5], c.src) != 1 ||
        inet_pton(AF_INET, argv[6], c.dst) != 1 ||
        uintarg(argv[7], 1, 65535, &c.data_port) ||
        uintarg(argv[8], 1, 65535, &c.marker_source) ||
        uintarg(argv[9], 1, 65535, &c.marker_port) ||
        c.marker_port == 5201 || c.marker_source == c.data_port ||
        noncearg(argv[10], c.nonce) || uintarg(argv[11], 1, 20, &c.block) ||
        if_nametoindex(c.iface) != c.ifindex) {
        fprintf(stderr, "identity or argument mismatch\n"); return 2;
    }
    struct sigaction sa = {.sa_handler = sig}, ignore = {.sa_handler = SIG_IGN};
    sigemptyset(&sa.sa_mask); sigemptyset(&ignore.sa_mask);
    if (sigaction(SIGINT, &sa, NULL) || sigaction(SIGTERM, &sa, NULL) ||
        sigaction(SIGPIPE, &ignore, NULL)) return 2;
    // Linux's transmit tap delivers PACKET_OUTGOING through ETH_P_ALL.
    // classify() still accepts only exact outgoing IPv4 UDP on this ifindex.
    int fd = socket(AF_PACKET, SOCK_DGRAM, htons(ETH_P_ALL));
    if (fd < 0) { perror("socket"); return 2; }
    int one = 1, flags = fcntl(fd, F_GETFL, 0);
    struct sockaddr_ll bound = {.sll_family = AF_PACKET,
                                .sll_protocol = htons(ETH_P_ALL),
                                .sll_ifindex = (int)c.ifindex};
    if (setsockopt(fd, SOL_SOCKET, SO_TIMESTAMPNS, &one, sizeof(one)) ||
        bind(fd, (struct sockaddr *)&bound, sizeof(bound)) ||
        flags < 0 || fcntl(fd, F_SETFL, flags | O_NONBLOCK)) {
        perror("capture setup"); close(fd); return 2;
    }
    struct timespec now;
    if (clock_gettime(CLOCK_MONOTONIC, &now)) { close(fd); return 2; }
    int64_t deadline = ns(now) + (int64_t)seconds * 1000000000LL;
    if (setvbuf(stdout, NULL, _IOLBF, 0) ||
        puts("kind,block,ifindex,source_port,ip_bytes,kernel_utc_ns,observed_mono_ns,queue_age_ns,time_bounded") < 0 ||
        printf("# ready=1 boot=%s iface=%s ifindex=%u duration_s=%u nonce=%s\n",
               argv[2], c.iface, c.ifindex, seconds, argv[10]) < 0 ||
        fflush(stdout) || ferror(stdout)) { close(fd); return 2; }
    unsigned scanned = 0, matched = 0, data = 0, start = 0, end = 0, state = 0;
    int bad_time = 0, result = 0;
    const char *reason = "deadline";
    unsigned char packet[FRAME_BYTES];
    while (!signalled) {
        if (clock_gettime(CLOCK_MONOTONIC, &now)) { reason = "clock_error"; result = 2; break; }
        int64_t remain = deadline - ns(now);
        if (remain <= 0) break;
        if (scanned >= MAX_SCANNED || matched >= MAX_MATCHED) {
            reason = "packet_cap"; result = 3; break;
        }
        struct pollfd pfd = {.fd = fd, .events = POLLIN};
        int wait = (int)((remain + 999999LL) / 1000000LL);
        if (wait > 1000) wait = 1000;
        int nready = poll(&pfd, 1, wait);
        if (nready < 0) { if (errno == EINTR) continue; reason = "poll_error"; result = 2; break; }
        if (!nready) continue;
        if (pfd.revents & (POLLERR | POLLHUP | POLLNVAL)) {
            reason = "socket_error"; result = 2; break;
        }
        struct sockaddr_ll from = {0};
        char control[CMSG_SPACE(sizeof(struct timespec))];
        struct iovec iov = {.iov_base = packet, .iov_len = sizeof(packet)};
        struct msghdr msg = {.msg_name = &from, .msg_namelen = sizeof(from),
                             .msg_iov = &iov, .msg_iovlen = 1,
                             .msg_control = control, .msg_controllen = sizeof(control)};
        ssize_t size = recvmsg(fd, &msg, MSG_DONTWAIT);
        struct timespec mono, real;
        if (clock_gettime(CLOCK_MONOTONIC, &mono) || clock_gettime(CLOCK_REALTIME, &real)) {
            reason = "clock_error"; result = 2; break;
        }
        if (size < 0) {
            if (errno == EAGAIN || errno == EINTR) continue;
            reason = "recv_error"; result = 2; break;
        }
        scanned++;
        if ((msg.msg_flags & (MSG_TRUNC | MSG_CTRUNC)) ||
            msg.msg_namelen < sizeof(from)) {
            reason = "packet_truncated"; result = 3; break;
        }
#ifdef V4_VM_DIAG
        // VM diagnosis only: bounded header metadata, never packet payload.
        if (scanned <= 8) {
            size_t ihl = size > 0 ? (size_t)(packet[0] & 15) * 4 : 0;
            unsigned sport = 0, dport = 0, udplen = 0;
            if (size >= 28 && ihl >= 20 && ihl + 8 <= (size_t)size) {
                sport = u16(packet + ihl);
                dport = u16(packet + ihl + 2);
                udplen = u16(packet + ihl + 4);
            }
            if (printf("# observed ifindex=%d pkttype=%u protocol=%u n=%zd version=%u ipproto=%u src=%u.%u.%u.%u dst=%u.%u.%u.%u frag=%u total=%u sport=%u dport=%u udplen=%u\n",
                       from.sll_ifindex, (unsigned)from.sll_pkttype,
                       (unsigned)ntohs(from.sll_protocol), size,
                       size > 0 ? (unsigned)(packet[0] >> 4) : 0U,
                       size > 9 ? (unsigned)packet[9] : 0U,
                       size > 19 ? (unsigned)packet[12] : 0U, size > 19 ? (unsigned)packet[13] : 0U,
                       size > 19 ? (unsigned)packet[14] : 0U, size > 19 ? (unsigned)packet[15] : 0U,
                       size > 19 ? (unsigned)packet[16] : 0U, size > 19 ? (unsigned)packet[17] : 0U,
                       size > 19 ? (unsigned)packet[18] : 0U, size > 19 ? (unsigned)packet[19] : 0U,
                       size > 7 ? (unsigned)u16(packet + 6) : 0U,
                       size > 3 ? (unsigned)u16(packet + 2) : 0U, sport, dport, udplen) < 0 ||
                fflush(stdout) || ferror(stdout)) {
                reason = "output_error"; result = 2; break;
            }
        }
#endif
        unsigned source_port = 0, ip_bytes = 0;
        int kind = classify(&c, packet, (size_t)size, &from, &source_port, &ip_bytes);
        if (!kind) continue;
        struct timespec kernel = {0};
        int have_kernel = 0;
        for (struct cmsghdr *h = CMSG_FIRSTHDR(&msg); h; h = CMSG_NXTHDR(&msg, h))
            if (h->cmsg_level == SOL_SOCKET && h->cmsg_type == SCM_TIMESTAMPNS &&
                h->cmsg_len >= CMSG_LEN(sizeof(kernel))) {
                memcpy(&kernel, CMSG_DATA(h), sizeof(kernel)); have_kernel = 1;
            }
        if (!have_kernel) { reason = "kernel_timestamp_missing"; result = 3; break; }
        int64_t age = ns(real) - ns(kernel);
        int bounded = age >= 0 && age <= MAX_QUEUE_AGE_NS;
        if (!bounded) bad_time = 1;
        const char *name = kind == 1 ? "data" : kind == 2 ? "start" : "end";
        if (printf("%s,%u,%u,%u,%u,%" PRId64 ",%" PRId64 ",%" PRId64 ",%d\n",
                   name, c.block, c.ifindex, source_port, ip_bytes,
                   ns(kernel), ns(mono), age, bounded) < 0 ||
            fflush(stdout) || ferror(stdout)) { reason = "output_error"; result = 2; break; }
        matched++;
        if (transition(&state, &data, kind)) {
            reason = "sequence_invalid"; result = 3; break;
        }
        if (kind == 2) start++;
        if (kind == 3) end++;
    }
    if (signalled) { reason = "signal"; result = 128 + signalled; }
    if (!result && (state != 2 || start != 1 || end != 1 || data < 2 || bad_time)) {
        reason = "incomplete_evidence"; result = 3;
    }
    if (printf("# summary reason=%s scanned=%u matched=%u data=%u start=%u end=%u invalid_timing=%d\n",
               reason, scanned, matched, data, start, end, bad_time) < 0 ||
        fflush(stdout) || ferror(stdout)) result = 2;
    close(fd);
    return result;
}
