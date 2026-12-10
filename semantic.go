package main

import (
 "context"
 "fmt"
 "path/filepath"
 "sort"
 "strings"
)

const maxCallsPerFile = 20000

type CallRef struct {
 Symbol string `json:"symbol"`
 File string `json:"file"`
 Line int `json:"line"`
 Receiver string `json:"receiver,omitempty"`
 Kind string `json:"kind"`
}

func ident(s string) bool {
 if len(s)==0 || (s[0]>='0' && s[0]<='9') { return false }
 for i:=0;i<len(s);i++ { if !isIdent(s[i]) {return false} }
 return true
}

// Lexical candidates, not resolved references. Comments and quoted literals are tokens, not identifiers.
func indexCalls(source,path string,classes []Class) ([]CallRef,bool) {
 ts,_:=lex(source)
 return indexCallTokens(ts,path,classes)
}
func indexCallTokens(ts []Token,path string,classes []Class) ([]CallRef,bool) {
 type declarationKey struct { name string; line int }
 declarations:=map[declarationKey]bool{}
 for _,c:=range classes { for _,m:=range c.Methods { declarations[declarationKey{strings.TrimPrefix(m.Name,"~"),m.Line}]=true } }
 out:=[]CallRef{}
 for i:=0;i+1<len(ts);i++ {
  s:=ts[i].S
  if !ident(s) || ts[i+1].S!="(" {continue}
  switch s {case "if","while","for","foreach","switch","return","sizeof","catch","typename","defined":continue}
  if len(out)>=maxCallsPerFile {return out,true}
  kind:="call_candidate"
  if declarations[declarationKey{s,ts[i].Line}] {kind="declaration_or_call"}
  receiver:=""
  if i>=2 && ts[i-1].S=="." && ident(ts[i-2].S) {receiver=ts[i-2].S}
  out=append(out,CallRef{Symbol:s,File:path,Line:ts[i].Line,Receiver:receiver,Kind:kind})
 }
 return out,false
}

func (e *Engine) findReferences(q string,n int,path string)(obj,error) {
 return e.findReferencesContext(context.Background(),q,n,path)
}
func (e *Engine) findReferencesContext(ctx context.Context,q string,n int,path string) (obj,error) {
 if err:=ctx.Err();err!=nil{return nil,err}
 if !ident(q) {return nil,fmt.Errorf("query must be a method identifier")}
 var scope string
 if path!="" && path!="." {p,err:=e.safe(path);if err!=nil{return nil,err};scope=p}
 e.ensureIndex();e.mu.RLock();defer e.mu.RUnlock();e.lookups.Add(1)
 results:=[]CallRef{};total:=0
 for _,r:=range e.refs[strings.ToLower(q)] {
  if err:=ctx.Err();err!=nil{return nil,err}
  if scope!=""&&!within(scope,r.File){continue}
  total++;if len(results)<limit(n){results=append(results,r)}
 }
 truncated:=e.truncatedFilesLocked(scope)
 return obj{"query":q,"results":results,"total":total,"truncated":total>len(results),"reference_truncated_files":truncated,"note":"Lexical call/declaration candidates; receiver types and overload resolution are not inferred. Verify with read_source."},nil
}

type MethodShape struct {
 Types []string
 Required int
 Override bool
}

