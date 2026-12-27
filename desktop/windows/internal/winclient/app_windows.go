//go:build windows

package winclient

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"badseed.local/desktop/internal/buildinfo"
	"badseed.local/desktop/internal/desktop"
	webview2 "github.com/jchv/go-webview2"
)

const (
	hostClassName   = "BadseedDesktopHost"
	hostTitle       = "Badseed Desktop"
	mainWindowTitle = "Badseed Desktop"
	mutexName       = `Local\BadseedDesktop.SingleInstance`
	hotkeyLabel     = "Ctrl+Alt+B"
)

const (
	cmdShow = 100 + iota
	cmdConnect
	cmdBrowser
	cmdToggleHotkey = 110 + iota
	cmdToggleTray
	cmdToggleNotify
	cmdToggleAutoStart
	cmdCheckUpdate
	cmdOpenUpdate
	cmdAbout
	cmdExit
	cmdRecentBase = 200
)

const (
	nimSetVersion      = 0x00000004
	notifyIconVersion4 = 4

	// 窗口外框最小尺寸，以及触发钳制的客户区阈值（客户区更小就跳回最小外框）。
	minWindowWidth  = 760
	minWindowHeight = 540
	minClientWidth  = 720
	minClientHeight = 480
)

var (
	activeApp *App

	hostWindowProc     = syscall.NewCallback(hostWndProc)
	mainWindowProc     = syscall.NewCallback(mainWndProc)
	origMainWindowProc uintptr
)

type updateCheckResult struct {
	info desktop.UpdateInfo
	err  error
	user bool
}

// App 是一个 Badseed Desktop 进程的全部桌面状态。
type App struct {
	onConnectPage   bool
	autoRetryOnShow bool
	quitCh          chan struct{}
	cfgPath         string
	dataDir         string
	iconPath        string
	cfg             desktop.Config

	wv              webview2.WebView
	hwnd            uintptr
	hostHWND        uintptr
	hIconBig        uintptr
	hIconSmall      uintptr
	hIconTray       uintptr
	trayAdded       bool
	hotkeyEffective bool
	quitting        bool
	endingSession   bool
	minimizedStart  bool
	connecting      bool
	connectSeq      int
	unread          int
	unreadKnown     bool
	trayHintShown   bool
	taskbarCreated  uint32

	smokePath         string
	smokeDone         bool
	smokeFailed       bool
	smokeOfflineError bool
	smokeAutoRetry    bool

	pendingUpdate *desktop.UpdateInfo

	updateMu       sync.Mutex
	updateChecking bool
	updateResult   updateCheckResult
	updateDoneFlag bool
}

