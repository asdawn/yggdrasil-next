# 跨仓库开发索引

八个仓库各自维护 `master`。在同一个父目录下，将主仓库 `yggdrasil-next` 克隆到 `yggdrasil`，其余仓库保留默认目录名。客户端脚本按同级目录名称查找 `yggdrasil/next`。只开发服务器时下载主仓库即可。开发客户端时下载主仓库和对应的客户端。Android 还需同级 3D 仓库提供共用的场景和资源。旧版 current 可单独使用。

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

## 克隆地址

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

使用 SSH 时可从 [repositories.json](repositories.json) 读取每个条目的 `ssh` 字段。主仓库的 `directory` 字段指定本地克隆目录名，其他仓库使用 `name`。IDE 打开 [yggdrasil.code-workspace](yggdrasil.code-workspace) 后，每个文件夹对应一个 Git 根目录。仅下载部分仓库时也可将所需文件夹分别加入 IDE。

## 美术工作流

正常运行客户端只需主仓库与 3D 仓库。需要原画、未部署的模型或制作资料时再克隆 [yggdrasil-art](https://github.com/asdawn/yggdrasil-art)。美术仓库保留原有相对路径，交付游戏时只同步选用的资源。两边提交后，在美术仓库运行 `python -B compare_client.py` 比较版本。

## 旧路径对照

| 拆分前 | 目标仓库 | 仓库内路径 |
| --- | --- | --- |
| `current/` | [current](https://github.com/asdawn/yggdrasil-current) | 根目录。旧版的 `src/`、`settings/`、`docs/`、`materials/` 和游戏树在一起 |
| `next/client/esp32/` | [ESP32](https://github.com/asdawn/yggdrasil-client-esp) | 根目录，固件在 `src/`，桌面模拟器在 `sim/` |
| `next/src/firmware/` | [ESP32](https://github.com/asdawn/yggdrasil-client-esp/tree/master/legacy/firmware) | `legacy/firmware/` |
| `next/client/cui/` | [CUI](https://github.com/asdawn/yggdrasil-client-cui) | 根目录，截图在 [screenshots/](https://github.com/asdawn/yggdrasil-client-cui/tree/master/screenshots) |
| `next/client/3d/`、`next/src/client/`、`next/src/godot/`、`next/src/demo3d/` | [3D](https://github.com/asdawn/yggdrasil-client-3d) | 路径保持不变 |
| `next/art/`、`next/models/`、`next/doc/art/`、`next/doc/models/`、`模型风格.md` | [3D](https://github.com/asdawn/yggdrasil-client-3d) | 路径保持不变，含模型、贴图、音频、图鉴和制作工具 |
| `next/tools/play_3d.py`、`next/tools/play_online.py`、打包与美术脚本 | [3D 工具](https://github.com/asdawn/yggdrasil-client-3d/tree/master/next/tools) | `next/tools/` |
| `next/client/3d/maps/*.json`、`next/src/client/maps/*.txt` | [共享数据](next/settings/) | 主仓库 `next/settings/terrain3d/`、`next/settings/maps/`。3D 仓库保留离线运行副本 |
| 数值、职业、地图和服务端开发资料 | [设定索引](next/README.md) | `next/settings/`、`next/doc/`、`next/开发指导/`、`next/游戏树/` |
| 协议、服务端、脚本、部署和压测 | [服务端源码](next/src/) | `next/src/proto/`、`next/src/server/`、`next/src/scripts/`、`next/src/deploy/`、`next/src/test/` |

历史执行记录中的旧路径以此表为准。机器读取 `legacyPaths` 时先匹配最长前缀，将剩余相对路径附在目标目录下。`path` 相对于主仓库根目录，`entry` 和 `checks` 相对于各自仓库根目录。

## 联调与验证

客户端改动先对照[客户端发版核查](https://github.com/asdawn/yggdrasil-client-3d/blob/master/next/doc/客户端发版核查.md)。本机文件在 ../yggdrasil-client-3d/next/doc/客户端发版核查.md。图形客户端分开检查启动、登录、选角等待和进入 3D 的首帧，确认显示带等级的古地图，普通流程不闪现旧二维场景。各端分别记录已测和未测范围。

| 工作目录 | 命令 | 检查内容 |
| --- | --- | --- |
| `yggdrasil/next/src/server` | `go test -mod=readonly -count=1 ./...` | 服务端、协议、存储和联机测试。已克隆 3D 仓库时还会检查跨端资源 |
| `yggdrasil` | `python3 -B next/tools/world_catalog.py --check` | 世界图册与规则表 |
| `yggdrasil-client-cui` | `python3 -B play.py --verify` | 临时服、终端客户端和重启恢复 |
| `yggdrasil-client-esp` | `python3 -B tools/pack.py --check` 和 `python3 -B sim/play.py --verify` | 固件数据与桌面模拟器 |
| `yggdrasil-client-esp` | `pio run -e xiaomiao` | 编译硬件固件 |
| `yggdrasil-client-3d` | `python3 -B next/tools/sync_data.py --check` 和 `python3 -B next/tools/play_3d.py --verify` | 离线数据和 Godot 联机回归 |
| `yggdrasil-client-android` | `python3 -B tools/prepare.py --check` | Android 源码、路径及模型检查，不编译 |
| `yggdrasil-client-atv` | `python3 -B tools/prepare.py --check` | 在手机端基础上检查电视适配，遥控器联调见电视仓库 README |
| `yggdrasil-current/src/server` | `go test -mod=readonly -count=1 ./...` | 旧版 P6 服务端 |

Go 模块使用 1.26.1。桌面模拟器还需 Python 3、Pillow 和 C++17 编译器，ESP32 固件使用 PlatformIO。3D 源码使用 Godot 4.4.1。手工联机见[本机启动](README.md#本机启动)。

## 跨仓库更新

1. 服务端契约和线协议见 [contract](next/src/server/internal/contract/) 和 [wire](next/src/server/internal/wire/)。CUI 通过 `go.mod` 的本地替换引用主仓库。修改协议后一起核对 ESP32 和 Godot 的收发逻辑。
2. 在主仓库维护共享数据。世界索引通过 `python3 -B next/tools/world_catalog.py` 生成。原始字节参与规则和地形校验，请保持换行格式。
3. 在 3D 仓库运行 `python3 -B next/tools/sync_data.py` 更新离线副本。在 ESP32 仓库运行 `python3 -B tools/pack.py` 更新内置表，字体要求见 [ESP32 说明](https://github.com/asdawn/yggdrasil-client-esp/blob/master/README.md)。
4. 逐仓核对 `git status`、测试和提交。旧版工程使用独立数据。新增的原始美术资料放入 yggdrasil-art。3D 客户端保留运行和离线预览所用的版本。

## 版本追溯

GitHub 以清理过的项目快照作为公开起点。迁移前的开发记录在原 Gitee 仓库中保留。
