package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestSemanticContextGraphAndSlice(t *testing.T){
	e,r:=fixture(t)
	put(t,filepath.Join(r,"transaction.c"),"class Transaction {\n void ProcessTransaction() {\n  ValidateBalance();\n }\n void ValidateBalance() {\n  Print(1);\n }\n void Unrelated() {}\n}")
	v,err:=e.getContext(Args{Query:"ProcessTransaction"})
	if err!=nil {t.Fatal(err)}
	rows:=v["results"].([]obj)
	if len(rows)<2||rows[0]["method"]!="ProcessTransaction"{t.Fatal(v)}
	found:=false
	for _,row:=range rows {
		if row["method"]=="ValidateBalance"&&row["relation"]=="lexical_call_candidate"{found=true}
		if row["method"]=="ProcessTransaction"{
			lines,ok:=row["source"].([]string);if !ok{t.Fatal(row)}
			if strings.Contains(strings.Join(lines,"\n"),"void ValidateBalance") {t.Fatal("slice crossed method boundary",row)}
		}
	}
	if !found{t.Fatal("missing call neighbor",v)}
	b,err:=json.Marshal(v);if err!=nil||len(b)>2048{t.Fatal(len(b),err)}
}

func TestSemanticContextAmbiguousCallsAndStaleSlices(t *testing.T){
	e,r:=fixture(t)
	p:=filepath.Join(r,"entry.c")
	put(t,p,"class Entry {\n void UniqueEntry() {\n  SharedCall();\n }\n}")
	put(t,filepath.Join(r,"a.c"),"class A { void SharedCall() {} }")
	put(t,filepath.Join(r,"b.c"),"class B { void SharedCall() {} }")
	v,err:=e.getContext(Args{Query:"UniqueEntry"})
	if err!=nil{t.Fatal(err)}
	for _,row:=range v["results"].([]obj){if row["method"]=="SharedCall"{t.Fatal("ambiguous candidate expanded",v)}}
	put(t,p,"class Entry {\n void UniqueEntry() {\n  SharedCall();\n  Print(999);\n }\n}")
	v,err=e.getContext(Args{Query:"UniqueEntry"})
	if err!=nil{t.Fatal(err)}
	data,_:=json.Marshal(v)
	if !strings.Contains(string(data),"Print(999)") {t.Fatal("stale slice hid live source",v)}
}

func TestMethodRegionsIgnoreCommentsAndLiterals(t *testing.T) {
	src:="class A {\n void Test() {\n // Fake();\n Print(\"Fake2()\");\n Real();\n }\n void Other() {}\n}"
	tokens,issues:=lex(src)
	var regions []methodRegion
	_,issues=parseTokensWithRegions(tokens,issues,"a.c",".",&regions)
	if len(issues)!=0||len(regions)!=2 {t.Fatal(regions,issues)}
	if regions[0].From!=2||regions[0].To!=6||strings.Join(regions[0].Calls,",")!="Print,Real"{t.Fatal(regions)}
}
