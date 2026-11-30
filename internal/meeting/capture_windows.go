package meeting

import (
	"errors"
	"fmt"
	"log"
	"math"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"

	"awesome-reminder/internal/wakehelper"
)

type winCapturer struct{}

// NewCapturer returns the Windows capturer: the default microphone through
// winmm ("Me") and the output device through WASAPI loopback ("Others").
func NewCapturer() Capturer { return winCapturer{} }

// level accumulates a stream's loudness (for the manual check).
type level struct {
	mu      sync.Mutex
	sum     float64
	n       int64
	samples int64
}

func (l *level) add(pcm []int16) {
	var s float64
	for _, v := range pcm {
		f := float64(v) / 32768
		s += f * f
	}
	l.mu.Lock()
	l.sum += s
	l.n += int64(len(pcm))
	l.mu.Unlock()
}

// RMS is the stream's RMS so far (0..1).
func (l *level) RMS() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n == 0 {
		return 0
	}
	return math.Sqrt(l.sum / float64(l.n))
}

// winCapture is a running recording.
type winCapture struct {
	me, others *SegmentWriter
	meLive     *LiveBuffer // the newest audio, for the live transcript
	otherLive  *LiveBuffer
	meLvl      level
	otherLvl   level
	stop       chan struct{}
	micStop    windows.Handle
	wg         sync.WaitGroup
	once       sync.Once
}

// Levels reports each stream's RMS so far (Me, Others).
func (c *winCapture) Levels() (me, others float64) { return c.meLvl.RMS(), c.otherLvl.RMS() }

func (winCapturer) Start(dir, device string, t0 time.Time) (Capture, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil) // manual reset
	if err != nil {
		return nil, err
	}
	c := &winCapture{
		me:      NewSegmentWriter(dir, StreamMe, t0),
		others:  NewSegmentWriter(dir, StreamOthers, t0),
		stop:    make(chan struct{}),
		micStop: ev,
	}
	c.meLive, c.otherLive = NewLiveBuffer(), NewLiveBuffer()
	c.me.OnSamples, c.others.OnSamples = c.meLive.Append, c.otherLive.Append
	ready := make(chan error, 1)
	c.wg.Add(2)
	go c.loopback(device, ready)
	go c.mic()
	if err := <-ready; err != nil {
		// No loopback means no "Others": fail rather than record half a
		// meeting silently.
		c.Stop()
		return nil, fmt.Errorf("system audio capture: %w", err)
	}
	return c, nil
}

func (c *winCapture) Stop() (me, others []string, err error) {
	c.once.Do(func() {
		close(c.stop)
		windows.SetEvent(c.micStop)
	})
	c.wg.Wait()
	windows.CloseHandle(c.micStop)
	// Pad both streams to now, so they end together.
	now := time.Now()
	e1 := c.me.Write(now, nil)
	e2 := c.others.Write(now, nil)
	mf, e3 := c.me.Close()
	of, e4 := c.others.Close()
	return bases(mf), bases(of), errors.Join(e1, e2, e3, e4)
}

func bases(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = filepath.Base(p)
	}
	return out
}

// mic records the default microphone until stop, reopening it after a
// failure (a headset unplugged) once a second.
func (c *winCapture) mic() {
	defer c.wg.Done()
	for {
		m, err := wakehelper.OpenMic(c.micStop)
		if err == nil {
			for {
				b, err := m.Next()
				if errors.Is(err, wakehelper.ErrMicStopped) {
					m.Close()
					return
				}
				if err != nil {
					log.Printf("meeting: microphone: %v", err)
					break
				}
				c.meLvl.add(b)
				if err := c.me.Write(time.Now(), b); err != nil {
					log.Printf("meeting: write mic audio: %v", err)
					m.Close()
					return
				}
			}
			m.Close()
		} else {
			log.Printf("meeting: open microphone: %v", err)
		}
		select {
		case <-c.stop:
			return
		case <-time.After(time.Second):
		}
	}
}

// loopback records the output device until stop; ready gets the result of
// the first open. After a failure (device gone) it reopens the default
// output once a second.
func (c *winCapture) loopback(device string, ready chan<- error) {
	defer c.wg.Done()
	first := true
	for {
		err := withCOM(func() error { return c.loopbackOnce(device, &first, ready) })
		if first {
			first = false
			ready <- err
			if err != nil {
				return
			}
		}
		if err != nil {
			log.Printf("meeting: system audio: %v", err)
		}
		select {
		case <-c.stop:
			return
		case <-time.After(time.Second):
		}
		device = "" // the endpoint went away: follow the default
	}
}

