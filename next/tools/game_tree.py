"""Compile the game tree design candidate. Never connect to a player database."""
import argparse
import csv
import json
import math
import re
from pathlib import Path

TREE = Path(__file__).resolve().parents[1] / "游戏树"
# Male/female automatic growth in strength, agility, vitality and spirit.
# Last pair is the number of levels per point of luck.
JOBS = {
    "守护者": ((2,1,1,1), (2,0,2,1), (4,5), "护盾", 120, "格挡"),
    "游侠": ((1,2,1,1), (0,2,2,1), (4,3), "单体", 135, "侦察"),
    "元素师": ((1,1,1,2), (0,1,1,3), (4,4), "范围", 90, "节魔"),
    "祭司": ((0,1,2,2), (1,1,1,2), (4,3), "治疗", 115, "援护"),
    "暗影": ((2,2,0,1), (1,3,0,1), (3,4), "突袭", 145, "潜行"),
    "召唤师": ((1,0,2,2), (0,1,2,2), (5,4), "召唤", 100, "协同"),
}
# Percent conversion of local development. Luck is always local.
RULES = {
    "即时": ([100,100,100,100,100], "毫秒", 6000, "触发被动"),
    "动作": ([110,110,90,90,100], "毫秒", 6000, "辅助分支"),
    "回合": ([95,90,105,110,100], "回合", 2, "第二技能组"),
    "战棋": ([100,95,110,95,100], "己方轮", 2, "第二行动模式"),
}
LUCK = {"品质": (.30,.010), "特效": (.10,.008), "双倍金币": (.15,.006), "爆点": (.05,.005)}
COOLDOWN = 24*3600


def luck_offsets(value):
    if value < 0 or not math.isfinite(value):
        raise ValueError("invalid luck")
    return {k: -cap*math.expm1(-slope*value) for k,(cap,slope) in LUCK.items()}


def rates(track, recovering=False):
    """XP, class, skill, ordinary equipment, free points per level."""
    if track == "英":
        return (2,2,2,2,5)
    if track == "神":
        return (.5,.5,.5,.5,10)
    if track not in ("常规","无职"):
        raise ValueError(track)
    k = .1 if track == "无职" else 1
    return (2*k,k,10*k,10*k,5) if recovering else (k,k,k,k,5)


def arrive(db, account, soul, target, cap, now, token, revision, *, clamp=False):
    """D23 projection and idempotent receipt, for an isolated L0 store only."""
    if not target or not token or type(cap) is not int or not 0 <= cap <= 90:
        raise ValueError("invalid destination")
    key = account,soul
    with db:
        db.execute("BEGIN IMMEDIATE")
        row = db.execute("SELECT leaf,peak,ready_at,revision FROM soul WHERE account=? AND id=?",key).fetchone()
        if row is None:
            raise ValueError("unknown soul")
        src,peak,ready,rev = row
        if src == target or now < ready or revision != rev or (peak > cap and not clamp):
            raise ValueError("closed gate")
        db.execute("INSERT INTO crossing VALUES(?,?,?,?,?,?,?)", (*key,token,src,target,rev,now))
        db.execute("UPDATE soul SET leaf=?,ready_at=?,revision=revision+1 WHERE account=? AND id=?",
                   (target,now+COOLDOWN,*key))
    return dict(active=0, recover_to=min(peak,cap), skill=0, gear=0, secondary=None)


def validate_ladder(rows):
    end = 0
    names = set()
    for name,lo,hi in rows:
        if not name or name in names or type(lo) is not int or type(hi) is not int or lo != end or hi <= lo:
            raise ValueError(f"invalid stage {name} [{lo}, {hi}]")
        names.add(name)
        end = hi
    if end != 90 or len(rows) < 4:
        raise ValueError("incomplete ladder")


def tables():
    # The approved source text owns the stage boundaries and local titles.
    text = next(TREE.glob("01_*.md")).read_text(encoding="utf8").split("## 3. ")[0]
    cultures = json.loads((TREE/"cultures.json").read_text(encoding="utf8"))
    headings = re.split(r"(?m)^### 2\.\d+ [^（\n]+（(\w+)）",text)[1:]
    if len(headings) != 10 or set(headings[::2]) != set(cultures):
        raise ValueError("culture list mismatch")
    for key,part in zip(headings[::2],headings[1::2]):
        pack = cultures[key]
        if set(pack) != {"luck","names","places","roots","art","skills"}:
            raise ValueError(f"non-cosmetic field in {key}")
        if any(not isinstance(v,str) or not v for field in ("names","places","roots","art","skills") for v in pack[field]):
            raise ValueError(key)
        if (not isinstance(pack["luck"],str) or not pack["luck"] or len(pack["art"])!=3 or
                not all(re.fullmatch("#[0-9A-F]{6}",color) for color in pack["art"][:2])):
            raise ValueError(key)
        rows = [(s,int(lo),int(hi)) for s,lo,hi in re.findall(r"(?m)^\| ([^|]+) \| (\d+)–(\d+) \|",part)]
        validate_ladder(rows)
        pack["ladder"] = rows
        flavour = next(line for line in part.splitlines() if line.startswith("**职业风味**"))
        titles = dict(re.findall(r"(\w+)→\*\*([^*]+)\*\*",flavour))
        skills = pack.pop("skills")
        if set(titles) != set(JOBS) or len(skills) != len(JOBS):
            raise ValueError(key)
        pack["jobs"] = {job:dict(title=titles[job],skill=skill,effect=JOBS[job][3],percent=JOBS[job][4])
                        for job,skill in zip(JOBS,skills)}
    return cultures


