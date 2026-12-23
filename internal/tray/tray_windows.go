//go:build windows

package tray

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const startupRegistryPath = "Software\\Microsoft\\Windows\\CurrentVersion\\Run"
const startupValueName = "TriageDeck"

const (
	wmTrayIcon = 0x8001
	wmClose    = 0x0010
	wmDestroy  = 0x0002

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	imageIcon = 1
	lrLoadFromFile = 0x00000010
	lrDefaultSize  = 0x0040

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008

	tpmBottomAlign = 0x0020
	tpmLeftAlign   = 0x0000
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080

	wmContextMenu  = 0x007B
	wmLButtonUp    = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp    = 0x0205
)

type notifyIconData struct {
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
	Union            uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	WndProc       uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	MenuName      *uint16
	ClassName     *uint16
	HIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type message struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procPostMessageW       = user32.NewProc("PostMessageW")
	procLoadImageW         = user32.NewProc("LoadImageW")
	procLoadIconW          = user32.NewProc("LoadIconW")
	procDestroyIcon        = user32.NewProc("DestroyIcon")
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procAppendMenuW        = user32.NewProc("AppendMenuW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procDispatchMessageW  = user32.NewProc("DispatchMessageW")
	procShellNotifyIconW   = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
)

func IsStartupEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, startupRegistryPath, registry.QUERY_VALUE)
	if err == registry.ErrNotExist {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	_, _, err = key.GetStringValue(startupValueName)
	if err == registry.ErrNotExist {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func SetStartupEnabled(enabled bool, exePath string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, startupRegistryPath, registry.SET_VALUE)
	if err == registry.ErrNotExist && enabled {
		key, _, err = registry.CreateKey(registry.CURRENT_USER, startupRegistryPath, registry.SET_VALUE)
	}
	if err == registry.ErrNotExist && !enabled {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()

	if !enabled {
		err = key.DeleteValue(startupValueName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	if exePath == "" {
		exePath, err = os.Executable()
		if err != nil {
			return err
		}
	}
	if strings.Contains(exePath, " ") {
		exePath = `"` + exePath + `"`
	}
	return key.SetStringValue(startupValueName, exePath)
}

func OpenBrowser(targetURL string) error {
	if targetURL == "" {
		return nil
	}
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

func utf16Ptr(s string) *uint16 {
	ptr, _ := windows.UTF16FromString(s)
	return &ptr[0]
}

func Run(ctx context.Context, opts Options) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	tempFile, err := os.CreateTemp("", "triagedeck-tray-*.ico")
	if err != nil {
		return err
	}
	tempName := tempFile.Name()
	if _, err = tempFile.Write(IconBytes); err != nil {
		tempFile.Close()
		os.Remove(tempName)
		return err
	}
	if err = tempFile.Close(); err != nil {
		os.Remove(tempName)
		return err
	}
	defer os.Remove(tempName)

	iconPathPtr, _ := windows.UTF16FromString(tempName)
	hIcon, _, _ := procLoadImageW.Call(
		0,
		uintptr(unsafe.Pointer(&iconPathPtr[0])),
		imageIcon,
		0,
		0,
		lrLoadFromFile|lrDefaultSize,
	)
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, uintptr(0x7F00))
	}
	if hIcon != 0 {
		defer procDestroyIcon.Call(hIcon)
	}

	className := utf16Ptr("TriageDeckTrayWindow")
	windowTitle := utf16Ptr(opts.Title)
	moduleHandle, _, _ := procGetModuleHandleW.Call(0)

	var hInstance uintptr
	hInstance = moduleHandle
	var callback uintptr
	callback = windows.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		return windowProc(hwnd, msg, wParam, lParam, opts)
	})

	wc := wndClassEx{
		CbSize:    uint32(unsafe.Sizeof(wndClassEx{})),
		WndProc:   callback,
		HInstance: hInstance,
		HIcon:     hIcon,
		HCursor:   0,
		ClassName: className,
	}
	atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW failed")
	}

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		0,
		0,
		0,
		0,
		0,
		0,
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW failed")
	}

	nid := notifyIconData{
		HWnd:             hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayIcon,
		HIcon:            hIcon,
	}
	copy(nid.SzTip[:], windows.StringToUTF16(opts.Tooltip))
	nid.CbSize = uint32(unsafe.Sizeof(nid))

	removed := false
	defer func() {
		if !removed {
			procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		}
	}()
	r1, _, callErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if r1 == 0 {
		return fmt.Errorf("Shell_NotifyIconW(NIM_ADD) failed: %w", callErr)
	}

	go func() {
		<-ctx.Done()
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}()

	msg := message{}
	for {
		r, _, callErr := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 {
			break
		}
		if r == ^uintptr(0) {
			return callErr
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	r, _, _ := procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	if r != 0 {
		removed = true
	}
	return nil
}

func windowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr, opts Options) uintptr {
	switch msg {
	case wmTrayIcon:
		switch lParam {
		case wmLButtonUp, wmLButtonDblClk:
			_ = OpenBrowser(opts.AppURL)
		case wmRButtonUp, wmContextMenu:
			showTrayMenu(hwnd, opts)
		}
	case wmClose:
		procDestroyWindow.Call(hwnd)
	case wmDestroy:
		procPostQuitMessage.Call(0)
	default:
		r1, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r1
	}
	return 0
}

