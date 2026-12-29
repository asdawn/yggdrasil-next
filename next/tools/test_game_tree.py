"""Run with python3 -B -m unittest discover -s next/tools -p test_game_tree.py."""
import sqlite3
import unittest

import game_tree as tree


class DesignTests(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        self.db.executescript((tree.TREE/"soul.sql").read_text(encoding="utf8"))
        with self.db:
            self.db.execute("INSERT INTO soul VALUES('a','s','女','守护者',55,200,0,100,0,'west',0,1)")
            self.db.execute("INSERT INTO mastery VALUES('a','s','守护者',3000)")
            self.db.execute("INSERT INTO seal VALUES('a','s','剑',500)")

    def test_gates(self):
        for target,cap in (("west",90), ("north",40)):
            with self.assertRaises(ValueError):
                tree.arrive(self.db,"a","s",target,cap,0,"first",1)
        landing = tree.arrive(self.db,"a","s","north",40,0,"first",1,clamp=True)
        self.assertEqual((landing["active"],landing["recover_to"]),(0,40))
        with self.assertRaises(ValueError):
            tree.arrive(self.db,"a","s","west",90,1,"second",2)
        with self.assertRaises(sqlite3.IntegrityError):
            tree.arrive(self.db,"a","s","west",90,tree.COOLDOWN,"first",2)
        again = tree.arrive(self.db,"a","s","west",90,tree.COOLDOWN,"second",2)
        self.assertEqual(again["recover_to"],55)
        self.assertEqual(self.db.execute("SELECT peak,strength,revision FROM soul").fetchone(),(55,200,3))
        self.assertEqual(self.db.execute("SELECT units FROM mastery").fetchone()[0],3000)
        self.assertEqual(self.db.execute("SELECT units FROM seal").fetchone()[0],500)
        with self.assertRaises(sqlite3.IntegrityError):
            self.db.execute("INSERT INTO seal VALUES('a','s','弓',0)")

    def test_new_and_special(self):
        with self.db:
            self.db.execute("UPDATE soul SET peak=0,strength=0,vitality=0")
        claim = tree.arrive(self.db,"a","s","north",30,0,"fresh",1)
        self.assertEqual(tree.rates("常规",claim["recover_to"]>0),(1,1,1,1,5))
        self.assertEqual(tree.rates("英",True),(2,2,2,2,5))
        self.assertEqual(tree.rates("神",True),(.5,.5,.5,.5,10))
        self.assertEqual(tree.rates("无职",True),(.2,.1,1,1,5))
        self.assertEqual(tree.rates("常规",True),(2,1,10,10,5))

    def test_mappings(self):
        data = tree.catalogue()
        for row in data["legends"]:
            self.assertEqual(sum(row["gain"]),5)
            self.assertEqual(row["rates"][-1],10 if row["track"]=="神" else 5)
            for rule in tree.RULES:
                with self.assertRaises(ValueError):
                    tree.summon(row,rule,1,90,False)
                with self.assertRaises(ValueError):
                    tree.summon(row,rule,200,60,True)
                for culture in data["cultures"]:
                    commands = tree.arrival(data,row["id"],culture,rule,qualified=True)
                    self.assertEqual(commands[0]["skin"],commands[-1]["skin"])
                    self.assertEqual([c["op"] for c in commands],
                                     ["load","title","telegraph","present","release"])
                for level in range(1,201):
                    cue = tree.summon(row,rule,level,90,True)
                    self.assertEqual(sum(cue["axes"]),40+5*(level-1))
                    self.assertEqual(cue["free"],(level-1)*row["rates"][-1])
        for rank in data["ranks"]:
            for pack in data["cultures"].values():
                s = rank["rank"]
                for job in tree.JOBS:
                    view = tree.appearance(pack,s,job)
                    self.assertEqual(view["job"],pack["jobs"][job]["title"])
                self.assertEqual(sum(lo<=s<hi or s==hi==90 for _,lo,hi in pack["ladder"]),1)
        self.assertEqual(data["ranks"][-1]["budget"],995)
        for bad in (1,2.5,18,21):
            with self.assertRaises(ValueError):
                tree.validate_ladder([("a",0,20),("b",bad,30),("c",30,40),("d",40,90)])
        for key,(limit,_) in tree.LUCK.items():
            values = [tree.luck_offsets(i)[key] for i in (0,1,5,50,500,10**6)]
            self.assertEqual(values,sorted(values))
            self.assertLessEqual(values[-1],limit)
        self.assertAlmostEqual(.1*(1+tree.luck_offsets(10**6)["品质"]),.13)
