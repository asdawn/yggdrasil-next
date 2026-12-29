"""Exercise the real next-server and CUI against a fresh PostgreSQL world."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import threading
from contextlib import contextmanager

NEXT = Path(__file__).resolve().parents[1]
SERVER = NEXT / "src/server"
CUI = NEXT.parent.parent / "yggdrasil-client-cui"


@contextmanager
def running(binary, env, dsn, new):
    command = [binary, "-store", "postgres", "-listen", "127.0.0.1:0",
               "-terrain3d", NEXT / "settings/terrain3d/royalia.json"]
    if new:
        command.append("-init")
    with subprocess.Popen(command, cwd=NEXT, env=dict(env, YGG_POSTGRES_DSN=dsn),
                          stderr=subprocess.PIPE, text=True, encoding="utf-8") as server:
        log = None
        try:
            line = server.stderr.readline()
            match = re.search(r"听=(127\.0\.0\.1:\d+)", line)
            if not match or "存储=postgres" not in line:
                raise SystemExit(line or "next-server 启动失败")
            print(line.rstrip(), flush=True)
            log = threading.Thread(target=shutil.copyfileobj, args=(server.stderr, sys.stderr), daemon=True)
            log.start()
            yield match[1]
        finally:
            if server.poll() is None:
                server.terminate()
                try:
                    server.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait()
            if log is not None:
                log.join(timeout=2)


def main():
    env = dict(os.environ)
    dsn = env.pop("YGG_TEST_POSTGRES", "")
    env.pop("YGG_POSTGRES_DSN", None)
    if not dsn.strip():
        raise SystemExit("请将 YGG_TEST_POSTGRES 指向全新、可丢弃的 PostgreSQL 测试库")
    if not (CUI / "online_test.go").is_file():
        raise SystemExit("缺少同级 yggdrasil-client-cui 仓库")
    go = env.get("GO_BIN") or "go"
    with tempfile.TemporaryDirectory(prefix="ygg-pg-") as folder:
        binary = Path(folder) / ("next-server.exe" if os.name == "nt" else "next-server")
        subprocess.run([go, "build", "-mod=readonly", "-o", binary, "./cmd/next-server"],
                       cwd=SERVER, check=True, env=env)
        for new in (True, False):
            with running(binary, env, dsn, new) as addr:
                tests = [go, "test", "-mod=readonly", "-count=1", "-v",
                         "-skip" if new else "-run", "^TestRestart$", "."]
                subprocess.run(tests, cwd=CUI, check=True, timeout=300,
                               env=dict(env, CUI_TEST_ADDR=addr))


if __name__ == "__main__":
    main()
