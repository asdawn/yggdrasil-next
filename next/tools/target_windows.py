"""Report disjoint tests, overlapping sensitivity checks and skill policies separately."""
import argparse
import csv
from pathlib import Path

from target_balance import BASE, CARDS, HOURLY, MODES, per_hour, read_runs


def policy_report(root, runs, size):
    with (root / "target-policies.csv").open("w", encoding="utf-8", newline="") as stream:
        out = csv.writer(stream, lineterminator="\n")
        out.writerow(("zone", "focus", "policy", "card", "runs", "lowCard", "highCard", "spreadPct", *HOURLY))
        for zone in MODES:
            for focus in (0, 1):
                for policy in range(3):
                    rates = {}
                    for card in CARDS:
                        rows = [runs[zone, "small", focus, batch, card, i]
                                for batch in BASE for i in range(policy, size, 3)]
                        rates[card] = per_hour(rows)
                    low = min(CARDS, key=lambda c: rates[c]["net"])
                    high = max(CARDS, key=lambda c: rates[c]["net"])
                    if rates[low]["net"] <= 0:
                        raise ValueError(f"nonpositive net at {zone} {focus} policy {policy}")
                    spread = 100 * (rates[high]["net"] / rates[low]["net"] - 1)
                    for card, stats in rates.items():
                        out.writerow((zone, focus, policy, card, len(BASE)*size//3, low, high,
                                      f"{spread:.5f}", *(f"{stats[k]:.4f}" for k in HOURLY)))


def windows(root, runs, size, rolling):
    # Rolling windows share five of six runs with their neighbours. Keep
    # these diagnostics separate from the original disjoint acceptance set.
    name = "target-rolling" if rolling else "target-windows"
    starts = range(0, size-5, 1 if rolling else 6)
    with (root / f"{name}.csv").open("w", encoding="utf-8", newline="") as stream:
        out = csv.writer(stream, lineterminator="\n")
        out.writerow(("zone", "focus", "batch", "firstIteration", "lastIteration",
                      "lowCard", "highCard", "lowNet", "highNet", "spreadPct",
                      "lowKills", "lowDeaths", "lowHpCost", "lowDeathCost", "over20Pct"))
        for zone in MODES:
            for focus in (0, 1):
                misses = 0
                for batch in BASE:
                    for start in starts:
                        rates = {}
                        for card in CARDS:
                            rows = [runs[zone, "small", focus, batch, card, i]
                                    for i in range(start, start+6)]
                            rates[card] = per_hour(rows)
                        low = min(CARDS, key=lambda c: rates[c]["net"])
                        high = max(CARDS, key=lambda c: rates[c]["net"])
                        lo, hi = rates[low], rates[high]
                        if lo["net"] <= 0:
                            raise ValueError(f"nonpositive net at {zone} {focus} {batch} {start}")
                        spread = 100 * (hi["net"] / lo["net"] - 1)
                        misses += spread > 20
                        out.writerow((zone, focus, batch, start, start+5, low, high,
                                      f"{lo['net']:.3f}", f"{hi['net']:.3f}", f"{spread:.5f}",
                                      *(f"{lo[k]:.3f}" for k in ("kills", "deaths", "hpCost", "deathCost")),
                                      int(spread > 20)))
                print(name, zone, "focus", focus, "above 20%", misses, "of", len(BASE)*len(starts))


def summary(root):
    runs = read_runs(root)
    size = max(k[-1] for k in runs) + 1
    if size % 6:
        raise ValueError("each batch must contain whole six-seed windows")
    windows(root, runs, size, rolling=False)
    windows(root, runs, size, rolling=True)
    policy_report(root, runs, size)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    summary(parser.parse_args().root)
