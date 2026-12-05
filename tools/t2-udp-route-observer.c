// Low-rate, one-way route observer for relay .51. This sends UDP payload only.
// It never changes routes, firewall rules, interfaces, radios, or services.
#define _POSIX_C_SOURCE 200809L

#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <netinet/in.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

#define DEST_IP "198.18.0.1"
#define DEST_PORT 52151
#define PAYLOAD_BYTES 1200
#define MAX_DURATION_S 60
#define MIN_RATE_HZ 5
#define MAX_RATE_HZ 10

static uint64_t ns(const struct timespec *ts) {
    return (uint64_t)ts->tv_sec * 1000000000ULL + (uint64_t)ts->tv_nsec;
}

static void put_u64_be(unsigned char *out, uint64_t value) {
    for (int i = 7; i >= 0; --i) {
        out[i] = (unsigned char)value;
        value >>= 8;
    }
}

static int random_nonce(uint64_t *nonce) {
    int fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return -1;
    ssize_t got = read(fd, nonce, sizeof(*nonce));
    int saved = errno;
    close(fd);
    errno = saved;
    return got == (ssize_t)sizeof(*nonce) ? 0 : -1;
}

static int parse_limit(const char *text, unsigned min, unsigned max, unsigned *value) {
    char *end = NULL;
    errno = 0;
    unsigned long parsed = strtoul(text, &end, 10);
    if (errno != 0 || text == end || *end != '\0' || parsed < min || parsed > max) return -1;
    *value = (unsigned)parsed;
    return 0;
}

static int clock_pair(struct timespec *mono, struct timespec *utc) {
    return clock_gettime(CLOCK_MONOTONIC, mono) == 0 &&
           clock_gettime(CLOCK_REALTIME, utc) == 0 ? 0 : -1;
}

static void utc_text(const struct timespec *utc, char out[40]) {
    struct tm tm;
    if (gmtime_r(&utc->tv_sec, &tm) == NULL) {
        strcpy(out, "unknown");
        return;
    }
    size_t n = strftime(out, 25, "%Y-%m-%dT%H:%M:%S", &tm);
    if (n == 0) {
        strcpy(out, "unknown");
        return;
    }
    snprintf(out + n, 40 - n, ".%09ldZ", utc->tv_nsec);
}

static void log_row(uint64_t nonce, unsigned seq, const struct timespec *mono,
                    const struct timespec *utc, const char *source,
                    unsigned source_port, const char *result, int error_number) {
    char at[40];
    utc_text(utc, at);
    printf("%016" PRIx64 ",%u,%s,%" PRIu64 ",%s,%u,%s,%u,%d\n",
           nonce, seq, at, ns(mono), source, source_port,
           result, strcmp(result, "sent") == 0 ? (unsigned)PAYLOAD_BYTES : 0U, error_number);
    fflush(stdout);
}

static int sleep_until(uint64_t deadline_ns) {
    struct timespec target = {
        .tv_sec = (time_t)(deadline_ns / 1000000000ULL),
        .tv_nsec = (long)(deadline_ns % 1000000000ULL),
    };
    int rc;
    do {
        rc = clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &target, NULL);
    } while (rc == EINTR);
    if (rc != 0) errno = rc;
    return rc == 0 ? 0 : -1;
}

