# 遗迹传说 · 设定与服务器

[0.1.0-beta.1 客户端清单与联机说明](next/doc/Beta_1.md)

从[跨仓库开发索引](REPOSITORIES.md)查找项目、克隆地址、旧路径和联调命令。工具可读取 [repositories.json](repositories.json)。在 VS Code 或 Cursor 中打开 [yggdrasil.code-workspace](yggdrasil.code-workspace) 可同时浏览八个仓库。

| 仓库 | 职责 | 相对主仓库 | 入口 |
| --- | --- | --- | --- |
| [yggdrasil-next](https://github.com/asdawn/yggdrasil-next) | 设定、索引、协议与服务端 | `.` | `next/src/server` |
| [yggdrasil-current](https://github.com/asdawn/yggdrasil-current) | 旧版 P6 独立工程 | `../yggdrasil-current` | `src/server` |
| [yggdrasil-client-esp](https://github.com/asdawn/yggdrasil-client-esp) | ESP32 固件和桌面模拟器 | `../yggdrasil-client-esp` | `platformio.ini` |
| [yggdrasil-client-cui](https://github.com/asdawn/yggdrasil-client-cui) | 终端客户端和截图 | `../yggdrasil-client-cui` | `play.py` |
| [yggdrasil-client-3d](https://github.com/asdawn/yggdrasil-client-3d) | Godot 3D、共用图形客户端、音画素材和模型 | `../yggdrasil-client-3d` | `next/client/3d/project.godot` |
| [yggdrasil-client-android](https://github.com/asdawn/yggdrasil-client-android) | Android 横屏触控、联机入口与 Godot 资源适配 | `../yggdrasil-client-android` | `mobile/start.tscn` |
| [yggdrasil-client-atv](https://github.com/asdawn/yggdrasil-client-atv) | Android TV 遥控器操作、电视启动入口与打包 | `../yggdrasil-client-atv` | `remote/pad.gd` |
| [yggdrasil-art](https://github.com/asdawn/yggdrasil-art) | 美术原稿、模型和设定图 | ../yggdrasil-art | [美术索引](https://github.com/asdawn/yggdrasil-art#readme) |

## 先读设定

[设定总览](next/README.md) · [世界与地图](next/01_世界与地图.md) · [灵魂与迁移](next/02_灵魂与迁移.md) · [职业与战斗](next/03_职业与战斗.md) · [战利品与经济](next/04_战利品与经济.md) · [同服生活与终局](next/05_同服生活与终局.md) · [界面与操作](next/06_界面与操作.md)

- [联机规则表](next/settings/dataspec_next/)与[立体地形](next/settings/terrain3d/)供同版本服务端与客户端使用。
- [职业与转职图鉴](next/doc/careers/README.md)是下一版设计。现行封测服的角色规则见[职业与战斗](next/03_职业与战斗.md)。
- [世界图册](next/doc/world/README.md) · [平衡报告](next/doc/balance/README.md) · [系统架构](next/doc/01_系统架构.md) · [开发指导](next/开发指导/README.md) · [执行记录](next/执行记录/索引.md)

## 构建与部署

[Linux / Windows x64 交叉编译与临时 Docker 世界](next/src/deploy/NEXT.md) · [构建脚本](next/src/deploy/build-server.sh) · [Dockerfile](next/src/deploy/Dockerfile)

## 本机启动

主仓库可独立运行服务器。使用 Go 1.26.1 和独立 PostgreSQL 数据库，进程从环境变量 `YGG_POSTGRES_DSN` 读取连接参数。首次创建世界使用 `-init`，复用原世界时去掉该选项。详见[准备数据库与备份](next/src/deploy/NEXT.md#postgresql-世界)。

```sh
cd next/src/server
go run ./cmd/next-server -listen 127.0.0.1:54321 -store postgres -terrain3d ../../settings/terrain3d/royalia.json -init
```

旧的单机验证脚本指定 `-savedb` 时仍使用独立 SQLite 文件。需要测试 PostgreSQL 时，保持上述服务端运行，在另一个终端进入所选客户端仓库根目录。每行命令对应一个客户端。

```sh
# yggdrasil-client-cui
python3 -B play.py --server 127.0.0.1:54321
# yggdrasil-client-esp
python3 -B sim/play.py --server 127.0.0.1:54321
# yggdrasil-client-3d
python3 -B next/tools/play_3d.py --server 127.0.0.1:54321
```

旧版 `yggdrasil-current` 自带服务端和数据。PC 3D、终端、ESP32 和 Android 共用本仓库的服务器。Android 当前只检查源码，尚未编译。

## 获取源码

在同一个父目录按需克隆。主仓库 `yggdrasil-next` 克隆到 `yggdrasil`，Android 还需要同级 3D 客户端仓库，用于复用联机场景和资源。已有主仓库时，只需克隆所需客户端。

```sh
git clone --branch master https://github.com/asdawn/yggdrasil-next.git yggdrasil
git clone --branch master https://github.com/asdawn/yggdrasil-current.git
git clone --branch master https://github.com/asdawn/yggdrasil-client-esp.git
git clone --branch master https://github.com/asdawn/yggdrasil-client-cui.git
git clone --branch master https://github.com/asdawn/yggdrasil-client-3d.git
git clone --branch master https://github.com/asdawn/yggdrasil-client-android.git
git clone --branch master --recurse-submodules --shallow-submodules https://github.com/asdawn/yggdrasil-client-atv.git
git clone --branch master https://github.com/asdawn/yggdrasil-art.git
```

已使用拆分后的主仓库时，在原工作目录执行 `git remote set-url origin https://github.com/asdawn/yggdrasil-next.git`，再执行 `git fetch origin`。使用 SSH 时可改用 `git@github.com:asdawn/yggdrasil-next.git`。

如果仍使用拆分前的工作副本，请在空目录重新克隆，再将尚未提交的修改按[路径对照表](REPOSITORIES.md#旧路径对照)迁入各自的仓库。
