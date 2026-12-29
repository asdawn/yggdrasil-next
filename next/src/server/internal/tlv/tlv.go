// Package tlv 实现 reliquia 二进制协议：定长头 + TLV 体（显式小端，全架构安全）。
// 帧头：msg_id(u16) | flags(u8) | seq(u16) | len(u16)，随后 len 字节 TLV。
// TLV：tag(u8) | len(u8) | payload。未知 tag 必须跳过（前向兼容，服务端详细设计 §9）。
package tlv

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	HeaderSize  = 7
	MaxBody     = 65535
	MaxFieldLen = 255
)

var (
	ErrShort         = errors.New("tlv: buffer too short")
	ErrTooLarge      = errors.New("tlv: payload exceeds field limit")
	ErrBadFrame      = errors.New("tlv: malformed frame")
	ErrBodyTooLong   = errors.New("tlv: body exceeds max frame length")
	ErrTooManyFields = errors.New("tlv: too many fields in one body")
)

// MaxFields 单帧字段数上限。协议里最肥的消息（char_info）也就 20 来个 tag，
// 超过即垃圾流量；不限的话 65535 字节能塞 3 万个空字段，白白吃掉解码预算。
const MaxFields = 64

// Check 走一遍 TLV 体，报出首个格式问题（字段长度越界 / 尾部残留 / 字段数爆表）。
// 生成代码的 DecodeBody 对畸形体天然宽容（未知 tag 跳过、缺字段留零值），所以
// "畸形帧计数"必须显式调它，否则垃圾字节会静默变成一条合法的零值命令。
func Check(body []byte) error {
	pos, n := 0, 0
	for pos+2 <= len(body) {
		l := int(body[pos+1])
		if pos+2+l > len(body) {
			return ErrBadFrame
		}
		pos += 2 + l
		if n++; n > MaxFields {
			return ErrTooManyFields
		}
	}
	if pos != len(body) {
		return ErrBadFrame // 剩 1 字节尾巴：tag 有了 len 没了
	}
	return nil
}

// ---------- Writer ----------

type Writer struct{ b []byte }

func NewWriter(cap int) *Writer { return &Writer{b: make([]byte, 0, cap)} }

func (w *Writer) field(tag byte, payload []byte) {
	if len(payload) > MaxFieldLen {
		panic(ErrTooLarge) // 生成代码保证不触发
	}
	w.b = append(w.b, tag, byte(len(payload)))
	w.b = append(w.b, payload...)
}

func (w *Writer) U8(tag byte, v uint8) { w.field(tag, []byte{v}) }
func (w *Writer) U16(tag byte, v uint16) {
	var p [2]byte
	binary.LittleEndian.PutUint16(p[:], v)
	w.field(tag, p[:])
}
func (w *Writer) U32(tag byte, v uint32) {
	var p [4]byte
	binary.LittleEndian.PutUint32(p[:], v)
	w.field(tag, p[:])
}
func (w *Writer) Bytes(tag byte, v []byte) {
	if len(v) <= MaxFieldLen {
		w.field(tag, v)
		return
	}
	w.field(tag, v[:MaxFieldLen]) // 截断而非报错：文本类字段宁缺勿崩
}
func (w *Writer) Str(tag byte, v string) { w.Bytes(tag, []byte(v)) }
func (w *Writer) Bytes_() []byte         { return w.b }

// ---------- Reader ----------

type Reader struct {
	data  []byte
	pos   int
	Tag_  byte
	Value []byte
}

func NewReader(b []byte) *Reader { return &Reader{data: b} }

// Next 前进到下一个字段；返回 false 表示结束或格式错误。
func (r *Reader) Next() bool {
	if r.pos+2 > len(r.data) {
		return false
	}
	l := int(r.data[r.pos+1])
	end := r.pos + 2 + l
	if end > len(r.data) {
		return false
	}
	r.Tag_ = r.data[r.pos]
	r.Value = r.data[r.pos+2 : end]
	r.pos = end
	return true
}

func (r *Reader) U8() uint8 {
	if len(r.Value) < 1 {
		return 0
	}
	return r.Value[0]
}
func (r *Reader) U16() uint16 {
	if len(r.Value) < 2 {
		return 0
	}
	return binary.LittleEndian.Uint16(r.Value)
}
func (r *Reader) U32() uint32 {
	if len(r.Value) < 4 {
		return 0
	}
	return binary.LittleEndian.Uint32(r.Value)
}
func (r *Reader) Str() string { return string(r.Value) }

// ---------- Frame ----------

// AppendFrame 把已编码的 body 封成完整帧追加到 dst。
func AppendFrame(dst []byte, msgID uint16, flags byte, seq uint16, body []byte) ([]byte, error) {
	if len(body) > MaxBody {
		return nil, ErrBodyTooLong
	}
	hdr := make([]byte, HeaderSize)
	binary.LittleEndian.PutUint16(hdr[0:2], msgID)
	hdr[2] = flags
	binary.LittleEndian.PutUint16(hdr[3:5], seq)
	binary.LittleEndian.PutUint16(hdr[5:7], uint16(len(body)))
	dst = append(dst, hdr...)
	return append(dst, body...), nil
}

// ReadFrame 从 r 读一帧（要求 r 为 bufio.Reader 或支持 io.ReadFull 的读取器）。
func ReadFrame(r io.Reader) (msgID uint16, flags byte, seq uint16, body []byte, err error) {
	var hdr [HeaderSize]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return
	}
	msgID = binary.LittleEndian.Uint16(hdr[0:2])
	flags = hdr[2]
	seq = binary.LittleEndian.Uint16(hdr[3:5])
	n := binary.LittleEndian.Uint16(hdr[5:7])
	body = make([]byte, n)
	if _, err = io.ReadFull(r, body); err != nil {
		return
	}
	return
}
