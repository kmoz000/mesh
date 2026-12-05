// Bounded, header-only UDP endpoint observer for relay .51 eth5.
// Linux AF_PACKET requires CAP_NET_RAW. This program sends no packets and
// requests neither promiscuous mode nor interface/offload changes.
#define _POSIX_C_SOURCE 200809L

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
#include <sys/resource.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define DURATION_SECONDS 20
#define HEADER_BYTES 68
#define MAX_SCANNED_PACKETS 50000U
#define MAX_SCANNED_BYTES (32U * 1024U * 1024U)
#define MAX_MATCHED_PACKETS 1000U

static volatile sig_atomic_t stopped;

static void stop_on_signal(int signum) { stopped = signum; }

static uint16_t u16be(const unsigned char *p) {
    return (uint16_t)(((uint16_t)p[0] << 8) | p[1]);
}

static int64_t nanoseconds(const struct timespec *ts) {
    return (int64_t)ts->tv_sec * 1000000000LL + ts->tv_nsec;
}

static int read_boot_id(char *out, size_t size) {
    FILE *file = fopen("/proc/sys/kernel/random/boot_id", "r");
    if (!file) return -1;
    int ok = fgets(out, (int)size, file) != NULL;
    int close_ok = fclose(file) == 0;
    if (!ok || !close_ok) return -1;
    out[strcspn(out, "\r\n")] = 0;
    return 0;
}

struct endpoint {
    unsigned ifindex;
    unsigned char local[4];
    unsigned char remote[4];
    uint16_t remote_port;
    uint16_t local_port; // learned from the first matching egress datagram
};

// SOCK_DGRAM supplies the IP header without Ethernet. The receive loop peeks
// at 20 bytes, then copies only the declared IPv4 header and UDP header;
// MSG_TRUNC returns the full wire length without copying payload.
static int match_udp(const unsigned char *p, size_t copied, size_t wire_bytes,
                     const struct sockaddr_ll *from, struct endpoint *ep,
                     const char **direction, uint16_t *source_port,
                     uint16_t *destination_port, size_t *ip_bytes) {
    if (from->sll_ifindex != (int)ep->ifindex) return 0;
    if (from->sll_protocol != htons(ETH_P_IP)) return 0;
    int outbound = from->sll_pkttype == PACKET_OUTGOING;
    if (!outbound && from->sll_pkttype != PACKET_HOST) return 0;
    if (copied < 20 || p[0] >> 4 != 4 || p[9] != 17) return 0;
    size_t ihl = (size_t)(p[0] & 15) * 4;
    if (ihl < 20 || copied < ihl + 8) return 0;
    size_t length = u16be(p + 2);
    if (length < ihl + 8 || length > wire_bytes) return 0;
    if (u16be(p + 6) & 0x3fff) return 0; // fragmented UDP is not attributable
    const unsigned char *udp = p + ihl;
    uint16_t udp_bytes = u16be(udp + 4);
    if (udp_bytes < 8 || udp_bytes != length - ihl) return 0;
    uint16_t src = u16be(udp), dst = u16be(udp + 2);
    if (outbound) {
        if (memcmp(p + 12, ep->local, 4) || memcmp(p + 16, ep->remote, 4) ||
            dst != ep->remote_port || src == 0) return 0;
        if (ep->local_port && src != ep->local_port) return 0;
        ep->local_port = src;
        *direction = "egress";
    } else {
        if (!ep->local_port || memcmp(p + 12, ep->remote, 4) ||
            memcmp(p + 16, ep->local, 4) || src != ep->remote_port ||
            dst != ep->local_port) return 0;
        *direction = "ingress";
    }
    *source_port = src;
    *destination_port = dst;
    *ip_bytes = length;
    return 1;
}

