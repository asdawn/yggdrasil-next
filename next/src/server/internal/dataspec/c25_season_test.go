// c25_season_test.go — C2-5 赛季开关表 validateMapSeasons 的载入期不变式单测。
// 口径：首发不做的图（trial/活动/彩蛋）必须"锁得明白"，不许看起来像 bug——
// 逐格模式下可开图缺 terrain 要报错，锁定图被传送口指向要报错，open_season 缺省回填 1；
// 无 terrain/ 目录（P5 前矩形回退模式，LinkTerrain 早返回）不逼逐格表（合法模式，别误伤）。
package dataspec

import "testing"

// TestC25ValidateMapSeasons 覆盖：合法表通过 / 逐格模式可开图缺 terrain 报错 / 锁定图被传送口
// 指向报错 / open_season 缺省回填 1 / 矩形回退模式豁免 terrain / 赛季推进后原锁定图须补 terrain。
func TestC25ValidateMapSeasons(t *testing.T) {
	terrain := &TerrainGrid{}

	// 合法表（逐格模式）：open_season=1 图有 terrain；open_season=2 锁定图无 terrain 也无传送口 → 通过。
	snap := &Snapshot{TerrainBy: map[string]*TerrainGrid{"royalia": terrain}}
	mp := &Maps{Map: []Map{{Key: "royalia", OpenSeason: 1}, {Key: "trial", OpenSeason: 2}}}
	if err := validateMapSeasons(snap, mp, &Portals{}, &Config{Season: 1}); err != nil {
		t.Fatalf("合法表却报错：%v", err)
	}

	// 逐格模式下，可开图（open_season<=Season）缺 terrain → 必须报错（否则开成全可走空图＝假 bug）。
	// 关键：TerrainBy 非空（逐格模式）才触发；空＝矩形回退模式，见下方豁免用例。
	snap2 := &Snapshot{TerrainBy: map[string]*TerrainGrid{"royalia": terrain}}
	mp2 := &Maps{Map: []Map{{Key: "royalia", OpenSeason: 1}, {Key: "grassland", OpenSeason: 1}}}
	if err := validateMapSeasons(snap2, mp2, &Portals{}, &Config{Season: 1}); err == nil {
		t.Fatal("逐格模式可开图缺 terrain 没被拦下（会开成全可走空图）")
	}

	// 赛季锁定图（open_season>Season）被传送口指向 → 必须报错（不留能敲的锁门）。
	snap3 := &Snapshot{TerrainBy: map[string]*TerrainGrid{"royalia": terrain}}
	mp3 := &Maps{Map: []Map{{Key: "royalia", OpenSeason: 1}, {Key: "secret", OpenSeason: 2}}}
	pr3 := &Portals{Portal: []Portal{{Key: "ry_sec", Map: "royalia", To: "secret"}}}
	if err := validateMapSeasons(snap3, mp3, pr3, &Config{Season: 1}); err == nil {
		t.Fatal("传送口指向赛季锁定图没被拦下（留了能敲的锁门）")
	}

	// open_season 未写（0）缺省回填 1＝首发图；矩形回退模式（TerrainBy 空）不逼 terrain，只验回填。
	snap4 := &Snapshot{TerrainBy: map[string]*TerrainGrid{}}
	mp4 := &Maps{Map: []Map{{Key: "cave"}}} // OpenSeason=0 → 缺省 1
	if err := validateMapSeasons(snap4, mp4, &Portals{}, &Config{Season: 1}); err != nil {
		t.Fatalf("矩形回退模式不该逼 terrain，却报错：%v", err)
	}
	if mp4.Map[0].OpenSeason != 1 {
		t.Fatalf("open_season 缺省没回填成 1，得 %d", mp4.Map[0].OpenSeason)
	}

	// 矩形回退模式（TerrainBy 空＝P5 前数据目录，LinkTerrain 已早返回 nil）：可开图无逐格表也不报错——
	// 可走性由阻挡矩形给出，是合法模式，不该被"缺 terrain"误伤（对齐 terrain_test.go 无目录回退契约）。
	snap5 := &Snapshot{TerrainBy: nil}
	mp5 := &Maps{Map: []Map{{Key: "royalia", OpenSeason: 1}, {Key: "grassland", OpenSeason: 1}}}
	if err := validateMapSeasons(snap5, mp5, &Portals{}, &Config{Season: 1}); err != nil {
		t.Fatalf("矩形回退模式被误逼逐格 terrain：%v", err)
	}

	// 推进到赛季 2 后，原锁定图变可开——逐格模式下它必须有 terrain，否则报错；补上后放行。
	snap6 := &Snapshot{TerrainBy: map[string]*TerrainGrid{"royalia": terrain}}
	mp6 := &Maps{Map: []Map{{Key: "royalia", OpenSeason: 1}, {Key: "trial", OpenSeason: 2}}}
	if err := validateMapSeasons(snap6, mp6, &Portals{}, &Config{Season: 2}); err == nil {
		t.Fatal("赛季 2 开放的图（逐格模式）缺 terrain 没被拦下")
	}
	snap6.TerrainBy["trial"] = terrain
	if err := validateMapSeasons(snap6, mp6, &Portals{}, &Config{Season: 2}); err != nil {
		t.Fatalf("赛季 2 且 terrain 齐备却报错：%v", err)
	}
}
