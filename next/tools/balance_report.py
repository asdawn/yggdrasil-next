"""Generate the local Chinese field report after balance_audit.py --full.

Run from next with python -B tools/balance_report.py doc/balance/final.
No web server, third party modules or client installation are required.
"""
from argparse import ArgumentParser
from base64 import b64encode
from collections import defaultdict
from html import escape
from pathlib import Path
import os
from statistics import fmean

from balance_audit import PAIRS, paired, read_rows, summarize

JOBS = {1: "战士", 2: "魔法师", 3: "精灵弓手", 90: "拉丝媞雅拉"}
CAMPAIGN_CARDS = {**JOBS, 1: "圣骑士", 11: "剑士", 4: "神官", 5: "刺客", 25: "甘道夫（模拟）"}
RUNE = ["", "风痕", "空鸣", "岩脊", "回响", "潮息", "凝霜"]
LEVELS = (35, 80, 120, 140, 165, 180, 200)


def sockets(root):
    groups = defaultdict(list)
    seen = set()
    for row in read_rows(root / "sockets.csv"):
        job, first, second, level, policy = (int(row[k]) for k in ("job", "first", "second", "level", "policy"))
        key = job, first, second, level, policy
        if key in seen or int(row["packs"]) != 48 * int(row["runs"]):
            raise ValueError("invalid socket trial")
        seen.add(key)
        groups[job, first, second].append(row)
    expected = set()
    for job in JOBS:
        ids = range(2000031, 2000033 if job == 3 else 2000037)
        pairs = [(0, 0)] + [(i, j) for i in ids for j in (0, i+1 if i%2 else i-1)]
        expected.update((job, a, b, lv, p) for a, b in pairs for lv in LEVELS for p in range(3))
    if seen != expected:
        raise ValueError("incomplete socket trial")
    totals = {}
    for key, group in sorted(groups.items()):
        v = {k: sum(float(row[k]) for row in group)
             for k in ("packs", "kills", "downs", "seconds", "net", "potions", "repair", "timeouts")}
        totals[key] = (int(v["packs"]), 3600*v["kills"]/v["seconds"], 100*v["downs"]/v["packs"],
                       v["potions"]/v["packs"], v["repair"]/v["packs"], 3600*v["net"]/v["seconds"], int(v["timeouts"]))
    rows = []
    for (job, first, second), v in totals.items():
        baseline = totals[job, 0, 0]
        rows.append([job, first, second, v[0], *[round(n, 4) for n in v[1:]],
                     round(100*(v[1]/baseline[1]-1), 3)])
    summarize(root, "builds.csv", "job first second packs killsPerHour downsPer100 potionPerPack repairPerPack cashPerHour timeouts speedPct", rows)
    return rows


def wind(root):
    blocks = defaultdict(lambda: defaultdict(dict))
    schedule = {}
    for row in read_rows(root / "wind.csv"):
        job, seed, profile, pair = (int(row[k]) for k in ("job", "seed", "profile", "pair"))
        sequence = row["order"], row["policy"]
        if pair != [0, 31, PAIRS[job]][profile] or schedule.setdefault(seed, sequence) != sequence:
            raise ValueError("wind build or policy mismatch")
        if job in blocks[profile][seed]:
            raise ValueError("repeated character in wind study")
        blocks[profile][seed][job] = {k: int(row[k]) for k in ("xp", "yield", "netCash")}
    if set(blocks) != {0, 1, 2} or len(set(schedule.values())) != 18:
        raise ValueError("missing wind profile or order")
    rows = []
    for profile, data in sorted(blocks.items()):
        if set(data) != set(schedule) or any(set(group) != {1, 2, 3} for group in data.values()):
            raise ValueError("incomplete wind study")
        if any(group[3] != blocks[1][seed][3] for seed, group in data.items()) and profile == 2:
            raise ValueError("archer should share one observation")
        means = [round(fmean(group[j]["xp"] for group in data.values())) for j in (1, 2, 3)]
        rows.append([profile, len(data), *means, *paired(data, "xp"), *paired(data, "yield")])
    summarize(root, "wind_ratios.csv", "profile seeds xp1 xp2 xp3 rx rxLow rxHigh ry ryLow ryHigh", rows)
    return rows


