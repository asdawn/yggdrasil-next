# Yggdrasil 仓库定位

先读 [REPOSITORIES.md](REPOSITORIES.md) 与 [repositories.json](repositories.json)。所有仓库以 `master` 为默认分支。目录相对于本文件。工作区可用 [yggdrasil.code-workspace](yggdrasil.code-workspace)。

- `.`　设定、索引、协议与服务端　`https://github.com/asdawn/yggdrasil-next.git`
- `../yggdrasil-current`　旧版 P6 独立工程　`https://github.com/asdawn/yggdrasil-current.git`
- `../yggdrasil-client-esp`　ESP32 固件和桌面模拟器　`https://github.com/asdawn/yggdrasil-client-esp.git`
- `../yggdrasil-client-cui`　终端客户端和截图　`https://github.com/asdawn/yggdrasil-client-cui.git`
- `../yggdrasil-client-3d`　Godot 3D、共用图形客户端、音画素材和模型　`https://github.com/asdawn/yggdrasil-client-3d.git`
- `../yggdrasil-client-android`　Android 横屏触控、联机入口与 Godot 资源适配　`https://github.com/asdawn/yggdrasil-client-android.git`
- `../yggdrasil-client-atv`　Android TV 遥控器、电视入口与打包　`https://github.com/asdawn/yggdrasil-client-atv.git`
- ../yggdrasil-art　美术原稿、模型和设定图　https://github.com/asdawn/yggdrasil-art.git

主仓库 `yggdrasil-next` 在本地使用目录名 `yggdrasil`，供相邻客户端定位。主仓库维护 `next/settings/`、设计文档、索引、服务端和协议。CUI、ESP32 和 current 的旧目录前缀已去掉，3D 工程保留 `next/` 前缀。
修改前在目标仓库核对 `git remote get-url origin` 和 `git status`。缺少相邻仓库时使用上面的完整地址定位源码。代码和素材分别在所属仓库提交。
跨端变更请按[联调与验证](REPOSITORIES.md#联调与验证)执行对应测试。保留 `.next-root` 标记和 `.gitattributes` 中的数据字节约束。
