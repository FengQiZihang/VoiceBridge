//go:build windows

package platform

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var shell32 = syscall.NewLazyDLL("shell32.dll")
var advapi32 = syscall.NewLazyDLL("advapi32.dll")

func proc(name string) *syscall.LazyProc { return user32.NewProc(name) }
func wide(s string) *uint16              { p, _ := syscall.UTF16PtrFromString(s); return p }
func Open(url string) {
	_, _, _ = shell32.NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide(url))), 0, 0, 1)
}
func Alert(text string) {
	_, _, _ = proc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("VoiceBridge"))), 0x10)
}

var testPID atomic.Uint32

func RestrictTarget(pid uint32) { testPID.Store(pid) }

type point struct{ X, Y int32 }
type msg struct {
	Hwnd           uintptr
	Message        uint32
	Wparam, Lparam uintptr
	Time           uint32
	Pt             point
	Private        uint32
}
type wndclass struct {
	Style                              uint32
	Callback                           uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Class                        *uint16
}
type notifyIcon struct {
	Size               uint32
	Hwnd               uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, StateMask   uint32
	Info               [256]uint16
	Timeout            uint32
	InfoTitle          [64]uint16
	InfoFlags          uint32
	GUID               [16]byte
	BalloonIcon        uintptr
}
type input struct {
	Kind        uint32
	Pad         uint32
	Vk, Scan    uint16
	Flags, Time uint32
	Extra       uintptr
	Tail        [8]byte
}

func makeWindow(class, title string, style uint32, parent uintptr, x, y, w, h int32) uintptr {
	instance, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	v, _, _ := proc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(title))), uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, 0, instance, 0)
	return v
}

func integrity(pid uint32) (uint32, error) {
	h, _, _ := kernel32.NewProc("OpenProcess").Call(0x1000, 0, uintptr(pid))
	if h == 0 {
		return 0, errors.New("无法检查目标窗口权限")
	}
	defer kernel32.NewProc("CloseHandle").Call(h)
	var token uintptr
	r, _, _ := advapi32.NewProc("OpenProcessToken").Call(h, 8, uintptr(unsafe.Pointer(&token)))
	if r == 0 {
		return 0, errors.New("无法检查窗口令牌")
	}
	defer kernel32.NewProc("CloseHandle").Call(token)
	var size uint32
	advapi32.NewProc("GetTokenInformation").Call(token, 25, 0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return 0, errors.New("无法读取权限等级")
	}
	b := make([]byte, size)
	r, _, _ = advapi32.NewProc("GetTokenInformation").Call(token, 25, uintptr(unsafe.Pointer(&b[0])), uintptr(size), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return 0, errors.New("无法读取权限等级")
	}
	sid := *(*uintptr)(unsafe.Pointer(&b[0]))
	count, _, _ := advapi32.NewProc("GetSidSubAuthorityCount").Call(sid)
	if count == 0 {
		return 0, errors.New("权限信息无效")
	}
	n := *(*byte)(unsafe.Pointer(count))
	if n == 0 {
		return 0, errors.New("权限信息无效")
	}
	rid, _, _ := advapi32.NewProc("GetSidSubAuthority").Call(sid, uintptr(n-1))
	if rid == 0 {
		return 0, errors.New("权限信息无效")
	}
	v := *(*uint32)(unsafe.Pointer(rid))
	runtime.KeepAlive(b)
	return v, nil
}
func foreground() (uintptr, uint32) {
	h, _, _ := proc("GetForegroundWindow").Call()
	var pid uint32
	proc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	return h, pid
}
func normalize(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
}

