package main

import (
	"context"
	"encoding/json"
	"fmt"
		"sort"
	"strings"
	"unicode"
)

type contextHit struct {
	Class string
	Method string
	Signature string
	File string
	Line int
	Base string
	Score int
	Relation string
}

func contextTerms(q string) []string {
	// Split both natural-language queries and PascalCase identifiers.
	var b strings.Builder
	var prev rune
	for _, r := range q {
		if unicode.IsUpper(r) && unicode.IsLower(prev) { b.WriteByte(' ') }
		if unicode.IsLetter(r) || unicode.IsDigit(r) { b.WriteRune(unicode.ToLower(r)) } else { b.WriteByte(' ') }
		prev = r
	}
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.Fields(b.String()) {
		if len(w) < 2 || seen[w] { continue }
		seen[w] = true
		out = append(out, w)
		if len(out) == 24 { break }
	}
	return out
}

func contextIdentifiers(q string) map[string]bool {
	ids:=map[string]bool{}
	for _,part:=range strings.FieldsFunc(q,func(r rune)bool {
		return !(r=='_'||r>='a'&&r<='z'||r>='A'&&r<='Z'||r>='0'&&r<='9')
	}) {
		if len(part)>1&&ident(part) {ids[strings.ToLower(part)]=true}
	}
	return ids
}

func contextScore(terms []string, name, path string) int {
	return contextScoreNormalized(terms,strings.ToLower(name),strings.ToLower(path))
}

func contextScoreNormalized(terms []string, name, path string) int {
	n := 0
	for _, term := range terms {
		if name == term { n += 16 } else if strings.Contains(name,term) { n += 8 } else if strings.Contains(path,term) { n += 2 }
	}
	return n
}

