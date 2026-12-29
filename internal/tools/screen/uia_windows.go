package screen

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// unknown is an object of UI Automation, the interface of Windows for screen readers. Its functions
// are called by their position in the table, as uiautomationclient.h declares them.
type unknown struct{ table *[90]uintptr }

const (
	objRelease = 2

	uiaElementFromHandle   = 6
	uiaControlView         = 18
	uiaCreateCacheRequest  = 20
	uiaSetConnectTimeout   = 61
	uiaSetAnswerTimeout    = 63
	cacheAddProperty       = 3
	arrayLength            = 3
	arrayElement           = 4
	elementSetFocus        = 3
	elementFindAll         = 8
	elementCachedValue     = 13
	elementPattern         = 14
	elementName            = 23
	elementHasFocus        = 26
	elementIsEnabled       = 28
	elementIsOffscreen     = 38
	elementRectangle       = 43
	elementCachedRole      = 53
	elementCachedName      = 55
	elementCachedFocus     = 58
	elementCachedEnabled   = 60
	elementCachedPassword  = 67
	elementCachedOffscreen = 70
	elementClickable       = 84
	textDocument           = 7
	rangeText              = 12

	propName, propRole, propEnabled, propPassword, propFocus, propOffscreen = 30005, 30003, 30010, 30019, 30008, 30022
	propValue, propToggle, propSelected, propExpanded                       = 30045, 30086, 30079, 30070

	descendants = 4
)

var (
	classAutomation  = windows.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	classAutomation8 = windows.GUID{Data1: 0xe22ad333, Data2: 0xb25f, Data3: 0x460c, Data4: [8]byte{0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9}}
	automation       = windows.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	automation2      = windows.GUID{Data1: 0x34723aff, Data2: 0x0c9d, Data3: 0x49d0, Data4: [8]byte{0x98, 0x96, 0x7a, 0xb5, 0x2d, 0xf8, 0xcd, 0x8a}}

	// Patterns are what an element can do. The one that presses it comes first.
	patternText = pattern{10014, windows.GUID{Data1: 0x32eba289, Data2: 0x3583, Data3: 0x42c9, Data4: [8]byte{0x9c, 0x59, 0x3b, 0x6d, 0x9a, 0x1e, 0x9b, 0x6a}}}
	pressable   = []pattern{
		{10000, windows.GUID{Data1: 0xfb377fbe, Data2: 0x8ea6, Data3: 0x46d5, Data4: [8]byte{0x9c, 0x73, 0x64, 0x99, 0x64, 0x2d, 0x30, 0x59}}}, // Invoke
		{10015, windows.GUID{Data1: 0x94cf8058, Data2: 0x9b8d, Data3: 0x4ab9, Data4: [8]byte{0x8b, 0xfd, 0x4c, 0xd0, 0xa3, 0x3c, 0x8c, 0x70}}}, // Toggle
		{10010, windows.GUID{Data1: 0xa8efa66a, Data2: 0x0fda, Data3: 0x421a, Data4: [8]byte{0x91, 0x94, 0x38, 0x02, 0x1f, 0x35, 0x78, 0xea}}}, // SelectionItem
	}

	ole32    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")
)

type pattern struct {
	id  uintptr
	iid windows.GUID
}

var (
	errGone = errors.New("it is no longer there")
	errNone = errors.New("there is none")
)

// call runs a function of the object. The addresses among the arguments stay valid during the call.
//
//go:uintptrescapes
func (u *unknown) call(function int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(u.table[function], append([]uintptr{uintptr(unsafe.Pointer(u))}, args...)...)
	return result(r)
}

func result(r uintptr) error {
	switch code := uint32(r); { //nolint:gosec // results have 32 bits
	case code < 0x80000000:
		return nil
	case code == 0x80040201: // UIA_E_ELEMENTNOTAVAILABLE
		return errGone
	default:
		return fmt.Errorf("the system answered 0x%08x", code)
	}
}

func (u *unknown) release() {
	if u != nil {
		_ = u.call(objRelease)
	}
}

// room returns memory that does not move, as a stack may, while Windows has its address.
//
//go:noinline
func room[T any]() *T { return new(T) }

// child runs a function whose last argument receives an object.
//
//go:uintptrescapes
func (u *unknown) child(function int, args ...uintptr) (*unknown, error) {
	out := room[*unknown]()
	err := u.call(function, append(args, uintptr(unsafe.Pointer(out)))...)
	if err == nil && *out == nil {
		err = errNone
	}
	return *out, err
}

func (u *unknown) number(function int) int32 {
	var out int32
	if u.call(function, uintptr(unsafe.Pointer(&out))) != nil {
		return 0
	}
	return out
}

func (u *unknown) text(function int, args ...uintptr) string {
	out := room[*uint16]()
	if u.call(function, append(args, uintptr(unsafe.Pointer(out)))...) != nil {
		return ""
	}
	defer oleaut32.NewProc("SysFreeString").Call(uintptr(unsafe.Pointer(*out))) //nolint:errcheck // it returns nothing
	return windows.UTF16PtrToString(*out)
}

// variant is a value of any type.
type variant struct {
	kind uint16
	_    [3]uint16
	data uintptr
	_    uintptr
}

const (
	variantNumber = 3
	variantString = 8
	variantBool   = 11
)

// property reads a value that not every element has.
func (u *unknown) property(id uintptr) (text string, number int32, ok bool) {
	var v variant
	if u.call(elementCachedValue, id, 1, uintptr(unsafe.Pointer(&v))) != nil {
		return "", 0, false
	}
	defer oleaut32.NewProc("VariantClear").Call(uintptr(unsafe.Pointer(&v))) //nolint:errcheck // nothing to do about it
	switch v.kind {
	case variantString:
		return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.data))), 0, true
	case variantNumber:
		return "", *(*int32)(unsafe.Pointer(&v.data)), true
	case variantBool:
		return "", int32(*(*int16)(unsafe.Pointer(&v.data))), true
	}
	return "", 0, false
}

func (u *unknown) as(p pattern) (*unknown, error) {
	return u.child(elementPattern, p.id, uintptr(unsafe.Pointer(&p.iid)))
}

// reader starts UI Automation and prepares what each look asks for.
func reader() (uia, cache, view *unknown, err error) {
	var cookie uintptr
	// Every thread of this program shares the objects from here on.
	if r, _, _ := ole32.NewProc("CoIncrementMTAUsage").Call(uintptr(unsafe.Pointer(&cookie))); result(r) != nil {
		return nil, nil, nil, result(r)
	}
	create := func(class, kind windows.GUID) (*unknown, error) {
		var out *unknown
		const inThisProcess = 1
		r, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&class)), 0, inThisProcess, uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&out)))
		return out, result(r)
	}
	if uia, err = create(classAutomation8, automation2); err == nil { // it can give up on programs that hang
		_ = uia.call(uiaSetConnectTimeout, 2000)
		_ = uia.call(uiaSetAnswerTimeout, 5000)
	} else if uia, err = create(classAutomation, automation); err != nil {
		return nil, nil, nil, fmt.Errorf("reading the screen: %w", err)
	}
	if view, err = uia.child(uiaControlView); err != nil {
		return nil, nil, nil, err
	}
	if cache, err = uia.child(uiaCreateCacheRequest); err != nil {
		return nil, nil, nil, err
	}
	for _, id := range []uintptr{propName, propRole, propEnabled, propPassword, propFocus, propOffscreen, propValue, propToggle, propSelected, propExpanded} {
		if err := cache.call(cacheAddProperty, id); err != nil {
			return nil, nil, nil, err
		}
	}
	return uia, cache, view, nil
}
