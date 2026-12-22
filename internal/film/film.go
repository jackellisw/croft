// Package film finds the parts of a video file that a player reads first. It
// works on the first bytes of the file, and never trusts what they say.
//
// The formats are in https://www.rfc-editor.org/rfc/rfc9559 (Matroska) and in
// ISO/IEC 14496-12, which https://mp4ra.org/registered-types/boxes lists (MP4).
package film

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"time"
)

// A Part is a piece of a file, in bytes.
type Part struct{ Offset, Length int64 }

const (
	// mostIndex and mostCues are the most that an index takes, in MP4 and in
	// Matroska. A film of three hours needs less.
	mostIndex = 8 << 20
	mostCues  = 2 << 20
	// tail is what to read at the end of a file of a kind that Croft doesn't know.
	tail = 1 << 20
	// mostSteps ends a file that was made to keep a reader busy.
	mostSteps = 100_000
)

// Index finds the part that says where everything else in the film is. head is
// the start of the file, and size how big the file is. The part is empty if it
// is all in head.
func Index(head []byte, size int64) Part {
	have := int64(len(head))
	from := func(offset, length int64) Part {
		start := max(offset, have)
		end := min(offset+length, start+mostIndex, size)
		if offset < 0 || offset >= size || end <= start {
			return Part{}
		}
		return Part{start, end - start}
	}
	if m, ok := matroska(head); ok {
		if m.cues == 0 {
			return Part{} // Its start names no index, so a player looks for none.
		}
		if m.cues < have {
			if cues, ok := element(head[m.cues:]); ok && !cues.cut {
				return Part{}
			}
		}
		return from(m.cues, mostCues)
	}
	if at, length, ok := movie(head, size); ok {
		return from(at, length)
	}
	return from(max(size-tail, 0), tail)
}

// At finds where the film goes on after a time. index is the part that Index
// found. ok is false if the file doesn't say, or if Croft can't read it.
func At(head, index []byte, after time.Duration) (offset int64, ok bool) {
	m, ok := matroska(head)
	if !ok || m.cues == 0 {
		return 0, false
	}
	cues := index
	if m.cues < int64(len(head)) {
		cues = slices.Concat(head[m.cues:], index)
	}
	list, ok := element(cues)
	if !ok || list.id != idCues {
		return 0, false
	}
	each(list.body, func(point part) bool {
		var at, place uint64
		each(point.body, func(p part) bool {
			switch p.id {
			case idCueTime:
				at = number(p.body)
			case idCueTrack:
				each(p.body, func(p part) bool {
					if p.id == idCuePlace {
						place = number(p.body)
					}
					return true
				})
			}
			return true
		})
		if point.id != idCuePoint || point.cut {
			return point.id != idCuePoint
		}
		if at > uint64(max(after, 0))/m.scale {
			return false
		}
		offset = m.start + offsetOf(place)
		return true
	})
	return offset, offset > m.start
}

// The names of the elements in a Matroska file.
const (
	idHeader    = 0x1A45DFA3
	idSegment   = 0x18538067
	idSeekHead  = 0x114D9B74
	idSeek      = 0x4DBB
	idSeekID    = 0x53AB
	idSeekPlace = 0x53AC
	idInfo      = 0x1549A966
	idScale     = 0x2AD7B1
	idCues      = 0x1C53BB6B
	idCuePoint  = 0xBB
	idCueTime   = 0xB3
	idCueTrack  = 0xB7
	idCuePlace  = 0xF1
)

// layout says where things are in a Matroska file.
type layout struct {
	// start is where the segment's content begins. All places count from there.
	start int64
	// cues is where the index is, or 0.
	cues int64
	// scale is how many nanoseconds one step of time takes.
	scale uint64
}

func matroska(head []byte) (layout, bool) {
	header, ok := element(head)
	if !ok || header.id != idHeader || header.cut {
		return layout{}, false
	}
	segment, ok := element(head[header.end:])
	if !ok || segment.id != idSegment {
		return layout{}, false
	}
	m := layout{start: int64(header.end + segment.begin), scale: 1_000_000}
	each(segment.body, func(in part) bool {
		each(in.body, func(p part) bool {
			switch {
			case in.id == idInfo && p.id == idScale && number(p.body) > 0:
				m.scale = number(p.body)
			case in.id == idSeekHead && p.id == idSeek:
				var what, place uint64
				each(p.body, func(p part) bool {
					switch p.id {
					case idSeekID:
						what = number(p.body)
					case idSeekPlace:
						place = number(p.body)
					}
					return true
				})
				if what == idCues {
					m.cues = m.start + offsetOf(place)
				}
			}
			return in.id == idInfo || in.id == idSeekHead
		})
		return true
	})
	return m, true
}

// offsetOf turns a number from a file into a place that can't overflow.
func offsetOf(place uint64) int64 { return int64(place & (1<<62 - 1)) } //nolint:gosec // The mask keeps it small enough.

// A part is one element of a Matroska file. body is what there is of it.
type part struct {
	id         uint64
	body       []byte
	begin, end int
	// cut means that there is more of it than body.
	cut bool
}

// element reads the element at the start of data.
func element(data []byte) (part, bool) {
	id, idLength, ok := variable(data, 4, false)
	if !ok {
		return part{}, false
	}
	size, sizeLength, ok := variable(data[idLength:], 8, true)
	if !ok {
		return part{}, false
	}
	p := part{id: id, begin: idLength + sizeLength}
	left := uint64(len(data) - p.begin) //nolint:gosec // It is never below zero.
	// Only ones means that the writer didn't know the size.
	p.cut = size > left
	p.end = p.begin + int(min(size, left)) //nolint:gosec // It fits in data.
	p.body = data[p.begin:p.end]
	return p, true
}

// each calls use for the elements in data, until it returns false.
func each(data []byte, use func(part) bool) {
	for range mostSteps {
		p, ok := element(data)
		if !ok || !use(p) {
			return
		}
		data = data[p.end:]
	}
}

// variable reads a number whose first byte says how long it is. bare takes that
// mark out of the number.
func variable(data []byte, most int, bare bool) (value uint64, length int, ok bool) {
	if len(data) == 0 || data[0] == 0 {
		return 0, 0, false
	}
	length = bits.LeadingZeros8(data[0]) + 1
	if length > most || length > len(data) {
		return 0, 0, false
	}
	value = number(data[:length])
	if bare {
		value &= 1<<(7*length) - 1
	}
	return value, length, true
}

func number(data []byte) uint64 {
	var n uint64
	for _, b := range data[:min(len(data), 8)] {
		n = n<<8 | uint64(b)
	}
	return n
}

// movie finds the index of an MP4 file, which is the box "moov". It can come
// before the picture and the sound, or after them.
func movie(head []byte, size int64) (at, length int64, ok bool) {
	for range mostSteps {
		if at < 0 || at+8 > int64(len(head)) {
			// Everything before this place is known, so the index is here.
			return at, mostIndex, ok && at > 0 && at < size
		}
		box := head[at:]
		length = int64(binary.BigEndian.Uint32(box))
		kind := string(box[4:8])
		if length == 1 && len(box) >= 16 {
			length = offsetOf(binary.BigEndian.Uint64(box[8:]))
		}
		if at == 0 && kind != "ftyp" || length < 8 {
			return 0, 0, false
		}
		ok = true
		if kind == "moov" {
			return at, length, true
		}
		at += length
	}
	return 0, 0, false
}
