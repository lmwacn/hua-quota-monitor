//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/lmwacn/codex-tide/assets"
)

type menuEntry struct {
	Symbol    string      `json:"symbol,omitempty"`
	Title     string      `json:"title,omitempty"`
	Tooltip   string      `json:"tooltip,omitempty"`
	Action    string      `json:"action,omitempty"`
	Separator bool        `json:"separator,omitempty"`
	Checked   bool        `json:"checked,omitempty"`
	Children  []menuEntry `json:"children,omitempty"`
}

type menuModel struct {
	Title string      `json:"title"`
	Items []menuEntry `json:"items"`
	Panel panelModel  `json:"panel"`
}

type menuController struct {
	takeover     connectionState
	preferences  preferences
	inspecting   bool
	inspectAgain bool
	notice       string
	noticeTimer  *time.Timer

	store    accountStore
	quota    quotaClient
	services menuServices
	gateway  gatewayService

	mu           sync.Mutex
	profiles     []profile
	results      map[string]quotaResult
	showBalance  bool
	refreshing   bool
	pendingAll   bool
	generation   uint64
	refreshError error
	mutating     bool
	loginCancel  context.CancelFunc
	loginDone    chan struct{}
	loginURL     string
	loginTarget  string
}

var controller *menuController

func init() { runtime.LockOSThread() }

func expandPath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	return filepath.Abs(path)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	canonical := flag.String("auth-file", "~/.codex/auth.json", "Codex 登录文件")
	root := flag.String("account-store", "~/.hua-quota", "多账号凭据和额度历史目录")
	base := flag.String("base-url", "https://chatgpt.com", "额度接口地址")
	interval := flag.Duration("interval", 60*time.Second, "主账号刷新间隔，如 60s")
	project := flag.String("project-dir", sourceProject(), "趋势面板和项目同步服务所在的项目目录")
	watch := flag.Bool("sync-local-projects", false, "退出桌面客户端后同步本地项目，切换账号时同步并重新打开")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("菜单栏不接受位置参数")
	}
	address, err := url.Parse(*base)
	if err != nil || address.User != nil || address.Host == "" || (address.Scheme != "https" &&
		(address.Scheme != "http" || (address.Hostname() != "127.0.0.1" && address.Hostname() != "::1" && address.Hostname() != "localhost"))) {
		return errors.New("额度接口地址须为 HTTPS 或本机 HTTP")
	}
	canonicalPath, err := expandPath(*canonical)
	if err != nil {
		return err
	}
	storePath, err := expandPath(*root)
	if err != nil {
		return err
	}
	store := accountStore{root: storePath, canonical: canonicalPath}
	if err := protectDirectory(store.root); err != nil {
		return err
	}
	history := quotaDatabase(filepath.Join(storePath, "usage-history.sqlite3"))
	if err := history.initialize(); err != nil {
		return err
	}
	controller = &menuController{
		services: menuServices{project: *project, auth: canonicalPath, store: storePath, base: *base, watch: *watch},
		store:    store, results: make(map[string]quotaResult), showBalance: C.show_balance() != 0,
		quota: quotaClient{base: strings.TrimRight(*base, "/"), cache: history, http: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		}},
	}
	if *project != "" {
		controller.services.project, err = expandPath(*project)
		if err != nil {
			return err
		}
	}
	if *watch {
		if _, err := controller.services.request("ready"); err != nil {
			return err
		}
	}
	bootstrapErr := store.bootstrap()
	if bootstrapErr != nil {
		displayMessage("无法添加当前账号", bootstrapErr.Error())
	}
	controller.loadGateway()
	go controller.changeConnection("inspect")
	go controller.poll(max(60*time.Second, *interval))
	icon := C.CBytes(assets.MenubarIcon)
	defer C.free(icon)
	appIcon := C.CBytes(assets.AppIcon)
	defer C.free(appIcon)
	C.run_menu(icon, C.size_t(len(assets.MenubarIcon)), appIcon, C.size_t(len(assets.AppIcon)))
	return nil
}