int main(int argc, char **argv) {
    if (argc != 6) {
        fprintf(stderr, "usage: %s expected_boot_id eth5_ifindex local_ipv4 endpoint_ipv4 endpoint_udp_port\n", argv[0]);
        return 2;
    }
    char boot_id[80];
    if (read_boot_id(boot_id, sizeof(boot_id)) || strcmp(boot_id, argv[1])) {
        fprintf(stderr, "boot ID read failed or mismatched\n");
        return 2;
    }
    char *end = NULL;
    errno = 0;
    unsigned long index = strtoul(argv[2], &end, 10);
    if (errno || !argv[2][0] || *end || !index || index > INT_MAX ||
        if_nametoindex("eth5") != index) {
        fprintf(stderr, "eth5 ifindex mismatch\n");
        return 2;
    }
    struct endpoint ep = {.ifindex = (unsigned)index};
    if (inet_pton(AF_INET, argv[3], ep.local) != 1 ||
        inet_pton(AF_INET, argv[4], ep.remote) != 1 ||
        !memcmp(ep.local, ep.remote, 4)) {
        fprintf(stderr, "invalid local or endpoint IPv4 address\n");
        return 2;
    }
    end = NULL;
    errno = 0;
    unsigned long port = strtoul(argv[5], &end, 10);
    if (errno || !argv[5][0] || *end || !port || port > UINT16_MAX) {
        fprintf(stderr, "invalid endpoint UDP port\n");
        return 2;
    }
    ep.remote_port = (uint16_t)port;

    struct sigaction action = {.sa_handler = stop_on_signal};
    sigemptyset(&action.sa_mask);
    struct sigaction ignore_pipe = {.sa_handler = SIG_IGN};
    sigemptyset(&ignore_pipe.sa_mask);
    if (sigaction(SIGINT, &action, NULL) || sigaction(SIGTERM, &action, NULL) ||
        sigaction(SIGPIPE, &ignore_pipe, NULL)) {
        perror("sigaction");
        return 2;
    }
    // Some drivers do not reflect local egress to an ETH_P_IP packet socket.
    // ETH_P_ALL receives both directions; match_udp rejects non-IPv4 frames.
    int fd = socket(AF_PACKET, SOCK_DGRAM, htons(ETH_P_ALL));
    if (fd < 0) { perror("socket"); return 2; }
    struct sockaddr_ll addr = {.sll_family = AF_PACKET,
                               .sll_protocol = htons(ETH_P_ALL),
                               .sll_ifindex = (int)ep.ifindex};
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags < 0 || bind(fd, (const struct sockaddr *)&addr, sizeof(addr)) < 0 ||
        fcntl(fd, F_SETFL, flags | O_NONBLOCK) < 0) {
        perror("bind/nonblock");
        close(fd);
        return 2;
    }
    struct timespec now;
    if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
        perror("clock_gettime"); close(fd); return 2;
    }
    const int64_t start_ns = nanoseconds(&now);
    const int64_t deadline = nanoseconds(&now) +
                             (int64_t)DURATION_SECONDS * 1000000000LL;
    if (setvbuf(stdout, NULL, _IOLBF, 0) ||
        puts("receive_utc_ns,receive_mono_ns,direction,ifindex,source,source_port,destination,destination_port,ip_bytes") < 0 ||
        printf("# ready=1 boot_id=%s duration_s=%u eth5_ifindex=%u local=%s endpoint=%s endpoint_port=%u\n",
               boot_id, DURATION_SECONDS, ep.ifindex, argv[3], argv[4],
               ep.remote_port) < 0 || fflush(stdout) || ferror(stdout)) {
        fprintf(stderr, "output initialization failed\n");
        close(fd); return 2;
    }

    unsigned scanned = 0, matched = 0, ingress = 0, egress = 0;
    size_t scanned_bytes = 0;
    const char *reason = "deadline";
    int result = 0;
    unsigned char header[HEADER_BYTES];
    struct pollfd pfd = {.fd = fd, .events = POLLIN};
    for (;;) {
        if (stopped) { reason = "signal"; result = 128 + stopped; break; }
        if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
            reason = "clock_error"; result = 2; break;
        }
        int64_t remaining = deadline - nanoseconds(&now);
        if (remaining <= 0) break;
        if (scanned >= MAX_SCANNED_PACKETS || scanned_bytes >= MAX_SCANNED_BYTES ||
            matched >= MAX_MATCHED_PACKETS) {
            reason = "capture_cap"; result = 3; break;
        }
        int wait_ms = (int)((remaining + 999999LL) / 1000000LL);
        if (wait_ms > 1000) wait_ms = 1000;
        int ready = poll(&pfd, 1, wait_ms);
        if (ready < 0) {
            if (errno == EINTR) continue;
            reason = "poll_error"; result = 2; break;
        }
        if (!ready) continue;
        if (pfd.revents & (POLLERR | POLLHUP | POLLNVAL)) {
            reason = "socket_error"; result = 2; break;
        }
        if (!(pfd.revents & POLLIN)) continue;
        if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
            reason = "clock_error"; result = 2; break;
        }
        if (nanoseconds(&now) >= deadline) break;
        unsigned char peek[20];
        struct sockaddr_ll from = {0};
        socklen_t from_len = sizeof(from);
        ssize_t peeked = recvfrom(fd, peek, sizeof(peek), MSG_PEEK,
                                  (struct sockaddr *)&from, &from_len);
        if (peeked < 0) {
            if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) continue;
            reason = "peek_error"; result = 2; break;
        }
        size_t wanted = sizeof(peek);
        if (peeked == (ssize_t)sizeof(peek) && peek[0] >> 4 == 4) {
            size_t ihl = (size_t)(peek[0] & 15) * 4;
            if (ihl >= 20 && ihl <= 60) wanted = ihl + 8;
        }
        from_len = sizeof(from);
        ssize_t wire_bytes = recvfrom(fd, header, wanted, MSG_TRUNC,
                                      (struct sockaddr *)&from, &from_len);
        if (wire_bytes < 0) {
            if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) continue;
            reason = "recv_error"; result = 2; break;
        }
        if (from_len < sizeof(from) || (size_t)wire_bytes > MAX_SCANNED_BYTES - scanned_bytes) {
            reason = "capture_cap"; result = 3; break;
        }
        scanned++;
        scanned_bytes += (size_t)wire_bytes;
        const char *direction = NULL;
        uint16_t source_port = 0, destination_port = 0;
        size_t ip_bytes = 0;
        size_t copied = (size_t)wire_bytes < wanted ?
                        (size_t)wire_bytes : wanted;
        if (!match_udp(header, copied, (size_t)wire_bytes, &from, &ep,
                       &direction, &source_port, &destination_port, &ip_bytes))
            continue;
        struct timespec utc;
        if (clock_gettime(CLOCK_REALTIME, &utc) != 0) {
            reason = "clock_error"; result = 2; break;
        }
        const char *source = strcmp(direction, "egress") == 0 ? argv[3] : argv[4];
        const char *destination = strcmp(direction, "egress") == 0 ? argv[4] : argv[3];
        if (printf("%" PRId64 ",%" PRId64 ",%s,%u,%s,%u,%s,%u,%zu\n",
                   nanoseconds(&utc), nanoseconds(&now), direction, ep.ifindex,
                   source, source_port, destination, destination_port, ip_bytes) < 0 ||
            fflush(stdout) || ferror(stdout)) {
            reason = "output_error"; result = 2; break;
        }
        matched++;
        if (strcmp(direction, "egress") == 0) egress++; else ingress++;
    }
    close(fd);
    if (fflush(stdout) || ferror(stdout)) { reason = "output_error"; result = 2; }
    struct rusage usage;
    int64_t elapsed_ms = -1, cpu_user_us = -1, cpu_sys_us = -1;
    if (clock_gettime(CLOCK_MONOTONIC, &now) == 0)
        elapsed_ms = (nanoseconds(&now) - start_ns) / 1000000LL;
    if (getrusage(RUSAGE_SELF, &usage) == 0) {
        cpu_user_us = (int64_t)usage.ru_utime.tv_sec * 1000000LL +
                      usage.ru_utime.tv_usec;
        cpu_sys_us = (int64_t)usage.ru_stime.tv_sec * 1000000LL +
                     usage.ru_stime.tv_usec;
    }
    if (elapsed_ms < 0 || cpu_user_us < 0 || cpu_sys_us < 0) {
        reason = "accounting_error";
        result = 2;
    }
    fprintf(stderr, "capture_summary reason=%s scanned=%u scanned_bytes=%zu matched=%u egress=%u ingress=%u local_port=%u exit=%d elapsed_ms=%" PRId64 " cpu_user_us=%" PRId64 " cpu_sys_us=%" PRId64 "\n",
            reason, scanned, scanned_bytes, matched, egress, ingress,
            ep.local_port, result, elapsed_ms, cpu_user_us, cpu_sys_us);
    return result;
}
