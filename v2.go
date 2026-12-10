package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

func dataDir() string {
	if p := os.Getenv("DDM_DEVTOOLS_HOME"); p != "" {
		return p
	}
	if p := os.Getenv("LOCALAPPDATA"); p != "" {
		return filepath.Join(p, "ddm-devtools")
	}
	p, _ := os.UserCacheDir()
	if p == "" {
		return ""
	}
	return filepath.Join(p, "ddm-devtools")
}
func dirExists(p string) bool  { s, e := os.Stat(p); return e == nil && s.IsDir() }
func fileExists(p string) bool { s, e := os.Stat(p); return e == nil && !s.IsDir() }
func sourceDir(p string) bool {
	for _, name := range []string{"3_Game", "4_World", "5_Mission"} {
		if dirExists(filepath.Join(p, name)) {
			return true
		}
	}
	return false
}
func uniqueDirs(ps []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range ps {
		if p == "" || !dirExists(p) {
			continue
		}
		a, err := canonical(p)
		if err != nil {
			continue
		}
		k := a
		if os.PathSeparator == '\\' {
			k = strings.ToLower(a)
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, a)
		}
	}
	return out
}

var vdfPath = regexp.MustCompile(`(?i)"path"\s+"([^"\r\n]+)"`)

func discovery() obj {
	steam := []string{os.Getenv("STEAM_PATH")}
	for _, v := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if p := os.Getenv(v); p != "" {
			steam = append(steam, filepath.Join(p, "Steam"))
		}
	}
	for _, d := range []string{"C:", "D:", "E:", "F:", "G:"} {
		if os.PathSeparator == '\\' {
			steam = append(steam, filepath.Join(d+"\\", "Steam"), filepath.Join(d+"\\", "SteamLibrary"), filepath.Join(d+"\\", "Games", "Steam"))
		}
	}
	libraries := uniqueDirs(steam)
	for _, p := range libraries {
		if b, err := readBound(filepath.Join(p, "steamapps", "libraryfolders.vdf"), 2<<20); err == nil {
			for _, m := range vdfPath.FindAllStringSubmatch(string(b), -1) {
				steam = append(steam, strings.ReplaceAll(m[1], `\\`, `\`))
			}
		}
	}
	games := []string{}
	tools := []string{}
	sources := []string{os.Getenv("DAYZ_VANILLA_SCRIPTS")}
	if d := dataDir(); d != "" {
		sources = append(sources, filepath.Join(d, "vanilla", "scripts"))
	}
	if os.PathSeparator == '\\' {
		sources = append(sources, `P:\DZ\scripts`, `P:\scripts`)
	}
	for _, p := range uniqueDirs(steam) {
		common := filepath.Join(p, "steamapps", "common")
		game := filepath.Join(common, "DayZ")
		tool := filepath.Join(common, "DayZ Tools")
		games = append(games, game)
		tools = append(tools, tool)
		sources = append(sources, filepath.Join(game, "scripts"), filepath.Join(game, "DZ", "scripts"), filepath.Join(tool, "scripts"))
	}
	valid := []string{}
	for _, p := range uniqueDirs(sources) {
		if sourceDir(p) {
			valid = append(valid, p)
		}
	}
	return obj{"dayz": uniqueDirs(games), "dayz_tools": uniqueDirs(tools), "vanilla_sources": valid, "note": "Discovery only; does not unpack PBOs. Use install.ps1 -FetchVanilla for an official public script snapshot if missing; version may differ from installed game."}
}
func projectRoot(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	for d := a; ; d = filepath.Dir(d) {
		if dirExists(filepath.Join(d, ".git")) || fileExists(filepath.Join(d, ".git")) || fileExists(filepath.Join(d, "config.cpp")) || fileExists(filepath.Join(d, "mod.cpp")) {
			return d
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return a
}

type diskIndex struct {
	Version string
	Roots   []string
	Entries map[string]Entry
}

func (e *Engine) cachePath() string {
	if !e.persist || dataDir() == "" {
		return ""
	}
	h := sha256.Sum256([]byte(strings.Join(e.roots, "\x00")))
	return filepath.Join(dataDir(), "cache", hex.EncodeToString(h[:16])+".json")
}
func (e *Engine) loadCache() {
	p := e.cachePath()
	if p == "" {
		return
	}
	b, err := readBound(p, 128<<20)
	if err != nil {
		return
	}
	var x diskIndex
	if json.Unmarshal(b, &x) != nil || x.Version != version || strings.Join(x.Roots, "\x00") != strings.Join(e.roots, "\x00") || len(x.Entries) > maxFiles {
		return
	}
	for path, ent := range x.Entries {
		a, err := e.safe(path)
		if err != nil || a != path {
			continue
		}
		valid := true
		for _, c := range ent.Classes {
			if c.File != path || !within(c.Root, path) {
				valid = false
				break
			}
		}
		for _, ref := range ent.Refs { if ref.File != path { valid = false; break } }
		if valid {
			e.entries[path] = ent
			e.diskLoaded++
		}
	}
}
// Save the published immutable entry map without holding the query mutex.
// The refresh writer serializes snapshot writes within this process.
func (e *Engine) saveCacheSnapshot(entries map[string]Entry) error {
	p := e.cachePath()
	if p == "" { return nil }
	b, err := json.Marshal(diskIndex{version, e.roots, entries})
	if err != nil { return err }
	if len(b) > 128<<20 { return fmt.Errorf("index cache exceeds 128 MiB") }
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil { return err }
	f, err := os.CreateTemp(filepath.Dir(p), "index-*.tmp")
	if err != nil { return err }
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	ce := f.Close()
	if err != nil { return err }
	if ce != nil { return ce }
	return os.Rename(f.Name(), p)
}

func (e *Engine) dependencies(q string, n int) (obj, error) {
	if strings.TrimSpace(q) == "" {
		return nil, fmt.Errorf("class required")
	}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	key := strings.ToLower(q)
	bases := []obj{}
	children := []obj{}
	for _, c := range e.byName[key] {
		bases = append(bases, obj{"class": c.Name, "base": c.Base, "file": c.File, "module": c.Module, "base_indexed": c.Base == "" || len(e.byName[strings.ToLower(c.Base)]) > 0})
	}
	for _, cs := range e.byName {
		for _, c := range cs {
			if strings.EqualFold(c.Base, q) {
				children = append(children, obj{"class": c.Name, "file": c.File, "module": c.Module, "line": c.Line})
			}
		}
	}
	sort.Slice(children, func(i, j int) bool {
		return fmt.Sprint(children[i]["class"], children[i]["file"], children[i]["line"]) < fmt.Sprint(children[j]["class"], children[j]["file"], children[j]["line"])
	})
	total := len(children)
	if len(children) > limit(n) {
		children = children[:limit(n)]
	}
	if len(bases) > limit(n) {
		bases = bases[:limit(n)]
	}
	return obj{"declarations": bases, "direct_children": children, "total_children": total, "note": "Explicit inheritance only; does not resolve modded load order or native API."}, nil
}
func (e *Engine) checkMethod(q, cl string) (obj, error) {
	if q == "" || cl == "" {
		return nil, fmt.Errorf("class and query required")
	}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	seen := map[string]bool{}
	queue := []string{cl}
	hits := []obj{}
	unresolved := []string{}
	for len(queue) > 0 && len(seen) < 100 {
		c := queue[0]
		queue = queue[1:]
		k := strings.ToLower(c)
		if seen[k] {
			continue
		}
		seen[k] = true
		defs := e.byName[k]
		if len(defs) == 0 {
			unresolved = append(unresolved, c)
			continue
		}
		for _, d := range defs {
			if d.Base != "" {
				queue = append(queue, d.Base)
			}
			for _, m := range d.Methods {
				if strings.EqualFold(q, m.Name) && len(hits) < 100 {
					hits = append(hits, obj{"class": d.Name, "file": d.File, "method": m})
				}
			}
		}
	}
	return obj{"found": len(hits) > 0, "matches": hits, "unresolved_bases": unresolved, "note": "Not found means not indexed, not necessarily invalid. Native API, overload resolution and mod load order need compiler/runtime verification."}, nil
}

type metric struct {
	Tool  string  `json:"tool"`
	MS    float64 `json:"ms"`
	Bytes int     `json:"bytes"`
	OK    bool    `json:"ok"`
}

var metricWriteMu sync.Mutex
var metricToolNames = sync.OnceValue(func() map[string]bool {
	names := make(map[string]bool)
	for _, t := range toolsList() {
		if name,ok := t["name"].(string); ok { names[name]=true }
	}
	return names
})

func recordMetric(name string, start time.Time, v any, err error) {
	d := dataDir()
	if d == "" || os.Getenv("DDM_NO_METRICS") == "1" {
		return
	}
	if !metricToolNames()[name] {
		name = "unknown"
	}
	b, _ := json.Marshal(v)
	m, _ := json.Marshal(metric{name, float64(time.Since(start).Microseconds()) / 1000, len(b), err == nil})
	p := filepath.Join(d, "metrics")
	if os.MkdirAll(p, 0700) != nil {
		return
	}
	metricWriteMu.Lock()
	defer metricWriteMu.Unlock()
	f, e := os.OpenFile(filepath.Join(p, fmt.Sprintf("%d.jsonl", os.Getpid())), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e == nil {
		defer f.Close()
		if s, e := f.Stat(); e == nil && s.Size() < 4<<20 {
			f.Write(append(m, '\n'))
		}
	}
}
func metricSummary() obj {
	out := obj{"calls": 0, "errors": 0, "response_bytes": 0, "tool_ms": float64(0), "note": "Measured tool calls and response bytes only; no estimated token savings."}
	d := dataDir()
	if d == "" {
		return out
	}
	files, _ := filepath.Glob(filepath.Join(d, "metrics", "*.jsonl"))
	if len(files) > 100 {
		files = files[len(files)-100:]
	}
	for _, p := range files {
		b, e := readBound(p, 5<<20)
		if e != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			var m metric
			if json.Unmarshal([]byte(l), &m) != nil {
				continue
			}
			out["calls"] = out["calls"].(int) + 1
			out["response_bytes"] = out["response_bytes"].(int) + m.Bytes
			out["tool_ms"] = out["tool_ms"].(float64) + m.MS
			if !m.OK {
				out["errors"] = out["errors"].(int) + 1
			}
		}
	}
	return out
}
func dashboard() error {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	host := l.Addr().String()
	t := template.Must(template.New("dashboard").Parse(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="5"><title>DDM DevTools</title><style>body{font:16px system-ui;background:#101218;color:#e4e7ef;max-width:750px;margin:60px auto;padding:20px}h1{font-size:30px}dl{display:grid;grid-template-columns:1fr 1fr;gap:12px}dt,dd{background:#202530;padding:18px;margin:0}small{color:#a0a9ba}</style><h1>DDM DevTools · `+version+`</h1><p>Local tool usage · refreshes every 5 seconds</p><dl><dt>Calls</dt><dd>{{.calls}}</dd><dt>Errors</dt><dd>{{.errors}}</dd><dt>Response bytes</dt><dd>{{.response_bytes}}</dd><dt>Tool time (ms)</dt><dd>{{printf "%.2f" .tool_ms}}</dd></dl><small>{{.note}}</small>`))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.Method != "GET" || r.URL.Path != "/" {
			http.Error(w, "not found", 404)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		t.Execute(w, metricSummary())
	})
	fmt.Println("DDM dashboard: http://" + host + "/ (Ctrl+C to stop)")
	return (&http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 8192}).Serve(l)
}