func (e *Engine) getContext(a Args) (obj,error) { return e.getContextWithContext(context.Background(),a) }
func (e *Engine) getContextWithContext(ctx context.Context,a Args) (obj,error) {
	if err:=ctx.Err();err!=nil{return nil,err}
	if len(a.Query) > 2048 { return nil,fmt.Errorf("query exceeds 2048 bytes") }
	terms := contextTerms(a.Query)
	exact:=contextIdentifiers(a.Query)
	scoreName:=func(name,lowerPath string)int {
		name=strings.ToLower(name)
		score:=contextScoreNormalized(terms,name,lowerPath)
		if exact[name] {score+=32}
		return score
	}
	if len(terms)==0 { return nil,fmt.Errorf("query must contain a symbol or search terms") }
	budget, maxHits := contextDefaults(a,len(exact),len(terms))
	adaptive := a.BudgetBytes==0
	if budget<1024 || budget>28000 { return nil,fmt.Errorf("budget_bytes must be 1024..28000") }
	var scope string
	if a.Path!="" { var err error; scope,err=e.safe(a.Path); if err!=nil { return nil,err } }
	e.ensureIndex()
	e.mu.RLock()
	e.lookups.Add(1)
	cacheKey:=contextRankKey{a.Query,scope,maxHits}
	ranked,hit:=e.contextRanks.get(cacheKey)
	hits,total:=ranked.hits,ranked.total
	if !hit {
	// Keep only the best bounded candidates while traversing the index.
	better := func(x,y contextHit) bool {
		if x.Score!=y.Score { return x.Score>y.Score }
		if x.File!=y.File { return x.File<y.File }
		if x.Line!=y.Line { return x.Line<y.Line }
		if x.Class!=y.Class { return x.Class<y.Class }
		if x.Method!=y.Method { return x.Method<y.Method }
		return x.Signature<y.Signature
	}
	add:=func(h contextHit) {
		if h.Score==0 { return }
		total++
		i:=sort.Search(len(hits),func(i int)bool{return better(h,hits[i])})
		if i>=maxHits { return }
		hits=append(hits,contextHit{})
		copy(hits[i+1:],hits[i:])
		hits[i]=h
		if len(hits)>maxHits { hits=hits[:maxHits] }
	}
	visitFile:=func(p string,entry Entry) {
		if scope!="" && !within(scope,p) {return}
		rel:=e.contextPath(p)
		for _,c:=range entry.Classes {
			score:=scoreName(c.Name,rel)
			add(contextHit{Class:c.Name,File:p,Line:c.Line,Base:c.Base,Score:score})
			for _,m:=range c.Methods {
				ms:=scoreName(m.Name,"")
				if ms==0 { continue }
				add(contextHit{Class:c.Name,Method:m.Name,Signature:m.Signature,File:p,Line:m.Line,Base:c.Base,Score:ms+score})
			}
		}
	}
	candidates:=e.contextCandidateFilesLocked(ctx,terms,exact,scope)
	if candidates==nil {
		for p,entry:=range e.entries {
			if ctx.Err()!=nil{break}
			visitFile(p,entry)
		}
	} else {
		for p:=range candidates {
			if ctx.Err()!=nil{break}
			visitFile(p,e.entries[p])
		}
	}
	// Keep exact/lexical evidence first; use remaining capacity for
	// bounded graph neighbors, never displacing a direct result.
	if len(hits)>0 && len(hits)<maxHits {
		related:=e.contextNeighborsLocked(ctx,hits,scope,maxHits-len(hits))
		hits=append(hits,related...)
		total+=len(related)
	}
	if err:=ctx.Err();err!=nil{e.mu.RUnlock();return nil,err}
	e.contextRanks.put(cacheKey,contextRankResult{hits,total})
	}
	// Copy related references under lock. They remain lexical candidates.
	refLimit:=3
	if adaptive && budget<=3072 {refLimit=1} else if adaptive && budget<=6144 {refLimit=2}
	refs:=make(map[string][]CallRef)
	for _,h:=range hits {
		if h.Method=="" { continue }
		key:=strings.ToLower(h.Method)
		if _,ok:=refs[key];ok { continue }
		refs[key]=nil
		for _,ref:=range e.refs[key] {
			if len(refs[key])>=refLimit { break }
			if scope!="" && !within(scope,ref.File) { continue }
			refs[key]=append(refs[key],ref)
		}
	}
	// Copy just the structural metadata needed by this request.
	type sliceInfo struct { from,to int; hash string }
	slices:=map[contextIdentity]sliceInfo{}
	if adaptive {
		for _,h:=range hits {
			entry:=e.entries[h.File]
			if region,ok:=findMethodRegion(entry,h);ok&&entry.SourceHash!="" {
				slices[identityOf(h)]=sliceInfo{region.From,region.To,entry.SourceHash}
			}
		}
	}
	skipped:=e.skipped
	e.mu.RUnlock()
	results:=[]obj{}
	out:=obj{"query":a.Query,"results":results,"total_candidates":total,"truncated":false,"skipped_files":skipped,"note":"Lexical matches plus bounded graph neighbors. Call edges are candidates, not resolved calls. Budget is JSON bytes, not tokens."}
	// Reuse source reads within this request, with a bounded retained footprint.
	// Count string headers as well as content; large files are not retained.
	type sourceRead struct {
		path string
		lines []string
		hash string
		err error
	}
	const maxRetainedSource = 8 << 20
	cached := map[string]sourceRead{}
	retained := 0
	read := func(h contextHit,from,to int)(obj,error) {
		path:=h.File
		v,ok := cached[path]
		if !ok {
			v.path,v.lines,v.hash,v.err = e.readSourceSnapshot(path,adaptive)
			size := 16*len(v.lines)
			for _,line := range v.lines { size += len(line)+1 }
			if v.err == nil && size <= maxRetainedSource-retained {
				cached[path]=v
				retained+=size
			}
		}
		if v.err!=nil { return nil,v.err }
		if region,ok:=slices[identityOf(h)];ok&&region.hash==v.hash {
			// Small methods fit in full; longer methods show the signature
			// and first body lines only, within their actual boundaries.
			from=region.from
			to=min(region.to,max(h.Line+3,from+7))
			if region.to-from<=15 && budget>=4096 {to=region.to}
		}
		return sourceFromLines(v.path,v.lines,from,to)
	}
	// Suppress only lines already sent, not entire partially overlapping windows.
	covered:=map[string]map[int]bool{}
	sentRefs:=map[string]bool{}
	base,err:=json.Marshal(out)
	if err!=nil{return nil,err}
	rowsBytes:=0
	for _,h:=range hits {
		if err:=ctx.Err();err!=nil{return nil,err}
		row:=obj{"class":h.Class,"file":h.File,"line":h.Line,"score":h.Score}
		if h.Base!="" { row["base"]=h.Base }
		if h.Relation!="" {row["relation"]=h.Relation}
		key:=strings.ToLower(h.Method)
		if h.Method!="" {
			row["method"]=h.Method
			row["signature"]=h.Signature
			if !sentRefs[key] && len(refs[key])>0 { row["references"]=refs[key] }
		}
		before,after:=2,8
		if adaptive && budget<=3072 {before,after=1,3}
		from,to:=max(1,h.Line-before),h.Line+after
		var included []int
		if source,err:=read(h,from,to);err==nil {
			var lines []string
			for i,line:=range source["lines"].([]string) {
				n:=source["from"].(int)+i
				if !covered[h.File][n] {
					// Blank lines carry no code evidence in adaptive mode.
					if adaptive && strings.TrimSpace(strings.SplitN(line,":",2)[1])=="" {continue}
					lines=append(lines,line)
					included=append(included,n)
				}
			}
			if len(lines)>0 { row["source"]=lines }
		} else { row["source_unavailable"]=true }
		comma:=0
		if len(results)>0 { comma=1 }
		b,err:=json.Marshal(row)
		if err!=nil { return nil,err }
		// Keep the signature/location first. Drop reference samples before
		// source, then shrink the source excerpt rather than discard it whole.
		fits:=func()bool{return len(base)+rowsBytes+comma+len(b)<=budget}
		if !fits() {
			delete(row,"references")
			row["context_omitted_for_budget"]=true
			b,err=json.Marshal(row)
			if err!=nil{return nil,err}
		}
		if !fits() {
			if lines,ok:=row["source"].([]string);ok {
				// Prefer the declaration and closest lines. Keep source order.
				for len(lines)>0 && !fits() {
					first,last:=included[0],included[len(included)-1]
					if h.Line-first>last-h.Line {
						lines=lines[1:];included=included[1:]
					} else {lines=lines[:len(lines)-1];included=included[:len(included)-1]}
					if len(lines)==0 {delete(row,"source")} else {row["source"]=lines}
					b,err=json.Marshal(row)
					if err!=nil{return nil,err}
				}
			}
			if !fits(){break}
		}
		rowsBytes+=comma+len(b)
		if _,ok:=row["source"];ok {
			if covered[h.File]==nil { covered[h.File]=map[int]bool{} }
			for _,n:=range included { covered[h.File][n]=true }
		}
		if _,ok:=row["references"];ok { sentRefs[key]=true }
		results=append(results,row)
	}
	out["results"]=results
	out["truncated"]=total>len(results)
	// A long escaped query can itself exhaust a small budget.
	b,err:=json.Marshal(out)
	if err!=nil { return nil,err }
	if len(b)>budget { return nil,fmt.Errorf("query metadata exceeds budget_bytes") }
	return out,nil
}

