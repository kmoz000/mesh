#!/usr/bin/env python3
"""Deterministic synthetic RF episodes for offline predictor development.

All labels come from simulated packet delivery after the feature sample. This
is deliberately not a device trace and cannot establish field accuracy.
"""

import argparse
import gzip
import io
import json
import math
import random
from contextlib import contextmanager
from pathlib import Path

SCHEMA = "wmesh-rf-v2-research-20-20261129"
FEATURES = (
    "rssi", "rssi_delta", "rssi_ema", "retry_ratio", "fail_ratio",
    "tx_phy_fraction", "rx_phy_fraction", "tx_phy_log_gbps", "rx_phy_log_gbps",
    "inactive", "tx_goodput_fraction", "rx_goodput_fraction", "busy", "noise",
    "tx_duration_fraction", "rx_duration_fraction", "tx_duration_present",
    "rx_duration_present", "width_log", "mlo_active",
)
FORMULAS = (
    "clip((rssi_dbm+100)/70)", "clip((rssi-prev_rssi)/30,-1,1)",
    "clip((ema_rssi+100)/70), ema=0.3*rssi+0.7*prior",
    "simulated_retry_fraction", "simulated_failure_fraction",
    "clip(tx_phy_gbps/simulated_phy_cap_gbps)", "clip(rx_phy_gbps/simulated_phy_cap_gbps)",
    "clip(log2(1+tx_phy_gbps)/4)", "clip(log2(1+rx_phy_gbps)/4)",
    "clip(inactive_seconds/10)", "clip(tx_goodput_gbps/simulated_phy_cap_gbps)",
    "clip(rx_goodput_gbps/simulated_phy_cap_gbps)", "simulated_busy_fraction",
    "clip((noise_dbm+110)/40)",
    "duration_fraction_or_0.5", "duration_fraction_or_0.5",
    "tx_duration_present", "rx_duration_present", "clip(log2(width_mhz/20)/4)",
    "mlo_active",
)
CAUSES = ("stable", "fade", "interference", "congestion", "abrupt_loss", "idle")
TICK_SECONDS = 2
HORIZON_TICKS = 5


def clamp(x, low=0.0, high=1.0):
    return min(high, max(low, x))


