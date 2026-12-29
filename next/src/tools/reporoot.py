"""从本文件往上找 next 工程根（含 .next-root）。"""
from pathlib import Path


def repo_root() -> Path:
    here = Path(__file__).resolve()
    for p in [here.parent, *here.parents]:
        if (p / ".next-root").is_file():
            return p
    raise SystemExit("next project root (.next-root) not found")


def git_root() -> Path:
    here = Path(__file__).resolve()
    for p in [here.parent, *here.parents]:
        if (p / ".git").exists():
            return p
    return repo_root()
