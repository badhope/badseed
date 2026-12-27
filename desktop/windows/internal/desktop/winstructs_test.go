package desktop

import (
	"testing"
	"unsafe"
)

func TestNotifyIconDataLayout64(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit layout assertions only")
	}
	var n NotifyIconData
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"CbSize", unsafe.Offsetof(n.CbSize), 0},
		{"HWnd", unsafe.Offsetof(n.HWnd), 8},
		{"UID", unsafe.Offsetof(n.UID), 16},
		{"UFlags", unsafe.Offsetof(n.UFlags), 20},
		{"UCallbackMessage", unsafe.Offsetof(n.UCallbackMessage), 24},
		{"HIcon", unsafe.Offsetof(n.HIcon), 32},
		{"SzTip", unsafe.Offsetof(n.SzTip), 40},
		{"DwState", unsafe.Offsetof(n.DwState), 296},
		{"DwStateMask", unsafe.Offsetof(n.DwStateMask), 300},
		{"SzInfo", unsafe.Offsetof(n.SzInfo), 304},
		{"UVersion", unsafe.Offsetof(n.UVersion), 816},
		{"SzInfoTitle", unsafe.Offsetof(n.SzInfoTitle), 820},
		{"DwInfoFlags", unsafe.Offsetof(n.DwInfoFlags), 948},
		{"GuidItem", unsafe.Offsetof(n.GuidItem), 952},
		{"HBalloonIcon", unsafe.Offsetof(n.HBalloonIcon), 968},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Fatalf("NotifyIconData.%s offset = %d, want %d", c.name, c.got, c.want)
		}
	}
	if size := unsafe.Sizeof(n); size != 976 {
		t.Fatalf("NotifyIconData size = %d, want 976", size)
	}
}

func TestWndClassExLayout64(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit layout assertions only")
	}
	var w WndClassEx
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"CbSize", unsafe.Offsetof(w.CbSize), 0},
		{"Style", unsafe.Offsetof(w.Style), 4},
		{"LpfnWndProc", unsafe.Offsetof(w.LpfnWndProc), 8},
		{"CbClsExtra", unsafe.Offsetof(w.CbClsExtra), 16},
		{"CbWndExtra", unsafe.Offsetof(w.CbWndExtra), 20},
		{"HInstance", unsafe.Offsetof(w.HInstance), 24},
		{"HIcon", unsafe.Offsetof(w.HIcon), 32},
		{"HCursor", unsafe.Offsetof(w.HCursor), 40},
		{"HbrBackground", unsafe.Offsetof(w.HbrBackground), 48},
		{"LpszMenuName", unsafe.Offsetof(w.LpszMenuName), 56},
		{"LpszClassName", unsafe.Offsetof(w.LpszClassName), 64},
		{"HIconSm", unsafe.Offsetof(w.HIconSm), 72},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Fatalf("WndClassEx.%s offset = %d, want %d", c.name, c.got, c.want)
		}
	}
	if size := unsafe.Sizeof(w); size != 80 {
		t.Fatalf("WndClassEx size = %d, want 80", size)
	}
}

func TestWindowPlacementLayout(t *testing.T) {
	var w WindowPlacement
	if unsafe.Sizeof(w) != 44 {
		t.Fatalf("WindowPlacement size = %d, want 44", unsafe.Sizeof(w))
	}
	if unsafe.Offsetof(w.RcNormalPosition) != 28 {
		t.Fatalf("RcNormalPosition offset = %d, want 28", unsafe.Offsetof(w.RcNormalPosition))
	}
}

func TestCopyUTF16(t *testing.T) {
	var buf [8]uint16
	CopyUTF16(buf[:], "Badseed 种")
	if buf[7] != 0 {
		t.Fatal("buffer must stay NUL terminated")
	}
	if buf[0] != 'B' || buf[7] != 0 || buf[8-1] != 0 {
		t.Fatalf("unexpected utf16: %v", buf)
	}
	var tiny [4]uint16
	CopyUTF16(tiny[:], "abcdef")
	if tiny[3] != 0 || tiny[0] != 'a' || tiny[2] != 'c' {
		t.Fatalf("truncate failed: %v", tiny)
	}
	CopyUTF16(tiny[:], "😀")
	if tiny[0] != 0xD83D || tiny[1] != 0xDE00 || tiny[2] != 0 {
		t.Fatalf("surrogate encode failed: %x", tiny)
	}
}