// Run 是 Windows 桌面端入口，返回进程退出码。
func Run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-version", "-v":
			fmt.Printf("%s %s (%s)\n", buildinfo.AppName, buildinfo.Version, buildinfo.Commit)
			return 0
		case "--help", "-h", "/?":
			fmt.Printf("%s %s\n\n用法：badseed-desktop.exe [--minimized] [--self-check <report.json>] [--ui-smoke <report.json>] [--version]\n", buildinfo.AppName, buildinfo.Version)
			return 0
		case "--self-check":
			out := "badseed-desktop-selfcheck.json"
			if len(args) > 1 && strings.TrimSpace(args[1]) != "" {
				out = args[1]
			}
			if err := writeSelfCheckReport(out, buildSelfCheckReport()); err != nil {
				fmt.Fprintf(os.Stderr, "self-check failed: %v\n", err)
				return 1
			}
			return 0
		}
	}
	desktop.SetBuildVersion(buildinfo.Version)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	minimized := false
	smokePath := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--minimized":
			minimized = true
		case "--ui-smoke":
			if i+1 < len(args) {
				smokePath = args[i+1]
				i++
			}
		}
	}

	var cfgPath, localDir string
	var cfg desktop.Config
	mutexToUse := mutexName
	var smokeSrv *httptest.Server
	smokeURL := ""
	if smokePath != "" {
		tempDir, err := os.MkdirTemp("", "badseed-desktop-smoke-")
		if err != nil {
			fmt.Fprintf(os.Stderr, "create smoke temp dir: %v\n", err)
			return 1
		}
		defer os.RemoveAll(tempDir)
		cfgPath = filepath.Join(tempDir, "config.json")
		localDir = filepath.Join(tempDir, "local")
		if err := os.MkdirAll(localDir, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "create smoke data dir: %v\n", err)
			writeSmokeFailure(smokePath, "setup", err.Error())
			return 1
		}
		cfg = desktop.DefaultConfig()
		cfg.CloseToTray = false
		cfg.AutoCheckUpdate = false
		// 让启动流程先命中“上次服务器不可达 → 本地连接页错误提示”的离线回退，
		// 冒烟脚本确认错误提示可见后再连接测试站，从而在真实 Windows 上覆盖整条恢复路径。
		cfg.ServerURL = "http://127.0.0.1:1/"
		cfg.RecentServers = nil
		// 以 --minimized 启动，验证“自启离线 → 用户打开窗口 → 自动重试”的真实路径。
		minimized = true
		mutexToUse = fmt.Sprintf(`Local\BadseedDesktop.Smoke.%d`, os.Getpid())
		smokeSrv = newSmokeTestServer()
		smokeURL = smokeSrv.URL + "/badseed"
		defer smokeSrv.Close()
	} else {
		var err error
		cfgPath, err = desktop.ConfigPath()
		if err != nil {
			messageBox(0, hostTitle, "无法定位用户配置目录："+err.Error(), mbOK|mbIconError)
			return 1
		}
		localDir, err = desktop.LocalDataDir()
		if err != nil {
			messageBox(0, hostTitle, "无法定位用户本地数据目录："+err.Error(), mbOK|mbIconError)
			return 1
		}
		if err := os.MkdirAll(localDir, 0o700); err != nil {
			messageBox(0, hostTitle, "无法创建本地数据目录："+err.Error(), mbOK|mbIconError)
			return 1
		}
		var cfgErr error
		cfg, cfgErr = desktop.LoadConfig(cfgPath)
		if cfgErr != nil {
			// 配置损坏时备份原文件并使用默认配置，避免客户端完全无法启动。
			_ = os.Rename(cfgPath, cfgPath+".broken-"+time.Now().Format("20060102-150405"))
			cfg = desktop.DefaultConfig()
		}
	}

	app := &App{
		cfgPath:        cfgPath,
		dataDir:        localDir,
		cfg:            cfg,
		minimizedStart: minimized,
		onConnectPage:  strings.TrimSpace(cfg.ServerURL) == "",
		quitCh:         make(chan struct{}),
		taskbarCreated: registerWindowMessage("TaskbarCreated"),
		smokePath:      smokePath,
	}
	activeApp = app

	mutex, already, err := createSingleInstanceMutex(mutexToUse)
	if err != nil {
		messageBox(0, hostTitle, "初始化单实例锁失败："+err.Error(), mbOK|mbIconError)
		return 1
	}
	if already {
		if h := findHostWindow(hostClassName); h != 0 {
			allowSetForegroundForWindow(h)
			postMessage(h, wmShowMain, 0, 0)
		} else {
			messageBox(0, hostTitle, "Badseed Desktop 已经在运行，请查看系统托盘。", mbOK|mbIconInformation)
		}
		closeHandle(mutex)
		return 0
	}
	defer closeHandle(mutex)
	setAppUserModelID("Badseed.Desktop")

	if webView2RuntimeVersion() == "" {
		if smokePath != "" {
			writeSmokeFailure(smokePath, "runtime", "Microsoft Edge WebView2 Runtime 未安装")
			return 2
		}
		r := messageBox(0, hostTitle,
			"未检测到 Microsoft Edge WebView2 Runtime。\n\nBadseed Desktop 使用系统自带的 WebView2 显示界面，Windows 11 通常已内置。\n\n是否打开微软官方下载页面安装 WebView2 Runtime？",
			mbYesNo|mbIconQuestion)
		if r == idYes {
			_ = shellExecute(0, "open", webView2Download)
		}
		return 2
	}

	host, err := createHiddenHostWindow(hostClassName, hostTitle, hostWindowProc)
	if err != nil {
		messageBox(0, hostTitle, "初始化托盘窗口失败："+err.Error(), mbOK|mbIconError)
		return 1
	}
	app.hostHWND = host

	if iconPath, err := ensureIconFile(localDir); err == nil {
		app.iconPath = iconPath
		app.hIconTray = loadIconFromFile(iconPath, 16)
		if app.hIconTray == 0 {
			app.hIconTray = loadIconFromFile(iconPath, 32)
		}
		app.hIconSmall = loadIconFromFile(iconPath, 16)
		app.hIconBig = loadIconFromFile(iconPath, 32)
		if app.hIconBig == 0 {
			app.hIconBig = loadIconFromFile(iconPath, 48)
		}
	}

	wvData := filepath.Join(localDir, "WebView2")
	if err := os.MkdirAll(wvData, 0o700); err != nil {
		wvData = ""
	}
	winW, winH := cfg.WindowWidth, cfg.WindowHeight
	if winW < 960 || winH < 640 {
		winW, winH = 1280, 820
	}
	app.wv = webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  wvData,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  mainWindowTitle,
			Width:  uint(winW),
			Height: uint(winH),
			Center: true,
		},
	})
	if app.wv == nil {
		if app.smokePath != "" {
			writeSmokeFailure(app.smokePath, "webview2", "WebView2 初始化失败")
			return 1
		}
		messageBox(0, hostTitle, "WebView2 初始化失败。请确认系统已安装 Microsoft Edge WebView2 Runtime，然后重新启动 Badseed Desktop。", mbOK|mbIconError)
		return 1
	}
	app.hwnd = uintptr(app.wv.Window())
	if app.hwnd == 0 {
		messageBox(0, hostTitle, "无法创建主窗口，请检查系统显示环境。", mbOK|mbIconError)
		return 1
	}
	prev, _, _ := procSetWindowLongPtrW.Call(app.hwnd, gwlpWndProc, mainWindowProc)
	origMainWindowProc = prev
	if app.hIconBig != 0 {
		sendMessage(app.hwnd, wmSetIcon, iconBig, app.hIconBig)
	}
	if app.hIconSmall != 0 {
		sendMessage(app.hwnd, wmSetIcon, iconSmall, app.hIconSmall)
	}
	app.wv.SetSize(960, 640, webview2.HintMin)
	app.applySavedPlacement()

	if err := app.setupBridge(); err != nil {
		messageBox(0, hostTitle, "桌面桥接初始化失败："+err.Error(), mbOK|mbIconWarning)
	}
	app.wv.Init(externalLinksScript)
	app.wv.Init(unreadPollScript)
	if app.smokePath != "" {
		app.wv.Init(smokeConnectScript(smokeURL))
		time.AfterFunc(smokeTimeoutSeconds(), func() {
			app.wv.Dispatch(func() { app.failSmoke("等待连接页或 WebView2 页面加载超时") })
		})
	}

	app.addTrayIcon()
	if app.cfg.HotkeyEnabled {
		if registerHotkey(app.hostHWND) {
			app.hotkeyEffective = true
		} else {
			app.hotkeyEffective = false
		}
	}
	if app.cfg.HotkeyEnabled && !app.hotkeyEffective {
		app.balloon("快捷键不可用", "全局快捷键 "+hotkeyLabel+" 已被其他程序占用。", niifWarning)
	}

	// 启动时若已有服务器，先短暂隐藏窗口做一次带超时的健康检查：
	// 服务不可达时回到本地连接页并显示原因，避免直接落进 WebView2 的空白错误页。
	savedServer := strings.TrimSpace(app.cfg.ServerURL)
	if app.minimizedStart || savedServer != "" {
		showWindow(app.hwnd, swHide)
	}
	if savedServer != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		info, probeErr := desktop.ProbeServer(ctx, savedServer, nil)
		cancel()
		if probeErr == nil {
			if info.BaseURL != app.cfg.ServerURL {
				app.cfg.ServerURL = info.BaseURL
				_ = app.saveConfig()
			}
			app.wv.Navigate(strings.TrimRight(info.BaseURL, "/") + "/")
			app.setTitleForServer(info.BaseURL)
			if !app.minimizedStart {
				app.showMainWindow()
			}
		} else {
			msg := fmt.Sprintf("无法连接上次的服务器 %s：%v。请检查网络或更换地址后重试。", savedServer, probeErr)
			app.loadConnectPage(savedServer, msg, !app.minimizedStart)
			if app.minimizedStart {
				// 开机自启常早于网络就绪：隐藏窗口先停在错误提示；
				// 用户稍后从托盘/热键打开窗口时自动重试一次，而不是让用户手动点连接。
				app.autoRetryOnShow = true
			}
		}
	} else {
		app.loadConnectPage("", "", !app.minimizedStart)
	}
	if app.minimizedStart {
		showWindow(app.hwnd, swHide)
	} else if app.cfg.Maximized {
		showWindow(app.hwnd, swShowMaximize)
	}
	if app.cfg.AutoCheckUpdate {
		time.AfterFunc(6*time.Second, func() { app.startUpdateCheck(false) })
	}
	app.startUnreadHostPoll(30 * time.Second)
	if app.smokePath != "" {
		// 冒烟模式模拟用户稍后从托盘打开窗口，触发隐藏窗口的离线自动重试；
		// 留出 2.5 秒给隐藏页面完成加载并记录初始错误（隐藏窗口定时器最小约 1s 粒度）。
		time.AfterFunc(2500*time.Millisecond, func() {
			postMessage(app.hostHWND, wmShowMain, 0, 0)
		})
	}

	app.wv.Run()
	app.signalQuit()

	// 主循环退出后的清理。
	app.savePlacement()
	app.removeTrayIcon()
	if app.hotkeyEffective {
		unregisterHotkey(app.hostHWND)
		app.hotkeyEffective = false
	}
	if origMainWindowProc != 0 && isWindow(app.hwnd) {
		_, _, _ = procSetWindowLongPtrW.Call(app.hwnd, gwlpWndProc, origMainWindowProc)
		origMainWindowProc = 0
	}
	if app.hostHWND != 0 {
		_, _, _ = procDestroyWindow.Call(app.hostHWND)
	}
	activeApp = nil
	if app.smokePath != "" {
		if !app.smokeDone {
			app.smokeFailed = true
			writeSmokeFailure(app.smokePath, "ui-smoke", "主循环提前退出")
		}
		if app.smokeFailed {
			return 1
		}
	}
	return 0
}

func hostWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	a := activeApp
	if a == nil {
		return defaultWindowProc(hwnd, msg, wp, lp)
	}
	if a.taskbarCreated != 0 && uint32(msg) == a.taskbarCreated {
		if !a.trayAdded {
			a.addTrayIcon()
		}
		return 0
	}
	switch uint32(msg) {
	case wmTray:
		ev := uint32(lp) & 0xffff
		switch ev {
		case wmLButtonUp, wmLButtonDblClk, ninBalloonClick:
			a.showMainWindow()
		case wmRButtonUp, wmContextMenu:
			a.showTrayMenu()
		}
		return 0
	case wmHotKey:
		if wp == hotkeyID {
			a.toggleMainWindow()
			return 0
		}
	case wmShowMain:
		a.showMainWindow()
		return 0
	case wmUpdateUI:
		a.handleUpdateDone()
		return 0
	}
	return defaultWindowProc(hwnd, msg, wp, lp)
}

func mainWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	a := activeApp
	if a != nil && hwnd == a.hwnd {
		switch uint32(msg) {
		case wmClose:
			if !a.quitting && !a.endingSession && a.cfg.CloseToTray && a.trayAdded {
				a.savePlacement()
				showWindow(hwnd, swHide)
				if !a.trayHintShown {
					a.trayHintShown = true
					a.balloon("Badseed Desktop", "已收进系统托盘，按 "+hotkeyLabel+" 可随时唤出，右键托盘图标可退出。", niifInfo)
				}
				return 0
			}
			a.savePlacement()
		case wmSize:
			w := int(lp & 0xffff)
			h := int((lp >> 16) & 0xffff)
			if w > 0 && h > 0 && (w < minClientWidth || h < minClientHeight) && !isIconic(hwnd) && !isZoomed(hwnd) {
				if w < minWindowWidth {
					w = minWindowWidth
				}
				if h < minWindowHeight {
					h = minWindowHeight
				}
				resizeWindow(hwnd, w, h)
				return 0
			}
		case 0x0011: // WM_QUERYENDSESSION
			a.endingSession = true
		case 0x0016: // WM_ENDSESSION
			a.endingSession = true
			a.quitting = true
		}
	}
	return callWindowProc(origMainWindowProc, hwnd, msg, wp, lp)
}

