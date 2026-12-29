"""Compile the shared PC tower and public encounter table from the world atlas."""
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
board = json.loads((ROOT/"doc/world/world.json").read_text(encoding="utf-8"))
levels = []
for number in range(1,11):
    key = f"tower.f{number:02d}"
    data = board["tower"][key]
    zone = board["zones"][key]
    level = {k:data[k] for k in ("walk","points","anchors","trigger","spawn","exit","ready","prepExit")}
    level.update(key=key, name=zone["name"], level=sum(zone["level"])//2)
    if number == 1:
        level["points"] = level["points"][-1:]
    levels.append(level)

bosses = []
drops = {}
# Only emit material drops once the matching smith recipe is playable.
enabled = {"feather_recipe"}  # I02 recipe 531
for key,z in board["zones"].items():
    if z["bonusDesign"]:
        drops[key] = [{**b,"item":str(b["item"])} for b in z["bonusDesign"]
                      if not b["requires"] or b["requires"] in enabled]
    for name in z["focus"]:
        if key not in ("royalia.center","cave.well"):
            bosses.append(dict(zone=key,name=name,x=z["originX"]+68,y=32,level=z["level"][1]))
table = dict(floors=levels,bosses=bosses,drops=drops)
target = ROOT/"src/server/internal/gate/encounters.json"
target.write_bytes((json.dumps(table, ensure_ascii=False, separators=(",",":"))+"\n").encode("utf8"))
print(len(levels),len(bosses),sum(map(len,drops.values())))
