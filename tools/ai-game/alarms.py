"""Generate synthetic-game alarms from telemetry and score outcomes afterward."""


def alarm_ticks(positive, cooldown_ticks, healthy=None):
    if healthy is not None and len(healthy) != len(positive):
        raise ValueError("reading and rearm lengths differ")
    alarms = []
    next_tick = 0
    armed = True
    clean = 0
    for tick in range(1, len(positive)):
        if not armed:
            clean = clean + 1 if healthy[tick] else 0
            armed = clean >= cooldown_ticks
        if armed and tick >= next_tick and positive[tick - 1] and positive[tick]:
            alarms.append(tick)
            next_tick = tick + cooldown_ticks
            armed = healthy is None
            clean = 0
    return alarms


def score_alarms(alarms, starts, outage, lead_ticks):
    early = [a for a in alarms if not outage[a]]
    late = len(alarms) - len(early)
    leads = []
    for start in starts:
        for index, alarm in enumerate(early):
            if start - lead_ticks <= alarm < start:
                leads.append(start - alarm)
                early.pop(index)
                break
    return leads, len(early), late
