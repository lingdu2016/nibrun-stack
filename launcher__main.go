// 按需启动器:访问时启动,闲置停止,内存超限时停掉最久没用的组。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/template"
	"time"
)

type Config struct {
	ListenDefault string `json:"listenDefault"`
	SharedDir     string `json:"sharedDir"`
	// 这些路径由启动器直接回复一段"自我注销"的 Service Worker 脚本。
	// ntfy 的网页端总会在 /sw.js 注册一个管辖整个站点的 Service Worker,
	// 会让根路径上别的项目(如 Slash)的页面被替换成 ntfy。
	KillServiceWorkers []string          `json:"killServiceWorkers"`
	Defaults           map[string]string `json:"defaults"`
	Limits             struct {
		TotalMB              int  `json:"totalMB"`
		IdleSeconds          int  `json:"idleSeconds"`
		StartTimeoutSeconds  int  `json:"startTimeoutSeconds"`
		StopGraceSeconds     int  `json:"stopGraceSeconds"`
		CrashLimit           int  `json:"crashLimit"`
		CrashWindowSeconds   int  `json:"crashWindowSeconds"`
		CrashCooldownSeconds int  `json:"crashCooldownSeconds"`
		AllowSingleOverLimit bool `json:"allowSingleOverLimit"`
	} `json:"limits"`
	Groups map[string]struct {
		MemoryMB int `json:"memoryMB"`
	} `json:"groups"`
	Projects []*Service `json:"projects"`
}

type CronJob struct {
	Schedule string            `json:"schedule"` // 标准五段 Cron 表达式
	Bin      string            `json:"bin"`      // 可选;相对路径以 apps/<项目名>/ 为基准
	Args     []string          `json:"args"`
	Env      map[string]string `json:"env"`
}

type Service struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Group   string   `json:"group"`
	Port    int      `json:"port"`
	Route   string   `json:"route"`
	Routes  []string `json:"routes"`  // 额外路径;以 "=" 开头表示精确匹配(如 "=/")
	Bin     string   `json:"bin"`     // apps/<名称>/ 下的可执行文件,默认与项目同名
	Workdir string   `json:"workdir"` // "app" 表示在程序目录运行,默认在 data/<名称>
	// 转发前去掉 route 前缀(项目本身不支持子路径,但网页资源用相对路径时可用)
	StripPrefix bool `json:"stripPrefix"`
	// 这些环境变量如果写成了带路径的网址(如 https://域名/app),自动只保留 https://域名
	OriginOnlyEnv []string `json:"originOnlyEnv"`
	// 项目把部分接口写死在根路径(如 /api)时:来源页面在 prefix 下的请求,按 paths 转给本项目
	ViaReferer *struct {
		Prefix string   `json:"prefix"`
		Paths  []string `json:"paths"`
	} `json:"viaReferer"`
	Wake       []string          `json:"wake"`   // 为空表示路由下任何路径都可唤醒
	Ignore     []string          `json:"ignore"` // 长轮询等:不唤醒、不算活动
	RequireEnv map[string]int    `json:"requireEnv"`
	Args       []string          `json:"args"`
	Env        map[string]string `json:"env"`
	Dirs       []string          `json:"dirs"`
	Symlinks   map[string]string `json:"symlinks"`
	Templates  map[string]string `json:"templates"`
	// files:项目目录里的名字 -> 共享目录 files/ 下的子目录(由 File Browser 统一管理)
	Files        map[string]string `json:"files"`
	IgnoreRegex  []string          `json:"ignoreRegex"`  // 同 ignore,按正则匹配
	WakeWithAuth bool              `json:"wakeWithAuth"` // 带认证信息的请求也可唤醒
	PostStart    [][]string        `json:"postStart"`    // 项目就绪后执行的命令(如创建账号)
	Cron         []CronJob         `json:"cron"`         // 可选定时任务;由启动器统一注册
	CronOnly     bool              `json:"cronOnly"`     // 仅执行 Cron,不注册 HTTP 服务

	group    *Group
	ignoreRe []*regexp.Regexp
	proxy    *httputil.ReverseProxy
	cmd      *exec.Cmd // 以下字段由 mu 保护
	done     chan struct{}
	ready    bool
	crashes  []time.Time
	blocked  time.Time
}

type Group struct {
	name     string
	memoryMB int
	members  []*Service
	active   int
	last     time.Time
	stopping bool
	pending  *attempt
}

type attempt struct {
	done chan struct{}
	err  error
}

