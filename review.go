package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Read-only, bounded Git object inspection. No shell, diff drivers, filters,
// hooks, or caller-provided revision expressions.
func gitReviewRead(parent context.Context, root string, limitBytes int64, args ...string)([]byte,error){
	ctx,cancel:=context.WithTimeout(parent,15*time.Second)
	defer cancel()
	fixed:=[]string{"--no-optional-locks","-c","core.fsmonitor=false","-C",root}
	cmd:=exec.CommandContext(ctx,"git",append(fixed,args...)...)
	for _,v:=range os.Environ(){
		k,_,_:=strings.Cut(v,"=")
		if !strings.HasPrefix(strings.ToUpper(k),"GIT_"){cmd.Env=append(cmd.Env,v)}
	}
	cmd.Env=append(cmd.Env,"GIT_OPTIONAL_LOCKS=0","GIT_TERMINAL_PROMPT=0","GIT_LITERAL_PATHSPECS=1","GIT_NO_REPLACE_OBJECTS=1","GIT_NO_LAZY_FETCH=1")
	cmd.Stderr=io.Discard
	out,err:=cmd.StdoutPipe();if err!=nil{return nil,err}
	if err=cmd.Start();err!=nil{return nil,err}
	b,err:=io.ReadAll(io.LimitReader(out,limitBytes+1))
	if err!=nil||int64(len(b))>limitBytes{_=cmd.Process.Kill();_=cmd.Wait();return nil,fmt.Errorf("Git output unreadable or over limit")}
	if err=cmd.Wait();err!=nil{return nil,fmt.Errorf("Git object read failed: %w",err)}
	return b,nil
}
func validObjectID(s string)bool{
	if len(s)!=40&&len(s)!=64{return false}
	_,err:=hex.DecodeString(s);return err==nil
}
func gitOldSource(ctx context.Context,root,head,path string)([]byte,bool,error){
	tree,err:=gitReviewRead(ctx,root,16384,"ls-tree","-z",head,"--",path)
	if err!=nil{return nil,false,err}
	if len(tree)==0{return nil,false,nil}
	line,ok:=strings.CutSuffix(string(tree),"\x00")
	if !ok||strings.ContainsRune(line,0){return nil,false,fmt.Errorf("ambiguous Git tree entry")}
	meta,name,ok:=strings.Cut(line,"\t")
	fields:=strings.Fields(meta)
	if !ok||name!=path||len(fields)!=3||fields[1]!="blob"||(fields[0]!="100644"&&fields[0]!="100755")||!validObjectID(fields[2]){return nil,false,fmt.Errorf("unsupported Git tree entry")}
	b,err:=gitReviewRead(ctx,root,maxFile,"cat-file","blob",fields[2])
	return b,true,err
}

type apiDeclaration struct{
	Class string
	Kind string
	Name string
	Signature string
	Line int
}
func declarationKey(d apiDeclaration)string{
	return d.Class+"\x00"+d.Kind+"\x00"+d.Name+"\x00"+d.Signature
}
func apiDeclarations(source []byte,path,root string)([]apiDeclaration,error){
	if !utf8.Valid(source){return nil,fmt.Errorf("not UTF-8 source")}
	classes,issues:=parseScript(string(source),path,root)
	if len(issues)>0{return nil,fmt.Errorf("source has lexical or delimiter diagnostics")}
	out:=[]apiDeclaration{}
	for _,c:=range classes{
		kind:="class"
		if c.Modded{kind="modded_class"}
		out=append(out,apiDeclaration{c.Name,kind,c.Name,c.Base,c.Line})
		for _,m:=range c.Methods{
			t,_:=lex(m.Signature)
			tokens:=make([]string,0,len(t))
			for _,x:=range t{tokens=append(tokens,x.S)}
			out=append(out,apiDeclaration{c.Name,"method",m.Name,strings.Join(tokens," "),m.Line})
		}
	}
	return out,nil
}
func declarationDelta(before,after []apiDeclaration)(removed,added []apiDeclaration){
	// Match multisets, including overloads and repeated modded declarations.
	diff:=func(a,b []apiDeclaration)[]apiDeclaration{
		counts:=map[string]int{}
		for _,d:=range b{counts[declarationKey(d)]++}
		out:=[]apiDeclaration{}
		for _,d:=range a{
			k:=declarationKey(d)
			if counts[k]>0{counts[k]--;continue}
			out=append(out,d)
		}
		return out
	}
	return diff(before,after),diff(after,before)
}

