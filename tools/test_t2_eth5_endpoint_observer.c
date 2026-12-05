// Parser-only fixture; no packet socket or device access.
// Build when the shared build/test gate is free:
// cc -std=c11 -Wall -Wextra -Werror -o /tmp/t2-eth5-parser-test tools/test_t2_eth5_endpoint_observer.c
#define main observer_program_main
#include "t2-eth5-endpoint-observer.c"
#undef main

static void make_packet(unsigned char packet[29],
                        const unsigned char source[4],
                        const unsigned char destination[4],
                        uint16_t source_port, uint16_t destination_port) {
    memset(packet, 0, 29);
    packet[0] = 0x45;
    packet[2] = 0;
    packet[3] = 28;
    packet[9] = 17;
    memcpy(packet + 12, source, 4);
    memcpy(packet + 16, destination, 4);
    packet[20] = (unsigned char)(source_port >> 8);
    packet[21] = (unsigned char)source_port;
    packet[22] = (unsigned char)(destination_port >> 8);
    packet[23] = (unsigned char)destination_port;
    packet[24] = 0;
    packet[25] = 8;
}

int main(void) {
    struct endpoint ep = {.ifindex = 17, .local = {192, 168, 24, 245},
                          .remote = {172, 239, 44, 171}, .remote_port = 51820};
    struct sockaddr_ll from = {.sll_ifindex = 17,
                               .sll_protocol = htons(ETH_P_IP),
                               .sll_pkttype = PACKET_OUTGOING};
    unsigned char packet[29];
    const char *direction = NULL;
    uint16_t source_port = 0, destination_port = 0;
    size_t ip_bytes = 0;
    make_packet(packet, ep.local, ep.remote, 39001, ep.remote_port);
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes) != 1 ||
        strcmp(direction, "egress") || ep.local_port != 39001 ||
        source_port != 39001 || destination_port != 51820 || ip_bytes != 28)
        return 1;
    from.sll_protocol = htons(ETH_P_ARP);
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes)) return 6;
    from.sll_protocol = htons(ETH_P_IP);
    packet[3] = 29; // IPv4 payload 9 bytes, UDP declares only 8
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes)) return 7;
    packet[3] = 28;

    from.sll_pkttype = PACKET_HOST;
    make_packet(packet, ep.remote, ep.local, ep.remote_port, 39001);
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes) != 1 ||
        strcmp(direction, "ingress")) return 2;
    packet[7] = 1; // nonzero fragment offset
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes)) return 3;
    packet[7] = 0;
    packet[12] = 1; // wrong remote address
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes)) return 4;
    ep.local_port = 0; // ingress before the ephemeral source port is learned
    packet[12] = ep.remote[0];
    if (match_udp(packet, sizeof(packet), sizeof(packet), &from, &ep,
                  &direction, &source_port, &destination_port, &ip_bytes)) return 5;
    return 0;
}
