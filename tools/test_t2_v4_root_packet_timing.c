// Pure classifier cases; no raw socket, route or radio access.
#define main packet_probe_main
#include "t2-v4-root-packet-timing.c"
#undef main
#include <assert.h>

static void put16(unsigned char *p, unsigned v) {
    p[0] = (unsigned char)(v >> 8);
    p[1] = (unsigned char)v;
}
static void header(unsigned char *p, const struct cfg *c, unsigned sport,
                   unsigned dport, unsigned payload_bytes) {
    memset(p, 0, FRAME_BYTES);
    p[0] = 0x45;
    p[8] = 1;
    p[9] = 17;
    put16(p + 2, 20 + 8 + payload_bytes);
    memcpy(p + 12, c->src, 4);
    memcpy(p + 16, c->dst, 4);
    put16(p + 20, sport);
    put16(p + 22, dport);
    put16(p + 24, 8 + payload_bytes);
}
int main(void) {
    struct cfg c = {.ifindex = 31, .data_port = 41001,
                    .marker_source = 5203, .marker_port = 5204, .block = 7,
                    .src = {10, 98, 99, 1}, .dst = {10, 98, 99, 2},
                    .nonce = {1, 2, 3, 4, 5, 6, 7, 8}};
    struct sockaddr_ll from = {.sll_ifindex = 31, .sll_pkttype = PACKET_OUTGOING,
                               .sll_protocol = htons(ETH_P_IP)};
    unsigned char p[FRAME_BYTES];
    unsigned sport = 0, bytes = 0;
    header(p, &c, 41001, 5201, 1200);
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 1);
    assert(sport == 41001 && bytes == 1228);
    from.sll_protocol = htons(ETH_P_ARP);
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 0);
    from.sll_protocol = htons(ETH_P_IP);
    from.sll_pkttype = PACKET_HOST;
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 0);
    from.sll_pkttype = PACKET_OUTGOING;
    from.sll_ifindex = 32;
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 0);
    from.sll_ifindex = 31;
    p[16] = 3;
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 0);
    p[16] = 10;
    put16(p + 6, 0x2000);
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 0);
    put16(p + 6, 0);
    put16(p + 24, 1207);
    assert(classify(&c, p, 1228, &from, &sport, &bytes) == 0);
    header(p, &c, 5203, 5204, 16);
    memcpy(p + 28, "WMS4", 4);
    p[32] = 1;
    p[33] = 1;
    p[34] = 7;
    memcpy(p + 36, c.nonce, 8);
    assert(classify(&c, p, 44, &from, &sport, &bytes) == 2);
    p[33] = 2;
    assert(classify(&c, p, 44, &from, &sport, &bytes) == 3);
    p[43] ^= 1;
    assert(classify(&c, p, 44, &from, &sport, &bytes) == 0);
    p[43] ^= 1;
    p[34] = 8;
    assert(classify(&c, p, 44, &from, &sport, &bytes) == 0);
    p[34] = 7;
    assert(classify(&c, p, 43, &from, &sport, &bytes) == 0);
    unsigned state = 0, count = 0;
    assert(transition(&state, &count, 1) != 0); // data before START
    assert(transition(&state, &count, 3) != 0); // END before START
    assert(state == 0 && count == 0);
    assert(transition(&state, &count, 2) == 0);
    assert(transition(&state, &count, 2) != 0); // duplicate START
    assert(transition(&state, &count, 3) != 0); // no data
    assert(transition(&state, &count, 1) == 0);
    assert(transition(&state, &count, 3) != 0); // only one datagram
    assert(transition(&state, &count, 1) == 0);
    assert(transition(&state, &count, 3) == 0);
    assert(state == 2 && count == 2);
    assert(transition(&state, &count, 1) != 0); // data after END
    assert(transition(&state, &count, 3) != 0); // duplicate END
    puts("v4_packet_classifier=passed");
    return 0;
}