func (e *Engine) reviewDiff(ctx context.Context,a Args)(obj,error){
	if a.Path==""{a.Path="."}
	root,err:=e.safe(a.Path);if err!=nil{return nil,err}
	if _,err=os.Lstat(filepath.Join(root,".git"));err!=nil{return nil,fmt.Errorf("path must be a Git working-tree root")}
	h,err:=gitReviewRead(ctx,root,128,"rev-parse","--verify","HEAD")
	if err!=nil{return nil,fmt.Errorf("review requires an existing HEAD commit: %w",err)}
	head:=strings.TrimSpace(string(h))
	if !validObjectID(head){return nil,fmt.Errorf("invalid HEAD object ID")}
	status,err:=gitStatusContext(ctx,root);if err!=nil{return nil,err}
	files,err:=parseChanged(status);if err!=nil{return nil,err}
	e.invalidate()
	e.refresh(false)
	rows:=[]obj{}
	total,checked:=0,0
	maxRows:=min(limit(a.Limit),20)
	for _,f:=range files{
		if err:=ctx.Err();err!=nil{return nil,err}
		if !strings.EqualFold(filepath.Ext(f.Path),".c"){continue}
		total++
		if len(rows)>=maxRows{continue}
		row:=obj{"path":f.Path,"git_status":f.Status,"status":"not_tested"}
		rows=append(rows,row)
		rel:=filepath.FromSlash(f.Path)
		if !filepath.IsLocal(rel){row["reason"]="invalid relative path";continue}
		p:=filepath.Join(root,rel)
		old,oldExists,err:=gitOldSource(ctx,root,head,f.Path)
		if err!=nil{row["reason"]=err.Error();continue}
		var current []byte
		st,err:=os.Lstat(p)
		if err==nil{
			safe,er:=e.safe(p)
			if er!=nil||!within(root,safe)||!st.Mode().IsRegular(){row["reason"]="not an in-scope regular source file";continue}
			current,err=readBound(safe,maxFile)
			if err!=nil{row["reason"]="source unreadable or oversized";continue}
		}else if !os.IsNotExist(err){row["reason"]="source metadata unavailable";continue}
		if !oldExists&&current==nil{row["reason"]="no source in HEAD or working tree";continue}
		before,err:=apiDeclarations(old,p,root)
		if err!=nil{row["reason"]="HEAD: "+err.Error();continue}
		after,err:=apiDeclarations(current,p,root)
		if err!=nil{row["reason"]="working tree: "+err.Error();continue}
		removed,added:=declarationDelta(before,after)
		row["removed_total"],row["added_total"]=len(removed),len(added)
		row["removed"]=removed[:min(10,len(removed))]
		row["added"]=added[:min(10,len(added))]
		row["declarations_truncated"]=len(removed)>10||len(added)>10
		row["status"]="checked"
		checked++
		// Reference evidence is deliberately lexical and bounded. Only
		// removed/changed method spellings are searched in the current index.
		names:=map[string]bool{}
		for _,d:=range removed{if d.Kind=="method"{names[d.Name]=true}}
		keys:=make([]string,0,len(names))
		for k:=range names{keys=append(keys,k)}
		sort.Strings(keys)
		refs:=[]obj{}
		e.mu.RLock()
		for _,k:=range keys[:min(10,len(keys))]{
			rs:=e.refs[strings.ToLower(k)]
			samples:=[]CallRef{}
			count:=0
			for _,ref:=range rs{
				if ref.Symbol!=k{continue}
				count++
				if len(samples)<3{samples=append(samples,ref)}
			}
			refs=append(refs,obj{"method":k,"lexical_candidates":count,"samples":samples})
		}
		e.mu.RUnlock()
		row["reference_candidates"]=refs
		row["reference_methods_truncated"]=len(keys)>10
	}
	return trimRows(obj{"root":root,"head":head,"changed_scripts":total,"checked_scripts":checked,"results":rows,"results_truncated":total>len(rows),"note":"HEAD versus current working-tree source; staged-only content is not compared separately. Added/removed declarations are lexical differences, not proof of API incompatibility. Reference candidates can include unrelated methods and declarations. Fields, macros and global functions are not compared."},"results")
}
func reviewTools()[]obj{
	return []obj{tool("review_diff","Compare changed Enforce source declarations against Git HEAD and return bounded lexical reference candidates for removed signatures.",schema(obj{"path":obj{"type":"string"},"limit":obj{"type":"integer","minimum":1,"maximum":100}},"path"))}
}