func Paste(text, mode string) (string, string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	target, pid := foreground()
	if mode == "paste" {
		if target == 0 {
			return "failed", "请先解锁电脑并点中目标输入框"
		}
		if expected := testPID.Load(); expected != 0 && pid != expected {
			return "failed", "测试窗口未获得焦点，已取消输入"
		}
		if pid == uint32(os.Getpid()) {
			return "failed", "请先点击目标输入框，再从手机发送"
		}
		for _, key := range []uintptr{0x10, 0x11, 0x12, 0x5b, 0x5c} {
			v, _, _ := proc("GetAsyncKeyState").Call(key)
			if v&0x8000 != 0 {
				return "failed", "请松开 Ctrl、Shift、Alt 和 Windows 键后再发送"
			}
		}
		b := make([]uint16, 256)
		proc("GetClassNameW").Call(target, uintptr(unsafe.Pointer(&b[0])), 256)
		class := syscall.UTF16ToString(b)
		if class == "Progman" || class == "WorkerW" || class == "Shell_TrayWnd" || class == "Shell_SecondaryTrayWnd" {
			return "failed", "请先点中应用内的文字输入框"
		}
		other, e := integrity(pid)
		if e != nil {
			return "failed", e.Error()
		}
		self, e := integrity(uint32(os.Getpid()))
		if e != nil || other > self {
			return "failed", "无法向更高权限窗口输入，请使用普通权限窗口"
		}
	}
	// A real owner window is required by EmptyClipboard / SetClipboardData.
	owner := makeWindow("STATIC", "VoiceBridgeClipboard", 0, 0, 0, 0, 0, 0)
	if owner == 0 {
		return "failed", "无法创建剪贴板窗口"
	}
	defer proc("DestroyWindow").Call(owner)
	opened := false
	for i := 0; i < 6; i++ {
		v, _, _ := proc("OpenClipboard").Call(owner)
		if v != 0 {
			opened = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !opened {
		return "failed", "剪贴板正被其他程序占用，请稍后重试"
	}
	data, e := syscall.UTF16FromString(normalize(text))
	if e != nil {
		proc("CloseClipboard").Call()
		return "failed", "文字中含有不支持的空字符"
	}
	mem, _, _ := kernel32.NewProc("GlobalAlloc").Call(0x42, uintptr(len(data)*2))
	if mem == 0 {
		proc("CloseClipboard").Call()
		return "failed", "剪贴板内存分配失败"
	}
	ptr, _, _ := kernel32.NewProc("GlobalLock").Call(mem)
	if ptr == 0 {
		kernel32.NewProc("GlobalFree").Call(mem)
		proc("CloseClipboard").Call()
		return "failed", "无法写入剪贴板"
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(data)), data)
	kernel32.NewProc("GlobalUnlock").Call(mem)
	empty, _, _ := proc("EmptyClipboard").Call()
	var copied uintptr
	if empty != 0 {
		copied, _, _ = proc("SetClipboardData").Call(13, mem)
	}
	proc("CloseClipboard").Call()
	if copied == 0 {
		kernel32.NewProc("GlobalFree").Call(mem)
		return "failed", "写入剪贴板失败"
	}
	if mode == "clipboard" {
		return "done", "已写入电脑剪贴板，可自行粘贴"
	}
	if next, _ := foreground(); next != target {
		return "failed", "前台窗口已变化；文字仅写入剪贴板，未执行粘贴"
	}
	keys := [4]input{{Kind: 1, Vk: 0x11}, {Kind: 1, Vk: 0x56}, {Kind: 1, Vk: 0x56, Flags: 2}, {Kind: 1, Vk: 0x11, Flags: 2}}
	n, _, _ := proc("SendInput").Call(4, uintptr(unsafe.Pointer(&keys[0])), unsafe.Sizeof(input{}))
	if n != 4 {
		release := [2]input{{Kind: 1, Vk: 0x56, Flags: 2}, {Kind: 1, Vk: 0x11, Flags: 2}}
		proc("SendInput").Call(2, uintptr(unsafe.Pointer(&release[0])), unsafe.Sizeof(input{}))
		return "unknown", "系统未完整接收粘贴事件，请先查看电脑，勿重复发送"
	}
	return "done", "已执行粘贴，请在电脑核对"
}

func Tray(ctx context.Context, open, pause, quit func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var hwnd uintptr
	var icon notifyIcon
	addIcon := func() { shell32.NewProc("Shell_NotifyIconW").Call(0, uintptr(unsafe.Pointer(&icon))) }
	taskbar, _, _ := proc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	callback := syscall.NewCallback(func(h uintptr, m uint32, w, l uintptr) uintptr {
		if m == uint32(taskbar) && icon.Hwnd != 0 {
			addIcon()
			return 0
		}
		switch m {
		case 0x8001:
			if l == 0x203 {
				open()
			}
			if l == 0x205 || l == 0x7b {
				menu, _, _ := proc("CreatePopupMenu").Call()
				defer proc("DestroyMenu").Call(menu)
				for i, label := range []string{"打开连接页", "暂停 / 恢复接收", "退出 VoiceBridge"} {
					proc("AppendMenuW").Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(wide(label))))
				}
				var p point
				proc("GetCursorPos").Call(uintptr(unsafe.Pointer(&p)))
				proc("SetForegroundWindow").Call(h)
				id, _, _ := proc("TrackPopupMenu").Call(menu, 0x102, uintptr(p.X), uintptr(p.Y), 0, h, 0)
				switch id {
				case 1:
					open()
				case 2:
					pause()
				case 3:
					quit()
				}
				proc("PostMessageW").Call(h, 0, 0, 0)
			}
			return 0
		case 0x10:
			proc("DestroyWindow").Call(h)
			return 0
		case 2:
			proc("PostQuitMessage").Call(0)
			return 0
		case 0x16:
			quit()
			return 0
		}
		v, _, _ := proc("DefWindowProcW").Call(h, uintptr(m), w, l)
		return v
	})
	instance, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	name := wide("VoiceBridgeTray")
	wc := wndclass{Callback: callback, Instance: instance, Class: name}
	proc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc)))
	hwnd = makeWindow("VoiceBridgeTray", "VoiceBridge", 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		Alert("无法创建系统托盘窗口")
		quit()
		return
	}
	hicon, _, _ := proc("LoadIconW").Call(0, 32512)
	icon = notifyIcon{Size: uint32(unsafe.Sizeof(notifyIcon{})), Hwnd: hwnd, ID: 1, Flags: 7, Message: 0x8001, Icon: hicon}
	copy(icon.Tip[:], utf16.Encode([]rune("VoiceBridge · 手机文字接力")))
	addIcon()
	defer shell32.NewProc("Shell_NotifyIconW").Call(2, uintptr(unsafe.Pointer(&icon)))
	go func() { <-ctx.Done(); proc("PostMessageW").Call(hwnd, 0x10, 0, 0) }()
	var message msg
	for {
		v, _, _ := proc("GetMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(v) <= 0 {
			break
		}
		proc("TranslateMessage").Call(uintptr(unsafe.Pointer(&message)))
		proc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&message)))
	}
}