func (c *menuController) poll(interval time.Duration) {
	c.mu.Lock()
	c.renderLocked()
	c.mu.Unlock()
	c.refresh(true)
	regular := time.NewTicker(interval)
	defer regular.Stop()
	all := time.NewTicker(max(5*time.Minute, interval))
	defer all.Stop()
	for {
		select {
		case <-regular.C:
			c.refresh(false)
		case <-all.C:
			c.refresh(true)
		}
	}
}

func (c *menuController) refresh(all bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refreshing || c.mutating {
		c.pendingAll = c.pendingAll || all
		return
	}
	c.refreshing = true
	c.renderLocked()
	generation := c.generation
	go c.fetch(all, generation)
}

func (c *menuController) fetch(all bool, generation uint64) {
	profiles, err := c.store.profiles(true)
	results := make(map[string]quotaResult)
	if err == nil {
		c.showRecentProfiles(profiles, generation)
		target := selectedProfile(profiles)
		var group sync.WaitGroup
		var resultLock sync.Mutex
		slots := make(chan struct{}, 3)
		for _, item := range profiles {
			if !all && item.Name != target {
				continue
			}
			slots <- struct{}{}
			group.Add(1)
			go func() {
				defer group.Done()
				defer func() { <-slots }()
				result := c.quota.fetch(context.Background(), item, item.Path)
				resultLock.Lock()
				results[item.Name] = result
				resultLock.Unlock()
			}()
		}
		group.Wait()
	}
	c.mu.Lock()
	if generation == c.generation && err == nil {
		c.profiles = profiles
		for name, result := range results {
			c.results[name] = result
		}
		for name := range c.results {
			if !containsProfile(profiles, name) {
				delete(c.results, name)
			}
		}
	}
	c.refreshError = err
	c.refreshing = false
	again := c.pendingAll
	c.pendingAll = false
	c.renderLocked()
	c.mu.Unlock()
	if again {
		c.refresh(true)
	}
}

