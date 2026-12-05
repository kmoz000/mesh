// Synthetic UDP packet source for disposable QEMU only. Never stage on T2.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <net/if.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

static int udp_socket(unsigned port) {
    int fd = socket(AF_INET, SOCK_DGRAM, 0);
    if (fd < 0) return -1;
    const char *iface = "br-lan";
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = htons(port)};
    inet_pton(AF_INET, "192.168.1.1", &addr.sin_addr);
    if (setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, iface, strlen(iface) + 1) ||
        bind(fd, (struct sockaddr *)&addr, sizeof(addr))) {
        close(fd);
        return -1;
    }
    return fd;
}
static int send_packet(int fd, unsigned destport, const void *data, size_t len) {
    struct sockaddr_in dest = {.sin_family = AF_INET, .sin_port = htons(destport)};
    inet_pton(AF_INET, "192.168.1.2", &dest.sin_addr);
    return sendto(fd, data, len, 0, (struct sockaddr *)&dest, sizeof(dest)) == (ssize_t)len ? 0 : -1;
}
int main(int argc, char **argv) {
    if (argc != 2 || (strcmp(argv[1], "good") && strcmp(argv[1], "end_first")) ||
        access("/tmp/wmesh-disposable-vm-authorized", R_OK)) return 2;
    int marker = udp_socket(5203), data = udp_socket(41001);
    if (marker < 0 || data < 0) { perror("bind"); return 2; }
    unsigned char payload[16] = {'W','M','S','4',1,1,1,0,1,2,3,4,5,6,7,8};
    unsigned char datagram[1200] = {0};
    int bad = strcmp(argv[1], "end_first") == 0;
    payload[5] = bad ? 2 : 1;
    if (send_packet(marker, 5204, payload, sizeof(payload))) return 2;
    usleep(100000);
    if (send_packet(data, 5201, datagram, sizeof(datagram)) ||
        send_packet(data, 5201, datagram, sizeof(datagram))) return 2;
    usleep(100000);
    payload[5] = bad ? 1 : 2;
    if (send_packet(marker, 5204, payload, sizeof(payload))) return 2;
    close(marker);
    close(data);
    return 0;
}
