// Pure schedule and payload parser vectors. Compile in a disposable hosted job.
#define T2_ABC_UNIT_TEST
#include "t2-matched-service-udp.c"

static int check(int truth, const char *name) {
    if (truth) return 0;
    fprintf(stderr, "matched_udp_test_failed=%s\n", name);
    return 1;
}
int main(void) {
    int failures = 0;
    for (unsigned k = 0; k < 10; k++) {
        failures += check(assigned_path('A', k) == 6, "A_path");
        failures += check(assigned_path('B', k) == 5, "B_path");
        failures += check(assigned_path('C', k) == (k & 1U ? 5U : 6U), "C_parity");
    }
    failures += check(expected_on_path('A', 6, 5) == 5 &&
                      expected_on_path('A', 5, 5) == 0, "A_count");
    failures += check(expected_on_path('B', 5, 5) == 5 &&
                      expected_on_path('B', 6, 5) == 0, "B_count");
    failures += check(expected_on_path('C', 6, 5) == 3 &&
                      expected_on_path('C', 5, 5) == 2, "C_count");
    failures += check(valid_schedule(4167, 2400000) &&
                      valid_schedule(200000, MIN_INTERVAL_NS) &&
                      !valid_schedule(200000, MIN_INTERVAL_NS - 1) &&
                      !valid_schedule(100, MIN_INTERVAL_NS - 1) &&
                      !valid_schedule(MAX_EPOCHS + 1, MIN_INTERVAL_NS) &&
                      !valid_schedule(1000, MAX_INTERVAL_NS), "schedule_caps");
    failures += check(fidelity_met(95, 100) && !fidelity_met(94, 100) &&
                      !fidelity_met(101, 100), "fidelity");
    const int64_t t = 1000000000LL;
    failures += check(minimum_gap_ns(100000000LL) == 95000000LL &&
                      planned_epoch_ns(t + 100000000LL, t + 4000000LL,
                                       100000000LL) == t + 100000000LL &&
                      epoch_sendable(t + 101000000LL, t + 100000000LL,
                                     t + 4000000LL, 100000000LL),
                      "global_target_no_cumulative_drift");
    failures += check(epoch_sendable(t + 105000000LL, t + 100000000LL,
                                     t + 10000000LL, 100000000LL) &&
                      !epoch_sendable(t + 105000001LL, t + 100000000LL,
                                      t + 10000000LL, 100000000LL) &&
                      !epoch_sendable(t + 104000000LL, t + 100000000LL,
                                      t + 10000000LL, 100000000LL),
                      "hundred_ms_late_and_gap_boundary");
    failures += check(minimum_gap_ns(50000LL) == 47500LL &&
                      epoch_sendable(t, t, t - 47500LL, 50000LL) &&
                      !epoch_sendable(t, t, t - 47499LL, 50000LL) &&
                      epoch_sendable(t + 5000000LL, t, t + 5000000LL - 47500LL,
                                     50000LL) &&
                      !epoch_sendable(t + 5000001LL, t, t + 5000001LL - 47500LL,
                                      50000LL), "fifty_us_no_burst_and_late_boundary");
    failures += check(!epoch_sendable(t + 5000001LL, t, -1, 100000000LL) &&
                      planned_epoch_ns(t + 100000000LL, t - 100000000LL,
                                       100000000LL) == t + 100000000LL &&
                      epoch_sendable(t + 100000000LL, t + 100000000LL,
                                     t - 100000000LL, 100000000LL),
                      "late_skip_then_global_phase_resume");

    struct settings s = {.arm = 'C', .path = 6, .epochs = 5};
    for (unsigned i = 0; i < 16; i++) s.nonce[i] = (uint8_t)i;
    uint8_t packet[PACKET_BYTES], saved[PACKET_BYTES];
    uint32_t epoch = UINT32_MAX;
    uint64_t sent_ns = 0;
    make_payload(packet, &s, 6, 0, 1234567);
    memcpy(saved, packet, sizeof(packet));
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) == 0 &&
                      epoch == 0 && sent_ns == 1234567, "valid_payload");
    packet[5] = 'A';
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "wrong_arm");
    memcpy(packet, saved, sizeof(packet)); packet[6] = 5;
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "wrong_path");
    memcpy(packet, saved, sizeof(packet)); packet[8] ^= 1;
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "wrong_nonce");
    make_payload(packet, &s, 6, 1, 1234567);
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "wrong_parity");
    memcpy(packet, saved, sizeof(packet)); packet[40] ^= 1;
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "wrong_padding");
    memcpy(packet, saved, sizeof(packet)); put32(packet + 24, 5);
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "out_of_range");
    memcpy(packet, saved, sizeof(packet)); put64(packet + 28, 0);
    failures += check(validate_payload(packet, &s, &epoch, &sent_ns) != 0, "missing_time");

    memcpy(packet, saved, sizeof(packet));
    struct flow f = {.path = 6, .ifindex = 79};
    f.local.sin_family = f.peer.sin_family = AF_INET;
    f.local.sin_port = htons(5201);
    f.peer.sin_port = htons(52160);
    inet_pton(AF_INET, ROOT6_IP, &f.peer.sin_addr);
    inet_pton(AF_INET, RELAY6_IP, &f.local.sin_addr);
    struct sockaddr_in source = f.peer;
    struct in_pktinfo info = {.ipi_ifindex = 79, .ipi_addr = f.local.sin_addr};
    failures += check(validate_datagram(packet, PACKET_BYTES, 0, &source,
                      sizeof(source), &info, &s, &f, &epoch, &sent_ns), "valid_tuple");
    info.ipi_ifindex = 80;
    failures += check(!validate_datagram(packet, PACKET_BYTES, 0, &source,
                      sizeof(source), &info, &s, &f, &epoch, &sent_ns), "wrong_ifindex");
    info.ipi_ifindex = 79;
    info.ipi_addr.s_addr ^= 1;
    failures += check(!validate_datagram(packet, PACKET_BYTES, 0, &source,
                      sizeof(source), &info, &s, &f, &epoch, &sent_ns), "wrong_destination");
    info.ipi_addr = f.local.sin_addr;
    source.sin_port = htons(52161);
    failures += check(!validate_datagram(packet, PACKET_BYTES, 0, &source,
                      sizeof(source), &info, &s, &f, &epoch, &sent_ns), "wrong_source_port");
    source = f.peer;
    failures += check(!validate_datagram(packet, PACKET_BYTES - 1, 0, &source,
                      sizeof(source), &info, &s, &f, &epoch, &sent_ns), "truncated_length");
    failures += check(!validate_datagram(packet, PACKET_BYTES, MSG_CTRUNC, &source,
                      sizeof(source), &info, &s, &f, &epoch, &sent_ns), "truncated_control");
    if (failures) return 1;
    puts("matched_udp_pure_vectors=passed");
    return 0;
}