// Only ordinary parameter declarations are interpreted. Unsupported syntax yields unknown.
func methodShape(m Method)(MethodShape,bool){
 t,_:=lex(m.Signature);s:=MethodShape{Types:[]string{}}
 i:=0;for i<len(t)&&t[i].S!="("{if t[i].S=="override"{s.Override=true};i++}
 if i==len(t){return s,false}
 j:=matching(t,i,"(",")");if j<0||j!=len(t)-1{return s,false}
 if j==i+1{return s,true}
 start:=i+1;angle,paren,bracket,brace:=0,0,0,0;defaulted:=false
 add:=func(part []Token)bool{
  cut:=len(part);a,p,b,c:=0,0,0,0
  for k,x:=range part{
   if x.S=="="&&a==0&&p==0&&b==0&&c==0{cut=k;break}
   switch x.S{case "<":a++;case ">":a--;case "(":p++;case ")":p--;case "[":b++;case "]":b--;case "{":c++;case "}":c--}
  }
  if cut<2||!ident(part[cut-1].S){return false}
  if cut<len(part){defaulted=true}else{if defaulted{return false};s.Required++}
  var ptype []string
  for _,x:=range part[:cut-1]{ptype=append(ptype,x.S)}
  s.Types=append(s.Types,strings.Join(ptype,""))
  return true
 }
 inDefault:=false
 for k:=i+1;k<j;k++{
  x:=t[k].S
  if x=="="&&angle==0&&paren==0&&bracket==0&&brace==0 {inDefault=true}
  switch x{
  case "<":if !inDefault{angle++}
  case ">":if !inDefault{angle--}
  case "(":paren++
  case ")":paren--
  case "[":bracket++
  case "]":bracket--
  case "{":brace++
  case "}":brace--
  case ",":if angle==0&&paren==0&&bracket==0&&brace==0{if !add(t[start:k]){return s,false};start=k+1;inDefault=false}
  }
  if angle<0||paren<0||bracket<0||brace<0{return s,false}
 }
 if angle!=0||paren!=0||bracket!=0||brace!=0||!add(t[start:j]){return s,false}
 return s,true
}

type cachedMethodShape struct {
 shape MethodShape
 ok bool
 count int
}

// The caller holds the index read lock; shape slices are immutable.
func (e *Engine) methodShapeLocked(m Method)(MethodShape,bool) {
 if v,ok:=e.shapes[m.Signature];ok { return v.shape,v.ok }
 return methodShape(m)
}

func (e *Engine) truncatedFilesLocked(scope string)int {
 if scope=="" { return e.truncatedCount }
 n:=0
 for p,v:=range e.entries { if v.RefsTruncated&&within(scope,p) { n++ } }
 return n
}

type Candidate struct {
 Class Class
 Method Method
}

func (e *Engine) candidatesLocked(seeds []string,name string,exclude *Class)([]Candidate,bool){
 queue:=append([]string{},seeds...);seen:=map[string]bool{};out:=[]Candidate{};incomplete:=false
 for len(queue)>0{
  key:=strings.ToLower(queue[0]);queue=queue[1:]
  if key==""||seen[key]{continue}
  if len(seen)>=128{return out,true};seen[key]=true
  defs:=e.byName[key];if len(defs)==0{incomplete=true}
  for _,c:=range defs{
   if c.Base!=""{queue=append(queue,c.Base)}
   if exclude!=nil&&c.File==exclude.File&&c.Line==exclude.Line&&c.Name==exclude.Name{continue}
   for _,m:=range c.Methods{
    if m.Name==name{if len(out)>=100{return out,true};out=append(out,Candidate{c,m})}
   }
  }
 }
 return out,incomplete
}
func sameTypes(a,b []string)bool{
 if len(a)!=len(b){return false};for i:=range a{if a[i]!=b[i]{return false}};return true
}
func normalizeTypes(a []string)[]string{
 out:=make([]string,len(a));for i,s:=range a{out[i]=strings.Join(strings.Fields(s),"")};return out
}

func (e *Engine) checkCall(cl,q string,argc *int,types []string,n int)(obj,error){
 if !ident(cl)||!ident(q){return nil,fmt.Errorf("class and query must be identifiers")}
 if types!=nil{
  if argc!=nil&&*argc!=len(types){return nil,fmt.Errorf("argc conflicts with argument_types")}
  v:=len(types);argc=&v;types=normalizeTypes(types)
 }
 if argc!=nil&&(*argc<0||*argc>128){return nil,fmt.Errorf("argc must be 0..128")}
 e.ensureIndex();e.mu.RLock();defer e.mu.RUnlock();e.lookups.Add(1)
 candidates,incomplete:=e.candidatesLocked([]string{cl},q,nil)
 results:=[]obj{};arityMatches,exactMatches,unknown:=0,0,0
 for _,c:=range candidates{
  s,ok:=e.methodShapeLocked(c.Method)
  r:=obj{"class":c.Class.Name,"method":c.Method,"file":c.Class.File,"shape_known":ok}
  if ok{
   r["required_arguments"]=s.Required;r["max_arguments"]=len(s.Types);r["parameter_types"]=s.Types
   if argc!=nil{
    matches:=*argc>=s.Required&&*argc<=len(s.Types);r["arity_compatible"]=matches
    if matches{arityMatches++;if types!=nil{same:=sameTypes(types,s.Types[:*argc]);r["exact_type_spelling_match"]=same;if same{exactMatches++}}}
   }
  }else{unknown++}
  if len(results)<limit(n){results=append(results,r)}
 }
 status:="indexed_candidates"
 if len(candidates)==0{status="not_indexed"}else if argc!=nil&&arityMatches==0{status="no_known_arity_match"}else if types!=nil&&exactMatches==0{status="no_exact_type_spelling_match"}
 return obj{"status":status,"total_candidates":len(candidates),"arity_matches":arityMatches,"exact_type_matches":exactMatches,"unknown_shapes":unknown,"incomplete_hierarchy":incomplete,"results":results,"truncated":len(results)<len(candidates),"note":"Advisory only. Exact type spelling is not assignability. Native APIs, implicit conversions, macros, visibility and mod load order require the real Enforce compiler."},nil
}