type checkReady struct {
	Window, Edit uintptr
	PID          uint32
}

func CheckTarget(path string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var edit uintptr
	callback := syscall.NewCallback(func(h uintptr, m uint32, w, l uintptr) uintptr {
		if (m == 7 || (m == 6 && w&0xffff != 0)) && edit != 0 {
			proc("SetFocus").Call(edit)
		}
		if m == 0x113 && edit != 0 {
			b := make([]uint16, 4096)
			proc("GetWindowTextW").Call(edit, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
			data, _ := json.Marshal(map[string]string{"actual": syscall.UTF16ToString(b)})
			_ = os.WriteFile(path+".result", data, 0600)
		}
		v, _, _ := proc("DefWindowProcW").Call(h, uintptr(m), w, l)
		return v
	})
	instance, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	wc := wndclass{Callback: callback, Instance: instance, Class: wide("VoiceBridgeCheckTarget")}
	proc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc)))
	h := makeWindow("VoiceBridgeCheckTarget", "VoiceBridge 专用粘贴验证", 0x10cf0000, 0, 150, 150, 620, 300)
	if h == 0 {
		return
	}
	edit = makeWindow("EDIT", "", 0x50b11044, h, 20, 25, 560, 200)
	if edit == 0 {
		return
	}
	proc("ShowWindow").Call(h, 5)
	proc("SetForegroundWindow").Call(h)
	proc("SetFocus").Call(edit)
	b, _ := json.Marshal(checkReady{Window: h, Edit: edit, PID: uint32(os.Getpid())})
	_ = os.WriteFile(path, b, 0600)
	proc("SetTimer").Call(h, 1, 200, 0)
	go func() { time.Sleep(60 * time.Second); os.Exit(2) }()
	var m msg
	for {
		v, _, _ := proc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(v) <= 0 {
			break
		}
		proc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		proc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
}
func DesktopCheck(path string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	readyPath := path + ".ready"
	_ = os.Remove(readyPath)
	defer os.Remove(readyPath)
	exe, e := os.Executable()
	if e != nil {
		return false
	}
	cmd := exec.Command(exe, "--check-target", readyPath)
	if e = cmd.Start(); e != nil {
		return false
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var ready checkReady
	for i := 0; i < 60; i++ {
		b, e := os.ReadFile(readyPath)
		if e == nil && json.Unmarshal(b, &ready) == nil && ready.Edit != 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	expected := "VoiceBridge 原生验证：中文 English 🙂\n第二行，不附加回车。"
	report := map[string]any{"passed": false, "expected": normalize(expected), "input_size": unsafe.Sizeof(input{})}
	if ready.PID == uint32(cmd.Process.Pid) {
		// Windows may refuse a background process's focus request. Wait for the
		// dedicated test window to be selected; never type into a different app.
		for i := 0; i < 400; i++ {
			if _, pid := foreground(); pid == ready.PID {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		testPID.Store(ready.PID)
		defer testPID.Store(0)
		state, detail := Paste(expected, "paste")
		report["state"] = state
		report["detail"] = detail
		for i := 0; i < 30; i++ {
			b := make([]uint16, 4096)
			proc("SendMessageW").Call(ready.Edit, 0xd, uintptr(len(b)), uintptr(unsafe.Pointer(&b[0])))
			actual := syscall.UTF16ToString(b)
			report["actual"] = actual
			if actual == normalize(expected) {
				report["passed"] = state == "done"
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	} else {
		report["detail"] = "专用测试窗口启动失败"
	}
	b, _ := json.MarshalIndent(report, "", "  ")
	if os.WriteFile(path, b, 0600) != nil {
		return false
	}
	passed, _ := report["passed"].(bool)
	return passed
}
