// Bounded, read-only T2 root ingress observer. Linux AF_PACKET requires CAP_NET_RAW.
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
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define MAX_SECONDS 60U
#define MAX_SCANNED 200000U
#define MAX_MATCHED 1200U
#define FRAME_BYTES 4096U
#define UDP_PAYLOAD_BYTES 1200U
#define DEST_PORT 52151U
#define CAP_COUNT 4U

struct capture {
    const char *name;
    int fd;
    unsigned ifindex;
    unsigned matched;
};

static volatile sig_atomic_t stop_signal;

static void on_signal(int signum) { stop_signal = signum; }

static uint16_t be16(const unsigned char *p) {
    return (uint16_t)((uint16_t)p[0] << 8 | p[1]);
}

static uint64_t be64(const unsigned char *p) {
    uint64_t value = 0;
    for (unsigned i = 0; i < 8; i++) value = (value << 8) | p[i];
    return value;
}

static int64_t ns(const struct timespec *time) {
    return (int64_t)time->tv_sec * 1000000000LL + time->tv_nsec;
}

static int open_capture(struct capture *cap) {
    unsigned ifindex = if_nametoindex(cap->name);
    if (!ifindex || ifindex != cap->ifindex) { errno = ENODEV; return -1; }
    int fd = socket(AF_PACKET, SOCK_DGRAM, htons(ETH_P_IP));
    if (fd < 0) return -1;
    struct sockaddr_ll addr = {0};
    addr.sll_family = AF_PACKET;
    addr.sll_protocol = htons(ETH_P_IP);
    addr.sll_ifindex = (int)ifindex;
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags < 0 || bind(fd, (const struct sockaddr *)&addr, sizeof(addr)) < 0 ||
        fcntl(fd, F_SETFL, flags | O_NONBLOCK) < 0) {
        int saved = errno;
        close(fd);
        errno = saved;
        return -1;
    }
    cap->fd = fd;
    return 0;
}

// SOCK_DGRAM packet sockets deliver the IPv4 header without a link-layer header.
static int log_if_match(const struct capture *cap, const unsigned char *p, size_t n,
                        const struct sockaddr_ll *from) {
    if (from->sll_ifindex != (int)cap->ifindex) return 0;
    if (strcmp(cap->name, "eth0") == 0) {
        if (from->sll_pkttype != PACKET_OUTGOING) return 0;
    } else if (from->sll_pkttype == PACKET_OUTGOING) {
        return 0;
    }
    if (n < 20 || p[0] >> 4 != 4) return 0;
    size_t ihl = (size_t)(p[0] & 15) * 4;
    if (ihl < 20 || ihl + 8 + UDP_PAYLOAD_BYTES > n || p[9] != 17) return 0;
    size_t ip_length = be16(p + 2);
    if (ip_length < ihl + 8 + UDP_PAYLOAD_BYTES || ip_length > n) return 0;
    if ((be16(p + 6) & 0x3fff) != 0) return 0; // no fragmented UDP
    static const unsigned char dest[4] = {198, 18, 0, 1};
    if (memcmp(p + 16, dest, sizeof(dest)) != 0) return 0;
    const unsigned char *udp = p + ihl;
    if (be16(udp + 2) != DEST_PORT || be16(udp + 4) != 8 + UDP_PAYLOAD_BYTES) return 0;
    if (ihl + be16(udp + 4) > ip_length) return 0;
    const unsigned char *payload = udp + 8;
    if (memcmp(payload, "WMR1", 4) != 0 || payload[4] != 1) return 0;

    struct timespec mono, utc;
    if (clock_gettime(CLOCK_MONOTONIC, &mono) != 0 ||
        clock_gettime(CLOCK_REALTIME, &utc) != 0) return -1;
    char source[INET_ADDRSTRLEN];
    if (!inet_ntop(AF_INET, p + 12, source, sizeof(source))) return -1;
    if (printf("%s,%u,%u,%" PRId64 ",%" PRId64 ",%s,%u,%u,%016" PRIx64 ",%" PRIu64
               ",%" PRIu64 ",%" PRIu64 ",%zu\n",
               cap->name, cap->ifindex, (unsigned)from->sll_pkttype,
               ns(&utc), ns(&mono), source, (unsigned)be16(udp),
               (unsigned)p[8], be64(payload + 8), be64(payload + 16),
               be64(payload + 24), be64(payload + 32), ip_length) < 0 ||
        fflush(stdout) != 0) return -1;
    return 1;
}

