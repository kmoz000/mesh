#!/usr/bin/env python3
"""Independently replay station RX byte deltas and legacy Q8.8 quantization."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
from statistics import median


def forward_delta(previous, current, bits):
    if bits not in (32, 64) or previous < 0 or current < 0:
        return None
    maximum = (1 << bits) - 1
    if previous > maximum or current > maximum:
        return None
    if current >= previous:
        return current - previous
    if previous - current > (1 << (bits - 1)):
        return (1 << bits) - previous + current
    return None  # counter reset or ambiguous backward movement


def replay(rows):
    valid = []
    censored = {}
    tx_raw_rows = sum('tx_bytes' in row for row in rows)
    for prior, current in zip(rows, rows[1:]):
        reason = None
        if (prior.get('kernel_boot_id'), prior.get('ifindex')) != (current.get('kernel_boot_id'), current.get('ifindex')):
            reason = 'identity_change'
        elif prior.get('rx_bytes_bits') != current.get('rx_bytes_bits'):
            reason = 'width_change'
        else:
            dt = current.get('uptime_ms', 0) - prior.get('uptime_ms', 0)
            if dt <= 0:
                reason = 'invalid_interval'
            elif max(prior.get('uptime_error_ms', 0), current.get('uptime_error_ms', 0)) > 10:
                reason = 'time_uncertain'
            else:
                delta = forward_delta(prior['rx_bytes'], current['rx_bytes'], current['rx_bytes_bits'])
                if delta is None:
                    reason = 'counter_reset_or_invalid'
                else:
                    legacy = current['rf']['features_q8_8'][12]
                    expected = min(256, delta * 256 // (dt * 1_000_000))
                    valid.append((delta, dt, legacy, expected))
        if reason:
            censored[reason] = censored.get(reason, 0) + 1
    rates = [delta * 1000 / dt for delta, dt, _, _ in valid]
    return {
        'rows': len(rows),
        'valid_rx_intervals': len(valid),
        'censored': censored,
        'rx_raw_positive_intervals': sum(delta > 0 for delta, _, _, _ in valid),
        'rx_raw_positive_legacy_zero': sum(delta > 0 and legacy == 0 for delta, _, legacy, _ in valid),
        'legacy_rx_bucket_mismatches': sum(legacy != expected for _, _, legacy, expected in valid),
        'rx_bytes_total_delta': sum(delta for delta, _, _, _ in valid),
        'interval_ms_total': sum(dt for _, dt, _, _ in valid),
        'rx_bytes_per_second_min': min(rates) if rates else None,
        'rx_bytes_per_second_median': median(rates) if rates else None,
        'rx_bytes_per_second_max': max(rates) if rates else None,
        'top_level_tx_raw_rows': tx_raw_rows,
        'top_level_tx_available': tx_raw_rows == len(rows) and len(rows) > 1,
    }


def verify_traffic(rows):
    """Check opt-in native counters without deriving unobserved directions."""
    checks = 0
    mismatches = []
    unpaired = 0
    traffic_rows = 0
    paired_deltas = {'tx': 0, 'rx': 0}
    rates = {'tx': 0, 'rx': 0}
    current_rx_crosschecks = 0
    for index, row in enumerate(rows):
        traffic = row.get('station_traffic')
        if not traffic:
            continue
        traffic_rows += 1
        interval = traffic.get('interval_ns', 0)
        if interval <= 0:
            mismatches.append(f'{index}:invalid_interval_ns')
            continue
        if index:
            prior = rows[index - 1]
            dt_ns = (row['uptime_ms'] - prior['uptime_ms']) * 1_000_000
            uncertainty_ns = (row.get('uptime_error_ms', 0) + prior.get('uptime_error_ms', 0) + 1) * 1_000_000
            checks += 1
            if abs(interval - dt_ns) > uncertainty_ns:
                mismatches.append(f'{index}:interval_vs_uptime')
        for direction in ('tx', 'rx'):
            item = traffic.get(direction)
            if item is None:
                continue
            delta = item['delta_bytes']
            checks += 1
            rates[direction] += 1
            expected_bps = delta * 8_000_000_000 / interval
            if abs(item['bits_per_second'] - expected_bps) > max(1e-6, expected_bps * 1e-12):
                mismatches.append(f'{index}:{direction}:rate')
            if direction == 'rx' and 'rx_bytes' in row:
                checks += 1
                current_rx_crosschecks += 1
                if item['counter_bytes'] != row['rx_bytes'] or item['counter_bits'] != row['rx_bytes_bits']:
                    mismatches.append(f'{index}:rx:raw_counter')
            prior_traffic = rows[index - 1].get('station_traffic') if index else None
            previous = prior_traffic.get(direction) if prior_traffic else None
            if previous is None:
                unpaired += 1
                continue
            checks += 1
            paired_deltas[direction] += 1
            if previous['counter_bits'] != item['counter_bits']:
                mismatches.append(f'{index}:{direction}:width_changed')
                continue
            expected_delta = forward_delta(previous['counter_bytes'], item['counter_bytes'], item['counter_bits'])
            if expected_delta is None or expected_delta != delta:
                mismatches.append(f'{index}:{direction}:delta')
    return {'traffic_rows': traffic_rows, 'arithmetic_checks': checks,
            'unpaired_first_directions': unpaired, 'paired_deltas': paired_deltas,
            'rate_checks': rates, 'current_rx_crosschecks': current_rx_crosschecks, 'mismatches': mismatches}


def selftest():
    assert forward_delta(100, 200, 32) == 100
    assert forward_delta((1 << 32) - 5, 7, 32) == 12
    assert forward_delta(200, 100, 32) is None
    assert forward_delta((1 << 32) + 1, 2, 32) is None
    sample = lambda n, t, f: {'kernel_boot_id': 'b', 'ifindex': 1, 'rx_bytes_bits': 32,
                               'rx_bytes': n, 'uptime_ms': t, 'uptime_error_ms': 0,
                               'rf': {'features_q8_8': [0] * 12 + [f]}}
    result = replay([sample(0, 0, 128), sample(10_000, 2000, 0)])
    assert result['rx_raw_positive_legacy_zero'] == 1
    assert result['legacy_rx_bucket_mismatches'] == 0
    assert result['top_level_tx_available'] is False
    r0 = sample(0, 0, 128)
    r1 = sample(10_000, 2000, 0)
    r1['station_traffic'] = {'interval_ns': 2_000_000_000,
                             'tx': {'counter_bytes': 1000, 'counter_bits': 32,
                                    'delta_bytes': 1000, 'bits_per_second': 4000.0}}
    r2 = sample(20_000, 4000, 0)
    r2['station_traffic'] = {'interval_ns': 2_000_000_000,
                             'tx': {'counter_bytes': 2000, 'counter_bits': 32,
                                    'delta_bytes': 1000, 'bits_per_second': 4000.0}}
    assert verify_traffic([r0, r1, r2])['mismatches'] == []
    r2['station_traffic']['tx']['bits_per_second'] = 3999.0
    assert verify_traffic([r0, r1, r2])['mismatches'] == ['2:tx:rate']


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('trace', type=Path)
    parser.add_argument('--selftest', action='store_true')
    args = parser.parse_args()
    if args.selftest:
        selftest()
    data = args.trace.read_bytes()
    text = gzip.decompress(data).decode() if args.trace.suffix == '.gz' else data.decode()
    rows = [json.loads(line) for line in text.splitlines() if line.strip()]
    result = replay(rows)
    result['traffic_validation'] = verify_traffic(rows)
    result['trace_sha256'] = hashlib.sha256(data).hexdigest()
    print(json.dumps(result, sort_keys=True, indent=2))


if __name__ == '__main__':
    main()
