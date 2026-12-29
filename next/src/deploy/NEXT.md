# Next 服务端 · PostgreSQL、x64 与临时 Docker 世界

从 `yggdrasil` 根目录用 Bash 和 Go 1.26.1 构建。脚本可在 Linux ARM64 上交叉编译，使用 `CGO_ENABLED=0`。每次选择新的输出目录，避免覆盖已有文件。

```sh
bash next/src/deploy/build-server.sh linux/amd64
bash next/src/deploy/build-server.sh windows/amd64
bash next/src/deploy/build-server.sh linux/arm64
```

输出目录 `builds/next-server-平台-架构/` 包含程序、`.next-root`、联机规则包与王都立体地形。运行时应以解压后的目录为当前目录，保留隐藏文件。

## PostgreSQL 世界

为每个世界准备独立、空的 PostgreSQL 数据库。建议使用专用登录角色作为该库的所有者，只授予本库所需权限。以 PostgreSQL 17 为例，管理员可在 psql 中执行以下命令。交互设置口令，不在脚本中保存。

```sql
CREATE ROLE ygg_game LOGIN;
\password ygg_game
CREATE DATABASE ygg_world OWNER ygg_game ENCODING 'UTF8';
```

从本机受保护的连接配置提供凭据。例如已为该角色配置 PostgreSQL 口令文件时，在 PowerShell 下运行以下命令。示例仅连接本机。跨机部署使用受信任的服务端证书和 `sslmode=verify-full`，不要对玩家开放数据库端口。

```powershell
$env:YGG_POSTGRES_DSN = 'host=127.0.0.1 port=5432 dbname=ygg_world user=ygg_game sslmode=disable'
Set-Location next/src/server
go run ./cmd/next-server -store postgres -world next -terrain3d ../../settings/terrain3d/royalia.json -init
```

再次启动时去掉 `-init`。启动日志应显示 `存储=postgres`。数据库连接失败、世界名不匹配、版本错误、已有服务端占用或重复初始化均拒绝启动。连接串只从环境读取。请使用直连或固定会话，避免事务级连接代理切断世界锁。启动时核对业务表、列和发号序列。缺失时拒绝启动，以免重复发放物品。运行中每 5 秒探测一次数据库会话。检测到会话断开后世界进程退出，请检查数据库并重启服务端。

- 正常关服时，在运行 `next-server` 的控制台按 Ctrl+C，或在 Linux 向该进程发送 `SIGTERM`。服务端停止监听，断开握手中及在线连接，等角色位置写入完成后再释放数据库锁。看到「存档连接已关闭」后可以重启。强制结束进程会跳过收尾，数据库已断开时只能依赖先前成功提交的进度。
- `-init` 在事务中创建 `yggdrasil_next` 模式和数据表。结构定义与 [nxstore](../server/internal/nxstore/pg.go) 一起维护。旧版 `schema_postgres.sql` 不参与初始化。
- 不带 `-savedb` 时默认 PostgreSQL。旧版启动脚本单传 `-savedb 目录` 时按文件服处理。显式 `-store postgres` 与 `-savedb` 互斥。此次创建新世界，不自动导入或更改旧 SQLite 存档。
- 恢复时请保留同一份备份中的 `idseq`。启动时检查下一个序号是否为 1 至 2⁴⁸−1 之间的整数。服务端为序号加上固定前缀后，得到的完整 ID 必须大于账号、角色、回执、物品和拆解记录中仍可查到的最大 ID。序列缺失、耗尽或回退时拒绝启动。消耗品用完后可能不再有记录，不能根据现存最大编号推算原序列。请核实备份来源并重新完整恢复，避免手动重置序列。
- 备份使用 `pg_dump -Fc -d ygg_world -f world.dump`。先在新的空数据库执行 `pg_restore --exit-on-error --no-owner -d ygg_restore world.dump`，确认恢复内容包含角色、装备和回执，再切换连接。请按实际环境指定连接用户和地址。备份含账号信息，禁止提交。
- 集成测试使用另一个全新、可丢弃的数据库。在服务端模块设置 `YGG_TEST_POSTGRES` 后运行 `go test -mod=readonly -count=1 -run Postgres -v ./internal/nxstore`。测试拒绝覆盖已有世界，不清空目标库。默认测试不访问外部数据库。
- 使用 `-http 127.0.0.1:0` 可在本机开启健康检查。启动日志的 `健康=` 字段给出实际监听地址。请求该地址的 `/healthz` 可核对构建标识和规则摘要。需要固定端口时将 0 换成端口号。如果端口已占用，服务端会释放游戏端口并报错退出。若首次初始化已成功，排除冲突后重启时去掉 `-init`。
- 端到端测试需要同级 `yggdrasil-client-cui` 仓库。为 `YGG_TEST_POSTGRES` 再指定一个全新、可丢弃的测试库，从主仓根目录执行 `python -B next/tools/verify_postgres.py`。脚本在本机执行联机测试，重启时使用默认存储，检查角色状态恢复。两次启动均校验健康检查内容，并确认第二个进程无法接管同一个世界。测试库保留供排查，脚本不删除数据。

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

## 直接运行临时 SQLite 文件服

在包目录中运行以下命令。Windows PowerShell 使用 `.\next-server.exe` 替换 `./next-server`。

```sh
./next-server -listen 127.0.0.1:54321 -terrain3d settings/terrain3d/royalia.json -store sqlite -savedb ./test-world -init
```

直接运行会创建本地 `test-world` 文件夹。仅在新目录使用 `-init`。如需随停止清空的世界，请使用上面的 Docker 命令。
