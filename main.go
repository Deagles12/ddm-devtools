package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const version = "0.5.0-dev"
const maxFile = 8 << 20
const maxLog = 32 << 20
const maxFiles = 100000
const maxResults = 100

type obj = map[string]any
type Token struct {
	S    string
	Line int
}
type Method struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Line      int    `json:"line"`
}
type Class struct {
	Name    string   `json:"name"`
	Base    string   `json:"base,omitempty"`
	Modded  bool     `json:"modded,omitempty"`
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Module  string   `json:"module,omitempty"`
	Methods []Method `json:"methods,omitempty"`
	Root    string   `json:"root"`
}
type Finding struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}
type Entry struct {
	Size    int64
	Mod     time.Time
	Classes []Class
	Issues  []Finding
	Refs []CallRef
	RefsTruncated bool
	Regions []methodRegion `json:",omitempty"`
	SourceHash string `json:",omitempty"`
}
type Engine struct {
	mu                   sync.RWMutex
	refreshMu            sync.Mutex
	workSlots            chan struct{}
	classCount, methodCount, refCount, truncatedCount int
	children map[string][]Class
	pathsByName map[string][]string
	shapes map[string]cachedMethodShape
	refreshing           bool
	generation           uint64
	roots                []string
	entries              map[string]Entry
	byName               map[string][]Class
	methods              map[string][]Class
	refs map[string][]CallRef
	last                 time.Time
	indexReady           bool
	hits, reads          int
	lookups              atomic.Int64
	skipped              int
	problems             []string
	persist              bool
	diskLoaded           int
	cacheError           string
	cacheDirty map[string]bool // refresh writer owns pending disk writes
	cacheMigration bool
	contextRanks rankCache[contextRankKey,contextRankResult]
	symbolRanks rankCache[symbolRankKey,[]symbolKey]
	classLexicon, methodLexicon symbolLexicon
	contextPathLexicon symbolLexicon
	contextPathFiles map[string]map[string]bool
	watchHealthy bool // protected by mu; only a fully watched daemon enables the longer refresh window
	pathRefreshes, fullRefreshes int
}