def make_episode(seed, episode_id, ticks, *, include_raw=False):
    rng = random.Random((seed << 32) ^ episode_id)
    # Each block of ten episodes contains every split, and blocks rotate
    # through causes. The held-out set therefore covers all causes.
    cause = CAUSES[(episode_id // 10) % len(CAUSES)]
    standard = 6 if rng.random() < 0.5 else 7
    width = rng.choice((20, 40, 80, 160) if standard == 6 else (20, 40, 80, 160, 320))
    streams = rng.choice((1, 2, 2, 4))
    mlo = standard == 7 and rng.random() < 0.35
    # This is a synthetic capability, never an observed PHY measurement.
    phy_cap = width / 80 * streams * (0.72 if standard == 6 else 0.96) * (1.5 if mlo else 1.0)
    base_rssi = rng.uniform(-70, -38)
    base_busy = rng.uniform(0.03, 0.3)
    event_at = rng.randrange(ticks // 4, 3 * ticks // 4)
    event_len = rng.randrange(8, 20)
    has_duration = rng.random() < 0.45
    if episode_id % 7 == 0:
        has_duration = False  # a persistent missing-counter firmware profile
    raw = []
    ema = base_rssi
    for t in range(ticks):
        age = t - event_at
        rssi = base_rssi + rng.gauss(0, 1.6)
        busy = clamp(base_busy + rng.gauss(0, 0.035))
        noise = -95 + rng.gauss(0, 2)
        hard_down = False
        if cause == "fade" and age >= -10:
            rssi -= clamp((age + 10) / 16) * rng.uniform(27, 34)
        elif cause == "interference" and -8 <= age < event_len:
            busy = clamp(busy + (age + 8) / 18 * 0.85)
            noise += clamp((age + 8) / 18) * 19
        elif cause == "congestion" and -8 <= age < event_len:
            busy = clamp(busy + (age + 8) / 18 * 0.7)
        elif cause == "abrupt_loss" and 0 <= age < event_len:
            hard_down = True
        ema = 0.3 * rssi + 0.7 * ema
        signal_quality = 1 / (1 + math.exp(-(rssi + 75) / 5))
        interference = clamp((noise + 95) / 25)
        retry = clamp(0.02 + 0.52 * (1 - signal_quality) + 0.38 * interference + 0.2 * busy)
        failure = clamp(0.002 + 0.28 * (1 - signal_quality) + 0.3 * interference)
        delivery = clamp(signal_quality * (1 - 0.55 * busy) * (1 - 0.7 * interference))
        if hard_down:
            delivery = 0.0
        # Congestion can slow throughput substantially without total outage.
        packet_loss = clamp(1 - delivery + rng.gauss(0, 0.025))
        outage = packet_loss >= 0.92
        idle = cause == "idle" and 0 <= age < event_len
        phy_fraction = clamp(0.12 + 0.88 * signal_quality * (1 - 0.65 * interference))
        tx_phy = phy_cap * phy_fraction * rng.uniform(0.92, 1.0)
        rx_phy = phy_cap * phy_fraction * rng.uniform(0.88, 1.0)
        goodput = phy_cap * delivery * (0.0 if idle else 0.6)
        inactive = (rng.uniform(4, 9) if idle else (rng.uniform(3, 7) if outage else rng.uniform(0, 0.25)))
        raw.append(dict(rssi=rssi, ema=ema, busy=busy, noise=noise, retry=retry,
                        failure=failure, tx_phy=tx_phy, rx_phy=rx_phy,
                        goodput=goodput, inactive=inactive, outage=outage,
                        duration=has_duration))
    # A qualifying traffic outage lasts at least two 2-second probes. One
    # isolated delivery miss is packet loss, not a link-down event.
    start = 0
    while start < len(raw):
        if not raw[start]["outage"]:
            start += 1
            continue
        end = start + 1
        while end < len(raw) and raw[end]["outage"]:
            end += 1
        if end - start < 2:
            raw[start]["outage"] = False
        start = end
    split = "train" if episode_id % 10 < 7 else ("dev" if episode_id % 10 < 9 else "test")
    for t, s in enumerate(raw):
        prev = raw[max(0, t - 1)]
        feature = [
            clamp((s["rssi"] + 100) / 70),
            clamp((s["rssi"] - prev["rssi"]) / 30, -1, 1),
            clamp((s["ema"] + 100) / 70), s["retry"], s["failure"],
            clamp(s["tx_phy"] / phy_cap), clamp(s["rx_phy"] / phy_cap),
            clamp(math.log2(1 + s["tx_phy"]) / 4), clamp(math.log2(1 + s["rx_phy"]) / 4),
            clamp(s["inactive"] / 10), clamp(s["goodput"] / phy_cap),
            clamp(s["goodput"] / phy_cap * rng.uniform(0.85, 1.0)),
            s["busy"], clamp((s["noise"] + 110) / 40),
            clamp(s["busy"] * s["goodput"] / phy_cap) if has_duration else 0.5,
            clamp(s["busy"] * s["goodput"] / phy_cap) if has_duration else 0.5,
            float(has_duration), float(has_duration), clamp(math.log2(width / 20) / 4), float(mlo),
        ]
        upcoming = any(r["outage"] for r in raw[t + 1:t + 1 + HORIZON_TICKS])
        row = dict(schema=SCHEMA, world_seed=seed, split=split, episode=episode_id, tick=t,
                   scenario=cause, standard=standard, width_mhz=width,
                   duration_available=has_duration, features=[round(x, 6) for x in feature],
                   outage=int(s["outage"]), imminent=int(upcoming and not s["outage"]))
        if include_raw:
            row["raw"] = s
        yield row


@contextmanager
def open_output(path):
    path.parent.mkdir(parents=True, exist_ok=True)
    if path.suffix == ".gz":
        # gzip.open records the path and wall-clock time in the header. Fix
        # both so the compressed artifact hash is reproducible across runs.
        with path.open("wb") as raw:
            with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as compressed:
                with io.TextIOWrapper(compressed, encoding="utf-8") as out:
                    yield out
    else:
        with path.open("w", encoding="utf-8") as out:
            yield out


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--episodes", type=int, default=1200)
    ap.add_argument("--ticks", type=int, default=180)
    ap.add_argument("--seed", type=int, default=20261129)
    ap.add_argument("--output", type=Path, required=True)
    args = ap.parse_args()
    if not 6 <= args.episodes <= 100000 or not 32 <= args.ticks <= 3600:
        ap.error("episodes must be 6..100000 and ticks 32..3600")
    counts = {"train": 0, "dev": 0, "test": 0, "outages": 0, "imminent": 0}
    with open_output(args.output) as out:
        for episode in range(args.episodes):
            for row in make_episode(args.seed, episode, args.ticks):
                out.write(json.dumps(row, separators=(",", ":")) + "\n")
                counts[row["split"]] += 1
                counts["outages"] += row["outage"]
                counts["imminent"] += row["imminent"]
    print(json.dumps(dict(schema=SCHEMA, seed=args.seed, episodes=args.episodes,
                          ticks=args.ticks, rows=args.episodes * args.ticks,
                          feature_names=FEATURES, counts=counts), sort_keys=True))


if __name__ == "__main__":
    main()