func (c *menuController) showRecentProfiles(profiles []profile, generation uint64) {
	c.mu.Lock()
	var missing []profile
	for _, item := range profiles {
		if _, exists := c.results[item.Name]; !exists {
			missing = append(missing, item)
		}
	}
	c.mu.Unlock()
	recent := make(map[string]quotaResult)
	now := time.Now()
	for _, item := range missing {
		if item.Err != nil {
			continue
		}
		key := item.ID
		if key == "" {
			key = item.Name
		}
		usage, at, err := c.quota.cache.recent(key, now)
		if err == nil && usage != nil {
			recent[item.Name] = quotaResult{Usage: usage, Windows: quotaWindows(usage), Observed: at, Cached: true}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation {
		c.profiles = profiles
		for name, result := range recent {
			c.results[name] = result
		}
		c.renderLocked()
	}
}

func selectedProfile(profiles []profile) string {
	for _, item := range profiles {
		if item.Selected {
			return item.Name
		}
	}
	if len(profiles) > 0 {
		return profiles[0].Name
	}
	return ""
}

func containsProfile(profiles []profile, name string) bool {
	for _, item := range profiles {
		if item.Name == name {
			return true
		}
	}
	return false
}

func line(title string) menuEntry { return menuEntry{Title: title} }

func action(title, name string) menuEntry { return menuEntry{Title: title, Action: name} }

func divider() menuEntry { return menuEntry{Separator: true} }

func balanceText(value float64) string {
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	formatted := fmt.Sprintf("%.2f", math.Round(value*100)/100)
	whole, fraction, _ := strings.Cut(formatted, ".")
	for at := len(whole) - 3; at > 0; at -= 3 {
		whole = whole[:at] + "," + whole[at:]
	}
	return sign + whole + "." + fraction
}

func windowText(window quotaWindow) string {
	if window.Used == nil {
		return window.Label + "：暂无"
	}
	used := int(math.Round(math.Max(0, math.Min(100, *window.Used))))
	text := fmt.Sprintf("%s：剩余 %d%%", window.Label, 100-used)
	if window.Reset != nil {
		text += " · " + time.Unix(int64(*window.Reset), 0).Format("01-02 15:04") + " 重置"
	}
	return text
}

func statusText(result quotaResult, showBalance bool) string {
	title := "—"
	if summary := summaryWindow(result.Windows, time.Now()); summary != nil && summary.Fraction != nil {
		title = summary.Remaining
	}
	balance := numeric(mapAt(result.Usage, "credits")["balance"])
	if showBalance && balance != nil && *balance > 0 {
		title += " · " + balanceText(*balance) + " 点（$" + balanceText(*balance/25) + "）"
	}
	if result.Cached {
		title += "*"
	}
	return title
}

func accountDetails(result quotaResult) []menuEntry {
	var items []menuEntry
	if plan := textAt(result.Usage, "plan_type"); plan != "" {
		items = append(items, line("套餐："+strings.ToUpper(plan)))
	}
	for _, window := range result.Windows {
		items = append(items, line(windowText(window)))
	}
	return append(items, accountSupplement(result)...)
}

func accountSupplement(result quotaResult) []menuEntry {
	var items []menuEntry
	if balance := numeric(mapAt(result.Usage, "credits")["balance"]); balance != nil {
		items = append(items, line("点数："+balanceText(*balance)+" 点（$"+balanceText(*balance/25)+"）"))
	}
	var expiry []string
	for _, value := range listAt(result.Reset, "credits") {
		credit, _ := value.(map[string]any)
		if at := textAt(credit, "expires_at"); at != "" {
			expiry = append(expiry, at)
		}
	}
	sort.Strings(expiry)
	var credits []menuEntry
	for _, at := range expiry {
		if date, err := time.Parse(time.RFC3339Nano, at); err == nil {
			at = date.Local().Format("2006-01-02 15:04")
		}
		credits = append(credits, line(at))
	}
	count := numeric(mapAt(result.Usage, "rate_limit_reset_credits")["available_count"])
	creditTitle := "重置卡"
	if count != nil {
		creditTitle = fmt.Sprintf("重置卡：%.0f 张", *count)
	} else if result.Reset != nil {
		creditTitle = fmt.Sprintf("重置卡：%d 张", len(listAt(result.Reset, "credits")))
	}
	if len(credits) == 0 {
		placeholder := "暂无可用重置卡"
		if result.Reset == nil {
			placeholder = "暂时无法获取到期时间"
		}
		credits = append(credits, line(placeholder))
	}
	items = append(items, menuEntry{Title: creditTitle, Children: credits})
	if result.Err != nil {
		title := "查询失败"
		if errors.Is(result.Err, errLoginExpired) {
			title = "需要重新授权"
		}
		items = append(items, menuEntry{Title: title, Tooltip: result.Err.Error()})
	} else if result.Usage == nil {
		items = append(items, line("额度待刷新"))
	}
	if result.Usage != nil {
		label := "更新"
		if result.Cached {
			label = "缓存"
		}
		items = append(items, line(label+"："+result.Observed.Local().Format("15:04:05")))
	}
	return items
}

func accountActions(item profile, main string, needsAuth bool) []menuEntry {
	var actions []menuEntry
	if item.Name == main {
		actions = append(actions, line("顶栏主账号"))
	} else {
		actions = append(actions, action("设为顶栏主账号", "select:"+item.Name))
	}
	if item.Active {
		actions = append(actions, line("ChatGPT 当前账号"))
	} else if !needsAuth {
		actions = append(actions, action("切换 ChatGPT 登录账号", "activate:"+item.Name))
	}
	return append(actions, action("打开账号 JSON 所在位置", "reveal:"+item.Name),
		action("重新授权…", "reauthorize:"+item.Name), action("重命名账号…", "rename:"+item.Name),
		action("删除账号…", "delete:"+item.Name))
}

func (c *menuController) renderLocked() {
	model := menuModel{Title: "—"}
	main := selectedProfile(c.profiles)
	var accounts []menuEntry
	for _, item := range c.profiles {
		result := c.results[item.Name]
		title := item.Label
		if item.Active {
			title = "✓ " + title
		}
		if result.Usage != nil {
			title += " · " + statusText(result, false)
		}
		details := accountDetails(result)
		if item.Name == main {
			model.Title = statusText(result, c.showBalance)
			model.Items = append([]menuEntry{line("顶栏主账号：" + item.Label)}, details...)
		}
		details = append(details, divider())
		details = append(details, accountActions(item, main, errors.Is(result.Err, errLoginExpired))...)
		accounts = append(accounts, menuEntry{Title: title, Children: details})
	}
	if c.refreshError != nil {
		model.Items = append(model.Items, line(c.refreshError.Error()))
	}
	if c.mutating {
		model.Items = append(model.Items, line("正在更新账号…"))
	}
	management := []menuEntry{action("添加当前账号…", "add-current"), action("从 auth.json 导入…", "import")}
	if c.loginCancel == nil {
		management = append(management, action("网页登录添加账号…", "login"),
			action("网页登录生成临时 JSON…", "temporary-login"))
	} else {
		if c.loginURL != "" {
			management = append(management, action("打开或复制授权链接…", "reopen-login"))
		}
		management = append(management, action("取消网页授权", "cancel-login"))
	}
	balance := menuEntry{Title: "菜单栏显示点数", Action: "balance", Checked: c.showBalance}
	accounts = append(accounts, divider())
	accounts = append(accounts, management...)
	model.Items = append(model.Items, divider(), routeMenu(c.gateway.routes), menuEntry{Title: "账号监控", Children: accounts},
		action("刷新所有账号", "refresh"))
	settings := []menuEntry{
		c.gatewayMenu(),
		{Title: "额度趋势", Action: "dashboard", Symbol: "chart.xyaxis.line"},
		{Title: "同步本地项目…", Action: "sync", Symbol: "arrow.triangle.2.circlepath"},
		divider(), balance, divider(), action("退出 Tide", "quit"),
	}
	model.Items = append(model.Items, settings...)
	model.Panel = c.panelModelLocked(main, management, settings)
	encoded, err := json.Marshal(model)
	if err == nil {
		withCString(string(encoded), func(value *C.char) { C.update_menu(value) })
	}
}

func withCString(value string, call func(*C.char)) {
	text := C.CString(value)
	defer C.free(unsafe.Pointer(text))
	call(text)
}

func takeCString(text *C.char) string {
	if text == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(text))
	return C.GoString(text)
}

func displayMessage(title, detail string) {
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { C.show_message(t, d) })
	})
}