func canonical(p string) (string, error) {
	a, e := filepath.Abs(p)
	if e != nil {
		return "", e
	}
	return filepath.EvalSymlinks(a)
}
func within(root, p string) bool {
	r, e := filepath.Rel(root, p)
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}
func newEngine(roots []string) (*Engine, error) {
	e := &Engine{entries: map[string]Entry{}, byName: map[string][]Class{}, methods: map[string][]Class{}, workSlots: make(chan struct{}, maxConcurrentMCP)}
	for _, p := range roots {
		a, err := canonical(p)
		if err != nil {
			return nil, fmt.Errorf("root %q: %w", p, err)
		}
		st, err := os.Stat(a)
		if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("root must be a directory: %s", a)
		}
		dup := false
		for _, r := range e.roots {
			if within(r, a) && within(a, r) {
				dup = true
			}
		}
		if !dup {
			e.roots = append(e.roots, a)
		}
	}
	if len(e.roots) == 0 {
		return nil, errors.New("at least one explicit --root is required for MCP")
	}
	return e, nil
}
func (e *Engine) safe(p string) (string, error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(e.roots[0], p)
	}
	a, err := canonical(p)
	if err != nil {
		return "", err
	}
	for _, r := range e.roots {
		if within(r, a) {
			return a, nil
		}
	}
	return "", errors.New("path outside configured roots")
}
func skipDir(name string) bool {
	switch strings.ToLower(name) {
	case ".git", ".svn", ".hg", "node_modules", "__pycache__", ".venv", "target":
		return true
	}
	return false
}
func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
func lex(s string) ([]Token, []Finding) {
	var out []Token
	var issues []Finding
	line := 1
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\n' {
			line++
			i++
			continue
		}
		if c <= 32 {
			i++
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			start := line
			i += 2
			closed := false
			for i < len(s) {
				if i+1 < len(s) && s[i] == '*' && s[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				if s[i] == '\n' {
					line++
				}
				i++
			}
			if !closed {
				issues = append(issues, Finding{Line: start, Kind: "lexical", Message: "Unclosed block comment"})
			}
			continue
		}
		if c == '"' || c == '\'' {
			start := i
			ln := line
			i++
			closed := false
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					if s[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if s[i] == '\n' {
					line++
				}
				if s[i] == c {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				issues = append(issues, Finding{Line: ln, Kind: "lexical", Message: "Unclosed quoted string"})
			}
			out = append(out, Token{s[start:i], ln})
			continue
		}
		start := i
		if isIdent(c) {
			for i < len(s) && isIdent(s[i]) {
				i++
			}
		} else {
			i++
		}
		out = append(out, Token{s[start:i], line})
	}
	return out, issues
}
func module(path string) string {
	for _, p := range strings.Split(filepath.ToSlash(path), "/") {
		switch strings.ToLower(p) {
		case "1_core", "2_gamelib", "3_game", "4_world", "5_mission":
			return p
		}
	}
	return ""
}
func delimiters(t []Token) []Finding {
	var stack []Token
	var issues []Finding
	pairs := map[string]string{"}": "{", ")": "(", "]": "["}
	for _, x := range t {
		switch x.S {
		case "{", "(", "[":
			stack = append(stack, x)
		case "}", ")", "]":
			if len(stack) == 0 || stack[len(stack)-1].S != pairs[x.S] {
				issues = append(issues, Finding{Line: x.Line, Kind: "delimiter", Message: "Unexpected " + x.S})
			} else {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for _, x := range stack {
		issues = append(issues, Finding{Line: x.Line, Kind: "delimiter", Message: "Unclosed " + x.S})
	}
	return issues
}
func matching(t []Token, i int, open, close string) int {
	d := 0
	for j := i; j < len(t); j++ {
		if t[j].S == open {
			d++
		}
		if t[j].S == close {
			d--
			if d == 0 {
				return j
			}
		}
	}
	return -1
}
var signatureReplacer = strings.NewReplacer(" (", "(", "( ", "(", " )", ")", " ,", ",", " <", "<", "< ", "<", " >", ">", " [", "[", " ]", "]", "~ ", "~")

func signature(t []Token) string {
	p := make([]string, len(t))
	for i, x := range t {
		p[i] = x.S
	}
	s := strings.Join(p, " ")
	s = signatureReplacer.Replace(s)
	if len(s) > 512 {
		s = s[:512] + "…"
	}
	return s
}
func parseMethods(t []Token,start,end int) []Method {
	return parseMethodsWithRegions(t,start,end,"",nil)
}
func parseMethodsWithRegions(t []Token,start,end int,class string,regions *[]methodRegion) []Method {
	var out []Method
	seg := start
	for i := start; i < end; i++ {
		switch t[i].S {
		case "{":
			j := matching(t, i, "{", "}")
			if j < 0 || j >= end {
				return out
			}
			i = j
			seg = i + 1
		case ";":
			seg = i + 1
		case "(":
			if i <= seg || !isIdent(t[i-1].S[0]) {
				continue
			}
			j := matching(t, i, "(", ")")
			if j < 0 || j >= end {
				return out
			}
			if j+1 < end && (t[j+1].S == "{" || t[j+1].S == ";") {
				valid := true
				for k := seg; k < i; k++ {
					if t[k].S == "=" || t[k].S == "#" || t[k].S == "class" {
						valid = false
					}
				}
				if valid {
					n := t[i-1].S
					if i >= 2 && t[i-2].S == "~" {
						n = "~" + n
					}
					m:=Method{n, signature(t[seg : j+1]), t[i-1].Line}
					out = append(out,m)
					if regions!=nil && len(*regions)<maxRegionsPerFile {
						region:=methodRegion{Class:class,Name:m.Name,Signature:m.Signature,Line:m.Line,From:t[seg].Line,To:t[j+1].Line}
						if t[j+1].S=="{" {
							last:=matching(t,j+1,"{","}")
							if last>=0&&last<end {
								region.To=t[last].Line
								region.Calls=methodCallNames(t[j+2:last])
							} else {region.To=0}
						}
						if region.To>=region.Line {*regions=append(*regions,region)}
					}
				}
			}
			i = j
		}
	}
	return out
}
func parseScript(s, path, root string) ([]Class, []Finding) {
	t, issues := lex(s)
	return parseTokens(t, issues, path, root)
}
func parseTokens(t []Token,issues []Finding,path,root string)([]Class,[]Finding) {
	return parseTokensWithRegions(t,issues,path,root,nil)
}
func parseTokensWithRegions(t []Token,issues []Finding,path,root string,regions *[]methodRegion)([]Class,[]Finding) {
	issues = append(issues, delimiters(t)...)
	var classes []Class
	for i := 0; i+1 < len(t); i++ {
		if t[i].S != "class" || !isIdent(t[i+1].S[0]) {
			continue
		}
		c := Class{Name: t[i+1].S, File: path, Root: root, Line: t[i].Line, Module: module(path), Modded: i > 0 && t[i-1].S == "modded"}
		j := i + 2
		if j+1 < len(t) && (t[j].S == ":" || t[j].S == "extends") {
			c.Base = t[j+1].S
			j += 2
		}
		for j < len(t) && t[j].S != "{" && t[j].S != ";" && j-i < 64 {
			j++
		}
		if j >= len(t) || t[j].S != "{" {
			continue
		}
		k := matching(t, j, "{", "}")
		if k < 0 {
			continue
		}
		c.Methods = parseMethodsWithRegions(t,j+1,k,c.Name,regions)
		classes = append(classes, c)
	}
	for i := range issues {
		issues[i].File = path
	}
	return classes, issues
}
func readBound(p string, limit int64) ([]byte, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if st.Size() > limit {
		return nil, fmt.Errorf("file exceeds %d byte limit", limit)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("file exceeds limit")
	}
	return b, err
}
type indexScan struct {
	next map[string]Entry
	changed map[string]bool
	hits, reads, skipped int
	problems []string
	retry bool
	partial bool
}

// Previous entry maps are immutable after publication; only the refresh writer
// creates new maps. Filesystem IO and parsing do not hold Engine.mu.
func (e *Engine) scanIndex(previous map[string]Entry, force bool) indexScan {
	return e.scanIndexWithWorkers(previous, force, min(4, runtime.GOMAXPROCS(0)))
}

func (e *Engine) scanIndexWithWorkers(previous map[string]Entry, force bool, workers int) indexScan {
	result := indexScan{next: map[string]Entry{}, changed: map[string]bool{}}
	next, changed := result.next, result.changed
	jobs := []indexParseJob{}
	seen := map[string]bool{}
	for _, root := range e.roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				result.skipped++
				if len(result.problems) < 20 {
					result.problems = append(result.problems, err.Error())
				}
				return nil
			}
			if d.IsDir() {
				if p != root && skipDir(d.Name()) {
					return filepath.SkipDir
				}
				if p != root {
					if _, er := e.safe(p); er != nil {
						result.skipped++
						if len(result.problems)<20 {result.problems=append(result.problems,fmt.Sprintf("%s: %v",p,er))}
						return filepath.SkipDir
					}
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 || !strings.EqualFold(filepath.Ext(p), ".c") {
				return nil
			}
			if len(next)+len(jobs) >= maxFiles {
				return errors.New("index file limit reached")
			}
			a, err := e.safe(p)
			if err != nil {
				result.skipped++
				if len(result.problems)<20 {result.problems=append(result.problems,fmt.Sprintf("%s: %v",p,err))}
				return nil
			}
			if seen[a] {
				return nil
			}
			seen[a] = true
			st, err := d.Info()
			if err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
				result.skipped++
				if len(result.problems)<20 {
					reason:="not a regular source file or exceeds size limit"
					if err!=nil {reason=err.Error()}
					result.problems=append(result.problems,fmt.Sprintf("%s: %s",a,reason))
				}
				return nil
			}
			old, ok := previous[a]
			if ok && old.Size == st.Size() && old.Mod.Equal(st.ModTime()) && !force {
				result.hits++
				next[a] = old
				return nil
			}
			jobs = append(jobs, indexParseJob{path:a,root:root,size:st.Size(),mod:st.ModTime()})
			return nil
		})
		if err != nil {
			result.problems = append(result.problems, err.Error())
		}
	}

	parsed := e.parseIndexJobs(jobs, workers)
	for i, item := range parsed {
		if !item.ok {
			result.retry = result.retry || item.retry
			result.skipped++
			if len(result.problems)<20 { result.problems=append(result.problems,item.problem) }
			continue
		}
		p := jobs[i].path
		next[p], changed[p] = item.entry, true
		result.reads++
	}
	for p := range previous {
		if _, ok := next[p]; !ok { changed[p] = true }
	}
	return result
}

