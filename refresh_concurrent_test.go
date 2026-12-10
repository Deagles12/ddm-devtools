package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRefreshReadersAndInvalidation(t *testing.T) {
	e,r:=fixture(t)
	e.refresh(false)
	put(t,filepath.Join(r,"new.c"),"class NewConcurrent {}")
	started,release,done:=make(chan struct{}),make(chan struct{}),make(chan struct{})
	defer func(){ select{case <-release:default:close(release)}; <-done }()
	e.invalidate()
	go func(){
		defer close(done)
		e.refreshWithScan(false,func(previous map[string]Entry,force bool)indexScan{
			close(started)
			<-release
			return e.scanIndex(previous,force)
		})
	}()
	select{case <-started:case <-time.After(3*time.Second):t.Fatal("scan did not begin")}
	results:=make(chan bool,1)
	go func(){
		v,err:=e.find("ItemBase",5,false,"",true)
		results<-err==nil&&v["total"]==2&&e.stats()["refresh_in_progress"]==true
	}()
	select{
	case ok:=<-results:if !ok{t.Fatal("reader could not use previous index")}
	case <-time.After(3*time.Second):t.Fatal("reader blocked behind scan")
	}
	// An invalidation while the writer is scanning should remain pending.
	e.invalidate()
	close(release)
	select{case <-done:case <-time.After(3*time.Second):t.Fatal("refresh did not complete")}
	e.mu.Lock()
	pending:=e.last.IsZero()
	e.mu.Unlock()
	if !pending{t.Fatal("invalidation was lost")}
	v,err:=e.find("NewConcurrent",5,false,"",true)
	if err!=nil||v["total"]!=1{t.Fatal(v,err)}
	if e.stats()["refresh_in_progress"]!=false{t.Fatal("refresh flag stuck")}
}
