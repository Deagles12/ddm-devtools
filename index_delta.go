package main

import (
	"sort"
	"strings"
)

// applyIndexDelta updates only symbol buckets touched by changed files.
// Caller holds Engine.mu. Bucket order remains deterministic.
func (e *Engine) applyIndexDelta(previous,next map[string]Entry,changed map[string]bool) {
	classes:=map[string]bool{}
	methods:=map[string]bool{}
	refs:=map[string]bool{}
	mark:=func(entry Entry) {
		for _,c:=range entry.Classes {
			classes[strings.ToLower(c.Name)]=true
			for _,m:=range c.Methods { methods[strings.ToLower(m.Name)]=true }
		}
		for _,r:=range entry.Refs { refs[strings.ToLower(r.Symbol)]=true }
	}
	if previous==nil {
		e.classCount,e.methodCount,e.refCount,e.truncatedCount=0,0,0,0
	}
	count:=func(entry Entry,delta int) {
		e.classCount+=delta*len(entry.Classes)
		for _,c:=range entry.Classes { e.methodCount+=delta*len(c.Methods) }
		e.refCount+=delta*len(entry.Refs)
		if entry.RefsTruncated { e.truncatedCount+=delta }
	}
	for p:=range changed {
		before,after:=previous[p],next[p]
		mark(before);mark(after)
		count(before,-1);count(after,1)
	}
	pruneClasses:=func(idx map[string][]Class, keys map[string]bool) {
		for k:=range keys {
			old:=idx[k]
			n:=0
			for _,c:=range old { if !changed[c.File] { old[n]=c;n++ } }
			clear(old[n:])
			if n==0 { delete(idx,k) } else { idx[k]=old[:n] }
		}
	}
	pruneClasses(e.byName,classes)
	pruneClasses(e.methods,methods)
	for k:=range refs {
		old:=e.refs[k];n:=0
		for _,r:=range old { if !changed[r.File] { old[n]=r;n++ } }
		clear(old[n:])
		if n==0 { delete(e.refs,k) } else { e.refs[k]=old[:n] }
	}
	paths:=make([]string,0,len(changed))
	for p:=range changed { paths=append(paths,p) }
	sort.Strings(paths)
	for _,p:=range paths {
		for _,c:=range next[p].Classes {
			k:=strings.ToLower(c.Name);e.byName[k]=append(e.byName[k],c)
			// One class entry per method spelling, even when it has overloads.
			seenMethods:=map[string]bool{}
			for _,m:=range c.Methods {
				k:=strings.ToLower(m.Name)
				if !seenMethods[k] {
					e.methods[k]=append(e.methods[k],c)
					seenMethods[k]=true
				}
			}
		}
		for _,r:=range next[p].Refs { k:=strings.ToLower(r.Symbol);e.refs[k]=append(e.refs[k],r) }
	}
	sortClasses:=func(idx map[string][]Class,keys map[string]bool) {
		for k:=range keys {
			v:=idx[k]
			sort.SliceStable(v,func(i,j int)bool{
				if v[i].File!=v[j].File{return v[i].File<v[j].File}
				return v[i].Line<v[j].Line
			})
		}
	}
	sortClasses(e.byName,classes)
	sortClasses(e.methods,methods)
	for k:=range refs {
		v:=e.refs[k]
		sort.SliceStable(v,func(i,j int)bool{
			if v[i].File!=v[j].File{return v[i].File<v[j].File}
			return v[i].Line<v[j].Line
		})
	}
}
