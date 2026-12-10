package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var workshopIDRE = regexp.MustCompile("^[0-9]+$")

func validWorkshopID(s string) bool {
	v,err:=strconv.ParseUint(s,10,64)
	return workshopIDRE.MatchString(s) && err==nil && v!=0
}

func (e *Engine) releaseCheck(a Args) (obj,error) {
	if a.Path=="" { a.Path="." }
	root,err:=e.safe(a.Path)
	if err!=nil { return nil,err }
	if a.WorkshopID!="" && !validWorkshopID(a.WorkshopID) { return nil,fmt.Errorf("workshop_id must be a nonzero decimal ID") }
	audit,err:=e.audit(root,min(limit(a.Limit),20))
	if err!=nil { return nil,err }
	checks:=[]obj{}
	add:=func(name,status,detail string){ checks=append(checks,obj{"name":name,"status":status,"detail":detail}) }
	for _,name:=range []string{"mod.cpp","meta.cpp","Addons","Keys"} {
		p,err:=e.safe(filepath.Join(root,name))
		ok:=false
		if err==nil { if st,er:=os.Stat(p);er==nil { if name=="Addons"||name=="Keys" { ok=st.IsDir() } else { ok=st.Mode().IsRegular() } } }
		if ok { add(name,"PASS","Present in release directory") } else { add(name,"FAIL","Missing or incorrect file type") }
	}
	meta,err:=e.safe(filepath.Join(root,"meta.cpp"))
	id:=""
	if err==nil {
		b,er:=readBound(meta,maxFile)
		if er==nil {
			t,_:=lex(string(b))
			count:=0
			for i:=0;i+3<len(t);i++ {
				if t[i].S=="publishedid" && t[i+1].S=="=" && t[i+3].S==";" {
					count++
					id=t[i+2].S
				}
			}
			if count!=1 { id="" }
		}
	}
	switch {
	case a.WorkshopID=="":
		add("workshop_identity","NOT_TESTED","No owner-confirmed expected ID; recorded metadata alone does not prove identity")
	case id!=a.WorkshopID:
		add("workshop_identity","FAIL","Expected "+a.WorkshopID+"; missing, ambiguous or different publishedid: "+id)
	default:
		add("workshop_identity","PASS","Metadata matches caller-provided ID; external Workshop identity not verified")
	}
	if audit["pbo_count"].(int)==0 { add("pbo_presence","FAIL","No PBO found") } else { add("pbo_presence","PASS","PBO files found") }
	if audit["total_findings"].(int)>0 || audit["files_skipped"].(int)>0 {
		add("static_audit","FAIL","Audit findings or skipped files; inspect audit results")
	} else { add("static_audit","PASS","No findings from advisory audit; not a compiler or signature verifier") }
	// A private key must never be distributed. WalkDir does not follow symlinks.
	privateKeys:=0
	symlinks:=0
	walkErr:=filepath.WalkDir(root,func(p string,d os.DirEntry,err error)error{
		if err!=nil{return err}
		if d.Type()&os.ModeSymlink!=0 { symlinks++;return nil }
		if strings.EqualFold(filepath.Ext(p),".biprivatekey"){privateKeys++}
		return nil
	})
	if walkErr!=nil { add("private_key_exclusion","NOT_TESTED","Release tree could not be fully inspected") } else if privateKeys>0||symlinks>0 { add("private_key_exclusion","FAIL","Private signing key or unverified symlink found in release tree") } else { add("private_key_exclusion","PASS","No .biprivatekey files or symlinks found") }
	for _,name:=range []string{"fresh_build","enforce_compilation","cryptographic_signatures","client_server_runtime_qa","workshop_publication"} {
		add(name,"NOT_TESTED","Requires external official tools or verified runtime evidence")
	}
	return obj{"path":root,"checks":checks,"audit":audit,"release_ready":false,"note":"Read-only static preflight. External verification is mandatory; NOT_TESTED is not PASS."},nil
}

