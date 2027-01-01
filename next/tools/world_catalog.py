"""Build the PC world handoff from checked-in terrain, display tables and design rules."""
import argparse
import csv
from collections import defaultdict
from world_layout import BONUS, POOLS, blueprint, floors, terrain
from pathlib import Path
import io
import json
import re
import tomllib

ROOT = Path(__file__).resolve().parents[1]
SPEC = ROOT / "settings/dataspec_next"
DEST = ROOT / "doc/world"
SOURCE = ROOT / "开发指导/详设"
KINDS = ["", "装备", "药品", "材料", "纹片", "技能书", "任务证物", "重配物"]
AI = {"M":"近战","W":"追击","S":"群袭","R":"远射","B":"蓄力重击","X":"首领脚本"}
TOWER = [
    "桥卫M 投手R","廊弓R 甲兵M","双卫B","镜术士R","浮卫M 鹰S",
    "石卫B 石灵S","风弓R 风犬W","旗官R 援兵M","炉卫M 火蝠S","塔心魔像X 岩灵S",
]
BOSSES = {
    "royalia.center": "岩角牛", "cave.well":"蛛后 铜螯守闸者", "cave.horn":"牛首卫士",
    "frostvalley.grotto":"冰晶女王", "sands.temple":"深海守卫",
    "wasteland.lava":"混沌领主", "wasteland.throne":"魔王",
}
SPECIAL = {
    "royalia.center":"狮门守车，西侧铁匠、东仓库与集市、南驿站",
    "sylvan.center":"弓手出生、药商、仓库、猎证与铁匠，北门接林地",
    "arcana.center":"法师出生、药商、仓库、猎证与铁匠，北门接荒原",
    "greenmarch.trail":"西营近战练习，南路钩尾蝎，北线12–20级，东口通海底",
    "shadowmoor.trail":"西营蜘蛛群，北线12–20级，东路躲陨石，东口通西井",
    "tower.camp":"营地整备与撤回，十层独立私场，公共区不刷怪",
}
GOAL = {
    1:"猎证与兽牙计数，交付另发书", 2:"清道完成，第三技能书另领",
    4:"蛛后胜利装备池 Lv22，金靴基准6%，首胜辉石·魂，寻宝交付另领第四书",
    5:"暗室首探 Lv40 白职装、配方残片", 6:"牛首厅 Lv45 白职装",
    8:"背风岩道首探 Lv50 寒地披风",9:"女王 Lv65 首领池，15% 辉石·魂",
    10:"一转记录",12:"净化孢源 林羽材×2，配方未开只记完成",
    15:"完成第1段 谐音碎片×1绑定",18:"完成第2段 谐音碎片×1绑定",21:"完成第3段 谐音碎片×1绑定",
    22:"卫队图样×1，指定独行悬赏另给守护残片×1绑定",23:"拱门首探 潮息×1",
    26:"Lv135 首领池，传说档海神纹章，二转凭证单独记账",
    27:"截运 Lv140 卫队套·精良",28:"独行只开深层通路，世界首领另结算",
    29:"救俘 Lv165 白职装",30:"拆门 Lv180 卫队套·精英",31:"王座 Lv195 前线池，首通纹饰",
    140:"本地猎证",141:"本地猎证进度，北线沿用常驻池",142:"本地猎证",143:"本地猎证进度，北线沿用常驻池"
}
def source(name):
    return tomllib.loads((SPEC/(name+".toml")).read_text(encoding="utf-8"))

def csv_data(headers, rows):
    buff = io.StringIO(newline="")
    out = csv.writer(buff,lineterminator="\n")
    out.writerow(headers.split())
    out.writerows(rows)
    return buff.getvalue().encode("utf-8-sig")