int main(int argc, char **argv) {
    if (argc != 7) {
        fprintf(stderr, "usage: %s duration_seconds:1..60 expected_boot_id wmbh0_ifindex wmbh1_ifindex br_lan_ifindex eth0_ifindex\n", argv[0]);
        return 2;
    }
    char *end = NULL;
    errno = 0;
    unsigned long parsed = strtoul(argv[1], &end, 10);
    if (errno || !argv[1][0] || *end || parsed < 1 || parsed > MAX_SECONDS) {
        fprintf(stderr, "invalid duration (1..60 seconds)\n");
        return 2;
    }
    unsigned duration = (unsigned)parsed;
    char boot_id[80];
    FILE *boot_file = fopen("/proc/sys/kernel/random/boot_id", "r");
    if (!boot_file || !fgets(boot_id, sizeof(boot_id), boot_file)) {
        fprintf(stderr, "cannot read boot ID\n");
        if (boot_file) fclose(boot_file);
        return 2;
    }
    fclose(boot_file);
    boot_id[strcspn(boot_id, "\r\n")] = 0;
    if (strcmp(boot_id, argv[2]) != 0) {
        fprintf(stderr, "boot ID mismatch\n");
        return 2;
    }

    struct sigaction action = {.sa_handler = on_signal};
    sigemptyset(&action.sa_mask);
    struct sigaction ignore_pipe = {.sa_handler = SIG_IGN};
    sigemptyset(&ignore_pipe.sa_mask);
    if (sigaction(SIGINT, &action, NULL) || sigaction(SIGTERM, &action, NULL) ||
        sigaction(SIGPIPE, &ignore_pipe, NULL)) {
        perror("sigaction");
        return 2;
    }
    struct capture caps[] = {{.name = "wmbh0", .fd = -1},
                             {.name = "wmbh1", .fd = -1},
                             {.name = "br-lan", .fd = -1},
                             {.name = "eth0", .fd = -1}};
    for (size_t i = 0; i < CAP_COUNT; i++) {
        end = NULL;
        errno = 0;
        unsigned long index = strtoul(argv[i + 3], &end, 10);
        if (errno || !argv[i + 3][0] || *end || index == 0 || index > INT_MAX) {
            fprintf(stderr, "invalid ifindex for %s\n", caps[i].name);
            return 2;
        }
        caps[i].ifindex = (unsigned)index;
    }
    struct pollfd fds[CAP_COUNT];
    for (size_t i = 0; i < CAP_COUNT; i++) {
        if (open_capture(&caps[i]) != 0) {
            fprintf(stderr, "open %s: %s\n", caps[i].name, strerror(errno));
            for (size_t j = 0; j < i; j++) close(caps[j].fd);
            return 2;
        }
        fds[i].fd = caps[i].fd;
        fds[i].events = POLLIN;
        fds[i].revents = 0;
    }
    struct timespec now;
    if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
        perror("clock_gettime");
        for (size_t i = 0; i < CAP_COUNT; i++) close(caps[i].fd);
        return 2;
    }
    int64_t deadline = ns(&now) + (int64_t)duration * 1000000000LL;
    if (setvbuf(stdout, NULL, _IOLBF, 0) != 0 ||
        puts("interface,ifindex,packet_type,receive_utc_ns,receive_mono_ns,source,source_port,ttl,nonce,seq,sender_mono_ns,sender_utc_ns,ip_bytes") < 0 ||
        printf("# ready=1 boot_id=%s duration_s=%u wmbh0_ifindex=%u wmbh1_ifindex=%u br_lan_ifindex=%u eth0_ifindex=%u\n",
               boot_id, duration, caps[0].ifindex, caps[1].ifindex,
               caps[2].ifindex, caps[3].ifindex) < 0 ||
        fflush(stdout) != 0 || ferror(stdout)) {
        fprintf(stderr, "capture output initialization failed\n");
        for (size_t i = 0; i < CAP_COUNT; i++) close(caps[i].fd);
        return 2;
    }
    unsigned scanned = 0, matched = 0;
    const char *reason = "deadline";
    int result = 0;
    unsigned char packet[FRAME_BYTES];
    for (;;) {
        if (stop_signal) { reason = "signal"; result = 128 + stop_signal; break; }
        if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
            reason = "clock_error"; result = 2; break;
        }
        int64_t remaining = deadline - ns(&now);
        if (remaining <= 0) break;
        if (scanned >= MAX_SCANNED || matched >= MAX_MATCHED) {
            reason = "packet_cap"; result = 3; break;
        }
        int wait_ms = (int)((remaining + 999999LL) / 1000000LL);
        if (wait_ms > 1000) wait_ms = 1000;
        int ready = poll(fds, CAP_COUNT, wait_ms);
        if (ready < 0) {
            if (errno == EINTR) continue;
            reason = "poll_error"; result = 2; break;
        }
        if (ready == 0) continue;
        for (size_t i = 0; i < CAP_COUNT; i++) {
            if (fds[i].revents & (POLLERR | POLLHUP | POLLNVAL)) {
                reason = "socket_error"; result = 2; goto done;
            }
            if (!(fds[i].revents & POLLIN)) continue;
            if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) {
                reason = "clock_error"; result = 2; goto done;
            }
            if (ns(&now) >= deadline) goto done;
            struct sockaddr_ll from = {0};
            socklen_t from_len = sizeof(from);
            ssize_t n = recvfrom(caps[i].fd, packet, sizeof(packet), MSG_TRUNC,
                                 (struct sockaddr *)&from, &from_len);
            if (n < 0) {
                if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) continue;
                reason = "recv_error"; result = 2; goto done;
            }
            scanned++;
            if ((size_t)n > sizeof(packet) || from_len < sizeof(from)) {
                reason = "truncated_or_invalid_frame"; result = 3; goto done;
            }
            int hit = log_if_match(&caps[i], packet, (size_t)n, &from);
            if (hit < 0) { reason = "log_error"; result = 2; goto done; }
            if (hit > 0) { matched++; caps[i].matched++; }
        }
    }
done:
    for (size_t i = 0; i < CAP_COUNT; i++) close(caps[i].fd);
    if (fflush(stdout) != 0 || ferror(stdout)) {
        reason = "output_error";
        result = 2;
    }
    if (caps[3].matched && result == 0) result = 4; // root WAN sighting needs investigation
    fprintf(stderr, "capture_summary reason=%s scanned=%u matched=%u wmbh0=%u wmbh1=%u br_lan=%u eth0=%u exit=%d\n",
            reason, scanned, matched, caps[0].matched, caps[1].matched,
            caps[2].matched, caps[3].matched, result);
    return result;
}
