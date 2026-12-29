// Package account P6 B1 账号表：昵称唯一 + argon2id 口令 + 随机 token（免密重连）。
// 设计口径（开发计划_P6 §3 B1）：
//   - 账号名即角色名（内测 1:1），全局唯一、大小写不敏感；
//   - 口令只存 argon2id 摘要（RFC 9106 参数），明文永不落盘/入日志；
//   - token 登录成功时随机 32B 轮换，客户端持久化用于免密重连，离线猜不到（旧 sha256(cred) 口径已删）；
//   - 存储是单 JSON 文件（原子替换），量级到 B3 的 SQLite/快照再迁移，接口不变。
package account

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/argon2" // 注：stdlib 无 argon2（1.24 只加了 hkdf/pbkdf2/sha3/mlkem）
)

var (
	ErrExists   = errors.New("account: name taken")
	ErrUnknown  = errors.New("account: no such account")
	ErrBadPass  = errors.New("account: wrong password")
	ErrBadName  = errors.New("account: invalid name")
	ErrBadShort = errors.New("account: password too short")
	ErrSamePass = errors.New("account: new password equals the current one")
)

// KDF argon2id 参数（RFC 9106 推荐档：64 MiB / t=2 / p=1，单次约 100ms）。
// 测试用 SetFastKDF 降档，避免几十次哈希拖慢 go test。
type KDF struct {
	Memory  uint32
	Time    uint32
	Threads uint8
}

var kdf = KDF{Memory: 64 * 1024, Time: 2, Threads: 1}

const minPass = 6

// SetFastKDF 测试专用：把 argon2 参数降到 1 MiB/t=1（安全语义不变，只是快）。
func SetFastKDF() { kdf = KDF{Memory: 1024, Time: 1, Threads: 1} }

// Params 当前 KDF 参数（启动日志/健康检查用）。
func Params() KDF { return kdf }

// Record 一条账号。JSON 字段名稳定（B3 迁移时按此建表）。
type Record struct {
	Name      string    `json:"name"`    // 规范化（小写、去空白）= 主键
	Display   string    `json:"display"` // 玩家原始昵称（展示用）
	PWHash    string    `json:"pw_hash"` // argon2id$v=19$m=,t=,p=$salt$hash
	CreatedAt time.Time `json:"created_at"`
	LastLogin time.Time `json:"last_login"`
	Token     string    `json:"token"`     // 32B hex，登录时轮换
	TokenVer  uint32    `json:"token_ver"` // 轮换计数（B1 只记账，B3 起用于全端下线）
	// Banned P6 C4：封禁位（GM ban/unban）。落盘即生效、重启仍在——封禁要是活在内存里，
	// 一次重启就等于全服解封，值守半夜封的挂逼早上又回来了。
	Banned bool `json:"banned,omitempty"`
}

// Store 账号表（并发安全；path 为空 = 纯内存，测试用）。
type Store struct {
	mu   sync.Mutex
	path string
	m    map[string]*Record
}

// Open 读入账号文件（不存在则建空表；损坏即报错，绝不静默清空）。
func Open(path string) (*Store, error) {
	s := &Store{path: path, m: map[string]*Record{}}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var recs []*Record
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("account file %s: %w", path, err)
	}
	for _, r := range recs {
		if r == nil || r.Name == "" {
			continue
		}
		s.m[r.Name] = r
	}
	return s, nil
}

// Path 账号文件路径（空=内存）。
func (s *Store) Path() string { return s.path }

// NormName 规范化：去首尾空白 → 小写。返回 "" 表示非法。
// 允许：Unicode 字母/数字/_-. 与内部单空格；长度 2~16 字符。
func NormName(raw string) string {
	n := strings.ToLower(strings.Join(strings.Fields(raw), " "))
	if n == "" || len([]rune(n)) < 2 || len([]rune(n)) > 16 {
		return ""
	}
	for _, r := range n {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == ' ' {
			continue
		}
		return ""
	}
	return n
}

