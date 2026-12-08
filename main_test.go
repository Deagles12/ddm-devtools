package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) (*Engine, string) {
	t.Helper()
	r := t.TempDir()
	put(t, filepath.Join(r, "4_World", "items.c"), `// class Fake { }
class EntityAI { proto native void SetHealth(float health); };
class ItemBase: EntityAI { void ItemBase() {} void ~ItemBase() {} override void EEInit() { Print("{ not code }"); } int GetQuantity() { return 1; } };
modded class ItemBase { override void EEInit() { super.EEInit(); } };`)
	e, err := newEngine([]string{r})
	if err != nil {
		t.Fatal(err)
	}
	return e, r
}
func TestIndex(t *testing.T) {
	e, _ := fixture(t)
	s := e.refresh(false)
	if s["classes"] != 3 || s["methods"] != 6 {
		t.Fatal(s)
	}
	r, err := e.find("ItemBase", 20, false, "", true)
	if err != nil || r["total"] != 2 {
		t.Fatal(r, err)
	}
	r, err = e.find("EEInit", 20, true, "ItemBase", true)
	if err != nil || r["total"] != 2 {
		t.Fatal(r, err)
	}
	r, _ = e.inheritance("ItemBase", 20)
	if len(r["nodes"].([]obj)) != 3 {
		t.Fatal(r)
	}
	r, _ = e.find("Fake", 20, false, "", true)
	if r["total"] != 0 {
		t.Fatal(r)
	}
}
func TestRefresh(t *testing.T) {
	e, r := fixture(t)
	e.refresh(false)
	p := filepath.Join(r, "4_World", "new.c")
	put(t, p, "class NewClass { void Test() {} }")
	e.last = time.Time{}
	s := e.refresh(false)
	if s["classes"] != 4 || s["cache_hits"] != 1 {
		t.Fatal(s)
	}
	os.Remove(p)
	e.last = time.Time{}
	s = e.refresh(false)
	if s["classes"] != 3 {
		t.Fatal(s)
	}
}
func TestAudit(t *testing.T) {
	e, r := fixture(t)
	put(t, filepath.Join(r, "types.xml"), `<types><type name="A"/><type name="a"/></types>`)
	put(t, filepath.Join(r, "Addons", "mod.pbo"), "fixture")
	put(t, filepath.Join(r, "config.cpp"), "class CfgPatches { class Broken { }; ")
	v, err := e.audit(r, 20)
	if err != nil || v["total_findings"] != 4 {
		t.Fatal(v, err)
	}
}
func TestLogs(t *testing.T) {
	e, r := fixture(t)
	p := filepath.Join(r, "test.RPT")
	put(t, p, "12:00:00 ERROR Missing X\n12:00:01 ERROR Missing X\n12:00:02 normal\n")
	v, err := e.logs(p, 20)
	if err != nil || v["matching_lines"] != 2 || v["unique_messages"] != 1 {
		t.Fatal(v, err)
	}
}
func TestBoundary(t *testing.T) {
	e, r := fixture(t)
	other := t.TempDir()
	p := filepath.Join(other, "secret.txt")
	put(t, p, "secret")
	if _, err := e.source(p, 1, 1); err == nil {
		t.Fatal("outside root accepted")
	}
	if _, err := e.source(filepath.Join(r, "..", "missing"), 1, 1); err == nil {
		t.Fatal("missing accepted")
	}
	link := filepath.Join(r, "link.txt")
	if os.Symlink(p, link) == nil {
		if _, err := e.source(link, 1, 1); err == nil {
			t.Fatal("symlink escape accepted")
		}
	}
}
func TestBatch(t *testing.T) {
	e, _ := fixture(t)
	jobs := []Job{{"find_class", json.RawMessage(`{"query":"ItemBase"}`)}, {"find_method", json.RawMessage(`{"query":"EEInit"}`)}}
	v, err := e.call("batch", Args{Jobs: jobs})
	if err != nil || len(v.(obj)["results"].([]obj)) != 2 {
		t.Fatal(v, err)
	}
}
func TestBound(t *testing.T) {
	if _, err := compactResult(strings.Repeat("x", 33000)); err == nil {
		t.Fatal("oversized output accepted")
	}
}
