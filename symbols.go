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
	q:=strings.ToLower(strings.TrimSpace(a.Query))
	if len(q)>128||!ident(q){return nil,fmt.Errorf("query must be an identifier of 1..128 bytes")}
	kind:=a.Kind
	if kind==""{kind="all"}
	if kind!="all"&&kind!="class"&&kind!="method"{return nil,fmt.Errorf("kind must be all, class or method")}
	if a.Offset<0||a.Offset>1000000{return nil,fmt.Errorf("offset must be 0..1000000")}
	budget:=a.BudgetBytes
	if budget==0{budget=12000}
	if budget<1024||budget>28000{return nil,fmt.Errorf("budget_bytes must be 1024..28000")}
	var scope string
	if a.Path!=""{var err error;scope,err=e.safe(a.Path);if err!=nil{return nil,err}}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	keys:=[]symbolKey{}
	addKeys:=func(k string,idx map[string][]Class){
		for name:=range idx{
			if ctx.Err()!=nil{return}
			match,rank,d:=rankSymbol(q,name)
			if match!=""{keys=append(keys,symbolKey{name,k,match,rank,d})}
		}
	}
	if kind!="method"{addKeys("class",e.byName)}
	if kind!="class"{addKeys("method",e.methods)}
	if err:=ctx.Err();err!=nil{return nil,err}
	sort.Slice(keys,func(i,j int)bool{
		x,y:=keys[i],keys[j]
		if x.Rank!=y.Rank{return x.Rank<y.Rank}
		if x.Distance!=y.Distance{return x.Distance<y.Distance}
		if x.Name!=y.Name{return x.Name<y.Name}
		return x.Kind<y.Kind
	})
	rows:=[]obj{}
	out:=obj{"query":q,"kind":kind,"offset":a.Offset,"results":rows,"total":0,"next_offset":nil,"skipped_files":e.skipped,"note":"Fuzzy results are spelling suggestions, not resolved APIs. Pagination is stable while the index is unchanged."}
	total:=0
	full:=false
	add:=func(row obj){
		total++
		if total<=a.Offset||full{return}
		if len(rows)>=limit(a.Limit){full=true;return}
		candidate:=append(rows,row)
		out["results"]=candidate
		b,err:=json.Marshal(out)
		if err!=nil||len(b)+128>budget{
			if _,ok:=row["signature"];ok{delete(row,"signature");row["signature_omitted"]=true}
			b,err=json.Marshal(out)
			if err!=nil||len(b)+128>budget{out["results"]=rows;full=true;return}
		}
		rows=candidate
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
			row:=func(name string,line int)obj{return obj{"name":name,"kind":k.Kind,"class":c.Name,"file":c.File,"line":line,"match":k.Match,"distance":k.Distance,"modded":c.Modded}}
			if k.Kind=="class"{add(row(c.Name,c.Line));continue}
			for _,m:=range c.Methods{
				if strings.ToLower(m.Name)!=k.Name{continue}
				v:=row(m.Name,m.Line);v["signature"]=m.Signature;add(v)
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
	return []obj{tool("search_symbols","Rank exact, prefix, substring and small spelling-edit matches for classes or methods; supports offset pagination and a JSON byte budget.",schema(obj{"query":str,"kind":obj{"type":"string","enum":[]string{"all","class","method"}},"class":str,"path":str,"limit":obj{"type":"integer","minimum":1,"maximum":100},"offset":obj{"type":"integer","minimum":0,"maximum":1000000},"budget_bytes":obj{"type":"integer","minimum":1024,"maximum":28000}},"query"))}
}
