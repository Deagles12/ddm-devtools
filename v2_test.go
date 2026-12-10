package main

import (
	"os"
	"strings"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistentCache(t *testing.T) {
	e, r := fixture(t)
	t.Setenv("DDM_DEVTOOLS_HOME", t.TempDir())
	e.persist = true
	e.refresh(false)
	f, err := newEngine([]string{r})
	if err != nil {
		t.Fatal(err)
	}
	f.persist = true
	f.loadCache()
	s := f.refresh(false)
	if s["disk_entries_loaded"] != 1 || s["files_parsed"] != 0 || s["cache_hits"] != 1 {
		t.Fatal(s)
	}
	put(t, filepath.Join(r, "4_World", "items.c"), "class Updated { void NewMethod() {} }")
	f.last = time.Time{}
	s = f.refresh(false)
	if s["classes"] != 1 || s["files_parsed"] != 1 {
		t.Fatal(s)
	}
	os.Remove(filepath.Join(r, "4_World", "items.c"))
	f.last = time.Time{}
	if f.refresh(false)["files"] != 0 {
		t.Fatal("deleted file retained")
	}
}
func TestCorruptCache(t *testing.T) {
	e, r := fixture(t)
	t.Setenv("DDM_DEVTOOLS_HOME", t.TempDir())
	e.persist = true
	put(t, e.cachePath(), "not json")
	e.loadCache()
	if e.refresh(false)["files_parsed"] != 1 {
		t.Fatal(r)
	}
}
func TestDiscovery(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "vanilla", "scripts", "4_World", "test.c"), "class Example {}")
	t.Setenv("DDM_DEVTOOLS_HOME", d)
	t.Setenv("DAYZ_VANILLA_SCRIPTS", "")
	if len(discovery()["vanilla_sources"].([]string)) < 1 {
		t.Fatal("vanilla not discovered")
	}
}
func TestProjectRoot(t *testing.T) {
	r := t.TempDir()
	put(t, filepath.Join(r, "config.cpp"), "class CfgPatches {};")
	p := filepath.Join(r, "scripts", "4_World")
	os.MkdirAll(p, 0700)
	if projectRoot(p) != r {
		t.Fatal(projectRoot(p))
	}
}
func TestDependencies(t *testing.T) {
	e, _ := fixture(t)
	v, err := e.dependencies("EntityAI", 20)
	if err != nil || v["total_children"] != 1 {
		t.Fatal(v, err)
	}
	v, err = e.checkMethod("SetHealth", "ItemBase")
	if err != nil || v["found"] != true {
		t.Fatal(v, err)
	}
	v, _ = e.checkMethod("Missing", "ItemBase")
	if v["found"] != false {
		t.Fatal(v)
	}
}
func TestMetrics(t *testing.T) {
	t.Setenv("DDM_DEVTOOLS_HOME", t.TempDir())
	t.Setenv("DDM_NO_METRICS", "0")
	recordMetric("find_class", time.Now(), obj{"a": 1}, nil)
	v := metricSummary()
	if v["calls"] != 1 || v["response_bytes"] != 7 {
		t.Fatal(v)
	}
}

func TestCacheShardsPreserveUnchangedRoot(t *testing.T) {
	mod,vanilla:=t.TempDir(),t.TempDir()
	t.Setenv("DDM_DEVTOOLS_HOME",t.TempDir())
	a,b:=filepath.Join(mod,"a.c"),filepath.Join(vanilla,"b.c")
	put(t,a,"class Mod {}")
	put(t,b,"class Vanilla {}")
	e,err:=newEngine([]string{mod,vanilla})
	if err!=nil {t.Fatal(err)}
	e.persist=true
	e.refresh(false)
	a,err=canonical(a);if err!=nil{t.Fatal(err)}
	b,err=canonical(b);if err!=nil{t.Fatal(err)}
	shardA,shardB:=e.cacheShardKey(a),e.cacheShardKey(b)
	if shardA==shardB {t.Fatal("roots share a shard")}
	pathB:=filepath.Join(e.cachePath()+".parts",shardB)
	stamp:=time.Unix(1000000000,0)
	if err=os.Chtimes(pathB,stamp,stamp);err!=nil{t.Fatal(err)}
	before,err:=os.Stat(pathB);if err!=nil{t.Fatal(err)}
	put(t,a,"class ModChanged { void NewMethod() {} }")
	e.invalidate()
	s:=e.refresh(false)
	if s["cache_error"]!=""{t.Fatal(s)}
	after,err:=os.Stat(pathB)
	if err!=nil||!after.ModTime().Equal(before.ModTime()){t.Fatal("unchanged shard rewritten",err)}
	f,err:=newEngine([]string{mod,vanilla});if err!=nil{t.Fatal(err)}
	f.persist=true
	f.loadCache()
	if s:=f.refresh(false);s["disk_entries_loaded"]!=2||s["files_parsed"]!=0{t.Fatal(s)}
	if err=os.Remove(a);err!=nil{t.Fatal(err)}
	f.invalidate()
	f.refresh(false)
	g,err:=newEngine([]string{mod,vanilla});if err!=nil{t.Fatal(err)}
	g.persist=true
	g.loadCache()
	if len(g.entries)!=1{t.Fatal(g.entries)}
}

func TestLegacyCacheMigrationAndCorruptShard(t *testing.T) {
	e,r:=fixture(t)
	t.Setenv("DDM_DEVTOOLS_HOME",t.TempDir())
	e.refresh(false)
	e.persist=true
	if err:=writeDiskIndex(e.cachePath(),diskIndex{version,e.roots,e.entries});err!=nil{t.Fatal(err)}
	f,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	f.persist=true
	f.loadCache()
	if !f.cacheMigration||len(f.entries)!=1{t.Fatal("legacy cache not loaded")}
	if s:=f.refresh(false);s["files_parsed"]!=0||s["cache_error"]!=""{t.Fatal(s)}
	dir:=f.cachePath()+".parts"
	items,err:=os.ReadDir(dir);if err!=nil||len(items)!=1{t.Fatal(items,err)}
	p:=filepath.Join(dir,items[0].Name())
	put(t,p,strings.Repeat("corrupt",10))
	g,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	g.persist=true
	g.loadCache()
	if s:=g.refresh(false);s["files_parsed"]!=1||s["cache_error"]!=""{t.Fatal(s)}
}
