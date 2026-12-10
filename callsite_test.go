package main

import (
	"path/filepath"
	"testing"
)

func TestResolveCallsiteReceiverCandidates(t *testing.T){
	r:=t.TempDir()
	p:=filepath.Join(r,"calls.c")
	put(t,p,"class Item { void Act(int n) {} }\nclass Other { void Act() {} }\nclass Child extends Item {\n void Run(Item param) {\n  param.Act(1);\n  { Other param; param.Act(); }\n  param.Act(2);\n  this.Act(3); super.Act(4);\n  unknown.Act();\n }\n}")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	check:=func(line int,types ...string){
		t.Helper()
		v,err:=e.resolveCallsite(Args{Path:p,From:line,Query:"Act"})
		if err!=nil{t.Fatal(err)}
		rows:=v["calls"].([]obj)
		if len(rows)!=len(types){t.Fatal(line,rows)}
		for i,typ:=range types{if rows[i]["receiver_type_candidate"]!=typ{t.Fatal(line,rows[i])}}
	}
	check(5,"Item")
	check(6,"Other")
	check(7,"Item")
	check(8,"Child","Item")
	check(9,"")
	if _,err=e.resolveCallsite(Args{Path:filepath.Join(t.TempDir(),"bad.c"),From:1});err==nil{t.Fatal("outside path accepted")}
}
func TestResolveCallsiteModdedSuperAndUnknown(t *testing.T){
	r:=t.TempDir()
	p:=filepath.Join(r,"calls.c")
	put(t,p,"class Item { void Act() {} }\nmodded class Item { void Run() { super.Act(); } }")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.resolveCallsite(Args{Path:p,From:2,Query:"Act"})
	if err!=nil{t.Fatal(err)}
	rows:=v["calls"].([]obj)
	if len(rows)!=1||rows[0]["receiver_origin"]!="modded_or_unknown_base"||rows[0]["status"]!="unresolved"{t.Fatal(rows)}
}