func defaultWindowProc(hwnd, msg, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func callWindowProc(prev, hwnd, msg, wp, lp uintptr) uintptr {
	if prev == 0 {
		return defaultWindowProc(hwnd, msg, wp, lp)
	}
	r, _, _ := procCallWindowProcW.Call(prev, hwnd, msg, wp, lp)
	return r
}

func (a *App) setupBridge() error {
	bindings := []struct {
		name string
		fn   any
	}{
		{"badseedConnect", func(raw string) string {
			a.startConnect(raw)
			return ""
		}},
		{"badseedOpenExternal", func(raw string) string {
			return a.openExternalURL(raw)
		}},
		{"badseedNotifyUnread", func(count int) string {
			a.handleUnread(count)
			return ""
		}},
		{"badseedRuntimeInfo", func() string {
			return jsString(map[string]any{"base_url": strings.TrimSpace(a.cfg.ServerURL)})
		}},
	}
	if a.smokePath != "" {
		bindings = append(bindings, struct {
			name string
			fn   any
		}{"badseedSmokeLoaded", func(raw string) string {
			a.handleSmokeLoaded(raw)
			return ""
		}}, struct {
			name string
			fn   any
		}{"badseedSmokeNote", func(note string) string {
			if note == "offline-error" {
				a.smokeOfflineError = true
			}
			return ""
		}})
	}
	for _, b := range bindings {
		if err := a.wv.Bind(b.name, b.fn); err != nil {
			return fmt.Errorf("绑定 %s 失败：%w", b.name, err)
		}
	}
	return nil
}

func (a *App) handleSmokeLoaded(raw string) {
	if a.smokePath == "" || a.smokeDone {
		return
	}
	if strings.HasPrefix(raw, "error:") {
		a.failSmoke(strings.TrimPrefix(raw, "error:"))
		return
	}
	offlineFallback := false
	if strings.HasPrefix(raw, "offline-ok|") {
		offlineFallback = true
		raw = strings.TrimPrefix(raw, "offline-ok|")
	}
	a.smokeDone = true
	extra := map[string]any{
		"tray_added":         a.trayAdded,
		"hotkey_registered":  a.hotkeyEffective,
		"window_handle":      a.hwnd != 0,
		"unread_binding":     a.unreadKnown && a.unread == 1,
		"offline_fallback":   offlineFallback,
		"offline_error_seen": a.smokeOfflineError,
		"auto_retry":         a.smokeAutoRetry,
	}
	if cfg, err := desktop.LoadConfig(a.cfgPath); err == nil {
		extra["server_saved"] = cfg.ServerURL != ""
		extra["recent_saved"] = len(cfg.RecentServers) > 0
	}
	if err := writeSmokeSuccess(a.smokePath, raw, extra); err != nil {
		a.smokeFailed = true
	}
	a.exitApp()
}

func (a *App) failSmoke(msg string) {
	if a.smokePath == "" || a.smokeDone {
		return
	}
	a.smokeDone = true
	a.smokeFailed = true
	writeSmokeFailure(a.smokePath, "ui-smoke", msg)
	a.exitApp()
}

func (a *App) startConnect(raw string) {
	if a.connecting {
		return
	}
	a.connecting = true
	a.connectSeq++
	seq := a.connectSeq
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		info, err := desktop.ProbeServer(ctx, raw, nil)
		a.wv.Dispatch(func() {
			if seq != a.connectSeq {
				return
			}
			a.connecting = false
			if err != nil {
				if a.wv != nil {
					payload := jsString(map[string]any{"ok": false, "error": err.Error()})
					a.wv.Eval("window.__badseedConnectResult && window.__badseedConnectResult(" + payload + ")")
				}
				return
			}
			a.connectedTo(info)
		})
	}()
}