def pct(ratio):
    return f"{(float(ratio)-1)*100:.2f}%"


def table(labels, rows):
    header = "".join(f'<th scope="col">{s}</th>' for s in labels.split())
    body = []
    for title, *cells in rows:
        columns = "".join(f"<td>{cell}</td>" for cell in cells)
        body.append(f'<tr><th scope="row">{title}</th>{columns}</tr>')
    return f'<div class="scroll" tabindex="0"><table><thead><tr>{header}</tr></thead><tbody>{"".join(body)}</tbody></table></div>'


def meter(value, ceiling, name):
    width = min(100, max(0, value*100/ceiling))
    return f'<span class="bar"><i style="width:{width:.2f}%"></i></span>{name}'


def comparison(ratios, metric, limit, recommended=False):
    def cell(r):
        if not r[metric]:
            return "满级"
        if float(r[metric]) > limit:
            state, flag = "bad", "↑"
        elif float(r[metric+"High"]) > limit:
            state, flag = "near", "◇"
        else:
            state, flag = "ok", ""
        return f'<b class="{state}">{pct(r[metric])}{flag}</b><small>{pct(r[metric+"Low"])}–{pct(r[metric+"High"])}</small>'

    rows = []
    for sex, name in [(1, "男"), (2, "女")]:
        for pair, tag in [(0, "空孔"), (99, "本职保底") if recommended else (31, "风痕 → 空鸣")]:
            group = sorted((r for r in ratios if int(r["sex"]) == sex and int(r["pair"]) == pair),
                           key=lambda r: int(r["start"]))
            rows.append([name + " · " + tag, *map(cell, group)])
    return table("角色与孔序 " + " ".join(f"Lv.{lv}" for lv in LEVELS), rows)