func (e *Engine) refresh(force bool) obj {
	return e.refreshWithScan(force, e.scanIndex)
}

func (e *Engine) refreshWithScan(force bool,scan func(map[string]Entry,bool)indexScan)obj {
	return e.refreshWithScanMode(force,false,scan)
}
func (e *Engine) refreshWindowLocked() time.Duration {
	if e.watchHealthy {return 30*time.Second}
	return 5*time.Second
}
func (e *Engine) refreshWithScanMode(force,bypass bool,scan func(map[string]Entry,bool)indexScan)obj {
	start := time.Now()
	e.refreshMu.Lock()
	defer e.refreshMu.Unlock()
	e.mu.Lock()
	if !force && !bypass && !e.last.IsZero() && time.Since(e.last) < e.refreshWindowLocked() {
		out := e.statsLocked(false, time.Since(start))
		e.mu.Unlock()
		return out
	}
	previous := e.entries
	generation := e.generation
	e.refreshing = true
	e.mu.Unlock()

	result := scan(previous, force)
	next, changed := result.next, result.changed
	e.mu.Lock()
	e.hits += result.hits
	e.reads += result.reads
	if result.partial {
		e.pathRefreshes++
	} else {
		e.fullRefreshes++
		e.skipped,e.problems=result.skipped,result.problems
	}
	e.entries = next
	// Keep disk changes separate from a full in-memory bucket rebuild.
	diskChanged := changed
	save := e.persist && (force || len(diskChanged) > 0 || len(e.cacheDirty)>0 || e.cacheMigration)
	if !e.indexReady || force {
		e.byName = map[string][]Class{}
		e.methods = map[string][]Class{}
		e.refs = map[string][]CallRef{}
		previous = nil
		changed = make(map[string]bool, len(next))
		for p := range next { changed[p] = true }
	}
	if len(changed) > 0 || previous == nil { e.applyIndexDelta(previous, next, changed) }
	e.indexReady = true
	e.refreshing = false
	if generation == e.generation && !result.retry {
		e.last = time.Now()
	} else {
		// A watcher invalidation or a concurrent file change requires another scan.
		e.last = time.Time{}
	}
	e.mu.Unlock()

	if save {
		err := e.saveCacheSnapshot(next,diskChanged,force)
		e.mu.Lock()
		e.cacheError = ""
		if err != nil { e.cacheError = err.Error() }
		e.mu.Unlock()
	}
	e.mu.Lock()
	out := e.statsLocked(true, time.Since(start))
	e.mu.Unlock()
	return out
}
func (e *Engine) statsLocked(scanned bool, d time.Duration) obj {
	n, m, refs, truncated := e.classCount, e.methodCount, e.refCount, e.truncatedCount
	// Before the first publication, a disk cache may have populated entries
	// without building lookup buckets. Keep the existing pre-index semantics.
	if !e.indexReady {
		for _, entry := range e.entries { if entry.RefsTruncated { truncated++ } }
	}
	return obj{"roots": e.roots, "files": len(e.entries), "classes": n, "methods": m, "cache_hits": e.hits, "files_parsed": e.reads, "lookups": int(e.lookups.Load()), "skipped": e.skipped, "problems": e.problems, "scanned": scanned, "elapsed_ms": float64(d.Microseconds()) / 1000, "last_refresh": e.last.UTC().Format(time.RFC3339), "refresh_in_progress": e.refreshing, "cache_policy": "RAM + optional disk snapshot; watched daemon reconciles every 30s, otherwise 5s metadata refresh", "watch_healthy":e.watchHealthy,"path_refreshes":e.pathRefreshes,"full_refreshes":e.fullRefreshes, "reference_candidates": refs, "reference_truncated_files": truncated, "disk_entries_loaded": e.diskLoaded, "cache_error": e.cacheError}
}
func limit(n int) int {
	if n <= 0 {
		return 20
	}
	if n > maxResults {
		return maxResults
	}
	return n
}
func (e *Engine) ensureIndex() {
	e.mu.RLock()
	fresh := (!e.last.IsZero() && time.Since(e.last) < e.refreshWindowLocked()) || (e.refreshing && e.indexReady)
	e.mu.RUnlock()
	if !fresh {
		e.refresh(false)
	}
}
func (e *Engine) find(q string, n int, method bool, class string, exact bool) (obj, error) {
	if strings.TrimSpace(q) == "" {
		return nil, errors.New("query required")
	}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	q = strings.ToLower(q)
	idx := e.byName
	if method {
		idx = e.methods
	}
	keys := make([]string, 0)
	if exact {
		if _, ok := idx[q]; ok {
			keys = append(keys, q)
		}
	} else {
		for k := range idx {
			if strings.Contains(k, q) {
				keys = append(keys, k)
			}
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == q {
			return keys[j] != q
		}
		if keys[j] == q {
			return false
		}
		return keys[i] < keys[j]
	})
	results := []obj{}
	total := 0
	seen := map[string]bool{}
	for _, k := range keys {
		for _, c := range idx[k] {
			if class != "" && !strings.EqualFold(c.Name, class) {
				continue
			}
			if method {
				for _, m := range c.Methods {
					if strings.ToLower(m.Name) != k {
						continue
					}
					id := fmt.Sprintf("%s:%d:%s", c.File, m.Line, m.Signature)
					if seen[id] {
						continue
					}
					seen[id] = true
					total++
					if len(results) < limit(n) {
						results = append(results, obj{"class": c.Name, "method": m, "file": c.File, "module": c.Module, "modded": c.Modded})
					}
				}
			} else {
				total++
				if len(results) < limit(n) {
					results = append(results, obj{"name": c.Name, "base": c.Base, "modded": c.Modded, "file": c.File, "line": c.Line, "module": c.Module, "method_count": len(c.Methods)})
				}
			}
		}
	}
	return obj{"results": results, "total": total, "truncated": total > len(results), "note": "Heuristic source index, not compiler; modded declarations kept separately"}, nil
}
func (e *Engine) describe(q string, n int) (obj, error) {
	if q == "" {
		return nil, errors.New("class required")
	}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	cs := e.byName[strings.ToLower(q)]
	res := []obj{}
	for _, c := range cs {
		if len(res) >= limit(n) {
			break
		}
		m := c.Methods
		if len(m) > limit(n) {
			m = m[:limit(n)]
		}
		res = append(res, obj{"name": c.Name, "base": c.Base, "modded": c.Modded, "file": c.File, "line": c.Line, "module": c.Module, "methods": m, "method_count": len(c.Methods)})
	}
	return obj{"declarations": res, "total": len(cs), "note": "Methods limited per declaration; use find_method or read_source for details"}, nil
}
func (e *Engine) inheritance(q string, n int) (obj, error) {
	if q == "" {
		return nil, errors.New("class required")
	}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	nodes := []obj{}
	queue := []string{q}
	seen := map[string]bool{}
	for len(queue) > 0 && len(nodes) < limit(n) {
		name := queue[0]
		queue = queue[1:]
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		cs := e.byName[key]
		if len(cs) == 0 {
			nodes = append(nodes, obj{"class": name, "unresolved": true})
			continue
		}
		for _, c := range cs {
			if len(nodes) >= limit(n) {
				break
			}
			nodes = append(nodes, obj{"class": c.Name, "base": c.Base, "modded": c.Modded, "file": c.File, "line": c.Line})
			if c.Base != "" {
				queue = append(queue, c.Base)
			}
		}
	}
	return obj{"nodes": nodes, "note": "Explicit base declarations only; actual modded order depends on load order; unresolved is not necessarily an error"}, nil
}
func (e *Engine) readSourceLines(p string)(string,[]string,error) {
	a,lines,_,err:=e.readSourceSnapshot(p,false)
	return a,lines,err
}
func (e *Engine) readSourceSnapshot(p string,hash bool)(string,[]string,string,error) {
	a,err:=e.safe(p)
	if err!=nil{return "",nil,"",err}
	b,err:=readBound(a,maxFile)
	if err!=nil{return "",nil,"",err}
	if !utf8.Valid(b){return "",nil,"",errors.New("not UTF-8 text")}
	digest:=""
	if hash {digest=fmt.Sprintf("%x",sha256.Sum256(b))}
	return a,strings.Split(string(b),"\n"),digest,nil
}

