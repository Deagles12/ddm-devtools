package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestSymbolSearchRankingAndPagination(t *testing.T){
	e,r:=fixture(t)
	put(t,filepath.Join(r,"other.c"),"class ItemBaseExtra { void EEInit(int n) {} void EEInit(float n) {} }\nclass ItemBaze {}")
	v,err:=e.searchSymbols(Args{Query:"ItemBase",Kind:"class",Limit:1})
	if err!=nil{t.Fatal(err)}
	rows:=v["results"].([]obj)
	if len(rows)!=1||rows[0]["match"]!="exact"||v["next_offset"]!=1||v["total"]!=4{t.Fatal(v)}
	v,err=e.searchSymbols(Args{Query:"ItemBase",Kind:"class",Limit:10,Offset:2})
	if err!=nil{t.Fatal(err)}
	rows=v["results"].([]obj)
	if len(rows)!=2||rows[0]["match"]!="prefix"||rows[1]["match"]!="fuzzy"||v["next_offset"]!=nil{t.Fatal(v)}
	v,err=e.searchSymbols(Args{Query:"EEInit",Kind:"method",Class:"ItemBaseExtra",BudgetBytes:1024})
	if err!=nil||v["total"]!=2{t.Fatal(v,err)}
	b,err:=json.Marshal(v)
	if err!=nil||len(b)>1024{t.Fatal(len(b),err)}
}
func TestSymbolSearchScopeAndTypo(t *testing.T){
	e,r:=fixture(t)
	v,err:=e.searchSymbols(Args{Query:"GetQuantit",Kind:"method",Path:filepath.Join(r,"4_World")})
	if err!=nil||v["total"]!=1{t.Fatal(v,err)}
	v,err=e.searchSymbols(Args{Query:"GetQuantaty",Kind:"method"})
	if err!=nil||v["total"]!=1||v["results"].([]obj)[0]["match"]!="fuzzy"{t.Fatal(v,err)}
	if _,err=e.searchSymbols(Args{Query:"ItemBase",Path:t.TempDir()});err==nil{t.Fatal("outside scope accepted")}
	if _,err=e.searchSymbols(Args{Query:"ItemBase",Offset:-1});err==nil{t.Fatal("negative offset accepted")}
}
func TestSymbolDistance(t *testing.T){
	for _,c:=range []struct{a,b string;cap,want int}{
		{"abcd","abce",1,1},{"abcd","abc",1,1},{"abcd","xyz",1,2},{"","abc",2,3},{"abc","abc",1,0},
	}{if got:=symbolDistance(c.a,c.b,c.cap);got!=c.want{t.Fatal(c,got)}}
}