// Count 账号数（启动日志用）。
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// Get 只读快照（返回副本，调用方改不动表）。
func (s *Store) Get(raw string) (*Record, bool) {
	n := NormName(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[n]
	if !ok {
		return nil, false
	}
	c := *r
	return &c, true
}

// Create 注册：名字唯一 + 口令 argon2id 落盘 + 立即发 token。
func (s *Store) Create(raw, pass string) (*Record, error) {
	n := NormName(raw)
	if n == "" {
		return nil, ErrBadName
	}
	if len(pass) < minPass {
		return nil, ErrBadShort
	}
	h, err := Hash(pass)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if _, ok := s.m[n]; ok {
		s.mu.Unlock()
		return nil, ErrExists
	}
	now := time.Now().UTC()
	r := &Record{Name: n, Display: strings.Join(strings.Fields(raw), " "),
		PWHash: h, CreatedAt: now, LastLogin: now, Token: randToken(), TokenVer: 1}
	s.m[n] = r
	err = s.flushLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	c := *r
	return &c, nil
}

// CheckPass 口令校验（未知账号与错口令分开返回，便于客户端给不同文案）。
func (s *Store) CheckPass(raw, pass string) (*Record, error) {
	n := NormName(raw)
	s.mu.Lock()
	r, ok := s.m[n]
	s.mu.Unlock()
	if !ok {
		return nil, ErrUnknown
	}
	if !Verify(pass, r.PWHash) {
		return nil, ErrBadPass
	}
	return s.touch(r), nil
}

// CheckToken 免密重连：token 常量时间比对（轮换后旧 token 立即失效）。
func (s *Store) CheckToken(raw, token string) (*Record, bool) {
	if token == "" {
		return nil, false
	}
	n := NormName(raw)
	s.mu.Lock()
	r, ok := s.m[n]
	if !ok || subtle.ConstantTimeCompare([]byte(r.Token), []byte(token)) != 1 {
		s.mu.Unlock()
		return nil, false
	}
	c := *r
	s.mu.Unlock()
	return s.touch(&c), true
}

// SetBanned P6 C4：封禁/解封（GM ban/unban 的落点）。写盘即生效：登录闸门读的是
// 表内 Record，重启读回的是盘上 JSON——两边同一个字段，不存在"内存封了盘上没封"。
// 口令与 token 都保留（封禁不是销号：解封即恢复原凭证，玩家不用重注册）。
func (s *Store) SetBanned(raw string, on bool) (*Record, error) {
	n := NormName(raw)
	if n == "" {
		return nil, ErrBadName
	}
	s.mu.Lock()
	r, ok := s.m[n]
	if !ok {
		s.mu.Unlock()
		return nil, ErrUnknown
	}
	r.Banned = on
	err := s.flushLocked()
	c := *r
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Rotate 换发新 token（口令登录成功即轮换：旧端被踢后拿不到新凭证）。
func (s *Store) Rotate(raw string) (*Record, error) {
	n := NormName(raw)
	s.mu.Lock()
	r, ok := s.m[n]
	if !ok {
		s.mu.Unlock()
		return nil, ErrUnknown
	}
	r.Token = randToken()
	r.TokenVer++
	err := s.flushLocked()
	c := *r
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// SetPass 改口令（B7 登录屏用）：改完强制轮换 token，其它端下次免密失败。
func (s *Store) SetPass(raw, newPass string) error {
	if len(newPass) < minPass {
		return ErrBadShort
	}
	h, err := Hash(newPass)
	if err != nil {
		return err
	}
	n := NormName(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[n]
	if !ok {
		return ErrUnknown
	}
	r.PWHash = h
	r.Token = randToken()
	r.TokenVer++
	return s.flushLocked()
}

// ChangePass C0-5 自助改口令：**必须验旧口令**——免密登录（token）的会话同样要，
// 否则捡到一台没锁的机器就等于捡到账号。改完强制轮换 token（与 SetPass 同口径），
// 其它端下次免密失败、只能拿新口令重登。
func (s *Store) ChangePass(raw, oldPass, newPass string) (*Record, error) {
	if len(newPass) < minPass {
		return nil, ErrBadShort
	}
	n := NormName(raw)
	s.mu.Lock()
	r, ok := s.m[n]
	if !ok {
		s.mu.Unlock()
		return nil, ErrUnknown
	}
	if !Verify(oldPass, r.PWHash) {
		s.mu.Unlock()
		return nil, ErrBadPass
	}
	if Verify(newPass, r.PWHash) {
		s.mu.Unlock() // 相同口令"改一遍"会让玩家以为换成功了，旧口令泄漏时尤其危险
		return nil, ErrSamePass
	}
	h, err := Hash(newPass)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	r.PWHash = h
	r.Token = randToken()
	r.TokenVer++
	err = s.flushLocked()
	c := *r
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Delete C0-5 注销：摘掉账号记录（角色存档由调用方删，这里只管认证侧）。
// 返回被删记录是给审计留痕用的（谁在什么时候注销了哪个号），不是给客户端。
func (s *Store) Delete(raw string) (*Record, error) {
	n := NormName(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[n]
	if !ok {
		return nil, ErrUnknown
	}
	c := *r
	delete(s.m, n)
	if err := s.flushLocked(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) touch(r *Record) *Record {
	s.mu.Lock()
	if cur, ok := s.m[r.Name]; ok {
		cur.LastLogin = time.Now().UTC()
		*r = *cur
	}
	c := *r
	s.mu.Unlock()
	return &c
}

// ---------- 落盘 ----------

// flushLocked 原子写（调用方持锁）。path="" 时空操作。
func (s *Store) flushLocked() error {
	if s.path == "" {
		return nil
	}
	list := make([]*Record, 0, len(s.m))
	for _, r := range s.m {
		c := *r
		list = append(list, &c)
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil { // 账号表含摘要，权限收紧
		return err
	}
	return os.Rename(tmp, s.path)
}

// ---------- 口令摘要 ----------

// Hash argon2id 摘要（salt 16B 随机）。
func Hash(pass string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := argon2.IDKey([]byte(pass), salt, kdf.Time, kdf.Memory, kdf.Threads, 32)
	return fmt.Sprintf("argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		kdf.Memory, kdf.Time, kdf.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk)), nil
}

// Verify 解析摘要参数后重算比对（常量时间）。摘要里的 m/t/p 生效，
// 因此 kdf 变量后续调整不会让老账号失效。
func Verify(pass, encoded string) bool {
	f := strings.Split(encoded, "$")
	if len(f) != 5 || f[0] != "argon2id" || f[1] != "v=19" {
		return false
	}
	var mem uint32
	var tm uint32
	var par uint8
	if _, err := fmt.Sscanf(f[2], "m=%d,t=%d,p=%d", &mem, &tm, &par); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(f[3])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(f[4])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(pass), salt, tm, mem, par, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// randToken 32 字节随机 hex（64 字符）。
func randToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		// 熵源异常概率极低；退化为时间哈希派生，保证不为空。
		sum := sha256.Sum256([]byte(fmt.Sprint(time.Now().UnixNano())))
		return hex.EncodeToString(sum[:])[:64]
	}
	return hex.EncodeToString(b)
}
