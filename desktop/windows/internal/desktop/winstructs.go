package desktop

// Win32 互操作结构体集中定义在平台无关包中，便于在任何平台校验内存布局。

// Point 对应 Win32 POINT。
type Point struct {
	X int32
	Y int32
}

// Rect 对应 Win32 RECT。
type Rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// Width 返回矩形宽度。
func (r Rect) Width() int { return int(r.Right - r.Left) }

// Height 返回矩形高度。
func (r Rect) Height() int { return int(r.Bottom - r.Top) }

// WindowPlacement 对应 Win32 WINDOWPLACEMENT。
type WindowPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    Point
	PtMaxPosition    Point
	RcNormalPosition Rect
}

// WndClassEx 对应 Win32 WNDCLASSEXW（amd64 布局，大小 80 字节）。
type WndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

// NotifyIconData 对应 Win32 NOTIFYICONDATAW（64 位布局，大小 976 字节）。
type NotifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

// CopyUTF16 将字符串写入定长 UTF-16 缓冲区，保证以 NUL 结尾（超长会截断）。
func CopyUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	var n int
	for _, r := range s {
		if r == 0 {
			continue
		}
		units := utf16Units(r)
		if n+units >= len(dst) {
			break
		}
		n += encodeUTF16(dst[n:], r, units)
	}
	for i := n; i < len(dst); i++ {
		dst[i] = 0
	}
}
func utf16Units(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

func encodeUTF16(dst []uint16, r rune, units int) int {
	if units == 2 && len(dst) >= 2 {
		r -= 0x10000
		dst[0] = uint16(0xD800 + (r >> 10))
		dst[1] = uint16(0xDC00 + (r & 0x3FF))
		return 2
	}
	if len(dst) >= 1 {
		dst[0] = uint16(r)
		return 1
	}
	return 0
}
