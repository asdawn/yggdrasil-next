"""Validate paired target selection runs and report hourly cash components."""
import argparse
import csv
from collections import defaultdict
from pathlib import Path

from balance_audit import read_rows


CARDS = (11, 1, 2, 3, 4, 5)
BASE = {"A": 1702741, "B": 251091}
MODES = {
    "grassland.quarry": ("small", "lifeHalf", "manaQuarter", "bothLater"),
    "frostvalley.grotto": ("small", "matched", "evade"),
}
BINDINGS = {"grassland.quarry": (2, 3), "frostvalley.grotto": (3, 4)}
HOURLY = ("kills", "deaths", "actions", "switches", "coins", "sales", "hpCost",
          "mpCost", "repairs", "deathCost", "net", "xp", "warnings", "steps")


def read_runs(root):
    runs = {}
    for focus in (0, 1):
        for row in read_rows(root / f"select-{focus}" / "targets.csv"):
            zone, mode, batch = (row[k] for k in ("zone", "mode", "batch"))
            card, i = int(row["card"]), int(row["iteration"])
            key = (zone, mode, focus, batch, card, i)
            r = {k: int(v) for k, v in row.items() if k not in ("zone", "mode", "batch", "focus")}
            if (key in runs or zone not in MODES or mode not in MODES[zone] or
                    row["focus"] != ("true" if focus else "false") or batch not in BASE or
                    card not in CARDS or i < 0 or r["seed"] != BASE[batch] + i * 29 or r["policy"] != i % 3):
                raise ValueError(f"invalid or repeated trial {key}")
            if (r["ticks"] < 72000 or r["timeouts"] or r["switches"] > r["actions"] or
                    (focus and r["switches"]) or r["pickup"] != 30 * r["kills"] or
                    r["deathCost"] != r["deaths"] * (8160 if zone == "frostvalley.grotto" else 0) or
                    r["coins"] + r["sales"] - r["hpCost"] - r["mpCost"] - r["repairs"] - r["deathCost"] != r["net"]):
                raise ValueError(f"inconsistent trial {key}")
            runs[key] = r
    n = max((key[-1] for key in runs), default=-1) + 1
    if not 6 <= n <= 120 or n % 3 or len(runs) != n * 2 * len(BASE) * len(CARDS) * sum(map(len, MODES.values())):
        raise ValueError("incomplete matched trials")
    return runs


def per_hour(rows):
    ticks = sum(r["ticks"] for r in rows)
    return {k: sum(r[k] for r in rows) * 72000 / ticks for k in HOURLY}


def binding_summary(root, trials):
    groups = defaultdict(list)
    missing = {
        (zone, focus, batch, card, i, slot)
        for zone, mode, focus, batch, card, i in trials
        if mode == "small" and card == BINDINGS[zone][0]
        for slot in range(1, BINDINGS[zone][1] + 1)
    }
    count = len(missing)
    for focus in (0, 1):
        for row in read_rows(root / f"select-{focus}" / "target-skills.csv"):
            zone, batch = row["zone"], row["batch"]
            r = {k: int(v) for k, v in row.items() if k not in ("zone", "batch", "focus")}
            card, i, bound = r["card"], r["iteration"], r["bound"]
            key = (zone, focus, batch, card, i, bound)
            expected = trials.get((zone, "small", focus, batch, card, i))
            if (key not in missing or r["seed"] != expected["seed"] or
                    row["focus"] != ("true" if focus else "false") or
                    not 0 <= r["hits"] <= r["commits"] <= r["attempts"] or
                    r["ticks"] < 72000 or r["timeouts"]):
                raise ValueError(f"invalid fixed binding {key}")
            missing.remove(key)
            groups[zone, focus, card, bound].append(r)
    if missing:
        raise ValueError("incomplete fixed bindings")
    fields = ("kills", "deaths", "basic", "attempts", "commits", "hits", "mana", "hpCost", "mpCost", "net")
    with (root / "binding-summary.csv").open("w", encoding="utf-8", newline="") as stream:
        out = csv.writer(stream, lineterminator="\n")
        out.writerow(("zone", "focus", "card", "bound", "trials", *fields))
        for key, rows in sorted(groups.items()):
            ticks = sum(r["ticks"] for r in rows)
            out.writerow((*key, len(rows), *(f"{sum(r[k] for r in rows) * 72000 / ticks:.3f}" for k in fields)))
    print("verified fixed bindings", count)


def check_reference(trials, path):
    remaining = {(zone, card) for zone in MODES for card in CARDS}
    for row in read_rows(path):
        zone, card = row["zone"], int(row["card"])
        if (zone, card) not in remaining or row["character"] != row["zoneLevel"]:
            continue
        data = [trials[zone, "small", 0, "A", card, i] for i in range(6)]
        sums = {k: sum(r[k] for r in data) for k in data[0]}
        sums["potions"] = sums["hpCost"] + sums["mpCost"]
        sums["repairs"] += sums["deathCost"]
        for k in ("kills", "deaths", "packs", "coins", "sales", "potions", "repairs", "net", "xp"):
            if int(row[k]) != sums[k]:
                raise ValueError(f"reference mismatch {zone}, card {card}, {k}")
        remaining.remove((zone, card))
    if remaining:
        raise ValueError(f"missing references {remaining}")


def summary(root, reference=None):
    runs = read_runs(root)
    if reference:
        check_reference(runs, reference)
    groups = defaultdict(list)
    for (zone, mode, focus, batch, card, i), row in runs.items():
        key = zone, mode, focus
        groups[(*key, "all", card)].append(row)
        groups[(*key, batch if i < 6 else "extra", card)].append(row)
    with (root / "target-summary.csv").open("w", encoding="utf-8", newline="") as stream:
        out = csv.writer(stream, lineterminator="\n")
        out.writerow(("zone", "mode", "focus", "sample", "card", "trials", *HOURLY, "spreadPct"))
        for zone, modes in MODES.items():
            for mode in modes:
                for focus in (0, 1):
                    for sample in ("A", "B", "extra", "all"):
                        key = (zone, mode, focus, sample)
                        if (*key, CARDS[0]) not in groups:
                            continue
                        rates = {card: per_hour(groups[(*key, card)]) for card in CARDS}
                        cash = [r["net"] for r in rates.values()]
                        spread = (max(cash) / min(cash) - 1) * 100
                        for card, r in rates.items():
                            out.writerow((*key, card, len(groups[(*key, card)]), *(f"{r[k]:.3f}" for k in HOURLY), f"{spread:.3f}"))
    print("verified target selection trials", len(runs))
    binding_summary(root, runs)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("--reference", type=Path)
    args = parser.parse_args()
    summary(args.root, args.reference)