func (e *Engine) projectMap(a Args) (obj,error) {
	var scope string
	if a.Path!="" { var err error; scope,err=e.safe(a.Path);if err!=nil{return nil,err} }
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	type group struct { Root string; Module string; Files int; Classes int; Methods int }
	groups:=map[string]*group{}
	for p,entry:=range e.entries {
		if scope!="" && !within(scope,p) { continue }
		root:=""
		for _,r:=range e.roots { if within(r,p) { root=r;break } }
		mod:=module(p)
		key:=root+"\x00"+mod
		g:=groups[key]
		if g==nil { g=&group{Root:root,Module:mod};groups[key]=g }
		g.Files++
		g.Classes+=len(entry.Classes)
		for _,c:=range entry.Classes { g.Methods+=len(c.Methods) }
	}
	keys:=make([]string,0,len(groups))
	for k:=range groups { keys=append(keys,k) }
	sort.Strings(keys)
	rows:=[]*group{}
	for _,k:=range keys { if len(rows)>=limit(a.Limit){break};rows=append(rows,groups[k]) }
	return obj{"groups":rows,"total_groups":len(keys),"truncated":len(rows)<len(keys),"skipped_files":e.skipped,"note":"Source inventory grouped by configured root and script module."},nil
}

func contextTools() []obj {
	str:=obj{"type":"string"}
	num:=obj{"type":"integer","minimum":1,"maximum":100}
	return []obj{
		tool("get_context","Discover relevant symbols, source and lexical references; start with the adaptive budget, expand only as needed.",schema(obj{"query":str,"path":str,"limit":num,"budget_bytes":obj{"type":"integer","minimum":1024,"maximum":28000}},"query")),
		tool("project_map","Summarize indexed source files, classes and methods by root and script module.",schema(obj{"path":str,"limit":num})),
	}
}
