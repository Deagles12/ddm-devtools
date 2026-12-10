package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func symbolDistance(a,b string,cap int) int {
	if len(a)-len(b)>cap || len(b)-len(a)>cap{return cap+1}
	// Queries are at most 128 bytes; the length filter bounds normal
	// candidates to 130. Keep these rows on the stack and visit only the band.
	var first, second [131]int
	var prev,next []int
	if len(b)<len(first) {
		prev,next=first[:len(b)+1],second[:len(b)+1]
	} else {
		prev,next=make([]int,len(b)+1),make([]int,len(b)+1)
	}
	inf:=cap+1
	for j:=range prev { prev[j]=min(j,inf) }
	for i:=1;i<=len(a);i++ {
		lo,hi:=max(1,i-cap),min(len(b),i+cap)
		next[0]=min(i,inf)
		if lo>1 { next[lo-1]=inf }
		best:=next[0]
		for j:=lo;j<=hi;j++ {
			cost:=0
			if a[i-1]!=b[j-1] { cost=1 }
			next[j]=min(inf,prev[j]+1,next[j-1]+1,prev[j-1]+cost)
			best=min(best,next[j])
		}
		if hi<len(b) { next[hi+1]=inf }
		if best>cap { return inf }
		prev,next=next,prev
	}
	return min(prev[len(b)],inf)
}

type symbolKey struct{Name,Kind,Match string;Rank,Distance int}

func rankSymbol(q,key string)(string,int,int){
	switch{
	case q==key:return "exact",0,0
	case strings.HasPrefix(key,q):return "prefix",1,0
	case strings.Contains(key,q):return "substring",2,0
	}
	cap:=1
	if len(q)>=8{cap=2}
	if len(q)<4{return "",0,0}
	d:=symbolDistance(q,key,cap)
	if d<=cap{return "fuzzy",3,d}
	return "",0,0
}

func(e *Engine)searchSymbols(a Args)(obj,error){return e.searchSymbolsContext(context.Background(),a)}
func(e *Engine)searchSymbolsContext(ctx context.Context,a Args)(obj,error){
	if err:=ctx.Err();err!=nil{return nil,err}
	q:=strings.ToLower(strings.TrimSpace(a.Query))
	if len(q)>128||!ident(q){return nil,fmt.Errorf("query must be an identifier of 1..128 bytes")}
	kind:=a.Kind
	if kind==""{kind="all"}
	if kind!="all"&&kind!="class"&&kind!="method"{return nil,fmt.Errorf("kind must be all, class or method")}
	if a.Offset<0||a.Offset>1000000{return nil,fmt.Errorf("offset must be 0..1000000")}
	budget:=a.BudgetBytes
	if budget==0 {
		budget=3072
		if a.Limit>0 {budget=min(12000,max(budget,512*limit(a.Limit)))}
	}
	if budget<1024||budget>28000{return nil,fmt.Errorf("budget_bytes must be 1024..28000")}
	var scope string
	if a.Path!=""{var err error;scope,err=e.safe(a.Path);if err!=nil{return nil,err}}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	cacheKey:=symbolRankKey{q,kind}
	keys,hit:=e.symbolRanks.get(cacheKey)
	if !hit {
	keys=[]symbolKey{}
	addKeys:=func(k string,idx *symbolLexicon){
		idx.visitCandidates(ctx,q,func(name string){
			match,rank,d:=rankSymbol(q,name)
			if match!=""{keys=append(keys,symbolKey{name,k,match,rank,d})}
		})
	}
	if kind!="method"{addKeys("class",&e.classLexicon)}
	if kind!="class"{addKeys("method",&e.methodLexicon)}
	if err:=ctx.Err();err!=nil{return nil,err}
	sort.Slice(keys,func(i,j int)bool{
		x,y:=keys[i],keys[j]
		if x.Rank!=y.Rank{return x.Rank<y.Rank}
		if x.Distance!=y.Distance{return x.Distance<y.Distance}
		if x.Name!=y.Name{return x.Name<y.Name}
		return x.Kind<y.Kind
	})
	// Very broad results are deliberately not retained.
	if len(keys)<=1024 {e.symbolRanks.put(cacheKey,keys)}
	}
	rows:=[]obj{}
	out:=obj{"query":q,"kind":kind,"offset":a.Offset,"results":rows,"total":0,"next_offset":nil,"skipped_files":e.skipped,"note":"Fuzzy results are spelling suggestions, not resolved APIs. Pagination is stable while the index is unchanged."}
	// Account for row bytes once rather than re-encoding the entire page
	// after every candidate. Keep the same 128-byte metadata allowance.
	base,err:=json.Marshal(out)
	if err!=nil{return nil,err}
	total,rowsBytes:=0,0
	full:=false
	add:=func(c Class,k symbolKey,m *Method){
		total++
		if total<=a.Offset||full{return}
		n:=limit(a.Limit)
		if a.Limit<=0 && a.BudgetBytes==0 {n=6}
		if len(rows)>=n{full=true;return}
		row:=obj{"name":c.Name,"kind":k.Kind,"class":c.Name,"file":c.File,"line":c.Line,"match":k.Match,"distance":k.Distance,"modded":c.Modded}
		if m!=nil { row["name"]=m.Name;row["line"]=m.Line;row["signature"]=m.Signature }
		comma:=0
		if len(rows)>0 { comma=1 }
		b,err:=json.Marshal(row)
		if err!=nil||len(base)+rowsBytes+comma+len(b)+128>budget{
			if _,ok:=row["signature"];ok{delete(row,"signature");row["signature_omitted"]=true}
			b,err=json.Marshal(row)
			if err!=nil||len(base)+rowsBytes+comma+len(b)+128>budget{full=true;return}
		}
		rows=append(rows,row)
		rowsBytes+=comma+len(b)
	}
	for _,k:=range keys{
		if err:=ctx.Err();err!=nil{return nil,err}
		idx:=e.byName
		if k.Kind=="method"{idx=e.methods}
		lastFile:=""
		lastLine:=0
		for _,c:=range idx[k.Name]{
			if scope!=""&&!within(scope,c.File){continue}
			if a.Class!=""&&!strings.EqualFold(a.Class,c.Name){continue}
			if c.File==lastFile&&c.Line==lastLine{continue}
			lastFile,lastLine=c.File,c.Line
			if k.Kind=="class"{add(c,k,nil);continue}
			for _,m:=range c.Methods{
				if strings.ToLower(m.Name)!=k.Name{continue}
				add(c,k,&m)
			}
		}
	}
	out["results"]=rows
	out["total"]=total
	if a.Offset+len(rows)<total{
		if len(rows)==0{return nil,fmt.Errorf("next result cannot fit budget_bytes; increase budget")}
		out["next_offset"]=a.Offset+len(rows)
	}
	b,err:=json.Marshal(out)
	if err!=nil{return nil,err}
	if len(b)>budget{return nil,fmt.Errorf("search metadata exceeds budget_bytes")}
	return out,nil
}

func symbolTools()[]obj{
	str:=obj{"type":"string"}
	return []obj{tool("search_symbols","Exact/prefix/substring/fuzzy symbol search; paginate with next_offset. Fuzzy matches are suggestions.",schema(obj{"query":str,"kind":obj{"type":"string","enum":[]string{"all","class","method"}},"class":str,"path":str,"limit":obj{"type":"integer","minimum":1,"maximum":100},"offset":obj{"type":"integer","minimum":0,"maximum":1000000},"budget_bytes":obj{"type":"integer","minimum":1024,"maximum":28000}},"query"))}
}
