package directory

import (
	"reflect"
	"sort"
	"testing"
)

// 没有排队系统。地图键由 SavePlace 写入已开放的迈锡尼、平原和迷宫。
// 加入排队（Queue/Enqueue 之类）会让本测试失败。
// V04/V11 批：Consume（喝药扣包）与 PlaceOf（分钱找同图队友）不属于排队路径，列入允许集。
func TestDirectoryHasNoQueuePath(t *testing.T) {
	allowed := []string{
		"ActiveConn",   // 同角色换端前等待旧连接完成当前动作。
		"AddBossProof", // 只为实际参战者合并永久进度，不涉及排队。
		"AdvanceMaze", "ApplyGem", "ApplyTreasure", "At", "BagRev",
		"BagStatus",  // 背包版本与本角色尚未领取的补给资格。
		"BeginTower", // 本人独行起程，签发本趟编号。
		"BindConn", "BlessNoa", "Buy",
		"CarriedItem", // 按角色和实例同步只读随身单件，排除仓库和暂存。
		"ChooseJobless", "CityTrade", "ClaimHuntBook", "ClaimLocker", "ClaimRescue",
		"ClaimStarterSupplies", // 本人在线领取一次绑定药品，不涉及组队或排队。
		"ClaimWellBook",
		"ClearTower", // 按旅次和楼层结算，不能招募或排队。
		"CommitExpedition", "CommitReassignment", "CommitRoadOutcome", "Consume", "Create", "CreateHero", "CreateHeroWithSatchel", "CreateWithSatchel", "Credit", "DeliverRescue", "Dig", "DropConn", "ElvenCraft", "Engrave", "ExchangeGold", "ExpeditionAction", "ExpireMazes", "FillVitals",
		"FilterPartyOnMap", // 仅从临时分配表中剔除离线或异图的队友。
		"FitsAfterTidy",    // 同步只读试排本人行囊，判断整理后能否拾取。
		"ForgeGuard", "Give", "GiveBound", "GiveChart", "GiveDrop", "GrantCoin",
		"GrantPartyCoin",      // 同一只怪的队友分币同步提交一次，返回已保存的钱包和版本。
		"GrantPartyCoinBatch", // 同一伤害段的队友分币，同步逐只结算并返回本段提交后的钱包。
		"Holdings", "Invested",
		"Leave", "LiveCount", "LoadRescue", "LoadRoadOutcome", "LoadTreasure", "LockerItems", "Login", "MazeEvents", "Mend", "MoveItem", "MoveVault", "Note",
		"PickCoin", "PickDrop", // 当前连接手动拾取本人地面币或可拾取的物品。
		"PlaceOf", "PrepareSatchel", "Query", "QuoteGuard", "QuoteReassignment", "Register", "Relocate", "RescueOffers", "RideCoach", "RoadTool", "Roster",
		"Salvage", "SaveAxes", "SaveImpact", "SavePlace", "SaveRescue", "SaveTrail", "Seen", "SeenOnMap", "Select", "SelectWithCaps", "SelectedConn", "Sell", "SellBatch", "Trail", "Train", "TrainGroup", "Training", "Transfer", "VaultItems", "Wallet",
	}
	typ := reflect.TypeOf(&Directory{})
	var got []string
	for i := 0; i < typ.NumMethod(); i++ {
		got = append(got, typ.Method(i).Name)
	}
	sort.Strings(got)
	if len(got) != len(allowed) {
		t.Fatalf("导出方法集变化：多了或少了方法\n实得 %v\n允许 %v", got, allowed)
	}
	for i := range got {
		if got[i] != allowed[i] {
			t.Fatalf("导出方法集变化：\n实得 %v\n允许 %v", got, allowed)
		}
	}
}

func TestCreationProfiles(t *testing.T) {
	want := map[[3]int]bool{
		{1, 1, 1}: true, {2, 2, 1}: true, {1, 1, 2}: true,
		{3, 2, 3}: true, {2, 2, 3}: true, // same archer from older clients
		{2, 2, 4}: true, {1, 1, 5}: true,
	}
	for job := 0; job <= 6; job++ {
		for sex := 0; sex <= 2; sex++ {
			for look := 0; look <= 4; look++ {
				if allowedLook(look, sex, job) != want[[3]int{look, sex, job}] {
					t.Errorf("look=%d sex=%d job=%d", look, sex, job)
				}
			}
		}
	}
}