var (
	cfg        Config
	root, data string
	mu         sync.Mutex // 保护状态
	opMu       sync.Mutex // 启停操作串行执行
	groups     []*Group
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// 由模板生成的配置(可能含密码)放这里,每次启动重新生成,不写进持久化目录。
func runDir() string { return env("RUN_DIR", filepath.Join(os.TempDir(), "launcher")) }

func shared() string {
	d := cfg.SharedDir
	if d == "" {
		d = "files"
	}
	return filepath.Join(data, d)
}

// -check:只检查配置和程序文件,不启动任何项目。
func check() []string {
	var errs []string
	ports, routes := map[int]string{}, map[string]string{}
	for _, p := range cfg.Projects {
		if p.Name == "" || strings.ContainsAny(p.Name, "/ .") {
			errs = append(errs, fmt.Sprintf("项目名不合法: %q", p.Name))
			continue
		}
		if !p.Enabled {
			continue
		}
		if p.CronOnly && len(p.Cron) == 0 {
			errs = append(errs, fmt.Sprintf("%s: cronOnly 项目至少需要一个 Cron 任务", p.Name))
		}
		if !p.CronOnly {
			g := p.Group
			if g == "" {
				g = p.Name
			}
			if cfg.Groups[g].MemoryMB <= 0 {
				errs = append(errs, fmt.Sprintf("%s:请在 groups 里登记 %q 的 memoryMB", p.Name, g))
			}
			if p.Port < 1024 || p.Port > 65535 {
				errs = append(errs, fmt.Sprintf("%s:端口 %d 不合法", p.Name, p.Port))
			}
			if o, dup := ports[p.Port]; dup {
				errs = append(errs, fmt.Sprintf("%s 与 %s 端口重复: %d", p.Name, o, p.Port))
			}
			ports[p.Port] = p.Name
			for _, r := range append([]string{p.Route}, p.Routes...) {
				_, pat := splitRoute(r)
				if !strings.HasPrefix(strings.TrimLeft(pat, "=~"), "/") {
					errs = append(errs, fmt.Sprintf("%s:路径 %q 必须以 /、=/ 或 ~/ 开头", p.Name, r))
				}
				if o, dup := routes[r]; dup {
					errs = append(errs, fmt.Sprintf("%s 与 %s 路径重复: %s", p.Name, o, r))
				}
				routes[r] = p.Name
			}
			if st, err := os.Stat(p.binPath()); err != nil || st.Mode()&0o111 == 0 {
				errs = append(errs, fmt.Sprintf("%s:找不到可执行文件 %s", p.Name, p.binPath()))
			}
			for _, expr := range p.IgnoreRegex {
				if _, err := regexp.Compile(expr); err != nil {
					errs = append(errs, fmt.Sprintf("%s:正则错误 %q", p.Name, expr))
				}
			}
			for src := range p.Templates {
				if _, err := template.New(src).Funcs(template.FuncMap{"env": os.Getenv, "q": func(string) string { return "" }}).ParseFiles(filepath.Join(root, "config", src)); err != nil {
					errs = append(errs, fmt.Sprintf("%s:模板 %s 有错误: %v", p.Name, src, err))
				}
			}
		}
		for i, job := range p.Cron {
			if err := validateCronSchedule(job.Schedule); err != nil {
				errs = append(errs, fmt.Sprintf("%s:cron[%d]: %v", p.Name, i, err))
				continue
			}
			bin := cronBinPath(p, job)
			if st, err := os.Stat(bin); err != nil || st.Mode()&0o111 == 0 {
				errs = append(errs, fmt.Sprintf("%s:cron[%d] 找不到可执行文件 %s", p.Name, i, bin))
			}
		}
	}
	return errs
}

func expand(v string) string {
	return os.Expand(v, func(k string) string {
		switch k {
		case "DATA":
			return data
		case "RUN":
			return runDir()
		}
		return os.Getenv(k)
	})
}

func (s *Service) environ() []string {
	e := os.Environ()
	for k, v := range s.Env {
		e = append(e, k+"="+expand(v))
	}
	for _, k := range s.OriginOnlyEnv {
		v := os.Getenv(k)
		if sv, ok := s.Env[k]; ok {
			v = expand(sv)
		}
		if u, err := url.Parse(strings.TrimSpace(v)); err == nil && u.Scheme != "" && u.Host != "" {
			e = append(e, k+"="+u.Scheme+"://"+u.Host)
		}
	}
	return e
}

func seconds(n int) time.Duration { return time.Duration(n) * time.Second }

// 小型虚拟机上取整机用量;在大宿主机的容器里改为累加本容器进程的 RSS。
func usedMB() int {
	var total, avail int
	b, _ := os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	if total > 0 && total <= 1024*1024 {
		return (total - avail) / 1024
	}
	pages := 0
	files, _ := filepath.Glob("/proc/[0-9]*/statm")
	for _, p := range files {
		s, err := os.ReadFile(p)
		if f := strings.Fields(string(s)); err == nil && len(f) > 1 {
			n, _ := strconv.Atoi(f[1])
			pages += n
		}
	}
	return pages * os.Getpagesize() / 1024 / 1024
}

// 调用时需持有 mu。
func (g *Group) alive() bool {
	for _, s := range g.members {
		if s.cmd != nil {
			return true
		}
	}
	return false
}

// 找出最久没访问且不忙的组,并标记为正在停止。
func pickVictim(except *Group) *Group {
	mu.Lock()
	defer mu.Unlock()
	var v *Group
	for _, g := range groups {
		if g != except && g.alive() && g.active == 0 && (v == nil || g.last.Before(v.last)) {
			v = g
		}
	}
	if v != nil {
		v.stopping = true
	}
	return v
}

// 调用时需持有 opMu,且 g.stopping 已为 true。
func stopGroup(g *Group, why string) {
	mu.Lock()
	var cmds []*exec.Cmd
	var dones []chan struct{}
	for _, s := range g.members {
		if s.cmd != nil {
			cmds, dones = append(cmds, s.cmd), append(dones, s.done)
		}
	}
	mu.Unlock()
	log.Printf("停止 %s(%s)", g.name, why)
	for _, c := range cmds {
		syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
	}
	deadline := time.After(seconds(cfg.Limits.StopGraceSeconds))
	for i, d := range dones {
		select {
		case <-d:
		case <-deadline:
			for _, c := range cmds[i:] {
				syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
			}
			<-d
		}
	}
	mu.Lock()
	g.stopping = false
	mu.Unlock()
}

func makeRoom(g *Group, canEvict bool) error {
	for {
		used := usedMB()
		if used+g.memoryMB <= cfg.Limits.TotalMB {
			return nil
		}
		mu.Lock()
		others, busy := 0, 0
		for _, o := range groups {
			if o != g && o.alive() {
				others++
				if o.active > 0 {
					busy++
				}
			}
		}
		mu.Unlock()
		info := fmt.Sprintf("已用 %d MB + 需要 %d MB > 上限 %d MB", used, g.memoryMB, cfg.Limits.TotalMB)
		switch {
		case others == 0 && cfg.Limits.AllowSingleOverLimit:
			log.Printf("警告:%s,没有别的项目可停,仍然启动 %s", info, g.name)
			return nil
		case others == 0:
			return fmt.Errorf("内存不足:%s", info)
		case busy == others:
			return fmt.Errorf("其他项目正在使用中,请稍后再试")
		case !canEvict:
			return fmt.Errorf("内存不足,请刷新页面后再操作")
		}
		if v := pickVictim(g); v != nil {
			stopGroup(v, "给 "+g.name+" 腾内存")
		}
	}
}

func prepare(s *Service) error {
	for k, n := range s.RequireEnv {
		if len(os.Getenv(k)) < n {
			return fmt.Errorf("请设置环境变量 %s(至少 %d 位)", k, n)
		}
	}
	dir := filepath.Join(data, s.Name)
	for _, d := range append([]string{"."}, s.Dirs...) {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return err
		}
	}
	for name, sub := range s.Files {
		if err := os.MkdirAll(filepath.Join(shared(), sub), 0o755); err != nil {
			return err
		}
		link := filepath.Join(dir, name)
		if _, err := os.Lstat(link); os.IsNotExist(err) {
			rel, _ := filepath.Rel(dir, filepath.Join(shared(), sub))
			if err := os.Symlink(rel, link); err != nil {
				return err
			}
		}
	}
	for name, target := range s.Symlinks {
		link := filepath.Join(dir, name)
		if _, err := os.Lstat(link); os.IsNotExist(err) {
			if err := os.Symlink(target, link); err != nil {
				return err
			}
		}
	}
	funcs := template.FuncMap{"env": os.Getenv,
		"q": func(v string) string { b, _ := json.Marshal(v); return string(b) }}
	for src, dst := range s.Templates {
		t, err := template.New(src).Funcs(funcs).ParseFiles(filepath.Join(root, "config", src))
		if err != nil {
			return err
		}
		var out bytes.Buffer
		if err := t.Execute(&out, map[string]string{"Data": data, "Shared": shared()}); err != nil {
			return err
		}
		out2 := filepath.Join(runDir(), s.Name, dst)
		if err := os.MkdirAll(filepath.Dir(out2), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(out2, out.Bytes(), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func spawn(s *Service) (bool, error) {
	mu.Lock()
	running, blocked := s.cmd != nil, time.Now().Before(s.blocked)
	mu.Unlock()
	if running || blocked {
		return false, nil
	}
	if err := prepare(s); err != nil {
		return false, err
	}
	var args []string
	for _, a := range s.Args {
		args = append(args, expand(a))
	}
	c := exec.Command(s.binPath(), args...)
	c.Dir = s.workDir()
	c.Env = s.environ()
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	log.Printf("启动 %s", s.Name)
	if err := c.Start(); err != nil {
		return false, err
	}
	// 内存耗尽时让系统优先结束子项目,保住启动器。
	os.WriteFile(fmt.Sprintf("/proc/%d/oom_score_adj", c.Process.Pid), []byte("500"), 0o644)
	done := make(chan struct{})
	mu.Lock()
	s.cmd, s.done, s.ready = c, done, false
	mu.Unlock()
	go func() {
		err := c.Wait()
		mu.Lock()
		defer mu.Unlock()
		s.cmd, s.ready = nil, false
		if !s.group.stopping {
			now := time.Now()
			recent := []time.Time{now}
			for _, t := range s.crashes {
				if now.Sub(t) < seconds(cfg.Limits.CrashWindowSeconds) {
					recent = append(recent, t)
				}
			}
			s.crashes = recent
			log.Printf("%s 异常退出: %v", s.Name, err)
			if len(recent) >= cfg.Limits.CrashLimit {
				s.blocked = now.Add(seconds(cfg.Limits.CrashCooldownSeconds))
				s.crashes = nil
				log.Printf("%s 连续崩溃,暂停重试", s.Name)
			}
		}
		close(done)
	}()
	return true, nil
}

func postStart(s *Service) {
	for _, argv := range s.PostStart {
		var args []string
		for _, a := range argv {
			args = append(args, expand(a))
		}
		c := exec.Command(s.binPath(), args...)
		c.Dir, c.Env = s.workDir(), s.environ()
		if out, err := c.CombinedOutput(); err != nil {
			log.Printf("%s 初始化命令失败: %v %s", s.Name, err, strings.TrimSpace(string(out)))
		}
	}
}

func waitReady(s *Service) error {
	mu.Lock()
	c, done, ready := s.cmd, s.done, s.ready
	mu.Unlock()
	if c == nil || ready {
		return nil
	}
	end := time.Now().Add(seconds(cfg.Limits.StartTimeoutSeconds))
	for time.Now().Before(end) {
		select {
		case <-done:
			return fmt.Errorf("%s 启动失败,请看日志", s.Name)
		default:
		}
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(s.Port), time.Second); err == nil {
			conn.Close()
			mu.Lock()
			s.ready = s.cmd == c
			mu.Unlock()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	return fmt.Errorf("%s 启动超时", s.Name)
}

func startGroup(g *Group, canEvict bool) error {
	opMu.Lock()
	defer opMu.Unlock()
	mu.Lock()
	alive := g.alive()
	g.last = time.Now()
	mu.Unlock()
	if !alive {
		if err := makeRoom(g, canEvict); err != nil {
			return err
		}
	}
	// 某个成员失败不影响组里其他成员。
	var first error
	for _, s := range g.members {
		started, err := spawn(s)
		if err == nil {
			err = waitReady(s)
		}
		if err == nil && started {
			postStart(s)
		}
		if err != nil {
			log.Print(err)
			if first == nil {
				first = err
			}
		}
	}
	mu.Lock()
	g.last = time.Now()
	mu.Unlock()
	return first
}

func ensure(g *Group, canEvict bool) *attempt {
	mu.Lock()
	defer mu.Unlock()
	if g.pending != nil {
		return g.pending
	}
	a := &attempt{done: make(chan struct{})}
	g.pending = a
	go func() {
		a.err = startGroup(g, canEvict)
		mu.Lock()
		g.pending = nil
		mu.Unlock()
		close(a.done)
	}()
	return a
}

func under(path, prefix string) bool {
	if prefix == "/" {
		return path == "/"
	}
	base := strings.TrimSuffix(prefix, "/")
	return path == base || strings.HasPrefix(path, base+"/")
}

func routeMatch(route, path string) bool {
	if strings.HasPrefix(route, "=") {
		return path == route[1:]
	}
	if strings.HasPrefix(route, "~") {
		return strings.HasPrefix(path, route[1:])
	}
	if route == "/" {
		return true
	}
	base := strings.TrimSuffix(route, "/")
	return path == base || strings.HasPrefix(path, base+"/")
}

type entry struct {
	route   string   // 路径写法,不含方法部分
	methods []string // 为空表示不限方法
	svc     *Service
}

// 路径可写成 "@POST,PUT:=/":只有这些方法的请求才匹配。
func splitRoute(raw string) ([]string, string) {
	if strings.HasPrefix(raw, "@") {
		if i := strings.Index(raw, ":"); i > 0 {
			return strings.Split(raw[1:i], ","), raw[i+1:]
		}
	}
	return nil, raw
}

func (e entry) methodOK(m string) bool {
	if len(e.methods) == 0 {
		return true
	}
	for _, x := range e.methods {
		if strings.EqualFold(x, m) {
			return true
		}
	}
	return false
}

// 精确匹配最优先,其次路径越长越优先,"/" 兜底。
func buildEntries(services []*Service) []entry {
	var es []entry
	for _, s := range services {
		for _, r := range append([]string{s.Route}, s.Routes...) {
			if r != "" {
				m, pat := splitRoute(r)
				es = append(es, entry{pat, m, s})
			}
		}
	}
	sort.SliceStable(es, func(i, j int) bool {
		// 限定了方法的条目最优先,其次精确匹配,其次路径越长越优先
		if ci, cj := len(es[i].methods) > 0, len(es[j].methods) > 0; ci != cj {
			return ci
		}
		ei, ej := strings.HasPrefix(es[i].route, "="), strings.HasPrefix(es[j].route, "=")
		if ei != ej {
			return ei
		}
		return len(es[i].route) > len(es[j].route)
	})
	return es
}

func (s *Service) workDir() string {
	if s.Workdir == "app" {
		return filepath.Join(root, "apps", s.Name)
	}
	return filepath.Join(data, s.Name)
}

func (s *Service) binPath() string {
	b := s.Bin
	if b == "" {
		b = s.Name
	}
	if filepath.IsAbs(b) {
		return b
	}
	return filepath.Join(root, "apps", s.Name, b)
}

func match(list []string, path string) bool {
	for _, p := range list {
		if under(path, p) {
			return true
		}
	}
	return false
}

func refererPath(r *http.Request) string {
	ref := r.Header.Get("Referer")
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	return u.Path
}

func page(w http.ResponseWriter, msg string, refresh int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", strconv.Itoa(refresh))
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprintf(w, `<meta http-equiv="refresh" content="%d"><meta name="viewport" content="width=device-width"><p>%s</p>`, refresh, html.EscapeString(msg))
}

const killSW = `// 由启动器提供:注销旧的 Service Worker,避免它接管整个站点
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    const keys = await caches.keys();
    await Promise.all(keys.map((k) => caches.delete(k)));
    await self.registration.unregister();
    const clients = await self.clients.matchAll({ type: 'window' });
    clients.forEach((c) => c.navigate(c.url));
  })());
});
`

func serve(entries []entry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && match(cfg.KillServiceWorkers, path) {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte(killSW))
			return
		}
		// 图标、爬虫之类的请求从不唤醒项目。
		quiet := path == "/favicon.ico" || path == "/robots.txt" || strings.HasPrefix(path, "/.well-known/") || strings.HasPrefix(path, "/apple-touch-icon")
		var s *Service
		if ref := refererPath(r); ref != "" {
			for _, e := range entries {
				if v := e.svc.ViaReferer; v != nil && strings.HasPrefix(ref, v.Prefix) && match(v.Paths, path) {
					s = e.svc
					break
				}
			}
		}
		if s == nil {
			for _, e := range entries {
				if e.methodOK(r.Method) && routeMatch(e.route, path) {
					s = e.svc
					if s.StripPrefix && e.route == s.Route && e.route != "/" && !strings.HasPrefix(e.route, "=") && !strings.HasPrefix(e.route, "~") {
						base := strings.TrimSuffix(e.route, "/")
						if path == base {
							http.Redirect(w, r, base+"/", http.StatusTemporaryRedirect)
							return
						}
						r.URL.Path = strings.TrimPrefix(path, base)
						r.URL.RawPath = ""
					}
					break
				}
			}
		}
		if s == nil {
			http.NotFound(w, r)
			return
		}
		g := s.group
		quiet = quiet || match(s.Ignore, path)
		// 订阅长连接不唤醒、不算活动;但带 poll=1 的是一次性查询(手机下拉刷新),要正常唤醒。
		if q := r.URL.Query().Get("poll"); q != "1" && q != "true" {
			for _, re := range s.ignoreRe {
				if r.Method == http.MethodGet && re.MatchString(path) {
					quiet = true
				}
			}
		}
		mode := r.Header.Get("Sec-Fetch-Mode")
		navigate := mode == "navigate" || (mode == "" && r.Method == "GET" && strings.Contains(r.Header.Get("Accept"), "text/html"))
		canEvict := navigate || mode == "" // 打开页面或客户端请求;网页后台请求不行
		for tries := 0; ; tries++ {
			mu.Lock()
			if s.ready && !g.stopping {
				if !quiet {
					g.active++
					g.last = time.Now()
				}
				mu.Unlock()
				if !quiet {
					defer func() {
						mu.Lock()
						g.active--
						g.last = time.Now()
						mu.Unlock()
					}()
				}
				s.proxy.ServeHTTP(w, r)
				return
			}
			blocked := time.Now().Before(s.blocked)
			mu.Unlock()
			if blocked {
				page(w, s.Name+" 连续崩溃,几分钟后再试", 60)
				return
			}
			authed := s.WakeWithAuth && (r.Header.Get("Authorization") != "" || r.URL.Query().Get("auth") != "")
			if quiet || (len(s.Wake) > 0 && !match(s.Wake, path) && !authed) {
				http.Error(w, "not running", http.StatusServiceUnavailable)
				return
			}
			if tries > 1 {
				page(w, s.Name+" 暂时无法启动", 10)
				return
			}
			a := ensure(g, canEvict)
			wait := seconds(cfg.Limits.StartTimeoutSeconds)
			if navigate {
				wait = time.Second
			}
			select {
			case <-a.done:
				mu.Lock()
				ok := s.ready
				mu.Unlock()
				if a.err != nil && !ok {
					page(w, a.err.Error(), 10)
					return
				}
			case <-time.After(wait):
				page(w, s.Name+" 启动中…", 2)
				return
			case <-r.Context().Done():
				return
			}
		}
	}
}

// 闲置停止,以及运行中的内存监控。
func monitor() {
	for range time.Tick(10 * time.Second) {
		opMu.Lock()
		for _, g := range groups {
			mu.Lock()
			idle := g.alive() && g.active == 0 && time.Since(g.last) >= seconds(cfg.Limits.IdleSeconds)
			g.stopping = g.stopping || idle
			mu.Unlock()
			if idle {
				stopGroup(g, "闲置")
			}
		}
		if used := usedMB(); used > cfg.Limits.TotalMB {
			mu.Lock()
			n := 0
			for _, g := range groups {
				if g.alive() {
					n++
				}
			}
			mu.Unlock()
			var v *Group
			if n > 1 {
				v = pickVictim(nil)
			}
			if v != nil {
				stopGroup(v, fmt.Sprintf("内存 %d MB 超限", used))
			} else if n > 0 {
				log.Printf("内存 %d MB 超过 %d MB,当前没有可停的组", used, cfg.Limits.TotalMB)
			}
		}
		opMu.Unlock()
	}
}

// ---- Cron 验证(设置环境变量 CRON_TEST=1 时才启用) ----

func describePath(p string) string {
	linfo, err := os.Lstat(p)
	if err != nil {
		return fmt.Sprintf("不存在(%v)", err)
	}
	mode := linfo.Mode()
	uid := uint32(0)
	gid := uint32(0)
	if st, ok := linfo.Sys().(*syscall.Stat_t); ok {
		uid, gid = st.Uid, st.Gid
	}
	info := fmt.Sprintf("mode=%v(%#o) uid=%d gid=%d", mode, mode.Perm(), uid, gid)
	if mode&os.ModeSymlink != 0 {
		link, _ := os.Readlink(p)
		target, _ := filepath.EvalSymlinks(p)
		info += fmt.Sprintf(" link=%q -> %q", link, target)
		if tinfo, err := os.Stat(p); err == nil {
			tuid, tgid := uint32(0), uint32(0)
			if tst, ok := tinfo.Sys().(*syscall.Stat_t); ok {
				tuid, tgid = tst.Uid, tst.Gid
			}
			info += fmt.Sprintf(" target_mode=%v(%#o) target_uid=%d target_gid=%d", tinfo.Mode(), tinfo.Mode().Perm(), tuid, tgid)
		}
	}
	return info
}

func walkMatch(rootDir, needle string, maxDepth int, limit int) []string {
	var hits []string
	baseDepth := strings.Count(filepath.Clean(rootDir), string(os.PathSeparator))
	_ = filepath.WalkDir(rootDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		depth := strings.Count(filepath.Clean(path), string(os.PathSeparator)) - baseDepth
		if depth > maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if strings.Contains(name, needle) {
			hits = append(hits, path)
			if len(hits) >= limit {
				return filepath.SkipAll
			}
		}
		return nil
	})
	return hits
}

const (
	cronBegin = "# BEGIN NIBRUN-STACK MANAGED CRON"
	cronEnd   = "# END NIBRUN-STACK MANAGED CRON"
)

func validateCronSchedule(schedule string) error {
	if strings.ContainsAny(schedule, "\r\n") {
		return fmt.Errorf("schedule 不能包含换行符")
	}
	if len(strings.Fields(schedule)) != 5 {
		return fmt.Errorf("schedule 必须是五段 Cron 表达式")
	}
	return nil
}

func cronBinPath(s *Service, job CronJob) string {
	if job.Bin == "" {
		return s.binPath()
	}
	if filepath.IsAbs(job.Bin) {
		return job.Bin
	}
	return filepath.Join(root, "apps", s.Name, job.Bin)
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'"
}

// 只替换启动器自己的区块,保留用户和平台写入的其他 Cron 任务。
func replaceManagedCron(existing, managed string) (string, error) {
	lines := strings.Split(strings.TrimRight(existing, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	begin, end := -1, -1
	for i, line := range lines {
		switch line {
		case cronBegin:
			if begin >= 0 || end >= 0 {
				return "", fmt.Errorf("crontab 管理区块标记重复或顺序错误")
			}
			begin = i
		case cronEnd:
			if begin < 0 || end >= 0 {
				return "", fmt.Errorf("crontab 管理区块结束标记异常")
			}
			end = i
		}
	}
	if (begin >= 0) != (end >= 0) || (begin >= 0 && end < begin) {
		return "", fmt.Errorf("crontab 管理区块标记不完整")
	}
	if begin >= 0 {
		lines = append(lines[:begin], lines[end+1:]...)
	}
	base := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	managed = strings.TrimSpace(managed)
	if managed == "" {
		if base == "" {
			return "", nil
		}
		return base + "\n", nil
	}
	block := cronBegin + "\n" + managed + "\n" + cronEnd
	if base == "" {
		return block + "\n", nil
	}
	return base + "\n\n" + block + "\n", nil
}

func readCrontab() (string, error) {
	if _, err := exec.LookPath("crontab"); err != nil {
		return "", fmt.Errorf("找不到 crontab 命令: %w", err)
	}
	out, err := exec.Command("crontab", "-l").CombinedOutput()
	if err == nil {
		return string(out), nil
	}
	if strings.Contains(strings.ToLower(string(out)), "no crontab") {
		return "", nil
	}
	return "", fmt.Errorf("读取 crontab 失败: %w: %s", err, strings.TrimSpace(string(out)))
}

func registerProjectCrons() error {
	var entries []string
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取启动器路径失败: %w", err)
	}
	self, err = filepath.Abs(self)
	if err != nil {
		return err
	}
	for _, s := range cfg.Projects {
		if !s.Enabled {
			continue
		}
		for i, job := range s.Cron {
			if err := validateCronSchedule(job.Schedule); err != nil {
				return fmt.Errorf("项目 %s cron[%d]: %w", s.Name, i, err)
			}
			command := strings.Join([]string{
				shellQuote(self), "cron", shellQuote(s.Name), strconv.Itoa(i),
			}, " ")
			entries = append(entries, job.Schedule+" "+command)
		}
	}
	existing, err := readCrontab()
	if err != nil {
		return err
	}
	managed := strings.Join(entries, "\n")
	next, err := replaceManagedCron(existing, managed)
	if err != nil {
		return err
	}
	if next == existing {
		log.Printf("[cron] 任务表没有变化,跳过更新")
		return nil
	}
	if next == "" {
		out, err := exec.Command("crontab", "-r").CombinedOutput()
		if err != nil && !strings.Contains(strings.ToLower(string(out)), "no crontab") {
			return fmt.Errorf("清理启动器 Cron 失败: %w: %s", err, strings.TrimSpace(string(out)))
		}
		log.Printf("[cron] 已移除启动器管理的任务,保留其他任务")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "crontab", "-")
	cmd.Stdin = strings.NewReader(next)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("写入 crontab 超时")
	}
	if err != nil {
		return fmt.Errorf("更新 crontab 失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	log.Printf("[cron] 已注册 %d 个项目定时任务", len(entries))
	return nil
}

func runProjectCron(project string, index int) error {
	var service *Service
	for _, s := range cfg.Projects {
		if s.Name == project && s.Enabled {
			service = s
			break
		}
	}
	if service == nil {
		return fmt.Errorf("找不到启用的项目 %q", project)
	}
	if index < 0 || index >= len(service.Cron) {
		return fmt.Errorf("项目 %s 不存在 cron[%d]", project, index)
	}
	job := service.Cron[index]
	if err := validateCronSchedule(job.Schedule); err != nil {
		return err
	}
	if err := prepare(service); err != nil {
		return fmt.Errorf("准备项目 %s 失败: %w", project, err)
	}
	lockPath := filepath.Join(data, service.Name, fmt.Sprintf(".cron-%d.lock", index))
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
			log.Printf("[cron] 跳过 %s[%d]: 上一次任务尚未结束", project, index)
			return nil
		}
		return fmt.Errorf("获取任务锁失败: %w", err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	bin := cronBinPath(service, job)
	args := make([]string, len(job.Args))
	for i, arg := range job.Args {
		args[i] = expand(arg)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = service.workDir()
	cmd.Env = service.environ()
	for k, v := range job.Env {
		cmd.Env = append(cmd.Env, k+"="+expand(v))
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	log.Printf("[cron] 开始执行 %s[%d]: %s %s", project, index, bin, strings.Join(args, " "))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("项目 %s cron[%d] 执行失败: %w", project, index, err)
	}
	log.Printf("[cron] 完成 %s[%d]", project, index)
	return nil
}

func main() {
	root = env("APP_ROOT", "/app")
	data = env("DATA_DIR", filepath.Join(root, "data"))
	raw, err := os.ReadFile(filepath.Join(root, "config", "projects.json"))
	must(err)
	must(json.Unmarshal(raw, &cfg))
	if len(os.Args) > 1 && os.Args[1] == "-check" {
		if errs := check(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintln(os.Stderr, "配置错误:", e)
			}
			os.Exit(1)
		}
		fmt.Println("配置检查通过")
		return
	}
	for k, v := range cfg.Defaults {
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
	if len(os.Args) == 4 && os.Args[1] == "cron" {
		index, err := strconv.Atoi(os.Args[3])
		must(err)
		if err := runProjectCron(os.Args[2], index); err != nil {
			log.Fatal(err)
		}
		return
	}

	byName := map[string]*Group{}
	var services []*Service
	for _, s := range cfg.Projects {
		if !s.Enabled || s.CronOnly {
			continue
		}
		name := s.Group
		if name == "" {
			name = s.Name
		}
		g := byName[name]
		if g == nil {
			g = &Group{name: name, memoryMB: cfg.Groups[name].MemoryMB}
			if g.memoryMB == 0 {
				log.Fatalf("请在 groups 里给 %s 登记 memoryMB", name)
			}
			byName[name] = g
			groups = append(groups, g)
		}
		for _, expr := range s.IgnoreRegex {
			s.ignoreRe = append(s.ignoreRe, regexp.MustCompile(expr))
		}
		s.group = g
		g.members = append(g.members, s)
		s.proxy = httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(s.Port)})
		s.proxy.FlushInterval = -1
		services = append(services, s)
		must(os.MkdirAll(shared(), 0o755))
		must(os.MkdirAll(filepath.Join(data, s.Name), 0o755))
		for _, d := range s.Dirs {
			must(os.MkdirAll(filepath.Join(data, s.Name, d), 0o755))
		}
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sig
		opMu.Lock()
		for _, g := range groups {
			mu.Lock()
			g.stopping = true
			mu.Unlock()
			stopGroup(g, "退出")
		}
		os.Exit(0)
	}()
	go monitor()

	if err := registerProjectCrons(); err != nil {
		log.Printf("[cron] 注册项目定时任务失败: %v", err)
	}

	public := env("PORT", env("LISTEN_PORT", cfg.ListenDefault))
	log.Printf("启动器就绪,监听 0.0.0.0:%s,项目按需启动", public)
	must(http.ListenAndServe("0.0.0.0:"+public, serve(buildEntries(services))))
}
