"""Audit numerical PC solo runs, keeping hero recovery and sex blocks separate.

Usage: python -B tools/balance_audit.py doc/balance/pass3
No server, user profile or remote data is opened.
"""
import argparse
import csv
from collections import defaultdict
from pathlib import Path
from statistics import fmean
from random import Random
import math


def read_rows(path):
    with path.open(encoding="utf-8-sig", newline="") as stream:
        for n, row in enumerate(csv.DictReader(stream), start=2):
            if None in row or None in row.values():
                raise ValueError(f"{path}:{n} incomplete record")
            yield row


def quantile(values, p):
    return sorted(values)[math.ceil(len(values) * p) - 1]


def ratio(means):
    if min(means) <= 0:
        raise ValueError("nonpositive block mean")
    return max(means) / min(means)


def paired(data, metric):
    # Keep the role columns in a seed together when resampling.
    samples = [[arm[job][metric] for job in (1, 2, 3)] for arm in data.values()]
    mu = [fmean(col) for col in zip(*samples)]
    if min(mu) <= 0:
        return [None, None, None]
    rng = Random(900007)
    draws = []
    for _ in range(1000):
        re = rng.choices(samples, k=len(samples))
        means = [sum(col) for col in zip(*re)]
        draws.append(ratio(means) if min(means) > 0 else math.inf)
    return [round(x, 4) for x in (ratio(mu), quantile(draws, 0.025), quantile(draws, 0.975))]


def merged_hours(root, name):
    """Override only the maximum-level cohort when an exact rerun exists."""
    cohort = root / "cap" / name
    if not cohort.exists():
        yield from read_rows(root / name)
        return
    fields = ("start", "sex", "pair", "seed", "job", "policy", "order", "segment", "kind")
    rerun = {}
    for row in read_rows(cohort):
        key = tuple(row[f] for f in fields)
        if row["start"] != "200" or key in rerun:
            raise ValueError("invalid max-level block")
        rerun[key] = row
    for row in read_rows(root / name):
        if row["start"] == "200":
            key = tuple(row[f] for f in fields)
            if key not in rerun:
                raise ValueError("incomplete max-level replacement")
            row = rerun.pop(key)
        elif int(row["endLevel"]) >= 192:
            raise ValueError("replay the earlier cohort in reach of level 197")
        yield row
    if rerun:
        raise ValueError("unexpected max-level seeds")


def audit_hours(root, starters=False):
    prefix = "starter_" if starters else ""
    paired_build = 99 if starters else 31
    records = defaultdict(dict)
    for row in merged_hours(root, prefix + "hours.csv"):
        start, sex, pair, seed, job, segment = (int(row[key]) for key in ("start", "sex", "pair", "seed", "job", "segment"))
        if starters and pair:
            if pair != PAIRS[job]:
                raise ValueError("incorrect starter assignment")
            pair = paired_build
        arm = records[start, sex, pair, seed, job]
        if segment in arm or segment not in (1, 2, 3) or row["kind"] != row["order"][segment - 1]:
            raise ValueError("duplicate or mismatched segment")
        amount = {k: int(row[k]) for k in ("xp", "coins", "reference", "consumed", "repair", "yield", "sales", "bought", "etch", "netCash", "kills", "downs")}
        if amount["yield"] != amount["coins"] + amount["reference"] - amount["consumed"] - amount["repair"]:
            raise ValueError("reference ledger mismatch")
        if amount["netCash"] != amount["coins"] + amount["sales"] - amount["bought"] - amount["repair"] - amount["etch"]:
            raise ValueError("cash ledger mismatch")
        arm[segment] = row, amount
    blocks = defaultdict(lambda: defaultdict(dict))
    for (lv, sex, pair, seed, job), arm in sorted(records.items()):
        if len(arm) != 3 or set(x[0]["kind"] for x in arm.values()) != set("ABC"):
            raise ValueError("incomplete route")
        total = {key: sum(value[key] for _, value in arm.values()) for key in arm[1][1]}
        total["gap"] = max(int(row["gap"]) for row, _ in arm.values())
        total["order"] = arm[1][0]["order"]
        total["policy"] = arm[1][0]["policy"]
        blocks[lv, sex, pair][seed][job] = total
    if not blocks:
        raise ValueError("no blocks")
    expected = {(lv, sex, pair) for lv in (35, 80, 120, 140, 165, 180, 200)
                for sex in (1, 2) for pair in (0, paired_build)}
    if set(blocks) != expected or len({frozenset(d) for d in blocks.values()}) != 1:
        raise ValueError("incomplete hour strata")
    comparisons, summary = [], []
    for (lv, sex, pair), data in blocks.items():
        jobs = [1, 2, 3] + ([90] if sex == 2 else [])
        for arm in data.values():
            if set(arm) != set(jobs) or len({(a["order"], a["policy"]) for a in arm.values()}) != 1:
                raise ValueError("incomplete or mismatched role pair")
        rx = paired(data, "xp") if lv < 200 else [None] * 3
        ry = paired(data, "yield")
        comparisons.append([lv, sex, pair, len(data), *rx, *ry])
        for job in jobs:
            rows = [arm[job] for arm in data.values()]
            means = [round(fmean(a[key] for a in rows), 2) for key in ("xp", "yield", "netCash", "coins", "reference", "consumed", "repair", "downs", "kills")]
            tails = [quantile([a[key] for a in rows], p) for key in ("xp", "yield", "downs") for p in (0.50, 0.95)]
            summary.append([lv, sex, pair, job, len(data), *means, *tails, max(a["gap"] for a in rows), sum(a["netCash"] < 0 for a in rows)])

    summarize(root, prefix + "roles.csv", "start sex pair job seeds xp yield netCash coins reference consumed repair deaths kills xp50 xp95 yield50 yield95 deaths50 deaths95 gap losingHours", summary)
    summarize(root, prefix + "ratios.csv", "start sex pair seeds rx rxLow rxHigh ry ryLow ryHigh", comparisons)
    print("complete single-role hours", len(records), "matched blocks", len(comparisons))
    for idx, label, threshold in ((4, "experience", 1.15), (7, "yield", 1.20)):
        rows = [r for r in comparisons if idx != 4 or r[0] < 200]
        valid = [r for r in rows if r[idx] is not None]
        inside = sum(r[idx] <= threshold for r in valid)
        print(label, "point estimate within target", inside, "/", len(rows), "nonpositive blocks", len(rows) - len(valid))
        if valid:
            worst = max(valid, key=lambda r: r[idx])
            print("largest ratio", worst[idx], "level / sex / pair", worst[:3])


