//go:build windows

package tray

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const startupRegistryPath = "Software\\Microsoft\\Windows\\CurrentVersion\\Run"
const startupValueName = "TriageDeck"

const (
	wmTrayIcon   = 0x8001
	wmTrayUpdate = 0x8002
	wmClose      = 0x0010
	wmDestroy    = 0x0002

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo            = 0x00000001
	ninBalloonUserClick = 0x0405

	imageIcon      = 1
	lrLoadFromFile = 0x00000010
	lrDefaultSize  = 0x0040

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008

	tpmBottomAlign = 0x0020
	tpmLeftAlign   = 0x0000
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080

	wmContextMenu   = 0x007B
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
)

const notifyModeRegistryPath = "Software\\TriageDeck"
const notifyModeRegistryValue = "NotifyMode"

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

type trayNotification struct {
	title string
	body  string
}

type trayState struct {
	mu                  sync.Mutex
	badgeState          string
	tooltip             string
	activeCount         int
	criticalCount       int
	pendingNotification *trayNotification
	notifyMode          NotifyMode
	nid                 *notifyIconData
	baseIcon            uintptr
	dynamicIcon         uintptr
	appliedBadge        string
	appliedTooltip      string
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

	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procLoadImageW          = user32.NewProc("LoadImageW")
	procLoadIconW           = user32.NewProc("LoadIconW")
	procDestroyIcon         = user32.NewProc("DestroyIcon")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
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

func loadNotifyMode() (NotifyMode, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, notifyModeRegistryPath, registry.QUERY_VALUE)
	if err == registry.ErrNotExist {
		return NotifyUrgent, nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(notifyModeRegistryValue)
	if err == registry.ErrNotExist {
		return NotifyUrgent, nil
	}
	if err != nil {
		return "", err
	}
	mode := NotifyMode(value)
	if !validNotifyMode(mode) {
		return NotifyUrgent, nil
	}
	return mode, nil
}

func saveNotifyMode(mode NotifyMode) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, notifyModeRegistryPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(notifyModeRegistryValue, string(mode))
}

