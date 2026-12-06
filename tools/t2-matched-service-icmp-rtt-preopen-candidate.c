// SOURCE CANDIDATE ONLY. This copy is intentionally not staged or built.
// Its preopen and lock-held send path require independent review and VM faults.
#ifndef T2_RTT_PREOPEN_SOURCE_REVIEWED
#error preopen sender candidate is not admitted for compilation or staging
#endif
// Root-clock, source/interface-bound ICMP RTT logger for matched A/B/C arms.
// No route, bridge, firewall or radio writes. Source only: an independent
// exact-PID watchdog is required, including for blocked output.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <net/if.h>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include "t2-matched-rtt-send-authority-candidate.h"

#define DATA_BYTES 64U
#define PACKET_BYTES (8U + DATA_BYTES)
#define EPOCHS 600U
#define EPOCH_NS 50000000LL
#define IDLE_NS 10000000000LL
#define REPLY_NS 1000000000LL
#define MAX_LATE_NS 25000000LL
#define MIN_SEND_GAP_NS 47500000LL
#define MAX_SCANNED 2400U
#define MAX_INVALID 600U
#define MIN_LEAD_NS 10250000000LL
#define MAX_LEAD_NS 15000000000LL
#define HARD_RUNTIME_NS 40000000000LL

#ifdef T2_ABC_VM_FIXTURE
#define ROOT_DEVICE "t2br"
#define ROOT6_IP "198.18.6.1"
#define RELAY6_IP "198.18.6.2"
#define ROOT5_IP "198.18.5.1"
#define RELAY5_IP "198.18.5.2"
#else
#define ROOT_DEVICE "br-lan"
#define ROOT6_IP "10.98.99.1"
#define RELAY6_IP "10.98.99.2"
#define ROOT5_IP "10.99.99.1"
#define RELAY5_IP "10.99.99.2"
#endif

struct path {
    unsigned band;
    int fd;
    struct in_addr local;
    struct sockaddr_in peer;
};
struct probe {
    unsigned band;
    int64_t planned_ns, sent_ns, reply_ns;
    unsigned status; // 0 pending, 1 reply, 2 loss, 3 missed, 4 interrupted
};
struct logger {
    char arm;
    uint8_t nonce[16];
    uint16_t id;
    unsigned ifindex;
    int64_t load_ns, first_ns, hard_ns;
    struct path path[2];
    struct probe rows[EPOCHS];
    unsigned next, sent, replies, missed, late_sent, invalid, scanned, flooded;
    int64_t last_sent_ns;
};
static struct rtt_send_authority send_authority={.dir=-1,.lock=-1};
#ifdef T2_RTT_POSTTARGET_VM_DIAG
/* Fixed-size VM-only trace; the hot path stores values in memory and all
 * diagnostic output is deferred until the sender exits. */
struct rtt_vm_epoch_trace {
    int64_t planned_ns,latest_ns,decision_ns,earliest_ns;
    int64_t auth_return_ns,sent_record_ns;
    struct rtt_vm_auth_trace auth;
    int64_t result;
    unsigned outcome; /* 1 precheck miss, 2 locked late skip, 3 refusal, 4 sent */
};
static struct rtt_vm_epoch_trace vm_epochs[EPOCHS];
#endif

static volatile sig_atomic_t interrupted;
static volatile sig_atomic_t signal_seen;
static void on_signal(int signo) { signal_seen = signo; interrupted = 1; }
static int64_t mono_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts)) return -1;
    return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}
