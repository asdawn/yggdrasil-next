"""Geometry and reward references for the world catalogue. Coordinates are north-up."""
from collections import deque

# W01, W02. Number of units per anchor on the first wave, solo and standard.
WAVES = [
    [("桥卫",14,29,1,2),("桥卫",34,29,1,2),("投手",24,36,1,2)],
    [("甲兵",35,25,1,2),("廊弓",14,35,1,2),("廊弓",34,16,0,1)],
    [("双卫",21,26,1,1),("双卫",27,26,1,1)],
    [("镜术士",14,20,1,1)],
    [("浮卫",14,26,1,2),("浮卫",34,26,1,2),("鹰",24,36,2,3)],
    [("石卫",24,26,1,2),("石灵",24,36,2,4)],
    [("风弓",14,26,1,2),("风弓",34,26,1,2),("风犬",24,36,2,3)],
    [("旗官",24,26,1,1),("援兵",14,26,1,2),("援兵",34,26,1,2)],
    [("炉卫",24,26,2,3),("火蝠",24,36,2,4)],
    [("塔心魔像",24,26,1,1),("岩灵",24,36,1,2)],
]
TRIGGERS = [
    ("接断索",[(14,25),(34,25),(24,32)]), ("依次亮旗",[(35,24),(14,33)]),
    ("分拉双卫破印",[(14,26),(34,26)]), ("追踪实影",[(14,20),(34,20),(34,34),(14,34)]),
    ("浮阶双印",[(14,30),(34,30)]), ("轮换石盘",[(14,26),(34,26),(24,36)]),
    ("避风台",[(14,26),(34,26)]), ("关闭号角",[(14,26),(34,26)]),
    ("冷阀停炉",[(21,26),(27,26)]), ("拆臂印",[(14,26),(34,26)]),
]
# Entries are additional, independent rolls in basis points. No extra roll
# for a script objective or for an elite's normal pool.
BONUS = {
    2:[("elite",1000,2000001)],3:[("elite",1200,2000001),("elite",1500,"white_job")],
    4:[("elite",800,2000001)],5:[("hunt",100,"runes"),("elite",2000,"runes"),("elite",1000,2000009)],
    6:[("elite",2000,"white_job"),("elite",1000,2000001)],
    7:[("elite",800,1074040),("elite",600,2000002)],
    8:[("hunt",100,"cold_1"),("elite",1500,"cold_2"),("elite",800,2000002)],
    9:[("elite",1200,2000002)],10:[("elite",1000,2000001)],
    11:[("hunt",100,2000010),("elite",1500,2000010)],
    12:[("hunt",100,2000010),("elite",1500,2000010)],
    23:[("elite",1500,2000035),("elite",300,2000004)],
    24:[("hunt",100,"runes"),("elite",1500,"runes"),("elite",300,2000004)],
    25:[("elite",800,2000004)],26:[("elite",400,2000004)],
    27:[("elite",500,"set_2")],28:[("elite",1000,2000001)],
    29:[("elite",1800,"white_job")],30:[("elite",800,"set_3")],31:[("elite",1000,2000002)],
}
POOLS = {
    "runes":list(range(2000031,2000037)), "white_job":"按已开职业抽主副手，白装",
    "cold_1":"寒地披风·普通", "cold_2":"寒地披风·精良",
    "set_2":"卫队套·精良", "set_3":"卫队套·精英",
}
def flood(free, start):
    if start not in free:
        raise ValueError(f"blocked spawn {start}")
    seen = {start}
    queue = deque([start])
    while queue:
        x,y = queue.popleft()
        for pos in ((x+1,y),(x-1,y),(x,y-1),(x,y+1)):
            if pos in free and pos not in seen:
                seen.add(pos)
                queue.append(pos)
    return seen

def runs(free,w,h):
    rows = []
    for y in range(h):
        start = None
        for x in range(w+1):
            if (x,y) in free:
                if start is None:
                    start=x
            elif start is not None:
                rows.append([start,y,x-start])
                start=None
    return rows