// Only fixed, read-only Git status is supported. No user-controlled flags or shell.
func gitStatus(root string)([]byte,error){ return gitStatusContext(context.Background(),root) }
func gitStatusContext(parent context.Context,root string)([]byte,error){
	ctx,cancel:=context.WithTimeout(parent,15*time.Second)
	defer cancel()
	cmd:=exec.CommandContext(ctx,"git","--no-optional-locks","-c","core.fsmonitor=false","-C",root,"status","--porcelain=v1","-z","--untracked-files=all","--no-renames","--ignore-submodules=all")
	// Ignore inherited Git repository redirection variables.
	for _,v:=range os.Environ(){
		k,_,_:=strings.Cut(v,"=")
		if !strings.HasPrefix(strings.ToUpper(k),"GIT_"){cmd.Env=append(cmd.Env,v)}
	}
	cmd.Env=append(cmd.Env,"GIT_OPTIONAL_LOCKS=0","GIT_TERMINAL_PROMPT=0")
	out,err:=cmd.StdoutPipe()
	if err!=nil{return nil,err}
	cmd.Stderr=io.Discard
	if err=cmd.Start();err!=nil{return nil,err}
	b,readErr:=io.ReadAll(io.LimitReader(out,(2<<20)+1))
	if readErr!=nil||len(b)>2<<20 { _=cmd.Process.Kill();_=cmd.Wait();return nil,fmt.Errorf("Git status output exceeds limit or could not be read") }
	if err=cmd.Wait();err!=nil{return nil,fmt.Errorf("git status failed: %w",err)}
	return b,nil
}

type changedFile struct { Path string; Status string }

func parseChanged(b []byte)([]changedFile,error){
	var out []changedFile
	for _,line:=range strings.Split(string(b),"\x00"){
		if line==""{continue}
		if len(line)<4||line[2]!=' '||strings.ContainsAny(line[:2],"RC"){return nil,fmt.Errorf("unsupported Git status entry")}
		out=append(out,changedFile{Path:line[3:],Status:line[:2]})
	}
	sort.Slice(out,func(i,j int)bool{return out[i].Path<out[j].Path})
	return out,nil
}

func (e *Engine) validateChanged(a Args)(obj,error){ return e.validateChangedContext(context.Background(),a) }
func (e *Engine) validateChangedContext(ctx context.Context,a Args)(obj,error){
	if a.Path==""{a.Path="."}
	root,err:=e.safe(a.Path)
	if err!=nil{return nil,err}
	// Require an explicit repository root, not a directory nested in an unrelated repo.
	if _,err=os.Lstat(filepath.Join(root,".git"));err!=nil{return nil,fmt.Errorf("path must be a Git working-tree root")}
	b,err:=gitStatusContext(ctx,root)
	if err!=nil{return nil,err}
	files,err:=parseChanged(b)
	if err!=nil{return nil,err}
	e.invalidate()
	e.refresh(false)
	rows:=[]obj{}
	totalScripts:=0
	checked:=0
	for _,f:=range files{
		if err:=ctx.Err();err!=nil{return nil,err}
		if !strings.EqualFold(filepath.Ext(f.Path),".c"){continue}
		totalScripts++
		if len(rows)>=min(limit(a.Limit),20){continue}
		row:=obj{"path":f.Path,"git_status":f.Status}
		rows=append(rows,row)
		p,err:=e.safe(filepath.Join(root,filepath.FromSlash(f.Path)))
		if err!=nil{row["status"]="missing_or_outside_root";continue}
		v,err:=e.validateEnforceContext(ctx,p,5)
		if err!=nil {
			if ctx.Err()!=nil{return nil,ctx.Err()}
			row["status"]="not_tested";continue
		}
		if v["files_checked"]!=1{row["status"]="not_indexed";continue}
		row["status"]="checked"
		row["diagnostics"]=v["findings"]
		row["total_findings"]=v["total_findings"]
		checked++
	}
	return obj{"root":root,"changed_files":len(files),"changed_scripts":totalScripts,"checked_scripts":checked,"results":rows,"truncated":totalScripts>len(rows),"note":"Working-tree staged, unstaged and untracked scripts only. Deleted files and transitive callers are not validated. Advisory diagnostics, not compilation."},nil
}

func workflowTools()[]obj{
	str:=obj{"type":"string"}
	num:=obj{"type":"integer","minimum":1,"maximum":100}
	return []obj{
		tool("release_check","Read-only release layout, metadata and packaging preflight; external checks remain NOT_TESTED.",schema(obj{"path":str,"limit":num,"workshop_id":str},"path")),
		tool("validate_changed","Check indexed changed Enforce scripts in an allowed Git working-tree root.",schema(obj{"path":str,"limit":num},"path")),
	}
}