PAIRS = {1: 33, 2: 35, 3: 31, 90: 33}
CAMPAIGN_PAIRS = {**PAIRS, 11: 33, 4: 35, 5: 31, 25: 33}


def summarize(root, name, columns, rows):
    with (root / name).open("w", encoding="utf-8", newline="") as stream:
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(columns.split())
        writer.writerows(rows)


def audit_campaign(root):
    """Check cumulative cash and milestones before averaging completed trips."""
    paths = defaultdict(dict)
    for row in read_rows(root / "campaign.csv"):
        rec = {k: (float(v) if k == "hours" else int(v)) for k, v in row.items()}
        job, pair, seed = (rec[k] for k in ("job", "pair", "seed"))
        if job not in CAMPAIGN_PAIRS or pair not in (0, CAMPAIGN_PAIRS[job]):
            raise ValueError("unknown build")
        path = paths[job, pair, seed]
        lv = rec["checkpoint"]
        if lv in path or rec["level"] < lv or rec["level"] > 200:
            raise ValueError(f"invalid milestone: {job}, {pair}, {seed}, {lv}")
        if rec["wallet"] < 0 or rec["wallet"] != rec["coins"] + rec["sales"] - rec["purchases"] - rec["repairs"] - rec["etchFees"]:
            raise ValueError(f"campaign ledger mismatch: {job}, {pair}, {seed}, {lv}")
        if "recyclable" in rec and (not 0 <= rec["recyclable"] <= rec["retired"]
                                   or not 0 <= rec["boundYield"] <= rec["dustYield"]
                                   or not rec["recyclable"] <= rec["dustYield"] <= 12 * rec["recyclable"]):
            raise ValueError("inconsistent salvage quantities")
        path[lv] = rec
    if not paths:
        raise ValueError("empty campaign file")
    for key, path in paths.items():
        if sorted(path) != list(range(5, 201, 5)):
            raise ValueError(f"incomplete campaign: {key}")
        for k in ("hours", "packs", "kills", "deaths", "visits", "sales", "purchases", "repairs", "etchFees", "coins", "retired", "etchedPairs"):
            values = [path[lv][k] for lv in sorted(path)]
            if values != sorted(values):
                raise ValueError(f"counter decreased: {k}, {key}")
    summary = []
    keys = ("hours deaths wallet visits shortages breaks timeouts newEquipment etchedPairs "
            "retired recyclable dustYield boundYield purchases repairs etchFees")
    policies = defaultdict(set)
    for (job, pair, seed), path in paths.items():
        policies[seed].update(r["policy"] for r in path.values())
    if any(len(p) != 1 for p in policies.values()):
        raise ValueError("mismatched campaign policy")
    seeds = sorted(policies)
    # Keep the four-card historical reports readable. If an expanded card
    # occurs, require every expanded card with the same paired seed set.
    expected = CAMPAIGN_PAIRS if any(job not in PAIRS for job, _, _ in paths) else PAIRS
    for job, build in expected.items():
        for pair in (0, build):
            if any((job, pair, seed) not in paths for seed in seeds):
                raise ValueError("unpaired campaign seed")
            rows = [paths[job, pair, seed][200] for seed in seeds]
            means = [round(fmean(r[k] for r in rows), 3) if k in rows[0] else None for k in keys.split()]
            tails = [quantile([r[k] for r in rows], p) for k in ("hours", "deaths") for p in (0.50, 0.95)]
            summary.append([job, pair, len(rows), *means, *tails])
    summarize(root, "journeys.csv", "job pair seeds " + keys + " hours50 hours95 deaths50 deaths95", summary)
    print("completed campaigns", len(paths), "verified milestones", len(paths) * 40)