def blueprint(index, shape, params, origin, level, mobs):
    """W01 §2.2. Local design grid only. Do not replace the multiplayer collision map."""
    u, d, main, side, radius, offset = params
    points = dict(H=(8,32), A=(24,32), B=(48,32), C=(72,32), J=(87,32), U=(48,u), D=(48,d))
    free = set()

    def box(x0,y0,x1,y1):
        return {(x,y) for x in range(x0,x1) for y in range(y0,y1)}

    def road(r, *path):
        path = [points[p] if isinstance(p,str) else p for p in path]
        for (x,y),(b,c) in zip(path,path[1:]):
            assert x==b or y==c
            free.update(box(min(x,b)-r,min(y,c)-r,max(x,b)+r+1,max(y,c)+r+1))

    for key,(x,y) in points.items():
        r = 5 if key in ("H","J") else radius
        free.update(box(x-r,y-r,x+r+1,y+r+1))
    road(main, "H","A",(36,32),(36,32+offset),(48,32+offset),"B","C","J")
    road(side, "A",(24,d),"D",(72,d),"C")
    detour = [(48,43),(72,43)] if index==5 else []
    road(side, "A",(24,u),"U",*detour,(72,u),"C")
    if shape=="井":
        free.difference_update(box(33,30,36,35))
        free.update(box(33,31,36,34))
    if index==5:
        free.update(box(55,47,65,56) | box(52,50,56,53))
        points["箱"] = (61,51)
    if index in (141,143):
        # Both starter trails keep the existing southern ranged pack and
        # provide a route through the five encounters on the northern ridge.
        road(2, "D",(61,16),(61,24),(72,24),"C")
        road(2, "U",(55,u),(55,42),(63,42),(63,52),(67,52),(67,40),
             (74,40),(74,47),(80,47),(80,55))
        road(2, (80,47),(80,32))
        points["北"] = (80,55)
    # Reuse W01 roads in each wing. The only two camps are on the
    # external ends of the main road. The gallery puzzle stays local.
    free |= {(191-x,y) for x,y in free}
    free |= {(x,127-y) for x,y in free}
    free |= box(85,30,107,35) | box(85,93,107,98)
    free |= box(22,45,27,83) | box(165,45,170,83)
    if origin:
        free.update(box(0,30,4,35))
    if origin+192<level["size"][0]:
        free.update(box(188,30,192,35))
    points.update(J=(183,32), E=(119,32), N=(24,95), NE=(167,95))
    gates = {
        2: ("倒木", [59,32-main,62,33+main], "撞开后主路通行 600 拍，关闭时走支路。"),
        5: ("谜门", [54,50,55,53], "个人解谜后交互进暗室，未解时北路绕行。"),
        25: ("潮门", [59,d-side,62,d+side+1], "每 320 拍前半通行、后半关闭，主路常开。"),
    }
    name, rect, hint = gates.get(index, ("",[], ""))
    required = {(m[4]-origin,m[5]) for m in mobs} | set(points.values())
    for x,y,*_ in level["links"]:
        if origin<=x<origin+192:
            required.add((x-origin,y))
    assert all(0<=x<192 and 0<=y<128 for x,y in free)
    assert required<=flood(free,points["H"]), index
    if rect:
        sealed = flood(free-box(*rect),points["H"])
        if index==5:
            # Only an interaction, never a bypass from the north lane.
            assert points["箱"] not in sealed and (53,51) in sealed
            required.remove(points["箱"])
        assert required<=sealed, index
    return dict(size=[192,128],shape=shape,walk=runs(free,192,128),points=points,
                gate=name,rect=rect,hint=hint)


def floors(zone_list, scripts):
    floors = {}
    for z in zone_list:
        if not z.get("special"):
            continue
        i=z["slot"]
        def room(x0,y0,x1,y1):
            return {(x,y) for x in range(x0,x1) for y in range(y0,y1)}
        free = room(18,2,31,8)|room(22,7,27,13)|room(7,11,42,42)
        if i==1:
            free-=room(7,21,42,24)-room(12,21,17,24)-room(32,21,37,24)
        if i==2:
            free-=room(7,20,31,22)|room(18,30,42,32)
        if i==5:
            free-=room(7,23,42,26)-room(12,23,17,26)-room(22,23,27,26)-room(32,23,37,26)
        name,points=TRIGGERS[i-1]
        waves = [dict(enemy=n,x=x,y=y,solo=a,standard=b,tick=160 if n=="岩灵" else 0)
                 for n,x,y,a,b in WAVES[i-1]]
        required={(x,y) for _,x,y,_,_ in WAVES[i-1]}|set(points)|{(24,39),(24,14)}
        assert required <= flood(free,(24,5))
        phases = [None] if i!=5 else [[12,23,17,26],[32,23,37,26]]
        for block in phases:
            battle=free-room(22,9,27,11)-(room(*block) if block else set())
            assert required<=flood(battle,(24,14)) and (24,5) not in flood(battle,(24,14))
        floors[z["key"]] = dict(size=[48,48],active=False,spawn=[24,5],start=[24,14],exit=[24,39],
            prepExit=[20,5],supplies=[28,5],ready=[24,8],combatGate=[22,9,27,11],
            walk=runs(free,48,48),phaseWalls=phases if i==5 else [],anchors=waves,
            trigger=name,points=points,script=scripts[i-1],next=f"tower.f{i+1:02}" if i<10 else "tower.camp")
    return floors