func (e *Engine) validateEnforce(path string,n int)(obj,error){
 return e.validateEnforceContext(context.Background(),path,n)
}
func (e *Engine) validateEnforceContext(ctx context.Context,path string,n int)(obj,error){
 if err:=ctx.Err();err!=nil{return nil,err}
 if path==""{path="."};scope,err:=e.safe(path);if err!=nil{return nil,err}
 e.ensureIndex();e.mu.RLock();defer e.mu.RUnlock();e.lookups.Add(1)
 paths:=[]string{}
 if _,ok:=e.entries[scope];ok {paths=append(paths,scope)} else {
  for p:=range e.entries {
   if err:=ctx.Err();err!=nil{return nil,err}
   if within(scope,p){paths=append(paths,p)}
  }
  sort.Strings(paths)
 }
 findings:=[]Finding{};total,checked:=0,0
 add:=func(f Finding){total++;if len(findings)<limit(n){findings=append(findings,f)}}
 for _,p:=range paths{
  if err:=ctx.Err();err!=nil{return nil,err}
  entry:=e.entries[p]
  for _,f:=range entry.Issues{add(f)}
  for _,c:=range entry.Classes{
   for _,m:=range c.Methods{
    if err:=ctx.Err();err!=nil{return nil,err}
    s,ok:=e.methodShapeLocked(m);if !ok||!s.Override{continue};checked++
    seeds:=[]string{c.Base};if c.Modded{seeds=append(seeds,c.Name)}
    candidates,incomplete:=e.candidatesLocked(seeds,m.Name,&c)
    matched,unknown:=false,false
    for _,v:=range candidates{vshape,vok:=e.methodShapeLocked(v.Method);if !vok{unknown=true}else if sameTypes(s.Types,vshape.Types){matched=true}}
    if matched{continue}
    kind:="override_unresolved";msg:="No indexed parent declaration for "+c.Name+"."+m.Name
    if len(candidates)>0{kind="override_signature_unconfirmed";msg="No exact indexed parent parameter-type match for "+c.Name+"."+m.Name}
    if incomplete||unknown{msg+=" (incomplete index or unknown signature)"}
    add(Finding{File:p,Line:m.Line,Kind:kind,Message:msg})
   }
  }
 }
 return obj{"scope":filepath.Clean(scope),"files_checked":len(paths),"overrides_checked":checked,"findings":findings,"total_findings":total,"truncated":total>len(findings),"note":"Heuristic source diagnostics, not compiler errors. Modded load order, native declarations, macros and type assignability are not resolved."},nil
}

func semanticTools()[]obj{
 str:=obj{"type":"string"};num:=obj{"type":"integer","minimum":1,"maximum":100}
 return []obj{
  tool("find_references","Find indexed lexical call/declaration candidates for a method name; optionally restrict to an allowed path.",schema(obj{"query":str,"path":str,"limit":num},"query")),
  tool("check_call","Check indexed method candidates, argument counts and optional exact type spelling. Not a compiler or assignability check.",schema(obj{"class":str,"query":str,"argc":obj{"type":"integer","minimum":0,"maximum":128},"argument_types":obj{"type":"array","items":str,"maxItems":128},"limit":num},"class","query")),
  tool("validate_enforce","Check source delimiters and advisory override signature candidates in an allowed path.",schema(obj{"path":str,"limit":num})),
 }
}
