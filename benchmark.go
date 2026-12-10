package main

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"time"
)

func durationMS(d time.Duration)float64{return float64(d.Nanoseconds())/1e6}
func benchmarkMedian(values []float64)float64{
	v:=append([]float64(nil),values...)
	sort.Float64s(v)
	n:=len(v)
	if n==0{return 0}
	if n%2==0{return (v[n/2-1]+v[n/2])/2}
	return v[n/2]
}

// Benchmark uses a fresh, non-persistent engine; no project writes, daemon,
// metrics, or LLM requests. Filesystem caches are not flushed.
func(e *Engine)benchmark(trials int,query string)(obj,error){
	if trials<1||trials>10{return nil,fmt.Errorf("trials must be 1..10")}
	fresh,err:=newEngine(e.roots);if err!=nil{return nil,err}
	workers:=min(4,runtime.GOMAXPROCS(0))
	single,parallel,unchanged:=[]float64{},[]float64{},[]float64{}
	var baseline indexScan
	comparable:=true
	var files,skipped int
	run:=func(n int)(indexScan,float64){
		start:=time.Now()
		result:=fresh.scanIndexWithWorkers(nil,true,n)
		return result,durationMS(time.Since(start))
	}
	for i:=0;i<trials;i++{
		var one,many indexScan
		var t1,t2 float64
		// Alternate ordering to reduce systematic filesystem warm-up bias.
		if i%2==0{one,t1=run(1);many,t2=run(workers)}else{many,t2=run(workers);one,t1=run(1)}
		single=append(single,t1);parallel=append(parallel,t2)
		files=len(many.next);skipped=many.skipped
		if len(one.next)!=files||one.reads!=many.reads||one.skipped!=skipped||len(one.problems)!=0||len(many.problems)!=0||skipped!=0{comparable=false}
		for p,entry:=range one.next{
			other,ok:=many.next[p]
			if !ok||entry.Size!=other.Size||!entry.Mod.Equal(other.Mod)||len(entry.Classes)!=len(other.Classes)||len(entry.Refs)!=len(other.Refs){comparable=false;break}
		}
		if i>0{
			if len(baseline.next)!=files{comparable=false}
			for p,entry:=range baseline.next{
				other,ok:=many.next[p]
				if !ok||entry.Size!=other.Size||!entry.Mod.Equal(other.Mod){comparable=false;break}
			}
		}
		baseline=many
		start:=time.Now()
		reuse:=fresh.scanIndexWithWorkers(many.next,false,workers)
		unchanged=append(unchanged,durationMS(time.Since(start)))
		if reuse.reads!=0||reuse.hits!=files||len(reuse.next)!=files||reuse.skipped!=0||len(reuse.problems)!=0{comparable=false}
	}
	// Build lookup buckets from the last measured scan, not another disk pass.
	fresh.entries=baseline.next
	fresh.refs=map[string][]CallRef{}
	fresh.applyIndexDelta(nil,baseline.next,baseline.changed)
	fresh.indexReady=true
	fresh.last=time.Now()
	if query==""{
		keys:=make([]string,0,len(fresh.byName))
		for k:=range fresh.byName{keys=append(keys,k)}
		sort.Strings(keys)
		if len(keys)>0{query=keys[0]}
	}
	warm:=obj{"status":"no_query"}
	if query!=""{
		var findTimes,contextTimes []float64
		var findBytes,contextBytes int
		for i:=0;i<trials;i++{
			fresh.last=time.Now()
			start:=time.Now()
			v,err:=fresh.find(query,5,false,"",true)
			findTimes=append(findTimes,durationMS(time.Since(start)))
			if err!=nil{return nil,err}
			b,err:=json.Marshal(v);if err!=nil{return nil,err};findBytes=len(b)
			fresh.last=time.Now()
			start=time.Now()
			c,err:=fresh.getContext(Args{Query:query,Limit:5,BudgetBytes:4096})
			contextTimes=append(contextTimes,durationMS(time.Since(start)))
			if err!=nil{return nil,err}
			b,err=json.Marshal(c);if err!=nil{return nil,err};contextBytes=len(b)
		}
		warm=obj{"query":query,"exact_class_lookup_median_ms":benchmarkMedian(findTimes),"exact_class_lookup_response_bytes":findBytes,"context_median_ms":benchmarkMedian(contextTimes),"context_response_bytes":contextBytes,"note":"Different tool outputs; not equivalent-task or token savings comparisons."}
	}
	index:=obj{"single_worker_ms":single,"parallel_ms":parallel,"unchanged_metadata_scan_ms":unchanged,"single_worker_median_ms":benchmarkMedian(single),"parallel_median_ms":benchmarkMedian(parallel),"unchanged_median_ms":benchmarkMedian(unchanged),"parallel_workers":workers,"comparable":comparable,"skipped_files":skipped,"scan_problems":baseline.problems}
	if comparable&&files>0&&benchmarkMedian(parallel)>0{index["single_to_parallel_ratio"]=benchmarkMedian(single)/benchmarkMedian(parallel)}
	return obj{"version":version,"os":runtime.GOOS,"trials":trials,"roots":fresh.roots,"files":files,"skipped_files":skipped,"index_scan":index,"warm_tools":warm,"note":"Local timings only. Full scans include source IO, lexing and parsing; exclude bucket publication and disk-cache writes. OS file cache is not flushed. No LLM latency, tokens, task quality or agent comparison measured."},nil
}