def exits(maps):
    links = []
    def pair(a,x,y,b,u,v,bx,by,ax,ay):
        links.extend([[a,x,y,b,bx,by],[b,u,v,a,ax,ay]])
    for key in ("sylvan","arcana"):
        pair("royalia",3 if key=="sylvan" else 92,28,key,48,3,48,28,48,28)
    for city,trail in [("royalia","grassland"),("sylvan","greenmarch"),("arcana","shadowmoor")]:
        pair(city,48,57,trail,3,32,8,32,48,52)
    pair("greenmarch",188,32,"sands",8,27,8,32,183,32)
    pair("greenmarch",183,37,"grassland",200,37,200,32,183,32)
    pair("shadowmoor",188,32,"cave",8,27,8,32,183,32)
    chain = "grassland cave frostvalley elfwood tower sands wasteland".split()
    for a,b in zip(chain,chain[1:]):
        w=maps[a]["w"]
        pair(a,w-4,32,b,3,32,8,32,w-9,32)
    return links

def terrain(root,spec,maps,spawns,sites):
    def lines(path):
        return path.read_text(encoding="utf8").splitlines()
    objects=lines(spec/"maps/fixtures.txt")
    assert objects==lines(root/"settings/maps/fixtures.txt")
    links=exits(maps)
    output={}
    for k,m in maps.items():
        w,h=m["w"],m["h"]
        rows=lines(spec/f"terrain/{k}.terrain")
        assert rows==lines(root/f"settings/maps/{k}.txt"), k
        free=set()
        assert len(rows)==h+2
        for y,row in enumerate(rows[2:]):
            number,*spans=row.split()
            assert int(number)==y
            x=0
            for span in spans:
                length,value=map(int,span.split(":"))
                assert value in (0,1) and length>0
                if value==0:
                    free.update((j,y) for j in range(x,x+length))
                x+=length
            assert x==w
        fixtures=[]
        for raw in objects:
            if raw.startswith(k+" "):
                _,name,x,y,half,depth,size=raw.split()
                x,y,half,depth=map(int,[x,y,half,depth])
                fixtures.append([name,x,y,half,depth,float(size)])
                free-={(xx,yy) for xx in range(x-half,x+half+1) for yy in range(y,y+depth)
                       if name!="gate" or xx!=x}
        merchants=[s for s in sites["merchant"] if s["map"]==k]
        free.difference_update(tuple(s["path"][:2]) for s in merchants)
        gates=[(x,y) for a,x,y,b,u,v in links if a==k]
        gates.extend((u,v) for a,x,y,b,u,v in links if b==k)
        camps=[s for s in sites["safe"] if s["map"]==k]
        seeds=[(m["birth_x"],m["birth_y"])]+[(s["cx"],s["cy"]) for s in camps if "cx" in s]
        valid=set()
        for seed in seeds:
            if seed not in valid:
                valid.update(flood(free,seed))
        targets=[(r[4],r[5]) for zone,actors in spawns.items() if zone.startswith(k+".") for r in actors]
        if set(gates+targets)-valid:
            raise ValueError((k,"inaccessible",set(gates+targets)-valid))
        assert not any(max(abs(x-s["cx"]),abs(y-s["cy"]))<=s["r"] for x,y in targets for s in camps)
        output[k]=dict(size=[w,h],name=m["name"],spawn=seeds[0],walk=runs(free,w,h),safe=camps,
                       fixtures=fixtures,merchants=merchants,links=[link[1:] for link in links if link[0]==k])
    return output,links