func (a *App) connectedTo(info desktop.ServerInfo) {
	a.onConnectPage = false
	a.cfg.ServerURL = info.BaseURL
	a.cfg.AddRecent(info.BaseURL)
	_ = a.saveConfig()
	a.unread = 0
	a.unreadKnown = false
	a.updateTrayTip()
	a.setTitleForServer(info.BaseURL)
	if a.wv == nil {
		return
	}
	a.wv.Navigate(strings.TrimRight(info.BaseURL, "/") + "/")
	a.showMainWindow()
}

func (a *App) setTitleForServer(base string) {
	label := desktop.ServerLabel(base, 48)
	setWindowText(a.hwnd, "Badseed Desktop · "+label)
}

func (a *App) confirmLeaveCurrentPage() bool {
	if a.onConnectPage || strings.TrimSpace(a.cfg.ServerURL) == "" {
		return true
	}
	r := messageBox(a.hostHWND, "切换服务器",
		"切换服务器将离开当前页面，未保存的更改可能丢失。\n\n是否继续？",
		mbYesNo|mbIconQuestion)
	return r == idYes
}

func (a *App) showConnectPage(defaultURL string) {
	a.loadConnectPage(defaultURL, "", true)
}

func (a *App) loadConnectPage(defaultURL, initialError string, show bool) {
	if a.wv == nil {
		return
	}
	a.autoRetryOnShow = false
	if strings.TrimSpace(defaultURL) == "" {
		defaultURL = strings.TrimSpace(a.cfg.ServerURL)
	}
	if defaultURL == "" {
		defaultURL = desktop.DefaultServerURL
	}
	a.onConnectPage = true
	a.connectSeq++
	a.connecting = false
	html := desktop.ConnectPageHTML(desktop.ConnectPageData{
		Version:      buildinfo.Version,
		DefaultURL:   defaultURL,
		Recent:       a.cfg.RecentServers,
		CloseToTray:  a.cfg.CloseToTray,
		Hotkey:       hotkeyLabel,
		InitialError: initialError,
	})
	a.wv.SetHtml(html)
	setWindowText(a.hwnd, mainWindowTitle)
	a.unread = 0
	a.unreadKnown = false
	a.updateTrayTip()
	if show {
		a.showMainWindow()
	}
}

func (a *App) showMainWindow() {
	if !isWindow(a.hwnd) {
		return
	}
	if isIconic(a.hwnd) {
		showWindow(a.hwnd, swRestore)
	} else if a.cfg.Maximized && !isWindowVisible(a.hwnd) {
		showWindow(a.hwnd, swShowMaximize)
	} else {
		showWindow(a.hwnd, swShow)
	}
	setForegroundWindow(a.hwnd)
	if a.wv != nil {
		a.wv.Eval("window.focus()")
	}
	if a.autoRetryOnShow {
		a.autoRetryOnShow = false
		if a.onConnectPage && strings.TrimSpace(a.cfg.ServerURL) != "" && a.wv != nil {
			if a.smokePath != "" {
				a.smokeAutoRetry = true
			}
			// 等连接页脚本完成渲染后再触发 UI 的“测试并连接”，复用同一套 busy/错误反馈。
			time.AfterFunc(350*time.Millisecond, func() {
				if a.quitting {
					return
				}
				a.wv.Dispatch(func() {
					if a.quitting || !a.onConnectPage {
						return
					}
					a.wv.Eval("window.__badseedRetry && window.__badseedRetry()")
				})
			})
		}
	}
}

func (a *App) toggleMainWindow() {
	if isWindowVisible(a.hwnd) && !isIconic(a.hwnd) && foregroundWindow() == a.hwnd {
		a.savePlacement()
		showWindow(a.hwnd, swHide)
		return
	}
	a.showMainWindow()
}

func (a *App) signalQuit() {
	if a.quitCh == nil {
		return
	}
	select {
	case <-a.quitCh:
	default:
		close(a.quitCh)
	}
}

