// 从任意脚本文件往上找 next 工程根（含 .next-root）。
import { existsSync } from "node:fs";
import path from "node:path";

export function repoRoot(fromFile) {
  let dir = path.dirname(fromFile);
  for (;;) {
    if (existsSync(path.join(dir, ".next-root"))) return dir;
    const up = path.dirname(dir);
    if (up === dir) throw new Error("next project root (.next-root) not found from " + fromFile);
    dir = up;
  }
}

/** 单体仓库根（含 .git），用于 builds/toolchain 等共享目录。 */
export function gitRoot(fromFile) {
  let dir = path.dirname(fromFile);
  for (;;) {
    if (existsSync(path.join(dir, ".git"))) return dir;
    const up = path.dirname(dir);
    if (up === dir) throw new Error("git root not found from " + fromFile);
    dir = up;
  }
}
