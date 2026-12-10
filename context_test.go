package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestContextRankingBudgetAndScope(t *testing.T) {
	e,r:=fixture(t)
	v,err:=e.getContext(Args{Query:"ItemBase EEInit",BudgetBytes:2048,Limit:10})
	if err!=nil { t.Fatal(err) }
	rows:=v["results"].([]obj)
	if len(rows)==0 || rows[0]["class"]!="ItemBase" || rows[0]["method"]!="EEInit" { t.Fatal(v) }
	b,err:=json.Marshal(v)
	if err!=nil||len(b)>2048 { t.Fatal(len(b),err) }
	if _,err=e.getContext(Args{Query:"EEInit",Path:t.TempDir()});err==nil { t.Fatal("outside root accepted") }
	if _,err=e.getContext(Args{Query:"EEInit",Path:r,BudgetBytes:20});err==nil { t.Fatal("invalid budget accepted") }
	pm,err:=e.projectMap(Args{Path:r})
	if err!=nil||pm["total_groups"]!=1 { t.Fatal(pm,err) }
}
func TestUnchangedIndexAndReplacement(t *testing.T) {
	e,r:=fixture(t)
	e.refresh(false)
	e.last=time.Time{}
	e.refresh(false)
	v,err:=e.find("ItemBase",5,false,"",true)
	if err!=nil||v["total"]!=2 { t.Fatal(v,err) }
	p:=filepath.Join(r,"4_World","items.c")
	if err=os.Remove(p);err!=nil{t.Fatal(err)}
	put(t,filepath.Join(r,"4_World","replacement.c"),"class Replacement { void Ping() {} }")
	e.last=time.Time{}
	e.refresh(false)
	v,err=e.find("Replacement",5,false,"",true)
	if err!=nil||v["total"]!=1{t.Fatal(v,err)}
	v,err=e.find("ItemBase",5,false,"",true)
	if err!=nil||v["total"]!=0{t.Fatal(v,err)}
}
func BenchmarkContext(b *testing.B) {
	r:=b.TempDir()
	if err:=os.WriteFile(filepath.Join(r,"market.c"),[]byte("class MarketService { void ProcessTransaction() {} }"),0600);err!=nil{b.Fatal(err)}
	e,err:=newEngine([]string{r})
	if err!=nil{b.Fatal(err)}
	e.refresh(false)
	b.ReportAllocs()
	b.ResetTimer()
	for i:=0;i<b.N;i++ { if _,err=e.getContext(Args{Query:"MarketService ProcessTransaction",BudgetBytes:4096});err!=nil{b.Fatal(err)} }
}

func TestDeltaMatchesFullRebuild(t *testing.T) {
	e,r:=fixture(t)
	p:=filepath.Join(r,"4_World","second.c")
	put(t,p,"class Other { void EEInit() { x.SetHealth(1); } }")
	e.refresh(false)
	put(t,p,"class OtherChanged { void Changed() { x.SetQuantity(123); } }")
	e.invalidate()
	e.refresh(false)
	snapshot:=func()string{
		b,err:=json.Marshal([]any{e.byName,e.methods,e.refs})
		if err!=nil{t.Fatal(err)}
		return string(b)
	}
	got:=snapshot()
	e.refresh(true)
	if want:=snapshot();got!=want{t.Fatal("delta and full rebuild differ",got,want)}
}

func TestContextPrefersExactCompoundIdentifier(t *testing.T) {
	e,r:=fixture(t)
	put(t,filepath.Join(r,"a.c"),"class A { void GetItemQuantityExtra() {} }")
	put(t,filepath.Join(r,"z.c"),"class Z { void GetItemQuantity() {} }")
	v,err:=e.getContext(Args{Query:"GetItemQuantity",Limit:1,BudgetBytes:4096})
	if err!=nil{t.Fatal(err)}
	rows:=v["results"].([]obj)
	if len(rows)!=1||rows[0]["method"]!="GetItemQuantity"{t.Fatal(v)}
}
