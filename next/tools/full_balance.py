"""Summarize the PC field circuits and separate boss / tower lab."""
from pathlib import Path
from collections import defaultdict
import csv
import json

root = Path(__file__).resolve().parents[1]
folder = root/"doc/balance/all-final"
world = json.loads((root/"doc/world/world.json").read_text(encoding="utf8"))
jobs = {"11":"女剑士","1":"男圣骑士","2":"男法师","3":"女精灵","4":"女神官","5":"男刺客",
        "90":"女英灵","25":"男英灵"}
normal = set(jobs)-{"90","25"}


def read(name):
    with (folder/name).open(encoding="utf-8-sig",newline="") as f:
        return list(csv.DictReader(f))


def total(group, col):
    return sum(int(r[col]) for r in group)


def ratio(group, stat):
    values = {jobs[r["card"]]:int(r[stat])*60/float(r["minutes"]) for r in group}
    low, high = min(values,key=values.get), max(values,key=values.get)
    if values[low]<=0:
        raise ValueError((stat,values))
    return values[high]/values[low]-1,low,high


def supply_report(equal):
    reserve = read("supplies.csv")
    expected = {(r["zone"],r["zoneLevel"],r["card"],r["seeds"]) for r in equal}
    if len(reserve)!=len(expected) or {(r["zone"],r["zoneLevel"],r["card"],r["seeds"]) for r in reserve}!=expected:
        raise ValueError("incomplete supply trials")
    for r in reserve:
        spend=sum(int(r[k])*v for k,v in (("small",100),("medium",400),("large",1000)))
        if spend!=int(r["potions"]) or int(r["coins"])+int(r["sales"])-spend-int(r["repairs"])!=int(r["net"]):
            raise ValueError("supply ledger mismatch")
    lines=["","## 药品与维修负担","",
           "三档单价仍为 100、400、1,000 AQUA。按 C02，生命药回复 132、800、2,400 点，同组共用 5 秒冷却。法力药回复 60、240、600 点，同组共用 4 秒冷却。缺口不足时只补至上限。两个药品组各自计时。","",
           "主表在库存耗尽时只计小药成本。[按缺口补药的对照组](supplies.csv)复用同级巡猎的种子与策略。先用掉落药，缺药时按可选档位选择足量的最小瓶，不够则选最大瓶。40 级起考虑中药，110 级起考虑大药。等级只约束模拟补货方案，商店不设该门槛，实服也不会自动买药。","",
           "下表按六种常规形象的实际巡猎总时长折算。收入含回售，补给占比为药费和维修费之和占收入的比率。死亡为该组总次数。两组是配对观察。","",
           "| 猎区等级 | 缺药时 | 药费 / 时 | 维修 / 时 | 回售 / 时 | 补给占比 | 净 AQUA / 时 | 阵亡 | 超时 |",
           "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for lo,hi in [(1,39),(40,109),(110,200)]:
        for source,label in [(equal,"仅小药"),(reserve,"按缺口")]:
            rows=[r for r in source if r["card"] in normal and lo<=int(r["zoneLevel"])<=hi]
            hours=sum(float(r["minutes"]) for r in rows)/60
            income=total(rows,"coins")+total(rows,"sales")
            cost=total(rows,"potions")+total(rows,"repairs")
            lines.append(f"| {lo}–{hi} | {label} | {total(rows,'potions')/hours:,.0f} | {total(rows,'repairs')/hours:,.0f} | {total(rows,'sales')/hours:,.0f} | {cost/income:.2%} | {total(rows,'net')/hours:,.0f} | {total(rows,'deaths')} | {total(rows,'timeouts')} |")
    lines+=["","补给档位现在能改变连续巡猎的生存率和回城负担。模拟按消耗现场计价，未计回程、囤货与容量限制。高等级玩家仍可能积累大量 AQUA。"]
    return lines


def wallet_report():
    rows=read("wallet.csv")
    zones=("grassland.quarry","cave.horn","wasteland.throne")
    if len(rows)!=len(zones)*len(jobs) or {(r["zone"],r["card"]) for r in rows}!={(z,c) for z in zones for c in jobs}:
        raise ValueError("incomplete wallets")
    for r in rows:
        if not (30<=float(r["hours"])<30.1 and int(r["timeouts"])==0 and
                int(r["coins"])+int(r["sales"])-int(r["potions"])-int(r["repairs"])==int(r["net"]) and
                int(r["net"])-int(r["socketSpend"])==int(r["balance"])):
            raise ValueError(f"invalid wallet {r}")
    lines=["","## 连续 30 小时收支","",
           "每个猎区每种形象单独连续巡猎 30 小时，固定等级、装备和伤害优先策略。模拟以第 101 杀开始，排除新手保底。表内为六种常规形象的单人平均累计值，强化列为各自从零强化一件装备可达的区间。[明细含英灵](wallet.csv)。","",
           "| 猎区 | 净 AQUA | 辉石·命 / 辉石·魂 / 谐音石 | 基础纹片 / 粉末 | 双孔次数 | 刻纹后余额 | 强化 |",
           "| --- | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for zone in zones:
        group=[r for r in rows if r["zone"]==zone and r["card"] in normal]
        def mean(key):
            return total(group,key)/len(group)
        plus=[int(r["maxPlus"]) for r in group]
        title=world["zones"][zone]["name"]
        limit=f"+{min(plus)}" if min(plus)==max(plus) else f"+{min(plus)} 至 +{max(plus)}"
        lines.append(f"| {title} | {mean('net'):,.0f} | {mean('life'):.0f} / {mean('soul'):.0f} / {mean('harmony'):.0f} | {mean('runes'):.0f} / {mean('powder'):.0f} | {mean('pairs'):.1f} | {mean('balance'):,.0f} | {limit} |")
    regular=[r for r in rows if r["card"] in normal]
    spent=total(regular,"socketSpend")/total(regular,"net")
    lines+=["","材料和 AQUA 在巡猎结束后统一结算，强化与刻纹不反哺战斗。按辉石·命、辉石·魂、谐音石各 6、3、6 颗分段强化，使用宝石不另扣 AQUA 。按本系基础纹片能凑出的正序双孔组合，最多刻入 30 次。首次消耗两份粉末，此后先清孔再重刻，按武器等级套用服务端报价。",
            "",f"即使按这一高频重刻情景，常规角色刻纹消耗仅占净 AQUA 的 {spent:.2%}。高等级材料和 AQUA 存在积压风险。建议先收集实际回城、交易和强化频率，再决定材料回收与付费工艺。这是单人收支压力测试，没有引入玩家市场、进阶精灵语合成、仓储上限或跑商时间，不能由此推算市场通胀率。"]
    # Keep each wallet separate: pooling would hide missing ingredients.
    late=[r for r in regular if r["zone"]=="wasteland.throne"]
    lines+=["","### 王座厅的可选工艺试算","",
            "预留六件装备强化到 +15 所需的 36、18、36 颗宝石。余量按每份 30 颗辉石·命、20 颗辉石·魂和对应工费试算外观染色，每 30 小时最多 10 份。逐人扣除已有材料和刻纹支出，再对六种常规形象求平均。零份是现行规则。付费行仅用于比较，不扣玩家资产。","",
            "| 工费 / 份 | 平均可做份数 | 余命石 | 余魂石 | 余谐音石 | 余 AQUA |",
            "| ---: | ---: | ---: | ---: | ---: | ---: |"]
    for fee in (0,500000,1000000,2000000):
        stocks=[]
        for row in late:
            life,soul,harmony=[max(0,int(row[k])-n) for k,n in zip(("life","soul","harmony"),(36,18,36))]
            cash=int(row["balance"])
            made=min(10,life//30,soul//20,cash//fee) if fee else 0
            stocks.append((made,life-made*30,soul-made*20,harmony,cash-made*fee))
        values=[sum(col)/len(late) for col in zip(*stocks)]
        lines.append(f"| {fee:,} | {values[0]:.1f} | {values[1]:.1f} | {values[2]:.1f} | {values[3]:.1f} | {values[4]:,.0f} |")
    lines+=["","这张表给出材料允许的消费上限。谐音石不参与外观工艺，避免与后六段强化竞争。实际需求取决于玩家愿意制作几次，试算无法预测购买率。"]
    return lines


def summary():
    rows = read("circuits.csv")
    trials = read("encounters.csv")
    equal = [r for r in rows if r["character"]==r["zoneLevel"]]
    higher = [r for r in rows if r["character"]!=r["zoneLevel"]]
    by_zone = defaultdict(list)
    for r in equal:
        if r["card"] in normal:
            by_zone[r["zone"]].append(r)
    if len(by_zone)!=23 or len(rows)!=43*len(jobs) or len(trials)!=15*len(jobs):
        raise ValueError("missing simulations")
    if any(int(r["seeds"])!=6 or r["groups"]!=r["visited"] for r in rows):
        raise ValueError("incomplete circuit")
    if len({(r["zone"],r["character"],r["card"]) for r in rows})!=len(rows):
        raise ValueError("duplicate run")
    for r in rows:
        cash = int(r["coins"]) + int(r["sales"]) - int(r["potions"]) - int(r["repairs"])
        if cash!=int(r["net"]) or float(r["minutes"])<60*int(r["seeds"]):
            raise ValueError(f"invalid circuit totals {r}")
    ratios = []
    for zone,group in by_zone.items():
        if {r["card"] for r in group}!=normal:
            raise ValueError(zone)
        xp,xl,xh=ratio(group,"xp")
        net,nl,nh=ratio(group,"net")
        ratios.append((world["zones"][zone]["name"],zone,group[0]["zoneLevel"],xp,xl,xh,net,nl,nh))
    with (folder/"ratios.csv").open("w",encoding="utf-8-sig",newline="") as fp:
        w=csv.writer(fp,lineterminator="\n")
        w.writerow(["猎区","编号","等级","经验差距","经验最低","经验最高","现金差距","现金最低","现金最高"])
        for name,key,level,xp,xl,xh,net,nl,nh in ratios:
            w.writerow([name,key,level,f"{xp:.3%}",xl,xh,f"{net:.3%}",nl,nh])
    max_x=max(ratios,key=lambda r:r[3])
    max_n=max(ratios,key=lambda r:r[6])
    bad=sum(r[3]>.15 or r[6]>.20 for r in ratios)
    expected = {(r["zone"],r["zoneLevel"],r["character"],card)
                for r in equal for card in jobs}
    expected |= {(r["zone"],r["zoneLevel"],str(int(r["zoneLevel"])+40),card)
                 for r in equal if int(r["zoneLevel"])<=160 for card in jobs}
    if {(r["zone"],r["zoneLevel"],r["character"],r["card"]) for r in rows}!=expected:
        raise ValueError("missing or unexpected cards in revisits")
    groups = defaultdict(list)
    for row in trials:
        groups[row["zone"]].append(row)
    if len(groups)!=15 or any({r["card"] for r in group}!=set(jobs) for group in groups.values()):
        raise ValueError("missing job in encounter")
    lines=["# PC 3D 全职业与全地图平衡复测","",
        f"六种常规创角形象在 23 个同级猎区中有 **{len(ratios)-bad} 区**同时达到经验差距不超过 15%、净现金差距不超过 20% 的本轮目标。每区取六种形象每小时最高值除以最低值再减一。英灵按双倍经验单列观察。本表采用固定样本和三种选招策略等量混合的口径，换种子和单独打法的结果见[废矿场与冰窟复测](../ground-recovery.md)和[王座厅独立样本](../archer-focus.md)。",
        "",
        "以联机创角卡号为准。女剑士（11）与男圣骑士（1）共用剑系，男法师（2）、女精灵（3）、女神官（4）、男刺客（5）各一系。隐藏角色共用职业 90，以拉丝媞雅拉（90）和甘道夫（25）代表两套属性成长。术士和离线转职图鉴中的预览路线不纳入实战统计。",
        "",
        f"- 经验差距最大的是{max_x[0]}，为 **{max_x[3]:.2%}**，{max_x[5]}最高，{max_x[4]}最低。",
        f"- 净现金差距最大的是{max_n[0]}，为 **{max_n[6]:.2%}**，{max_n[8]}最高，{max_n[7]}最低。",
        f"- 共有 {len(rows)} 组，每组 6 次一小时巡猎，共 {total(rows,'seeds'):,} 次。包含同级 {total(equal,'seeds')} 次和高出 40 级 {total(higher,'seeds')} 次。巡猎共击杀 {total(rows,'kills'):,} 只，战斗超时 {total(rows,'timeouts')} 次。净现金为负的分组有 {sum(int(r['net'])<0 for r in rows)} 个。","",
        "[分区对比](ratios.csv) · [巡猎原始汇总](circuits.csv) · [独立遭遇数据](encounters.csv)","",
        "## 同级巡猎","",
        "每个角色分别走过全部 23 个猎区，阵亡会回营并计入时间和费用。回营沿用实服规则，清空连击、圣能、专注、护盾和未落地的攻击。数值按总游戏时间折算。默认每次起手都点选最近的存活目标，施法期间保持锁定。另见[连续锁敌对照](../field-campaign.md)和[刺客巡猎实测](../assassin.md)。","",
        "| 角色 | 击杀 / 小时 | 经验 / 小时 | 净现金 / 小时 | 阵亡总数 | 每小时阵亡 | 阵亡最多的分区 |",
        "| --- | ---: | ---: | ---: | ---: | ---: | --- |"]
    for j,title in jobs.items():
        group=[r for r in equal if r["card"]==j]
        hours=sum(float(r["minutes"]) for r in group)/60
        peak=max(group,key=lambda r:int(r["deaths"]))
        loc=world["zones"][peak["zone"]]["name"]+f"（{peak['deaths']}）" if int(peak["deaths"]) else "无"
        lines.append(f"| {title} | {total(group,'kills')/hours:,.1f} | {total(group,'xp')/hours:,.0f} | {total(group,'net')/hours:,.0f} | {total(group,'deaths')} | {total(group,'deaths')/hours:.2f} | {loc} |")
    probe = read("damage-compare.csv")
    if len(probe)!=43*len(normal) or any(int(r["seeds"])!=6 for r in probe):
        raise ValueError("invalid paired baseline")
    lines+=["","## 生存调整","",
            "野外分区增至 192×128 格，保留旧营地路线，外围每区增加 6 组普通怪。野外首领生命为原来的两倍。此处将扩图和首领改动固定，只比较法师和精灵的低级野外保护。两职业在 20 级及以前减伤 5%，之后每 4 级减少 1 个百分点，40 级时完全退出。单次伤害最低为 1。",
            "", "[历史配对记录](damage-compare.csv)使用扩图后的六组相同种子，早于首领节奏和药剂调整。本表保留当时的比较，不计入本轮阵亡统计。","",
            "| 角色与猎区等级 | 调整前阵亡 | 调整后阵亡 |",
            "| --- | ---: | ---: |"]
    for same,title in [(True,"同级"),(False,"高 40 级")]:
        sample=[r for r in probe if (r["zoneLevel"]==r["character"])==same]
        lines.append(f"| {title} | {total(sample,'beforeDeaths')} | {total(sample,'afterDeaths')} |")
    lines+=supply_report(equal)
    lines+=wallet_report()
    lines+=["","## 首领与高塔","",
        f"每种形象对每个目标独立测试 60 次。按目标等级配置同级装备，共 {total(trials,'runs'):,} 次，完成 {total(trials,'wins'):,} 次，阵亡 {total(trials,'deaths')} 次，超时 {total(trials,'timeouts')} 次。时间只计战斗。","",
        "| 目标 | 等级 | 完成 / 尝试 | 六种常规形象平均用时范围 |",
        "| --- | ---: | ---: | ---: |"]
    for zone,group in groups.items():
        times=[float(r["meanSeconds"]) for r in group if r["card"] in normal]
        lines.append(f"| {group[0]['name']} | {group[0]['level']} | {total(group,'wins')} / {total(group,'runs')} | {min(times):.1f} – {max(times):.1f} 秒 |")
    lines+=["","### 首领和附近精英共同参战","",
        "把首领五格内的精英拉到首领身旁，两者同时进入战斗。每种配置、每种形象、每个首领组合各跑 60 次。","",
        "| 条件 | 完成 / 尝试 | 阵亡 | 超时 | 常规职业组平均耗时范围 |",
        "| --- | ---: | ---: | ---: | ---: |"]
    for name,filename in [("同级装备，可补药","paired.csv"),("七成等级装备，禁用补药","undergeared.csv")]:
        runs=read(filename)
        if len(runs)!=5*len(jobs) or len({(r["zone"],r["card"]) for r in runs})!=len(runs) or any(int(r["enemies"])<2 for r in runs):
            raise ValueError("missing paired encounters")
        times=[float(r["meanSeconds"]) for r in runs if r["card"] in normal]
        lines.append(f"| [{name}]({filename}) | {total(runs,'wins')} / {total(runs,'runs')} | {total(runs,'deaths')} | {total(runs,'timeouts')} | {min(times):.1f} – {max(times):.1f} 秒 |")
    lines+=["","第二组用角色等级的 70% 向下取整确定常规职业装备等级，英灵仍穿固有装备。禁用主动补药，保留技能自疗和调息。两组开战时均为满血满蓝。每次从开战计至获胜、阵亡或超时，阵亡后的回营时间不计。"]
    lines+=["","### 首领走位对照","",
            "牛首卫士、混沌领主和魔王先锁一格，半血后新一轮重击锁定十字五格。冰晶女王、深海守卫保留远程拉距，使用现有的单格陨石预警。五名首领的预警从 1.6 秒缩短至半血后的 1.3 秒，落地至下次起手的间隔从 2.4 秒缩短至 1.7 秒。伤害系数从 50 级的 137% 逐步升至 200 级的 190%，计算为 120 加等级乘 7 除以 20 向下取整后取百分比。首领生命、普通猎区、迷宫与塔层规则保持不变。","",
            "沿用上表每一组的首领、精英、装备、技能策略与种子。对照组只在攻击距离不足时追击。走位组隔次响应首领预警，奇偶种子轮换首次响应。预警剩 0.6 秒时尝试移动一格，优先维持原有距离，避开占用格和攻击范围。斜向移动检查两侧阻挡，移动取消尚未提交的技能。这里只对闪避步校验地形，不含反应失误、网络延迟和其他玩家。","",
            "| 形象 | 同级不闪避 | 同级隔次闪避 | 低配不闪避 | 低配隔次闪避 |",
            "| --- | ---: | ---: | ---: | ---: |"]
    moving = read("footwork.csv")
    standing, low = read("paired.csv"), read("undergeared.csv")
    expected = {(r["zone"], r["card"], str(gear))
                for r in standing for gear in (int(r["level"]), int(r["level"])*7//10)}
    if len(moving)!=len(expected) or {(r["zone"],r["card"],r["gear"]) for r in moving}!=expected:
        raise ValueError("incomplete boss footwork runs")
    for row in moving+standing+low:
        if int(row["runs"])!=60 or sum(int(row[key]) for key in ("wins","deaths","timeouts"))!=60:
            raise ValueError("invalid encounter totals")
    at_level = {(r["zone"],r["level"]) for r in standing}
    full_move = [r for r in moving if (r["zone"],r["gear"]) in at_level]
    low_move = [r for r in moving if (r["zone"],r["gear"]) not in at_level]
    for card,name in [*jobs.items(),(None,"合计")]:
        values=[]
        for group in (standing,full_move,low,low_move):
            part = [r for r in group if card is None or r["card"]==card]
            values.append(f"{total(part,'wins')} / {total(part,'runs')}")
        lines.append("| "+name+" | "+" | ".join(values)+" |")
    lines+=["",f"[走位原始记录](footwork.csv)累计观测到 {total(moving,'warnings'):,} 次进入响应时点的预警，实际侧移 {total(moving,'sidesteps'):,} 次，超时 {total(moving,'timeouts')} 次。这些是同种子配对结果，不能叠加当成独立样本。优先实测远程角色兼顾攻击距离、技能前摇与避让的难度。"]
    lines+=["","独立遭遇表的塔层按刷怪点依次作战，保留层内生命、法力和冷却。该表未合并周边野怪、机关伤害、临时增援和实际行走。高完成率说明这些条件下单体首领挑战偏低，不能外推到同级玩家连续通塔。","",
        "## 口径与边界","",
        "- 固定等级和装备，主属性投入 60%，其余投体力，无刻纹，开放等级允许的技能。普攻取主手模板的实际间隔、距离和威力，默认装备本系基础武器，不计替换重剑或弓型后收益。组内使用包围和夹击，不做逐格碰撞验证。每区以刷怪组的等级中位数为基准，回访加 40 级，超过 200 级的组合跳过。每个种子在 72,000 拍后结束当前交战，计入尾段耗时。按路径代价、刷新时间与近期访问次数选点。以伤害、冷却、节蓝三种选招策略各运行两次。",
        "- 净现金按 AQUA 与武器回售收入减补药、维修支出估算，假设能补药、能修理，每杀预留 1.5 秒拾取。未售防具、材料、图样、铭刻与市场价格不计入。与旧版三职业的参考价净产出口径不同。",
        "- 结论限于单人定级模拟。尚需多人组队、低配装备、连续成长和长期交易验证。点估计没有置信区间，六个种子的合计正收益不能保证每一局盈利。","",
        "## 从仓库根复现","",
        "```powershell",
        "$env:BALANCE_OUT=(Resolve-Path next/doc/balance/all-final).Path",
        "$env:BALANCE_CIRCUITS='6'",
        "$env:BALANCE_CONFIRM='1'",
        "Push-Location next/src/server",
        "go test -mod=readonly ./internal/gate -count=1 -timeout 30m -run 'TestCircuitLab|TestEncounterLab|TestWalletLab'",
        "Pop-Location",
        "python -B next/tools/full_balance.py",
        "```",""]
    (folder/"README.md").write_text("\n".join(lines),encoding="utf8")
    print("\n".join(lines[:7]))


if __name__=="__main__":
    summary()