static int parse_index(const char *text, unsigned *value) {
    uint64_t n;
    if (rtt_auth_u64(text, &n) || n > INT_MAX) return -1;
    *value = (unsigned)n;
    return 0;
}
static int hex_value(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}
static int parse_nonce(const char *text, uint8_t out[16]) {
    if (!text || strlen(text) != 32) return -1;
    for (unsigned i = 0; i < 16; ++i) {
        int high = hex_value(text[2 * i]), low = hex_value(text[2 * i + 1]);
        if (high < 0 || low < 0) return -1;
        out[i] = (uint8_t)(high << 4 | low);
    }
    return 0;
}
static unsigned assigned_band(char arm, unsigned epoch) {
    return arm == 'A' ? 6U : arm == 'B' ? 5U : (epoch & 1U) ? 5U : 6U;
}
static const char *phase(unsigned epoch) {
    return epoch < 200 ? "idle" : epoch < 400 ? "load" : "post";
}
static uint16_t checksum(const uint8_t *data, size_t size) {
    uint32_t sum = 0;
    for (size_t i = 0; i < size; i += 2)
        sum += (uint16_t)data[i] << 8 | (i + 1 < size ? data[i + 1] : 0);
    while (sum >> 16) sum = (sum & 0xffffU) + (sum >> 16);
    return (uint16_t)~sum;
}
static void write_request(const struct logger *log, unsigned epoch,
                          uint8_t packet[PACKET_BYTES]) {
    memset(packet, 0, PACKET_BYTES);
    packet[0] = 8; // echo request
    packet[4] = (uint8_t)(log->id >> 8); packet[5] = (uint8_t)log->id;
    packet[6] = (uint8_t)(epoch >> 8); packet[7] = (uint8_t)epoch;
    memcpy(packet + 8, "WMIC", 4);
    packet[12] = 1; packet[13] = (uint8_t)log->arm;
    packet[14] = (uint8_t)assigned_band(log->arm, epoch);
    memcpy(packet + 16, log->nonce, 16);
    for (unsigned i = 32; i < PACKET_BYTES; ++i)
        packet[i] = (uint8_t)(log->nonce[i & 15U] ^ (uint8_t)i ^ (uint8_t)epoch);
    uint16_t sum = checksum(packet, PACKET_BYTES);
    packet[2] = (uint8_t)(sum >> 8); packet[3] = (uint8_t)sum;
}
static int open_path(struct path *p, unsigned band, unsigned expected_ifindex) {
    memset(p, 0, sizeof(*p));
    p->band = band; p->fd = -1;
    if (if_nametoindex(ROOT_DEVICE) != expected_ifindex) return -1;
    if (inet_pton(AF_INET, band == 6 ? ROOT6_IP : ROOT5_IP, &p->local) != 1)
        return -1;
    p->peer.sin_family = AF_INET;
    if (inet_pton(AF_INET, band == 6 ? RELAY6_IP : RELAY5_IP,
                  &p->peer.sin_addr) != 1) return -1;
    int fd = socket(AF_INET, SOCK_RAW | SOCK_NONBLOCK, IPPROTO_ICMP);
    if (fd < 0) return -1;
    int one = 1;
    struct sockaddr_in local = {.sin_family = AF_INET, .sin_addr = p->local};
    if (setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, ROOT_DEVICE,
                   sizeof(ROOT_DEVICE)) ||
        setsockopt(fd, IPPROTO_IP, IP_PKTINFO, &one, sizeof(one)) ||
        bind(fd, (struct sockaddr *)&local, sizeof(local))) {
        close(fd); return -1;
    }
    char device[IFNAMSIZ] = {0};
    socklen_t device_len = sizeof(device);
    int pktinfo = 0;
    socklen_t pktinfo_len = sizeof(pktinfo);
    struct sockaddr_in bound = {0};
    socklen_t bound_len = sizeof(bound);
    if (getsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, device, &device_len) ||
        device_len != sizeof(ROOT_DEVICE) ||
        memcmp(device, ROOT_DEVICE, sizeof(ROOT_DEVICE)) ||
        getsockopt(fd, IPPROTO_IP, IP_PKTINFO, &pktinfo, &pktinfo_len) ||
        pktinfo_len != sizeof(pktinfo) || pktinfo != 1 ||
        getsockname(fd, (struct sockaddr *)&bound, &bound_len) ||
        bound_len != sizeof(bound) || bound.sin_family != AF_INET ||
        bound.sin_addr.s_addr != p->local.s_addr ||
        if_nametoindex(ROOT_DEVICE) != expected_ifindex) {
        close(fd); return -1;
    }
    p->fd = fd;
    return 0;
}
static int valid_reply(const struct logger *log, const struct path *p,
                       const uint8_t *packet, ssize_t size,
                       const struct sockaddr_in *source, socklen_t source_size,
                       const struct in_pktinfo *info, unsigned *epoch) {
    if (size < 20 + PACKET_BYTES || packet[0] >> 4 != 4) return 0;
    unsigned offset = (packet[0] & 15U) * 4U;
    if (offset < 20 || (ssize_t)(offset + PACKET_BYTES) != size ||
        !info || info->ipi_ifindex != (int)log->ifindex ||
        info->ipi_addr.s_addr != p->local.s_addr ||
        source_size != sizeof(*source) || source->sin_family != AF_INET ||
        source->sin_addr.s_addr != p->peer.sin_addr.s_addr) return 0;
    const uint8_t *icmp = packet + offset;
    unsigned candidate = (unsigned)icmp[6] << 8 | icmp[7];
    if (icmp[0] != 0 || icmp[1] != 0 ||
        ((unsigned)icmp[4] << 8 | icmp[5]) != log->id ||
        checksum(icmp, PACKET_BYTES) != 0 || candidate >= EPOCHS ||
        memcmp(icmp + 8, "WMIC", 4) || icmp[12] != 1 ||
        icmp[13] != (uint8_t)log->arm || icmp[14] != p->band ||
        memcmp(icmp + 16, log->nonce, 16) ||
        assigned_band(log->arm, candidate) != p->band) return 0;
    for (unsigned i = 32; i < PACKET_BYTES; ++i)
        if (icmp[i] != (uint8_t)(log->nonce[i & 15U] ^ (uint8_t)i ^
                                  (uint8_t)candidate)) return 0;
    *epoch = candidate;
    return 1;
}
static void drain_path(struct logger *log, struct path *p) {
    for (unsigned n = 0; n < 64; ++n) {
        uint8_t packet[256], control[CMSG_SPACE(sizeof(struct in_pktinfo))];
        struct sockaddr_in source = {0};
        struct iovec iov = {.iov_base = packet, .iov_len = sizeof(packet)};
        struct msghdr msg = {.msg_name = &source, .msg_namelen = sizeof(source),
                             .msg_iov = &iov, .msg_iovlen = 1,
                             .msg_control = control, .msg_controllen = sizeof(control)};
        ssize_t size = recvmsg(p->fd, &msg, MSG_DONTWAIT);
        if (size < 0) {
            if (errno == EAGAIN || errno == EWOULDBLOCK) return;
            if (errno == EINTR) continue;
            interrupted = 1; return;
        }
        if (++log->scanned > MAX_SCANNED) {
            log->flooded = 1; interrupted = 1; return;
        }
        struct in_pktinfo *info = NULL;
        for (struct cmsghdr *c = CMSG_FIRSTHDR(&msg); c; c = CMSG_NXTHDR(&msg, c))
            if (c->cmsg_level == IPPROTO_IP && c->cmsg_type == IP_PKTINFO &&
                c->cmsg_len >= CMSG_LEN(sizeof(struct in_pktinfo)))
                info = (struct in_pktinfo *)CMSG_DATA(c);
        unsigned epoch = 0;
        if ((msg.msg_flags & (MSG_TRUNC | MSG_CTRUNC)) ||
            !valid_reply(log, p, packet, size, &source, msg.msg_namelen,
                         info, &epoch)) {
            if (++log->invalid > MAX_INVALID) {
                log->flooded = 1; interrupted = 1; return;
            }
            continue;
        }
        struct probe *row = &log->rows[epoch];
        int64_t now = mono_ns();
        if (now < 0) { interrupted = 1; return; }
        if (row->band != p->band || row->status != 0 || row->sent_ns <= 0 ||
            now - row->sent_ns > REPLY_NS) {
            if (++log->invalid > MAX_INVALID) {
                log->flooded = 1; interrupted = 1; return;
            }
            continue;
        }
        row->reply_ns = now;
        row->status = 1;
        log->replies++;
    }
}
static int64_t next_wakeup(const struct logger *log) {
    if (log->next < EPOCHS) {
        int64_t planned = log->rows[log->next].planned_ns;
        int64_t earliest = log->last_sent_ns + MIN_SEND_GAP_NS;
        if (log->last_sent_ns > 0 && earliest > planned &&
            earliest <= planned + MAX_LATE_NS) return earliest;
        return planned;
    }
    return log->rows[EPOCHS - 1].planned_ns + REPLY_NS;
}
static int run(struct logger *log) {
    while (!interrupted) {
        int64_t now = mono_ns();
        if (now < 0 || now >= log->hard_ns) { interrupted = 1; break; }
        if (log->next == EPOCHS && now >= next_wakeup(log)) break;
        int64_t deadline = next_wakeup(log);
        if (deadline > log->hard_ns) deadline = log->hard_ns;
        int wait_ms = deadline <= now ? 0 :
                      (int)((deadline - now + 999999LL) / 1000000LL);
        if (wait_ms > 50) wait_ms = 50;
        struct pollfd fds[2];
        for (unsigned i = 0; i < 2; ++i)
            fds[i] = (struct pollfd){.fd = log->path[i].fd, .events = POLLIN};
        int ready = poll(fds, 2, wait_ms);
        if (ready < 0 && errno != EINTR) { interrupted = 1; break; }
        for (unsigned i = 0; i < 2; ++i) {
            if (fds[i].revents & (POLLERR | POLLHUP | POLLNVAL)) interrupted = 1;
            if (fds[i].revents & POLLIN) drain_path(log, &log->path[i]);
        }
        if (interrupted) break;
        now = mono_ns();
        if (now < 0) { interrupted = 1; break; }
        while (log->next < EPOCHS && now >= log->rows[log->next].planned_ns) {
            if (interrupted) break;
            struct probe *row = &log->rows[log->next];
            unsigned index = row->band == 6 ? 0U : 1U;
            int64_t earliest = log->last_sent_ns + MIN_SEND_GAP_NS;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
            struct rtt_vm_epoch_trace *trace=&vm_epochs[log->next];
            trace->planned_ns=row->planned_ns;
            trace->latest_ns=row->planned_ns+MAX_LATE_NS;
            trace->decision_ns=now;
            trace->earliest_ns=earliest;
#endif
            if (log->last_sent_ns > 0 && now < earliest &&
                earliest <= row->planned_ns + MAX_LATE_NS) break;
            if (now - row->planned_ns > MAX_LATE_NS ||
                (log->last_sent_ns > 0 &&
                 earliest > row->planned_ns + MAX_LATE_NS)) {
                row->status = 3; log->missed++;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
                trace->outcome=1;
#endif
            } else {
                uint8_t packet[PACKET_BYTES];
                write_request(log, log->next, packet);
                ssize_t sent = rtt_auth_send(
                    &send_authority,log->path[index].fd,packet,sizeof(packet),
                    (struct sockaddr *)&log->path[index].peer,
                    sizeof(log->path[index].peer),&interrupted,
                    row->planned_ns+MAX_LATE_NS);
#ifdef T2_RTT_POSTTARGET_VM_DIAG
                trace->auth_return_ns=mono_ns();
                trace->auth=send_authority.vm_trace;
                trace->result=sent;
#endif
                if (sent == -2) {
                    row->status = 3; log->missed++;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
                    trace->outcome=2;
#endif
                    log->next++;
                    now = mono_ns();
                    if (now < 0) interrupted = 1;
                    continue;
                }
                if (sent != (ssize_t)sizeof(packet)) {
#ifdef T2_RTT_POSTTARGET_VM_DIAG
                    trace->outcome=3;
#endif
#ifdef T2_RTT_POSTTARGET_VM_DIAG
                    fprintf(stderr,"icmp_rtt_vm_send_refusal epoch=%u rc=%zd stage=%u errno=%d\n",
                            log->next,sent,send_authority.vm_last_stage,errno);
#endif
                    interrupted = 1; break;
                }
                row->sent_ns = mono_ns();
#ifdef T2_RTT_POSTTARGET_VM_DIAG
                trace->sent_record_ns=row->sent_ns;
                trace->outcome=4;
#endif
                if (row->sent_ns < 0) { interrupted = 1; break; }
                log->last_sent_ns = row->sent_ns;
                log->sent++;
                if (row->sent_ns > row->planned_ns + MAX_LATE_NS) {
                    row->status = 5;
                    log->late_sent++;
                }
            }
            log->next++;
            now = mono_ns();
            if (now < 0) { interrupted = 1; break; }
        }
    }
    for (unsigned i = 0; i < EPOCHS; ++i)
        if (log->rows[i].status == 0)
            log->rows[i].status = interrupted ? 4U : 2U;
    return interrupted ? 2 : log->missed || log->late_sent ? 3 : 0;
}
static int output(const struct logger *log, int run_status) {
    unsigned lost = 0;
    if (puts("index,phase,path,planned_mono_ns,sent_mono_ns,reply_mono_ns,rtt_ns,status") < 0)
        return 2;
    for (unsigned i = 0; i < EPOCHS; ++i) {
        const struct probe *row = &log->rows[i];
        const char *status = row->status == 1 ? "ok" :
                             row->status == 3 ? "missed_epoch" :
                             row->status == 4 ? "interrupted" :
                             row->status == 5 ? "late_send" : "loss";
        int64_t rtt = row->status == 1 ? row->reply_ns - row->sent_ns : -1;
        lost += row->status != 1;
        if (printf("%u,%s,%u,%" PRId64 ",%" PRId64 ",%" PRId64
                   ",%" PRId64 ",%s\n", i, phase(i), row->band,
                   row->planned_ns, row->sent_ns, row->reply_ns, rtt,
                   status) < 0) return 2;
    }
    if (fflush(stdout) || ferror(stdout)) return 2;
    if (fprintf(stderr, "icmp_rtt_summary arm=%c scheduled=%u sent=%u "
                "replies=%u lost=%u missed_epoch=%u late_sent=%u invalid=%u scanned=%u flooded=%u "
                "load_start_mono_ns=%" PRId64 " signal=%d exit=%d\n",
                log->arm, EPOCHS, log->sent, log->replies, lost, log->missed,
                log->late_sent,log->invalid, log->scanned, log->flooded,
                log->load_ns,(int)signal_seen,run_status) < 0) return 2;
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    if(fprintf(stderr,"icmp_rtt_vm_timing calls=%" PRIu64
               " lock_wait_ns=%" PRIu64 " identity_ns=%" PRIu64
               " guard_scan_ns=%" PRIu64 " tail_ns=%" PRIu64
               " sendto_ns=%" PRIu64 " unlock_ns=%" PRIu64 "\n",
               send_authority.vm_calls,send_authority.vm_lock_wait_ns,
               send_authority.vm_identity_ns,send_authority.vm_guard_scan_ns,
               send_authority.vm_tail_ns,send_authority.vm_sendto_ns,
               send_authority.vm_unlock_ns)<0) return 2;
    for(unsigned epoch=0;epoch<EPOCHS;epoch++) {
        const struct rtt_vm_epoch_trace *t=&vm_epochs[epoch];
        const struct rtt_vm_auth_trace *a=&t->auth;
        if(!t->outcome) continue;
        if(fprintf(stderr,"icmp_rtt_vm_epoch e=%u outcome=%u "
                   "planned=%" PRId64 " latest=%" PRId64
                   " decision=%" PRId64 " earliest=%" PRId64
                   " auth_start=%" PRId64 " lock=%" PRId64
                   " receipts=%" PRId64 " owners=%" PRId64
                   " images=%" PRId64 " txn_scan=%" PRId64
                   " watch_scan=%" PRId64 " state=%" PRId64
                   " tail=%" PRId64 " cutoff=%" PRId64
                   " syscall_return=%" PRId64 " unlock=%" PRId64
                   " auth_return=%" PRId64 " sent_record=%" PRId64
                   " busy=%u result=%" PRId64 "\n",
                   epoch,t->outcome,t->planned_ns,t->latest_ns,
                   t->decision_ns,t->earliest_ns,a->start_ns,a->lock_ns,
                   a->receipts_ns,a->owners_ns,a->images_ns,
                   a->transaction_scan_ns,a->watcher_scan_ns,a->state_ns,
                   a->tail_ns,a->cutoff_ns,a->syscall_return_ns,a->unlock_ns,
                   t->auth_return_ns,t->sent_record_ns,a->busy_retries,
                   t->result)<0) return 2;
    }
    if(fflush(stderr)||ferror(stderr)) return 2;
#endif
    return run_status;
}
static int preopen_main(int argc,char **argv) {
    if(argc!=5||strlen(argv[2])!=1||
       (argv[2][0]!='A'&&argv[2][0]!='B'&&argv[2][0]!='C')) return 2;
    struct logger log={.arm=argv[2][0],
                       .path={{.fd=-1},{.fd=-1}}};
    if(parse_nonce(argv[3],log.nonce)||parse_index(argv[4],&log.ifindex)||
       rtt_auth_open(&send_authority,log.arm,argv[3],log.ifindex)) {
        fprintf(stderr,"icmp_rtt_error=preopen_admission\n");
        rtt_auth_close(&send_authority); return 2;
    }
    if(open_path(&log.path[0],6,log.ifindex)||
       open_path(&log.path[1],5,log.ifindex)||
       rtt_auth_socket_ready(&send_authority,log.ifindex)||
       rtt_auth_accept_target(&send_authority,log.ifindex)) {
        fprintf(stderr,"icmp_rtt_error=preopen_target\n");
        for(unsigned i=0;i<2;i++) if(log.path[i].fd>=0) close(log.path[i].fd);
        rtt_auth_close(&send_authority); return 2;
    }
#ifdef T2_RTT_POSTTARGET_VM_DIAG
    send_authority.vm_measuring=1;
#endif
    log.load_ns=send_authority.target_ns;
    log.first_ns=log.load_ns-IDLE_NS;
    log.hard_ns=send_authority.hard_ns;
    log.id=(uint16_t)((unsigned)log.nonce[0]<<8|log.nonce[1]);
    for(unsigned i=0;i<EPOCHS;i++) {
        log.rows[i].band=assigned_band(log.arm,i);
        log.rows[i].planned_ns=log.first_ns+(int64_t)i*EPOCH_NS;
        log.rows[i].sent_ns=log.rows[i].reply_ns=-1;
    }
    struct sigaction action={.sa_handler=on_signal};
    sigemptyset(&action.sa_mask);
    if(sigaction(SIGTERM,&action,NULL)||sigaction(SIGINT,&action,NULL)) {
        close(log.path[0].fd); close(log.path[1].fd);
        rtt_auth_close(&send_authority); return 2;
    }
    int64_t now=mono_ns();
    if(now<0||log.first_ns-now<=100000000LL||
       printf("# ready=1 arm=%c epochs=%u rate_pps=20 payload_bytes=64 "
              "ifindex=%u load_start_mono_ns=%" PRId64 "\n",
              log.arm,EPOCHS,log.ifindex,log.load_ns)<0||fflush(stdout)) {
        close(log.path[0].fd); close(log.path[1].fd);
        rtt_auth_close(&send_authority); return 2;
    }
    int status=run(&log);
    close(log.path[0].fd); close(log.path[1].fd);
    rtt_auth_close(&send_authority);
    return output(&log,status);
}
int main(int argc, char **argv) {
    if (argc == 2 && strcmp(argv[1], "clock") == 0) {
        int64_t now = mono_ns();
        return now < 0 || printf("%" PRId64 "\n", now) < 0 || fflush(stdout) ? 2 : 0;
    }
    if(argc>=2&&strcmp(argv[1],"probe_preopen")==0)
        return preopen_main(argc,argv);
    fprintf(stderr,"usage: %s clock | probe_preopen A|B|C NONCE32 ROOT_IFINDEX\n",
            argv[0]);
    return 2;
}