func (a *App) exitApp() {
	a.quitting = true
	a.signalQuit()
	a.savePlacement()
	_ = a.saveConfig()
	if isWindow(a.hwnd) {
		postMessage(a.hwnd, wmClose, 0, 0)
	} else if a.hostHWND != 0 {
		_, _, _ = procDestroyWindow.Call(a.hostHWND)
	}
}

func (a *App) saveConfig() error {
	return desktop.SaveConfig(a.cfgPath, a.cfg)
}

func (a *App) persistOrWarn() {
	if err := a.saveConfig(); err != nil {
		a.balloon("保存设置失败", err.Error(), niifWarning)
	}
}

func (a *App) savePlacement() {
	if !isWindow(a.hwnd) {
		return
	}
	wp, ok := getWindowPlacement(a.hwnd)
	if !ok {
		return
	}
	w, h := wp.RcNormalPosition.Width(), wp.RcNormalPosition.Height()
	if w < 400 || h < 300 {
		return
	}
	a.cfg.WindowX = int(wp.RcNormalPosition.Left)
	a.cfg.WindowY = int(wp.RcNormalPosition.Top)
	a.cfg.WindowWidth = w
	a.cfg.WindowHeight = h
	a.cfg.Maximized = wp.ShowCmd == swShowMaximize
	_ = a.saveConfig()
}

func (a *App) applySavedPlacement() {
	// 与 WM_SIZE 的最小小窗口保持一致，否则用户把窗口缩到 800×560 保存后，
	// 下次启动会悄悄回到默认尺寸。
	if a.cfg.WindowWidth < minWindowWidth || a.cfg.WindowHeight < minWindowHeight {
		return
	}
	vx, vy := smMetric(smXVirtualScreen), smMetric(smYVirtualScreen)
	vw, vh := smMetric(smCXVirtualScreen), smMetric(smCYVirtualScreen)
	x, y, w, h := a.cfg.WindowX, a.cfg.WindowY, a.cfg.WindowWidth, a.cfg.WindowHeight
	if w < minWindowWidth {
		w = minWindowWidth
	}
	if h < minWindowHeight {
		h = minWindowHeight
	}
	if vw <= 0 || vh <= 0 {
		return
	}
	// 至少留出 120×80 像素在可见桌面内，避免显示器变化后窗口跑出屏幕。
	visible := x < vx+vw-120 && x+w > vx+120 && y < vy+vh-80 && y+h > vy+80
	if !visible {
		return
	}
	setWindowPos(a.hwnd, x, y, w, h)
}

// startUnreadHostPoll 由宿主每 30 秒触发一次页面轮询：Chromium 会对隐藏窗口的
// 页面定时器做后台节流，而宿主发起的 Eval 仍会执行，保证收进托盘时通知仍及时。
func (a *App) startUnreadHostPoll(interval time.Duration) {
	if interval <= 0 || a.wv == nil {
		return
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-a.quitCh:
				return
			case <-t.C:
				if a.quitting {
					return
				}
				a.wv.Dispatch(func() {
					if a.quitting || a.onConnectPage || a.wv == nil {
						return
					}
					a.wv.Eval("window.__badseedDesktopPollNow && window.__badseedDesktopPollNow()")
				})
			}
		}
	}()
}

func (a *App) handleUnread(count int) {
	if count < 0 {
		count = 0
	}
	if count > 999 {
		count = 999
	}
	if !a.unreadKnown {
		a.unreadKnown = true
		a.unread = count
		a.updateTrayTip()
		return
	}
	if count > a.unread && count > 0 && a.cfg.NotificationsEnabled {
		a.balloon("Badseed Desktop", fmt.Sprintf("有 %d 条新通知，点击查看。", count), niifInfo)
	}
	a.unread = count
	a.updateTrayTip()
}

func (a *App) trayTipText() string {
	if a.unread > 0 {
		return fmt.Sprintf("Badseed Desktop · %d 条未读", a.unread)
	}
	return "Badseed Desktop"
}

func (a *App) makeTrayData(flags uint32) desktop.NotifyIconData {
	var d desktop.NotifyIconData
	d.HWnd = a.hostHWND
	d.UID = 1
	d.UFlags = flags
	d.UCallbackMessage = wmTray
	d.HIcon = a.hIconTray
	desktop.CopyUTF16(d.SzTip[:], a.trayTipText())
	return d
}

func (a *App) addTrayIcon() {
	if a.hostHWND == 0 {
		return
	}
	d := a.makeTrayData(nifMessage | nifIcon | nifTip | nifShowTip)
	if !shellNotifyIcon(nimAdd, &d) {
		return
	}
	a.trayAdded = true
	ver := desktop.NotifyIconData{HWnd: a.hostHWND, UID: 1, UVersion: notifyIconVersion4}
	shellNotifyIcon(nimSetVersion, &ver)
}

