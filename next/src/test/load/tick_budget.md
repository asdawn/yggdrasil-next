# Map.tick 预算分解（C3 基准，25 玩家/图 + 真表布点，20Hz 直调分段）

| map | 怪 | cmds | pumpQueue | step | mobAI | combatTick | mobSkillTick | dotTick | pkDecayTick | buffTick | dropTick | suspTick | aoiTick | broadcastSync | saveDirty | 合计/拍 | 峰值单拍 | 毛刺段(单次最贵) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| royalia | 0 | 0 | 0 | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 48 | 0 | 0 | **54** | 335 | aoiTick=185us |
| grassland | 54 | 1 | 0 | 7 | 23 | 10 | 2 | 0 | 1 | 1 | 1 | 0 | 25 | 58 | 0 | **119** | 1016 | mobAI=752us |
| cave | 53 | 1 | 0 | 6 | 16 | 8 | 3 | 0 | 1 | 1 | 1 | 0 | 25 | 54 | 0 | **109** | 429 | broadcastSync=375us |
| frostvalley | 43 | 0 | 0 | 5 | 11 | 5 | 3 | 0 | 1 | 1 | 0 | 0 | 27 | 39 | 0 | **89** | 442 | aoiTick=318us |
| elfwood | 44 | 0 | 0 | 5 | 9 | 4 | 2 | 0 | 1 | 1 | 0 | 0 | 20 | 37 | 0 | **78** | 255 | broadcastSync=170us |
| tower | 42 | 0 | 0 | 6 | 12 | 9 | 5 | 0 | 1 | 1 | 0 | 0 | 27 | 57 | 0 | **110** | 575 | broadcastSync=480us |
| sands | 49 | 0 | 0 | 7 | 17 | 7 | 3 | 0 | 1 | 1 | 1 | 0 | 24 | 54 | 0 | **113** | 297 | broadcastSync=145us |
| wasteland | 41 | 1 | 0 | 6 | 14 | 8 | 2 | 0 | 1 | 1 | 1 | 0 | 25 | 42 | 0 | **95** | 518 | aoiTick=350us |
