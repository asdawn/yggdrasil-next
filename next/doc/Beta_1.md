# 遗迹传说 Next · 0.1.0-beta.1

五个仓库使用同一个 Git 标签 **v0.1.0-beta.1**。使用配套版本测试，避免地图、道具和技能接口混用。客户端仅连接游戏端口，数据库连接串留在服务端。

| 项目 | 本轮内容 | 验证入口 |
| --- | --- | --- |
| [Next](https://github.com/asdawn/yggdrasil-next/tree/v0.1.0-beta.1) | PostgreSQL 联机服，默认游戏端口 54321 | 见[部署说明](../src/deploy/NEXT.md)与 [PostgreSQL 回归](../tools/verify_postgres.py) |
| [PC 3D](https://github.com/asdawn/yggdrasil-client-3d/tree/v0.1.0-beta.1) | Windows x64，联机用 Online.cmd，独立本地存档用 Play.exe | python -B next/tools/package_windows.py |
| [Android](https://github.com/asdawn/yggdrasil-client-android/tree/v0.1.0-beta.1) | 1366 × 768 横屏，触控操作，提供源码和素材。递归克隆后生成可编辑 Godot 工程 | python -B tools/prepare.py --check，未编译和真机验证 |
| [终端](https://github.com/asdawn/yggdrasil-client-cui/tree/v0.1.0-beta.1) | 试玩按 1–6 选角色，战斗按 1–6 施放已学技能 | python -B play.py --verify |
| [ESP32](https://github.com/asdawn/yggdrasil-client-esp/tree/v0.1.0-beta.1) | 两页角色卡，短按 B 使用第一个技能 | python -B sim/play.py --verify，硬件另测 |

## 联机和回归

- 终端、ESP32 和 PC 源码开发沿用[相邻仓库布局](../../REPOSITORIES.md)。主仓库目录名为 yggdrasil。安卓仓库可独立递归克隆，子模块固定共享客户端和游戏数据的版本。
- 开服使用独立测试账号和测试库。当前登录协议仅适用于可信网络。启动 PC 本地单机或临时自测不需要连接正式数据库。
- 普通角色有六张角色卡、五套技能。圣骑士、女剑士和神官起于迈锡尼，法师起于奥瑟兰，精灵弓手和刺客起于艾露森。剑系共享技能。英灵沿用原有独立入口。
- 首战检查草原农田 (22,32)、(24,32) 和 (28,36) 的乳狼，确认新手指引、图鉴及刷怪一致。神官低级时有狼群风险提示。
- 掉线后重新选角并核对猎证、拾取与技能书。载入失败应阻止覆盖，尚未保存的进度需能重试。双人和三人队伍还需复测组队、进副本、重连与退出。
- 真机验收保留 Android 的输入法、异形屏、触控、显存与首次加载，以及小喵机固件的实机按键、显示和联网。旧版 P6 有独立服务端与协议，不参与 Next 联机测试。