func (a *App) removeTrayIcon() {
	if !a.trayAdded || a.hostHWND == 0 {
		return
	}
	d := desktop.NotifyIconData{HWnd: a.hostHWND, UID: 1}
	shellNotifyIcon(nimDelete, &d)
	a.trayAdded = false
}

func (a *App) updateTrayTip() {
	if !a.trayAdded {
		return
	}
	d := a.makeTrayData(nifTip | nifIcon | nifMessage)
	shellNotifyIcon(nimModify, &d)
}

func (a *App) balloon(title, text string, flags uint32) {
	if !a.trayAdded {
		return
	}
	d := a.makeTrayData(nifInfo | nifIcon | nifMessage)
	desktop.CopyUTF16(d.SzInfoTitle[:], title)
	desktop.CopyUTF16(d.SzInfo[:], text)
	d.DwInfoFlags = flags
	shellNotifyIcon(nimModify, &d)
}

func (a *App) showTrayMenu() {
	menu := createPopupMenu()
	if menu == 0 {
		return
	}
	defer destroyMenu(menu)
	appendMenu(menu, mfString, cmdShow, "显示 Badseed Desktop")
	appendMenu(menu, mfString, cmdConnect, "切换服务器…")
	appendMenu(menu, mfString, cmdBrowser, "在浏览器中打开")
	if len(a.cfg.RecentServers) > 0 {
		sub := createPopupMenu()
		if sub != 0 {
			current := strings.TrimSpace(a.cfg.ServerURL)
			for i, s := range a.cfg.RecentServers {
				if i >= desktop.MaxRecentServers {
					break
				}
				label := desktop.ServerLabel(s, 46)
				if !a.onConnectPage && s == current {
					label = "✓ " + label
				}
				appendMenu(sub, mfString, uintptr(cmdRecentBase+i), label)
			}
			appendMenu(menu, mfPopup, sub, "最近服务器")
		}
	}
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, checkedFlag(a.hotkeyEffective), cmdToggleHotkey, "全局快捷键 "+hotkeyLabel)
	appendMenu(menu, checkedFlag(a.cfg.CloseToTray), cmdToggleTray, "关闭窗口时收进托盘")
	appendMenu(menu, checkedFlag(a.cfg.NotificationsEnabled), cmdToggleNotify, "桌面通知（托盘气泡）")
	appendMenu(menu, checkedFlag(isAutoStartEnabled()), cmdToggleAutoStart, "开机自启（最小化到托盘）")
	if a.pendingUpdate != nil {
		appendMenu(menu, mfString, cmdOpenUpdate, "下载新版本 v"+a.pendingUpdate.Version+"…")
	} else {
		appendMenu(menu, mfString, cmdCheckUpdate, "检查更新（当前 v"+buildinfo.Version+"）")
	}
	appendMenu(menu, mfString, cmdAbout, "关于 Badseed Desktop…")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdExit, "退出 Badseed Desktop")
	cmd := trackPopupMenu(menu, a.hostHWND, getCursorPos())
	a.handleMenuCommand(cmd)
}

func checkedFlag(on bool) uintptr {
	if on {
		return mfString | mfChecked
	}
	return mfString
}

func (a *App) handleMenuCommand(cmd int) {
	switch {
	case cmd == 0:
		return
	case cmd == cmdShow:
		a.showMainWindow()
	case cmd == cmdConnect:
		if a.onConnectPage {
			a.showMainWindow()
			return
		}
		if !a.confirmLeaveCurrentPage() {
			return
		}
		a.showConnectPage("")
	case cmd == cmdBrowser:
		target := strings.TrimSpace(a.cfg.ServerURL)
		if target == "" {
			target = desktop.DefaultServerURL
		}
		a.openExternalURL(target)
	case cmd >= cmdRecentBase && cmd < cmdRecentBase+desktop.MaxRecentServers:
		idx := cmd - cmdRecentBase
		if idx < len(a.cfg.RecentServers) {
			target := a.cfg.RecentServers[idx]
			if !a.onConnectPage && strings.TrimSpace(a.cfg.ServerURL) == target {
				// 已经在当前服务器上：直接唤出窗口，不要用确认框和连接页打断当前页面。
				a.showMainWindow()
				return
			}
			if !a.confirmLeaveCurrentPage() {
				return
			}
			a.showConnectPage(target)
		}
	case cmd == cmdToggleHotkey:
		a.toggleHotkey()
	case cmd == cmdToggleTray:
		a.cfg.CloseToTray = !a.cfg.CloseToTray
		a.persistOrWarn()
	case cmd == cmdToggleNotify:
		a.cfg.NotificationsEnabled = !a.cfg.NotificationsEnabled
		a.persistOrWarn()
		if a.cfg.NotificationsEnabled {
			a.balloon("Badseed Desktop", "桌面通知已开启。", niifInfo)
		}
	case cmd == cmdToggleAutoStart:
		was := isAutoStartEnabled()
		if err := setAutoStart(!was); err != nil {
			a.balloon("开机自启设置失败", err.Error(), niifWarning)
			return
		}
		if !was {
			a.balloon("Badseed Desktop", "已开启开机自启：登录后将最小化到系统托盘。", niifInfo)
		} else {
			a.balloon("Badseed Desktop", "已关闭开机自启。", niifInfo)
		}
	case cmd == cmdCheckUpdate:
		a.startUpdateCheck(true)
	case cmd == cmdOpenUpdate:
		a.openUpdatePage()
	case cmd == cmdAbout:
		a.showAboutDialog()
	case cmd == cmdExit:
		a.exitApp()
	}
}

