"""Run a deterministic simulation of current CheckRules imitation."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/ai-game"))
from simulate import make_episode

SEED = 260114
EPISODES = 2400
TICKS = 120
FIELDS = ("rssi", "noise", "busy", "retry", "failure", "tx_phy", "rx_phy",
          "goodput", "inactive", "duration")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--masked-fallback", action="store_true",
                        help="score a held-back full-counter oracle during predefined missing-counter spans")
    parser.add_argument("--seed", type=int, default=SEED, help="independent episode generation seed")
    parser.add_argument("--student-version", type=int, help="replay a specific rule-student algorithm")
    args = parser.parse_args()
    digest = hashlib.sha256()
    command = ["go", "run", "./tools/predict-v2-training", "-masked-fallback" if args.masked_fallback else "-current-rules"]
    if args.student_version is not None:
        command.extend(["-student-version", str(args.student_version)])
    with subprocess.Popen(command, cwd=ROOT, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        for episode in range(EPISODES):
            for row in make_episode(args.seed, episode, TICKS, include_raw=True):
                observation = {name: row["raw"][name] for name in FIELDS}
                # Two MAC retry regimes per scenario. In the limited-retry
                # cohort, p is the chance that a transmission needs retrying.
                # Up to three independent attempts yield E[retries] = p+p²
                # and residual frame loss p³. Offered generation stays fixed.
                retry_policy = "original"
                if episode % 4 >= 2:
                    retry_policy = "up_to_three_attempts"
                    p = observation["retry"]
                    observation["retry"] = p + p * p
                    observation["failure"] = p ** 3
                observation.update(episode=episode, tick=row["tick"], cause=row["scenario"],
                                   retry_policy=retry_policy)
                data = (json.dumps(observation, separators=(",", ":")) + "\n").encode()
                digest.update(data)
                proc.stdin.write(data)
        proc.stdin.close()
        output = proc.stdout.read()
        if proc.wait():
            raise SystemExit("Go simulation failed")
    result = json.loads(output)
    if args.masked_fallback:
        if (result["raw_observations"], result["episodes"], result["masked_rows"]) != (EPISODES*TICKS, EPISODES, EPISODES*15):
            raise ValueError("incomplete paired replay")
    else:
        validate_current(result)
    result.update(
        seed=args.seed, ticks_per_episode=TICKS, generator="tools/ai-game/simulate.py:make_episode",
        observations_sha256=digest.hexdigest(),
        builtin_bundle_sha256=hashlib.sha256((ROOT / "internal/predict/rule_student.bundle").read_bytes()).hexdigest(),
        target="current CheckRules severity", class_order=["healthy", "degrading", "failing"],
    )
    print(json.dumps(result, indent=2, sort_keys=True))



def validate_current(result):
    total = result["total"]
    assert total["raw_observations"] == EPISODES * TICKS
    assert total["episodes"] == EPISODES and all(total["scored_by_teacher_class"])
    assert sum(total["scored_by_teacher_class"]) + total["missing_rule_counter"] + total["warming_up"] == total["raw_observations"]


if __name__ == "__main__":
    main()
