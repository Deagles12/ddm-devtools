package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type bodyScope struct {
	class,base,method string
	modded bool
	paramsStart,paramsEnd int
	classStart,classEnd int
	start,end int
}

// Locate ordinary class method bodies. This is intentionally a bounded
// structural heuristic; macro-generated or global methods are not inferred.
func methodBodies(t []Token,line int)[]bodyScope{
	out:=[]bodyScope{}
	for i:=0;i+1<len(t);i++{
		if t[i].S!="class"||!ident(t[i+1].S){continue}
		j:=i+2
		base:=""
		if j+1<len(t)&&(t[j].S==":"||t[j].S=="extends"){base=t[j+1].S;j+=2}
		for j<len(t)&&t[j].S!="{"&&t[j].S!=";"&&j-i<64{j++}
		if j>=len(t)||t[j].S!="{"{continue}
		k:=matching(t,j,"{","}")
		if k<0{continue}
		if line<t[j].Line||line>t[k].Line{continue}
		seg:=j+1
		for p:=j+1;p<k;p++{
			switch t[p].S{
			case ";":seg=p+1
			case "{":
				end:=matching(t,p,"{","}")
				if end<0||end>=k{p=k;continue}
				p=end;seg=p+1
			case "(":
				end:=matching(t,p,"(",")")
				if end<0||end>=k{p=k;continue}
				if p>seg&&ident(t[p-1].S)&&end+1<k&&t[end+1].S=="{"{
					valid:=true
					for q:=seg;q<p;q++{if t[q].S=="="||t[q].S=="#"||t[q].S=="class"{valid=false;break}}
					last:=matching(t,end+1,"{","}")
					if last<0||last>=k{p=k;continue}
					if valid&&line>=t[end+1].Line&&line<=t[last].Line{
						out=append(out,bodyScope{class:t[i+1].S,base:base,method:t[p-1].S,modded:i>0&&t[i-1].S=="modded",paramsStart:p+1,paramsEnd:end,classStart:j,classEnd:k,start:end+1,end:last})
					}
					p=last;seg=p+1
				}else{p=end}
			}
		}
	}
	return out
}

type receiverBinding struct{typ,origin string}
func qualifier(s string)bool{
	switch s{case "ref","autoptr","out","inout","const","notnull","private","protected","public","static":return true};return false
}
func reservedType(s string)bool{
	switch s{case "return","throw","break","continue","delete","new","case","else","if","while","for","foreach","switch","do","default","void":return true};return false
}

// Accept only simple declarations. Generic or inferred variable bindings are
// recorded as unknown where their name is available, so they can shadow a parameter.
func simpleDecl(t []Token)(string,receiverBinding,bool){
	for len(t)>0&&qualifier(t[0].S){t=t[1:]}
	if len(t)<2||!ident(t[0].S)||reservedType(t[0].S){return "",receiverBinding{},false}
	typ:=t[0].S
	i:=1
	if i<len(t)&&t[i].S=="<"{
		end:=matching(t,i,"<",">")
		if end<0{return "",receiverBinding{},false}
		i=end+1;typ=""
	}
	if i>=len(t)||!ident(t[i].S){return "",receiverBinding{},false}
	if i+1<len(t)&&t[i+1].S!="="&&t[i+1].S!=";"&&t[i+1].S!=","&&t[i+1].S!="["{return "",receiverBinding{},false}
	if typ=="auto"||typ=="var"||(i+1<len(t)&&t[i+1].S=="["){typ=""}
	return t[i].S,receiverBinding{typ:typ},true
}
func parameterBindings(t []Token)map[string]receiverBinding{
	out:=map[string]receiverBinding{}
	start,depth:=0,0
	for i:=0;i<=len(t);i++{
		if i==len(t)||(t[i].S==","&&depth==0){
			if name,b,ok:=simpleDecl(t[start:i]);ok{b.origin="parameter";out[name]=b}
			start=i+1
			continue
		}
		switch t[i].S{case "<","(","[","{":depth++;case ">",")","]","}":if depth>0{depth--}}
	}
	return out
}

