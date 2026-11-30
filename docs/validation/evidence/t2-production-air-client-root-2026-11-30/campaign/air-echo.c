#define _POSIX_C_SOURCE 200809L
#include <arpa/inet.h>
#include <errno.h>
#include <netinet/tcp.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

static int transfer(int fd, uint32_t *value, int writing) {
    size_t done = 0;
    char *buf = (char *)value;
    while (done < sizeof(*value)) {
        ssize_t n = writing ? write(fd, buf + done, sizeof(*value) - done) :
                              read(fd, buf + done, sizeof(*value) - done);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) return -1;
        done += (size_t)n;
    }
    return 0;
}
static double now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec + ts.tv_nsec / 1e9;
}
int main(int argc, char **argv) {
    if (argc != 2 || (strcmp(argv[1], "server") && strcmp(argv[1], "client"))) return 2;
    int server = !strcmp(argv[1], "server"), one = 1;
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = server ? htons(5204) : 0};
    inet_pton(AF_INET, server ? "198.18.88.4" : "198.18.88.5", &addr.sin_addr);
    int fd = socket(AF_INET, SOCK_STREAM, 0);
    if (fd < 0 || bind(fd, (struct sockaddr *)&addr, sizeof(addr))) { perror("bind"); return 1; }
    alarm(350);
    if (server) {
        if (listen(fd, 1)) return 1;
        puts("listening"); fflush(stdout);
        int flow = accept(fd, NULL, NULL);
        close(fd);
        if (flow < 0) return 1;
        uint32_t msg;
        while (!transfer(flow, &msg, 0) && !transfer(flow, &msg, 1)) {}
        return 0;
    }
    addr.sin_port = htons(5204);
    inet_pton(AF_INET, "198.18.88.4", &addr.sin_addr);
    if (connect(fd, (struct sockaddr *)&addr, sizeof(addr))) { perror("connect"); return 1; }
    setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof(one));
    socklen_t len = sizeof(addr);
    if (getsockname(fd, (struct sockaddr *)&addr, &len)) return 1;
    printf("single_tcp_client_port %u\n", ntohs(addr.sin_port));
    struct timespec pause = {.tv_nsec = 100000000};
    for (uint32_t i = 1; i <= 2850; ++i) {
        double sent = now(); uint32_t reply = 0;
        if (transfer(fd, &i, 1) || transfer(fd, &reply, 0) || reply != i) return 1;
        printf("%u %.6f %.6f\n", i, sent, now()); fflush(stdout);
        nanosleep(&pause, NULL);
    }
    return 0;
}
