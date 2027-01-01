// Package wire 编解码 M0 帧：7 字节头 + TLV。超长拒绝，不截断。
package wire

import (
	"encoding/binary"
	"errors"
	"unicode/utf8"
)

const (
	HeadLen  = 7
	MaxBody  = 1024
	MaxField = 64

	MsgHello    = 0x0001
	MsgPing     = 0x0002
	MsgWelcome  = 0x0081
	MsgPong     = 0x0082
	MsgReg      = 0x0003
	MsgLogin    = 0x0004
	MsgAuthOK   = 0x0083
	MsgError    = 0x8001
	MsgKick     = 0x8003
	MsgRedirect = 0x8005

	MsgCaps     = 0x5001
	MsgReady    = 0x5081
	MsgRoster   = 0x5002
	MsgPerson   = 0x5082
	MsgCreate   = 0x5003
	MsgSelect   = 0x5004
	MsgLeave    = 0x5005
	MsgStatus   = 0x5006
	MsgPresence = 0x5083
	MsgQuery    = 0x5007
	MsgReceipt  = 0x5084
	MsgReject   = 0x5085

	MsgMove         = 0x5104
	MsgAction       = 0x5105
	MsgDrink        = 0x5106 // E01 nx_drink：group_id 1生命/2法力/3增益
	MsgRoadTool     = 0x510c
	MsgGear         = 0x510d
	MsgRescue       = 0x5112
	MsgRescueView   = 0x5192
	MsgTreasure     = 0x5113
	MsgTreasureView = 0x5193
	MsgJournal      = 0x518d
	MsgChapter      = 0x518e
	MsgRoadResult   = 0x518c
	MsgRoadInput    = 0x510b
	MsgRoadView     = 0x518a
	MsgRoadExit     = 0x518b
	MsgInteract     = 0x5109
	MsgStats        = 0x5101
	MsgCast         = 0x5185 // E01 nx_cast：出手回执，带前摇起止拍
	MsgMobView      = 0x5189
	MsgRespawn      = 0x5194 // one named objective in the current public zone
	MsgHit          = 0x5186
	MsgAxes         = 0x5181
	MsgItem         = 0x5201
	MsgPick         = 0x5202 // E01 nx_pick：eid + drop_id + drop_rev
	MsgPrice        = 0x5204
	MsgConfirm      = 0x5205
	MsgDirectSale   = 0x5206
	MsgQuote        = 0x5284
	MsgCost         = 0x5287 // one material required by a forge quote
	MsgCell         = 0x5281
	MsgDrop         = 0x528a // E01 nx_drop：地面件投影页
	MsgGroundList   = 0x528b // PC 可见且有拾取权的地面件
	MsgPicked       = 0x528c // 仅回给拾取者，含地面件编号、模板与 AQUA 数量
	MsgQuest        = 0x5301
	MsgParty        = 0x5302
	MsgBegin        = 0x5088
	MsgEnd          = 0x5089
	MsgScene        = 0x508a
	MsgSelf         = 0x508b
	MsgEntity       = 0x508c
	MsgObjective    = 0x5381
	MsgMember       = 0x5382
	MsgChat         = 0x5401
	MsgText         = 0x5483
)

var (
	ErrShort  = errors.New("wire: 帧未收齐")
	ErrBody   = errors.New("wire: 体超过 1024")
	ErrTLV    = errors.New("wire: TLV 非法")
	ErrUTF8   = errors.New("wire: 字符串不是合法 UTF-8")
	ErrFields = errors.New("wire: 字段超过 64")
)

type Frame struct {
	ID   uint16
	Seq  uint16
	Body []byte
}

type Field struct {
	Tag byte
	Val []byte
}

func Encode(id, seq uint16, body []byte) ([]byte, error) {
	if len(body) > MaxBody {
		return nil, ErrBody
	}
	out := make([]byte, HeadLen+len(body))
	binary.LittleEndian.PutUint16(out[0:2], id)
	out[2] = 0
	binary.LittleEndian.PutUint16(out[3:5], seq)
	binary.LittleEndian.PutUint16(out[5:7], uint16(len(body)))
	copy(out[HeadLen:], body)
	return out, nil
}

