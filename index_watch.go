package main

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// refreshPaths keeps the normal publication, cache and reader-lock
// protocol. An uncertain event uses the authoritative full scan.
func(e *Engine)refreshPaths(paths []string)obj {
	return e.refreshWithScanMode(false,true,func(previous map[string]Entry,_ bool)indexScan{
		e.mu.RLock()
		ready:=e.indexReady&&!e.last.IsZero()
		e.mu.RUnlock()
		if ready {
			if result,ok:=e.scanIndexPaths(previous,paths);ok{return result}
		}
		return e.scanIndex(previous,false)
	})
}

// Select the first root that a full scan would visit for this path.
func(e *Engine) watchedRoot(p string)string {
	for _,root:=range e.roots{
		rel,err:=filepath.Rel(root,p)
		if err!=nil||rel=="."||!within(root,p){continue}
		parts:=strings.Split(rel,string(filepath.Separator))
		excluded:=false
		for _,part:=range parts[:len(parts)-1]{if skipDir(part){excluded=true;break}}
		if !excluded{return root}
	}
	return ""
}

func(e *Engine)scanIndexPaths(previous map[string]Entry,paths []string)(indexScan,bool){
	result:=indexScan{next:maps.Clone(previous),changed:map[string]bool{},partial:true}
	if len(paths)>maxWatchPaths{return indexScan{},false}
	if result.next==nil{result.next=map[string]Entry{}}
	var jobs []indexParseJob
	seen:=map[string]bool{}
	for _,p:=range paths{
		if !filepath.IsAbs(p)||filepath.Clean(p)!=p{return indexScan{},false}
		if seen[p]{continue};seen[p]=true
		root:=e.watchedRoot(p)
		if root==""{
			// Ignore excluded subtrees only if no previously indexed entry
			// could have been affected. Unknown root paths reconcile.
			inScope:=false
			for _,r:=range e.roots{if within(r,p)&&r!=p{inScope=true;break}}
			if !inScope{return indexScan{},false}
			continue
		}
		st,err:=os.Lstat(p)
		if os.IsNotExist(err){
			if _,ok:=previous[p];ok{
				delete(result.next,p);result.changed[p]=true
				continue
			}
			// A removed directory, differently-cased path or alias may
			// invalidate multiple existing entries. Scan RAM, not disk.
			for old:=range previous{
				if within(p,old){return indexScan{},false}
			}
			continue
		}
		if err!=nil{return indexScan{},false}
		if st.IsDir() {
			if skipDir(filepath.Base(p)){continue}
			return indexScan{},false
		}
		if !st.Mode().IsRegular(){return indexScan{},false}
		if !strings.EqualFold(filepath.Ext(p),".c"){continue}
		a,err:=e.safe(p)
		if err!=nil||a!=p||st.Size()>maxFile{return indexScan{},false}
		if _,ok:=previous[p];!ok&&len(result.next)+len(jobs)>=maxFiles{return indexScan{},false}
		// Even equal size/mtime can hide a write event. Reparse changed
		// script paths, instead of trusting the metadata cache here.
		jobs=append(jobs,indexParseJob{path:p,root:root,size:st.Size(),mod:st.ModTime()})
	}
	parsed:=e.parseIndexJobs(jobs,min(4,runtime.GOMAXPROCS(0)))
	for i,item:=range parsed{
		if !item.ok{return indexScan{},false}
		p:=jobs[i].path
		result.next[p]=item.entry
		result.changed[p]=true
		result.reads++
	}
	return result,true
}