int main(int argc, char **argv) {
    unsigned duration_s = 30, rate_hz = 5;
    if (argc > 3 || (argc > 1 && parse_limit(argv[1], 1, MAX_DURATION_S, &duration_s) != 0) ||
        (argc > 2 && parse_limit(argv[2], MIN_RATE_HZ, MAX_RATE_HZ, &rate_hz) != 0)) {
        fprintf(stderr, "usage: %s [duration_seconds:1-60 [packets_per_second:5-10]]\n", argv[0]);
        return 64;
    }
    struct sockaddr_in dst = {.sin_family = AF_INET, .sin_port = htons(DEST_PORT)};
    if (inet_pton(AF_INET, DEST_IP, &dst.sin_addr) != 1) return 70;
    uint64_t nonce;
    if (random_nonce(&nonce) != 0) {
        perror("random nonce");
        return 70;
    }
    struct timespec start, utc;
    if (clock_pair(&start, &utc) != 0) {
        perror("clock");
        return 70;
    }
    const uint64_t period_ns = 1000000000ULL / rate_hz;
    const uint64_t end_ns = ns(&start) + (uint64_t)duration_s * 1000000000ULL;
    uint64_t last_attempt_ns = 0;
    unsigned sent = 0, failed = 0, rejected = 0, skipped = 0;
    int fatal = 0;
    printf("# observer=1 destination=%s:%u payload_bytes=%d duration_s=%u rate_hz=%u nonce=%016" PRIx64 "\n",
           DEST_IP, (unsigned)DEST_PORT, PAYLOAD_BYTES, duration_s, rate_hz, nonce);
    puts("nonce,seq,attempt_utc,attempt_mono_ns,source,source_port,result,payload_bytes,errno");
    fflush(stdout);

    for (unsigned seq = 0; seq < duration_s * rate_hz; ++seq) {
        uint64_t slot_ns = ns(&start) + (uint64_t)seq * period_ns;
        struct timespec mono;
        if (clock_gettime(CLOCK_MONOTONIC, &mono) != 0) {
            fatal = 1;
            break;
        }
        uint64_t now_ns = ns(&mono);
        if (now_ns >= end_ns) break;
        if (now_ns >= slot_ns + period_ns) {
            if (clock_pair(&mono, &utc) != 0) {
                fatal = 1;
                break;
            }
            log_row(nonce, seq, &mono, &utc, "-", 0, "skipped_late", 0);
            skipped++;
            continue;
        }
        uint64_t due_ns = slot_ns;
        if (last_attempt_ns != 0 && due_ns < last_attempt_ns + period_ns)
            due_ns = last_attempt_ns + period_ns;
        if (due_ns >= end_ns) break;
        if (sleep_until(due_ns) != 0 || clock_pair(&mono, &utc) != 0) {
            perror("pacing clock");
            fatal = 1;
            break;
        }
        last_attempt_ns = ns(&mono);
        int fd = socket(AF_INET, SOCK_DGRAM, 0);
        if (fd < 0) {
            log_row(nonce, seq, &mono, &utc, "-", 0, "socket_error", errno);
            failed++;
            continue;
        }
        int flags = fcntl(fd, F_GETFL, 0);
        struct timeval timeout = {.tv_sec = 0, .tv_usec = 200000};
        int ttl = 1; // Direct root delivery is allowed; forwarding beyond it is not.
        if (flags < 0 || fcntl(fd, F_SETFL, flags | O_NONBLOCK) != 0 ||
            setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, sizeof(timeout)) != 0 ||
            setsockopt(fd, IPPROTO_IP, IP_TTL, &ttl, sizeof(ttl)) != 0) {
            int saved = errno;
            close(fd);
            log_row(nonce, seq, &mono, &utc, "-", 0, "socket_setup_error", saved);
            failed++;
            continue;
        }
        if (connect(fd, (const struct sockaddr *)&dst, sizeof(dst)) != 0) {
            int saved = errno;
            close(fd);
            log_row(nonce, seq, &mono, &utc, "-", 0, "connect_error", saved);
            failed++;
            continue;
        }
        struct sockaddr_in src = {0};
        socklen_t src_len = sizeof(src);
        char source[INET_ADDRSTRLEN] = "-";
        int source_error = 0;
        if (getsockname(fd, (struct sockaddr *)&src, &src_len) != 0)
            source_error = errno;
        else if (src_len != sizeof(src) || src.sin_family != AF_INET)
            source_error = EPROTO;
        else {
            errno = 0;
            if (inet_ntop(AF_INET, &src.sin_addr, source, sizeof(source)) == NULL)
                source_error = errno != 0 ? errno : EINVAL;
        }
        if (source_error != 0) {
            close(fd);
            log_row(nonce, seq, &mono, &utc, "-", 0, "source_error", source_error);
            failed++;
            continue;
        }
        unsigned source_port = ntohs(src.sin_port);
        if (strcmp(source, "10.98.99.2") != 0 && strcmp(source, "10.99.99.2") != 0) {
            close(fd);
            log_row(nonce, seq, &mono, &utc, source, source_port, "source_rejected", 0);
            rejected++;
            continue;
        }
        struct timespec prior_mono = mono, prior_utc = utc;
        if (clock_pair(&mono, &utc) != 0) {
            close(fd);
            log_row(nonce, seq, &prior_mono, &prior_utc, source, source_port, "clock_error", errno);
            failed++;
            continue;
        }
        if (ns(&mono) >= end_ns) {
            close(fd);
            log_row(nonce, seq, &mono, &utc, source, source_port, "skipped_deadline", 0);
            skipped++;
            continue;
        }
        last_attempt_ns = ns(&mono);
        // First 40 bytes: magic, version, reserved, run nonce, sequence,
        // monotonic nanoseconds, UTC nanoseconds. Integers are big-endian.
        unsigned char payload[PAYLOAD_BYTES] = {0};
        memcpy(payload, "WMR1", 4);
        payload[4] = 1;
        put_u64_be(payload + 8, nonce);
        put_u64_be(payload + 16, seq);
        put_u64_be(payload + 24, ns(&mono));
        put_u64_be(payload + 32, ns(&utc));
        ssize_t written = send(fd, payload, sizeof(payload), 0);
        int saved = written < 0 ? errno : (written == (ssize_t)sizeof(payload) ? 0 : EIO);
        close(fd);
        if (written != (ssize_t)sizeof(payload)) {
            log_row(nonce, seq, &mono, &utc, source, source_port, "send_error", saved);
            failed++;
        } else {
            log_row(nonce, seq, &mono, &utc, source, source_port, "sent", 0);
            sent++;
        }
    }
    unsigned expected = duration_s * rate_hz;
    unsigned omitted = expected - sent - failed - rejected - skipped;
    fprintf(stderr, "observer_summary nonce=%016" PRIx64 " sent=%u failed=%u rejected=%u skipped=%u omitted=%u fatal=%d\n",
            nonce, sent, failed, rejected, skipped, omitted, fatal);
    return fatal ? 70 : (failed || rejected || skipped || omitted ? 2 : 0);
}