// Find argument count for ordinary nested expressions. Generics and unusual
// syntax can still be ambiguous; arity is advisory, not overload resolution.
func callArity(t []Token,open int)(int,bool){
	end:=matching(t,open,"(",")")
	if end<0{return 0,false}
	if end==open+1{return 0,true}
	depth,n:=0,1
	for i:=open+1;i<end;i++{
		switch t[i].S{
		case "(","[","{":depth++
		case ")","]","}":depth--
		case ",":if depth==0{n++}
		case "<",">":return 0,false
		}
		if depth<0{return 0,false}
	}
	return n,depth==0
}

type siteCandidate struct{
	owner,method,receiver,typ,origin,symbol string
	argc int
	arityKnown bool
}
// Only ordinary fields declared directly in this class body are considered.
func fieldBindings(t []Token,b bodyScope)map[string]receiverBinding{
	out:=map[string]receiverBinding{}
	start:=b.classStart+1
	for i:=start;i<b.classEnd;i++{
		switch t[i].S{
		case "{":
			end:=matching(t,i,"{","}")
			if end<0||end>=b.classEnd{return out}
			i=end;start=i+1
		case ";":
			part:=t[start:i]
			if name,v,ok:=simpleDecl(part);ok{
				// Ignore ambiguous multiple declarators, macros and method declarations.
				supported:=true
				depth:=0
				for _,x:=range part{
					switch x.S{case "<","(","[":depth++;case ">",")","]":depth--;case "#":supported=false;case ",":if depth==0{supported=false}}
				}
				if supported{v.origin="declared_field";if _,exists:=out[name];exists{v.typ=""};out[name]=v}
			}
			start=i+1
		}
	}
	return out
}

func scanBody(t []Token,b bodyScope,line int,query string,maxSites int)[]siteCandidate{
	fields:=fieldBindings(t,b)
	scopes:=[]map[string]receiverBinding{parameterBindings(t[b.paramsStart:b.paramsEnd]),{}}
	out:=[]siteCandidate{}
	paren:=0
	for i:=b.start+1;i<b.end;i++{
		x:=t[i].S
		if t[i].Line>line{break}
		switch x{
		case "(":paren++
		case ")":if paren>0{paren--}
		case "{":scopes=append(scopes,map[string]receiverBinding{})
		case "}":if len(scopes)>2{scopes=scopes[:len(scopes)-1]}
		}
		if paren==0&&i>0&&(t[i-1].S=="{"||t[i-1].S==";"||t[i-1].S=="}"){
			end:=i
			for end<b.end&&end-i<64&&t[end].S!=";"&&t[end].S!="{"&&t[end].S!="}"{end++}
			if name,v,ok:=simpleDecl(t[i:end]);ok{
				v.origin="local"
				scopes[len(scopes)-1][name]=v
			}
		}
		if t[i].Line!=line||!ident(x)||i+1>=b.end||t[i+1].S!="("||(query!=""&&x!=query){continue}
		switch x{case "if","while","for","foreach","switch","return","sizeof","catch","typename","defined":continue}
		s:=siteCandidate{owner:b.class,method:b.method,symbol:x,origin:"unknown"}
		s.argc,s.arityKnown=callArity(t,i+1)
		if i>=2&&t[i-1].S=="."&&ident(t[i-2].S){
			s.receiver=t[i-2].S
			// Do not claim a receiver type for chained member access.
			chained:=i>=3&&(t[i-3].S=="."||t[i-3].S==":")
			if !chained{
				switch s.receiver{
				case "this":s.typ=b.class;s.origin="this"
				case "super":
					if !b.modded&&b.base!=""{s.typ=b.base;s.origin="explicit_base"}else{s.origin="modded_or_unknown_base"}
				default:
					found:=false
					for j:=len(scopes)-1;j>=0;j--{
						if v,ok:=scopes[j][s.receiver];ok{s.typ=v.typ;s.origin=v.origin;found=true;break}
					}
					if !found {if v,ok:=fields[s.receiver];ok{s.typ=v.typ;s.origin=v.origin}}
				}
			}else if i>=4&&t[i-3].S=="."&&t[i-4].S=="this"&&(i<5||(t[i-5].S!="."&&t[i-5].S!=":")){
				// this.field.Method() is unambiguous about its field receiver;
				// local variables with the same name do not shadow it.
				if v,ok:=fields[s.receiver];ok{s.typ=v.typ;s.origin="explicit_this_field"}
			}
		}else if i>0&&t[i-1].S!="."&&t[i-1].S!=":"&&t[i-1].S!="new"{
			// An unqualified call may resolve to a global function instead.
			s.typ=b.class;s.origin="implicit_this_candidate"
		}
		out=append(out,s)
		if len(out)>=maxSites{break}
	}
	return out
}

