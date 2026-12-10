package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAdaptiveContextBudget(t *testing.T) {
	e,r:=fixture(t)
	for i:=0;i<16;i++ {
		put(t,filepath.Join(r,fmt.Sprintf("class%02d.c",i)),fmt.Sprintf("class Class%d {\n void ProcessItem() {}\n// %s\n}\n",i,strings.Repeat("example ",20)))
	}
	a:=Args{Query:"ProcessItem"}
	v,err:=e.getContext(a)
	if err!=nil {t.Fatal(err)}
	b,err:=json.Marshal(v)
	if err!=nil||len(b)>2048||len(v["results"].([]obj))>3||v["truncated"]!=true {t.Fatal(len(b),v,err)}
	first:=v["results"].([]obj)[0]
	if first["method"]!="ProcessItem"||first["signature"]=="" {t.Fatal(first)}
	a.BudgetBytes=12000;a.Limit=12
	wide,err:=e.getContext(a)
	if err!=nil {t.Fatal(err)}
	w,err:=json.Marshal(wide)
	if err!=nil||len(w)>12000||len(wide["results"].([]obj))<=len(v["results"].([]obj))||len(w)<=len(b) {t.Fatal(len(w),wide,err)}
}

func TestContextRankCacheFreshness(t *testing.T) {
	e,r:=fixture(t)
	p:=filepath.Join(r,"query.c")
	put(t,p,"class Example {\n void SpecialProbe() {}\n // old body\n}\n")
	a:=Args{Query:"SpecialProbe",Path:r,Limit:1,BudgetBytes:4096}
	v,err:=e.getContext(a);if err!=nil{t.Fatal(err)}
	k:=contextRankKey{a.Query,r,1}
	canonicalRoot,err:=canonical(r);if err!=nil{t.Fatal(err)}
	k.scope=canonicalRoot
	if _,ok:=e.contextRanks.get(k);!ok{t.Fatal("ranking not cached")}
	second,err:=e.getContext(a);if err!=nil||!reflect.DeepEqual(v,second){t.Fatal(v,second,err)}
	put(t,p,"class Example {\n void SpecialProbe() {}\n // new body\n}\n")
	// Rankings may use the published index, but excerpts must be live.
	second,err=e.getContext(a);if err!=nil{t.Fatal(err)}
	data,_:=json.Marshal(second)
	if !strings.Contains(string(data),"new body")||strings.Contains(string(data),"old body"){t.Fatal(second)}
	put(t,p,"class Example { void ReplacementProbe() {} }")
	e.invalidate();e.refresh(false)
	if _,ok:=e.contextRanks.get(k);ok{t.Fatal("ranking survived index delta")}
	third,err:=e.getContext(a);if err!=nil{t.Fatal(err)}
	for _,row:=range third["results"].([]obj){if row["method"]=="SpecialProbe"{t.Fatal(third)}}
}

func TestSymbolRankCachePaginationAndInvalidation(t *testing.T) {
	e,r:=fixture(t)
	p:=filepath.Join(r,"extra.c")
	put(t,p,"class ItemBaseExtra {}")
	a:=Args{Query:"ItemBase",Kind:"class",Limit:1}
	first,err:=e.searchSymbols(a);if err!=nil{t.Fatal(err)}
	k:=symbolRankKey{"itembase","class"}
	if _,ok:=e.symbolRanks.get(k);!ok{t.Fatal("symbol ranking not cached")}
	a.Offset=first["next_offset"].(int)
	second,err:=e.searchSymbols(a);if err!=nil{t.Fatal(err)}
	if second["offset"]!=1||second["total"]!=first["total"]{t.Fatal(second)}
	if err=os.Remove(p);err!=nil{t.Fatal(err)}
	e.invalidate();e.refresh(false)
	if _,ok:=e.symbolRanks.get(k);ok{t.Fatal("symbol cache survived deletion")}
	a.Offset=0
	third,err:=e.searchSymbols(a);if err!=nil||third["total"]!=2{t.Fatal(third,err)}
}

func TestRankCacheBound(t *testing.T) {
	var c rankCache[int,int]
	for i:=0;i<rankCacheLimit*2;i++{c.put(i,i)}
	if len(c.values)!=rankCacheLimit||len(c.order)!=rankCacheLimit{t.Fatal(len(c.values))}
	if _,ok:=c.get(0);ok{t.Fatal("old entry retained")}
	if v,ok:=c.get(rankCacheLimit*2-1);!ok||v!=rankCacheLimit*2-1{t.Fatal(v)}
	c.clear()
	if len(c.values)!=0||len(c.order)!=0{t.Fatal("clear failed")}
}

func BenchmarkRepeatedSymbolRank(b *testing.B) {
	r:=b.TempDir()
	var source strings.Builder
	for i:=0;i<4000;i++{fmt.Fprintf(&source,"class Generated%d { void ProcessItem%d() {} }\n",i,i)}
	if err:=os.WriteFile(filepath.Join(r,"generated.c"),[]byte(source.String()),0600);err!=nil{b.Fatal(err)}
	e,err:=newEngine([]string{r});if err!=nil{b.Fatal(err)}
	e.refresh(false)
	a:=Args{Query:"ProcessItem100",Kind:"method",Limit:5}
	for _,cold:=range []bool{false,true}{
		name:="cached";if cold{name="uncached"}
		b.Run(name,func(b *testing.B){
			b.ReportAllocs()
			for i:=0;i<b.N;i++{
				if cold{e.symbolRanks.clear()}
				if _,err:=e.searchSymbolsContext(context.Background(),a);err!=nil{b.Fatal(err)}
			}
		})
	}
}