// Decode 从 buf 取出一帧。不足一帧返回 ErrShort。
func Decode(buf []byte) (Frame, int, error) {
	if len(buf) < HeadLen {
		return Frame{}, 0, ErrShort
	}
	n := int(binary.LittleEndian.Uint16(buf[5:7]))
	if n > MaxBody {
		return Frame{}, 0, ErrBody
	}
	if len(buf) < HeadLen+n {
		return Frame{}, 0, ErrShort
	}
	body := make([]byte, n)
	copy(body, buf[HeadLen:HeadLen+n])
	return Frame{
		ID:   binary.LittleEndian.Uint16(buf[0:2]),
		Seq:  binary.LittleEndian.Uint16(buf[3:5]),
		Body: body,
	}, HeadLen + n, nil
}

func Parse(body []byte) ([]Field, error) {
	var out []Field
	i := 0
	for i < len(body) {
		if len(out) >= MaxField {
			return nil, ErrFields
		}
		if i+2 > len(body) {
			return nil, ErrTLV
		}
		tag := body[i]
		ln := int(body[i+1])
		i += 2
		if tag == 0 || i+ln > len(body) {
			return nil, ErrTLV
		}
		val := make([]byte, ln)
		copy(val, body[i:i+ln])
		i += ln
		out = append(out, Field{Tag: tag, Val: val})
	}
	return out, nil
}

type Builder struct {
	buf []byte
	n   int
}

// NewBuilder reserves a bounded capacity for a body. Bytes still checks
// both the final byte length and the field count.
func NewBuilder(size int) Builder {
	return Builder{buf: make([]byte, 0, min(MaxBody, max(0, size)))}
}

// Reset starts a new body using the same storage. Any bytes previously
// returned by Bytes must be copied or consumed before the next write.
func (b *Builder) Reset() {
	b.buf = b.buf[:0]
	b.n = 0
}

func (b *Builder) U8(tag, v byte) { b.raw(tag, []byte{v}) }
func (b *Builder) U16(tag byte, v uint16) {
	var x [2]byte
	binary.LittleEndian.PutUint16(x[:], v)
	b.raw(tag, x[:])
}
func (b *Builder) U32(tag byte, v uint32) {
	var x [4]byte
	binary.LittleEndian.PutUint32(x[:], v)
	b.raw(tag, x[:])
}
func (b *Builder) Str(tag byte, s string) error {
	if !utf8.ValidString(s) || len(s) > 255 {
		return ErrUTF8
	}
	b.raw(tag, []byte(s))
	return nil
}

// StrBytes appends a UTF-8 field from temporary storage. The caller may
// reuse the bytes on return.
func (b *Builder) StrBytes(tag byte, s []byte) error {
	if len(s) > 255 || !utf8.Valid(s) {
		return ErrUTF8
	}
	b.raw(tag, s)
	return nil
}

func (b *Builder) Q(tagLo byte, v int64) {
	lo := uint32(uint64(v) & 0xffffffff)
	hi := uint32(uint64(v) >> 32)
	b.U32(tagLo, lo)
	b.U32(tagLo+1, hi)
}
func (b *Builder) raw(tag byte, val []byte) {
	b.n++
	b.buf = append(b.buf, tag, byte(len(val)))
	b.buf = append(b.buf, val...)
}
func (b *Builder) Bytes() ([]byte, error) {
	if b.n > MaxField || len(b.buf) > MaxBody {
		return nil, ErrBody
	}
	return b.buf, nil
}

func U16(f Field) (uint16, bool) {
	if len(f.Val) != 2 {
		return 0, false
	}
	return binary.LittleEndian.Uint16(f.Val), true
}
func U32(f Field) (uint32, bool) {
	if len(f.Val) != 4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(f.Val), true
}
func Str(f Field) (string, bool) {
	if !utf8.Valid(f.Val) {
		return "", false
	}
	for _, c := range f.Val {
		if c == 0 {
			return "", false
		}
	}
	return string(f.Val), true
}

func FieldMap(fs []Field) map[byte]Field {
	m := make(map[byte]Field, len(fs))
	for _, f := range fs {
		m[f.Tag] = f
	}
	return m
}
