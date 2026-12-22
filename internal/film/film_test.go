package film_test

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/film"
)

const (
	mb   = 1 << 20
	size = 40 * mb
)

// el makes a Matroska element with a size of 8 bytes.
func el(id string, body ...[]byte) []byte {
	var all []byte
	for _, b := range body {
		all = append(all, b...)
	}
	length := binary.BigEndian.AppendUint64(nil, uint64(len(all))|1<<56)
	return append(append([]byte(id), length...), all...)
}

func num(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }

// matroska makes the start of a film whose index is at a place in the segment.
func matroska(cues uint64) []byte {
	return append(el("\x1A\x45\xDF\xA3"), append([]byte("\x18\x53\x80\x67\x01\xFF\xFF\xFF\xFF\xFF\xFF\xFF"), append(
		el("\x11\x4D\x9B\x74", el("\x4D\xBB", el("\x53\xAB", []byte("\x1C\x53\xBB\x6B")), el("\x53\xAC", num(cues)))),
		el("\x15\x49\xA9\x66", el("\x2A\xD7\xB1", num(1_000_000)))...)...)...)
}

// start is where the content of the segment begins in matroska.
const start = 12 + 12

func cues(places map[uint64]uint64, times ...uint64) []byte {
	var points [][]byte
	for _, t := range times {
		points = append(points, el("\xBB", el("\xB3", num(t)), el("\xB7", el("\xF1", num(places[t])))))
	}
	return el("\x1C\x53\xBB\x6B", points...)
}

func box(kind string, length uint32) []byte {
	return append(binary.BigEndian.AppendUint32(nil, length), kind...)
}

func padded(data []byte, length int) []byte { return append(data, make([]byte, length-len(data))...) }

func TestIndex(t *testing.T) {
	big := append(append(padded(box("ftyp", 32), 32), box("mdat", 1)...), num(30*mb)...)
	tests := []struct {
		name string
		head []byte
		size int64
		want film.Part
	}{
		{"matroska with the index at the end", padded(matroska(39*mb), mb), size, film.Part{Offset: 39*mb + start, Length: mb - start}},
		{"matroska with the index in the start", padded(append(padded(matroska(1000), 1000+start), cues(map[uint64]uint64{0: 5}, 0)...), mb), size, film.Part{}},
		{"matroska with an index that goes on after the start", append(padded(matroska(mb-1000), mb-1000+start), el("\x1C\x53\xBB\x6B", make([]byte, mb))[:1000-start]...), size, film.Part{Offset: mb, Length: 2*mb - 1000 + start}},
		{"matroska with an index outside the file", padded(matroska(1<<60), mb), size, film.Part{}},
		{"matroska that names no index", padded(append(el("\x1A\x45\xDF\xA3"), el("\x18\x53\x80\x67")...), mb), size, film.Part{}},
		{"mp4 with the index at the end", padded(big, mb), size, film.Part{Offset: 30*mb + 32, Length: 8 * mb}},
		{"mp4 with the index at the start", padded(append(padded(box("ftyp", 32), 32), box("moov", 3*mb)...), mb), size, film.Part{Offset: mb, Length: 2*mb + 32}},
		{"mp4 with a small index", padded(append(padded(box("ftyp", 32), 32), box("moov", 900)...), mb), size, film.Part{}},
		{"an unknown kind", make([]byte, mb), size, film.Part{Offset: size - mb, Length: mb}},
		{"a small unknown file", make([]byte, 100), 100, film.Part{}},
		{"nothing", nil, 0, film.Part{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := film.Index(tt.head, tt.size); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestAt(t *testing.T) {
	head := padded(matroska(39*mb), mb)
	index := cues(map[uint64]uint64{0: 500, 60_000: 5 * mb, 372_000: 12 * mb, 400_000: 14 * mb}, 0, 60_000, 372_000, 400_000)
	for after, want := range map[time.Duration]int64{
		6*time.Minute + 20*time.Second: 12*mb + start,
		372 * time.Second:              12*mb + start,
		61 * time.Second:               5*mb + start,
		3 * time.Hour:                  14*mb + start,
	} {
		if got, ok := film.At(head, index, after); !ok || got != want {
			t.Errorf("after %s got %d %v, want %d", after, got, ok, want)
		}
	}
	// An index that was cut off still says where the first places are.
	if got, ok := film.At(head, index[:120], 3*time.Hour); !ok || got != 5*mb+start {
		t.Errorf("with a part of the index, got %d %v", got, ok)
	}
	for name, bad := range map[string][]byte{"nothing": nil, "zeros": make([]byte, 100), "something else": el("\xEC", []byte("x"))} {
		if got, ok := film.At(head, bad, time.Minute); ok {
			t.Errorf("with %s for an index, got %d", name, got)
		}
	}
	if _, ok := film.At(padded(box("ftyp", 32), mb), nil, time.Minute); ok {
		t.Error("found a place in an MP4")
	}
}

// A file can be broken, or made to do harm. Croft must get through it.
func FuzzFilm(f *testing.F) {
	f.Add(matroska(39*mb), cues(map[uint64]uint64{0: 500}, 0), int64(size))
	f.Add(append(box("ftyp", 8), box("moov", 1)...), []byte{}, int64(100))
	f.Fuzz(func(t *testing.T, head, index []byte, size int64) {
		size = max(size, int64(len(head)))
		got := film.Index(head, size)
		if got.Offset < 0 || got.Length < 0 || got.Offset+got.Length > size {
			t.Errorf("got %+v in a file of %d bytes", got, size)
		}
		if at, ok := film.At(head, index, time.Hour); ok && at < 0 {
			t.Errorf("got %d", at)
		}
	})
}
