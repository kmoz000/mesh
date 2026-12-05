// UDP request/reply peer for the disposable QEMU observer fixture only.
#define _POSIX_C_SOURCE 200809L
#include <arpa/inet.h>
#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc != 2 || (strcmp(argv[1], "server") && strcmp(argv[1], "client")))
        return 2;
    int server = strcmp(argv[1], "server") == 0;
    int fd = socket(AF_INET, SOCK_DGRAM, 0);
    if (fd < 0) return 2;
    struct timeval wait = {.tv_sec = 4};
    if (setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &wait, sizeof(wait))) return 2;
    struct sockaddr_in local = {.sin_family = AF_INET,
                                .sin_port = htons(server ? 51820 : 39001)};
    if (inet_pton(AF_INET, server ? "198.19.51.171" : "198.19.51.245",
                  &local.sin_addr) != 1 ||
        bind(fd, (struct sockaddr *)&local, sizeof(local))) return 2;
    char packet[512] = {'W', 'M', 'O', '1'};
    if (server) {
        struct sockaddr_in peer;
        socklen_t peer_len = sizeof(peer);
        if (recvfrom(fd, packet, sizeof(packet), 0,
                     (struct sockaddr *)&peer, &peer_len) != (ssize_t)sizeof(packet) ||
            memcmp(packet, "WMO1", 4) ||
            sendto(fd, packet, sizeof(packet), 0,
                   (struct sockaddr *)&peer, peer_len) != (ssize_t)sizeof(packet)) return 1;
    } else {
        struct sockaddr_in peer = {.sin_family = AF_INET,
                                   .sin_port = htons(51820)};
        if (inet_pton(AF_INET, "198.19.51.171", &peer.sin_addr) != 1 ||
            sendto(fd, packet, sizeof(packet), 0,
                   (struct sockaddr *)&peer, sizeof(peer)) != (ssize_t)sizeof(packet) ||
            recvfrom(fd, packet, sizeof(packet), 0, NULL, NULL) != (ssize_t)sizeof(packet) ||
            memcmp(packet, "WMO1", 4)) return 1;
    }
    close(fd);
    return 0;
}