func confirm(title, detail string) bool {
	var ok bool
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { ok = C.confirm_action(t, d) != 0 })
	})
	return ok
}

func ask(title, initial string) string {
	var answer string
	withCString(title, func(t *C.char) {
		withCString(initial, func(d *C.char) { answer = takeCString(C.read_text(t, d)) })
	})
	return strings.TrimSpace(answer)
}

func (c *menuController) change(work func() error) {
	c.mu.Lock()
	if c.mutating || c.loginCancel != nil {
		c.mu.Unlock()
		displayMessage("账号操作进行中", "请等待当前操作完成。")
		return
	}
	c.mutating = true
	c.generation++
	c.renderLocked()
	c.mu.Unlock()
	go func() {
		err := work()
		c.mu.Lock()
		c.mutating = false
		c.renderLocked()
		c.mu.Unlock()
		var reload reloadError
		if errors.As(err, &reload) {
			displayMessage("登录文件已更新，需确认桌面账号", err.Error())
		} else if err != nil {
			displayMessage("账号操作未完成", err.Error())
		}
		c.refresh(true)
	}()
}

func (c *menuController) activate(name string) error {
	var apps []desktopApp
	if err := json.Unmarshal([]byte(takeCString(C.desktop_apps())), &apps); err != nil {
		return errors.New("无法确认 ChatGPT 是否正在运行")
	}
	if c.services.watch {
		if len(apps) > 1 {
			return errors.New("请关闭多余的桌面实例后重试")
		}
		if _, err := c.services.request("ready"); err != nil {
			return err
		}
		if len(apps) == 1 {
			if C.quit_desktop_wait(C.int(apps[0].PID)) == 0 {
				return errors.New("桌面客户端尚未退出，已取消切换")
			}
			defer C.open_desktop()
		}
		if _, err := c.services.request("sync"); err != nil {
			return err
		}
		if len(apps) == 1 {
			return c.store.change(name, "activate", "", nil)
		}
	}
	switch len(apps) {
	case 0:
		if err := c.store.change(name, "activate", "", nil); err != nil {
			return err
		}
		C.open_desktop()
		return nil
	case 1:
		return activateInDesktop(c.store, name, apps[0], func() bool {
			return C.confirm_restart_desktop_server() != 0
		})
	default:
		return errors.New("检测到多个 ChatGPT 桌面进程，请关闭多余实例后重试")
	}
}