def chart(root):
    ratios = list(read_rows(root / "ratios.csv"))
    hours = sum(int(r["seeds"]) for r in read_rows(root / "roles.csv"))
    trips = list(read_rows(root / "journeys.csv"))
    streaks = list(read_rows(root / "streaks.csv"))
    circuits = list(read_rows(root / "circuits.csv"))
    extended = wind(root)
    layouts = sockets(root)

    def count(key, limit):
        entries = [float(r[key]) for r in ratios if r[key]]
        return f"{sum(x<=limit for x in entries)} / {len(entries)}"

    marks = [("模拟角色小时", f"{hours:,}"), ("完成成长路线", str(sum(int(r["seeds"]) for r in trips))),
             ("经验差 ≤ 15%", count("rx", 1.15)), ("净产出差 ≤ 20%", count("ry", 1.20))]
    cards = "".join(f"<div><strong>{value}</strong>{label}</div>" for label, value in marks)
    data = []
    for r in trips:
        job, pair, h = int(r["job"]), int(r["pair"]), float(r["hours"])
        title = "空孔" if pair == 0 else RUNE[pair-30] + " → " + RUNE[pair-29]
        data.append([CAMPAIGN_CARDS[job], title, meter(h, 55, f"{h:.1f}"), f'{float(r["hours95"]):.1f}',
                     f'{float(r["deaths"]):.1f}', f'{float(r["purchases"])/10000:.1f}',
                     f'{float(r["repairs"])/10000:.1f}', f'{float(r["wallet"])/10000:.1f}',
                     f'{float(r["recyclable"]):.1f}'])
    journey = table("角色 主手 用时/h P95/h 倒地/次 药费/万 维修/万 钱包/万 可拆/件", data)
    detail = []
    for job, title in JOBS.items():
        rows = []
        for j, first, second, _, rate, downs, potions, repair, cash, _, delta in layouts:
            if job != j:
                continue
            name = RUNE[first-2000030] if first else "空孔"
            if second:
                name += " → " + RUNE[second-2000030]
            rows.append([name, f"{rate:.1f}", f"{delta:+.2f}%", f"{downs:.2f}",
                         f"{potions:,.0f}", f"{repair:,.0f}", f"{cash/10000:.2f}"])
        breakdown = table("孔序 击杀/小时 相比空孔 倒地/百群 药费/群 维修/群 每小时净现金/万", rows)
        detail.append(f"<details><summary>{title} · {len(rows)} 种搭配</summary>{breakdown}</details>")

    def skill_stats(job, version):
        selected = [r for r in streaks if int(r["job"]) == job and int(r["variant"]) == version]
        sums = lambda k: sum(int(r[k]) for r in selected)
        casts = [sums(f"s{i}") for i in range(1, 5)]
        return (100*max(casts)/sum(casts), 100*sums("downs")/sums("groups"),
                100*sums("lossRuns")/sums("runs"))

    usage = []
    for j, name in JOBS.items():
        old, new = skill_stats(j, 0), skill_stats(j, 4)
        usage.append([name, f"{old[0]:.1f}%", meter(new[0], 100, f"{new[0]:.1f}%"),
                      f"{old[1]:.2f} → {new[1]:.2f}", f"{old[2]:.2f}% → {new[2]:.2f}%"])
    skills = table("角色 原主力占比 现主力占比 每百群倒地次数 亏损路线占比", usage)
    other = ""
    if (root / "starter_ratios.csv").exists():
        sample = list(read_rows(root / "starter_ratios.csv"))
        count_extra = sum(int(r["seeds"]) for r in read_rows(root / "starter_roles.csv"))
        other = f"""<details><summary>展开职业保底孔序对照 · {count_extra:,} 角色小时</summary>
<p>另用 {sample[0]["seeds"]} 个种子，交叉测试全部 18 种打法和场地次序。战士用岩脊和回响，法师用潮息和凝霜，弓手用风痕和空鸣。上方四项指标只统计主试验。</p>
<h3>经验差距</h3>{comparison(sample, "rx", 1.15, True)}
<h3>净产出差距</h3>{comparison(sample, "ry", 1.2, True)}</details>"""
    check = table("35级男性 战士经验 法师经验 弓手经验 经验差 95%区间 净产出差",
                  [[["空孔", "统一风痕 → 空鸣", "职业保底孔序"][i], f"{a:,}", f"{b:,}", f"{c:,}",
                    pct(rx), pct(lo)+"–"+pct(hi), pct(ry)] for i, _, a, b, c, rx, lo, hi, ry, *_ in extended])
    project = Path(__file__).resolve().parents[1]
    catalogue = project / "doc/world/zones.csv"
    names = {r["区域键"]: escape(r["区域"]) for r in read_rows(catalogue)}
    terrain = defaultdict(dict)
    for r in circuits:
        lv, player = int(r["zoneLevel"]), int(r["character"])
        key = lv, names[r["zone"]]
        terrain[key].setdefault(player-lv, []).append(float(r["netPerHour"])/10000)
    money = []
    for (lv, zone), d in sorted(terrain.items()):
        near = fmean(d[0])
        above = f"{fmean(d[40]):.2f}" if 40 in d else "超出等级上限"
        money.append([zone, lv, meter(near, 120, f"{near:.2f}"), f"{min(d[0]):.2f}–{max(d[0]):.2f}", above])
    zones = table("区域 中位等级 同级净现金 四职业均值范围 高出40级", money)
    stress_n = sum(int(r["groups"]) for r in streaks)
    badges = []
    for i in range(1, 7):
        data = (project / f"art/runes/r{i}_64.png").read_bytes()
        encoded = b64encode(data).decode("ascii")
        badges.append(f'<img alt="" src="data:image/png;base64,{encoded}">')
    try:
        docs = Path(os.path.relpath(project / "doc", root)).as_posix()
    except ValueError:  # Windows output located on a different drive
        docs = (project / "doc").as_uri()
    sample = "小样本流程验证 · " if hours < 7056 else ""
    note = ""
    if (root / "cap/starter_hours.csv").exists():
        note = ('<p class="note">调整末区祭司后，同种子复测替换了两张职业对照表的 200 级数据。'
                '满级男性本职保底组的净产出差从 29.45% 降至 14.88%。其余小时样本最高到 182 级，无法遇到这名 197 级敌人。成长、固定装等、连战与巡猎表仍为调整前记录。</p>')
    return f"""<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>遗迹传说 · 野外平衡复核</title>
<style>{STYLE}</style>
</head>
<body><main>
<header><div class="mark" aria-hidden="true">{"".join(badges)}</div>
<div class="eyebrow">遗迹传说　 /　 PC 野外测试</div>
<h1>野外平衡复核</h1>
<p>{sample}单人模拟 · 23 个野外区 · 104 群常驻怪物 · 4 个可玩角色</p>
<nav><a href="#xp">职业差距</a><a href="#growth">升级和开销</a><a href="#holes">刻纹搭配</a><a href="#skills">技能选择</a><a href="#zones">巡猎收益</a></nav></header>
<section class="metrics">{cards}</section>{note}
<section id="xp"><h2>三职业每小时差距</h2>
<p>各组用最高职业均值除以最低职业均值再减 1。分别比较战士、法师与弓手。英灵有双倍经验，单独列入成长记录。</p>
<h3>经验差距 · 目标 15% 以内</h3>{comparison(ratios, "rx", 1.15)}
<p class="note">小字为成对重抽样的 95% 区间。◇ 表示区间上限超过目标，↑ 表示点估计超标。200 级无升级经验。</p>
<details><summary>展开净产出差距 · 目标 20% 以内</summary>{comparison(ratios, "ry", 1.20)}
<p>用地面 AQUA 加可交易掉落参考价，扣除消耗药水的采购价和修理费。售出武器不重复计入。</p></details>
<details open><summary>35 级男性角色的独立加样</summary>
<p>使用 {extended[0][1]} 个新种子。每种策略覆盖六种狩猎顺序。弓手两条刻纹路线使用同一组合，复用相同的观测值。</p>{check}
<p>本表包含升级和换武器，未并入上方的主要样本。刻纹路线会保留白装至满足换刻条件。</p></details>{other}
</section>
<section id="growth"><h2>从 1 级走到 200 级</h2>
<p>起始钱包为空，计算买药、修理、刻纹、倒地和回城。每行是 {trips[0]["seeds"]} 条路线的均值。P95 表示至少 95% 的样本在这一时间内完成。</p>
{journey}
<p class="note">钱包和开销均为万 AQUA。可拆件数只统计换下的普通野外装备，未自动拆解。模拟假定按等级获得技能书，未计剧情、人工整理背包和排队时间。</p></section>
<section id="holes"><h2>同一套装备的孔序比较</h2>
<p>固定等级、装备、主属性投入和怪群顺序。每种搭配共 {layouts[0][3]:,} 群，横跨 7 个等级、3 种策略。每群之间计 4 秒。点击角色展开单孔、双孔和反序的结果。</p>
{"".join(detail)}
<p class="note">击杀速度按总击杀除以总模拟时间。该对照沿用固定装等，不计刻纹费、换装和回城。品质提升与保命效果不一定能体现为现金。英灵沿用预设装备，模型中不收武器修理费。</p></section>
<section id="skills"><h2>技能与风险</h2><p>在相同怪物和路线下比较早期技能方案与当前方案，共 {stress_n:,} 群。主力占比按使用次数最多的一招除以所有主动技能次数计算，排除普攻。</p>
{skills}
<p class="note">连战中的角色不升级，缺药时计购买成本。模拟未还原走位闪避、多人分工或操作手感。使用集中度提示技能选择偏好，不能单独衡量乐趣。</p></section>
<section id="zones"><h2>实际地形巡猎</h2>
<details><summary>查看 23 区的净现金 · 万 AQUA / 小时</summary><p>从西营出发，按地形寻路并等待怪物刷新。按各角色在区域内的平均净收入等权计算，扣除补药和修理费。高出 40 级的路线只覆盖不超过 200 级的角色。</p>{zones}</details></section>
<footer><a href="{escape(docs)}/balance/README.md">实验口径</a><a href="{escape(docs)}/art/runes/README.md">刻纹操作</a><a href="ratios.csv">职业比较</a><a href="campaign.csv">成长记录</a><a href="builds.csv">孔序结果</a><a href="circuits.csv">巡猎记录</a></footer>
</main></body></html>"""


