package meeting

import (
	"encoding/binary"
	"math"
)

// Rate is the rate every stream is stored at: what whisper wants.
const Rate = 16000

// Format describes interleaved PCM as a capture device delivers it.
type Format struct {
	Rate     int  // samples per second per channel
	Channels int  // interleaved channels
	Bits     int  // 16, 24 or 32 (ints), 32 (Float)
	Float    bool // IEEE float samples
}

// frameBytes is the size of one frame (all channels).
func (f Format) frameBytes() int { return f.Channels * f.Bits / 8 }

// Resampler turns a device's PCM into 16 kHz mono int16: channels are
// averaged, then each output sample is the mean of the input samples it
// covers (a box filter, enough for speech going down from 44.1/48 kHz) or
// a linear interpolation when going up. It keeps its position across
// Push calls, so blocks can be any size.
type Resampler struct {
	f     Format
	step  float64   // input samples per output sample
	pos   float64   // position of the next output sample, in input samples since base
	buf   []float64 // mono input not yet consumed; buf[0] is input sample base
	carry []byte    // a partial frame left from the last Push
	out   []int16
}

// NewResampler returns a resampler for f (which must be valid: Rate > 0,
// Channels > 0 and Bits one of 16, 24, 32).
func NewResampler(f Format) *Resampler {
	return &Resampler{f: f, step: float64(f.Rate) / Rate}
}

// sample decodes one channel sample at b to [-1, 1].
func (r *Resampler) sample(b []byte) float64 {
	switch {
	case r.f.Float && r.f.Bits == 32:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case r.f.Bits == 16:
		return float64(int16(binary.LittleEndian.Uint16(b))) / 32768
	case r.f.Bits == 24:
		v := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
		return float64(v) / (1 << 23)
	case r.f.Bits == 32:
		return float64(int32(binary.LittleEndian.Uint32(b))) / (1 << 31)
	}
	return 0
}

// Push takes raw interleaved PCM and returns the 16 kHz mono samples it
// completes (valid until the next Push).
func (r *Resampler) Push(raw []byte) []int16 {
	fb := r.f.frameBytes()
	if fb <= 0 {
		return nil
	}
	if len(r.carry) > 0 {
		raw = append(r.carry, raw...)
		r.carry = nil
	}
	n := len(raw) / fb
	if rest := raw[n*fb:]; len(rest) > 0 {
		r.carry = append([]byte(nil), rest...)
	}
	ss := r.f.Bits / 8
	for i := 0; i < n; i++ {
		var acc float64
		fr := raw[i*fb:]
		for c := 0; c < r.f.Channels; c++ {
			acc += r.sample(fr[c*ss:])
		}
		r.buf = append(r.buf, acc/float64(r.f.Channels))
	}
	return r.drain()
}

// drain makes every output sample the buffered input completes.
func (r *Resampler) drain() []int16 {
	r.out = r.out[:0]
	for {
		lo := r.pos
		hi := r.pos + r.step
		var v float64
		if r.step >= 1 {
			if int(math.Ceil(hi)) > len(r.buf) {
				break
			}
			a, b := int(lo), int(math.Ceil(hi))
			var acc float64
			for _, s := range r.buf[a:b] {
				acc += s
			}
			v = acc / float64(b-a)
		} else {
			i := int(lo)
			if i+1 >= len(r.buf) {
				break
			}
			fr := lo - float64(i)
			v = r.buf[i]*(1-fr) + r.buf[i+1]*fr
		}
		r.out = append(r.out, clamp16(v))
		r.pos = hi
	}
	// Drop consumed input, keeping the sample the next output starts in.
	if drop := int(r.pos); drop > 0 {
		drop = min(drop, len(r.buf))
		r.buf = append(r.buf[:0], r.buf[drop:]...)
		r.pos -= float64(drop)
	}
	return r.out
}

func clamp16(v float64) int16 {
	v *= 32767
	switch {
	case v > 32767:
		return 32767
	case v < -32768:
		return -32768
	}
	return int16(math.Round(v))
}
