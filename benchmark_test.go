package main

import "testing"

func TestBenchmarkReport(t *testing.T){
	e,_:=fixture(t)
	v,err:=e.benchmark(2,"ItemBase")
	if err!=nil{t.Fatal(err)}
	if v["files"]!=1||v["trials"]!=2{t.Fatal(v)}
	index:=v["index_scan"].(obj)
	if index["comparable"]!=true||len(index["parallel_ms"].([]float64))!=2{t.Fatal(index)}
	if v["warm_tools"].(obj)["exact_class_lookup_response_bytes"].(int)<=0{t.Fatal(v)}
	if e.indexReady||len(e.entries)!=0{t.Fatal("benchmark changed original engine")}
	if _,err=e.benchmark(0,"");err==nil{t.Fatal("invalid trial count accepted")}
}
func TestBenchmarkMedian(t *testing.T){
	if benchmarkMedian([]float64{7,1,3,5})!=4||benchmarkMedian([]float64{4,1,2})!=2{t.Fatal("wrong median")}
}
