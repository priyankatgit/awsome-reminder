package meeting

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Supported reports whether meeting notes work here.
func Supported() bool { return true }

// teamsExes are the process names that count as Teams: the new client and
// the classic one. Other meeting apps can be added here later.
var teamsExes = []string{"ms-teams.exe", "teams.exe"}

func isTeams(exe string) bool {
	exe = strings.ToLower(filepath.Base(exe))
	for _, n := range teamsExes {
		if exe == n {
			return true
		}
	}
	return false
}

type winProbe struct{}

// NewProbe returns the WASAPI probe: Teams' audio sessions on every active
// endpoint, plus the microphone privacy store.
func NewProbe() Probe { return winProbe{} }

// withCOM runs fn on a locked thread with COM initialised (multithreaded).
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	uninit := true
	if err != nil {
		var oe *ole.OleError
		switch {
		case errors.As(err, &oe) && oe.Code() == 1: // S_FALSE: already initialised here
		case errors.As(err, &oe) && uint32(oe.Code()) == 0x80010106: // RPC_E_CHANGED_MODE
			uninit = false
		default:
			return err
		}
	}
	if uninit {
		defer ole.CoUninitialize()
	}
	return fn()
}

func (winProbe) Sample() (Signals, error) {
	var s Signals
	err := withCOM(func() error {
		var mmde *wca.IMMDeviceEnumerator
		if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &mmde); err != nil {
			return err
		}
		defer mmde.Release()
		s.Render, s.Device = teamsSession(mmde, wca.ERender)
		s.Mic, _ = teamsSession(mmde, wca.ECapture)
		return nil
	})
	if !s.Mic {
		s.Mic = teamsMicInUse()
	}
	return s, err
}

// teamsSession reports whether Teams has an active audio session on an
// active endpoint of flow, and that endpoint's ID.
func teamsSession(mmde *wca.IMMDeviceEnumerator, flow uint32) (bool, string) {
	var dc *wca.IMMDeviceCollection
	if err := mmde.EnumAudioEndpoints(flow, wca.DEVICE_STATE_ACTIVE, &dc); err != nil {
		return false, ""
	}
	defer dc.Release()
	var n uint32
	if dc.GetCount(&n) != nil {
		return false, ""
	}
	for i := uint32(0); i < n; i++ {
		var dev *wca.IMMDevice
		if dc.Item(i, &dev) != nil || dev == nil {
			continue
		}
		found := deviceHasTeams(dev)
		var id string
		if found {
			_ = dev.GetId(&id)
		}
		dev.Release()
		if found {
			return true, id
		}
	}
	return false, ""
}

// activate is IMMDevice::Activate (go-wca's passes the CLSCTX by address).
func activate(dev *wca.IMMDevice, iid *ole.GUID, out unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(dev.VTable().Activate,
		uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(iid)), uintptr(wca.CLSCTX_ALL), 0, uintptr(out))
	if hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}

func deviceHasTeams(dev *wca.IMMDevice) bool {
	var asm2 *wca.IAudioSessionManager2
	if activate(dev, wca.IID_IAudioSessionManager2, unsafe.Pointer(&asm2)) != nil || asm2 == nil {
		return false
	}
	defer asm2.Release()
	var se *wca.IAudioSessionEnumerator
	if asm2.GetSessionEnumerator(&se) != nil || se == nil {
		return false
	}
	defer se.Release()
	var n int
	if se.GetCount(&n) != nil {
		return false
	}
	for i := 0; i < n; i++ {
		var asc *wca.IAudioSessionControl
		if se.GetSession(i, &asc) != nil || asc == nil {
			continue
		}
		var state uint32
		active := asc.GetState(&state) == nil && state == wca.AudioSessionStateActive
		teams := false
		if active {
			var asc2 *wca.IAudioSessionControl2
			if asc.PutQueryInterface(wca.IID_IAudioSessionControl2, &asc2) == nil && asc2 != nil {
				var pid uint32
				if asc2.GetProcessId(&pid) == nil && pid != 0 {
					teams = isTeams(processPath(pid))
				}
				asc2.Release()
			}
		}
		asc.Release()
		if teams {
			return true
		}
	}
	return false
}

// processPath is the image path of a process ("" when it cannot be read).
func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

const consentMic = `Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\microphone`

// teamsMicInUse reads the microphone privacy store: Windows records, per
// app, when it last started and stopped using the mic; a start with a zero
// stop means "using it now". Packaged Teams is a subkey named after its
// package (MSTeams_…); a desktop exe is under NonPackaged by its path.
func teamsMicInUse() bool {
	inUse := func(path string) bool {
		k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		defer k.Close()
		start, _, err1 := k.GetIntegerValue("LastUsedTimeStart")
		stop, _, err2 := k.GetIntegerValue("LastUsedTimeStop")
		return err1 == nil && err2 == nil && start != 0 && stop == 0
	}
	sub := func(path string) []string {
		k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			return nil
		}
		defer k.Close()
		names, _ := k.ReadSubKeyNames(-1)
		return names
	}
	for _, n := range sub(consentMic) {
		if strings.HasPrefix(strings.ToLower(n), "msteams_") && inUse(consentMic+`\`+n) {
			return true
		}
	}
	for _, n := range sub(consentMic + `\NonPackaged`) {
		if isTeams(strings.ReplaceAll(n, "#", `\`)) && inUse(consentMic+`\NonPackaged\`+n) {
			return true
		}
	}
	return false
}