func (e *Engine) resolveCallsite(a Args)(obj,error){
	if a.Path==""||a.From<1||a.From>100000000{return nil,fmt.Errorf("path and valid from line required")}
	if a.Query!=""&&(!ident(a.Query)||len(a.Query)>256){return nil,fmt.Errorf("query must be a method identifier")}
	p,err:=e.safe(a.Path)
	if err!=nil{return nil,err}
	if !strings.EqualFold(filepath.Ext(p),".c"){return nil,fmt.Errorf("expected an Enforce .c file")}
	data,err:=readBound(p,maxFile)
	if err!=nil{return nil,err}
	if !utf8.Valid(data){return nil,fmt.Errorf("not UTF-8 text")}
	t,issues:=lex(string(data))
	if len(issues)>0||len(delimiters(t))>0{return obj{"file":p,"line":a.From,"calls":[]obj{},"status":"unsupported_or_incomplete_syntax"},nil}
	bodies:=methodBodies(t,a.From)
	n:=min(limit(a.Limit),20)
	sites:=[]siteCandidate{}
	for _,b:=range bodies{
		sites=append(sites,scanBody(t,b,a.From,a.Query,n+1-len(sites))...)
		if len(sites)>n{break}
	}
	truncated:=len(sites)>n
	if truncated{sites=sites[:n]}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	rows:=[]obj{}
	for _,s:=range sites{
		row:=obj{"owner_class":s.owner,"owner_method":s.method,"method":s.symbol,"receiver":s.receiver,"receiver_origin":s.origin,"receiver_type_candidate":s.typ,"status":"unresolved"}
		if s.arityKnown{row["argument_count_candidate"]=s.argc}
		if s.typ!=""{
			candidates,incomplete:=e.candidatesLocked([]string{s.typ},s.symbol,nil)
			cands:=[]obj{}
			for _,c:=range candidates{
				if len(cands)>=6{break}
				r:=obj{"class":c.Class.Name,"file":c.Class.File,"line":c.Method.Line,"signature":c.Method.Signature}
				if shape,ok:=e.methodShapeLocked(c.Method);ok&&s.arityKnown{r["arity_compatible"]=s.argc>=shape.Required&&s.argc<=len(shape.Types)}
				cands=append(cands,r)
			}
			row["candidates"]=cands
			row["total_candidates"]=len(candidates)
			row["incomplete_hierarchy"]=incomplete
			if len(candidates)>0{row["status"]="indexed_candidates"}else{row["status"]="no_indexed_candidate"}
		}
		rows=append(rows,row)
	}
	return trimRows(obj{"file":p,"line":a.From,"calls":rows,"calls_truncated":truncated,"note":"Heuristic receiver candidates from this, explicit super, simple parameters, block-local declarations, direct fields and possible implicit this. Global functions, inherited fields, unsupported expressions, macros, unusual shadowing and mod load order are not fully resolved. Confirm with real compiler."},"calls")
}
func callsiteTools()[]obj{
	return []obj{tool("resolve_callsite","Inspect calls on an exact Enforce source line, infer simple receiver candidates and return indexed method signatures.",schema(obj{"path":obj{"type":"string"},"from":obj{"type":"integer","minimum":1},"query":obj{"type":"string"},"limit":obj{"type":"integer","minimum":1,"maximum":100}},"path","from"))}
}
