package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Read-only, bounded Git object inspection. No shell, diff drivers, filters,
// hooks, or caller-provided revision expressions.
func gitReviewRead(parent context.Context,root string,limitBytes int64,args ...string)([]byte,error) {
	return gitReviewReadInput(parent,root,limitBytes,"",args...)
}

// Keep stderr bounded even when Git emits a large diagnostic.
type reviewStderr struct { b []byte }
func (s *reviewStderr) Write(p []byte)(int,error) {
	n:=min(len(p),2048-len(s.b))
	s.b=append(s.b,p[:n]...)
	return len(p),nil
}

func gitReviewReadInput(parent context.Context, root string, limitBytes int64,input string,args ...string)([]byte,error){
	ctx,cancel:=context.WithTimeout(parent,30*time.Second)
	defer cancel()
	fixed:=[]string{"--no-optional-locks","-c","core.fsmonitor=false","-C",root}
	cmd:=exec.CommandContext(ctx,"git",append(fixed,args...)...)
	for _,v:=range os.Environ(){
		k,_,_:=strings.Cut(v,"=")
		if !strings.HasPrefix(strings.ToUpper(k),"GIT_"){cmd.Env=append(cmd.Env,v)}
	}
	cmd.Env=append(cmd.Env,"GIT_OPTIONAL_LOCKS=0","GIT_TERMINAL_PROMPT=0","GIT_LITERAL_PATHSPECS=1","GIT_NO_REPLACE_OBJECTS=1","GIT_NO_LAZY_FETCH=1")
	var stderr reviewStderr
	cmd.Stderr=&stderr
	if input!=""{cmd.Stdin=strings.NewReader(input)}
	out,err:=cmd.StdoutPipe();if err!=nil{return nil,err}
	if err=cmd.Start();err!=nil{return nil,err}
	b,err:=io.ReadAll(io.LimitReader(out,limitBytes+1))
	if err!=nil||int64(len(b))>limitBytes {
		_=cmd.Process.Kill();_=cmd.Wait()
		if ctx.Err()!=nil{return nil,fmt.Errorf("git %s: %w",args[0],ctx.Err())}
		return nil,fmt.Errorf("git %s output unreadable or over limit",args[0])
	}
	if err=cmd.Wait();err!=nil {
		if ctx.Err()!=nil{return nil,fmt.Errorf("git %s: %w",args[0],ctx.Err())}
		return nil,fmt.Errorf("git %s failed: %w (%s)",args[0],err,strings.TrimSpace(string(stderr.b)))
	}
	return b,nil
}
func validObjectID(s string)bool{
	if len(s)!=40&&len(s)!=64{return false}
	_,err:=hex.DecodeString(s);return err==nil
}
type oldTreeBlob struct { path,id string; size int }
type oldReviewSource struct { declarations []apiDeclaration; exists bool; err error }

