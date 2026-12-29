# Next 服务端 · x64 与临时 Docker 世界

从 `yggdrasil` 根目录用 Bash 和 Go 1.26.1 构建。脚本可在 Linux ARM64 上交叉编译，使用 `CGO_ENABLED=0`。每次选择新的输出目录，避免覆盖已有文件。

```sh
bash next/src/deploy/build-server.sh linux/amd64
bash next/src/deploy/build-server.sh windows/amd64
bash next/src/deploy/build-server.sh linux/arm64
```

输出目录 `builds/next-server-平台-架构/` 包含程序、`.next-root`、联机规则包与王都立体地形。运行时应以解压后的目录为当前目录，保留隐藏文件。

## x64 Docker 镜像

Docker 构建上下文为已打包的 Linux 目录。镜像以非 root 用户运行，包含目标平台的静态程序，不依赖基础系统。首次构建和离线导出可用以下命令。

```sh
docker build --platform linux/amd64 --network=none -t yggdrasil-next-server:aqua-20261222-amd64 builds/next-server-linux-amd64
docker image save -o builds/yggdrasil-next-server-linux-amd64.docker.tar yggdrasil-next-server:aqua-20261222-amd64
```

在另一台 x64 主机上，先用 `docker image load -i yggdrasil-next-server-linux-amd64.docker.tar` 导入。直接在构建主机上运行时，Docker 需要能执行目标架构的程序。原生 ARM64 可将上面的目标平台和目录名、标签中的 `amd64` 一起换成 `arm64`。

```sh
docker run --rm --name yggdrasil-demo --read-only \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=128m,mode=1777 \
  -p 127.0.0.1:54321:54321 -p 127.0.0.1:17781:17781 \
  yggdrasil-next-server:aqua-20261222-amd64
```

从另一终端运行 `curl http://127.0.0.1:17781/healthz`，检查输出包含 `ok build=next`。客户端连接 `127.0.0.1:54321`。运行 `docker stop yggdrasil-demo` 后，容器和 `tmpfs` 内的账号、角色、存档随之删除。示例仅向本机开放端口，使用临时测试账号。

## 直接运行

在包目录中运行以下命令。Windows PowerShell 使用 `.\next-server.exe` 替换 `./next-server`。

```sh
./next-server -listen 127.0.0.1:54321 -terrain3d settings/terrain3d/royalia.json -savedb ./test-world -init
```

直接运行会创建本地 `test-world` 文件夹。仅在新目录使用 `-init`。如需随停止清空的世界，请使用上面的 Docker 命令。
