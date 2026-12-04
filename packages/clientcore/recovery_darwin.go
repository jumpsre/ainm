package clientcore

import (
	"bytes"
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

func stopRecorded(pid int, binary string) error {
	// Register for exit before checking the executable so the subsequent
	// wait observes this process, including an exit between check and kill.
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)
	var change unix.Kevent_t
	unix.SetKevent(&change, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	change.Fflags = unix.NOTE_EXIT
	if _, err = unix.Kevent(kq, []unix.Kevent_t{change}, nil, nil); err != nil {
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		return err
	}
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.EINVAL) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(b) < 5 {
		return unix.EINVAL
	}
	path, _, _ := bytes.Cut(b[4:], []byte{0})
	if string(path) != binary {
		return nil
	}
	if err = unix.Kill(pid, unix.SIGKILL); err != nil {
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		return err
	}
	timeout := unix.NsecToTimespec(int64(5 * time.Second))
	for {
		var events [1]unix.Kevent_t
		n, e := unix.Kevent(kq, nil, events[:], &timeout)
		if e == unix.EINTR {
			continue
		}
		if e == nil && n == 0 {
			return unix.ETIMEDOUT
		}
		return e
	}
}
