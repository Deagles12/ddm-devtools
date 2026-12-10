package main

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
)

const maxRegionsPerFile=20000
const maxCallsPerRegion=24

// Stored independently of public Method objects to preserve tool schemas.
type methodRegion struct {
	Class string `json:"c"`
	Name string `json:"n"`
	Signature string `json:"s"`
	Line int `json:"l"`
	From int `json:"f"`
	To int `json:"t"`
	Calls []string `json:"calls,omitempty"`
}

func methodCallNames(tokens []Token)[]string {
	seen:=map[string]bool{}
	var out []string
	for i:=0;i+1<len(tokens);i++ {
		name:=tokens[i].S
		if !ident(name)||tokens[i+1].S!="(" {continue}
		switch name {
		case "if","while","for","foreach","switch","return","sizeof","catch","typename","defined":continue
		}
		if i>0&&tokens[i-1].S=="new"{continue}
		if seen[name]{continue}
		seen[name]=true
		out=append(out,name)
		if len(out)>=maxCallsPerRegion{break}
	}
	return out
}

type contextIdentity struct {file,class,method,signature string;line int}
func identityOf(h contextHit)contextIdentity {
	return contextIdentity{h.File,h.Class,h.Method,h.Signature,h.Line}
}

func findMethodRegion(entry Entry,h contextHit)(methodRegion,bool) {
	if h.Method==""{return methodRegion{},false}
	for _,r:=range entry.Regions {
		if r.Class==h.Class&&r.Name==h.Method&&r.Line==h.Line&&r.Signature==h.Signature&&r.From>0&&r.From<=r.Line&&r.To>=r.Line {
			return r,true
		}
	}
	return methodRegion{},false
}

// Single-hop expansion. Calls are lexical candidates, not inferred
// dispatch. Prefer same-class or explicit-base methods, then unique
// global spelling. Never attach every unrelated overload of a common API.
// Caller owns Engine.mu RLock; never read disk or mutate the index here.
func (e *Engine) contextNeighborsLocked(ctx context.Context,seeds []contextHit,scope string,capacity int)[]contextHit {
	capacity=min(capacity,6)
	if capacity<=0{return nil}
	seen:=map[contextIdentity]bool{}
	for _,h:=range seeds{seen[identityOf(h)]=true}
	var out []contextHit
	add:=func(c Class,m *Method,score int,relation string){
		if len(out)>=capacity||scope!=""&&!within(scope,c.File){return}
		h:=contextHit{Class:c.Name,File:c.File,Line:c.Line,Base:c.Base,Score:score,Relation:relation}
		if m!=nil{h.Method=m.Name;h.Signature=m.Signature;h.Line=m.Line}
		key:=identityOf(h)
		if seen[key]{return}
		seen[key]=true
		out=append(out,h)
	}
	for _,seed:=range seeds[:min(3,len(seeds))] {
		if ctx.Err()!=nil||len(out)>=capacity{break}
		score:=max(1,seed.Score/4)
		if region,ok:=findMethodRegion(e.entries[seed.File],seed);ok {
			for _,name:=range region.Calls {
				if ctx.Err()!=nil||len(out)>=capacity{break}
				bucket:=e.methods[strings.ToLower(name)]
				if len(bucket)>128{continue}
				type candidate struct{c Class;m Method;priority int}
				var best []candidate
				priority:=0
				for _,c:=range bucket {
					if scope!=""&&!within(scope,c.File){continue}
					p:=1
					if c.Name==seed.Base {p=2}
					if c.Name==seed.Class {p=3}
					if p<priority{continue}
					for _,m:=range c.Methods {
						if m.Name!=name {continue}
						if p>priority{best=nil;priority=p}
						if len(best)<2 {best=append(best,candidate{c,m,p})}
					}
				}
				if len(best)==1 {
					c:=best[0]
					add(c.c,&c.m,score,"lexical_call_candidate")
				}
			}
		}
		if seed.Base!="" {
			for _,c:=range e.byName[strings.ToLower(seed.Base)] {
				if len(out)>=capacity{break}
				if c.Name!=seed.Base {continue}
				if seed.Method!="" {
					for _,m:=range c.Methods {if m.Name==seed.Method {add(c,&m,score,"base_method_candidate")}}
				} else {add(c,nil,score,"explicit_base")}
			}
		}
	}
	sort.SliceStable(out,func(i,j int)bool{
		x,y:=out[i],out[j]
		if x.Score!=y.Score{return x.Score>y.Score}
		if x.Relation!=y.Relation{return x.Relation<y.Relation}
		if x.File!=y.File{return x.File<y.File}
		if x.Line!=y.Line{return x.Line<y.Line}
		return x.Signature<y.Signature
	})
	return out
}

// Index paths using the exact normalization used by the ranker. The
// index is a conservative filter: a class with a path-only score or a
// method with a name-only score must still reach the original ranker.
func (e *Engine) contextPath(p string)string {
	rel,_:=filepath.Rel(e.roots[0],p)
	return strings.ToLower(rel)
}
func (e *Engine) syncContextPath(p string,present bool) {
	key:=e.contextPath(p)
	bucket:=e.contextPathFiles[key]
	if present {
		if bucket==nil {
			bucket=map[string]bool{}
			e.contextPathFiles[key]=bucket
			e.contextPathLexicon.sync(key,true)
		}
		bucket[p]=true
		return
	}
	delete(bucket,p)
	if len(bucket)==0 {
		delete(e.contextPathFiles,key)
		e.contextPathLexicon.sync(key,false)
	}
}

func (e *Engine) contextCandidateFilesLocked(ctx context.Context,terms []string,exact map[string]bool,scope string) map[string]bool {
	// Two-byte terms can have extremely broad postings. Preserve the
	// complete old scan for these queries and for very broad matches.
	for _,term:=range terms {if len(term)<3{return nil}}
	out:=map[string]bool{}
	addFile:=func(p string){if scope==""||within(scope,p){out[p]=true}}
	addClasses:=func(cs []Class){for _,c:=range cs {addFile(c.File)}}
	for name:=range exact {
		if ctx.Err()!=nil{return nil}
		addClasses(e.byName[name]);addClasses(e.methods[name])
	}
	for _,term:=range terms {
		if ctx.Err()!=nil{return nil}
		e.classLexicon.visitSubstring(ctx,term,func(n string){addClasses(e.byName[n])})
		e.methodLexicon.visitSubstring(ctx,term,func(n string){addClasses(e.methods[n])})
		e.contextPathLexicon.visitSubstring(ctx,term,func(n string){
			for p:=range e.contextPathFiles[n]{addFile(p)}
		})
		if len(out)>len(e.entries)/2{return nil}
	}
	return out
}
