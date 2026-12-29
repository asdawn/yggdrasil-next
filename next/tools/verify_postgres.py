"""Exercise the real next-server and CUI against a fresh PostgreSQL world."""
from http.client import HTTPConnection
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


def check_health(port, rules):
    conn = HTTPConnection("127.0.0.1", port, timeout=3)
    try:
        conn.request("GET", "/healthz")
        response = conn.getresponse()
        body = response.read(256)
        digest = re.fullmatch(rb"ok build=next rules=([0-9a-f]{64})\n", body)
        if response.status != 200 or not digest or not digest[1].startswith(rules.encode("ascii")):
            raise SystemExit("健康检查未通过或规则摘要与服务端不一致")
    finally:
        conn.close()


def check_exclusive(binary, env):
    # Same database but independent ports. A bind failure isn't a lease test.
    other = subprocess.run([binary, "-store", "postgres", "-listen", "127.0.0.1:0", "-http", "127.0.0.1:0"],
                           cwd=NEXT, env=env, capture_output=True, timeout=20)
    if other.returncode != 1 or "PostgreSQL 世界已被占用".encode() not in other.stderr:
        raise SystemExit("第二个进程未按预期被 PostgreSQL 世界锁拒绝")
    print("POSTGRES EXCLUSIVE PASS", flush=True)


@contextmanager
def running(binary, env, dsn, new):
    command = [binary, "-listen", "127.0.0.1:0", "-http", "127.0.0.1:0",
               "-terrain3d", NEXT / "settings/terrain3d/royalia.json"]
    # Initialize explicitly. The restart also checks the default backend.
    if new:
        command.extend(["-store", "postgres", "-init"])
    server_env = dict(env, YGG_POSTGRES_DSN=dsn)
    with subprocess.Popen(command, cwd=NEXT, env=server_env,
                          stderr=subprocess.PIPE, text=True, encoding="utf-8") as server:
        log = None
        try:
            line = server.stderr.readline()
            match = re.search(r"听=(127\.0\.0\.1:\d+)", line)
            health = re.search(r"健康=127\.0\.0\.1:(\d+)", line)
            rules = re.search(r"规则=([0-9a-f]{16})", line)
            if not match or not health or not rules or "存储=postgres" not in line:
                raise SystemExit(line or "next-server 启动失败")
            print(line.rstrip(), flush=True)
            log = threading.Thread(target=shutil.copyfileobj, args=(server.stderr, sys.stderr), daemon=True)
            log.start()
            check_health(int(health[1]), rules[1])
            check_exclusive(binary, server_env)
            yield match[1]
            check_health(int(health[1]), rules[1])
            print("POSTGRES HEALTH PASS", flush=True)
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
