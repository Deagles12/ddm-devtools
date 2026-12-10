package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReleaseCheckNeverClaimsReady(t *testing.T){
	e,r:=fixture(t)
	put(t,filepath.Join(r,"meta.cpp"),"publishedid = 12345;")
	put(t,filepath.Join(r,"mod.cpp"),"name = \"Example\";")
	put(t,filepath.Join(r,"Addons","mod.pbo"),"fixture")
	put(t,filepath.Join(r,"Addons","mod.pbo.test.bisign"),"fixture")
	put(t,filepath.Join(r,"Keys","test.bikey"),"fixture")
	v,err:=e.releaseCheck(Args{Path:r,WorkshopID:"12345"})
	if err!=nil||v["release_ready"]!=false{t.Fatal(v,err)}
	for _,c:=range v["checks"].([]obj){
		if c["name"]=="workshop_identity"&&c["status"]!="PASS"{t.Fatal(c)}
	}
	put(t,filepath.Join(r,"Keys","test.biprivatekey"),"fixture")
	v,err=e.releaseCheck(Args{Path:r,WorkshopID:"12345"})
	if err!=nil{t.Fatal(err)}
	for _,c:=range v["checks"].([]obj){
		if c["name"]=="private_key_exclusion"&&c["status"]!="FAIL"{t.Fatal(c)}
	}
}
func TestChangedStatusParser(t *testing.T){
	v,err:=parseChanged([]byte(" M scripts/file name.c\x00?? new.c\x00 D old.c\x00"))
	if err!=nil||len(v)!=3||v[2].Path!="scripts/file name.c"{t.Fatal(v,err)}
	if _,err=parseChanged([]byte("R  renamed.c\x00old.c\x00"));err==nil{t.Fatal("unexpected rename accepted")}
}
func TestValidateChangedUntracked(t *testing.T){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git not installed")}
	e,r:=fixture(t)
	if b,err:=exec.Command("git","init",r).CombinedOutput();err!=nil{t.Fatal(string(b),err)}
	v,err:=e.validateChanged(Args{Path:r})
	if err!=nil||v["checked_scripts"]!=1{t.Fatal(v,err)}
	if err:=os.Remove(filepath.Join(r,"4_World","items.c"));err!=nil{t.Fatal(err)}
	v,err=e.validateChanged(Args{Path:r})
	if err!=nil||v["checked_scripts"]!=0{t.Fatal(v,err)}
}
