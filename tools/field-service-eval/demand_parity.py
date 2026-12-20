"""Print frozen reference decisions for a V2 capture (sequence, score, warning)."""
import argparse
import csv
import json
import sys

from causal_demand import observations, raw


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("model")
    parser.add_argument("rf")
    args = parser.parse_args()
    model = json.loads(raw(args.model))
    output = csv.writer(sys.stdout, lineterminator="\n")
    output.writerow(("sequence", "score", "warning"))
    for seq, (features, _) in observations(args.rf).items():
        score = model["intercept"] + sum(v*c for v, c in zip(features, model["coefficients"]))
        output.writerow((seq, repr(score), int(score >= model["threshold"])))


if __name__ == "__main__":
    main()