def art_key(t):
    key = t["key"]
    if (key.startswith("gear.") and t["id"]<1071000) or 1076000<=t["id"]<1079000:
        return "gear."+str((t["id"]-1000000)//1000)
    return "item."+str(t["id"])

def build():
    maps = {m["key"]:m for m in source("maps/maps")["map"]}
    zones = source("maps/zones")["zone"]
    zones.insert(13, dict(key="tower.camp",name="德尔斐营地",parent="tower",slot=0,id=0))
    items = sorted(source("items/items")["item"],key=lambda t:t["id"])
    files = {}
    families = defaultdict(list)
    for t in items:
        families[art_key(t)].append(t)
    files["items.csv"] = csv_data("物品ID 键 名称 类别 职业号 部位 需求等级 堆叠 美术键",
        ((t["id"],t["key"],t["name"],KINDS[t["kind"]],t.get("job",0),t.get("slot",0),t.get("req_lv",0),t["stack"],art_key(t)) for t in items))
    files["item_art.csv"] = csv_data("美术键 名称 类别 起始ID 结束ID 模板数量",
        ((k,re.sub(r"·\d+$","",g[0]["name"]),KINDS[g[0]["kind"]],g[0]["id"],g[-1]["id"],len(g)) for k,g in families.items()))
    layout = {}
    design=(SOURCE/"W01_地图寻路与区域.md").read_text(encoding="utf-8")
    shapes={k:list(map(int,params.split(","))) for k,params in
            re.findall(r"([田谷井岔坛岩林潮垒])\s*\(([\d,\s-]+)\)",design)}
    assert len(shapes)==9
    for line in design.splitlines():
        fields = line.split(maxsplit=5)
        if len(fields)==6 and re.fullmatch(r"\d\d",fields[0]) and "–" in fields[2]:
            layout[int(fields[0])] = fields
    assert len(layout)==31, layout.keys()
    spawns = defaultdict(list)
    for line in (ROOT/"settings/maps/mobs.txt").read_text(encoding="utf8").splitlines():
        if not line or line.startswith("#"):
            continue
        key,name,ai,lv,elite,x,y,slot = line.split()
        spawns[key].append([name,ai,int(lv),int(elite),int(x),int(y),int(slot)])
    mob = defaultdict(list)
    ids={t["id"]:t for t in items}
    assert len(ids)==len(items)
    scripts=(SOURCE/"W02_委托与副本脚本.md").read_text(encoding="utf8").split("## 6. ")[1].split("## 7.")[0]
    steps=[line for line in scripts.splitlines() if re.match(r"^\d+\. ",line)]
    assert len(steps)==10
    public,links=terrain(ROOT,SPEC,maps,spawns,source("maps/sites"))
    towers=floors(zones,steps)
    assert len(towers)==10
    files["crossings.csv"]=csv_data("起点地图 出口X 出口Y 终点地图 落点X 落点Y",links)
    areas = []
    field = {}
    draft = {}
    def title(item):
        if isinstance(item,int):
            return ids[item]["name"]+("，配方开放后" if item==2000010 else "")
        return {"runes":"等权六纹片","white_job":"白职装"}.get(item,POOLS[item])
    loot = []
    for z in zones:
        k,p = z["key"],z["parent"]
        idx = z["id"]-100 if 101<=z["id"]<=131 else z["id"]
        private = bool(z.get("special"))
        if private:
            assert p=="tower"
        if k in SPECIAL:
            feature = SPECIAL[k]
            shape = "田" if spawns[k] else "营" if p=="tower" else "城"
        else:
            _,slug,band,shape,_,feature = layout[idx]
            assert k.split(".")[1]==slug.rstrip("*") and band==f'{z["lo"]}–{z["hi"]}', k
        mode = "私场设计" if private else ("公共猎场" if spawns[k] else "安全与整备")
        actors = list(dict.fromkeys(n[0] for n in spawns[k]))
        for name,ai,lv,elite,x,y,slot in spawns[k]:
            mob[name].append((k,AI[ai],lv,lv,"精英" if elite else "常驻"))
        if private:
            for token in TOWER[z["slot"]-1].split():
                name = token[:-1]
                actors.append(name)
                mob[name].append((k,AI[token[-1]],z["lo"],z["hi"],"塔内脚本"))
        extra = BOSSES.get(k,"").split()
        for name in extra:
            mob[name].append((k,AI["X"],z.get("lo",1),z.get("hi",10),"独立战斗"))
        size = "48×48" if private else f'{maps[p]["w"]}×{maps[p]["h"]}'
        origin = z["slot"]*192 if not private else 0
        areas.append([p,maps[p]["name"],k,z["name"],mode,size,origin,shape,z.get("lo",""),z.get("hi",""),feature,"、".join(actors),"、".join(extra),len(spawns[k])])
        rolls=BONUS.get(idx,[])
        extras=defaultdict(list)
        for mode_,bp,tpl in rolls:
            assert 0<bp<=10000 and any(r[3]==int(mode_=="elite") for r in spawns[k])
            extras[mode_].append(f"{bp/100:g}% "+title(tpl))
        if k=="royalia.center":
            goal="守车，委托与工坊"
        else:
            goal=GOAL.get(idx,"无物品奖励" if private else "")
        loot.append([k,z["name"],"常驻池" if spawns[k] else "无","，".join(extras["hunt"]) or "无","，".join(extras["elite"]) or "无",goal])
        draft[k]=dict(map=p,name=z["name"],mode=mode,originX=origin,level=[z.get("lo"),z.get("hi")],
                      layout=feature,focus=extra,goal=goal,scripted=actors if private else [],
                      bonusDesign=[dict(source=group,bp=bp,item=tpl,title=title(tpl),requires="feather_recipe" if tpl==2000010 else None)
                                   for group,bp,tpl in rolls])
        if spawns[k]:
            draft[k]["blueprint"]=blueprint(idx,shape,shapes[shape],origin,public[p],spawns[k])
        if not private:
            assert z["slot"]==len(field.setdefault(p,[]))
            field[p].append(dict(key=k,name=z["name"],range=[z.get("lo",0),z.get("hi",0)],
                mobs=[dict(name=n,lo=min(r[2] for r in spawns[k] if r[0]==n),
                           hi=max(r[2] for r in spawns[k] if r[0]==n),elite=any(r[3] for r in spawns[k] if r[0]==n))
                      for n in actors]))
        else:
            assert set(actors)=={r["enemy"] for r in towers[k]["anchors"]}
    assert all(len(field[k])*(192 if m["h"]==128 else 96)==m["w"] for k,m in maps.items())
    assert all(x in ids for x in POOLS["runes"])
    catalog=dict(schema=1,public=public,tower=towers,zones=draft,pools=POOLS,spawns=spawns,
        spawnColumns=["name","ai","level","elite","x","y","slot"],stations=source("maps/stations")["station"],
        live=dict(coinBase=100,coinPerLevel=20,coinBreak=40,coinAfterBreak=5,eliteCoinMultiplier=5,weaponBp=[300,3000],
                  runeBp=[130,1600],powderBp=[300,2500],runePity=[4,9],
                  ordinaryItemBp=2000, equipmentRetentionBp=6000,
                  weaponGuaranteed="1,10,20,30,40,50,60,100,140,...",armourGuaranteed="1,4,7,10,13,20,30,40,50,80,120,...",
                  gearJobs=[1,2,3,4,5,90],normalPotionsBp=[1200,800,8000],potionLevels=[1,40,110],
                  life=[2100001,2100002,2100003],mana=[2100011,2100012,2100013]))
    def encode(value):
        return (json.dumps(value,ensure_ascii=False,separators=(",",":"))+"\n").encode()
    files["world.json"]=encode(catalog)
    page=(ROOT/"tools/world_atlas.html").read_bytes().replace(b"\r\n",b"\n")
    files["index.html"]=page.replace(b"__DATA__",files["world.json"].rstrip().replace(b"</",br"<\/"))
    files[ROOT/"settings/terrain3d/hunting.json"]=encode(field)
    assert set(spawns)=={z["key"] for z in zones}
    files["zones.csv"] = csv_data("地图键 地图 区域键 区域 类型 图幅 区块原点X 地形 建议下限 建议上限 布局与目标 敌群 独立战斗 公共刷怪点",areas)
    files["drops.csv"] = csv_data("区域键 区域 实装基础 常驻追加设计 精英追加设计 目标及私场设计",loot)
    files["spawns.csv"] = csv_data("区域键 怪物 AI 等级 精英 X Y 槽",([k,*row] for k,rows in spawns.items() for row in rows))
    files["monsters.csv"] = csv_data("名称 行为 来源 区域键 等级或建议下限 等级或建议上限 公共刷怪点",
        ([n,"、".join(sorted({r[1] for r in rows})),"、".join(sorted({r[4] for r in rows})),
        "、".join(dict.fromkeys(r[0] for r in rows)),min(r[2] for r in rows),max(r[3] for r in rows),
        sum(r[4] in ("常驻","精英") for r in rows)] for n,rows in mob.items()))
    print(len(maps),"maps",len(zones),"areas",sum(map(len,spawns.values())),"spawns",len(mob),"actors",len(items),"items",len(families),"item families")
    return files

if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--check",action="store_true")
    args=parser.parse_args()
    for name,data in build().items():
        path=DEST/name
        if args.check:
            if not path.is_file() or path.read_bytes()!=data:
                raise SystemExit(f"Stale file {path}")
        else:
            path.parent.mkdir(parents=True,exist_ok=True)
            path.write_bytes(data)
