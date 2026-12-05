package sysproxy

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

type wininet struct{ singleTarget }

func detectBackend() string { return "wininet" }
func backendFor(name string) (driver, error) {
	if name == "wininet" {
		return wininet{}, nil
	}
	return nil, ErrUnsupported
}

var (
	internet    = windows.NewLazySystemDLL("wininet.dll")
	queryOption = internet.NewProc("InternetQueryOptionW")
	setOption   = internet.NewProc("InternetSetOptionW")
	globalFree  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

const perConnection = 75

// INTERNET_PER_CONN_OPTIONW's union holds a DWORD, LPWSTR or FILETIME.
// Both supported Windows targets have 64-bit pointers.
type internetOption struct {
	id   uint32
	data uint64
}

func (o *internetOption) stringPointer() **uint16 { return (**uint16)(unsafe.Pointer(&o.data)) }

type optionList struct {
	size          uint32
	connection    *uint16 // nil selects the current user's LAN connection
	count, failed uint32
	options       *internetOption
}

func listFor(opts []internetOption) optionList {
	return optionList{size: uint32(unsafe.Sizeof(optionList{})), count: uint32(len(opts)), options: &opts[0]}
}

var winKeys = []string{"flags", "server", "bypass", "pac"}

func (wininet) read(ctx context.Context, _ string) (Settings, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := []internetOption{{id: 10}, {id: 2}, {id: 3}, {id: 4}} // FLAGS_UI includes the user's auto-detection preference.
	list := listFor(opts)
	size := list.size
	ok, _, err := queryOption.Call(0, perConnection, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return nil, err
	}
	s := Settings{"flags": value(strconv.FormatUint(uint64(uint32(opts[0].data)), 10))}
	for i := 1; i < len(opts); i++ {
		var v Value
		if p := *opts[i].stringPointer(); p != nil {
			v = value(windows.UTF16PtrToString(p))
			globalFree.Call(uintptr(unsafe.Pointer(p)))
		}
		s[winKeys[i]] = v
	}
	runtime.KeepAlive(list)
	return s, nil
}
func (wininet) write(ctx context.Context, _ string, _ Settings, changes Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opts := make([]internetOption, 0, len(changes))
	var stringsInUse []*uint16
	for i, k := range winKeys {
		v, ok := changes[k]
		if !ok {
			continue
		}
		opt := internetOption{id: uint32(i + 1)}
		if k == "flags" {
			n, err := strconv.ParseUint(v.Text, 10, 32)
			if err != nil {
				return errors.New("invalid WinINet flags")
			}
			opt.data = n
			opts = append(opts, opt)
			continue
		}
		if v.Set {
			p, err := windows.UTF16PtrFromString(v.Text)
			if err != nil {
				return errors.New("invalid WinINet string")
			}
			*opt.stringPointer() = p
			stringsInUse = append(stringsInUse, p)
		}
		opts = append(opts, opt)
	}
	if len(opts) == 0 {
		return nil
	}
	list := listFor(opts)
	ok, _, err := setOption.Call(0, perConnection, uintptr(unsafe.Pointer(&list)), uintptr(list.size))
	runtime.KeepAlive(stringsInUse)
	runtime.KeepAlive(opts)
	if ok == 0 {
		return err
	}
	var notification error
	for _, id := range []uintptr{39, 37} { // SETTINGS_CHANGED, REFRESH
		if ok, _, err := setOption.Call(0, id, 0, 0); ok == 0 {
			notification = errors.Join(notification, err)
		}
	}
	return notification
}