STYLE = """
:root {color-scheme:dark;--gold:#edcf96;--soft:#a8bbbd;--line:#2c4149;--mint:#8cdecb}
* {box-sizing:border-box}
body {margin:0;background:radial-gradient(ellipse at 85% 0,#17343e 0,transparent 660px),#0c161d;
      color:#e9efee;font:15px/1.65 "Microsoft YaHei UI","PingFang SC",sans-serif;font-variant-numeric:tabular-nums}
main {max-width:1180px;margin:auto;padding:44px clamp(14px,4vw,52px)}
header {position:relative}
.mark {float:right;margin-top:22px}
img {width:clamp(34px,5vw,62px)}
.eyebrow,h3 {color:var(--gold);font-size:15px;font-weight:500;letter-spacing:.12em}
h1,h2 {font-family:"Songti SC",SimSun,serif;margin:8px 0;letter-spacing:.04em}
h1 {font-size:clamp(29px,5vw,48px);font-weight:600}
h2 {font-size:25px;border-left:3px solid var(--gold);padding-left:14px}
a {color:var(--mint);text-decoration:none;margin-right:24px;display:inline-block;padding:6px 0}
a:hover,a:focus-visible {text-decoration:underline}
p {color:#c2ced0;margin:10px 0 18px}
section {margin:36px 0;scroll-margin-top:20px}
.metrics {display:grid;grid-template-columns:repeat(4,1fr);gap:10px}
.metrics div {padding:12px 19px 18px;border:1px solid #344c53;border-radius:10px;background:#152731;color:#bed0d0}
strong {display:block;font:600 30px/1.6 Georgia,serif;color:var(--gold);font-variant-numeric:lining-nums tabular-nums}
.scroll {overflow:auto;border:1px solid var(--line);border-radius:9px}
table {border-collapse:collapse;width:100%;white-space:nowrap;font-size:14px;text-align:right;background:#101f28}
td,th {padding:11px 13px;border-bottom:1px solid var(--line)}
tr:last-child td,tr:last-child th {border:0}
th {font-weight:500}
thead {color:var(--gold);background:#1b303a}
th:first-child {text-align:left}
tbody tr:hover {background:#233942}
small {color:var(--soft);display:block;font-size:11px}
.ok {color:var(--mint)}
.near {color:#ffd181}
.bad {color:#ff998a}
.note,footer {color:var(--soft);font-size:13px}
.bar {width:72px;height:6px;display:inline-block;margin-right:10px;vertical-align:middle;overflow:hidden;background:#30434c;border-radius:4px}
i {display:block;background:var(--mint);height:100%}
details,footer {border-top:1px solid var(--line);padding:8px 0}
summary {color:#bde0d8;cursor:pointer;padding:8px 0}
summary:hover {color:white}
details[open] summary {color:var(--gold)}
@media(max-width:760px){main{padding-top:18px}.mark{float:none;margin:0 0 10px}.metrics{grid-template-columns:repeat(2,1fr)}
.metrics div{padding:10px}strong{font-size:23px}h2{font-size:21px}th:first-child{position:sticky;left:0;background:#172934}}
"""


if __name__ == "__main__":
    parser = ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    directory = parser.parse_args().root
    (directory / "index.html").write_text(chart(directory.resolve()), encoding="utf-8")
