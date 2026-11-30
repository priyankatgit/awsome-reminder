package meeting

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Streams: the microphone is "Me", the system output "Others".
const (
	StreamMe     = "me"
	StreamOthers = "others"
)

const (
	// SegmentLen is the length of one WAV segment.
	SegmentLen = 10 * time.Minute
	// padSlack: a stream that fell this far behind wall-clock time (a
	// loopback with nothing playing delivers no packets) is padded with
	// silence, so both streams keep one timeline.
	padSlack  = 500 * time.Millisecond
	wavHeader = 44
)

// SegmentWriter writes one stream as 16 kHz mono 16-bit WAV files of
// SegmentLen each (<stream>-000.wav, -001, …) on a timeline that starts at
// t0: when a block arrives later than the samples written so far account
// for, the gap is filled with silence first.
type SegmentWriter struct {
	dir, stream string
	t0          time.Time
	segSamples  int64

	written int64 // samples on the timeline so far
	f       *os.File
	w       *bufio.Writer
	inSeg   int64 // samples in the open segment
	files   []string
	err     error
	zeros   []int16

	// OnSamples, when set, gets every sample put on the timeline (padding
	// included), in order: the live transcript's feed.
	OnSamples func(pcm []int16)
}

// NewSegmentWriter starts a writer; the first file is created on the first
// Write.
func NewSegmentWriter(dir, stream string, t0 time.Time) *SegmentWriter {
	return &SegmentWriter{dir: dir, stream: stream, t0: t0, segSamples: int64(SegmentLen / time.Second * Rate)}
}

// Samples is how many samples the timeline holds.
func (s *SegmentWriter) Samples() int64 { return s.written }

// Write appends pcm, received at time at (the end of the block). A failed
// write is sticky: every later Write and Close return it.
func (s *SegmentWriter) Write(at time.Time, pcm []int16) error {
	if s.err != nil {
		return s.err
	}
	want := int64(at.Sub(s.t0).Seconds()*Rate) - int64(len(pcm))
	if gap := want - s.written; gap > int64(padSlack.Seconds()*Rate) {
		if err := s.pad(gap); err != nil {
			return err
		}
	}
	return s.write(pcm)
}

func (s *SegmentWriter) pad(n int64) error {
	if s.zeros == nil {
		s.zeros = make([]int16, Rate)
	}
	for n > 0 {
		k := min(n, int64(len(s.zeros)))
		if err := s.write(s.zeros[:k]); err != nil {
			return err
		}
		n -= k
	}
	return nil
}

func (s *SegmentWriter) write(pcm []int16) error {
	if s.OnSamples != nil && len(pcm) > 0 {
		s.OnSamples(pcm)
	}
	for len(pcm) > 0 {
		if s.f == nil || s.inSeg == s.segSamples {
			if err := s.roll(); err != nil {
				s.err = err
				return err
			}
		}
		k := min(int64(len(pcm)), s.segSamples-s.inSeg)
		var b [2]byte
		for _, v := range pcm[:k] {
			binary.LittleEndian.PutUint16(b[:], uint16(v))
			if _, err := s.w.Write(b[:]); err != nil {
				s.err = err
				return err
			}
		}
		s.inSeg += k
		s.written += k
		pcm = pcm[k:]
	}
	return nil
}

// roll finalises the open segment and opens the next.
func (s *SegmentWriter) roll() error {
	if err := s.finish(); err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(s.dir, fmt.Sprintf("%s-%03d.wav", s.stream, len(s.files)))
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	s.f, s.w, s.inSeg = f, bufio.NewWriterSize(f, 64<<10), 0
	s.files = append(s.files, path)
	_, err = s.w.Write(wavHeaderBytes(0)) // sizes fixed by finish
	return err
}

// finish flushes the open segment and writes its real sizes.
func (s *SegmentWriter) finish() error {
	if s.f == nil {
		return nil
	}
	f := s.f
	s.f = nil
	err := s.w.Flush()
	if err == nil {
		_, err = f.WriteAt(wavHeaderBytes(int(s.inSeg)), 0)
	}
	return errors.Join(err, f.Close())
}

// Close finalises the last segment and returns every file written, in
// order (none when nothing was written).
func (s *SegmentWriter) Close() ([]string, error) {
	err := errors.Join(s.err, s.finish())
	return append([]string(nil), s.files...), err
}

// wavHeaderBytes is the 44-byte header of a 16 kHz mono 16-bit WAV holding
// n samples.
func wavHeaderBytes(n int) []byte {
	data := 2 * n
	b := make([]byte, wavHeader)
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+data))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], Rate)
	binary.LittleEndian.PutUint32(b[28:], Rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(data))
	return b
}
