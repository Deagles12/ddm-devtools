package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConcurrentReaders(t *testing.T) {
	e, _ := fixture(t)
	e.refresh(false)
	e.mu.RLock()
	done := make(chan error, 1)
	go func() {
		_, err := e.find("ItemBase", 5, false, "", true)
		done <- err
	}()
	select {
	case err := <-done:
		e.mu.RUnlock()
		if err != nil { t.Fatal(err) }
	case <-time.After(2*time.Second):
		e.mu.RUnlock()
		t.Fatal("lookup could not share the read lock")
	}
	if e.stats()["lookups"] != 1 { t.Fatal(e.stats()) }
}

func TestOverlappingContextKeepsNewLines(t *testing.T) {
	e,r := fixture(t)
	p := filepath.Join(r,"overlap.c")
	put(t,p,"class Example {\nvoid Alpha() {}\n// 3\n// 4\n// 5\n// 6\n// 7\nvoid Beta() {}\n// 9\n// 10\n// 11\n// 12\n// 13\n// 14\n}\n")
	v,err:=e.getContextWithContext(context.Background(),Args{Query:"Alpha Beta",BudgetBytes:12000})
	if err!=nil { t.Fatal(err) }
	seen:=map[string]bool{}
	for _,row:=range v["results"].([]obj) {
		if src,ok:=row["source"].([]string);ok {
			for _,line:=range src {
				if seen[line] { t.Fatal("duplicate line",line) }
				seen[line]=true
			}
		}
	}
	if !seen["14: // 14"] { t.Fatal("missing uncovered line",v) }
}

func TestOverloadsUseSingleBucketEntry(t *testing.T) {
	e,r:=fixture(t)
	put(t,filepath.Join(r,"overloads.c"),"class Overloads { void Alpha(int a) {} void Alpha(float a) {} }")
	e.refresh(false)
	if len(e.methods["alpha"])!=1 { t.Fatal(e.methods["alpha"]) }
	v,err:=e.find("Alpha",10,true,"Overloads",true)
	if err!=nil||v["total"]!=2 { t.Fatal(v,err) }
}

func TestBandedDistanceMatchesReference(t *testing.T) {
	reference:=func(a,b string)int {
		prev:=make([]int,len(b)+1)
		for j:=range prev { prev[j]=j }
		for i:=1;i<=len(a);i++ {
			next:=make([]int,len(b)+1)
			next[0]=i
			for j:=1;j<=len(b);j++ {
				cost:=0
				if a[i-1]!=b[j-1] { cost=1 }
				next[j]=min(prev[j]+1,next[j-1]+1,prev[j-1]+cost)
			}
			prev=next
		}
		return prev[len(b)]
	}
	words:=[]string{"","a","b","aa","ab","ba","bb","abc","bca","abcd","abcde","abxde","ItemBase","ItemBaze",strings.Repeat("a",140)}
	for _,a:=range words {
		for _,b:=range words {
			for cap:=0;cap<=3;cap++ {
				want:=min(reference(a,b),cap+1)
				if got:=symbolDistance(a,b,cap);got!=want { t.Fatalf("%q %q cap=%d got=%d want=%d",a,b,cap,got,want) }
			}
		}
	}
}

func BenchmarkSymbolDistance(b *testing.B) {
	b.ReportAllocs()
	for i:=0;i<b.N;i++ { _=symbolDistance("getquantity","getquantaty",2) }
}

func TestIndexCountsAfterDeltaAndRebuild(t *testing.T) {
	e,r:=fixture(t)
	e.refresh(false)
	check:=func() {
		t.Helper()
		stats:=e.stats()
		classes,methods,refs,truncated:=0,0,0,0
		for _,entry:=range e.entries {
			classes+=len(entry.Classes)
			for _,c:=range entry.Classes { methods+=len(c.Methods) }
			refs+=len(entry.Refs)
			if entry.RefsTruncated { truncated++ }
		}
		if stats["classes"]!=classes||stats["methods"]!=methods||stats["reference_candidates"]!=refs||stats["reference_truncated_files"]!=truncated { t.Fatal(stats,classes,methods,refs,truncated) }
	}
	check()
	put(t,filepath.Join(r,"new.c"),"class Added { void Alpha() { Foo(); } }")
	e.invalidate()
	e.refresh(false)
	check()
	put(t,filepath.Join(r,"new.c"),"class Replacement {}")
	e.invalidate()
	e.refresh(false)
	check()
	e.refresh(true)
	check()
	for p:=range e.entries {
		if err:=os.Remove(p);err!=nil { t.Fatal(err) }
	}
	e.refresh(true)
	check()
	if e.stats()["classes"]!=0 { t.Fatal(e.stats()) }
}

func TestCancelledLeafWaitingForSlot(t *testing.T) {
	e,_:=fixture(t)
	for i:=0;i<cap(e.workSlots);i++ { e.workSlots<-struct{}{} }
	defer func(){for len(e.workSlots)>0 { <-e.workSlots }}()
	ctx,cancel:=context.WithCancel(context.Background())
	done:=make(chan error,1)
	go func(){_,err:=e.callContext(ctx,"index_stats",Args{});done<-err}()
	cancel()
	select {
	case err:=<-done: if err!=context.Canceled { t.Fatal(err) }
	case <-time.After(2*time.Second): t.Fatal("waiting leaf did not cancel")
	}
}

func TestChangedDuringScanInvalidatesFreshness(t *testing.T) {
	e,_:=fixture(t)
	e.refresh(false)
	e.invalidate()
	e.refreshWithScan(false,func(previous map[string]Entry,force bool)indexScan {
		result:=e.scanIndex(previous,force)
		result.retry=true
		return result
	})
	if !e.last.IsZero() { t.Fatal("partial scan marked fresh") }
}