func appendMenu(menu uintptr, flags uint32, id uintptr, text string) {
	textPtr, _ := windows.UTF16FromString(text)
	procAppendMenuW.Call(menu, uintptr(flags), id, uintptr(unsafe.Pointer(&textPtr[0])))
}

func showTrayMenu(hwnd uintptr, opts Options) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}

	appendMenu(hMenu, mfString, 1, "Open TriageDeck")
	appendMenu(hMenu, mfString, 2, "Setup & Auth")
	appendMenu(hMenu, mfString, 3, "Sync Now")
	appendMenu(hMenu, mfSeparator, 0, "")

	currentStartup, startupErr := IsStartupEnabled()
	startupFlags := uint32(mfString)
	if startupErr == nil && currentStartup {
		startupFlags |= mfChecked
	}
	appendMenu(hMenu, startupFlags, 4, "Start on Windows Login")

	updateStatus := UpdateStatus{}
	if opts.OnCheckUpdates != nil {
		updateStatus = opts.OnCheckUpdates(false)
	}
	if updateStatus.Available {
		label := "Update Available"
		if updateStatus.Label != "" {
			label += " (" + updateStatus.Label + ")"
		}
		appendMenu(hMenu, mfString, 5, label)
	} else {
		appendMenu(hMenu, mfString, 6, "Check for Updates")
	}
	appendMenu(hMenu, mfSeparator, 0, "")
	appendMenu(hMenu, mfString, 7, "Quit TriageDeck")

	procSetForegroundWindow.Call(hwnd)
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	command, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmBottomAlign|tpmLeftAlign|tpmReturnCmd|tpmNoNotify,
		uintptr(uint32(pt.X)),
		uintptr(uint32(pt.Y)),
		0,
		hwnd,
		0,
	)
	procDestroyMenu.Call(hMenu)

	switch command {
	case 1:
		_ = OpenBrowser(opts.AppURL)
	case 2:
		_ = OpenBrowser(opts.SetupURL)
	case 3:
		if opts.OnSyncNow != nil {
			go opts.OnSyncNow()
		}
	case 4:
		current, err := IsStartupEnabled()
		if err == nil {
			_ = SetStartupEnabled(!current, "")
		}
	case 5:
		if updateStatus.ReleaseURL != "" {
			_ = OpenBrowser(updateStatus.ReleaseURL)
		}
	case 6:
		if opts.OnCheckUpdates != nil {
			go func() {
				status := opts.OnCheckUpdates(true)
				if status.Available && status.ReleaseURL != "" {
					_ = OpenBrowser(status.ReleaseURL)
				}
			}()
		}
	case 7:
		if opts.OnQuit != nil {
			opts.OnQuit()
		}
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}
