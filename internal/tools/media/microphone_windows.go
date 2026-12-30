package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm           = windows.NewLazySystemDLL("winmm.dll")
	waveInCount     = winmm.NewProc("waveInGetNumDevs")
	waveInOpen      = winmm.NewProc("waveInOpen")
	waveInPrepare   = winmm.NewProc("waveInPrepareHeader")
	waveInAdd       = winmm.NewProc("waveInAddBuffer")
	waveInStart     = winmm.NewProc("waveInStart")
	waveInReset     = winmm.NewProc("waveInReset")
	waveInUnprepare = winmm.NewProc("waveInUnprepareHeader")
	waveInClose     = winmm.NewProc("waveInClose")
)

// waveFormat is WAVEFORMATEX.
type waveFormat struct {
	tag, channels      uint16
	rate, bytesPerSec  uint32
	align, bits, extra uint16
}

// waveHeader is WAVEHDR.
type waveHeader struct {
	data             *byte
	length, recorded uint32
	user             uintptr
	flags, loops     uint32
	next, reserved   uintptr
}

const (
	defaultDevice = 0xffffffff // WAVE_MAPPER, which also converts the rate
	tellByEvent   = 0x50000    // CALLBACK_EVENT
	bufferDone    = 1          // WHDR_DONE
)

type recording struct {
	handle  uintptr
	event   windows.Handle
	buffers [10]struct { // half a second
		waveHeader
		sound []byte
	}
	at   int    // the buffer that fills first
	rest []byte // of the last one, that was not read yet
	pin  runtime.Pinner
}

// FindMicrophone tells what is missing to hear, without hearing.
func FindMicrophone() error {
	if n, _, _ := waveInCount.Call(); n == 0 {
		return ErrNoMicrophone
	}
	return nil
}

// refused explains a code of the system.
func refused(code uintptr) error {
	switch code {
	case 0:
		return nil
	case 2, 6: // MMSYSERR_BADDEVICEID, MMSYSERR_NODRIVER
		return ErrNoMicrophone
	}
	return fmt.Errorf("%w (%d)", ErrMicrophoneRefused, code)
}

// OpenMicrophone starts hearing, until the reader is closed.
func OpenMicrophone(context.Context) (io.ReadCloser, error) {
	if err := FindMicrophone(); err != nil {
		return nil, err
	}
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return nil, err
	}
	r := &recording{event: event}
	f := waveFormat{tag: 1, channels: 1, rate: SampleRate, bytesPerSec: SampleRate * 2, align: 2, bits: 16}
	if code, _, _ := waveInOpen.Call(uintptr(unsafe.Pointer(&r.handle)), defaultDevice, uintptr(unsafe.Pointer(&f)), uintptr(event), 0, tellByEvent); code != 0 {
		_ = windows.CloseHandle(event)
		return nil, refused(code)
	}
	r.pin.Pin(r) // the system writes in the headers and in the sound
	for i := range r.buffers {
		b := &r.buffers[i]
		b.sound = make([]byte, SampleRate*2/20)
		b.data, b.length = &b.sound[0], uint32(len(b.sound))
		r.pin.Pin(b.data)
		code, _, _ := waveInPrepare.Call(r.handle, uintptr(unsafe.Pointer(&b.waveHeader)), unsafe.Sizeof(b.waveHeader))
		if code == 0 {
			code, _, _ = waveInAdd.Call(r.handle, uintptr(unsafe.Pointer(&b.waveHeader)), unsafe.Sizeof(b.waveHeader))
		}
		if code != 0 {
			return nil, errors.Join(refused(code), r.Close())
		}
	}
	if code, _, _ := waveInStart.Call(r.handle); code != 0 {
		return nil, errors.Join(refused(code), r.Close())
	}
	return r, nil
}

// Read implements io.Reader.
func (r *recording) Read(p []byte) (int, error) {
	b := &r.buffers[r.at]
	for len(r.rest) == 0 {
		if atomic.LoadUint32(&b.flags)&bufferDone != 0 {
			r.rest = b.sound[:b.recorded]
			break
		}
		if code, err := windows.WaitForSingleObject(r.event, 3000); err != nil {
			return 0, err
		} else if code == uint32(windows.WAIT_TIMEOUT) && atomic.LoadUint32(&b.flags)&bufferDone == 0 {
			return 0, errors.New("the microphone stopped")
		}
	}
	n := copy(p, r.rest)
	if r.rest = r.rest[n:]; len(r.rest) > 0 {
		return n, nil
	}
	atomic.StoreUint32(&b.flags, atomic.LoadUint32(&b.flags)&^bufferDone)
	code, _, _ := waveInAdd.Call(r.handle, uintptr(unsafe.Pointer(&b.waveHeader)), unsafe.Sizeof(b.waveHeader))
	r.at = (r.at + 1) % len(r.buffers)
	return n, refused(code)
}

// Close implements io.Closer.
func (r *recording) Close() error {
	_, _, _ = waveInReset.Call(r.handle) // gives the buffers back
	for i := range r.buffers {
		if b := &r.buffers[i]; b.data != nil {
			_, _, _ = waveInUnprepare.Call(r.handle, uintptr(unsafe.Pointer(&b.waveHeader)), unsafe.Sizeof(b.waveHeader))
		}
	}
	code, _, _ := waveInClose.Call(r.handle)
	r.pin.Unpin()
	return errors.Join(refused(code), windows.CloseHandle(r.event))
}