func (c *menuController) addFromFile(path string) {
	data, err := readRegular(path)
	if err != nil {
		displayMessage("无法导入账号", err.Error())
		return
	}
	auth, err := decodeCredentials(data)
	if err != nil {
		displayMessage("无法导入账号", err.Error())
		return
	}
	initial := auth.Email
	if initial == "" {
		initial = "Codex 账号"
	}
	if label := ask("账号显示名称", initial); label != "" {
		c.change(func() error { return c.add(label, data) })
	}
}

func (c *menuController) add(label string, data []byte) error {
	auth, err := decodeCredentials(data)
	if err != nil {
		return err
	}
	initial := suggestAlias(auth.Email)
	profiles, err := c.store.profiles(false)
	if err != nil {
		return err
	}
	alias := initial
	for i := 2; containsProfile(profiles, alias); i++ {
		alias = fmt.Sprintf("%s-%d", initial, i)
	}
	return c.store.add(alias, label, data)
}

func (c *menuController) startLogin(label, target string, temporary bool) {
	c.mu.Lock()
	if c.loginCancel != nil || c.mutating {
		c.mu.Unlock()
		displayMessage("账号操作进行中", "请等待当前操作完成。")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.loginCancel = cancel
	c.loginDone = done
	c.loginTarget = target
	c.renderLocked()
	c.mu.Unlock()
	go func() {
		defer close(done)
		defer cancel()
		data, err := webLogin(ctx, func(address string) {
			c.mu.Lock()
			c.loginURL = address
			c.renderLocked()
			c.mu.Unlock()
			withCString(address, func(text *C.char) { C.show_authorization_url(text) })
		})
		c.mu.Lock()
		c.loginCancel = nil
		c.loginDone = nil
		c.loginTarget = ""
		c.loginURL = ""
		c.renderLocked()
		c.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				displayMessage("网页授权未完成", err.Error())
			}
			return
		}
		if temporary {
			dir, err := os.MkdirTemp("", "hua-quota-auth-")
			if err == nil {
				path := filepath.Join(dir, "auth.json")
				err = writePrivate(path, data)
				if err == nil {
					withCString(path, func(text *C.char) { C.show_file(text) })
				} else {
					os.RemoveAll(dir)
				}
			}
			if err != nil {
				displayMessage("无法保存临时 JSON", err.Error())
			}
			return
		}
		c.change(func() error {
			if target != "" {
				return c.store.change(target, "reauthorize", "", data)
			}
			return c.add(label, data)
		})
	}()
}

func (c *menuController) feedback(message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.noticeTimer != nil {
		c.noticeTimer.Stop()
	}
	c.notice = message
	c.renderLocked()
	var timer *time.Timer
	timer = time.AfterFunc(4*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.noticeTimer == timer {
			c.notice = ""
			c.noticeTimer = nil
			c.renderLocked()
		}
	})
	c.noticeTimer = timer
}

func (c *menuController) checkForUpdate(version string) {
	c.feedback("正在检查更新…")
	message, err := checkRelease(version)
	if err != nil {
		c.feedback("检查更新失败：" + err.Error())
		return
	}
	c.feedback(message)
}

func (c *menuController) inspectSettings() {
	c.mu.Lock()
	if c.inspecting {
		c.inspectAgain = true
		c.mu.Unlock()
		return
	}
	c.inspecting = true
	for {
		model := c.gateway.settings.Model
		c.mu.Unlock()
		prefs := inspectPreferences(c.store, model)
		c.mu.Lock()
		if c.inspectAgain || c.gateway.settings.Model != model {
			c.inspectAgain = false
			continue
		}
		c.preferences = prefs
		c.inspecting = false
		c.renderLocked()
		c.mu.Unlock()
		return
	}
}