// getDevice is IMMDeviceEnumerator::GetDevice (go-wca's takes no ID).
func getDevice(mmde *wca.IMMDeviceEnumerator, id string, out **wca.IMMDevice) error {
	p, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	hr, _, _ := syscall.SyscallN(mmde.VTable().GetDevice, uintptr(unsafe.Pointer(mmde)), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(out)))
	if hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}

// mixFormat decodes the device's shared-mode format (WAVEFORMATEX or
// WAVEFORMATEXTENSIBLE).
func mixFormat(wfx *wca.WAVEFORMATEX) (Format, error) {
	f := Format{Rate: int(wfx.NSamplesPerSec), Channels: int(wfx.NChannels), Bits: int(wfx.WBitsPerSample)}
	tag := wfx.WFormatTag
	if tag == 0xFFFE && wfx.CbSize >= 22 {
		// The SubFormat GUID follows WAVEFORMATEX (18 bytes), the valid
		// bits (2) and the channel mask (4); its first word is the tag.
		tag = *(*uint16)(unsafe.Add(unsafe.Pointer(wfx), 24))
	}
	switch tag {
	case 1:
	case 3:
		f.Float = true
	default:
		return f, fmt.Errorf("unsupported mix format tag %#x", tag)
	}
	if f.Channels <= 0 || f.Rate <= 0 || (f.Float && f.Bits != 32) || (!f.Float && f.Bits != 16 && f.Bits != 24 && f.Bits != 32) {
		return f, fmt.Errorf("unsupported mix format %+v", f)
	}
	return f, nil
}

// loopbackOnce opens the device and captures until stop or an error.
// *first is cleared (and ready answered) once capture runs.
func (c *winCapture) loopbackOnce(device string, first *bool, ready chan<- error) error {
	var mmde *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &mmde); err != nil {
		return err
	}
	defer mmde.Release()
	var dev *wca.IMMDevice
	if device == "" || getDevice(mmde, device, &dev) != nil {
		if err := mmde.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &dev); err != nil {
			return err
		}
	}
	defer dev.Release()
	var ac *wca.IAudioClient
	if err := activate(dev, wca.IID_IAudioClient, unsafe.Pointer(&ac)); err != nil {
		return err
	}
	defer ac.Release()
	var wfx *wca.WAVEFORMATEX
	if err := ac.GetMixFormat(&wfx); err != nil {
		return err
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(wfx)))
	f, err := mixFormat(wfx)
	if err != nil {
		return err
	}
	const second = 10_000_000 // REFERENCE_TIME units (100 ns)
	if err := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK, second, 0, wfx, nil); err != nil {
		return err
	}
	var acc *wca.IAudioCaptureClient
	if err := ac.GetService(wca.IID_IAudioCaptureClient, &acc); err != nil {
		return err
	}
	defer acc.Release()
	if err := ac.Start(); err != nil {
		return err
	}
	defer ac.Stop()
	if *first {
		*first = false
		ready <- nil
	}
	rs := NewResampler(f)
	fb := f.frameBytes()
	var buf []byte
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-c.stop:
			return nil
		case <-tick.C:
		}
		// Nothing playing delivers no packets: keep the timeline at wall-clock
		// time (Write pads a gap over 0.5 s), so the live view's Others
		// stream never lags behind Me's.
		if err := c.others.Write(time.Now(), nil); err != nil {
			return err
		}
		for {
			var n uint32
			if err := acc.GetNextPacketSize(&n); err != nil {
				return err
			}
			if n == 0 {
				break
			}
			var data *byte
			var frames, flags uint32
			var devPos, qpc uint64
			if err := acc.GetBuffer(&data, &frames, &flags, &devPos, &qpc); err != nil {
				return err
			}
			size := int(frames) * fb
			buf = append(buf[:0], make([]byte, size)...)
			if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT == 0 && data != nil {
				copy(buf, unsafe.Slice(data, size))
			}
			if err := acc.ReleaseBuffer(frames); err != nil {
				return err
			}
			pcm := rs.Push(buf)
			c.otherLvl.add(pcm)
			if err := c.others.Write(time.Now(), pcm); err != nil {
				return err
			}
		}
	}
}

// Live is the newest audio of each stream, for the live transcript.
func (c *winCapture) Live() (me, others *LiveBuffer) { return c.meLive, c.otherLive }
