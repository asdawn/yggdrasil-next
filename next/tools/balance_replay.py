"""Replay the PC field balance study in a fresh directory, without player saves.

The small default run is for checking the pipeline. Use --full for the report's
sample sizes. --search additionally ranks numerical candidates in separate CSVs.
"""
import argparse
from datetime import datetime
import os
from pathlib import Path
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[1]


def run(output, pattern, **options):
    env = {k: v for k, v in os.environ.items() if not k.startswith("BALANCE_")}
    env["BALANCE_OUT"] = str(output)
    env.update({"BALANCE_" + key: str(value) for key, value in options.items()})
    print("Running", pattern, options, flush=True)
    subprocess.run([os.getenv("GO_BIN", "go"), "test", "./internal/gate",
                    "-run", "^Test(" + pattern + ")$", "-v", "-count=1", "-timeout=120m"],
                   cwd=ROOT / "src/server", env=env, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--full", action="store_true", help="Use the full independent sample sizes")
    parser.add_argument("--search", action="store_true", help="Also run the offline tuning studies")
    parser.add_argument("--out", type=Path, help="New output directory. Default: doc/balance/replay-<time>")
    args = parser.parse_args()
    output = (args.out or ROOT / "doc/balance" / datetime.now().strftime("replay-%Y%m%d-%H%M%S")).resolve()
    if output.exists():
        parser.error(f"choose a new directory to preserve prior results: {output}")
    output.mkdir(parents=True)
    print("Results:", output, flush=True)
    full = args.full
    run(output, "BalanceLab|EnduranceLab|LootLab|HourLab|CircuitLab|AllGradeRolls|CoinTaper",
        CONFIRM=1, HOURS=72 if full else 6, CIRCUITS=24 if full else 2)
    run(output, "CampaignLab", CONFIRM=1, TRIPS=24 if full else 3)
    run(output, "BalanceSoak", CONFIRM=1, SEEDS=48 if full else 2)
    run(output, "SocketStudy|WindCheck", SOCKETS=36 if full else 2, WIND=360 if full else 18)
    run(output, "StarterHourLab", STARTERS=1, HOURS=90 if full else 18)
    subprocess.run([sys.executable, "-B", "tools/balance_audit.py", str(output), "--full", "--starters"],
                   cwd=ROOT, check=True)
    subprocess.run([sys.executable, "-B", "tools/balance_report.py", str(output)], cwd=ROOT, check=True)
    print("Report:", output / "index.html", flush=True)
    if args.search:
        study = output / "candidates"
        run(study, "TuneLab|RotationSearch")
        run(study, "RecoverySearch", RECOVERY=16 if full else 2)
        run(study, "PerformanceSearch", SEARCH=12 if full else 6)
        run(study, "ThroneTrial", THRONE=1)
        for pattern in ("ShoalSearch", "ReefSearch"):
            run(study, pattern, SHOAL=6)
        for long in (0, 1):
            run(study / ("long" if long else "short"), "TideTrial",
                TIDE=6 if full else 3, TIDE_LONG=long)


if __name__ == "__main__":
    main()
