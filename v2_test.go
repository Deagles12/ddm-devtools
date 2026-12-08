package main

import (
	"os"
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