func validNotifyMode(mode NotifyMode) bool {
	return mode == NotifyUrgent || mode == NotifyAll || mode == NotifyMuted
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

func copyUTF16(dst []uint16, value string) {
	if len(dst) == 0 {
		return
	}
	units := utf16.Encode([]rune(value))
	if len(units) >= len(dst) {
		units = units[:len(dst)-1]
		if len(units) > 0 && units[len(units)-1] >= 0xD800 && units[len(units)-1] <= 0xDBFF {
			units = units[:len(units)-1]
		}
	}
	clear(dst)
	copy(dst, units)
}

func Run(ctx context.Context, opts Options) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hIcon, err := loadIconFromBytes(IconBytes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load TriageDeck tray icon: %v\n", err)
	}
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, uintptr(0x7F00))
	}
	if hIcon == 0 {
		return fmt.Errorf("load tray icon: no icon handle returned")
	}
	defer procDestroyIcon.Call(hIcon)

	className := utf16Ptr("TriageDeckTrayWindow")
	windowTitle := utf16Ptr(opts.Title)
	moduleHandle, _, _ := procGetModuleHandleW.Call(0)

	mode, err := loadNotifyMode()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load tray notification preference: %v\n", err)
		mode = NotifyUrgent
	}
	state := &trayState{
		badgeState:     "none",
		tooltip:        opts.Tooltip,
		notifyMode:     mode,
		baseIcon:       hIcon,
		appliedBadge:   "none",
		appliedTooltip: opts.Tooltip,
	}
	callback := windows.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		return windowProc(hwnd, msg, wParam, lParam, opts, state)
	})

	wc := wndClassEx{
		CbSize:    uint32(unsafe.Sizeof(wndClassEx{})),
		WndProc:   callback,
		HInstance: moduleHandle,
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
		moduleHandle,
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
	copyUTF16(nid.SzTip[:], opts.Tooltip)
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	state.nid = &nid
	defer func() {
		if state.dynamicIcon != 0 {
			procDestroyIcon.Call(state.dynamicIcon)
		}
	}()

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

	if opts.OnPollQueue != nil {
		startQueuePoller(ctx, hwnd, opts, state)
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

func loadIconFromBytes(data []byte) (uintptr, error) {
	tempFile, err := os.CreateTemp("", "triagedeck-tray-*.ico")
	if err != nil {
		return 0, err
	}
	tempName := tempFile.Name()
	defer os.Remove(tempName)
	if _, err := tempFile.Write(data); err != nil {
		tempFile.Close()
		return 0, err
	}
	if err := tempFile.Close(); err != nil {
		return 0, err
	}
	iconPath, err := windows.UTF16FromString(tempName)
	if err != nil {
		return 0, err
	}
	icon, _, callErr := procLoadImageW.Call(
		0,
		uintptr(unsafe.Pointer(&iconPath[0])),
		imageIcon,
		0,
		0,
		lrLoadFromFile|lrDefaultSize,
	)
	if icon == 0 {
		return 0, fmt.Errorf("LoadImageW failed: %w", callErr)
	}
	return icon, nil
}

func startQueuePoller(ctx context.Context, hwnd uintptr, opts Options, state *trayState) {
	interval := opts.PollInterval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	go func() {
		tracker := &NewItemTracker{}
		poll := func() {
			snapshot := opts.OnPollQueue(ctx)
			mode := getNotifyMode(state)
			newItems := tracker.Update(snapshot.Items, mode)
			title, body := FormatNotification(newItems)
			badge := "none"
			if snapshot.ActiveCount > 0 {
				badge = "active"
				if snapshot.CriticalCount > 0 {
					badge = "critical"
				}
			}
			tooltip := FormatTooltip(opts.Tooltip, snapshot)

			state.mu.Lock()
			changed := badge != state.badgeState || tooltip != state.tooltip || title != ""
			state.badgeState = badge
			state.tooltip = tooltip
			state.activeCount = snapshot.ActiveCount
			state.criticalCount = snapshot.CriticalCount
			if title != "" {
				state.pendingNotification = &trayNotification{title: title, body: body}
			}
			state.mu.Unlock()
			if changed {
				procPostMessageW.Call(hwnd, wmTrayUpdate, 0, 0)
			}
		}

		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		poll()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
}

func getNotifyMode(state *trayState) NotifyMode {
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.notifyMode
}

func windowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr, opts Options, state *trayState) uintptr {
	switch msg {
	case wmTrayIcon:
		switch lParam {
		case wmLButtonUp, wmLButtonDblClk:
			_ = OpenBrowser(opts.AppURL)
		case ninBalloonUserClick:
			_ = OpenBrowser(opts.AppURL)
		case wmRButtonUp, wmContextMenu:
			showTrayMenu(hwnd, opts, state)
		}
	case wmTrayUpdate:
		applyTrayUpdate(state)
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

func applyTrayUpdate(state *trayState) {
	state.mu.Lock()
	badge := state.badgeState
	tooltip := state.tooltip
	activeCount := state.activeCount
	criticalCount := state.criticalCount
	notification := state.pendingNotification
	state.pendingNotification = nil
	state.mu.Unlock()

	nid := state.nid
	flags := uint32(0)
	oldHandle := nid.HIcon
	newHandle := oldHandle
	badgeChanged := badge != state.appliedBadge
	iconReady := false
	if badgeChanged {
		if badge == "none" {
			newHandle = state.baseIcon
			iconReady = true
		} else {
			iconData, err := GenerateBadgedICO(IconBytes, activeCount, criticalCount)
			if err != nil {
				fmt.Fprintf(os.Stderr, "generate badged tray icon: %v\n", err)
			} else {
				newHandle, err = loadIconFromBytes(iconData)
				if err != nil {
					fmt.Fprintf(os.Stderr, "load badged tray icon: %v\n", err)
					newHandle = oldHandle
				} else {
					iconReady = true
				}
			}
		}
		if iconReady && newHandle != oldHandle {
			nid.HIcon = newHandle
			flags |= nifIcon
		}
	}
	if tooltip != state.appliedTooltip {
		copyUTF16(nid.SzTip[:], tooltip)
		flags |= nifTip
	}
	if notification != nil {
		copyUTF16(nid.SzInfoTitle[:], notification.title)
		copyUTF16(nid.SzInfo[:], notification.body)
		nid.DwInfoFlags = niifInfo
		flags |= nifInfo
	}
	if flags == 0 {
		return
	}
	nid.UFlags = flags
	r, _, callErr := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(nid)))
	nid.UFlags = 0
	nid.DwInfoFlags = 0
	clear(nid.SzInfoTitle[:])
	clear(nid.SzInfo[:])
	if r == 0 {
		if newHandle != oldHandle {
			nid.HIcon = oldHandle
			if newHandle != state.baseIcon {
				procDestroyIcon.Call(newHandle)
			}
		}
		fmt.Fprintf(os.Stderr, "Shell_NotifyIconW(NIM_MODIFY) failed: %v\n", callErr)
		return
	}
	if badgeChanged && iconReady {
		state.appliedBadge = badge
		if newHandle != oldHandle {
			if state.dynamicIcon != 0 {
				procDestroyIcon.Call(state.dynamicIcon)
			}
			if newHandle == state.baseIcon {
				state.dynamicIcon = 0
			} else {
				state.dynamicIcon = newHandle
			}
		}
	}
	if flags&nifTip != 0 {
		state.appliedTooltip = tooltip
	}
}

func appendMenu(menu uintptr, flags uint32, id uintptr, text string) {
	textPtr, _ := windows.UTF16FromString(text)
	procAppendMenuW.Call(menu, uintptr(flags), id, uintptr(unsafe.Pointer(&textPtr[0])))
}

func showTrayMenu(hwnd uintptr, opts Options, state *trayState) {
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
	appendMenu(hMenu, mfSeparator, 0, "")
	appendMenu(hMenu, mfString, 0, "Notifications")
	mode := getNotifyMode(state)
	urgentFlags := uint32(mfString)
	allFlags := uint32(mfString)
	mutedFlags := uint32(mfString)
	switch mode {
	case NotifyAll:
		allFlags |= mfChecked
	case NotifyMuted:
		mutedFlags |= mfChecked
	default:
		urgentFlags |= mfChecked
	}
	appendMenu(hMenu, urgentFlags, 8, "Urgent Only (P1/High)")
	appendMenu(hMenu, allFlags, 9, "All New Items")
	appendMenu(hMenu, mutedFlags, 10, "Muted")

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
	case 8:
		setNotifyMode(state, NotifyUrgent)
	case 9:
		setNotifyMode(state, NotifyAll)
	case 10:
		setNotifyMode(state, NotifyMuted)
	}
}

func setNotifyMode(state *trayState, mode NotifyMode) {
	state.mu.Lock()
	state.notifyMode = mode
	state.mu.Unlock()
	if err := saveNotifyMode(mode); err != nil {
		fmt.Fprintf(os.Stderr, "save tray notification preference: %v\n", err)
	}
}