def audit_circuits(root):
    combos = {}
    for row in read_rows(root / "circuits.csv"):
        zone, job = row["zone"], int(row["job"])
        lv, base = int(row["character"]), int(row["zoneLevel"])
        if lv not in (base, base + 40) or lv > 200 or job not in PAIRS or (zone, lv, job) in combos:
            raise ValueError("invalid terrain comparison")
        combos[zone, lv, job] = row
        net = int(row["coins"]) + int(row["sales"]) - int(row["potions"]) - int(row["repairs"])
        minutes = float(row["minutes"])
        if minutes < 60 * int(row["seeds"]) or net != int(row["net"]) or not math.isclose(
                net * 60 / minutes, float(row["netPerHour"]), rel_tol=1e-6, abs_tol=0.0001):
            raise ValueError(f"terrain ledger mismatch: {zone}, {lv}, {job}")
        if int(row["visited"]) > int(row["groups"]):
            raise ValueError("invalid terrain coverage")
    zones = {row["zone"]: int(row["zoneLevel"]) for row in combos.values()}
    expected = {(z, lv, job) for z, b in zones.items() for lv in (b, b+40) if lv <= 200 for job in PAIRS}
    if set(combos) != expected or len(zones) != 23:
        raise ValueError("incomplete terrain coverage")
    for offset in (0, 40):
        selected = [r for (zone, lv, _), r in combos.items() if lv == zones[zone] + offset]
        cash = [float(r["netPerHour"]) for r in selected]
        print("terrain level offset", offset, "rows", len(cash), "hours (>=", sum(int(r["seeds"]) for r in selected),
              ") net mean/min", round(fmean(cash)), round(min(cash)), "incomplete visits",
              sum(int(r["visited"]) != int(r["groups"]) for r in selected))


def audit_stress(root):
    blocks = defaultdict(dict)
    for row in read_rows(root / "stress.csv"):
        job, pair, variant, start = (int(row[k]) for k in ("job", "pair", "variant", "levelFrom"))
        block = blocks[job, pair, variant]
        if start in block or int(row["levelTo"]) != start + 4 or int(row["groups"]) != int(row["runs"]) * 32:
            raise ValueError("inconsistent stress sample")
        block[start] = row
    versions = {v for _, _, v in blocks}
    if not versions or set(blocks) != {(j, p, v) for j, b in PAIRS.items() for p in (0, b) for v in versions}:
        raise ValueError("missing stress counterpart")
    totals = []
    keys = "runs groups kills downs lossRuns timeouts net potions repair s1 s2 s3 s4"
    for key, block in sorted(blocks.items()):
        if sorted(block) != list(range(1, 201, 5)):
            raise ValueError("incomplete stress levels")
        v = {k: sum(int(r[k]) for r in block.values()) for k in keys.split()}
        casts = [v[k] for k in ("s1", "s2", "s3", "s4")]
        totals.append([*key, *v.values(), round(v["downs"]/v["groups"], 5),
                       round(v["lossRuns"]/v["runs"], 5), round(max(casts)/max(1, sum(casts)), 5)])
    summarize(root, "streaks.csv", "job pair variant " + keys + " downsPerGroup lossRate topShare", totals)
    print("stress runs", sum(r[3] for r in totals), "packs", sum(r[4] for r in totals))


if __name__ == "__main__":
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("root", type=Path)
    ap.add_argument("--full", action="store_true", help="Also require complete campaign, terrain and stress CSVs")
    ap.add_argument("--starters", action="store_true", help="Check starter_hours.csv and save separate starter summaries")
    ap.add_argument("--campaign-only", action="store_true", help="Verify just campaign.csv and write journeys.csv")
    args = ap.parse_args()
    if args.campaign_only:
        if args.full or args.starters:
            ap.error("--campaign-only is a standalone check")
        audit_campaign(args.root)
        raise SystemExit(0)
    audit_hours(args.root)
    if args.starters:
        audit_hours(args.root, starters=True)
    if args.full:
        audit_campaign(args.root)
        audit_circuits(args.root)
        audit_stress(args.root)
