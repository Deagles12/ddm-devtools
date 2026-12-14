package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unicode/utf16"
)

func watchRecord(name string,action uint32,last bool)[]byte{
	u:=utf16.Encode([]rune(name))
	n:=12+2*len(u)
	size:=(n+3)&^3
	b:=make([]byte,size)
	if !last{binary.LittleEndian.PutUint32(b,uint32(size))}
	binary.LittleEndian.PutUint32(b[4:],action)
	binary.LittleEndian.PutUint32(b[8:],uint32(len(u)*2))
	for i,c:=range u{binary.LittleEndian.PutUint16(b[12+2*i:],c)}
	return b
}

func TestWatchNotifications(t *testing.T){
	b:=append(watchRecord("nested\\item.c",4,false),watchRecord("nested\\новий.c",5,true)...)
	names,ok:=decodeWatchNames(b)
	if !ok||!reflect.DeepEqual(names,[]string{"nested\\item.c","nested\\новий.c"}){t.Fatal(names,ok)}
	for _,bad:=range [][]byte{nil,b[:11],b[:13],watchRecord("a.c",6,true),watchRecord("a\x00.c",3,true)}{
		if _,ok:=decodeWatchNames(bad);ok{t.Fatal("accepted invalid notification")}
	}
}

func TestWatchQueueCoalescesWithoutLosingPaths(t *testing.T){
	q:=newWatchQueue()
	q.add([]string{"a","b"},false,false)
	q.add([]string{"b","c"},false,false)
	b:=q.take()
	if b.full||!reflect.DeepEqual(b.paths,[]string{"a","b","c"}){t.Fatal(b)}
	for i:=0;i<=maxWatchPaths;i++{q.add([]string{fmt.Sprint(i)},false,false)}
	b=q.take()
	if !b.full||len(b.paths)!=0{t.Fatal(b)}
	q.add(nil,false,true)
	b=q.take()
	if !b.full||!b.degraded{t.Fatal(b)}
}

func TestWatchPathRefreshMatchesFull(t *testing.T){
	e,_:=fixture(t)
	// Notifications originate at the canonical watcher root. TempDir may
	// use a short Windows alias, which intentionally triggers reconciliation.
	r:=e.roots[0]
	p:=filepath.Join(r,"changed.c")
	old:=filepath.Join(r,"removed.c")
	put(t,p,"class Before { void OldMethod() {} }")
	put(t,old,"class Removed {}")
	e.refresh(false)
	put(t,p,"class After { void NewMethod() {} }")
	if err:=os.Remove(old);err!=nil{t.Fatal(err)}
	add:=filepath.Join(r,"added.c")
	put(t,add,"class Added {}")
	v:=e.refreshPaths([]string{p,old,add,p})
	if v["path_refreshes"]!=1||v["full_refreshes"]!=1{t.Fatal(v)}
	snapshot:=func()string{
		b,err:=json.Marshal([]any{e.entries,e.byName,e.methods,e.refs})
		if err!=nil{t.Fatal(err)}
		return string(b)
	}
	got:=snapshot()
	e.refresh(true)
	if got!=snapshot(){t.Fatal("path update differs from full rebuild")}
	if e.stats()["full_refreshes"]!=2{t.Fatal(e.stats())}
}

func TestWatchDirectoryAndUnknownPathFallback(t *testing.T){
	e,r:=fixture(t)
	dir:=filepath.Join(r,"nested")
	p:=filepath.Join(dir,"item.c")
	put(t,p,"class Nested {}")
	e.refresh(false)
	if err:=os.RemoveAll(dir);err!=nil{t.Fatal(err)}
	v:=e.refreshPaths([]string{dir})
	if v["full_refreshes"]!=2||v["path_refreshes"]!=0{t.Fatal(v)}
	if _,ok:=e.entries[p];ok{t.Fatal("stale descendant")}
	v=e.refreshPaths([]string{filepath.Join(t.TempDir(),"outside.c")})
	if v["full_refreshes"]!=3{t.Fatal(v)}
}

func BenchmarkWatchPathRefresh(b *testing.B){
	r:=b.TempDir()
	for i:=0;i<1000;i++{
		p:=filepath.Join(r,fmt.Sprintf("file%04d.c",i))
		if err:=os.WriteFile(p,[]byte(fmt.Sprintf("class Example%d {}",i)),0600);err!=nil{b.Fatal(err)}
	}
	e,err:=newEngine([]string{r});if err!=nil{b.Fatal(err)}
	e.refresh(false)
	p:=filepath.Join(e.roots[0],"file0000.c")
	b.Run("full_metadata",func(b *testing.B){
		b.ReportAllocs()
		for i:=0;i<b.N;i++{e.invalidate();e.refresh(false)}
	})
	b.Run("changed_path",func(b *testing.B){
		b.ReportAllocs()
		for i:=0;i<b.N;i++{e.refreshPaths([]string{p})}
	})
}