func (a *App) showAboutDialog() {
	runtime := webView2RuntimeVersion()
	if runtime == "" {
		runtime = "未检测到"
	}
	text := fmt.Sprintf("Badseed Desktop v%s\n提交：%s\n\nWebView2 Runtime：%s\n配置目录：%s\n数据目录：%s\n\n默认站点：%s", buildinfo.Version, buildinfo.Commit, runtime, a.cfgPath, a.dataDir, desktop.DefaultServerURL)
	messageBox(a.hostHWND, "关于 Badseed Desktop", text, mbOK|mbIconInformation)
}

func (a *App) toggleHotkey() {
	if a.hotkeyEffective {
		unregisterHotkey(a.hostHWND)
		a.hotkeyEffective = false
		a.cfg.HotkeyEnabled = false
		a.persistOrWarn()
		return
	}
	if registerHotkey(a.hostHWND) {
		a.hotkeyEffective = true
		a.cfg.HotkeyEnabled = true
		a.persistOrWarn()
		return
	}
	a.balloon("快捷键不可用", hotkeyLabel+" 已被其他程序占用，请关闭冲突程序后重试。", niifWarning)
}

func allowedExternalURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 4096 {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") {
		return s
	}
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return s
	}
	if !strings.Contains(s, ":") {
		if u, err := desktop.NormalizeServerURL(s); err == nil {
			return u
		}
	}
	return ""
}

func (a *App) openExternalURL(raw string) string {
	target := allowedExternalURL(raw)
	if target == "" {
		return jsString(map[string]any{"ok": false, "error": "地址无效，请输入 http(s) 地址。"})
	}
	if err := shellExecute(a.hostHWND, "open", target); err != nil {
		return jsString(map[string]any{"ok": false, "error": "调用系统浏览器失败：" + err.Error()})
	}
	return jsString(map[string]any{"ok": true})
}

func (a *App) startUpdateCheck(user bool) {
	a.updateMu.Lock()
	if a.updateChecking {
		a.updateMu.Unlock()
		if user {
			a.balloon("Badseed Desktop", "正在检查更新，请稍候…", niifInfo)
		}
		return
	}
	a.updateChecking = true
	a.updateMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		info, err := desktop.CheckUpdate(ctx, nil, desktop.DefaultReleasesAPI, buildinfo.Version)
		a.updateMu.Lock()
		a.updateResult = updateCheckResult{info: info, err: err, user: user}
		a.updateDoneFlag = true
		a.updateChecking = false
		a.updateMu.Unlock()
		postMessage(a.hostHWND, wmUpdateUI, 0, 0)
	}()
}

func (a *App) handleUpdateDone() {
	a.updateMu.Lock()
	if !a.updateDoneFlag {
		a.updateMu.Unlock()
		return
	}
	res := a.updateResult
	a.updateDoneFlag = false
	a.updateMu.Unlock()

	if res.err != nil {
		if res.user {
			messageBox(a.hostHWND, "检查更新", "检查更新失败："+res.err.Error(), mbOK|mbIconWarning)
		}
		return
	}
	info := res.info
	if !info.Available {
		if res.user {
			messageBox(a.hostHWND, "检查更新", fmt.Sprintf("当前已是最新版本 v%s。", buildinfo.Version), mbOK|mbIconInformation)
		}
		return
	}
	a.pendingUpdate = &info
	if !res.user && a.cfg.LastNotifiedUpdate == info.Version {
		return
	}
	a.cfg.LastNotifiedUpdate = info.Version
	_ = a.saveConfig()
	if res.user {
		r := messageBox(a.hostHWND, "发现新版本",
			fmt.Sprintf("发现 Badseed Desktop 新版本 v%s（当前 v%s）。\n\n是否打开 GitHub Release 下载页面？", info.Version, buildinfo.Version),
			mbYesNo|mbIconQuestion)
		if r == idYes {
			a.openUpdatePage()
		}
		return
	}
	a.balloon("Badseed Desktop 有新版本", fmt.Sprintf("发现 v%s，点击托盘菜单中的下载项获取更新。", info.Version), niifInfo)
}

func (a *App) openUpdatePage() {
	if a.pendingUpdate == nil {
		return
	}
	target := a.pendingUpdate.URL
	if target == "" {
		target = a.pendingUpdate.AssetURL
	}
	a.openExternalURL(target)
}