//export quotaMenuAction
func quotaMenuAction(value *C.char) {
	c := controller
	if c == nil {
		return
	}
	operation, name, _ := strings.Cut(C.GoString(value), ":")
	var argument string
	if operation == "check-release" {
		go c.checkForUpdate(name)
		return
	}
	if operation == "reorder" {
		argument, name = name, ""
	}
	c.mu.Lock()
	var item profile
	for _, candidate := range c.profiles {
		if candidate.Name == name {
			item = candidate
			break
		}
	}
	c.mu.Unlock()
	if name != "" && item.Name == "" {
		return
	}
	switch operation {
	case "inspect-settings":
		go c.inspectSettings()
	case "startup-on", "startup-off":
		go func() {
			if err := setStartup(operation == "startup-on"); err != nil {
				displayMessage("登录启动设置失败", err.Error())
			}
			c.inspectSettings()
		}()
	case "quit", "gateway-toggle", "takeover-on", "takeover-off", "inspect-takeover":
		go func() {
			op := operation
			switch op {
			case "takeover-on":
				op = "enable"
			case "takeover-off":
				op = "restore"
			case "inspect-takeover":
				op = "inspect"
			}
			if err := c.changeConnection(op); err != nil && op != "inspect" {
				displayMessage("Codex 接管", err.Error())
			}
		}()
	case "automatic", "round-robin", "reorder", "weight-up", "weight-down", "weighted", "gateway-mask", "privacy-off", "privacy-astrlink", "privacy-privacy-filter", "gateway-account", "gateway-profile":
		if err := c.gatewayAction(operation, item, argument); err != nil {
			displayMessage("本地网关", err.Error())
		}
	case "dashboard", "sync":
		go func() {
			reply, err := c.services.request(operation)
			if err == nil && operation == "dashboard" {
				err = exec.Command("/usr/bin/open", reply.URL).Run()
			}
			if err != nil {
				displayMessage("操作未完成", err.Error())
			} else if operation == "sync" {
				message := "没有需要更新的本地项目。"
				if reply.Changed {
					message = "已同步本地项目。"
				}
				displayMessage("本地项目同步", message)
			}
		}()
	case "refresh":
		c.refresh(true)
	case "balance":
		c.mu.Lock()
		c.showBalance = !c.showBalance
		show := C.int(0)
		if c.showBalance {
			show = 1
		}
		C.save_balance(show)
		c.renderLocked()
		c.mu.Unlock()
	case "add-current":
		c.addFromFile(c.store.canonical)
	case "import":
		if path := takeCString(C.choose_auth_file()); path != "" {
			c.addFromFile(path)
		}
	case "select":
		c.change(func() error {
			if err := c.store.change(name, "select", "", nil); err != nil {
				return err
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			for index := range c.profiles {
				c.profiles[index].Selected = c.profiles[index].Name == name
			}
			return nil
		})
	case "rename":
		if label := ask("账号显示名称", item.Label); label != "" {
			c.change(func() error { return c.store.change(name, "rename", label, nil) })
		}
	case "delete":
		if confirm("删除「"+item.Label+"」？", "将移除保存的登录凭据，历史额度会保留。") {
			c.change(func() error { return c.store.change(name, "delete", "", nil) })
		}
	case "activate":
		if !confirm("切换到「"+item.Label+"」？", c.switchMessage()) {
			return
		}
		fallthrough
	case "activate-confirmed":
		if !item.Active {
			c.change(func() error { return c.activate(name) })
		}
	case "reveal":
		withCString(item.Path, func(text *C.char) { C.show_file(text) })
	case "reauthorize":
		c.startLogin("", name, false)
	case "login":
		if label := ask("新账号显示名称", ""); label != "" {
			c.startLogin(label, "", false)
		}
	case "temporary-login":
		c.startLogin("", "", true)
	case "reopen-login":
		c.mu.Lock()
		address := c.loginURL
		if name != "" && name != c.loginTarget {
			address = ""
		}
		c.mu.Unlock()
		if address != "" {
			withCString(address, func(text *C.char) { C.show_authorization_url(text) })
		}
	case "cancel-login":
		c.mu.Lock()
		if c.loginCancel != nil {
			c.loginCancel()
		}
		c.mu.Unlock()
	}
}

func (c *menuController) switchMessage() string {
	if c.services.watch {
		return "退出客户端，同步项目后重启。"
	}
	return "Codex 重连，保留当前窗口。"
}

func (c *menuController) quitLocked() {
	done := c.loginDone
	if c.loginCancel != nil {
		c.loginCancel()
	}
	go func() {
		if done != nil {
			<-done
		}
		C.quit_menu()
	}()
}
