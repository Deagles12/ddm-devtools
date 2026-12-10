package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

func TestParallelIndexEquivalent(t *testing.T){
	e,r:=fixture(t)
	for i:=0;i<32;i++{
		put(t,filepath.Join(r,fmt.Sprintf("mod%02d.c",i)),fmt.Sprintf("class Mod%d extends ItemBase { void Run() { Print(1); } }",i))
	}
	one:=e.scanIndexWithWorkers(nil,true,1)
	four:=e.scanIndexWithWorkers(nil,true,4)
	a,err:=json.Marshal(one.next);if err!=nil{t.Fatal(err)}
	b,err:=json.Marshal(four.next);if err!=nil{t.Fatal(err)}
	if string(a)!=string(b)||one.reads!=four.reads||four.reads!=33||one.skipped!=four.skipped{t.Fatal("parallel scan differs",one.reads,four.reads)}
}
func TestExplicitRefreshIgnoresFreshnessWindow(t *testing.T){
	e,r:=fixture(t)
	e.refresh(false)
	put(t,filepath.Join(r,"fresh.c"),"class NewFresh {}")
	if _,err:=e.call("refresh_index",Args{});err!=nil{t.Fatal(err)}
	v,err:=e.find("NewFresh",5,false,"",true)
	if err!=nil||v["total"]!=1{t.Fatal(v,err)}
}
