package dataspec

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

var nextRelPathRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_./-]*$`)

// NextManifest 是 dataspec_next/manifest.toml 的根。
type NextManifest struct {
	Profile  string         `toml:"profile"`
	Schema   int            `toml:"schema"`
	Release  int            `toml:"release"`
	RuleABI  int            `toml:"rule_abi"`
	TickHz   int            `toml:"tick_hz"`
	SpawnMap string         `toml:"spawn_map"`
	Enabled  []string       `toml:"enabled"`
	Packs    []NextPackDecl `toml:"pack"`
	Files    []NextFileDecl `toml:"file"`
}

type NextPackDecl struct {
	ID       string   `toml:"id"`
	Requires []string `toml:"requires"`
}

type NextFileDecl struct {
	Path       string `toml:"path"`
	Kind       string `toml:"kind"`
	Schema     int    `toml:"schema"`
	Pack       string `toml:"pack"`
	SHA256     string `toml:"sha256"`
	Visibility string `toml:"visibility"` // server|display|asset
}

// NextPlace 是八图与区内地名。Open 为 false 的地点只入表，M0 不构造场景。
type NextPlace struct {
	Key    string `toml:"key"`
	Name   string `toml:"name"`
	Kind   string `toml:"kind"`
	Parent string `toml:"parent"`
	Open   bool   `toml:"open"`
	Lo     int    `toml:"lo"`
	Hi     int    `toml:"hi"`
}

// NextZone 是战斗区域。M1 开放迈锡尼和前四区，回廊及以后仍关。
type NextZone struct {
	ID      int    `toml:"id"`
	Key     string `toml:"key"`
	Name    string `toml:"name"`
	Parent  string `toml:"parent"`
	Slot    int    `toml:"slot"`
	Open    bool   `toml:"open"`
	Special bool   `toml:"special"`
	Lo      int    `toml:"lo"`
	Hi      int    `toml:"hi"`
}

var publicZones = func() map[string]bool {
	zones := map[string]bool{"royalia.center": true, "arcana.center": true, "sylvan.center": true}
	for _, m := range fieldMaps() {
		for _, slot := range m.Slots {
			zones[slot.Key] = true
		}
	}
	return zones
}()

// NextMap 是一张公共图。Open 为 false 的图入表并有地形，不进构造集。
type NextMap struct {
	ID     uint32 `toml:"id"`
	Key    string `toml:"key"`
	Name   string `toml:"name"`
	W      int    `toml:"w"`
	H      int    `toml:"h"`
	Biome  string `toml:"biome"`
	Safe   bool   `toml:"safe"`
	Open   bool   `toml:"open"`
	BirthX int    `toml:"birth_x"`
	BirthY int    `toml:"birth_y"`
	Pack   string `toml:"pack"`
}

// NextSafe 是一块安全区。Whole 表示该图每一格可走都安全。
type NextSafe struct {
	Key   string `toml:"key"`
	Map   string `toml:"map"`
	CX    int    `toml:"cx"`
	CY    int    `toml:"cy"`
	R     int    `toml:"r"`
	Whole bool   `toml:"whole"`
}

// NextMerchant 是安全区里的商人。Path 为成对的折返点。
type NextMerchant struct {
	Key   string `toml:"key"`
	Name  string `toml:"name"`
	Map   string `toml:"map"`
	Safe  string `toml:"safe"`
	Moves bool   `toml:"moves"`
	Path  []int  `toml:"path"`
}

type nextMapsFile struct {
	Map []NextMap `toml:"map"`
}

type nextWorldConfig struct {
	TickHz   int    `toml:"tick_hz"`
	SpawnMap string `toml:"spawn_map"`
	BagCap   int    `toml:"bag_cap"`
	EquipN   int    `toml:"equip_slots"`
}

// NextPack 是 CompileNext 的不可变结果。
type NextPack struct {
	Root          string
	Manifest      NextManifest
	RulesDigest   string // 64 小写 hex
	AssetsDigest  string
	DisplayDigest string
	SpawnMap      string
	Enabled       []string
	Maps          map[string]NextMap
	Atlas         []NextMap
	Places        []NextPlace
	Zones         []NextZone
	Mazes         []Maze
	Temple        Maze
	Safes         []NextSafe
	Merchants     []NextMerchant
	Classes       []NextClass
	Items         []NextItem
	Runes         NextRuneRules
	Terrain       map[string]*TerrainGrid
	TerrainSHA    map[string]string // Relative terrain path to the verified digest used in SCENE.
	World         nextWorldConfig
	FileBytes     map[string][]byte // 相对 path → 原始字节（已校验哈希）
}

// CompileNext 按 E01 §2.1 编译 next 规则包；失败不发布半包。
func CompileNext(root string) (*NextPack, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	manPath := filepath.Join(abs, "manifest.toml")
	manBytes, err := os.ReadFile(manPath)
	if err != nil {
		return nil, fmt.Errorf("manifest.toml: %w", err)
	}
	var man NextManifest
	if _, err := toml.Decode(string(manBytes), &man); err != nil {
		return nil, fmt.Errorf("manifest.toml 解析: %w", err)
	}
	if man.Profile != "next" {
		return nil, fmt.Errorf("manifest profile=%q 须为 next", man.Profile)
	}
	if man.Schema != 1 {
		return nil, fmt.Errorf("manifest schema=%d 本编译器仅支持 1", man.Schema)
	}
	if man.Release < 1 {
		return nil, fmt.Errorf("manifest release 须为正整数")
	}
	if man.TickHz != 20 {
		return nil, fmt.Errorf("tick_hz=%d 须为 20", man.TickHz)
	}
	if man.SpawnMap == "" {
		return nil, fmt.Errorf("manifest 缺 spawn_map")
	}
	if len(man.Files) == 0 {
		return nil, fmt.Errorf("manifest 无 [[file]]")
	}
	if err := validateNextPackGraph(man); err != nil {
		return nil, err
	}

	fileBytes := map[string][]byte{}
	terrainSHA := map[string]string{}
	var serverFiles, assetFiles, displayFiles []hashedFile
	seenPath := map[string]bool{}
	for i, f := range man.Files {
		if err := validateNextRelPath(f.Path); err != nil {
			return nil, fmt.Errorf("file[%d]: %w", i, err)
		}
		if seenPath[f.Path] {
			return nil, fmt.Errorf("重复 path %q", f.Path)
		}
		seenPath[f.Path] = true
		if f.Kind == "" || f.Pack == "" {
			return nil, fmt.Errorf("%s: 缺 kind/pack", f.Path)
		}
		switch f.Visibility {
		case "server", "display", "asset":
		default:
			return nil, fmt.Errorf("%s: visibility=%q 非法", f.Path, f.Visibility)
		}
		want := strings.ToLower(strings.TrimSpace(f.SHA256))
		if len(want) != 64 {
			return nil, fmt.Errorf("%s: sha256 须 64 小写 hex", f.Path)
		}
		raw, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(f.Path)))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		sum := sha256.Sum256(raw)
		got := hex.EncodeToString(sum[:])
		if got != want {
			return nil, fmt.Errorf("%s: sha256 不符 want=%s got=%s", f.Path, want, got)
		}
		fileBytes[f.Path] = raw
		if f.Kind == "terrain" {
			terrainSHA[f.Path] = got
		}
		hf := hashedFile{path: f.Path, raw: raw}
		switch f.Visibility {
		case "server":
			serverFiles = append(serverFiles, hf)
		case "asset":
			assetFiles = append(assetFiles, hf)
		case "display":
			displayFiles = append(displayFiles, hf)
		}
	}

	// rules = H(NX-R1, 清单本身 + 所有列出文件)；assets/display 仅各自可见性集合
	allListed := make([]hashedFile, 0, 1+len(man.Files))
	allListed = append(allListed, hashedFile{path: "manifest.toml", raw: manBytes})
	for _, f := range man.Files {
		allListed = append(allListed, hashedFile{path: f.Path, raw: fileBytes[f.Path]})
	}
	rules := domainHash("NX-R1", allListed)
	assets := domainHash("NX-A1", assetFiles)
	display := domainHash("NX-D1", displayFiles)

	pack := &NextPack{
		Root:          abs,
		Manifest:      man,
		RulesDigest:   rules,
		AssetsDigest:  assets,
		DisplayDigest: display,
		SpawnMap:      man.SpawnMap,
		Enabled:       append([]string(nil), man.Enabled...),
		Maps:          map[string]NextMap{},
		Terrain:       map[string]*TerrainGrid{},
		TerrainSHA:    terrainSHA,
		FileBytes:     fileBytes,
	}

	if err := pack.decodeAndValidate(); err != nil {
		return nil, err
	}
	return pack, nil
}

type hashedFile struct {
	path string
	raw  []byte
}

func domainHash(domain string, files []hashedFile) string {
	sorted := append([]hashedFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].path < sorted[j].path })
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	var nbuf [4]byte
	binary.LittleEndian.PutUint32(nbuf[:], uint32(len(sorted)))
	h.Write(nbuf[:])
	for _, f := range sorted {
		pb := []byte(f.path)
		binary.LittleEndian.PutUint32(nbuf[:], uint32(len(pb)))
		h.Write(nbuf[:])
		h.Write(pb)
		var lbuf [8]byte
		binary.LittleEndian.PutUint64(lbuf[:], uint64(len(f.raw)))
		h.Write(lbuf[:])
		h.Write(f.raw)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func validateNextRelPath(p string) error {
	if p == "" || strings.Contains(p, `\`) || strings.Contains(p, "..") {
		return fmt.Errorf("非法 path %q", p)
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") {
		return fmt.Errorf("非法 path %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("非法 path 段 %q in %q", seg, p)
		}
	}
	if !nextRelPathRE.MatchString(p) {
		return fmt.Errorf("path 仅小写 ASCII：%q", p)
	}
	return nil
}

func validateNextPackGraph(man NextManifest) error {
	packs := map[string]NextPackDecl{}
	for _, p := range man.Packs {
		if p.ID == "" {
			return fmt.Errorf("pack 缺 id")
		}
		if _, ok := packs[p.ID]; ok {
			return fmt.Errorf("重复 pack %q", p.ID)
		}
		packs[p.ID] = p
	}
	if _, ok := packs["core"]; !ok {
		return fmt.Errorf("必须声明 pack core")
	}
	enabled := map[string]bool{}
	for _, e := range man.Enabled {
		if _, ok := packs[e]; !ok {
			return fmt.Errorf("enabled 引用未知 pack %q", e)
		}
		enabled[e] = true
	}
	if !enabled["core"] {
		return fmt.Errorf("enabled 必须含 core")
	}
	// 简单依赖：enabled 包的 requires 也须 enabled
	for e := range enabled {
		for _, req := range packs[e].Requires {
			if !enabled[req] {
				return fmt.Errorf("pack %s 需要 %s 但未 enabled", e, req)
			}
		}
	}
	for _, f := range man.Files {
		if _, ok := packs[f.Pack]; !ok {
			return fmt.Errorf("%s 引用未知 pack %q", f.Path, f.Pack)
		}
	}
	return nil
}

func (p *NextPack) decodeAndValidate() error {
	byKind := map[string][]string{}
	for _, f := range p.Manifest.Files {
		byKind[f.Kind] = append(byKind[f.Kind], f.Path)
	}
	need := []string{
		"world_config", "place_catalog", "map_list", "zone_list", "station_list", "site_list",
		"class_list", "look_list", "birth_scheme", "starter_template", "item_list", "rune_rules",
		"maze_list", "terrain", "fixture_list", "ui_index", "asset_index",
	}
	for _, k := range need {
		if len(byKind[k]) == 0 {
			return fmt.Errorf("缺必需 kind=%s", k)
		}
	}

	wcPath := byKind["world_config"][0]
	var wc nextWorldConfig
	if _, err := toml.Decode(string(p.FileBytes[wcPath]), &wc); err != nil {
		return fmt.Errorf("%s: %w", wcPath, err)
	}
	if wc.TickHz != 20 {
		return fmt.Errorf("%s: tick_hz=%d", wcPath, wc.TickHz)
	}
	if wc.SpawnMap == "" {
		wc.SpawnMap = p.SpawnMap
	}
	if wc.SpawnMap != p.SpawnMap {
		return fmt.Errorf("world spawn_map=%q ≠ manifest %q", wc.SpawnMap, p.SpawnMap)
	}
	if wc.BagCap != 48 {
		return fmt.Errorf("%s: bag_cap=%d 须 48", wcPath, wc.BagCap)
	}
	if wc.EquipN != 11 {
		return fmt.Errorf("%s: equip_slots=%d 须 11", wcPath, wc.EquipN)
	}
	p.World = wc

	mapsPath := byKind["map_list"][0]
	var mf nextMapsFile
	if _, err := toml.Decode(string(p.FileBytes[mapsPath]), &mf); err != nil {
		return fmt.Errorf("%s: %w", mapsPath, err)
	}
	if len(mf.Map) != 12 {
		return fmt.Errorf("%s: 公共图数=%d", mapsPath, len(mf.Map))
	}
	ids := map[uint32]string{}
	seen := map[string]bool{}
	openN := 0
	p.Atlas = append([]NextMap(nil), mf.Map...)
	for _, m := range mf.Map {
		if m.Key == "" || m.ID == 0 || m.Name == "" {
			return fmt.Errorf("%s: 地图缺 id/key/name", mapsPath)
		}
		w, h, ok := PublicMapSize(m.Key)
		if !ok || m.W != w || m.H != h {
			return fmt.Errorf("map %s 尺寸 %dx%d", m.Key, m.W, m.H)
		}
		bx, by, ok := PublicBirth(m.Key)
		if !ok || m.BirthX != bx || m.BirthY != by {
			return fmt.Errorf("map %s 出生点 (%d,%d)", m.Key, m.BirthX, m.BirthY)
		}
		if seen[m.Key] {
			return fmt.Errorf("重复 map key %q", m.Key)
		}
		seen[m.Key] = true
		if prev, ok := ids[m.ID]; ok {
			return fmt.Errorf("重复 map id %d (%s/%s)", m.ID, prev, m.Key)
		}
		ids[m.ID] = m.Key
		if m.Key == "royalia" {
			if !m.Safe || !m.Open {
				return fmt.Errorf("迈锡尼必须整图安全并开放")
			}
		} else if m.Safe != Town(m.Key) || m.Open {
			return fmt.Errorf("map %s 安全或构造标记有误", m.Key)
		}
		if m.Open {
			openN++
			p.Maps[m.Key] = m
		}
	}
	if openN != 1 || p.Maps[p.SpawnMap].Key != p.SpawnMap {
		return fmt.Errorf("开放地图数=%d", openN)
	}

	// 地形按图录逐张校验。构造集仍只有 open 的图。
	atlas := map[string]NextMap{}
	for _, m := range p.Atlas {
		atlas[m.Key] = m
	}
	for _, path := range byKind["terrain"] {
		base := filepath.Base(filepath.FromSlash(path))
		key := strings.TrimSuffix(base, ".terrain")
		m, ok := atlas[key]
		if !ok {
			return fmt.Errorf("terrain %s 无对应地图", path)
		}
		g, err := ParseTerrain(key, string(p.FileBytes[path]), m.W, m.H)
		if err != nil {
			return err
		}
		if g.Blocked[m.BirthY*m.W+m.BirthX] {
			return fmt.Errorf("terrain %s: 出生点 (%d,%d) 不可走", key, m.BirthX, m.BirthY)
		}
		p.Terrain[key] = g
	}
	for _, m := range p.Atlas {
		if _, ok := p.Terrain[m.Key]; !ok {
			return fmt.Errorf("map %s 缺 terrain", m.Key)
		}
	}

	if err := p.decodePlaces(byKind["place_catalog"][0]); err != nil {
		return err
	}
	if err := p.decodeZones(byKind["zone_list"][0]); err != nil {
		return err
	}
	if err := p.decodeSites(byKind["site_list"][0]); err != nil {
		return err
	}
	if err := p.decodeFixtures(byKind["fixture_list"][0]); err != nil {
		return err
	}
	if err := p.decodeMazes(byKind["maze_list"][0]); err != nil {
		return err
	}
	if err := p.decodeItems(byKind["item_list"][0]); err != nil {
		return err
	}
	if err := p.decodeRunes(byKind["rune_rules"][0]); err != nil {
		return err
	}
	if err := p.decodeClasses(byKind["class_list"][0]); err != nil {
		return err
	}

	// 轻校验：站点/职业等 TOML 可解析且非空（字段细则交后续卡）
	for _, kind := range []string{"station_list", "class_list", "look_list", "birth_scheme", "starter_template", "ui_index", "asset_index"} {
		path := byKind[kind][0]
		var raw any
		if _, err := toml.Decode(string(p.FileBytes[path]), &raw); err != nil {
			return fmt.Errorf("%s (%s): %w", kind, path, err)
		}
	}
	return nil
}

type nextPlaceFile struct {
	Place []NextPlace `toml:"place"`
}

type nextZoneFile struct {
	Zone []NextZone `toml:"zone"`
}

func (p *NextPack) decodePlaces(path string) error {
	var f nextPlaceFile
	if _, err := toml.Decode(string(p.FileBytes[path]), &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	openMaps := 0
	var well *NextPlace
	for i := range f.Place {
		pl := f.Place[i]
		if pl.Key == "" || pl.Name == "" {
			return fmt.Errorf("%s: place 缺 key/name", path)
		}
		if seen[pl.Key] {
			return fmt.Errorf("%s: 重复 place %s", path, pl.Key)
		}
		seen[pl.Key] = true
		if pl.Kind == "map" && pl.Open {
			openMaps++
			if pl.Key != p.SpawnMap {
				return fmt.Errorf("%s: 不得把整图 %s 放进构造集", path, pl.Key)
			}
		}
		if pl.Key == "cave.well" {
			well = &f.Place[i]
		}
	}
	roy, ok := findPlace(f.Place, "royalia")
	if !ok || roy.Name != "迈锡尼" || !roy.Open {
		return fmt.Errorf("%s: 迈锡尼必须开放", path)
	}
	if well == nil || well.Name != "西井" || !well.Open || well.Parent != "cave" {
		return fmt.Errorf("%s: 西井必须入表且开放", path)
	}
	if openMaps != 1 {
		return fmt.Errorf("%s: 开放地图数=%d", path, openMaps)
	}
	p.Places = f.Place
	names := map[string]string{}
	for _, pl := range f.Place {
		if pl.Kind == "map" {
			names[pl.Key] = pl.Name
		}
	}
	for _, m := range p.Atlas {
		if names[m.Key] != m.Name {
			return fmt.Errorf("地图 %s 展示名 %q 与地名表 %q 不一致", m.Key, m.Name, names[m.Key])
		}
	}
	return nil
}

func (p *NextPack) decodeZones(path string) error {
	var f nextZoneFile
	if _, err := toml.Decode(string(p.FileBytes[path]), &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	openN := 0
	var well *NextZone
	seen := map[string]bool{}
	names := map[string]string{}
	parents := map[string]bool{}
	for _, pl := range p.Places {
		if pl.Kind == "map" {
			parents[pl.Key] = true
		}
	}
	for i := range f.Zone {
		z := f.Zone[i]
		if z.Key == "" || z.Name == "" || z.ID == 0 {
			return fmt.Errorf("%s: zone 缺 id/key/name", path)
		}
		if seen[z.Key] {
			return fmt.Errorf("%s: 重复 zone %s", path, z.Key)
		}
		seen[z.Key] = true
		if prev := names[z.Name]; prev != "" {
			return fmt.Errorf("%s: 展示名 %q 重复（%s / %s）", path, z.Name, prev, z.Key)
		}
		names[z.Name] = z.Key
		want, ok := ZoneDisplay(z.Key)
		if !ok || z.Name != want {
			return fmt.Errorf("%s: %s 展示名 %q", path, z.Key, z.Name)
		}
		if !parents[z.Parent] {
			return fmt.Errorf("%s: %s 父图 %q", path, z.Key, z.Parent)
		}
		if z.Special != strings.HasPrefix(z.Key, "tower.f") {
			return fmt.Errorf("%s: %s 私场标记不符", path, z.Key)
		}
		if z.Open {
			openN++
			if !publicZones[z.Key] {
				return fmt.Errorf("%s: 不得开放区域 %s", path, z.Key)
			}
		}
		if z.Key == "cave.well" {
			well = &f.Zone[i]
		}

	}
	if openN != len(publicZones) {
		return fmt.Errorf("%s: 开放区域数=%d", path, openN)
	}
	if well == nil || well.Name != "西井" || !well.Open {
		return fmt.Errorf("%s: 西井必须入表且开放", path)
	}
	p.Zones = f.Zone
	return nil
}

type nextSiteFile struct {
	Safe     []NextSafe     `toml:"safe"`
	Merchant []NextMerchant `toml:"merchant"`
}

func (p *NextPack) decodeSites(path string) error {
	var f nextSiteFile
	if _, err := toml.Decode(string(p.FileBytes[path]), &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	atlas := map[string]NextMap{}
	for _, m := range p.Atlas {
		atlas[m.Key] = m
	}
	safes := map[string]NextSafe{}
	for _, s := range f.Safe {
		if s.Key == "" || s.Map == "" {
			return fmt.Errorf("%s: 安全区缺 key/map", path)
		}
		if _, ok := safes[s.Key]; ok {
			return fmt.Errorf("%s: 重复安全区 %s", path, s.Key)
		}
		m, ok := atlas[s.Map]
		if !ok {
			return fmt.Errorf("%s: 安全区 %s 无地图", path, s.Key)
		}
		g := p.Terrain[s.Map]
		if s.Whole {
			if !m.Safe || !Town(s.Map) {
				return fmt.Errorf("%s: %s 不能整图安全", path, s.Key)
			}
		} else {
			if m.Safe || s.R != 5 {
				return fmt.Errorf("%s: %s 半径", path, s.Key)
			}
			for y := s.CY - s.R; y <= s.CY+s.R; y++ {
				for x := s.CX - s.R; x <= s.CX+s.R; x++ {
					if x < 0 || y < 0 || x >= g.W || y >= g.H || g.Blocked[y*g.W+x] {
						return fmt.Errorf("%s: 安全区 %s 含阻挡 (%d,%d)", path, s.Key, x, y)
					}
				}
			}
		}
		safes[s.Key] = s
	}
	seenMerch := map[string]bool{}
	for _, mer := range f.Merchant {
		if mer.Key == "" || mer.Name == "" || !mer.Moves {
			return fmt.Errorf("%s: 商人 %s 缺名或不能走动", path, mer.Key)
		}
		if seenMerch[mer.Key] {
			return fmt.Errorf("%s: 重复商人 %s", path, mer.Key)
		}
		seenMerch[mer.Key] = true
		s, ok := safes[mer.Safe]
		if !ok || s.Map != mer.Map {
			return fmt.Errorf("%s: 商人 %s 不在安全区", path, mer.Key)
		}
		if len(mer.Path) < 4 || len(mer.Path)%2 != 0 {
			return fmt.Errorf("%s: 商人 %s 路径", path, mer.Key)
		}
		g := p.Terrain[mer.Map]
		for i := 0; i < len(mer.Path); i += 2 {
			x, y := mer.Path[i], mer.Path[i+1]
			if x < 0 || y < 0 || x >= g.W || y >= g.H || g.Blocked[y*g.W+x] {
				return fmt.Errorf("%s: 商人 %s 踩墙 (%d,%d)", path, mer.Key, x, y)
			}
			if !s.Whole && cheb(x, y, s.CX, s.CY) > s.R {
				return fmt.Errorf("%s: 商人 %s 走出安全区 (%d,%d)", path, mer.Key, x, y)
			}
		}
	}
	need := map[string]bool{}
	for _, z := range p.Zones {
		if z.Special || Town(z.Parent) {
			continue
		}
		for _, side := range []string{".west", ".east"} {
			key := z.Key + side
			need[key] = true
			s, ok := safes[key]
			cx := z.Slot*FieldWidth + 8
			if side == ".east" {
				cx = z.Slot*FieldWidth + EastCamp
			}
			if !ok || s.Map != z.Parent || s.CX != cx || s.CY != 32 {
				return fmt.Errorf("%s: %s 缺安全框", path, key)
			}
			if !seenMerch[key+".vendor"] {
				return fmt.Errorf("%s: %s 缺商人", path, key)
			}
		}
	}
	for _, key := range []string{"tower.camp.west", "tower.camp.east"} {
		need[key] = true
		s, ok := safes[key]
		cx := 8
		if strings.HasSuffix(key, ".east") {
			cx = 87
		}
		if !ok || s.Map != "tower" || s.CX != cx || s.CY != 32 || !seenMerch[key+".vendor"] {
			return fmt.Errorf("%s: 塔营 %s", path, key)
		}
	}
	for _, k := range []string{"arcana", "sylvan"} {
		need[k+".city"] = true
		if !safes[k+".city"].Whole || !seenMerch[k+".potion"] || !seenMerch[k+".smith"] {
			return fmt.Errorf("缺少新手城安全区或商人 %s", k)
		}
	}
	need["royalia.city"] = true
	if s, ok := safes["royalia.city"]; !ok || !s.Whole {
		return fmt.Errorf("%s: 迈锡尼缺整图安全", path)
	}
	for _, key := range []string{"royalia.potion", "royalia.smith", "royalia.market"} {
		if !seenMerch[key] {
			return fmt.Errorf("%s: 缺 %s", path, key)
		}
	}
	for key := range safes {
		if !need[key] {
			return fmt.Errorf("%s: 多余安全区 %s", path, key)
		}
	}
	p.Safes = f.Safe
	p.Merchants = f.Merchant
	return nil
}

// NextClass 是 next/03 的一职。Open 为 false 的职入表，常规创角不开放。
type NextClass struct {
	ID   int    `toml:"id"`
	Key  string `toml:"key"`
	Name string `toml:"name"`
	Open bool   `toml:"open"`
	Pack string `toml:"pack"`
}

type nextClassFile struct {
	Class []NextClass `toml:"class"`
}

func (p *NextPack) decodeClasses(path string) error {
	var f nextClassFile
	if _, err := toml.Decode(string(p.FileBytes[path]), &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	want := []NextClass{
		{ID: 1, Key: "warrior", Name: "战士", Open: true},
		{ID: 2, Key: "mage", Name: "法师", Open: true},
		{ID: 3, Key: "archer", Name: "弓手", Open: true},
		{ID: 4, Key: "priest", Name: "神官", Open: true},
		{ID: 5, Key: "nightblade", Name: "刺客", Open: true},
	}
	if len(f.Class) != len(want) {
		return fmt.Errorf("%s: 职业数=%d", path, len(f.Class))
	}
	for i, w := range want {
		got := f.Class[i]
		if got.ID != w.ID || got.Key != w.Key || got.Name != w.Name || got.Open != w.Open || got.Pack != "core" {
			return fmt.Errorf("%s: 职业 %d 为 %s/%s open=%v", path, got.ID, got.Key, got.Name, got.Open)
		}
	}
	p.Classes = f.Class
	return nil
}

// NextItem 是 next 物品表的一行。攻防不在这里，按 I01 现算。
type NextItem struct {
	ID      int    `toml:"id"`
	Key     string `toml:"key"`
	Name    string `toml:"name"`
	Kind    int    `toml:"kind"`
	Stack   int    `toml:"stack"`
	Slot    int    `toml:"slot"`
	AltSlot int    `toml:"alt_slot"`
	ReqLv   int    `toml:"req_lv"`
	Job     int    `toml:"job"`
	Skill   int    `toml:"skill"`
}

type nextItemFile struct {
	Item []NextItem `toml:"item"`
}

func (p *NextPack) decodeItems(path string) error {
	var f nextItemFile
	if _, err := toml.Decode(string(p.FileBytes[path]), &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Item) == 0 {
		return fmt.Errorf("%s: 无物品", path)
	}
	seenID := map[int]string{}
	seenKey := map[string]int{}
	for _, it := range f.Item {
		if it.ID <= 0 || it.Key == "" || it.Name == "" {
			return fmt.Errorf("%s: 物品缺 id/key/name", path)
		}
		if it.Kind < 1 || it.Kind > 7 || it.Stack < 1 {
			return fmt.Errorf("%s: %s kind/stack 非法", path, it.Key)
		}
		if prev, ok := seenID[it.ID]; ok {
			return fmt.Errorf("%s: 重复 id %d (%s/%s)", path, it.ID, prev, it.Key)
		}
		if prev, ok := seenKey[it.Key]; ok {
			return fmt.Errorf("%s: 重复 key %s (%d/%d)", path, it.Key, prev, it.ID)
		}
		seenID[it.ID] = it.Key
		seenKey[it.Key] = it.ID
		if strings.HasPrefix(it.Key, "gear.") {
			k, L, err := parseGearKey(it.Key)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			want := 1000000 + 1000*k + L
			if it.ID != want {
				return fmt.Errorf("%s: %s id=%d 应为 %d", path, it.Key, it.ID, want)
			}
		}
		if strings.HasPrefix(it.Key, "book.") {
			j, s, err := parseBookKey(it.Key)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			want := 2200000 + 10*j + s
			if it.ID != want {
				return fmt.Errorf("%s: %s id=%d 应为 %d", path, it.Key, it.ID, want)
			}
		}
	}
	p.Items = f.Item
	return nil
}

func parseGearKey(key string) (int, int, error) {
	var k, L int
	if _, err := fmt.Sscanf(key, "gear.%d.%d", &k, &L); err != nil || k < 1 || L < 1 || L > 200 {
		return 0, 0, fmt.Errorf("非法装备键 %s", key)
	}
	if fmt.Sprintf("gear.%d.%d", k, L) != key {
		return 0, 0, fmt.Errorf("非法装备键 %s", key)
	}
	return k, L, nil
}

func parseBookKey(key string) (int, int, error) {
	var j, s int
	if _, err := fmt.Sscanf(key, "book.%d.%d", &j, &s); err != nil || j < 1 || j > 6 || s < 2 || s > 4 {
		return 0, 0, fmt.Errorf("非法书键 %s", key)
	}
	if fmt.Sprintf("book.%d.%d", j, s) != key {
		return 0, 0, fmt.Errorf("非法书键 %s", key)
	}
	return j, s, nil
}

// NextRuneRules 是白装双孔刻纹。数值来自 I01 §6.3 与 I02 §3.2。
type NextRuneRules struct {
	Rule   nextRuneRule     `toml:"rule"`
	Rune   []nextRuneRow    `toml:"rune"`
	Group  []nextRuneGroup  `toml:"group"`
	Combo  []nextRuneCombo  `toml:"combo"`
	Socket []nextRuneSocket `toml:"socket"`
	Recipe []nextRuneRecipe `toml:"recipe"`
}

type nextRuneRule struct {
	Sockets    int    `toml:"sockets"`
	Quality    int    `toml:"quality"`
	Bind       int    `toml:"bind"`
	Powder     int    `toml:"powder"`
	OtherBases string `toml:"other_bases"`
}

type nextRuneRow struct {
	ID    int    `toml:"id"`
	Key   string `toml:"key"`
	Name  string `toml:"name"`
	Group string `toml:"group"`
	Stat  string `toml:"stat"`
	Value int    `toml:"value"`
}

type nextRuneGroup struct {
	Key   string `toml:"key"`
	Bases []int  `toml:"bases"`
}

type nextRuneCombo struct {
	Key         string `toml:"key"`
	Group       string `toml:"group"`
	Order       []int  `toml:"order"`
	Bases       []int  `toml:"bases"`
	Skill       int    `toml:"skill"`
	Radius      int    `toml:"radius"`
	CoeffBP     int    `toml:"coeff_bp"`
	ExtraSkill  int    `toml:"extra_skill"`
	ExtraTicks  int    `toml:"extra_ticks"`
	ExtendTicks int    `toml:"extend_ticks"`
	Recheck     int    `toml:"recheck"`
	ShieldBP    int    `toml:"shield_bp"`
	ShieldTicks int    `toml:"shield_ticks"`
	IcdTicks    int    `toml:"icd_ticks"`
	WindowTicks int    `toml:"window_ticks"`
	SameRateBP  int    `toml:"same_rate_bp"`
	SwapBP      int    `toml:"swap_bp"`
}

type nextRuneSocket struct {
	Option     int  `toml:"option"`
	Hole       int  `toml:"hole"`
	Powder     int  `toml:"powder"`
	CoinBase   int  `toml:"coin_base"`
	CoinPerLv  int  `toml:"coin_per_lv"`
	Coin       int  `toml:"coin"`
	ReturnRune bool `toml:"return_rune"`
}

type nextRuneRecipe struct {
	ID     int   `toml:"id"`
	Coupon int   `toml:"coupon"`
	Powder int   `toml:"powder"`
	Coin   int   `toml:"coin"`
	Out    []int `toml:"out"`
}

func (p *NextPack) decodeRunes(path string) error {
	var f NextRuneRules
	if _, err := toml.Decode(string(p.FileBytes[path]), &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if f.Rule.Sockets != 2 || f.Rule.Quality != 1 || f.Rule.Bind != 1 || f.Rule.Powder != 2000008 || f.Rule.OtherBases != "any_one_group" {
		return fmt.Errorf("%s: 刻纹总则不符", path)
	}
	byID := map[int]NextItem{}
	for _, it := range p.Items {
		byID[it.ID] = it
	}
	if powder, ok := byID[f.Rule.Powder]; !ok || powder.Key != "m8" || powder.Name != "刻纹粉" {
		return fmt.Errorf("%s: 刻纹粉不在物品表", path)
	}
	wantRune := []nextRuneRow{
		{2000031, "r1", "风痕", "bow", "haste_bp", 100},
		{2000032, "r2", "空鸣", "bow", "hit_bp", 100},
		{2000033, "r3", "岩脊", "shield", "armor", 3},
		{2000034, "r4", "回响", "shield", "hp", 20},
		{2000035, "r5", "潮息", "focus", "mp", 12},
		{2000036, "r6", "凝霜", "focus", "resist_bp", 100},
	}
	if len(f.Rune) != len(wantRune) {
		return fmt.Errorf("%s: 纹片数=%d", path, len(f.Rune))
	}
	for i, w := range wantRune {
		got := f.Rune[i]
		if got != w {
			return fmt.Errorf("%s: 纹片 %d 为 %+v", path, w.ID, got)
		}
		it, ok := byID[w.ID]
		if !ok || it.Key != w.Key || it.Name != w.Name || it.Kind != 4 {
			return fmt.Errorf("%s: 物品表缺纹片 %d", path, w.ID)
		}
	}
	wantGroup := map[string][]int{"bow": {2, 22, 23, 74}, "shield": {11}, "focus": {13}}
	if len(f.Group) != len(wantGroup) {
		return fmt.Errorf("%s: 组数=%d", path, len(f.Group))
	}
	seenBase := map[int]string{}
	for _, g := range f.Group {
		want, ok := wantGroup[g.Key]
		if !ok || !sameInts(g.Bases, want) {
			return fmt.Errorf("%s: 组 %s 基底不符", path, g.Key)
		}
		for _, k := range g.Bases {
			if prev, ok := seenBase[k]; ok {
				return fmt.Errorf("%s: 基底 %d 同时属于 %s 与 %s", path, k, prev, g.Key)
			}
			seenBase[k] = g.Key
			if !gearBaseExists(p.Items, k) {
				return fmt.Errorf("%s: 物品表无基底 %d", path, k)
			}
		}
	}
	if len(f.Combo) != 3 || f.Combo[0].Key != "wind_echo" || f.Combo[1].Key != "rock_echo" || f.Combo[2].Key != "tide_frost" {
		return fmt.Errorf("%s: 组合不符", path)
	}
	if !sameInts(f.Combo[0].Order, []int{2000031, 2000032}) || !sameInts(f.Combo[0].Bases, []int{23, 74}) || f.Combo[0].ExtraTicks != 4 {
		return fmt.Errorf("%s: 风痕组合不符", path)
	}
	if !sameInts(f.Combo[1].Order, []int{2000033, 2000034}) || f.Combo[1].IcdTicks != 120 {
		return fmt.Errorf("%s: 岩脊组合不符", path)
	}
	if !sameInts(f.Combo[2].Order, []int{2000035, 2000036}) || f.Combo[2].SameRateBP != 8500 || f.Combo[2].SwapBP != 8000 {
		return fmt.Errorf("%s: 潮息组合不符", path)
	}
	if len(f.Socket) != 3 || f.Socket[0].Option != 601 || f.Socket[1].Option != 602 || f.Socket[2].Option != 603 {
		return fmt.Errorf("%s: 孔操作不符", path)
	}
	if f.Socket[0].CoinBase != 500 || f.Socket[0].CoinPerLv != 20 || f.Socket[2].Coin != 500 || f.Socket[2].ReturnRune {
		return fmt.Errorf("%s: 刻纹费用不符", path)
	}
	wantRecipe := []nextRuneRecipe{
		{521, 2000021, 2, 3000, []int{2000031, 2000032}},
		{522, 2000022, 2, 3000, []int{2000033, 2000034}},
		{523, 2000023, 2, 3000, []int{2000035, 2000036}},
	}
	if len(f.Recipe) != len(wantRecipe) {
		return fmt.Errorf("%s: 配方数=%d", path, len(f.Recipe))
	}
	for i, w := range wantRecipe {
		got := f.Recipe[i]
		if got.ID != w.ID || got.Coupon != w.Coupon || got.Powder != w.Powder || got.Coin != w.Coin || !sameInts(got.Out, w.Out) {
			return fmt.Errorf("%s: 配方 %d 不符", path, w.ID)
		}
		if coupon, ok := byID[w.Coupon]; !ok || coupon.Kind != 3 {
			return fmt.Errorf("%s: 配方券 %d 不在物品表", path, w.Coupon)
		}
	}
	p.Runes = f
	return nil
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func gearBaseExists(items []NextItem, k int) bool {
	prefix := fmt.Sprintf("gear.%d.", k)
	for _, it := range items {
		if strings.HasPrefix(it.Key, prefix) {
			return true
		}
	}
	return false
}

func findPlace(list []NextPlace, key string) (NextPlace, bool) {
	for _, p := range list {
		if p.Key == key {
			return p, true
		}
	}
	return NextPlace{}, false
}

// StampNextManifest 重算各 [[file]].sha256 并写回 manifest（作者工具；测试用）。
func StampNextManifest(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	manPath := filepath.Join(abs, "manifest.toml")
	b, err := os.ReadFile(manPath)
	if err != nil {
		return err
	}
	var man NextManifest
	if _, err := toml.Decode(string(b), &man); err != nil {
		return err
	}
	for i := range man.Files {
		raw, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(man.Files[i].Path)))
		if err != nil {
			return fmt.Errorf("%s: %w", man.Files[i].Path, err)
		}
		sum := sha256.Sum256(raw)
		man.Files[i].SHA256 = hex.EncodeToString(sum[:])
	}
	f, err := os.Create(manPath)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := toml.NewEncoder(f)
	enc.Indent = "  "
	return enc.Encode(man)
}

// ExportNextDisplay 写出展示投影占位（B02：索引 + 摘要，不含私有概率）。
func ExportNextDisplay(pack *NextPack, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# next display export — generated; do not hand-edit\n")
	fmt.Fprintf(&b, "rules=%s\n", pack.RulesDigest)
	fmt.Fprintf(&b, "display=%s\n", pack.DisplayDigest)
	fmt.Fprintf(&b, "assets=%s\n", pack.AssetsDigest)
	fmt.Fprintf(&b, "spawn_map=%s\n", pack.SpawnMap)
	keys := make([]string, 0, len(pack.Maps))
	for k := range pack.Maps {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m := pack.Maps[k]
		fmt.Fprintf(&b, "map id=%d key=%s name=%s w=%d h=%d\n", m.ID, m.Key, m.Name, m.W, m.H)
	}
	return os.WriteFile(filepath.Join(outDir, "display_index.txt"), []byte(b.String()), 0o644)
}
