# 多 agent 并行板

服务端见 [02](02_服务端开发计划.md)，客户端见 [03](03_客户端开发计划.md)。  
同一波次里，写入目录互不相交的 agent 可以同时开工。集成人不代替别人改目录，只跑两边的测试并记 `执行记录`。

## 当前先派

先按 [PC Beta](BETA.md) 选择当前阶段。以下为基线记录。参考[原型路线 P01–P08](00_新原型与派工入口.md)。P01 只改狮门实验，P02 新建场景规则和跨端夹具。修原方案时参考[代码评审](05_首夜设计与代码评审.md)、[N00–09](06_首夜逐卡派工.md)、[N10–19](07_首夜战斗与副本派工.md)。下列为旧基线排程，M0 已签收。NextWire 2 以 internal/wire 为入口，规则表根为 settings/dataspec_next，见执行记录 B03/03。

## 第一波（M0 历史）

| Agent | 交付 | 不要等 |
|---|---|---|
| S-contract | 值类型与事件名 | 任何人 |
| S-rules | Roll 金样与编译器 | 地图美术 |
| S-wire | M0 帧与消息样本 | 客户端 |
| S-store | 回执与失败重放 | 地图 |
| C-shell | 1280×720 壳 | 服务器 |
| C-input | 离线按键与 Konami 状态机 | 网络 |
| C-view | 测试格网 | 正式地表 |
| C-mapart、C-art | 占位规格与第一张弓手站姿 | 玩法公式 |

## 第二波（第一波接口冻结后）

| Agent | 开始条件 |
|---|---|
| S-map | S-rules 能拒绝坏清单 |
| S-dir | S-wire 样本与 S-store 最小接口已合并 |
| C-net | `proto.toml` 不再改 M0 字段 |
| C-panel | C-net 能发出名册页 |

## 第三波

| Agent | 开始条件 |
|---|---|
| S-sim | 选角能拿到票；王都地形可加载 |
| C-qa | next-server 与客户端能在回环同时启动 |
| S-qa | S-dir 与 S-store 可脚本驱动 |

## 共享文件（一次一人）

| 文件 | 唯一写入者 |
|---|---|
| `src/proto/proto.toml` 及生成物 | S-wire |
| `settings/dataspec/manifest.toml` | S-rules 盖章；内容文件由 S-map 或领卡 agent 改完再请盖章 |
| `src/server/internal/contract/` 的已导出名字 | S-contract |
| `src/client/project.godot` | C-shell |

撞车时后来者停手，不覆盖对方未合并的文件。