def legends():
    text = next(TREE.glob("02_*.md")).read_text(encoding="utf8")
    with (TREE/"signatures.csv").open(encoding="utf8") as f:
        signatures = list(csv.DictReader(f))
    out = []
    for line in text.splitlines():
        if not re.match(r"^\| \d+ \|",line):
            continue
        number,name,origin,track,main,sub,_ = (v.strip().replace("**","") for v in line.split("|")[1:-1])
        index = len(out)
        sig = signatures[index]
        track = track.split("→")[-1]
        if number != str(index+1) or number != sig["id"] or track not in ("英","神"):
            raise ValueError(line)
        sex = "男女".index(sig["sex"])
        growth = JOBS[main]
        secondary = None if sub=="—" else dict(job=sub, support=JOBS[sub][5], percent=50)
        out.append(dict(id=int(number),name=name,origin=origin,track=track,sex=sig["sex"],job=main,
                        gain=growth[sex],luck_step=growth[2][sex],rates=rates(track),secondary=secondary,
                        skill=sig["skill"],effect=growth[3],percent=growth[4],gear=sig["equipment"]))
    if len(out)!=39 or len(signatures)!=39 or sum(row["track"]=="神" for row in out)!=5:
        raise ValueError("expected 34 heroes and 5 divine templates")
    return out


def appearance(pack, rank, job):
    """Skin and UI fields only. The rules adapter owns all combat numbers."""
    if type(rank) is not int or not 0 <= rank <= 90:
        raise ValueError("invalid rank")
    stage = next(name for name,lo,hi in pack["ladder"] if lo<=rank<hi or rank==hi==90)
    return dict(stage=stage, job=pack["jobs"][job]["title"], skill=pack["jobs"][job]["skill"],
                primary=pack["art"][0], accent=pack["art"][1], style=pack["art"][2])


def summon(template, rule, level, cap, qualified):
    """Build a local presentation cue. This is separate from soul transfers."""
    if not qualified or rule not in RULES or not 0 <= cap <= 90 or not 1 <= level <= 1+199*cap//90:
        raise ValueError("unavailable incarnation")
    weights,unit,cooldown,mode = RULES[rule]
    skill = dict(name=template["skill"],effect=template["effect"],percent=template["percent"],
                 duration=cooldown,unit=unit)
    return dict(skin=template["id"],equipment=template["gear"],origin=template["origin"],
                skill=skill,secondary=template["secondary"],mode=mode,
                axes=[10+(level-1)*v for v in template["gain"]],weights=weights,
                free=(level-1)*template["rates"][-1],luck=5+(level-1)//template["luck_step"])


def arrival(model, number, culture, rule, cap=90, *, qualified=False):
    """Return ordered renderer commands. Each leaf owns its local assets."""
    if number not in range(1,len(model["legends"])+1):
        raise ValueError("unknown template")
    template = model["legends"][number-1]
    cue = summon(template,rule,1,cap,qualified)
    view = appearance(model["cultures"][culture],0,template["job"])
    unit = cue["skill"]["unit"]
    target,hold = {"即时":("area",900),"动作":("contact",600),
                   "回合":("targets",1),"战棋":("cells",1)}[rule]
    return [
        dict(op="load",skin=cue["skin"],equipment=cue["equipment"]),
        dict(op="title",**view),
        dict(op="telegraph",target=target,hold=hold,unit=unit),
        dict(op="present",skill=cue["skill"],wait_for="local_result"),
        dict(op="release",skin=cue["skin"]),
    ]


def catalogue():
    xp = json.loads((TREE.parent/"doc/careers/atlas.json").read_text(encoding="utf8"))["TotalXP"]
    if len(xp)!=200 or xp[0] or any(a>=b for a,b in zip(xp,xp[1:])):
        raise ValueError("invalid level curve")
    ranks = []
    for rank in range(91):
        i = 199*rank//90
        ranks.append(dict(rank=rank,level=i+1,xp=xp[i],budget=5*i,unlock=round(.2+.8*rank/90,8)))
    return dict(ranks=ranks,cultures=tables(),legends=legends(),rules=RULES,jobs=JOBS,luck=LUCK)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check",action="store_true")
    parser.add_argument("--arrival",type=int,choices=range(1,40),metavar="ID")
    parser.add_argument("--culture",default="western")
    parser.add_argument("--rule",default="即时",choices=RULES)
    args = parser.parse_args()
    model = catalogue()
    if args.arrival:
        if args.culture not in model["cultures"]:
            parser.error("unknown culture")
        preview = arrival(model,args.arrival,args.culture,args.rule,qualified=True)
        print(json.dumps(preview,indent=2,ensure_ascii=False))
        raise SystemExit(0)
    path = TREE/"candidate.json"
    data = (json.dumps(model,indent=2,ensure_ascii=False)+"\n").encode()
    if args.check:
        if not path.exists() or data != path.read_bytes():
            raise SystemExit("candidate.json out of date")
    else:
        path.write_bytes(data)
    for name,pack in model["cultures"].items():
        print(name,len(pack["ladder"]),"stages, 6 classes, 0..90 PASS")
    print("91 ranks, 39 templates, 4 adapters PASS")
