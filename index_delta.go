package main

import (
	"sort"
	"strings"
)

// applyIndexDelta updates only symbol buckets touched by changed files.
// Caller holds Engine.mu. Bucket order remains deterministic.
func (e *Engine) applyIndexDelta(previous,next map[string]Entry,changed map[string]bool) {
	// Cached rankings depend on the published index, never on live source.
	// Lock order is Engine.mu then the individual ranking cache mutex.
	e.contextRanks.clear()
	e.symbolRanks.clear()
	classes:=map[string]bool{}
	methods:=map[string]bool{}
	refs:=map[string]bool{}
	parents:=map[string]bool{}
	filenames:=map[string]bool{}
	signatures:=map[string]int{}
	mark:=func(entry Entry) {
		for _,c:=range entry.Classes {
			classes[strings.ToLower(c.Name)]=true
			if c.Base!="" { parents[strings.ToLower(c.Base)]=true }
			for _,m:=range c.Methods { methods[strings.ToLower(m.Name)]=true }
		}
		for _,r:=range entry.Refs { refs[strings.ToLower(r.Symbol)]=true }
	}
	if previous==nil {
		e.classCount,e.methodCount,e.refCount,e.truncatedCount=0,0,0,0
		e.children=map[string][]Class{}
		e.pathsByName=map[string][]string{}
		e.shapes=map[string]cachedMethodShape{}
		e.classLexicon=symbolLexicon{}
		e.methodLexicon=symbolLexicon{}
		e.contextPathLexicon=symbolLexicon{}
		e.contextPathFiles=map[string]map[string]bool{}
	}
	count:=func(entry Entry,delta int) {
		e.classCount+=delta*len(entry.Classes)
		for _,c:=range entry.Classes {
			e.methodCount+=delta*len(c.Methods)
			for _,m:=range c.Methods { signatures[m.Signature]+=delta }
		}
		e.refCount+=delta*len(entry.Refs)
		if entry.RefsTruncated { e.truncatedCount+=delta }
	}
	for p:=range changed {
		before,after:=previous[p],next[p]
		mark(before);mark(after)
		count(before,-1);count(after,1)
		filenames[pathNameKey(p)]=true
		_,present:=next[p]
		e.syncContextPath(p,present)
	}
	for signature,delta:=range signatures {
		item,ok:=e.shapes[signature]
		item.count+=delta
		if item.count<=0 { delete(e.shapes,signature);continue }
		if !ok { item.shape,item.ok=methodShape(Method{Signature:signature}) }
		e.shapes[signature]=item
	}
	for name:=range filenames {
		old:=e.pathsByName[name]
		kept:=old[:0]
		for _,p:=range old { if !changed[p] { kept=append(kept,p) } }
		clear(old[len(kept):])
		if len(kept)==0 { delete(e.pathsByName,name) } else { e.pathsByName[name]=kept }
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
	pruneClasses(e.children,parents)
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
		if _,ok:=next[p];ok {
			name:=pathNameKey(p)
			e.pathsByName[name]=append(e.pathsByName[name],p)
		}
		for _,c:=range next[p].Classes {
			if c.Base!="" {
				parent:=strings.ToLower(c.Base)
				e.children[parent]=append(e.children[parent],c)
			}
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
	for name:=range classes { e.classLexicon.sync(name,len(e.byName[name])>0) }
	for name:=range methods { e.methodLexicon.sync(name,len(e.methods[name])>0) }
	sortClasses(e.children,parents)
	for name:=range filenames { sort.Strings(e.pathsByName[name]) }
	for k:=range refs {
		v:=e.refs[k]
		sort.SliceStable(v,func(i,j int)bool{
			if v[i].File!=v[j].File{return v[i].File<v[j].File}
			return v[i].Line<v[j].Line
		})
	}
}
