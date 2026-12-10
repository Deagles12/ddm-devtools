package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"sync"
	"time"
	"unicode/utf8"
)

type indexParseJob struct {
	path,root string
	size int64
	mod time.Time
}
type indexParseResult struct {
	entry Entry
	ok bool
	problem string
	retry bool
}

func (e *Engine) parseIndexJob(job indexParseJob) indexParseResult {
	fail:=func(reason string)indexParseResult{return indexParseResult{problem:fmt.Sprintf("%s: %s",job.path,reason)}}
	p,err:=e.safe(job.path)
	if err!=nil||p!=job.path{return fail("path changed or no longer in scope")}
	b,err:=readBound(p,maxFile)
	if err!=nil||!utf8.Valid(b){return fail("unreadable, oversized or non-UTF-8 source")}
	tokens,issues:=lex(string(b))
	var regions []methodRegion
	classes,issues:=parseTokensWithRegions(tokens,issues,p,job.root,&regions)
	if len(issues)>0 {regions=nil} // Do not graph/slice malformed source.
	refs,truncated:=indexCallTokens(tokens,p,classes)
	st,err:=os.Stat(p)
	if err!=nil||st.Size()!=job.size||!st.ModTime().Equal(job.mod){
		result:=fail("source changed during indexing; retry refresh")
		result.retry=true
		return result
	}
	return indexParseResult{ok:true,entry:Entry{Size:job.size,Mod:job.mod,Classes:classes,Issues:issues,Refs:refs,RefsTruncated:truncated,Regions:regions,SourceHash:fmt.Sprintf("%x",sha256.Sum256(b))}}
}

// Workers own separate slots; only the refresh writer publishes entries.
func (e *Engine) parseIndexJobs(jobs []indexParseJob, workers int) []indexParseResult {
	results:=make([]indexParseResult,len(jobs))
	if len(jobs)==0{return results}
	workers=max(1,min(4,min(workers,len(jobs))))
	if workers==1{
		for i,job:=range jobs{results[i]=e.parseIndexJob(job)}
		return results
	}
	queue:=make(chan int,workers)
	var wg sync.WaitGroup
	for i:=0;i<workers;i++{
		wg.Add(1)
		go func(){
			defer wg.Done()
			for j:=range queue{results[j]=e.parseIndexJob(jobs[j])}
		}()
	}
	for i:=range jobs{queue<-i}
	close(queue)
	wg.Wait()
	return results
}