func (e *Engine) source(p string, from, to int) (obj, error) {
	a, lines, err := e.readSourceLines(p)
	if err != nil {
		return nil, err
	}
	return sourceFromLines(a, lines, from, to)
}

func sourceFromLines(a string, lines []string, from, to int) (obj, error) {
	if from < 1 {
		from = 1
	}
	if to < from {
		to = from + 39
	}
	if to-from > 199 {
		to = from + 199
	}
	if from > len(lines) {
		return nil, errors.New("start beyond end of file")
	}
	if to > len(lines) {
		to = len(lines)
	}
	out := []string{}
	size := 0
	actual := from - 1
	for i := from; i <= to; i++ {
		s := fmt.Sprintf("%d: %s", i, strings.TrimRight(lines[i-1], "\r"))
		if len(s) > 2000 {
			runes := []rune(s)
			s = string(runes[:min(1000, len(runes))]) + " [line truncated]"
		}
		if size+len(s) > 12000 {
			break
		}
		out = append(out, s)
		size += len(s)
		actual = i
	}
	return obj{"file": a, "from": from, "to": actual, "total_lines": len(lines), "lines": out, "truncated": actual < to}, nil
}

var issueRE = regexp.MustCompile(`(?i)(\b(error|exception|fatal|warning)\b|can't compile|cannot compile|undefined (function|variable)|null pointer|script error|crash)`)
var stampRE = regexp.MustCompile(`^\s*(?:\d{4}[-./]\d{2}[-./]\d{2}\s+)?\d{1,2}:\d{2}:\d{2}(?:\.\d+)?\s*`)

// Iterate lines without allocating a slice proportional to the log size.
func logLines(s string) func(func(int,string)bool) {
	return func(yield func(int,string)bool) {
		for i:=0;;i++ {
			line,rest,more:=strings.Cut(s,"\n")
			if !yield(i,line)||!more {return}
			s=rest
		}
	}
}

