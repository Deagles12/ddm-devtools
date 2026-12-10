package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func virtualAssetPath(s string)(string,bool){
	s=strings.TrimSpace(strings.ReplaceAll(s,"\\","/"))
	if len(s)>2048||strings.ContainsAny(s,":\x00\r\n")||strings.HasPrefix(s,"//"){return "",false}
	parts:=strings.Split(s,"/")
	for _,part:=range parts{if part==".."||part=="."{return "",false}}
	s=strings.Trim(path.Clean("/"+strings.TrimLeft(s,"/")),"/")
	if s==""||s=="."{return "",false}
	return strings.ToLower(s),true
}

func isAssetExt(s string)bool{
	switch strings.ToLower(path.Ext(strings.ReplaceAll(s,"\\","/"))){
	case ".p3d",".paa",".rvmat",".layout",".edds",".ogg",".wav",".wss",".emat",".imageset",".tga",".png",".dds":return true
	}
	return false
}

func assetSourceFile(p string)bool{
	switch strings.ToLower(filepath.Ext(p)){
	case ".cpp",".cfg",".rvmat",".layout",".c",".imageset":return true
	}
	return false
}

// Use an explicit virtual prefix, never guess whether another mod's assets
// should exist in this root. The file inventory is case-folded for diagnostics,
// and matching paths differing only by case are reported separately.
func (e *Engine) assetAudit(a Args)(obj,error){
	if a.Path==""{a.Path="."}
	root,err:=e.safe(a.Path)
	if err!=nil{return nil,err}
	st,err:=os.Stat(root)
	if err!=nil||!st.IsDir(){return nil,fmt.Errorf("path must be a directory")}
	prefix,ok:=virtualAssetPath(a.Prefix)
	if !ok{return nil,fmt.Errorf("explicit virtual prefix required (example: MyMod)")}
	const fileCap=100000
	const referenceCap=200000
	files:=map[string][]string{}
	sources:=[]string{}
	visited,skipped:=0,0
	scanTruncated:=false
	err=filepath.WalkDir(root,func(p string,d fs.DirEntry,err error)error{
		if err!=nil{skipped++;return nil}
		if d.IsDir(){
			if p!=root{
				if skipDir(d.Name()){return filepath.SkipDir}
				if _,er:=e.safe(p);er!=nil{skipped++;return filepath.SkipDir}
			}
			return nil
		}
		if d.Type()&os.ModeSymlink!=0{skipped++;return nil}
		if visited>=fileCap{scanTruncated=true;return fs.SkipAll}
		visited++
		if !d.Type().IsRegular(){skipped++;return nil}
		if !assetSourceFile(p)&&!isAssetExt(p){return nil}
		safe,er:=e.safe(p)
		if er!=nil{skipped++;return nil}
		rel,er:=filepath.Rel(root,safe)
		if er!=nil{skipped++;return nil}
		if isAssetExt(p){
			key,valid:=virtualAssetPath(filepath.ToSlash(rel))
			if valid{files[key]=append(files[key],safe)}else{skipped++}
		}
		if assetSourceFile(p){sources=append(sources,safe)}
		return nil
	})
	if err!=nil{return nil,err}
	findings:=[]obj{}
	total,local,missing,external,ambiguous,invalid,resolved:=0,0,0,0,0,0,0
	checked:=0
	sourceTruncated:=false
	add:=func(row obj){
		if len(findings)<min(limit(a.Limit),50){findings=append(findings,row)}
	}
	for _,p:=range sources{
		if total>=referenceCap{sourceTruncated=true;break}
		// Repeat the fence check because source files may have changed after walking.
		safe,er:=e.safe(p)
		if er!=nil{skipped++;continue}
		b,er:=readBound(safe,maxFile)
		if er!=nil||!utf8.Valid(b){skipped++;continue}
		t,issues:=lex(string(b))
		if len(issues)>0{skipped++}
		checked++
		seen:=map[string]bool{}
		for _,v:=range t{
			if len(v.S)<2||v.S[0]!='"'||v.S[len(v.S)-1]!='"'{continue}
			value:=v.S[1:len(v.S)-1]
			if !isAssetExt(value){continue}
			key,valid:=virtualAssetPath(value)
			if !valid{key=value}
			if seen[key]{continue}
			seen[key]=true
			if total>=referenceCap{sourceTruncated=true;break}
			total++
			row:=obj{"file":p,"line":v.Line,"reference":boundedLogText(value)}
			if !valid{invalid++;row["kind"]="invalid_virtual_path";add(row);continue}
			if !strings.HasPrefix(key,prefix+"/"){external++;continue}
			local++
			rel:=strings.TrimPrefix(key,prefix+"/")
			candidates:=files[rel]
			switch len(candidates){
			case 0:
				if scanTruncated||skipped>0{row["kind"]="unconfirmed_local_asset"}else{row["kind"]="missing_local_asset"}
				missing++;add(row)
			case 1:resolved++
			default:
				ambiguous++
				row["kind"]="ambiguous_case_collision"
				row["candidate_count"]=len(candidates)
				row["candidates"]=candidates[:min(5,len(candidates))]
				add(row)
			}
		}
	}
	out:=obj{"root":root,"prefix":prefix,"source_files_checked":checked,"files_visited":visited,"references":total,"local_references":local,"resolved_local":resolved,"not_found_local":missing,"external_or_unqualified":external,"ambiguous":ambiguous,"invalid_paths":invalid,"skipped_files":skipped,"scan_truncated":scanTruncated||sourceTruncated,"findings":findings,"findings_truncated":missing+ambiguous+invalid>len(findings),"note":"Quoted path audit against an explicit virtual prefix only. External or unqualified references are not verified. No P3D/PAA/PBO binary parsing, macro evaluation or runtime asset loading."}
	return trimRows(out,"findings")
}
func assetTools()[]obj{
	str:=obj{"type":"string"}
	return []obj{tool("asset_audit","Check quoted asset references under an explicit virtual PBO prefix against an allowed local source tree.",schema(obj{"path":str,"prefix":str,"limit":obj{"type":"integer","minimum":1,"maximum":100}},"path","prefix"))}
}