// Read all selected paths from the same immutable HEAD. ls-tree checks object
// type/mode/size before cat-file receives any IDs. Chunk the path arguments for
// Windows command-line limits and the blob batches for bounded memory.
func gitOldSources(ctx context.Context,root,head string,paths []string) map[string]oldReviewSource {
	out:=make(map[string]oldReviewSource,len(paths))
	var blobs []oldTreeBlob
	for start:=0;start<len(paths); {
		end,chars:=start,0
		for end<len(paths) {
			n:=len(paths[end])+3
			if end>start&&chars+n>8000 {break}
			chars+=n;end++
		}
		group:=paths[start:end];start=end
		wanted:=make(map[string]bool,len(group))
		for _,p:=range group {wanted[p]=true}
		args:=append([]string{"ls-tree","--full-tree","-l","-z",head,"--"},group...)
		tree,err:=gitReviewRead(ctx,root,2<<20,args...)
		if err!=nil {
			for _,p:=range group {out[p]=oldReviewSource{err:err}}
			continue
		}
		if len(tree)>0&&tree[len(tree)-1]!=0 {
			for _,p:=range group {out[p]=oldReviewSource{err:fmt.Errorf("invalid Git tree output")}}
			continue
		}
		for _,line:=range strings.Split(string(tree),"\x00") {
			if line==""{continue}
			meta,name,ok:=strings.Cut(line,"\t")
			if !ok||!wanted[name] {continue}
			fields:=strings.Fields(meta)
			if len(fields)!=4||fields[1]!="blob"||(fields[0]!="100644"&&fields[0]!="100755")||!validObjectID(fields[2]) {
				out[name]=oldReviewSource{err:fmt.Errorf("unsupported Git tree entry")}
				continue
			}
			size,err:=strconv.Atoi(fields[3])
			if err!=nil||size<0||size>maxFile {
				out[name]=oldReviewSource{err:fmt.Errorf("HEAD source exceeds size limit or has invalid size")}
				continue
			}
			blobs=append(blobs,oldTreeBlob{name,fields[2],size})
		}
	}
	for start:=0;start<len(blobs); {
		end,size:=start,0
		for end<len(blobs) {
			n:=blobs[end].size+128
			if end>start&&size+n>maxFile+128 {break}
			size+=n;end++
		}
		group:=blobs[start:end];start=end
		var input strings.Builder
		for _,b:=range group {input.WriteString(b.id);input.WriteByte('\n')}
		data,err:=gitReviewReadInput(ctx,root,int64(size),input.String(),"cat-file","--batch")
		if err!=nil {
			// A failed batch is not success. Retry each immutable blob once
			// in isolation, unless the caller cancelled. This also isolates
			// a missing/corrupt object from other valid paths.
			for _,b:=range group {
				if ctx.Err()!=nil {out[b.path]=oldReviewSource{err:ctx.Err()};continue}
				raw,readErr:=gitReviewRead(ctx,root,maxFile,"cat-file","blob",b.id)
				if readErr==nil&&len(raw)!=b.size {readErr=fmt.Errorf("Git blob size mismatch")}
				if readErr!=nil {out[b.path]=oldReviewSource{err:readErr};continue}
				decl,parseErr:=apiDeclarations(raw,filepath.Join(root,filepath.FromSlash(b.path)),root)
				out[b.path]=oldReviewSource{decl,true,parseErr}
			}
			continue
		}
		parsed,err:=parseReviewBatch(data,group,root)
		if err!=nil {
			for _,b:=range group {out[b.path]=oldReviewSource{err:err}}
			continue
		}
		for p,v:=range parsed {out[p]=v}
	}
	return out
}

func parseReviewBatch(data []byte,blobs []oldTreeBlob,root string)(map[string]oldReviewSource,error) {
	out:=make(map[string]oldReviewSource,len(blobs))
	for _,b:=range blobs {
		header,rest,ok:=bytes.Cut(data,[]byte{'\n'})
		if !ok||len(header)>127{return nil,fmt.Errorf("invalid Git batch header")}
		fields:=strings.Fields(string(header))
		if len(fields)!=3||fields[0]!=b.id||fields[1]!="blob"||fields[2]!=strconv.Itoa(b.size) {
			return nil,fmt.Errorf("unexpected Git batch object")
		}
		if len(rest)<=b.size||rest[b.size]!='\n'{return nil,fmt.Errorf("truncated Git batch blob")}
		decl,err:=apiDeclarations(rest[:b.size],filepath.Join(root,filepath.FromSlash(b.path)),root)
		out[b.path]=oldReviewSource{decl,true,err}
		data=rest[b.size+1:]
	}
	if len(data)!=0{return nil,fmt.Errorf("unexpected trailing Git batch data")}
	return out,nil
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
	selected:=make([]string,0,maxRows)
	for _,f:=range files {
		if !strings.EqualFold(filepath.Ext(f.Path),".c"){continue}
		if len(selected)>=maxRows{break}
		// Invalid paths consume the same row budget, but never reach Git.
		selected=append(selected,f.Path)
	}
	validPaths:=make([]string,0,len(selected))
	for _,p:=range selected {if filepath.IsLocal(filepath.FromSlash(p)){validPaths=append(validPaths,p)}}
	oldSources:=gitOldSources(ctx,root,head,validPaths)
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
		old:=oldSources[f.Path]
		if old.err!=nil{row["reason"]="HEAD: "+old.err.Error();continue}
		var current []byte
		st,err:=os.Lstat(p)
		if err==nil{
			safe,er:=e.safe(p)
			if er!=nil||!within(root,safe)||!st.Mode().IsRegular(){row["reason"]="not an in-scope regular source file";continue}
			current,err=readBound(safe,maxFile)
			if err!=nil{row["reason"]="source unreadable or oversized";continue}
		}else if !os.IsNotExist(err){row["reason"]="source metadata unavailable";continue}
		if !old.exists&&current==nil{row["reason"]="no source in HEAD or working tree";continue}
		before:=old.declarations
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