func (e *Engine) logs(path string,n int)(obj,error) {
	return e.logsContext(context.Background(),path,n)
}
func (e *Engine) logsContext(ctx context.Context,path string, n int) (obj, error) {
	if err:=ctx.Err();err!=nil{return nil,err}
	a, err := e.safe(path)
	if err != nil {
		return nil, err
	}
	b, err := readBound(a, maxLog)
	if err != nil {
		return nil, err
	}
	type group struct {
		Message string `json:"message"`
		Count   int    `json:"count"`
		First   int    `json:"first_line"`
		Last    int    `json:"last_line"`
	}
	groups := map[string]*group{}
	matches := 0
	for i, l := range logLines(string(b)) {
		if err:=ctx.Err();err!=nil{return nil,err}
		if !issueRE.MatchString(l) {
			continue
		}
		matches++
		msg := strings.TrimSpace(stampRE.ReplaceAllString(l, ""))
		if len(msg) > 1000 {
			runes:=[]rune(msg)
			msg = string(runes[:min(500,len(runes))]) + "…"
		}
		if g := groups[msg]; g != nil {
			g.Count++
			g.Last = i + 1
		} else {
			groups[msg] = &group{msg, 1, i + 1, i + 1}
		}
	}
	out := make([]*group, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].First < out[j].First
		}
		return out[i].Count > out[j].Count
	})
	if len(out) > limit(n) {
		out = out[:limit(n)]
	}
	return obj{"file": a, "matching_lines": matches, "unique_messages": len(groups), "groups": out, "note": "Keyword-based triage, not proof of root cause"}, nil
}
func auditXML(b []byte, p string) []Finding {
	var issues []Finding
	d := xml.NewDecoder(strings.NewReader(string(b)))
	root := ""
	depth := 0
	names := map[string]bool{}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			issues = append(issues, Finding{File: p, Kind: "xml", Message: err.Error()})
			return issues
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				if root != "" {
					issues = append(issues, Finding{File: p, Kind: "xml", Message: "Multiple root elements"})
				}
				root = t.Name.Local
			}
			if depth == 2 && t.Name.Local == "type" && root == "types" {
				name := ""
				for _, a := range t.Attr {
					if a.Name.Local == "name" {
						name = a.Value
					}
				}
				if name == "" {
					issues = append(issues, Finding{File: p, Kind: "types", Message: "type without name"})
				} else if names[strings.ToLower(name)] {
					issues = append(issues, Finding{File: p, Kind: "types", Message: "Duplicate type name: " + name})
				}
				names[strings.ToLower(name)] = true
			}
		case xml.EndElement:
			depth--
		}
	}
	if root == "" {
		issues = append(issues, Finding{File: p, Kind: "xml", Message: "No root element"})
	}
	if strings.HasPrefix(strings.ToLower(filepath.Base(p)), "types") && root != "types" {
		issues = append(issues, Finding{File: p, Kind: "types", Message: "Expected <types> root; verify file purpose"})
	}
	return issues
}
func (e *Engine) audit(p string, n int) (obj, error) {
	a, err := e.safe(p)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(a)
	if err != nil || !st.IsDir() {
		return nil, errors.New("audit path must be a directory")
	}
	issues := []Finding{}
	total, files, skips := 0, 0, 0
	counts := map[string]int{}
	add := func(xs ...Finding) {
		for _, x := range xs {
			total++
			counts[x.Kind]++
			if len(issues) < limit(n) {
				issues = append(issues, x)
			}
		}
	}
	var pbos, keys, sigs []string
	err = filepath.WalkDir(a, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			skips++
			return nil
		}
		if d.IsDir() {
			if p != a {
				if _, er := e.safe(p); er != nil {
					skips++
					return filepath.SkipDir
				}
			}
			if p != a && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		name := strings.ToLower(d.Name())
		if ext == ".pbo" {
			pbos = append(pbos, p)
			return nil
		}
		if ext == ".bikey" {
			keys = append(keys, p)
			return nil
		}
		if ext == ".bisign" {
			sigs = append(sigs, p)
			return nil
		}
		if ext != ".c" && name != "config.cpp" && name != "model.cfg" && ext != ".xml" {
			return nil
		}
		if files >= maxFiles {
			return errors.New("audit file limit reached")
		}
		safe, er := e.safe(p)
		if er != nil {
			skips++
			return nil
		}
		b, er := readBound(safe, maxFile)
		if er != nil || !utf8.Valid(b) {
			skips++
			return nil
		}
		files++
		if ext == ".xml" {
			add(auditXML(b, safe)...)
		} else {
			t, xs := lex(string(b))
			xs = append(xs, delimiters(t)...)
			for i := range xs {
				xs[i].File = safe
			}
			add(xs...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, p := range pbos {
		found := false
		prefix := strings.ToLower(filepath.Base(p)) + "."
		for _, s := range sigs {
			if strings.EqualFold(filepath.Dir(p), filepath.Dir(s)) && strings.HasPrefix(strings.ToLower(filepath.Base(s)), prefix) {
				found = true
				break
			}
		}
		if !found {
			add(Finding{File: p, Kind: "packaging", Message: "No adjacent <pbo>.<key>.bisign found"})
		}
	}
	if len(pbos) > 0 && len(keys) == 0 {
		add(Finding{File: a, Kind: "packaging", Message: "PBOs found but no .bikey in audit directory"})
	}
	return obj{"path": a, "files_checked": files, "files_skipped": skips, "findings": issues, "total_findings": total, "counts": counts, "pbo_count": len(pbos), "bisign_count": len(sigs), "bikey_count": len(keys), "truncated": total > len(issues), "note": "Heuristic checks only: no Enforce compilation, macro preprocessing, P3D parsing or cryptographic verification; conditional macros may cause false positives"}, nil
}
func (e *Engine) stats() obj { e.mu.RLock(); defer e.mu.RUnlock(); return e.statsLocked(false, 0) }

type Args struct {
	Query string `json:"query"`
	Class string `json:"class"`
	Path  string `json:"path"`
	Limit int    `json:"limit"`
	From  int    `json:"from"`
	To    int    `json:"to"`
	Exact bool   `json:"exact"`
	Force bool   `json:"force"`
	Jobs  []Job  `json:"jobs"`
	Argc *int `json:"argc"`
	ArgumentTypes []string `json:"argument_types"`
	BudgetBytes int `json:"budget_bytes"`
	WorkshopID string `json:"workshop_id"`
	Prefix string `json:"prefix"`
	Kind string `json:"kind"`
	Offset int `json:"offset"`
}
type Job struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (e *Engine) call(name string, a Args) (any, error) {
	return e.callContext(context.Background(), name, a)
}
func (e *Engine) callContext(ctx context.Context, name string, a Args) (result any, err error) {
	if err := ctx.Err(); err != nil { return nil, err }
	start := time.Now()
	// Bound leaf work across all callers, including concurrent nested jobs.
	// Batch itself must not hold a slot while waiting for its children.
	if name != "batch" {
		select {
		case e.workSlots <- struct{}{}:
			defer func() { <-e.workSlots }()
		case <-ctx.Done():
			return nil,ctx.Err()
		}
		if err := ctx.Err(); err != nil { return nil,err }
	}
	if e.persist {
		defer func() { recordMetric(name, start, result, err) }()
	}
	switch name {
	case "search_symbols":
		return e.searchSymbolsContext(ctx, a)
	case "asset_audit":
		return e.assetAudit(a)
	case "resolve_callsite":
		return e.resolveCallsite(a)
	case "impact_analysis":
		return e.impactAnalysisContext(ctx,a)
	case "diagnose_log":
		return e.diagnoseLogContext(ctx,a)
	case "release_check":
		return e.releaseCheck(a)
	case "review_diff":
		return e.reviewDiff(ctx, a)
	case "validate_changed":
		return e.validateChangedContext(ctx, a)
	case "get_context":
		return e.getContextWithContext(ctx, a)
	case "project_map":
		return e.projectMap(a)
	case "find_references":
		return e.findReferencesContext(ctx,a.Query,a.Limit,a.Path)
	case "check_call":
		return e.checkCall(a.Class,a.Query,a.Argc,a.ArgumentTypes,a.Limit)
	case "validate_enforce":
		return e.validateEnforceContext(ctx,a.Path,a.Limit)
	case "dependencies":
		return e.dependencies(a.Class, a.Limit)
	case "check_method":
		return e.checkMethod(a.Query, a.Class)
	case "refresh_index":
		// Explicit refresh must not reuse the automatic freshness window.
		e.invalidate()
		return e.refresh(a.Force), nil
	case "index_stats":
		return e.stats(), nil
	case "find_class":
		return e.find(a.Query, a.Limit, false, "", a.Exact)
	case "find_method":
		return e.find(a.Query, a.Limit, true, a.Class, a.Exact)
	case "describe_class":
		return e.describe(a.Class, a.Limit)
	case "inheritance":
		return e.inheritance(a.Class, a.Limit)
	case "read_source":
		return e.source(a.Path, a.From, a.To)
	case "audit_mod":
		return e.audit(a.Path, a.Limit)
	case "analyze_logs":
		return e.logsContext(ctx,a.Path,a.Limit)
	case "batch":
		if len(a.Jobs) == 0 || len(a.Jobs) > 16 {
			return nil, errors.New("batch requires 1–16 jobs")
		}
		out := make([]obj, len(a.Jobs))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for i, j := range a.Jobs {
			wg.Add(1)
			go func(i int, j Job) {
				defer wg.Done()
				select { case sem <- struct{}{}: case <-ctx.Done(): out[i]=obj{"error":ctx.Err().Error()}; return }
				defer func() { <-sem }()
				if j.Name == "batch" || j.Name == "refresh_index" {
					out[i] = obj{"error": "nested batch and refresh not allowed"}
					return
				}
				var v Args
				if len(j.Arguments) > 0 {
					if err := json.Unmarshal(j.Arguments, &v); err != nil {
						out[i] = obj{"error": err.Error()}
						return
					}
				}
				r, err := e.callContext(ctx, j.Name, v)
				if err != nil {
					out[i] = obj{"name": j.Name, "error": err.Error()}
				} else {
					out[i] = obj{"name": j.Name, "result": r}
				}
			}(i, j)
		}
		wg.Wait()
		if err := ctx.Err(); err != nil { return nil, err }
		return obj{"results": out}, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}
func schema(props obj, required ...string) obj {
	if required == nil {
		required = []string{}
	}
	return obj{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
func tool(name, desc string, s obj) obj {
	return obj{"name": name, "description": desc, "inputSchema": s, "annotations": obj{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}}
}
func toolsList() []obj {
	str := obj{"type": "string"}
	num := obj{"type": "integer", "minimum": 1, "maximum": 100}
	boolean := obj{"type": "boolean"}
	return append(append(append(append(append(append(append(append(semanticTools(), contextTools()...), workflowTools()...), intelligenceTools()...), callsiteTools()...), assetTools()...), symbolTools()...), reviewTools()...), []obj{tool("dependencies", "Find explicit base and child classes.", schema(obj{"class": str, "limit": num}, "class")), tool("check_method", "Check indexed class and base method declarations; not compiler validation.", schema(obj{"class": str, "query": str}, "class", "query")), tool("refresh_index", "Refresh the local Enforce source index; force=true reparses every file.", schema(obj{"force": boolean})), tool("index_stats", "Report cached files, classes, methods and index refresh state.", schema(obj{})), tool("find_class", "Search class names with source locations, module and base. Exact matches ranked first.", schema(obj{"query": str, "limit": num, "exact": boolean}, "query")), tool("find_method", "Search method signatures and source locations, optionally restricting class.", schema(obj{"query": str, "class": str, "limit": num, "exact": boolean}, "query")), tool("describe_class", "List declarations and method signatures for an exact class name.", schema(obj{"class": str, "limit": num}, "class")), tool("inheritance", "Follow explicit base declarations; modded load order not inferred.", schema(obj{"class": str, "limit": num}, "class")), tool("read_source", "Read at most 200 numbered UTF-8 lines within an allowed root.", schema(obj{"path": str, "from": obj{"type": "integer", "minimum": 1}, "to": obj{"type": "integer", "minimum": 1}}, "path")), tool("audit_mod", "Heuristic read-only delimiter/XML/packaging checks; not an Enforce compiler.", schema(obj{"path": str, "limit": num}, "path")), tool("analyze_logs", "Group repeated error/warning lines with counts and source line numbers.", schema(obj{"path": str, "limit": num}, "path")), tool("batch", "Execute up to 16 independent read-only requests, concurrency capped at four.", schema(obj{"jobs": obj{"type": "array", "minItems": 1, "maxItems": 16, "items": schema(obj{"name": str, "arguments": obj{"type": "object"}}, "name", "arguments")}}, "jobs"))}...)
}
func compactResult(v any) (string, error) {
	// MCP embeds this JSON in a text field, not HTML. Preserve source operators.
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	result := strings.TrimSuffix(buf.String(), "\n")
	if len(result) <= 32000 {
		return result, nil
	}
	return "", fmt.Errorf("result exceeds 32000 bytes (%d); retry with smaller limits or fewer batch jobs", len(result))
}
func (e *Engine) mcp() {
	if err := e.serveMCP(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func (e *Engine) serveMCP(in io.Reader, out io.Writer) error {
	return e.serveMCPWithHandler(in, out, e.mcpToolResultContext)
}
func (e *Engine) serveMCPWithHandler(in io.Reader, out io.Writer, handle func(context.Context,json.RawMessage)obj) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 65536), 4<<20)
	enc := json.NewEncoder(out)
	var writer sync.Mutex
	var writeErr error
	send := func(resp obj) error {
		writer.Lock()
		defer writer.Unlock()
		if writeErr == nil { writeErr = enc.Encode(resp) }
		return writeErr
	}
	bridge := !e.persist && os.Getenv("DDM_RUST_BRIDGE") == "1"
	var warm atomic.Bool
	if bridge {
		legacy := handle
		var ready sync.Once
		handle = func(ctx context.Context, params json.RawMessage) obj {
			// Leave the scanner free for cancellation and ping during the first scan.
			if warm.Load() {
				ready.Do(e.ensureIndex)
			}
			return legacy(ctx, params)
		}
	}
	pool := newMCPPool(send, handle)
	defer pool.wait()
	for scanner.Scan() {
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			if err := send(obj{"jsonrpc": "2.0", "id": nil, "error": obj{"code": -32700, "message": "Parse error"}}); err != nil { return err }
			continue
		}
		// A private stdio companion can take over a declaration-only session once.
		// No source, paths or index entries are accepted from the frontend.
		if bridge && req.Method == "ddm/internal/handoff" && len(req.ID) == 0 {
			bridge = false
			var state struct {
				Lookups int64
				Warm    bool
			}
			if json.Unmarshal(req.Params, &state) == nil {
				e.lookups.Add(state.Lookups)
				warm.Store(state.Warm)
			}
			continue
		}
		if req.Method == "notifications/cancelled" && len(req.ID) == 0 {
			var p struct { RequestID json.RawMessage `json:"requestId"` }
			if json.Unmarshal(req.Params,&p)==nil { pool.cancel(p.RequestID) }
			continue
		}
		if len(req.ID) == 0 {
			continue
		}
		resp := obj{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			var p struct {
				Protocol string `json:"protocolVersion"`
			}
			json.Unmarshal(req.Params, &p)
			protocol := p.Protocol
			switch protocol {
			case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
			default:
				protocol = "2025-11-25"
			}
			resp["result"] = obj{"protocolVersion": protocol, "capabilities": obj{"tools": obj{}}, "serverInfo": obj{"name": "ddm-devtools", "version": version}, "instructions": "Read-only DayZ source index. Verify heuristic results against source and actual game tools. Use batch for independent lookups."}
		case "server/discover":
			resp["result"] = obj{"serverInfo": obj{"name": "ddm-devtools", "version": version}, "capabilities": obj{"tools": obj{}}, "instructions": "Read-only DayZ source index."}
		case "ping":
			resp["result"] = obj{}
		case "tools/list":
			resp["result"] = obj{"tools": toolsList()}
		case "resources/list":
			resp["result"] = obj{"resources": []any{}}
		case "resources/templates/list":
			resp["result"] = obj{"resourceTemplates": []any{}}
		case "prompts/list":
			resp["result"] = obj{"prompts": []any{}}
		case "tools/call":
			if err := pool.submit(req.ID, req.Params); err != nil {
				resp["error"] = obj{"code": -32000, "message": err.Error()}
				if err := send(resp); err != nil { return err }
			}
			continue
		default:
			resp["error"] = obj{"code": -32601, "message": "Method not found"}
		}
		if err := send(resp); err != nil {
			return err
		}
	}
	pool.wait()
	if err := scanner.Err(); err != nil { return err }
	writer.Lock()
	defer writer.Unlock()
	return writeErr
}

func (e *Engine) mcpToolResult(params json.RawMessage) obj {
	return e.mcpToolResultContext(context.Background(), params)
}
func (e *Engine) mcpToolResultContext(ctx context.Context, params json.RawMessage) obj {
	var p Job
	err := json.Unmarshal(params, &p)
	var a Args
	if err == nil && len(p.Arguments) > 0 {
		err = json.Unmarshal(p.Arguments, &a)
	}
	var v any
	if err == nil {
		v, err = e.dispatchContext(ctx, p.Name, a)
	}
	s := ""
	if err != nil {
		s = err.Error()
	} else {
		s, err = compactResult(v)
		if err != nil { s = err.Error() }
	}
	return obj{"content": []obj{{"type": "text", "text": s}}, "isError": err != nil}
}

type rootsFlag []string

func (r *rootsFlag) String() string     { return strings.Join(*r, ";") }
func (r *rootsFlag) Set(v string) error { *r = append(*r, v); return nil }
func printJSON(v any)                   { enc := json.NewEncoder(os.Stdout); enc.SetIndent("", "  "); enc.Encode(v) }
func main() {
	if len(os.Args) < 2 {
		fmt.Println("DDM DevTools " + version + "\nUsage: ddm-devtools <doctor|benchmark|discover|ui|daemon|mcp|index|get-context|project-map|release-check|validate-changed|review-diff|impact-analysis|diagnose-log|resolve-callsite|asset-audit|search-symbols|find-class|find-method|find-references|describe|inheritance|dependencies|check-method|check-call|validate-enforce|audit|logs|read> [--root PATH] [--query NAME] [--path PATH] [--limit N]\nUse repeatable --root for vanilla sources and mod projects. MCP requires explicit roots.")
		return
	}
	cmd := os.Args[1]
	if cmd == "--version" || cmd == "version" {
		fmt.Println(version)
		return
	}
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	var roots rootsFlag
	flags.Var(&roots, "root", "Allowed source directory (repeatable)")
	q := flags.String("query", "", "Search query or class name")
	p := flags.String("path", ".", "File or directory")
	cl := flags.String("class", "", "Class filter")
	n := flags.Int("limit", 0, "Maximum results (1-100; 0=tool default)")
	budget := flags.Int("budget-bytes", 0, "Maximum JSON bytes for context/symbol search (1024-28000; 0=adaptive)")
	workshopID := flags.String("workshop-id", "", "Expected published Workshop item ID")
	prefix := flags.String("prefix", "", "Virtual PBO path prefix for asset-audit")
	kind := flags.String("kind", "all", "Symbol kind: all, class, method")
	offset := flags.Int("offset", 0, "Search result offset")
	from := flags.Int("from", 1, "First line")
	to := flags.Int("to", 0, "Last line")
	exact := flags.Bool("exact", false, "Exact match")
	argc := flags.Int("argc",-1,"Optional argument count for check-call")
	argTypes := flags.String("argument-types","","Optional comma-separated argument types (simple types only; MCP supports arrays)")
	auto := flags.Bool("auto-vanilla", false, "Add discovered vanilla source directories")
	noCache := flags.Bool("no-cache", false, "Disable persistent cache and metrics")
	trials := flags.Int("trials", 3, "Benchmark trials (1-10)")
	flags.Parse(os.Args[2:])
	if cmd!="get-context" && cmd!="search-symbols" && *n==0 { *n=20 }
	// Context and graph discovery include all configured roots by default,
	// matching the MCP API. Explicit --path still scopes the request.
	if cmd=="get-context" || cmd=="project-map" || cmd=="impact-analysis" || cmd=="search-symbols" {
		pathSet:=false
		flags.Visit(func(f *flag.Flag){if f.Name=="path"{pathSet=true}})
		if !pathSet{*p=""}
	}
	if cmd == "discover" {
		printJSON(discovery())
		return
	}
	if cmd == "ui" {
		if err := dashboard(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(roots) == 0 && cmd != "mcp" && cmd != "daemon" {
		roots = append(roots, projectRoot("."))
	}
	if (cmd == "mcp" || cmd == "daemon") && len(roots) == 0 {
		fmt.Fprintln(os.Stderr, "MCP requires explicit --root")
		os.Exit(1)
	}
	if *auto {
		roots = append(roots, discovery()["vanilla_sources"].([]string)...)
	}
	e, err := newEngine(roots)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if cmd == "benchmark" {
		v, err := e.benchmark(*trials, *q)
		if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
		printJSON(v)
		return
	}
	e.persist = !*noCache
	e.loadCache()
	if cmd == "daemon" { if err := e.serveDaemon(); err != nil { fmt.Fprintln(os.Stderr,err); os.Exit(1) }; return }
	if cmd == "mcp" {
		e.mcp()
		return
	}
	if cmd == "doctor" {
		cold := e.refresh(false)
		e.mu.RLock()
		sample := ""
		for k := range e.byName {
			sample = k
			break
		}
		e.mu.RUnlock()
		start := time.Now()
		if sample != "" {
			for i := 0; i < 100; i++ {
				e.find(sample, 5, false, "", true)
			}
		}
		printJSON(obj{"version": version, "os": runtime.GOOS, "cpu_threads": runtime.NumCPU(), "initial_index": cold, "cold_index": cold, "warm_100_lookups_ms": float64(time.Since(start).Microseconds()) / 1000, "lookup_count": e.stats()["lookups"], "note": "Initial index may reuse disk cache. Warm lookup uses RAM; no comparison to actual AI agent runtime"})
		return
	}
	names := map[string]string{"review-diff":"review_diff","search-symbols":"search_symbols","asset-audit":"asset_audit","resolve-callsite":"resolve_callsite","impact-analysis":"impact_analysis","diagnose-log":"diagnose_log","release-check":"release_check","validate-changed":"validate_changed","get-context":"get_context","project-map":"project_map","find-references":"find_references","check-call":"check_call","validate-enforce":"validate_enforce","dependencies": "dependencies", "check-method": "check_method", "index": "refresh_index", "find-class": "find_class", "find-method": "find_method", "describe": "describe_class", "inheritance": "inheritance", "audit": "audit_mod", "logs": "analyze_logs", "read": "read_source"}
	name, ok := names[cmd]
	if !ok {
		fmt.Fprintln(os.Stderr, "unknown command", cmd)
		os.Exit(1)
	}
	if *cl == "" && (cmd == "describe" || cmd == "inheritance") {
		*cl = *q
	}
	a := Args{Query: *q, Class: *cl, Path: *p, Limit: *n, From: *from, To: *to, Exact: *exact, BudgetBytes: *budget, WorkshopID: *workshopID, Prefix: *prefix, Kind: *kind, Offset: *offset}
	if *argc >= 0 { a.Argc = argc }; if *argTypes != "" { a.ArgumentTypes = strings.Split(*argTypes,",") }
	v, err := e.dispatch(name, a)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	printJSON(v)
}
