// Disposable VM adversarial datagrams for t2-matched-service-udp.c.
#define T2_ABC_VM_FIXTURE
#define T2_ABC_UNIT_TEST
#include "t2-matched-service-udp.c"
#include <sys/ioctl.h>

int main(int argc, char **argv) {
    if (argc == 3 && !strcmp(argv[1], "pipe-state")) {
        int fd = open(argv[2], O_RDONLY | O_NONBLOCK | O_CLOEXEC);
        int bytes = 0;
        if (fd < 0 || ioctl(fd, FIONREAD, &bytes)) return 2;
        int cap = fcntl(fd, F_GETPIPE_SZ);
        close(fd);
        if (cap <= 0 || bytes < 0 || printf("%d %d\n", bytes, cap) < 0) return 2;
        return 0;
    }
    if (argc != 4) return 2;
    const char *mode = argv[1], *hex = argv[2];
    unsigned ifindex = 0;
    if (decimal_u32(argv[3], &ifindex)) return 2;
    struct settings s = {.transmit = 1, .arm = 'C', .epochs = 100};
    if (nonce16(hex, s.nonce) || init_flow(&s.flow[0], 1, 6, ifindex)) return 2;
    struct flow *f = &s.flow[0];
    if (open_flow(f, 1)) return 2;
    uint8_t payload[PACKET_BYTES];
    int64_t now = mono_ns();
    if (now <= 0) return 2;
    make_payload(payload, &s, 6, 0, now);
    if (!strcmp(mode, "nonce")) payload[8] ^= 1;
    else if (!strcmp(mode, "path")) payload[6] = 5;
    else if (!strcmp(mode, "wrongport")) {
        close(f->fd);
        f->local.sin_port = htons(52162);
        if (open_flow(f, 1)) return 2;
    } else if (strcmp(mode, "duplicate")) return 2;
    ssize_t n = sendto(f->fd, payload, sizeof(payload), 0,
                       (const struct sockaddr *)&f->peer, sizeof(f->peer));
    close(f->fd);
    return n == (ssize_t)sizeof(payload) ? 0 : 2;
}
