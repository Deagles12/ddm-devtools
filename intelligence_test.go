package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestImpactTransitiveAndCycle(t *testing.T){
	r:=t.TempDir()
	put(t,filepath.Join(r,"a.c"),"class Base { void Run() {} }\nclass Middle extends Base {}\nclass Leaf extends Middle { override void Run() { super.Run(); } }\nclass Other { void Test() { x.Run(); } }")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.impactAnalysis(Args{Class:"Base",Query:"Run"})
	if err!=nil||v["descendant_names"]!=2||v["method_declarations_total"]!=2||v["reference_candidates_total"].(int)<3{t.Fatal(v,err)}
	if _,err=e.impactAnalysis(Args{Class:"Base",Path:t.TempDir()});err==nil{t.Fatal("outside scope accepted")}
	put(t,filepath.Join(r,"cycle.c"),"class A extends B {}\nclass B extends A {}")
	e.invalidate()
	v,err=e.impactAnalysis(Args{Class:"A"})
	if err!=nil||v["descendant_names"]!=1{t.Fatal(v,err)}
}

func TestDiagnoseLogSourceCorrelation(t *testing.T){
	r:=t.TempDir()
	p:=filepath.Join(r,"scripts","4_World","Market.c")
	put(t,p,"class Market {\n void Run() {\n  x.Test();\n }\n}")
	log:=filepath.Join(r,"script.log")
	put(t,log,"12:00:00 Null pointer exception\nFunction: 'Run'\nFile: 'MyMod/scripts/4_World/Market.c'\nLine: 3\n12:01:00 ERROR scripts/4_World/Missing.c:8\n")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.diagnoseLog(Args{Path:log})
	if err!=nil{t.Fatal(err)}
	rows:=v["events"].([]obj)
	canonicalPath,err:=canonical(p)
	if err!=nil{t.Fatal(err)}
	if len(rows)!=2||rows[0]["source_status"]!="matched_path_candidate"||rows[0]["source_file"]!=canonicalPath||rows[0]["reported_line"]!=3||rows[1]["source_status"]!="not_indexed"{t.Fatal(rows)}
	if _,ok:=rows[0]["source"];!ok{t.Fatal(rows[0])}
	put(t,filepath.Join(r,"duplicate","scripts","4_World","Market.c"),"class Other {}")
	e.invalidate()
	v,err=e.diagnoseLog(Args{Path:log})
	if err!=nil||v["events"].([]obj)[0]["source_status"]!="ambiguous"{t.Fatal(v,err)}
	if _,err=e.diagnoseLog(Args{Path:filepath.Join(t.TempDir(),"outside.log")});err==nil{t.Fatal("outside path accepted")}
}
func TestLogPathMatching(t *testing.T){
	if pathMatchScore("mod\\scripts\\a.c","C:/work/scripts/a.c")!=2{t.Fatal("suffix matching failed")}
	if pathMatchScore("a.c","C:/work/ba.c")!=0{t.Fatal("partial name matched")}
}
func TestIntelligenceResponseBound(t *testing.T){
	row:=obj{"value":make([]byte,30000)}
	v,err:=trimRows(obj{"events":[]obj{row}},"events")
	if err!=nil||v["events_truncated"]!=true{t.Fatal(v,err)}
	b,err:=json.Marshal(v)
	if err!=nil||len(b)>28000{t.Fatal(len(b),err)}
}
